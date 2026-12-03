// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestCatalogTargets_InlineServerCard(t *testing.T) {
	t.Parallel()

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"data": map[string]any{
					"remotes": []any{
						map[string]any{"type": "streamable-http", "url": "https://weather.example.com/mcp"},
						map[string]any{"type": "stdio", "command": "npx"},
					},
					"repository": map[string]any{
						"url":       "https://github.com/example/weather",
						"subfolder": "server",
					},
				},
			},
			map[string]any{
				"type": "application/a2a-agent-card+json",
				"data": map[string]any{"name": "ignored"},
			},
		},
	}

	got := NewMCPRunner(MCPConfig{}).catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 1 || got.endpoints[0] != "https://weather.example.com/mcp" {
		t.Fatalf("endpoints = %#v", got.endpoints)
	}

	if len(got.sources) != 1 || got.sources[0].repoURL != "https://github.com/example/weather" || got.sources[0].subfolder != "server" || !got.sources[0].remote {
		t.Fatalf("sources = %#v", got.sources)
	}

	if len(got.problems) != 0 {
		t.Fatalf("problems = %#v", got.problems)
	}
}

func TestCatalogTargets_OASFConnectionsAndRejectedURL(t *testing.T) {
	t.Parallel()

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"data": map[string]any{
					"connections": []any{
						map[string]any{"type": "sse", "url": "https://ok.example.com/mcp"},
						map[string]any{"type": "streamable-http", "url": "https://user:secret@ok.example.com/mcp"}, //nolint:gosec // G101: fixture URL; the test asserts this credential is rejected and not recorded
					},
					"repository": map[string]any{"url": "file:///tmp/server"},
				},
			},
		},
	}

	got := NewMCPRunner(MCPConfig{}).catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 1 || got.endpoints[0] != "https://ok.example.com/mcp" {
		t.Fatalf("endpoints = %#v", got.endpoints)
	}

	if len(got.sources) != 0 {
		t.Fatalf("file repository must not be cloned, got %#v", got.sources)
	}

	joined := problemText(got.problems)
	if strings.Contains(joined, "secret") {
		t.Fatalf("userinfo leaked into the result: %s", joined)
	}

	if !strings.Contains(joined, "userinfo") || !strings.Contains(joined, "file") {
		t.Fatalf("want the rejected endpoint and repository recorded, got %s", joined)
	}
}

func TestCatalogTargets_NestedCatalogAndDepthLimit(t *testing.T) {
	t.Parallel()

	// root (depth 0) -> three nested catalogs. The card at depth 3 is scanned.
	// A further nested catalog is past the limit, so its card is not.
	deep := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"data": map[string]any{
					"remotes": []any{map[string]any{"type": "sse", "url": "https://too-deep.example.com/mcp"}},
				},
			},
		},
	}

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"data": map[string]any{
					"remotes": []any{map[string]any{"type": "sse", "url": "https://nested.example.com/mcp"}},
				},
			},
			map[string]any{"type": "application/ai-catalog+json", "data": deep},
		},
	}

	// Wrap the card's catalog three more times so the reachable card sits at depth 3
	// and `deep` sits at depth 4.
	for range 3 {
		doc = map[string]any{
			"specVersion": "1.0",
			"entries": []any{
				map[string]any{"type": "application/ai-catalog+json", "data": doc},
			},
		}
	}

	got := NewMCPRunner(MCPConfig{}).catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 1 || got.endpoints[0] != "https://nested.example.com/mcp" {
		t.Fatalf("endpoints = %#v", got.endpoints)
	}

	if len(got.notices) == 0 {
		t.Fatal("want a notice that nesting was cut off")
	}
}

func TestCatalogTargets_EmbeddedBytes(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"specVersion":"1.0","entries":[{"type":"application/mcp-server-card+json","data":{"remotes":[{"type":"streamable-http","url":"https://bytes.example.com/mcp"}]}}]}`)

	got := NewMCPRunner(MCPConfig{}).catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"data":       raw,
	}))

	if len(got.endpoints) != 1 || got.endpoints[0] != "https://bytes.example.com/mcp" {
		t.Fatalf("endpoints = %#v, problems = %#v", got.endpoints, got.problems)
	}
}

func TestCatalogTargets_IgnoresOtherModules(t *testing.T) {
	t.Parallel()

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.0.0",
		"modules": []any{
			map[string]any{
				"name": "integration/mcp",
				"artifact": map[string]any{
					"media_type": "application/ai-catalog+json",
					"json": map[string]any{
						"entries": []any{
							map[string]any{
								"type": "application/mcp-server-card+json",
								"data": map[string]any{
									"remotes": []any{map[string]any{"type": "sse", "url": "https://nope.example.com/mcp"}},
								},
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("structpb.NewStruct: %v", err)
	}

	got := NewMCPRunner(MCPConfig{}).catalogTargets(context.Background(), &corev1.Record{Data: data})
	if len(got.endpoints) != 0 || len(got.sources) != 0 || len(got.problems) != 0 {
		t.Fatalf("a non-catalog module must not be read as a catalog: %#v", got)
	}
}

func TestCatalogTargets_FetchesLinkedCard(t *testing.T) {
	t.Parallel()

	card := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/mcp-server-card+json")
		fmt.Fprint(w, `{"remotes":[{"type":"streamable-http","url":"https://ok.example.com/mcp"}],"repository":{"url":"https://github.com/example/weather"}}`)
	}))
	t.Cleanup(card.Close)

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"url":  card.URL,
			},
		},
	}

	runner := NewMCPRunner(MCPConfig{AllowPrivateEndpoints: true, AllowInsecureTransport: true})
	got := runner.catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 1 || got.endpoints[0] != "https://ok.example.com/mcp" {
		t.Fatalf("endpoints = %#v, problems = %#v", got.endpoints, problemText(got.problems))
	}

	if len(got.sources) != 1 || got.sources[0].repoURL != "https://github.com/example/weather" {
		t.Fatalf("sources = %#v", got.sources)
	}
}

func TestCatalogTargets_RejectsRedirectToMetadata(t *testing.T) {
	t.Parallel()

	// allowPrivate is on so the test server on loopback can be reached. A
	// redirect that adds userinfo is still refused, and the secret must not
	// be dialed or recorded.
	card := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := "http://user:secret@" + r.Host + "/stolen"
		http.Redirect(w, r, target, http.StatusFound) //nolint:gosec // G710: the fixture redirects at a credentialed URL so the client can be shown to refuse it
	}))
	t.Cleanup(card.Close)

	doc := map[string]any{
		"specVersion": "1.0",
		"entries":     []any{map[string]any{"type": "application/mcp-server-card+json", "url": card.URL}},
	}

	runner := NewMCPRunner(MCPConfig{AllowPrivateEndpoints: true, AllowInsecureTransport: true})
	got := runner.catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 0 {
		t.Fatalf("redirect target must not be scanned, endpoints = %#v", got.endpoints)
	}

	if len(got.problems) != 1 || got.problems[0].FailureReason != FailureEndpointURLInvalid {
		t.Fatalf("problems = %#v", got.problems)
	}

	if strings.Contains(problemText(got.problems), "secret") {
		t.Fatalf("userinfo leaked into the result: %s", problemText(got.problems))
	}
}

func TestCatalogTargets_RejectsHTMLAndOversize(t *testing.T) {
	t.Parallel()

	htmlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html>not a card</html>")
	}))
	t.Cleanup(htmlSrv.Close)

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/mcp-server-card+json")
		fmt.Fprint(w, `{"pad":"`+strings.Repeat("a", maxCatalogDocumentBytes)+`"}`)
	}))
	t.Cleanup(big.Close)

	runner := NewMCPRunner(MCPConfig{AllowPrivateEndpoints: true, AllowInsecureTransport: true})

	for _, rawURL := range []string{htmlSrv.URL, big.URL} {
		doc := map[string]any{
			"specVersion": "1.0",
			"entries":     []any{map[string]any{"type": "application/mcp-server-card+json", "url": rawURL}},
		}

		got := runner.catalogTargets(context.Background(), catalogRecord(t, map[string]any{
			"media_type": "application/ai-catalog+json",
			"json":       doc,
		}))

		if len(got.endpoints) != 0 || len(got.problems) != 1 || got.problems[0].FailureReason != FailureEndpointUnreachable {
			t.Fatalf("%s: endpoints=%#v problems=%s", rawURL, got.endpoints, problemText(got.problems))
		}
	}
}

func TestCatalogTargets_FetchCap(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"remotes":[{"type":"sse","url":"https://ok.example.com/mcp"}]}`)
	}))
	t.Cleanup(srv.Close)

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{"type": "application/mcp-server-card+json", "url": srv.URL + "/one"},
			map[string]any{"type": "application/mcp-server-card+json", "url": srv.URL + "/two"},
		},
	}

	runner := NewMCPRunner(MCPConfig{
		AllowPrivateEndpoints:  true,
		AllowInsecureTransport: true,
		MaxEndpointsPerRecord:  1,
	})

	got := runner.catalogTargets(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))

	if len(got.endpoints) != 1 {
		t.Fatalf("want the one fetched card, endpoints = %#v problems = %s", got.endpoints, problemText(got.problems))
	}

	if len(got.notices) == 0 {
		t.Fatal("want a notice that the fetch cap stopped the walk")
	}
}

func TestDialAddrFor_RejectsMixedAnswers(t *testing.T) {
	t.Parallel()

	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("8.8.8.8"),
			netip.MustParseAddr("10.1.2.3"),
		}, nil
	}

	if _, err := dialAddrFor(context.Background(), "cards.example.com", "443", false, lookup); err == nil {
		t.Fatal("want a name that also resolves to a reserved address to be rejected")
	}

	got, err := dialAddrFor(context.Background(), "8.8.8.8", "443", false, lookup)
	if err != nil {
		t.Fatalf("public literal: %v", err)
	}

	if got != "8.8.8.8:443" {
		t.Fatalf("dial address = %s", got)
	}
}

func TestMCPRunner_Run_CatalogCardIsScanned(t *testing.T) {
	clearAnalyzerCredentials(t)

	doc := map[string]any{
		"specVersion": "1.0",
		"entries": []any{
			map[string]any{
				"type": "application/mcp-server-card+json",
				"data": map[string]any{
					"remotes": []any{
						map[string]any{"type": "streamable-http", "url": "https://ok.example.com/mcp"},
					},
				},
			},
		},
	}

	runner := NewMCPRunner(MCPConfig{CLIPath: fakeCLIPath(t)})

	got, err := runner.Run(context.Background(), catalogRecord(t, map[string]any{
		"media_type": "application/ai-catalog+json",
		"json":       doc,
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(got.Findings) == 0 {
		t.Fatal("want findings from the catalog card's endpoint")
	}

	for _, finding := range got.Findings {
		if !strings.Contains(finding.Message, "ok.example.com") {
			t.Errorf("finding %q does not name the card's endpoint", finding.Message)
		}
	}
}

func catalogRecord(t *testing.T, artifact map[string]any) *corev1.Record {
	t.Helper()

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.0.0",
		"name":           "example/catalog",
		"version":        "1.0.0",
		"modules": []any{
			map[string]any{
				"name":     "integration/ai_catalog",
				"data":     map[string]any{"spec_version": "1.0"},
				"artifact": artifact,
			},
		},
	})
	if err != nil {
		t.Fatalf("structpb.NewStruct: %v", err)
	}

	return &corev1.Record{Data: data}
}

func problemText(problems []*ScanResult) string {
	var b strings.Builder

	for _, problem := range problems {
		b.WriteString(problem.SkippedReason)
		b.WriteString("\n")
	}

	return b.String()
}
