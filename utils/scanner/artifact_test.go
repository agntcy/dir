// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"encoding/base64"
	"maps"
	"slices"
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
