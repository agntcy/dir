// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/agntcy/dir/utils/safefetch"
)

// fakeCardFetcher serves canned bodies by URL and records every fetch.
type fakeCardFetcher struct {
	mu     sync.Mutex
	bodies map[string]string
	errs   map[string]error
	calls  []string
}

func (f *fakeCardFetcher) Get(_ context.Context, rawURL string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, rawURL)

	if err := f.errs[rawURL]; err != nil {
		return nil, err
	}

	body, ok := f.bodies[rawURL]
	if !ok {
		return nil, &safefetch.StatusError{URL: rawURL, Code: http.StatusNotFound}
	}

	return []byte(body), nil
}

func cardBody(remotes ...string) string {
	entries := make([]string, len(remotes))
	for i, remote := range remotes {
		entries[i] = fmt.Sprintf(`{"type":"streamable-http","url":%q}`, remote)
	}

	return fmt.Sprintf(`{"name":"example","remotes":[%s]}`, strings.Join(entries, ","))
}

func sha256Digest(body string) string {
	sum := sha256.Sum256([]byte(body))

	return "sha256:" + hex.EncodeToString(sum[:])
}

func cardRefEntry(url, digest string) map[string]any {
	entry := map[string]any{"type": catalogTypeMCPCard, "url": url}
	if digest != "" {
		entry["digest"] = digest
	}

	return entry
}

// runnerWithCards returns an MCPRunner whose card fetches are served by fetcher.
func runnerWithCards(t *testing.T, cfg MCPConfig, fetcher documentFetcher) *MCPRunner {
	t.Helper()

	cfg.CLIPath = fakeCLIPath(t)
	r := NewMCPRunner(cfg)
	r.fetch = fetcher

	return r
}

// scannedTargets counts the invocations that ran against each target.
func scannedTargets(invocations []*ScanResult) map[string]int {
	counts := make(map[string]int)

	for _, inv := range invocations {
		if !inv.Skipped {
			counts[inv.Target]++
		}
	}

	return counts
}

func TestRunEndpointScan_ScansRemotesOfReferencedCards(t *testing.T) {
	t.Parallel()

	const cardURL = "https://cards.example/mcp/server-card.json"

	fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: cardBody("https://remote.example/mcp")}}
	r := runnerWithCards(t, MCPConfig{}, fetcher)

	rec := catalogRecord(t, map[string]any{"specVersion": "1.0", "entries": []any{
		map[string]any{"type": "text/markdown", "url": "https://docs.example/llms.txt"},
		cardRefEntry(cardURL, ""),
	}})

	got, invocations := r.runEndpointScan(context.Background(), rec)

	if !slices.Equal(fetcher.calls, []string{cardURL}) {
		t.Errorf("fetched %v, want only the MCP server card", fetcher.calls)
	}

	want := map[string]int{
		"/modules/0":                         len(endpointSubcommands),
		"/modules/1/artifact/json/entries/1": len(endpointSubcommands),
	}
	if counts := scannedTargets(invocations); !maps.Equal(counts, want) {
		t.Errorf("scanned invocations per target = %v, want %v", counts, want)
	}

	if len(got.Findings) != 2*len(endpointSubcommands) {
		t.Errorf("want findings from the module endpoint and the card's remote, got %d", len(got.Findings))
	}
}

func TestRunEndpointScan_ReferencedCardOnlyRecord(t *testing.T) {
	t.Parallel()

	const cardURL = "https://cards.example/card.json"

	fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: cardBody("https://remote.example/mcp")}}
	r := runnerWithCards(t, MCPConfig{}, fetcher)

	rec := recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{map[string]any{
			"name":     aiCatalogModuleName,
			"artifact": map[string]any{"json": map[string]any{"entries": []any{cardRefEntry(cardURL, "")}}},
		}},
	})

	got, _ := r.runEndpointScan(context.Background(), rec)
	if got.Skipped {
		t.Fatalf("a record whose only endpoint comes from a referenced card should be scanned: %s", got.SkippedReason)
	}
}

func TestRunEndpointScan_ReferencedCardDigest(t *testing.T) {
	t.Parallel()

	const cardURL = "https://cards.example/card.json"

	body := cardBody("https://remote.example/mcp")

	tests := []struct {
		name     string
		digest   string
		wantScan bool
	}{
		{name: "no digest", digest: "", wantScan: true},
		{name: "matching digest", digest: sha256Digest(body), wantScan: true},
		{name: "matching digest in upper case", digest: "sha256:" + strings.ToUpper(strings.TrimPrefix(sha256Digest(body), "sha256:")), wantScan: true},
		{name: "mismatched digest", digest: sha256Digest(body + " "), wantScan: false},
		{name: "unsupported algorithm", digest: "md5:0123456789abcdef0123456789abcdef", wantScan: false},
		{name: "malformed digest", digest: "abcdef", wantScan: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: body}}
			r := runnerWithCards(t, MCPConfig{}, fetcher)

			located, skipped := r.resolveCardReferences(context.Background(),
				[]catalogReference{{target: "/t", url: cardURL, digest: tt.digest}}, map[string]struct{}{})

			if tt.wantScan {
				if len(located) != 1 || len(skipped) != 0 {
					t.Fatalf("located=%v skipped=%v, want the card's remote", located, skipped)
				}

				return
			}

			if len(located) != 0 {
				t.Errorf("a card that fails its digest check must not be scanned, located %v", located)
			}

			if len(skipped) != 1 || skipped[0].FailureReason != FailureEndpointURLInvalid || skipped[0].Target != "/t" {
				t.Errorf("want one endpoint-url-invalid skip for the entry, got %+v", skipped)
			}
		})
	}
}

func TestResolveCardReferences_UnusableCards(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		url         string
		cfg         MCPConfig
		body        string
		err         error
		wantReason  FailureReason
		wantFetched bool
	}{
		{name: "plain http", url: "http://cards.example/card.json", wantReason: FailureEndpointURLInvalid},
		{name: "private literal", url: "https://10.0.0.1/card.json", wantReason: FailureEndpointURLInvalid},
		{name: "metadata literal", url: "https://169.254.169.254/card.json", wantReason: FailureEndpointURLInvalid},
		{name: "non-http scheme", url: "file:///etc/passwd", wantReason: FailureEndpointURLInvalid},
		{
			name: "resolves to a private address", url: "https://rebind.example/card.json",
			err:        fmt.Errorf("fetch: %w", safefetch.ErrDisallowedAddress),
			wantReason: FailureEndpointURLInvalid, wantFetched: true,
		},
		{
			name: "server error", url: "https://cards.example/card.json",
			err:        &safefetch.StatusError{URL: "https://cards.example/card.json", Code: http.StatusBadGateway},
			wantReason: FailureEndpointUnreachable, wantFetched: true,
		},
		{
			name: "network error", url: "https://cards.example/card.json",
			err:        errors.New("connection refused"),
			wantReason: FailureEndpointUnreachable, wantFetched: true,
		},
		{
			name: "not JSON", url: "https://cards.example/card.json", body: "<html></html>",
			wantReason: FailureEndpointUnreachable, wantFetched: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fetcher := &fakeCardFetcher{bodies: map[string]string{}, errs: map[string]error{}}
			if tt.err != nil {
				fetcher.errs[tt.url] = tt.err
			} else {
				fetcher.bodies[tt.url] = tt.body
			}

			r := runnerWithCards(t, tt.cfg, fetcher)

			located, skipped := r.resolveCardReferences(context.Background(),
				[]catalogReference{{target: "/t", url: tt.url}}, map[string]struct{}{})

			if len(located) != 0 {
				t.Errorf("located %v, want nothing from an unusable card", located)
			}

			if len(skipped) != 1 || skipped[0].FailureReason != tt.wantReason || skipped[0].Target != "/t" {
				t.Fatalf("want one %q skip for the entry, got %+v", tt.wantReason, skipped)
			}

			if fetched := len(fetcher.calls) > 0; fetched != tt.wantFetched {
				t.Errorf("fetched = %v, want %v (a URL that fails validation is never requested)", fetched, tt.wantFetched)
			}
		})
	}
}

func TestResolveCardReferences_PrivateAndInsecureAllowed(t *testing.T) {
	t.Parallel()

	const cardURL = "http://10.0.0.1/card.json"

	fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: cardBody("https://remote.example/mcp")}}
	r := runnerWithCards(t, MCPConfig{AllowPrivateEndpoints: true, AllowInsecureTransport: true}, fetcher)

	located, skipped := r.resolveCardReferences(context.Background(),
		[]catalogReference{{target: "/t", url: cardURL}}, map[string]struct{}{})

	if len(located) != 1 || len(skipped) != 0 {
		t.Errorf("located=%v skipped=%v, want the card fetched when the operator allows it", located, skipped)
	}
}

// A card shared by several entries is fetched once, and a remote that is
// already scanned is not scanned again.
func TestResolveCardReferences_Deduplicates(t *testing.T) {
	t.Parallel()

	const (
		cardA = "https://cards.example/a.json"
		cardB = "https://cards.example/b.json"
		cardC = "https://cards.example/c.json"
	)

	fetcher := &fakeCardFetcher{bodies: map[string]string{
		cardA: cardBody("https://shared.example/mcp", "https://a.example/mcp"),
		cardB: cardBody("https://shared.example/mcp", "https://b.example/mcp"),
		cardC: cardBody("https://inline.example/mcp"),
	}}
	r := runnerWithCards(t, MCPConfig{}, fetcher)

	seen := map[string]struct{}{"https://inline.example/mcp": {}}

	refs := []catalogReference{
		{target: "/e/0", url: cardA},
		{target: "/e/1", url: cardA},
		{target: "/e/2", url: cardB},
		{target: "/e/3", url: cardC},
	}

	located, skipped := r.resolveCardReferences(context.Background(), refs, seen)
	if len(skipped) != 0 {
		t.Fatalf("unexpected skips: %+v", skipped)
	}

	if want := []string{cardA, cardB, cardC}; !slices.Equal(fetcher.calls, want) {
		t.Errorf("fetched %v, want each card once: %v", fetcher.calls, want)
	}

	want := []locatedEndpoint{
		{url: "https://shared.example/mcp", target: "/e/0"},
		{url: "https://a.example/mcp", target: "/e/0"},
		{url: "https://b.example/mcp", target: "/e/2"},
	}
	if !slices.Equal(located, want) {
		t.Errorf("located = %+v, want %+v", located, want)
	}
}

func TestRunEndpointScan_InlineEntryIsNotFetched(t *testing.T) {
	t.Parallel()

	fetcher := &fakeCardFetcher{}
	r := runnerWithCards(t, MCPConfig{}, fetcher)

	rec := catalogRecord(t, map[string]any{"specVersion": "1.0", "entries": []any{
		map[string]any{
			"type": catalogTypeMCPCard,
			"url":  "https://cards.example/card.json",
			"data": map[string]any{"remotes": []any{
				map[string]any{"type": "streamable-http", "url": "https://inline.example/mcp"},
			}},
		},
	}})

	_, invocations := r.runEndpointScan(context.Background(), rec)

	if len(fetcher.calls) != 0 {
		t.Errorf("an entry carrying its card inline must not be fetched, fetched %v", fetcher.calls)
	}

	if scannedTargets(invocations)["/modules/1/artifact/json/entries/0"] != len(endpointSubcommands) {
		t.Errorf("the inline card's remote should be scanned: %+v", invocations)
	}
}

func TestRun_DisableEndpointScan_FetchesNoCards(t *testing.T) {
	t.Parallel()

	fetcher := &fakeCardFetcher{}
	r := runnerWithCards(t, MCPConfig{DisableEndpointScan: true}, fetcher)

	rec := catalogRecord(t, map[string]any{"specVersion": "1.0", "entries": []any{
		cardRefEntry("https://cards.example/card.json", ""),
	}})

	if _, _, err := r.Run(context.Background(), rec); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fetcher.calls) != 0 {
		t.Errorf("disable_endpoint_scan must turn card fetches off too, fetched %v", fetcher.calls)
	}
}

// The runner's default fetcher is safefetch, configured from the endpoint
// policy.
func TestRunEndpointScan_ReferencedCard_RealFetcher(t *testing.T) {
	t.Parallel()

	body := cardBody("https://remote.example/mcp")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	rec := catalogRecord(t, map[string]any{"specVersion": "1.0", "entries": []any{
		cardRefEntry(srv.URL+"/card.json", sha256Digest(body)),
	}})

	const target = "/modules/1/artifact/json/entries/0"

	allowed := NewMCPRunner(MCPConfig{CLIPath: fakeCLIPath(t), AllowPrivateEndpoints: true, AllowInsecureTransport: true})

	_, invocations := allowed.runEndpointScan(context.Background(), rec)
	if scannedTargets(invocations)[target] != len(endpointSubcommands) {
		t.Errorf("the fetched card's remote should be scanned: %+v", invocations)
	}

	refused := NewMCPRunner(MCPConfig{CLIPath: fakeCLIPath(t)})

	_, invocations = refused.runEndpointScan(context.Background(), rec)
	for _, inv := range invocations {
		if inv.Target == target && inv.FailureReason != FailureEndpointURLInvalid {
			t.Errorf("a loopback http card must be refused under the default policy, got %+v", inv)
		}
	}
}

func TestLogSafe_StripsLineBreaks(t *testing.T) {
	t.Parallel()

	got := logSafe("https://cards.example/card.json\r\nlevel=ERROR msg=\"forged\"\n")
	if want := "https://cards.example/card.jsonlevel=ERROR msg=\"forged\""; got != want {
		t.Errorf("logSafe = %q, want %q", got, want)
	}
}
