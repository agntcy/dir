// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	corev1 "github.com/agntcy/dir/api/core/v1"
)

// artifactRecord builds an OASF 1.2.0 record with one module named name,
// holding data, if any, and artifact.
func artifactRecord(t *testing.T, name string, data, artifact map[string]any) *corev1.Record {
	t.Helper()

	module := map[string]any{"name": name, "artifact": artifact}
	if data != nil {
		module["data"] = data
	}

	return recordFromMap(t, map[string]any{"schema_version": "1.2.0", "modules": []any{module}})
}

// linkedArtifact is an artifact that links payload from urls without
// embedding it.
func linkedArtifact(payload string, urls ...string) map[string]any {
	links := make([]any, len(urls))
	for i, u := range urls {
		links[i] = u
	}

	return map[string]any{"digest": sha256Digest(payload), "size": len(payload), "urls": links}
}

func embeddedArtifact(payload string) map[string]any {
	return map[string]any{"data": base64.StdEncoding.EncodeToString([]byte(payload))}
}

func TestExtractA2ACard_ModuleArtifactFirst(t *testing.T) {
	t.Parallel()

	data := map[string]any{"card_data": map[string]any{"name": "card-data"}}

	tests := map[string]struct {
		artifact map[string]any
		want     string
	}{
		"embedded data": {artifact: embeddedArtifact(agentCard), want: "burger_seller_agent"},
		"embedded json": {artifact: map[string]any{"json": map[string]any{"name": "json-card"}}, want: "json-card"},
		// card_data is only for records without an artifact.
		"linked only": {artifact: linkedArtifact(agentCard, "https://agent.example/card.json"), want: ""},
		"no payload":  {artifact: map[string]any{"media_type": "application/json"}, want: "card-data"},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			card, target, ok := extractA2ACard(artifactRecord(t, a2aModuleName, data, tt.artifact))

			got, _ := card["name"].(string)
			if got != tt.want || ok != (tt.want != "") || (ok && target != "/modules/0") {
				t.Errorf("extractA2ACard = %q at %q (found %v), want %q at /modules/0", got, target, ok, tt.want)
			}
		})
	}
}

func TestA2ARun_LinkedModuleCard(t *testing.T) {
	t.Parallel()

	const (
		mirrorURL = "https://mirror.example/agent-card.json"
		cardURL   = "https://agent.example/agent-card.json"
		stale     = `{"name":"stale"}`
	)

	tests := map[string]struct {
		cfg        A2AConfig
		bodies     map[string]string
		wantCalls  []string
		wantReason FailureReason
	}{
		"first matching url is scanned": {
			bodies:    map[string]string{mirrorURL: stale, cardURL: agentCard},
			wantCalls: []string{mirrorURL, cardURL},
		},
		"no url matches the digest": {
			bodies:     map[string]string{mirrorURL: stale, cardURL: stale},
			wantCalls:  []string{mirrorURL, cardURL},
			wantReason: FailureEndpointURLInvalid,
		},
		"fetch disabled": {
			cfg:        A2AConfig{DisableURLFetch: true},
			bodies:     map[string]string{mirrorURL: agentCard, cardURL: agentCard},
			wantReason: FailureArtifactMissing,
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			fetcher := &fakeCardFetcher{bodies: tt.bodies}
			r := runnerWithA2ACards(t, tt.cfg, fetcher)

			got, invocations, err := r.Run(context.Background(), artifactRecord(t, a2aModuleName, nil, linkedArtifact(agentCard, mirrorURL, cardURL)))
			if err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(fetcher.calls, tt.wantCalls) {
				t.Errorf("fetched %v, want %v", fetcher.calls, tt.wantCalls)
			}

			if tt.wantReason != FailureNone {
				if !got.Skipped || got.FailureReason != tt.wantReason {
					t.Errorf("want a skip with reason %q, got skipped=%v reason=%q", tt.wantReason, got.Skipped, got.FailureReason)
				}

				return
			}

			if counts := scannedTargets(invocations); !maps.Equal(counts, map[string]int{"/modules/0": 1}) || got.Skipped {
				t.Errorf("want the module card scanned once, got %v skipped=%v", counts, got.Skipped)
			}
		})
	}
}

func TestMCP_ModuleServerJSONFirst(t *testing.T) {
	t.Parallel()

	const (
		serverURL = "https://registry.example/server.json"
		remote    = "https://remote.example/mcp"
		server    = `{"name":"io.example/server","repository":{"url":"https://github.com/example/server","subfolder":"src"},` +
			`"remotes":[{"type":"streamable-http","url":"` + remote + `"}]}`
	)

	// Module data still indexes the connections; the server.json is what is scanned.
	data := map[string]any{"connections": []any{map[string]any{"type": "streamable-http", "url": "https://data.example/mcp"}}}

	tests := map[string]struct {
		artifact      map[string]any
		wantSubfolder string
	}{
		"embedded": {artifact: embeddedArtifact(server), wantSubfolder: "src"},
		// The source scan fetches nothing, so it cannot see a linked subfolder.
		"linked": {artifact: linkedArtifact(server, serverURL)},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := artifactRecord(t, mcpModuleName, data, tt.artifact)
			r := runnerWithCards(t, MCPConfig{}, &fakeCardFetcher{bodies: map[string]string{serverURL: server}})

			_, invocations := r.runEndpointScan(context.Background(), rec)

			if counts := scannedTargets(invocations); !maps.Equal(counts, map[string]int{"/modules/0": len(endpointSubcommands)}) {
				t.Errorf("scanned invocations per target = %v, want the module's remote", counts)
			}

			for _, inv := range invocations {
				if !slices.Equal(inv.Args, []string{remote}) {
					t.Errorf("scanned %v, want the server.json remote %s", inv.Args, remote)
				}
			}

			if _, subfolder := extractSourceInfo(rec); subfolder != tt.wantSubfolder {
				t.Errorf("subfolder = %q, want %q", subfolder, tt.wantSubfolder)
			}
		})
	}
}

func TestSkillRun_LinkedModuleSkill(t *testing.T) {
	t.Parallel()

	const skillURL = "https://skills.example/pdf/SKILL.md"

	fetcher := &fakeCardFetcher{bodies: map[string]string{skillURL: skillMD}}
	r := runnerWithSkills(t, SkillConfig{}, fetcher)

	got, invocations, err := r.Run(context.Background(), artifactRecord(t, agentSkillsModuleName, nil, linkedArtifact(skillMD, skillURL)))
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(fetcher.calls, []string{skillURL}) {
		t.Errorf("fetched %v, want the linked SKILL.md", fetcher.calls)
	}

	if len(invocations) != 1 || invocations[0].Skipped || invocations[0].Target != "/modules/0" {
		t.Fatalf("want the module skill scanned once at /modules/0, got %+v", invocations)
	}

	if got.Skipped || got.Partial {
		t.Errorf("want a complete result, got skipped=%v partial=%v", got.Skipped, got.Partial)
	}
}

// A linked AI Catalog is fetched and checked once, so its entries are named
// and scanned as an embedded catalog's are.
func TestEmbedLinkedCatalog(t *testing.T) {
	t.Parallel()

	const (
		catalogURL = "https://acme.example/.well-known/ai-catalog.json"
		entry      = "/modules/0/artifact/data/entries/0"
	)

	document := `{"specVersion":"1.0","entries":[{"identifier":"urn:acme:agent","version":"1.0.0","type":"` +
		catalogTypeA2ACard + `","data":` + agentCard + `}]}`

	tests := map[string]struct {
		body    string
		wantErr bool
	}{
		"matching digest": {body: document},
		"digest mismatch": {body: document + " ", wantErr: true},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			record := artifactRecord(t, aiCatalogModuleName, nil, linkedArtifact(document, catalogURL))

			got, err := embedLinkedCatalog(context.Background(), &fakeCardFetcher{bodies: map[string]string{catalogURL: tt.body}}, record, false, false)
			if tt.wantErr {
				if err == nil || got != record || CatalogEntryNames(got) != nil {
					t.Errorf("want the record unchanged and an error, got err=%v names=%v", err, CatalogEntryNames(got))
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if name := CatalogEntryNames(got)[entry]; name != (CatalogEntryName{Identifier: "urn:acme:agent", Version: "1.0.0"}) {
				t.Errorf("entry name = %+v", name)
			}

			_, invocations, err := runnerWithA2ACards(t, A2AConfig{}, &fakeCardFetcher{}).Run(context.Background(), got)
			if err != nil {
				t.Fatal(err)
			}

			if counts := scannedTargets(invocations); counts[entry] != 1 {
				t.Errorf("want the linked catalog's entry scanned once, got %v", counts)
			}
		})
	}
}

// A sub-catalog a catalog links is fetched and checked once, so its entries
// are named, under the sub-catalog's entry, and scanned with the catalog's.
func TestEmbedSubCatalogs(t *testing.T) {
	t.Parallel()

	const (
		subURL = "https://acme.example/catalogs/tools.json"
		nested = "/modules/0/artifact/data/entries/0/data/entries/0"
	)

	sub := `{"specVersion":"1.0","entries":[{"identifier":"urn:acme:agent","version":"1.0.0","type":"` +
		catalogTypeA2ACard + `","data":` + agentCard + `}]}`
	catalog := func(digest string) string {
		return `{"specVersion":"1.0","entries":[{"identifier":"urn:acme:tools","type":"` + catalogTypeCatalog +
			`","url":"` + subURL + `","digest":"` + digest + `"}]}`
	}

	tests := map[string]struct {
		digest string
		want   bool
	}{
		"matching digest": {digest: sha256Digest(sub), want: true},
		"digest mismatch": {digest: sha256Digest(sub + " ")},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			record := artifactRecord(t, aiCatalogModuleName, nil, embeddedArtifact(catalog(tt.digest)))
			got, unusable := embedSubCatalogs(context.Background(), &fakeCardFetcher{bodies: map[string]string{subURL: sub}}, record, false, false)

			if !tt.want {
				// Not scanned, and said so: a skipped result for the sub-catalog's entry.
				if got != record || len(unusable) != 1 || unusable[0].Target != "/modules/0/artifact/data/entries/0" || !unusable[0].FailureReason.IsFailure() {
					t.Errorf("want the record unchanged and the entry skipped, got %+v", unusable)
				}

				return
			}

			if len(unusable) != 0 {
				t.Errorf("unusable = %+v", unusable)
			}

			name := CatalogEntryNames(got)[nested]
			if name.Identifier != "urn:acme:agent" || name.SubCatalog == nil || name.SubCatalog.Identifier != "urn:acme:tools" {
				t.Fatalf("sub-catalog entry name = %+v", name)
			}

			_, invocations, err := runnerWithA2ACards(t, A2AConfig{}, &fakeCardFetcher{}).Run(context.Background(), got)
			if err != nil {
				t.Fatal(err)
			}

			if counts := scannedTargets(invocations); counts[nested] != 1 {
				t.Errorf("want the sub-catalog's entry scanned once, got %v", counts)
			}
		})
	}

	// Nothing to fetch: the record is returned as is.
	plain := artifactRecord(t, aiCatalogModuleName, nil, embeddedArtifact(sub))
	if got, unusable := embedSubCatalogs(context.Background(), &fakeCardFetcher{}, plain, false, false); got != plain || unusable != nil {
		t.Error("want a catalog with no sub-catalog returned as is")
	}
}

func TestEmbedSubCatalogs_AtMostMaxSubCatalogs(t *testing.T) {
	t.Parallel()

	sub := `{"specVersion":"1.0","entries":[{"identifier":"urn:acme:agent","type":"` + catalogTypeA2ACard + `","data":` + agentCard + `}]}`
	bodies := map[string]string{}
	entries := make([]string, 0, maxSubCatalogs+2)

	for i := range maxSubCatalogs + 2 {
		url := fmt.Sprintf("https://acme.example/catalogs/%d.json", i)
		bodies[url] = sub
		entries = append(entries, `{"identifier":"urn:acme:tools-`+strconv.Itoa(i)+`","type":"`+catalogTypeCatalog+`","url":"`+url+`","digest":"`+sha256Digest(sub)+`"}`)
	}

	record := artifactRecord(t, aiCatalogModuleName, nil, embeddedArtifact(`{"specVersion":"1.0","entries":[`+strings.Join(entries, ",")+`]}`))
	fetcher := &fakeCardFetcher{bodies: bodies}

	got, unusable := embedSubCatalogs(context.Background(), fetcher, record, false, false)
	if len(unusable) != 0 {
		t.Fatalf("unusable = %+v", unusable)
	}

	if len(fetcher.calls) != maxSubCatalogs {
		t.Errorf("want the first %d sub-catalogs fetched, got %d: %v", maxSubCatalogs, len(fetcher.calls), fetcher.calls)
	}

	read := 0

	for _, name := range CatalogEntryNames(got) {
		if name.SubCatalog != nil {
			read++
		}
	}

	if read != maxSubCatalogs {
		t.Errorf("want the entries of %d sub-catalogs read, got %d", maxSubCatalogs, read)
	}
}
