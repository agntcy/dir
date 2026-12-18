// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// catalogRecord builds a record whose second module is an AI Catalog carrying
// document as embedded json. The first module is a plain MCP module, so entry
// targets are checked against a module index other than zero.
func catalogRecord(t *testing.T, document map[string]any) *corev1.Record {
	t.Helper()

	return recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name": "integration/mcp",
				"data": map[string]any{"connections": []any{
					map[string]any{"type": "streamable-http", "url": "https://module.example/mcp"},
				}},
			},
			map[string]any{
				"name":     aiCatalogModuleName,
				"artifact": map[string]any{"json": document},
			},
		},
	})
}

func recordFromMap(t *testing.T, fields map[string]any) *corev1.Record {
	t.Helper()

	data, err := structpb.NewStruct(fields)
	if err != nil {
		t.Fatalf("structpb.NewStruct: %v", err)
	}

	return &corev1.Record{Data: data}
}

func catalogTargets(entries []catalogEntry) []string {
	targets := make([]string, len(entries))
	for i, entry := range entries {
		targets[i] = entry.target
	}

	return targets
}

func TestRecordCatalogEntries_InlineEntriesOfRequestedType(t *testing.T) {
	t.Parallel()

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"identifier": "a", "type": catalogTypeA2ACard, "data": map[string]any{"name": "a"}},
			map[string]any{"identifier": "b", "type": catalogTypeA2ACard, "url": "https://example.com/card.json"},
			map[string]any{"identifier": "c", "type": catalogTypeMCPCard, "data": map[string]any{"name": "c"}},
			map[string]any{"identifier": "d", "type": "application/ai-catalog+json", "data": map[string]any{
				"specVersion": "1.0",
				"entries": []any{
					map[string]any{"identifier": "nested", "type": catalogTypeA2ACard, "data": map[string]any{"name": "nested"}},
				},
			}},
			map[string]any{"identifier": "e", "type": catalogTypeA2ACard, "data": nil},
			map[string]any{"identifier": "f", "type": catalogTypeA2ACard, "data": map[string]any{"name": "f"}},
		},
	})

	got := catalogTargets(recordCatalogEntries(rec, catalogTypeA2ACard))
	// A sub-catalog's entries are scanned with the catalog's, under the sub-catalog's entry.
	want := []string{"/modules/1/artifact/json/entries/0", "/modules/1/artifact/json/entries/3/data/entries/0", "/modules/1/artifact/json/entries/5"}

	if !slices.Equal(got, want) {
		t.Errorf("targets = %v, want %v (url and null-data entries are not scanned)", got, want)
	}
}

func TestRecordCatalogEntries_DocumentInArtifactData(t *testing.T) {
	t.Parallel()

	document, err := json.Marshal(map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"identifier": "a", "type": catalogTypeMCPCard, "data": map[string]any{"name": "a"}},
		},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	rec := recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name":     aiCatalogModuleName,
				"artifact": map[string]any{"data": base64.StdEncoding.EncodeToString(document)},
			},
		},
	})

	got := catalogTargets(recordCatalogEntries(rec, catalogTypeMCPCard))
	want := []string{"/modules/0/artifact/data/entries/0"}

	if !slices.Equal(got, want) {
		t.Errorf("targets = %v, want %v", got, want)
	}
}

func TestRecordCatalogReferences_URLOnlyEntriesOfRequestedType(t *testing.T) {
	t.Parallel()

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"type": catalogTypeMCPCard, "url": "https://a.example/card.json", "digest": "sha256:aa"},
			// Inline data wins over the url, so this is an entry, not a reference.
			map[string]any{"type": catalogTypeMCPCard, "url": "https://b.example/card.json", "data": map[string]any{"name": "b"}},
			map[string]any{"type": catalogTypeA2ACard, "url": "https://c.example/agent.json"},
			map[string]any{"type": catalogTypeMCPCard, "url": "https://d.example/card.json", "data": nil},
			map[string]any{"type": catalogTypeMCPCard},
		},
	})

	got := recordCatalogReferences(rec, catalogTypeMCPCard)
	want := []catalogReference{
		{target: "/modules/1/artifact/json/entries/0", url: "https://a.example/card.json", digest: "sha256:aa"},
		{target: "/modules/1/artifact/json/entries/3", url: "https://d.example/card.json"},
	}

	if !slices.Equal(got, want) {
		t.Errorf("references = %+v, want %+v", got, want)
	}
}

func TestRecordCatalogEntries_URLOnlyArtifactHasNoEntries(t *testing.T) {
	t.Parallel()

	rec := recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name":     aiCatalogModuleName,
				"artifact": map[string]any{"urls": []any{"https://example.com/.well-known/ai-catalog.json"}},
			},
		},
	})

	if got := recordCatalogEntries(rec, catalogTypeMCPCard); len(got) != 0 {
		t.Errorf("a catalog that is only referenced by url is not fetched, got %v", catalogTargets(got))
	}
}

func TestLocateEndpoints_CatalogMCPEntries(t *testing.T) {
	t.Parallel()

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			// MCP server card shape.
			map[string]any{"identifier": "card", "type": catalogTypeMCPCard, "data": map[string]any{
				"remotes": []any{
					map[string]any{"type": "streamable-http", "url": "https://card.example/mcp"},
					map[string]any{"type": "streamable-http", "url": "https://module.example/mcp"},
				},
			}},
			// Directory's projection of an MCP module, typed as the registry server.json it is.
			map[string]any{"identifier": "projected", "type": catalogTypeMCPServer, "data": map[string]any{
				"connections": []any{
					map[string]any{"type": "stdio", "command": "server"},
					map[string]any{"type": "sse", "url": "https://projected.example/sse"},
				},
			}},
		},
	})

	got := locateEndpoints(rec)
	want := []locatedEndpoint{
		{url: "https://module.example/mcp", target: "/modules/0"},
		{url: "https://card.example/mcp", target: "/modules/1/artifact/json/entries/0"},
		{url: "https://module.example/mcp", target: "/modules/1/artifact/json/entries/0"},
		{url: "https://projected.example/sse", target: "/modules/1/artifact/json/entries/1"},
	}

	if !slices.Equal(got, want) {
		t.Errorf("located = %+v, want %+v (a URL is kept for each target that declares it)", got, want)
	}
}

func TestLocateA2ACards_ModuleCardThenEntries(t *testing.T) {
	t.Parallel()

	rec := recordFromMap(t, map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name": aiCatalogModuleName,
				"artifact": map[string]any{"json": map[string]any{
					"specVersion": "1.0",
					"entries": []any{
						map[string]any{"identifier": "card", "type": catalogTypeA2ACard, "data": map[string]any{"name": "entry-card"}},
						map[string]any{"identifier": "projected", "type": catalogTypeA2ACard, "data": map[string]any{
							"card_data": map[string]any{"name": "projected-card"},
						}},
					},
				}},
			},
			map[string]any{
				"name": "integration/a2a",
				"data": map[string]any{"card_data": map[string]any{"name": "module-card"}},
			},
		},
	})

	cards := locateA2ACards(rec)

	type found struct{ target, name string }

	got := make([]found, len(cards))
	for i, card := range cards {
		name, _ := card.card["name"].(string)
		got[i] = found{card.target, name}
	}

	want := []found{
		{"/modules/1", "module-card"},
		{"/modules/0/artifact/json/entries/0", "entry-card"},
		{"/modules/0/artifact/json/entries/1", "projected-card"},
	}

	if !slices.Equal(got, want) {
		t.Errorf("cards = %+v, want %+v", got, want)
	}
}

func TestLocateSkillArtifacts_CatalogEntries(t *testing.T) {
	t.Parallel()

	const markdown = "---\nname: entry\n---\n"

	bundle := []byte{0x1f, 0x8b, 0x08}

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"identifier": "md", "type": catalogTypeSkillMD, "data": markdown},
			map[string]any{"identifier": "gz", "type": catalogTypeSkillGzip, "data": base64.StdEncoding.EncodeToString(bundle)},
			map[string]any{"identifier": "bad", "type": catalogTypeSkillGzip, "data": "not base64!"},
			map[string]any{"identifier": "manifest", "type": catalogTypeSkillMD, "data": map[string]any{"name": "no content"}},
		},
	})

	got := locateSkillArtifacts(rec)
	if len(got) != 2 {
		t.Fatalf("want 2 skills (undecodable and non-string data have no content), got %d", len(got))
	}

	if got[0].target != "/modules/1/artifact/json/entries/0" || string(got[0].raw) != markdown {
		t.Errorf("markdown entry = %q %q", got[0].target, got[0].raw)
	}

	if got[1].target != "/modules/1/artifact/json/entries/1" || !slices.Equal(got[1].raw, bundle) {
		t.Errorf("gzip entry = %q %v", got[1].target, got[1].raw)
	}
}

func TestA2ARunner_Run_ScansCatalogEntries(t *testing.T) {
	t.Parallel()

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"identifier": "one", "type": catalogTypeA2ACard, "data": map[string]any{"name": "one"}},
			map[string]any{"identifier": "two", "type": catalogTypeA2ACard, "data": map[string]any{"name": "two"}},
		},
	})

	got, invocations, err := NewA2ARunner(A2AConfig{CLIPath: fakeScannerBin(t)}).Run(t.Context(), rec)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got.Skipped || !got.Safe {
		t.Errorf("verdict = %+v", got)
	}

	want := []string{"/modules/1/artifact/json/entries/0", "/modules/1/artifact/json/entries/1"}

	gotTargets := make([]string, len(invocations))
	for i, invocation := range invocations {
		gotTargets[i] = invocation.Target

		if invocation.Command == "" {
			t.Errorf("invocation %d has no command", i)
		}
	}

	if !slices.Equal(gotTargets, want) {
		t.Errorf("targets = %v, want %v", gotTargets, want)
	}
}

func TestScanTargets_OneTargetFails(t *testing.T) {
	t.Parallel()

	got, invocations, err := scanTargets(context.Background(), []string{"/modules/0", "/modules/1"}, func(i int) (*ScanResult, error) {
		if i == 1 {
			return nil, errors.New("boom")
		}

		return &ScanResult{Safe: true}, nil
	})
	if err != nil {
		t.Fatalf("one failing target must not fail the run: %v", err)
	}

	if !got.Partial || got.Skipped {
		t.Errorf("verdict should be partial, got %+v", got)
	}

	if len(invocations) != 2 {
		t.Fatalf("invocations = %d, want 2", len(invocations))
	}

	failed := invocations[1]
	if failed.Target != "/modules/1" || !failed.Skipped || failed.SkippedReason != "boom" || failed.FailureReason != FailureScannerFailed {
		t.Errorf("failed invocation = %+v", failed)
	}

	if invocations[0].Target != "/modules/0" || invocations[0].Skipped {
		t.Errorf("completed invocation = %+v", invocations[0])
	}
}

func TestScanTargets_EveryTargetFails(t *testing.T) {
	t.Parallel()

	errA, errB := errors.New("a"), errors.New("b")

	_, invocations, err := scanTargets(context.Background(), []string{"x", "y"}, func(i int) (*ScanResult, error) {
		return nil, []error{errA, errB}[i]
	})
	if !errors.Is(err, errA) || !errors.Is(err, errB) {
		t.Fatalf("want both errors, got %v", err)
	}

	if invocations != nil {
		t.Errorf("an errored run returns no invocations, got %d", len(invocations))
	}
}

func TestCatalogEntryNames(t *testing.T) {
	t.Parallel()

	rec := catalogRecord(t, map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"identifier": "urn:example:weather", "version": "1.2.0", "type": catalogTypeMCPCard, "data": map[string]any{"name": "weather"}},
			map[string]any{"identifier": "urn:example:cards", "type": catalogTypeA2ACard, "url": "https://example.com/card.json", "digest": "sha256:abc"},
			map[string]any{"type": catalogTypeMCPCard, "data": map[string]any{"name": "nameless"}},
			map[string]any{"identifier": "urn:example:outer", "type": "application/ai-catalog+json", "data": map[string]any{
				"entries": []any{
					map[string]any{"identifier": "urn:example:nested", "type": catalogTypeMCPCard, "data": map[string]any{"name": "nested"}},
				},
			}},
		},
	})

	got := CatalogEntryNames(rec)
	outer := CatalogEntryName{Identifier: "urn:example:outer"}
	want := map[string]CatalogEntryName{
		"/modules/1/artifact/json/entries/0": {Identifier: "urn:example:weather", Version: "1.2.0"},
		"/modules/1/artifact/json/entries/1": {Identifier: "urn:example:cards", Digest: "sha256:abc"},
		"/modules/1/artifact/json/entries/3": outer,
		// A sub-catalog's entry, named under the sub-catalog's.
		"/modules/1/artifact/json/entries/3/data/entries/0": {Identifier: "urn:example:nested", SubCatalog: &outer},
	}

	if len(got) != len(want) {
		t.Fatalf("names = %+v, want %+v", got, want)
	}

	for target, name := range want {
		if !reflect.DeepEqual(got[target], name) {
			t.Errorf("target %s = %+v, want %+v", target, got[target], name)
		}
	}
}

func TestCatalogEntryNames_FirstEntriesOnly(t *testing.T) {
	t.Parallel()

	entries := func(prefix string, n int) []any {
		out := make([]any, 0, n)
		for i := range n {
			out = append(out, map[string]any{"identifier": fmt.Sprintf("urn:example:%s-%d", prefix, i), "type": catalogTypeMCPCard, "data": map[string]any{"name": "x"}})
		}

		return out
	}

	// The first entry is a sub-catalog; both list more entries than a scan reads.
	root := entries("root", maxCatalogEntries+5)
	root[0] = map[string]any{"identifier": "urn:example:sub", "type": catalogTypeCatalog, "data": map[string]any{"entries": entries("sub", maxCatalogEntries+5)}}

	got := CatalogEntryNames(catalogRecord(t, map[string]any{"specVersion": "1.0", "entries": root}))

	const base = "/modules/1/artifact/json/entries/"

	if len(got) != 2*maxCatalogEntries {
		t.Errorf("want %d names, the first %d of the catalog and of its sub-catalog, got %d", 2*maxCatalogEntries, maxCatalogEntries, len(got))
	}

	for _, target := range []string{base + "19", base + "0/data/entries/19"} {
		if _, ok := got[target]; !ok {
			t.Errorf("want %s read", target)
		}
	}

	for _, target := range []string{base + "20", base + "0/data/entries/20"} {
		if _, ok := got[target]; ok {
			t.Errorf("want %s, past the cap, not read", target)
		}
	}
}
