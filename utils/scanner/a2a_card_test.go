// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"maps"
	"slices"
	"testing"
)

const agentCard = `{"name":"burger_seller_agent","version":"1.0.0","url":"https://agent.example/a2a"}`

// runnerWithA2ACards returns an A2ARunner whose card fetches are served by
// fetcher.
func runnerWithA2ACards(t *testing.T, cfg A2AConfig, fetcher documentFetcher) *A2ARunner {
	t.Helper()

	cfg.CLIPath = fakeScannerBin(t)
	r := NewA2ARunner(cfg)
	r.fetch = fetcher

	return r
}

func a2aCardRefEntry(url, digest string) map[string]any {
	entry := map[string]any{"type": catalogTypeA2ACard, "url": url}
	if digest != "" {
		entry["digest"] = digest
	}

	return entry
}

func TestA2ARun_ScansReferencedCards(t *testing.T) {
	t.Parallel()

	const (
		cardURL    = "https://agent.example/.well-known/agent-card.json"
		wrappedURL = "https://other.example/.well-known/agent-card.json"
	)

	fetcher := &fakeCardFetcher{bodies: map[string]string{
		cardURL:    agentCard,
		wrappedURL: `{"card_data":` + agentCard + `}`,
	}}
	r := runnerWithA2ACards(t, A2AConfig{}, fetcher)

	rec := catalogRecordWithEntries(t,
		a2aCardRefEntry(cardURL, sha256Digest(agentCard)),
		map[string]any{"type": "text/plain", "url": "https://agent.example/llms.txt"},
		a2aCardRefEntry(wrappedURL, ""),
	)

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(fetcher.calls, []string{cardURL, wrappedURL}) {
		t.Errorf("fetched %v, want only the A2A cards", fetcher.calls)
	}

	want := map[string]int{
		"/modules/0/artifact/json/entries/0": 1,
		"/modules/0/artifact/json/entries/2": 1,
	}
	if counts := scannedTargets(invocations); !maps.Equal(counts, want) {
		t.Errorf("scanned invocations per target = %v, want %v", counts, want)
	}

	if got.Skipped || got.Partial {
		t.Errorf("want a complete result, got skipped=%v partial=%v", got.Skipped, got.Partial)
	}
}

func TestA2ARun_UnusableCardsAreSkipped(t *testing.T) {
	t.Parallel()

	const (
		arrayURL   = "https://agent.example/array.json"
		emptyURL   = "https://agent.example/empty.json"
		pinnedURL  = "https://agent.example/pinned.json"
		missingURL = "https://agent.example/missing.json"
		privateURL = "https://10.0.0.1/agent-card.json"
	)

	fetcher := &fakeCardFetcher{bodies: map[string]string{
		arrayURL:  `[` + agentCard + `]`,
		emptyURL:  `{}`,
		pinnedURL: agentCard,
	}}
	r := runnerWithA2ACards(t, A2AConfig{}, fetcher)

	rec := catalogRecordWithEntries(t,
		a2aCardRefEntry(arrayURL, ""),
		a2aCardRefEntry(emptyURL, ""),
		a2aCardRefEntry(pinnedURL, sha256Digest("another card")),
		a2aCardRefEntry(missingURL, ""),
		a2aCardRefEntry(privateURL, ""),
	)

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]FailureReason{
		"/modules/0/artifact/json/entries/0": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/1": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/2": FailureEndpointURLInvalid,
		"/modules/0/artifact/json/entries/3": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/4": FailureEndpointURLInvalid,
	}
	if reasons := skippedReasons(invocations); !maps.Equal(reasons, want) || len(invocations) != len(want) {
		t.Errorf("skipped reasons = %v, want %v", reasons, want)
	}

	if slices.Contains(fetcher.calls, privateURL) {
		t.Error("a private address must be refused before it is requested")
	}

	if !got.Skipped || !got.FailureReason.IsFailure() {
		t.Errorf("want a failed result, got skipped=%v reason=%q", got.Skipped, got.FailureReason)
	}
}

func TestA2ARun_ModuleCardWithUnusableReferenceIsPartial(t *testing.T) {
	t.Parallel()

	r := runnerWithA2ACards(t, A2AConfig{}, &fakeCardFetcher{})

	rec := recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name": "integration/a2a",
				"data": map[string]any{"card_data": map[string]any{"name": "burger_seller_agent"}},
			},
			map[string]any{
				"name": aiCatalogModuleName,
				"artifact": map[string]any{"json": map[string]any{"specVersion": "1.0", "entries": []any{
					a2aCardRefEntry("https://agent.example/missing.json", ""),
				}}},
			},
		},
	})

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	if counts := scannedTargets(invocations); counts["/modules/0"] != 1 {
		t.Errorf("want the module card scanned, got %v", counts)
	}

	if reasons := skippedReasons(invocations); reasons["/modules/1/artifact/json/entries/0"] != FailureEndpointUnreachable {
		t.Errorf("want the missing card skipped as unreachable, got %v", reasons)
	}

	if !got.Partial || got.Skipped {
		t.Errorf("want a partial result, got partial=%v skipped=%v", got.Partial, got.Skipped)
	}
}

func TestA2ARun_SharedURLFetchedOnce(t *testing.T) {
	t.Parallel()

	const cardURL = "https://agent.example/.well-known/agent-card.json"

	fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: agentCard}}
	r := runnerWithA2ACards(t, A2AConfig{}, fetcher)

	rec := catalogRecordWithEntries(t, a2aCardRefEntry(cardURL, ""), a2aCardRefEntry(cardURL, sha256Digest(agentCard)))

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	if len(fetcher.calls) != 1 {
		t.Errorf("fetched %v, want the shared URL once", fetcher.calls)
	}

	want := map[string]int{
		"/modules/0/artifact/json/entries/0": 1,
		"/modules/0/artifact/json/entries/1": 1,
	}
	if counts := scannedTargets(invocations); !maps.Equal(counts, want) {
		t.Errorf("scanned invocations per target = %v, want %v", counts, want)
	}

	if got.Skipped || got.Partial {
		t.Errorf("want a complete result, got skipped=%v partial=%v", got.Skipped, got.Partial)
	}
}

func TestA2ARun_SharedURLChecksEachDigest(t *testing.T) {
	t.Parallel()

	const cardURL = "https://agent.example/.well-known/agent-card.json"

	tests := []struct {
		name    string
		digests [2]string
		scanned string
		skipped string
	}{
		{
			name:    "first pin mismatches",
			digests: [2]string{sha256Digest("other"), sha256Digest(agentCard)},
			scanned: "/modules/0/artifact/json/entries/1",
			skipped: "/modules/0/artifact/json/entries/0",
		},
		{
			name:    "second pin mismatches",
			digests: [2]string{sha256Digest(agentCard), sha256Digest("other")},
			scanned: "/modules/0/artifact/json/entries/0",
			skipped: "/modules/0/artifact/json/entries/1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fetcher := &fakeCardFetcher{bodies: map[string]string{cardURL: agentCard}}
			r := runnerWithA2ACards(t, A2AConfig{}, fetcher)

			rec := catalogRecordWithEntries(t,
				a2aCardRefEntry(cardURL, tt.digests[0]),
				a2aCardRefEntry(cardURL, tt.digests[1]),
			)

			got, invocations, err := r.Run(context.Background(), rec)
			if err != nil {
				t.Fatal(err)
			}

			if len(fetcher.calls) != 1 {
				t.Errorf("fetched %v, want the shared URL once", fetcher.calls)
			}

			if counts := scannedTargets(invocations); counts[tt.scanned] != 1 || len(counts) != 1 {
				t.Errorf("scanned invocations per target = %v, want only %s", counts, tt.scanned)
			}

			if reasons := skippedReasons(invocations); reasons[tt.skipped] != FailureEndpointURLInvalid || len(reasons) != 1 {
				t.Errorf("skipped reasons = %v, want %s invalid", reasons, tt.skipped)
			}

			if !got.Partial || got.Skipped {
				t.Errorf("want a partial result, got partial=%v skipped=%v", got.Partial, got.Skipped)
			}
		})
	}
}

func TestA2ARun_SharedURLFetchFailureAppliesToEachEntry(t *testing.T) {
	t.Parallel()

	const cardURL = "https://agent.example/missing.json"

	fetcher := &fakeCardFetcher{}
	r := runnerWithA2ACards(t, A2AConfig{}, fetcher)

	rec := catalogRecordWithEntries(t,
		a2aCardRefEntry(cardURL, ""),
		a2aCardRefEntry(cardURL, sha256Digest(agentCard)),
	)

	got, invocations, err := r.Run(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}

	if len(fetcher.calls) != 1 {
		t.Errorf("fetched %v, want the shared URL once", fetcher.calls)
	}

	want := map[string]FailureReason{
		"/modules/0/artifact/json/entries/0": FailureEndpointUnreachable,
		"/modules/0/artifact/json/entries/1": FailureEndpointUnreachable,
	}
	if reasons := skippedReasons(invocations); !maps.Equal(reasons, want) || len(invocations) != len(want) {
		t.Errorf("skipped reasons = %v, want %v", reasons, want)
	}

	if !got.Skipped || !got.FailureReason.IsFailure() {
		t.Errorf("want a failed result, got skipped=%v reason=%q", got.Skipped, got.FailureReason)
	}
}

func TestA2ARun_DisableURLFetch(t *testing.T) {
	t.Parallel()

	fetcher := &fakeCardFetcher{}
	r := runnerWithA2ACards(t, A2AConfig{DisableURLFetch: true}, fetcher)

	got, _, err := r.Run(context.Background(), catalogRecordWithEntries(t, a2aCardRefEntry("https://agent.example/agent-card.json", "")))
	if err != nil {
		t.Fatal(err)
	}

	if len(fetcher.calls) != 0 {
		t.Errorf("fetched %v with URL fetching disabled", fetcher.calls)
	}

	if !got.Skipped || got.FailureReason != FailureArtifactMissing {
		t.Errorf("want the record reported as carrying no card, got skipped=%v reason=%q", got.Skipped, got.FailureReason)
	}
}
