// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// fetchSkillReferences fetches the skills that AI Catalog entries point to by
// url. A url shared by several entries is fetched once, for the first. A skill
// that cannot be used is returned as a skipped result for its entry.
func (r *SkillRunner) fetchSkillReferences(ctx context.Context, refs []catalogReference) ([]skillArtifact, []*ScanResult) {
	var (
		artifacts []skillArtifact
		skipped   []*ScanResult
	)

	fetched := make(map[string]struct{})

	for _, ref := range refs {
		if _, dup := fetched[ref.url]; dup {
			continue
		}

		fetched[ref.url] = struct{}{}

		raw, reason, err := r.fetchSkill(ctx, ref)
		if err != nil {
			skillLogger.Warn("skill not usable, skipping", "url", logSafe(ref.url), "target", ref.target, "error", logSafe(err.Error()))

			skipped = append(skipped, &ScanResult{
				Target:        ref.target,
				Skipped:       true,
				SkippedReason: fmt.Sprintf("skill %s: %s", ref.url, err),
				FailureReason: reason,
			})

			continue
		}

		artifact := skillArtifact{target: ref.target, raw: raw}
		if !isGzip(raw) {
			artifact.uncovered = fmt.Sprintf("skill %s: only SKILL.md was fetched, so the files the skill bundles were not scanned", ref.url)
		}

		artifacts = append(artifacts, artifact)
	}

	return artifacts, skipped
}

// fetchSkill fetches the skill ref points to: a SKILL.md, or a gzip bundle. A
// github.com file page is fetched as the raw file it shows. On failure it
// returns the reason the skill could not be used.
func (r *SkillRunner) fetchSkill(ctx context.Context, ref catalogReference) ([]byte, FailureReason, error) {
	resolved := ref
	resolved.url = githubRawURL(ref.url)

	body, reason, err := fetchReference(ctx, r.fetch, resolved, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport)
	if err != nil {
		return nil, reason, err
	}

	if len(bytes.TrimSpace(body)) == 0 {
		return nil, FailureEndpointUnreachable, errors.New("empty document")
	}

	if !isGzip(body) && looksLikeHTML(body) {
		return nil, FailureEndpointUnreachable, errors.New("not a skill: the URL serves an HTML page")
	}

	return body, FailureNone, nil
}

// githubRawURL rewrites a github.com file page,
// https://github.com/OWNER/REPO/blob/REF/PATH, to the raw file it shows,
// https://raw.githubusercontent.com/OWNER/REPO/REF/PATH. Publishers link the
// page because it is what a browser displays, but it serves HTML. Any other
// URL is returned unchanged.
func githubRawURL(raw string) string {
	const minSegments = 5 // owner, repo, "blob", ref, path

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Port() != "" {
		return raw
	}

	if host := strings.ToLower(parsed.Hostname()); host != "github.com" && host != "www.github.com" {
		return raw
	}

	segments := strings.SplitN(strings.TrimPrefix(parsed.Path, "/"), "/", minSegments)
	if len(segments) < minSegments || segments[2] != "blob" || slices.Contains(segments, "") {
		return raw
	}

	rewritten := url.URL{
		Scheme: "https",
		Host:   "raw.githubusercontent.com",
		Path:   "/" + strings.Join([]string{segments[0], segments[1], segments[3], segments[4]}, "/"),
	}

	return rewritten.String()
}

// isGzip reports whether raw starts with the gzip magic number.
func isGzip(raw []byte) bool {
	return bytes.HasPrefix(raw, []byte{0x1f, 0x8b})
}

// looksLikeHTML reports whether body is an HTML page. Only a document that
// opens as one counts, so markdown that merely contains HTML is not refused.
func looksLikeHTML(body []byte) bool {
	const sniffLen = 512

	head := bytes.ToLower(bytes.TrimSpace(body[:min(len(body), sniffLen)]))

	return bytes.HasPrefix(head, []byte("<!doctype html")) || bytes.HasPrefix(head, []byte("<html"))
}
