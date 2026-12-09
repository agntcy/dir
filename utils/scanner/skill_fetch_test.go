// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"slices"
	"testing"

	corev1 "github.com/agntcy/dir/api/core/v1"
)

const skillMD = "---\nname: example\ndescription: An example skill.\n---\n\n# Example\n"

// runnerWithSkills returns a SkillRunner whose skill fetches are served by
// fetcher.
func runnerWithSkills(t *testing.T, cfg SkillConfig, fetcher documentFetcher) *SkillRunner {
	t.Helper()

	cfg.CLIPath = fakeCLIPath(t)
	r := NewSkillRunner(cfg)
	r.fetch = fetcher

	return r
}

// skillBundle returns a gzip tar holding a SKILL.md and one script.
func skillBundle(t *testing.T) string {
	t.Helper()

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	for name, content := range map[string]string{"SKILL.md": skillMD, "scripts/run.sh": "echo hello\n"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}

		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.String()
}

func skillRefEntry(entryType, url, digest string) map[string]any {
	entry := map[string]any{"type": entryType, "url": url}
	if digest != "" {
		entry["digest"] = digest
	}

	return entry
}

func catalogRecordWithEntries(t *testing.T, entries ...any) *corev1.Record {
	t.Helper()

	return recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{map[string]any{
			"name":     aiCatalogModuleName,
			"artifact": map[string]any{"json": map[string]any{"specVersion": "1.0", "entries": entries}},
		}},
	})
}

func skippedReasons(invocations []*ScanResult) map[string]FailureReason {
	reasons := make(map[string]FailureReason)

	for _, inv := range invocations {
		if inv.Skipped {
			reasons[inv.Target] = inv.FailureReason
		}
	}

	return reasons
}

func TestGithubRawURL(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"https://github.com/acme/skills/blob/main/pdf/SKILL.md":       "https://raw.githubusercontent.com/acme/skills/main/pdf/SKILL.md",
		"https://www.GitHub.com/acme/skills/blob/v1.2/SKILL.md":       "https://raw.githubusercontent.com/acme/skills/v1.2/SKILL.md",
		"https://github.com/acme/skills/blob/main/a%20b/SKILL.md":     "https://raw.githubusercontent.com/acme/skills/main/a%20b/SKILL.md",
		"https://github.com/acme/skills/tree/main/pdf":                "https://github.com/acme/skills/tree/main/pdf",
		"https://github.com/acme/skills/blob/main":                    "https://github.com/acme/skills/blob/main",
		"http://github.com/acme/skills/blob/main/SKILL.md":            "http://github.com/acme/skills/blob/main/SKILL.md",
		"https://github.com:8443/acme/skills/blob/main/SKILL.md":      "https://github.com:8443/acme/skills/blob/main/SKILL.md",
		"https://gitlab.com/acme/skills/blob/main/SKILL.md":           "https://gitlab.com/acme/skills/blob/main/SKILL.md",
		"https://raw.githubusercontent.com/acme/skills/main/SKILL.md": "https://raw.githubusercontent.com/acme/skills/main/SKILL.md",
	}

	for in, want := range tests {
		if got := githubRawURL(in); got != want {
			t.Errorf("githubRawURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalEntryType(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		catalogTypeSkillMD:                                catalogTypeSkillMD,
		"Application/AI-Skill":                            catalogTypeAISkill,
		"application/mcp-server-card+json; charset=utf-8": catalogTypeMCPCard,
		`text/markdown; profile="urn:air:agent-skills"`:   catalogTypeSkillMarkdown,
		"text/markdown":                                   "text/markdown",
		`text/markdown; profile="urn:example:other"`:      "text/markdown",
		"not a media type;;":                              "not a media type;;",
	}

	for in, want := range tests {
		if got := canonicalEntryType(in); got != want {
			t.Errorf("canonicalEntryType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSkillRun_FetchedSkillMDIsPartial(t *testing.T) {
	t.Parallel()

	const (
		pageURL = "https://github.com/acme/skills/blob/main/pdf/SKILL.md"
		rawURL  = "https://raw.githubusercontent.com/acme/skills/main/pdf/SKILL.md"
		target  = "/modules/0/artifact/json/entries/0"
	)

	fetcher := &fakeCardFetcher{bodies: map[string]string{rawURL: skillMD}}
	r := runnerWithSkills(t, SkillConfig{}, fetcher)

	got, invocations, err := r.Run(context.Background(), catalogRecordWithEntries(t, skillRefEntry(catalogTypeAISkill, pageURL, sha256Digest(skillMD))))
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(fetcher.calls, []string{rawURL}) {
		t.Errorf("fetched %v, want the raw file behind the GitHub page", fetcher.calls)
	}

	if counts := scannedTargets(invocations); counts[target] != 1 {
		t.Errorf("want the fetched SKILL.md scanned once, got %v", counts)
	}

	if reasons := skippedReasons(invocations); reasons[target] != FailureArtifactMissing {
		t.Errorf("want an artifact-missing note for the unfetched bundle files, got %v", reasons)
	}

	if !got.Partial || got.Skipped {
		t.Errorf("want a partial result, got partial=%v skipped=%v", got.Partial, got.Skipped)
	}
}

func TestSkillRun_FetchedBundleIsComplete(t *testing.T) {
	t.Parallel()

	const bundleURL = "https://skills.example/pdf.tar.gz"

	bundle := skillBundle(t)
	fetcher := &fakeCardFetcher{bodies: map[string]string{bundleURL: bundle}}
	r := runnerWithSkills(t, SkillConfig{}, fetcher)

	got, invocations, err := r.Run(context.Background(), catalogRecordWithEntries(t, skillRefEntry(catalogTypeSkillGzip, bundleURL, sha256Digest(bundle))))
	if err != nil {
		t.Fatal(err)
	}

	if len(invocations) != 1 || invocations[0].Skipped {
		t.Fatalf("want one scanned invocation, got %+v", invocations)
	}

	if got.Partial || got.Skipped {
		t.Errorf("want a complete result, got partial=%v skipped=%v", got.Partial, got.Skipped)
	}
}

func TestSkillRun_UnusableSkillsAreSkipped(t *testing.T) {
	t.Parallel()

	const (
		htmlURL    = "https://skills.example/page"
		pinnedURL  = "https://skills.example/pinned/SKILL.md"
		missingURL = "https://skills.example/missing/SKILL.md"
		privateURL = "https://127.0.0.1/SKILL.md"
	)

	fetcher := &fakeCardFetcher{bodies: map[string]string{
		htmlURL:   "\n<!DOCTYPE html><html><body>not a skill</body></html>",
		pinnedURL: skillMD,
	}}
	r := runnerWithSkills(t, SkillConfig{}, fetcher)

	rec := catalogRecordWithEntries(t,
		skillRefEntry(catalogTypeSkillMD, htmlURL, ""),
		skillRefEntry(catalogTypeSkillMD, pinnedURL, sha256Digest("something else")),
		skillRefEntry(catalogTypeSkillMD, missingURL, ""),
		skillRefEntry(catalogTypeSkillMD, privateURL, ""),
	)

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]FailureReason{
		"/modules/0/artifact/json/entries/0": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/1": FailureEndpointURLInvalid,
		"/modules/0/artifact/json/entries/2": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/3": FailureEndpointURLInvalid,
	}
	if reasons := skippedReasons(invocations); len(reasons) != len(want) || len(invocations) != len(want) {
		t.Fatalf("want every entry skipped, got %v", reasons)
	} else {
		for target, reason := range want {
			if reasons[target] != reason {
				t.Errorf("%s: reason = %q, want %q", target, reasons[target], reason)
			}
		}
	}

	if slices.Contains(fetcher.calls, privateURL) {
		t.Error("a private address must be refused before it is requested")
	}

	if !got.Skipped || !got.FailureReason.IsFailure() {
		t.Errorf("want a failed result, got skipped=%v reason=%q", got.Skipped, got.FailureReason)
	}
}

func TestSkillRun_SharedURLFetchedOnce(t *testing.T) {
	t.Parallel()

	const skillURL = "https://skills.example/SKILL.md"

	fetcher := &fakeCardFetcher{bodies: map[string]string{skillURL: skillMD}}
	r := runnerWithSkills(t, SkillConfig{}, fetcher)

	rec := catalogRecordWithEntries(t,
		skillRefEntry(catalogTypeSkillMD, skillURL, ""),
		skillRefEntry(catalogTypeAISkill, skillURL, ""),
	)

	if _, _, err := r.Run(context.Background(), rec); err != nil {
		t.Fatal(err)
	}

	if len(fetcher.calls) != 1 {
		t.Errorf("fetched %v, want the shared URL once", fetcher.calls)
	}
}

func TestSkillRun_DisableURLFetch(t *testing.T) {
	t.Parallel()

	fetcher := &fakeCardFetcher{}
	r := runnerWithSkills(t, SkillConfig{DisableURLFetch: true}, fetcher)

	got, _, err := r.Run(context.Background(), catalogRecordWithEntries(t, skillRefEntry(catalogTypeSkillMD, "https://skills.example/SKILL.md", "")))
	if err != nil {
		t.Fatal(err)
	}

	if len(fetcher.calls) != 0 {
		t.Errorf("fetched %v with URL fetching disabled", fetcher.calls)
	}

	if !got.Skipped || got.FailureReason != FailureArtifactMissing {
		t.Errorf("want the record reported as carrying no skill, got skipped=%v reason=%q", got.Skipped, got.FailureReason)
	}
}

func TestSkillRun_InlineProfiledMarkdownIsScanned(t *testing.T) {
	t.Parallel()

	r := runnerWithSkills(t, SkillConfig{}, &fakeCardFetcher{})

	rec := catalogRecordWithEntries(t,
		map[string]any{"type": `text/markdown;profile="urn:air:agent-skills"`, "data": skillMD},
		map[string]any{"type": "text/markdown", "data": "# Not a skill\n"},
	)

	_, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	if counts := scannedTargets(invocations); len(counts) != 1 || counts["/modules/0/artifact/json/entries/0"] != 1 {
		t.Errorf("want only the profiled markdown scanned, got %v", counts)
	}
}
