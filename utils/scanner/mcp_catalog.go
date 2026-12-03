// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
)

const (
	// aiCatalogModuleName matches catalog/v1.AICatalogModuleName. This package
	// does not import catalog: that package pulls the gRPC gateway into a
	// module that does not otherwise depend on it.
	aiCatalogModuleName = "integration/ai_catalog"

	mcpServerCardMediaType = "application/mcp-server-card+json"
	aiCatalogMediaType     = "application/ai-catalog+json"
)

const (
	// maxCatalogDepth is how many nested AI Catalog documents a record may
	// make the scanner open. The catalog specification recommends a depth of
	// 4; the module document itself counts as the first.
	maxCatalogDepth = 4

	// maxCatalogDocumentBytes bounds a fetched or embedded catalog document.
	// A Server Card is a small JSON object; anything larger is not one.
	maxCatalogDocumentBytes = 1 << 20

	// catalogFetchTimeout bounds one document fetch, redirects included.
	catalogFetchTimeout = 15 * time.Second

	// catalogDialTimeout bounds the TCP connect and the TLS handshake of one
	// catalog fetch. It is shorter than catalogFetchTimeout, which covers the
	// whole request.
	catalogDialTimeout = 10 * time.Second

	// maxCatalogRedirects is the number of requests already issued at which a
	// further redirect is refused. Three means the original request plus two
	// redirects.
	maxCatalogRedirects = 3

	mcpServerCardAccept = "application/mcp-server-card+json, application/json"
	aiCatalogAccept     = "application/ai-catalog+json, application/json"
)

var (
	errCatalogURLRejected = errors.New("catalog URL rejected")
	errCatalogFetchCap    = errors.New("catalog fetch cap reached")
	errCatalogSeen        = errors.New("catalog URL already fetched")
)

// sourceTarget is one repository the source phase clones.
// remote is set for a URL taken from a Server Card. The record's own
// source_code locator is not remote.
type sourceTarget struct {
	repoURL   string
	subfolder string
	remote    bool
}

// catalogDiscovery is what an AI Catalog module contributes to an MCP scan.
type catalogDiscovery struct {
	sources   []sourceTarget
	endpoints []string
	problems  []*ScanResult
	notices   []string
}

// catalogTargets reads every integration/ai_catalog module on the record and
// collects MCP Server Card repositories and remote endpoints. Cards that the
// catalog only links by URL are fetched. A fetch that fails is a problem, not
// a silent skip: the card named a server this scan did not examine.
//
// Headers, tokens, and stdio commands on a card are ignored. They are
// publisher-controlled instructions to contact or launch something, and the
// scanner has no business carrying them out.
func (r *MCPRunner) catalogTargets(ctx context.Context, record *corev1.Record) catalogDiscovery {
	walk := &catalogWalk{
		client:        r.catalogHTTPClient(),
		maxFetches:    r.maxTargets(),
		seen:          make(map[string]struct{}),
		allowPrivate:  r.cfg.AllowPrivateEndpoints,
		allowInsecure: r.cfg.AllowInsecureTransport,
	}

	for _, doc := range walk.documents(ctx, record) {
		walk.walkCatalog(ctx, doc, 0)
	}

	return catalogDiscovery{
		sources:   dedupeSources(walk.sources),
		endpoints: uniqueStrings(walk.endpoints),
		problems:  walk.problems,
		notices:   walk.notices,
	}
}

// catalogHTTPClient fetches Server Cards and nested catalogs. The dialer
// connects only to an address it has already checked, so a name that resolves
// to a reserved address cannot be reached by rebinding between lookup and
// connect. Proxy is disabled: HTTP_PROXY would otherwise steer the fetch at
// an address the check never saw. Redirects are re-validated one by one.
func (r *MCPRunner) catalogHTTPClient() *http.Client {
	allowPrivate := r.cfg.AllowPrivateEndpoints
	allowInsecure := r.cfg.AllowInsecureTransport

	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("split dial address: %w", err)
			}

			dialAddr, err := dialAddrFor(ctx, host, port, allowPrivate, lookupNetIP)
			if err != nil {
				return nil, err
			}

			return (&net.Dialer{Timeout: catalogDialTimeout}).DialContext(ctx, network, dialAddr)
		},
		TLSHandshakeTimeout:   catalogDialTimeout,
		ResponseHeaderTimeout: catalogDialTimeout,
		DisableKeepAlives:     true,
	}

	return &http.Client{
		Transport: transport,
		Timeout:   catalogFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxCatalogRedirects {
				return fmt.Errorf("%w: stopped after %d redirects", errCatalogURLRejected, maxCatalogRedirects-1)
			}

			if err := catalogURLAllowed(req.URL.String(), allowPrivate, allowInsecure); err != nil {
				return err
			}

			return nil
		},
	}
}

// rejectPrivateResolution refuses a repository hostname that resolves to a
// reserved address. git dials the name itself, so this is a check at clone
// time rather than a pinned connection. IP literals are already decided by
// catalogURLAllowed.
func (r *MCPRunner) rejectPrivateResolution(ctx context.Context, rawURL string) error {
	if r.cfg.AllowPrivateEndpoints {
		return nil
	}

	host, err := catalogHost(rawURL)
	if err != nil {
		return err
	}

	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}

	ips, err := lookupNetIP(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}

	for _, ip := range ips {
		ip = ip.Unmap()
		if isReservedAddr(ip) {
			return fmt.Errorf("repository host %s resolves to %s, which is not publicly routable", host, ip)
		}
	}

	return nil
}

func lookupNetIP(ctx context.Context, host string) ([]netip.Addr, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("lookup %s: %w", host, err)
	}

	return ips, nil
}

// dialAddrFor chooses the address a catalog fetch connects to. Every resolved
// address must be allowed: a name that answers with one public and one
// reserved address is rejected, rather than dialing the public one and
// leaving the reserved one as a later redirect target. The returned address
// is the IP, so the connection cannot be rebound onto a different answer.
func dialAddrFor(ctx context.Context, host, port string, allowPrivate bool, lookup func(context.Context, string) ([]netip.Addr, error)) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))

	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", fmt.Errorf("%w: endpoint address %q carries an interface zone", errCatalogURLRejected, host)
		}

		addr = addr.Unmap()
		if !allowPrivate && isReservedAddr(addr) {
			return "", fmt.Errorf("%w: endpoint address %s is not publicly routable", errCatalogURLRejected, addr)
		}

		return net.JoinHostPort(addr.String(), port), nil
	}

	ips, err := lookup(ctx, host)
	if err != nil {
		return "", err
	}

	if len(ips) == 0 {
		return "", fmt.Errorf("no addresses for %s", host)
	}

	for _, ip := range ips {
		ip = ip.Unmap()
		if !allowPrivate && isReservedAddr(ip) {
			return "", fmt.Errorf("%w: endpoint address %s is not publicly routable", errCatalogURLRejected, ip)
		}
	}

	return net.JoinHostPort(ips[0].Unmap().String(), port), nil
}

// catalogURLAllowed reports whether a published URL may be fetched or cloned.
// Userinfo is rejected so a card cannot hand the reconciler credentials to
// present to a third party, and so those credentials cannot land in a log.
func catalogURLAllowed(raw string, allowPrivate, allowInsecure bool) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%w: unparsable URL", errCatalogURLRejected)
	}

	if parsed.User != nil {
		return fmt.Errorf("%w: URL must not contain userinfo", errCatalogURLRejected)
	}

	if err := validateEndpointURL(raw, allowPrivate, allowInsecure); err != nil {
		return fmt.Errorf("%w: %s", errCatalogURLRejected, err.Error())
	}

	return nil
}

func catalogHost(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse URL: %w", err)
	}

	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "" {
		return "", errors.New("URL has no host")
	}

	return host, nil
}

// userinfoInError matches scheme://userinfo@ inside an error string. The
// client repeats the full request URL, including a redirect that was rejected
// for carrying credentials, and the userinfo may be percent-encoded.
var userinfoInError = regexp.MustCompile(`://[^/\s@"]+@`)

// scrubUserinfo removes credentials a transport error may have copied out of
// a URL. The replacement keeps the scheme so the rest of the message still
// reads as a URL.
func scrubUserinfo(msg string) string {
	return userinfoInError.ReplaceAllString(msg, "://")
}

// redactURL strips userinfo before a URL is written to a result or a log.
func redactURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User == nil {
		return raw
	}

	parsed.User = nil

	return parsed.String()
}

type catalogWalk struct {
	client        *http.Client
	maxFetches    int
	fetches       int
	seen          map[string]struct{}
	allowPrivate  bool
	allowInsecure bool
	sources       []sourceTarget
	endpoints     []string
	problems      []*ScanResult
	notices       []string
}

// documents returns the catalog object carried by each AI Catalog module.
// Embedded JSON is preferred over embedded bytes, matching the catalog
// projection. A module that only names a URL is fetched.
func (w *catalogWalk) documents(ctx context.Context, record *corev1.Record) []map[string]any {
	if record == nil {
		return nil
	}

	decoded, err := record.Decode()
	if err != nil || !decoded.HasV1() {
		return nil
	}

	var docs []map[string]any

	for _, mod := range decoded.GetV1().GetModules() {
		if mod.GetName() != aiCatalogModuleName {
			continue
		}

		art := mod.GetArtifact()
		if art == nil {
			continue
		}

		if payload := art.GetJson(); payload != nil {
			docs = append(docs, payload.AsMap())

			continue
		}

		if raw := art.GetData(); len(raw) > 0 {
			doc, err := decodeCatalogDocument(raw)
			if err != nil {
				w.noteDocumentError(err)

				continue
			}

			docs = append(docs, doc)

			continue
		}

		urls := art.GetUrls()
		if len(urls) == 0 {
			continue
		}

		doc, err := w.fetch(ctx, urls[0], aiCatalogAccept, aiCatalogMediaType)
		if err != nil {
			w.noteFetchError(ctx, urls[0], err)

			continue
		}

		docs = append(docs, doc)
	}

	return docs
}

func (w *catalogWalk) walkCatalog(ctx context.Context, doc map[string]any, depth int) {
	if doc == nil {
		return
	}

	if depth >= maxCatalogDepth {
		w.noticeOnce("AI Catalog nesting exceeds the depth limit; deeper entries were not scanned")

		return
	}

	for _, raw := range asSlice(doc["entries"]) {
		entry, ok := asMap(raw)
		if !ok {
			continue
		}

		switch entry["type"] {
		case mcpServerCardMediaType:
			w.walkServerCard(ctx, entry)
		case aiCatalogMediaType:
			w.walkNestedCatalog(ctx, entry, depth+1)
		}
	}
}

func (w *catalogWalk) walkServerCard(ctx context.Context, entry map[string]any) {
	if card, ok := asMap(entry["data"]); ok {
		w.collectCard(card)

		return
	}

	rawURL, _ := entry["url"].(string)
	if rawURL == "" {
		return
	}

	card, err := w.fetch(ctx, rawURL, mcpServerCardAccept, mcpServerCardMediaType)
	if err != nil {
		w.noteFetchError(ctx, rawURL, err)

		return
	}

	w.collectCard(card)
}

func (w *catalogWalk) walkNestedCatalog(ctx context.Context, entry map[string]any, depth int) {
	if doc, ok := asMap(entry["data"]); ok {
		w.walkCatalog(ctx, doc, depth)

		return
	}

	rawURL, _ := entry["url"].(string)
	if rawURL == "" {
		return
	}

	doc, err := w.fetch(ctx, rawURL, aiCatalogAccept, aiCatalogMediaType)
	if err != nil {
		w.noteFetchError(ctx, rawURL, err)

		return
	}

	w.walkCatalog(ctx, doc, depth)
}

// collectCard reads the two fields mcp-scanner already accepts. Server Cards
// name live transports under remotes; an OASF module projected into a catalog
// names them under connections. A repository URL is the source tree.
func (w *catalogWalk) collectCard(card map[string]any) {
	w.collectRemotes(card["remotes"])
	w.collectRemotes(card["connections"])

	repo, ok := asMap(card["repository"])
	if !ok {
		return
	}

	repoURL, _ := repo["url"].(string)
	if repoURL == "" {
		return
	}

	subfolder, _ := repo["subfolder"].(string)
	w.addSource(repoURL, subfolder)
}

func (w *catalogWalk) collectRemotes(raw any) {
	for _, item := range asSlice(raw) {
		remote, ok := asMap(item)
		if !ok || !remoteTransport(remote["type"]) {
			continue
		}

		endpoint, _ := remote["url"].(string)
		if endpoint == "" {
			continue
		}

		w.addEndpoint(endpoint)
	}
}

func remoteTransport(v any) bool {
	switch v {
	case "sse", "streamable-http":
		return true
	default:
		return false
	}
}

func (w *catalogWalk) addEndpoint(rawURL string) {
	if err := catalogURLAllowed(rawURL, w.allowPrivate, w.allowInsecure); err != nil {
		w.problems = append(w.problems, &ScanResult{
			Skipped:       true,
			SkippedReason: fmt.Sprintf("%s: %s", redactURL(rawURL), err),
			FailureReason: FailureEndpointURLInvalid,
		})

		return
	}

	w.endpoints = append(w.endpoints, rawURL)
}

func (w *catalogWalk) addSource(repoURL, subfolder string) {
	if err := catalogURLAllowed(repoURL, w.allowPrivate, w.allowInsecure); err != nil {
		w.problems = append(w.problems, &ScanResult{
			Skipped:       true,
			SkippedReason: fmt.Sprintf("repository %s: %s", redactURL(repoURL), err),
			FailureReason: FailureSourceUnreachable,
		})

		return
	}

	w.sources = append(w.sources, sourceTarget{
		repoURL:   repoURL,
		subfolder: subfolder,
		remote:    true,
	})
}

func (w *catalogWalk) fetch(ctx context.Context, rawURL, accept, wantType string) (map[string]any, error) {
	if _, seen := w.seen[rawURL]; seen {
		return nil, errCatalogSeen
	}

	if w.fetches >= w.maxFetches {
		return nil, errCatalogFetchCap
	}

	if err := catalogURLAllowed(rawURL, w.allowPrivate, w.allowInsecure); err != nil {
		w.seen[rawURL] = struct{}{}

		return nil, err
	}

	w.seen[rawURL] = struct{}{}
	w.fetches++

	ctx, cancel := context.WithTimeout(ctx, catalogFetchTimeout)
	defer cancel()

	// rawURL has passed catalogURLAllowed, and DialContext connects only to an
	// address dialAddrFor already checked. The variable URL is the point of
	// the fetch: it is the card the catalog linked.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("build catalog request: %w", err)
	}

	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "agntcy-dir-scan")

	resp, err := w.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch catalog document: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog document returned HTTP %d", resp.StatusCode)
	}

	if !catalogResponseTypeOK(resp.Header.Get("Content-Type"), wantType) {
		return nil, fmt.Errorf("content type %q is not %s", resp.Header.Get("Content-Type"), wantType)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read catalog document: %w", err)
	}

	if len(body) > maxCatalogDocumentBytes {
		return nil, fmt.Errorf("catalog document exceeds %d bytes", maxCatalogDocumentBytes)
	}

	doc, err := decodeCatalogDocument(body)
	if err != nil {
		return nil, err
	}

	mcpLogger.Debug("fetched AI Catalog document", "url", redactURL(rawURL))

	return doc, nil
}

func catalogResponseTypeOK(header, want string) bool {
	if header == "" {
		return true
	}

	media, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}

	return media == want || media == "application/json"
}

func (w *catalogWalk) noteFetchError(ctx context.Context, rawURL string, err error) {
	if errors.Is(err, errCatalogSeen) {
		return
	}

	if errors.Is(err, errCatalogFetchCap) {
		w.noticeOnce("AI Catalog declares more documents than the fetch cap; further linked entries were not fetched")

		return
	}

	// url.Error repeats the request URL, and a redirect target can carry
	// userinfo that redactURL already stripped from rawURL.
	detail := scrubUserinfo(err.Error())

	mcpLogger.Warn("AI Catalog document fetch failed", "url", redactURL(rawURL), "error", detail)

	w.problems = append(w.problems, &ScanResult{
		Skipped:       true,
		SkippedReason: fmt.Sprintf("%s: %s", redactURL(rawURL), detail),
		FailureReason: catalogFailureReason(ctx, err),
	})
}

func (w *catalogWalk) noteDocumentError(err error) {
	mcpLogger.Warn("AI Catalog document unreadable", "error", err)

	w.problems = append(w.problems, &ScanResult{
		Skipped:       true,
		SkippedReason: err.Error(),
		FailureReason: FailureEndpointUnreachable,
	})
}

func catalogFailureReason(ctx context.Context, err error) FailureReason {
	if errors.Is(err, errCatalogURLRejected) {
		return FailureEndpointURLInvalid
	}

	if ClassifyError(ctx, err) == FailureScannerTimeout {
		return FailureScannerTimeout
	}

	return FailureEndpointUnreachable
}

func (w *catalogWalk) noticeOnce(msg string) {
	if slices.Contains(w.notices, msg) {
		return
	}

	w.notices = append(w.notices, msg)
}

func decodeCatalogDocument(raw []byte) (map[string]any, error) {
	if len(raw) > maxCatalogDocumentBytes {
		return nil, fmt.Errorf("AI Catalog document exceeds %d bytes", maxCatalogDocumentBytes)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("AI Catalog document is not a JSON object: %w", err)
	}

	if doc == nil {
		return nil, errors.New("AI Catalog document is not a JSON object")
	}

	return doc, nil
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)

	return m, ok
}

func asSlice(v any) []any {
	s, _ := v.([]any)

	return s
}

func dedupeSources(in []sourceTarget) []sourceTarget {
	seen := make(map[string]struct{}, len(in))
	out := make([]sourceTarget, 0, len(in))

	for _, target := range in {
		if target.repoURL == "" {
			continue
		}

		if _, ok := seen[target.repoURL]; ok {
			continue
		}

		seen[target.repoURL] = struct{}{}
		out = append(out, target)
	}

	return out
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))

	for _, s := range in {
		if s == "" {
			continue
		}

		if _, ok := seen[s]; ok {
			continue
		}

		seen[s] = struct{}{}
		out = append(out, s)
	}

	return out
}
