// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	oasftypesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestRecordToCatalog(t *testing.T) {
	for _, tc := range []struct {
		name      string
		record    *corev1.Record
		expect    []byte
		expectErr bool
	}{
		// record with single module
		{
			name: "record with single module",
			record: corev1.New(&oasftypesv1.Record{
				Annotations: map[string]string{
					"example/annotation": "example value",
				},
				SchemaVersion: "1.0.0",
				Name:          "Test Record 1",
				Description:   "A test record with a single module.",
				Version:       "1.0.0",
				CreatedAt:     "2024-01-01T00:00:00Z",
				Modules: []*oasftypesv1.Module{
					{
						Name: "integration/mcp",
						Id:   123,
						Data: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key1": structpb.NewStringValue("value1"),
								"key2": structpb.NewNumberValue(42),
							},
						},
						Annotations: map[string]string{
							"example/module/annotation": "example module value",
						},
					},
				},
				Domains: []*oasftypesv1.Domain{
					{
						Name: "/example/domain",
					},
				},
				Skills: []*oasftypesv1.Skill{
					{
						Name: "/example/skill",
					},
				},
			}),
			expect: []byte(`{
				"identifier": "urn:air:org.agntcy:cid:baeareihpexgaj4vr5tcukj7uxnn5yrxv4kqt2tqcdn2atkqfg3tq5pahw4",
				"displayName": "Test Record 1",
				"version": "1.0.0",
				"description": "A test record with a single module.",
				"updatedAt": "2024-01-01T00:00:00Z",
				"type": "application/mcp-server-card+json",
				"data": {
					"key1": "value1",
					"key2": 42
				},
				"digest": "sha256:6b0c789d8d0fea9dd8097a0c82e2058806c9ba16a8cb00ab2e9caac1183c26ac",
				"tags": [
					"oasf:1.0.0:domains:/example/domain",
					"oasf:1.0.0:skills:/example/skill",
					"example/annotation=example value",
					"example/module/annotation=example module value"
				]
			}`),
		},
		// record with multiple modules
		{
			name: "record with multiple modules",
			record: corev1.New(&oasftypesv1.Record{
				Annotations: map[string]string{
					"example/annotation": "example value",
				},
				Authors:       []string{"Test Publisher"},
				SchemaVersion: "1.0.0",
				Name:          "Test Record 2",
				Description:   "A test record with multiple modules.",
				Version:       "2.0.0",
				CreatedAt:     "2024-02-01T00:00:00Z",
				Modules: []*oasftypesv1.Module{
					{
						Annotations: map[string]string{
							"example/module/annotation": "mcp",
						},
						Name: "integration/mcp",
						Id:   123,
						Data: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key1": structpb.NewStringValue("value1"),
							},
						},
					},
					{
						Name: "integration/a2a", // should be ignored
						Id:   456,
						Data: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key2": structpb.NewStringValue("value2"),
							},
						},
					},
				},
				Domains: []*oasftypesv1.Domain{
					{
						Name: "/example/domain2",
					},
				},
				Skills: []*oasftypesv1.Skill{
					{
						Name: "/example/skill2",
					},
				},
			}),
			expect: []byte(`{
				"identifier": "urn:air:org.agntcy:cid:baeareifgarfb5mezccohu3h7ubfsdkn37edsmqvfv2q37k4qs6nzwqk4ve",
				"displayName": "Test Record 2",
				"version": "2.0.0",
				"description": "A test record with multiple modules.",
				"updatedAt": "2024-02-01T00:00:00Z",
				"type": "application/ai-catalog+json",
				"digest": "sha256:0ee2351d37347c969ed2c6c99c61e07cc9d9c059cf7e609267cd4b3508974d62",
				"data": {
					"specVersion": "1.0",
					"entries": [
						{
							"identifier": "urn:air:org.agntcy:cid:baeareifgarfb5mezccohu3h7ubfsdkn37edsmqvfv2q37k4qs6nzwqk4ve:a2a-0",
								"displayName": "Test Record 2 - A2A",
							"type": "application/a2a-agent-card+json",
							"data": {
								"key2": "value2"
							},
							"digest": "sha256:eaca204d3418bebc72ecd59550c6cc7423f901a91cdd88a6e2a1197b293491a8"
						},
						{
							"identifier": "urn:air:org.agntcy:cid:baeareifgarfb5mezccohu3h7ubfsdkn37edsmqvfv2q37k4qs6nzwqk4ve:mcp-0",
								"displayName": "Test Record 2 - MCP",
							"type": "application/mcp-server-card+json",
							"data": {
								"key1": "value1"
							},
							"digest": "sha256:9874854240b45b4bdbf43fca6110bafce8525aedbeca5babaee0cb137d9a7868",
							"tags": [
								"example/module/annotation=mcp"
							]
						}
					]
				},
				"tags": [
					"oasf:1.0.0:domains:/example/domain2",
					"oasf:1.0.0:skills:/example/skill2",
					"example/annotation=example value"
				]
			}`),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adapter, err := tc.record.Decode()
			require.NoError(t, err)

			gotCatalog, err := RecordToCatalog(adapter)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			wantCatalog := &CatalogEntry{}
			if err := protojson.Unmarshal(tc.expect, wantCatalog); err != nil {
				t.Fatalf("invalid test expectation JSON: %v", err)
			}

			wantJSON, _ := protojson.Marshal(wantCatalog)
			gotJSON, _ := protojson.Marshal(gotCatalog)

			assert.JSONEq(t, string(wantJSON), string(gotJSON), "expected and got catalog JSON do not match")
		})
	}
}

func TestRecordToCatalog_A2AModuleProjectsTheCard(t *testing.T) {
	card := map[string]any{
		"name":    "Supplier",
		"version": "0.1.0",
		"supportedInterfaces": []any{
			map[string]any{"url": "https://agents.example.com/a2a", "protocolBinding": "JSONRPC", "protocolVersion": "1.0"},
		},
	}
	data, err := structpb.NewStruct(map[string]any{"card_data": card, "card_schema_version": "v1.0.0"})
	require.NoError(t, err)

	record := corev1.New(&oasftypesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          "supplier",
		Version:       "0.1.0",
		Modules:       []*oasftypesv1.Module{{Name: A2AModuleName, Data: data}},
	})
	adapter, err := record.Decode()
	require.NoError(t, err)

	entry, err := RecordToCatalog(adapter)
	require.NoError(t, err)

	assert.Equal(t, "application/a2a-agent-card+json", entry.GetType())
	assert.Equal(t, card, entry.GetData().GetStructValue().AsMap())
}

func TestRecordToCatalog_MCPModuleProjectsAServerCard(t *testing.T) {
	remotes := []any{map[string]any{"type": "streamable-http", "url": "https://mcp.example.com/mcp"}}
	server := map[string]any{
		"$schema":     "https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json",
		"name":        "io.example/server",
		"title":       "Example",
		"description": "An example server",
		"version":     "1.2.0",
		"packages":    []any{map[string]any{"registryType": "npm", "identifier": "@example/server"}},
		"remotes":     remotes,
	}
	data, err := structpb.NewStruct(map[string]any{
		"name":        "io.example/server",
		"connections": []any{map[string]any{"type": "streamable-http", "url": "https://mcp.example.com/mcp"}},
		"mcp_data":    server,
	})
	require.NoError(t, err)

	record := corev1.New(&oasftypesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          "io.example/server",
		Version:       "1.2.0",
		Modules:       []*oasftypesv1.Module{{Name: MCPModuleName, Data: data}},
	})
	adapter, err := record.Decode()
	require.NoError(t, err)

	entry, err := RecordToCatalog(adapter)
	require.NoError(t, err)

	assert.Equal(t, "application/mcp-server-card+json", entry.GetType())
	assert.Equal(t, map[string]any{
		"$schema":     MCPServerCardSchema,
		"name":        "io.example/server",
		"title":       "Example",
		"description": "An example server",
		"version":     "1.2.0",
		"remotes":     remotes,
	}, entry.GetData().GetStructValue().AsMap())
}

// OASF defines mcp_data as {server: <server.json>}, while the records in the
// public catalog hold the server.json directly; both give the same card. A
// module without a named server.json keeps its module data instead of an empty
// card.
func TestRecordToCatalog_MCPModuleShapes(t *testing.T) {
	t.Parallel()

	remotes := []any{map[string]any{"type": "streamable-http", "url": "https://mcp.example.com/mcp"}}
	server := map[string]any{"name": "io.example/server", "version": "1.2.0", "remotes": remotes}

	for name, tc := range map[string]struct {
		data map[string]any
		want map[string]any
	}{
		"server.json under mcp_data.server": {
			data: map[string]any{"name": "io.example/server", "mcp_data": map[string]any{"server": server}},
			want: map[string]any{"$schema": MCPServerCardSchema, "name": "io.example/server", "version": "1.2.0", "remotes": remotes},
		},
		"no server.json": {
			data: map[string]any{"name": "io.example/server", "connections": remotes},
			want: map[string]any{"name": "io.example/server", "connections": remotes},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data, err := structpb.NewStruct(tc.data)
			require.NoError(t, err)

			record := corev1.New(&oasftypesv1.Record{
				SchemaVersion: "1.0.0",
				Name:          "io.example/server",
				Version:       "1.2.0",
				Modules:       []*oasftypesv1.Module{{Name: MCPModuleName, Data: data}},
			})
			adapter, err := record.Decode()
			require.NoError(t, err)

			entry, err := RecordToCatalog(adapter)
			require.NoError(t, err)

			assert.Equal(t, "application/mcp-server-card+json", entry.GetType())
			assert.Equal(t, tc.want, entry.GetData().GetStructValue().AsMap())
		})
	}
}

func TestRecordToCatalog_AICatalogModule(t *testing.T) {
	t.Parallel()

	document := map[string]any{
		"specVersion": "1.0",
		"entries":     []any{},
	}
	payload, err := structpb.NewStruct(document)
	require.NoError(t, err)

	raw, err := json.Marshal(document)
	require.NoError(t, err)

	catalogURL := "https://example.com/.well-known/ai-catalog.json"

	for _, tc := range []struct {
		name     string
		artifact *oasftypesv1.Descriptor
		wantErr  bool
	}{
		{
			name: "embedded json",
			artifact: &oasftypesv1.Descriptor{
				MediaType: CatalogMediaType,
				Json:      payload,
			},
		},
		{
			name: "embedded bytes",
			artifact: &oasftypesv1.Descriptor{
				MediaType: CatalogMediaType,
				Data:      raw,
			},
		},
		{
			name: "embedded json preferred over url",
			artifact: &oasftypesv1.Descriptor{
				MediaType: CatalogMediaType,
				Json:      payload,
				Urls:      []string{catalogURL},
			},
		},
		{
			name:    "module data without an artifact",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			record := corev1.New(&oasftypesv1.Record{
				SchemaVersion: "1.0.0",
				Name:          "Catalog",
				Description:   "A stored catalog",
				Version:       "1.0.0",
				CreatedAt:     "2024-01-01T00:00:00Z",
				Authors:       []string{"publisher"},
				Skills: []*oasftypesv1.Skill{{
					Name: "example/skill",
				}},
				Modules: []*oasftypesv1.Module{{
					Name: AICatalogModuleName,
					Data: &structpb.Struct{Fields: map[string]*structpb.Value{
						"spec_version": structpb.NewStringValue("1.0"),
					}},
					Artifact: tc.artifact,
				}},
			})

			adapter, err := record.Decode()
			require.NoError(t, err)

			got, err := RecordToCatalog(adapter)
			if tc.wantErr {
				require.Error(t, err)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, CatalogMediaType, got.GetType())
			assert.Equal(t, "Catalog", got.GetDisplayName())
			assert.Empty(t, got.GetUrl())

			require.NotNil(t, got.GetData().GetStructValue())
			fields := got.GetData().GetStructValue().GetFields()
			assert.Equal(t, "1.0", fields["specVersion"].GetStringValue())
			_, hasModuleField := fields["spec_version"]
			assert.False(t, hasModuleField)
		})
	}
}

// From OASF 1.2.0 a module's payload is only in its artifact: embedded, it is
// the entry data; only linked, its url is the entry url, under the artifact's
// media type and digest.
func TestRecordToCatalog_ArtifactIsThePayload(t *testing.T) {
	t.Parallel()

	card := map[string]any{"name": "Supplier", "version": "0.1.0", "url": "https://agents.example.com/a2a"}
	cardBytes, err := json.Marshal(card)
	require.NoError(t, err)

	remotes := []any{map[string]any{"type": "streamable-http", "url": "https://mcp.example.com/mcp"}}
	serverBytes, err := json.Marshal(map[string]any{
		"name": "io.example/server", "version": "1.2.0", "remotes": remotes,
		"packages": []any{map[string]any{"registryType": "npm", "identifier": "@example/server"}},
	})
	require.NoError(t, err)

	digest := "sha256:" + strings.Repeat("ab", 32)

	for name, tc := range map[string]struct {
		module   string
		data     map[string]any
		artifact *oasftypesv1.Descriptor
		wantType string
		wantData map[string]any
		wantURL  string
	}{
		"embedded A2A card": {
			module:   A2AModuleName,
			data:     map[string]any{"card_schema_version": "v1.0.0", "url": "https://agents.example.com/a2a"},
			artifact: &oasftypesv1.Descriptor{MediaType: ProtocolA2ACardJsonMediaType, Digest: digest, Data: cardBytes},
			wantType: ProtocolA2ACardJsonMediaType,
			wantData: card,
		},
		"embedded MCP server.json": {
			module:   MCPModuleName,
			data:     map[string]any{"name": "io.example/server", "connections": remotes},
			artifact: &oasftypesv1.Descriptor{MediaType: "application/mcp-server+json", Digest: digest, Data: serverBytes},
			wantType: ProtocolMCPCardJsonMediaType,
			wantData: map[string]any{"$schema": MCPServerCardSchema, "name": "io.example/server", "version": "1.2.0", "remotes": remotes},
		},
		"linked MCP server.json": {
			module:   MCPModuleName,
			data:     map[string]any{"name": "io.example/server", "connections": remotes},
			artifact: &oasftypesv1.Descriptor{MediaType: "application/mcp-server+json", Digest: digest, Size: 10, Urls: []string{"https://example.com/server.json"}},
			wantType: "application/mcp-server+json",
			wantURL:  "https://example.com/server.json",
		},
		"linked AI Catalog": {
			module:   AICatalogModuleName,
			data:     map[string]any{"spec_version": "1.0"},
			artifact: &oasftypesv1.Descriptor{MediaType: CatalogMediaType, Digest: digest, Size: 10, Urls: []string{"https://example.com/.well-known/ai-catalog.json"}},
			wantType: CatalogMediaType,
			wantURL:  "https://example.com/.well-known/ai-catalog.json",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			record := corev1.New(&oasftypesv1.Record{
				SchemaVersion: "1.2.0",
				Name:          "example",
				Version:       "1.0.0",
				Modules:       []*oasftypesv1.Module{{Name: tc.module, Data: toStruct(t, tc.data), Artifact: tc.artifact}},
			})
			adapter, err := record.Decode()
			require.NoError(t, err)

			entry, err := RecordToCatalog(adapter)
			require.NoError(t, err)

			assert.Equal(t, tc.wantType, entry.GetType())

			if tc.wantURL != "" {
				assert.Equal(t, tc.wantURL, entry.GetUrl())
				assert.Equal(t, digest, entry.GetDigest())
				assert.Nil(t, entry.GetData())

				return
			}

			assert.Equal(t, tc.wantData, entry.GetData().GetStructValue().AsMap())
		})
	}
}

func TestRecordToCatalog_AgentSkillsMediaTypes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name              string
		module            *oasftypesv1.Module
		expectedMediaType string
	}{
		{
			name: "markdown skill",
			module: &oasftypesv1.Module{
				Name: AgentSkillsModuleName,
				Id:   10302,
				Artifact: &oasftypesv1.Descriptor{
					MediaType: ProtocolAgentSkillsMdMediaType,
				},
				Data: toStruct(t, map[string]any{
					"skill_file": "SKILL.md",
					"skill_manifest": map[string]any{
						"name":        "summarize-text",
						"description": "Summarize documents.",
						"version":     "1.0.0",
					},
				}),
			},
			expectedMediaType: ProtocolAgentSkillsMdMediaType,
		},
		{
			name: "bundled skill",
			module: &oasftypesv1.Module{
				Name: AgentSkillsModuleName,
				Id:   10302,
				Artifact: &oasftypesv1.Descriptor{
					MediaType: ProtocolAgentSkillsBundleMediaType,
				},
				Data: toStruct(t, map[string]any{
					"skill_file": "SKILL.md",
					"skill_manifest": map[string]any{
						"name":        "summarize-text",
						"description": "Summarize documents.",
						"version":     "1.0.0",
					},
				}),
			},
			expectedMediaType: ProtocolAgentSkillsBundleMediaType,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			record := corev1.New(&oasftypesv1.Record{
				SchemaVersion: "1.0.0",
				Name:          "summarize-text",
				Description:   "Summarize documents.",
				Version:       "1.0.0",
				CreatedAt:     "2024-01-01T00:00:00Z",
				Modules:       []*oasftypesv1.Module{tc.module},
			})

			adapter, err := record.Decode()
			require.NoError(t, err)

			entry, err := RecordToCatalog(adapter)
			require.NoError(t, err)
			assert.Equal(t, tc.expectedMediaType, entry.GetType())
		})
	}
}

func toStruct(t *testing.T, data map[string]any) *structpb.Struct {
	t.Helper()

	st, err := structpb.NewStruct(data)
	require.NoError(t, err)

	return st
}

func TestTagLabel(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "Test Skill", TagLabel("test_skill"))
	assert.Equal(t, "Text Completion", TagLabel("natural_language_processing/natural_language_generation/text_completion"))
	assert.Equal(t, "Biotechnology", TagLabel("life_science/biotechnology"))
}

func TestAnnotationLabel(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "featured", AnnotationLabel("featured", ""))
	assert.Equal(t, "owner=alice", AnnotationLabel("owner", "alice"))
}

func TestKnownCatalogModuleNames(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{
		AgentSkillsModuleName,
		"integration/a2a",
		AICatalogModuleName,
		"integration/mcp",
	}, KnownCatalogModuleNames())
}

func TestDeriveTrustStatus(t *testing.T) {
	t.Parallel()

	assert.Equal(t, TrustStatus{Trusted: true, Verified: true}, DeriveTrustStatus(
		[]string{"verified"},
		"verified",
	))
	assert.Equal(t, TrustStatus{Trusted: true, Verified: false}, DeriveTrustStatus(
		[]string{"failed", "verified"},
		"failed",
	))
	assert.Equal(t, TrustStatus{Trusted: false, Verified: false}, DeriveTrustStatus(nil, ""))
}

func TestRecordToCatalog_TrustStatusMetadata(t *testing.T) {
	t.Parallel()

	record := corev1.New(&oasftypesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          "trusted-agent",
		Version:       "1.0.0",
		CreatedAt:     "2024-01-01T00:00:00Z",
		Modules: []*oasftypesv1.Module{
			{
				Name: "integration/mcp",
				Id:   123,
				Data: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"key1": structpb.NewStringValue("value1"),
					},
				},
			},
		},
	})

	adapter, err := record.Decode()
	require.NoError(t, err)

	entry, err := RecordToCatalog(adapter, WithTrustStatus(TrustStatus{Trusted: true, Verified: false}))
	require.NoError(t, err)

	status := entry.GetExtensions()[TrustStatusMetadataKey].GetStructValue().AsMap()
	assert.Equal(t, true, status["trusted"])
	assert.Equal(t, false, status["verified"])
}

type fakeScanReport struct {
	scannerType string
	isSafe      bool
	maxSeverity string
	updatedAt   time.Time
}

func (f fakeScanReport) GetScannerType() string  { return f.scannerType }
func (f fakeScanReport) GetIsSafe() bool         { return f.isSafe }
func (f fakeScanReport) GetMaxSeverity() string  { return f.maxSeverity }
func (f fakeScanReport) GetUpdatedAt() time.Time { return f.updatedAt }

type fakeUsageMetrics struct {
	pulls     uint64
	lookups   uint64
	providers uint32
}

func (f fakeUsageMetrics) GetPullCount() uint64     { return f.pulls }
func (f fakeUsageMetrics) GetLookupCount() uint64   { return f.lookups }
func (f fakeUsageMetrics) GetProviderCount() uint32 { return f.providers }

// singleModuleRecord builds the minimal record accepted by RecordToCatalog:
// one known integration module carrying data.
func singleModuleRecord(t *testing.T, name string) coretypes.Record {
	t.Helper()

	record := corev1.New(&oasftypesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          name,
		Version:       "1.0.0",
		CreatedAt:     "2024-01-01T00:00:00Z",
		Modules: []*oasftypesv1.Module{
			{
				Name: "integration/mcp",
				Id:   123,
				Data: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"key1": structpb.NewStringValue("value1"),
					},
				},
			},
		},
	})

	adapter, err := record.Decode()
	require.NoError(t, err)

	return adapter
}

func TestRecordToCatalog_ScanResultExtension(t *testing.T) {
	t.Parallel()

	updatedAt := time.Date(2024, time.January, 2, 3, 4, 5, 0, time.UTC)

	entry, err := RecordToCatalog(singleModuleRecord(t, "scanned-agent"), WithScanReports([]ScanReportSummary{
		fakeScanReport{scannerType: "trivy", isSafe: true, maxSeverity: securityv1.ScanSeverityLow, updatedAt: updatedAt},
		fakeScanReport{scannerType: "clamav", isSafe: false, maxSeverity: securityv1.ScanSeverityHigh, updatedAt: updatedAt},
	}))
	require.NoError(t, err)

	scan := entry.GetExtensions()[ScanResultExtensionKey].GetStructValue().AsMap()
	// A single unsafe report makes the aggregate unsafe, and the aggregate
	// severity is the highest across reports.
	assert.Equal(t, false, scan["isSafe"])
	assert.Equal(t, securityv1.ScanSeverityHigh, scan["maxSeverity"])

	reports, ok := scan["reports"].([]any)
	require.True(t, ok)
	require.Len(t, reports, 2)

	first, ok := reports[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "trivy", first["scannerType"])
	assert.Equal(t, updatedAt.Format(time.RFC3339), first["updatedAt"])
}

func TestRecordToCatalog_UsageMetricsExtension(t *testing.T) {
	t.Parallel()

	entry, err := RecordToCatalog(singleModuleRecord(t, "popular-agent"),
		WithUsageMetrics(fakeUsageMetrics{pulls: 7, lookups: 11, providers: 2}))
	require.NoError(t, err)

	usage := entry.GetExtensions()[UsageMetricsExtensionKey].GetStructValue().AsMap()
	assert.InDelta(t, 7, usage["pullCount"], 0)
	assert.InDelta(t, 11, usage["lookupCount"], 0)
	assert.InDelta(t, 2, usage["providerCount"], 0)
}

// fakeSignature is an ObjectSignature carrying only the fields the catalog
// projection reads; the rest satisfy the interface with zero values.
type fakeSignature struct {
	signature   string
	contentType string
	signerType  string
	issuer      string
	subject     string
	certIssuer  string
	status      string
	publicKey   string
}

func (f fakeSignature) GetSignature() string               { return f.signature }
func (f fakeSignature) GetContentType() string             { return f.contentType }
func (f fakeSignature) GetSignerType() string              { return f.signerType }
func (f fakeSignature) GetSignerIssuer() string            { return f.issuer }
func (f fakeSignature) GetSignerSubject() string           { return f.subject }
func (f fakeSignature) GetSignerCertificateIssuer() string { return f.certIssuer }
func (f fakeSignature) GetRecordCID() string               { return "" }
func (f fakeSignature) GetSignerKey() string               { return "" }
func (f fakeSignature) GetStatus() string                  { return f.status }
func (f fakeSignature) GetErrorMessage() string            { return "" }
func (f fakeSignature) GetSignerPublicKey() string         { return f.publicKey }
func (f fakeSignature) GetSignerAlgorithm() string         { return "" }
func (f fakeSignature) GetCreatedAt() time.Time            { return time.Time{} }
func (f fakeSignature) GetUpdatedAt() time.Time            { return time.Time{} }

// testP256Key is the P-256 public key of the did:key test vector
// did:key:zDnaerDaTF5BXEavCrfRZEk316dpbLsfPDZ3WJ5hRTPFU2169.
func testP256Key(t *testing.T) string {
	t.Helper()

	x, err := base64.RawURLEncoding.DecodeString("fyNYMN0976ci7xqiSdag3buk-ZCwgXU4kz9XNkBlNUI")
	require.NoError(t, err)
	y, err := base64.RawURLEncoding.DecodeString("hW2ojTNfH7Jbi8--CJUo3OCbH3y5n91g-IMA9MLMbTU")
	require.NoError(t, err)

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, x...), y...))
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestDidKey_P256TestVector(t *testing.T) {
	t.Parallel()

	got, ok := didKey(testP256Key(t))
	require.True(t, ok)
	assert.Equal(t, "did:key:zDnaerDaTF5BXEavCrfRZEk316dpbLsfPDZ3WJ5hRTPFU2169", got)

	_, ok = didKey("not a key")
	assert.False(t, ok)
}

func TestRecordToCatalog_TrustManifestsFromSignatures(t *testing.T) {
	t.Parallel()

	payload := base64.StdEncoding.EncodeToString([]byte("payload"))
	signatures := []coretypes.ObjectSignature{
		// Signatures with no payload, or not verified, are left out.
		fakeSignature{status: "verified"},
		fakeSignature{signature: payload, status: "failed", signerType: "oidc", subject: "mailto:eve@example.com"},
		// Two signatures by one key make one manifest with two attestations.
		fakeSignature{signature: payload, status: "verified", signerType: "key", publicKey: testP256Key(t)},
		fakeSignature{
			signature: payload, status: "verified", signerType: "key", publicKey: testP256Key(t),
			contentType: "application/vnd.dev.sigstore.bundle.v0.3+json",
		},
		fakeSignature{
			signature: payload, status: "verified", signerType: "oidc", issuer: "https://token.actions.githubusercontent.com",
			subject: "https://github.com/acme/agent/.github/workflows/release.yml@refs/heads/main",
		},
		fakeSignature{
			signature: payload, status: "verified", signerType: "oidc", issuer: "https://accounts.google.com",
			subject: "alice@example.com",
		},
		// The same subject vouched for by another issuer is another signer.
		fakeSignature{
			signature: payload, status: "verified", signerType: "oidc", issuer: "https://login.microsoftonline.com",
			subject: "alice@example.com",
		},
		// A signer with no URI form is left out.
		fakeSignature{signature: payload, status: "verified", signerType: "oidc", subject: "not a uri"},
	}

	entry, err := RecordToCatalog(singleModuleRecord(t, "signed-agent"),
		WithSignatures(signatures), WithTrustContributor("https://ai-catalog.example"))
	require.NoError(t, err)

	// This Directory asserts every manifest; each names one signer.
	manifests := entry.GetTrustManifests()
	signers := make([]map[string]any, 0, len(manifests))

	for _, manifest := range manifests {
		assert.Equal(t, "https://ai-catalog.example", manifest.GetContributor())
		signers = append(signers, manifest.GetExtensions()[SignerExtensionKey].GetStructValue().AsMap())
	}

	assert.Equal(t, []map[string]any{
		{"identity": "did:key:zDnaerDaTF5BXEavCrfRZEk316dpbLsfPDZ3WJ5hRTPFU2169"},
		{
			"identity": "https://github.com/acme/agent/.github/workflows/release.yml@refs/heads/main",
			"issuer":   "https://token.actions.githubusercontent.com",
		},
		{"identity": "mailto:alice@example.com", "issuer": "https://accounts.google.com"},
		{"identity": "mailto:alice@example.com", "issuer": "https://login.microsoftonline.com"},
	}, signers)

	require.Len(t, manifests[0].GetAttestations(), 2)
	attestation := manifests[0].GetAttestations()[1]
	assert.Equal(t, "record-signature", attestation.GetType())
	assert.Equal(t, uint32(len("payload")), attestation.GetSize())
	assert.Equal(t, "data:application/vnd.dev.sigstore.bundle.v0.3+json;base64,"+payload, attestation.GetUri())
	assert.Equal(t, "sha256:239f59ed55e737c77147cf55ad0c1b030b6d7ee748a7426952f9b852d5a935e5", attestation.GetDigest())
	assert.Empty(t, manifests[0].GetProvenance())

	// Without a contributor there is nobody to assert the manifests.
	entry, err = RecordToCatalog(singleModuleRecord(t, "signed-agent"), WithSignatures(signatures))
	require.NoError(t, err)
	assert.Empty(t, entry.GetTrustManifests())
}

func TestRecordToCatalog_NoTrustManifestWithoutSignatures(t *testing.T) {
	t.Parallel()

	entry, err := RecordToCatalog(singleModuleRecord(t, "unsigned-agent"),
		WithSignatures([]coretypes.ObjectSignature{fakeSignature{}}))
	require.NoError(t, err)
	assert.Empty(t, entry.GetTrustManifests())
}

func TestSetDataDigest_HashesTheJCSForm(t *testing.T) {
	t.Parallel()

	data, err := structpb.NewStruct(map[string]any{"b": 1, "a": "x"})
	require.NoError(t, err)

	entry := &CatalogEntry{Artifact: &CatalogEntry_Data{Data: structpb.NewStructValue(data)}}
	require.NoError(t, setDataDigest(entry))

	sum := sha256.Sum256([]byte(`{"a":"x","b":1}`))
	assert.Equal(t, "sha256:"+hex.EncodeToString(sum[:]), entry.GetDigest())

	urlEntry := &CatalogEntry{Artifact: &CatalogEntry_Url{Url: "https://example.com/a.json"}}
	require.NoError(t, setDataDigest(urlEntry))
	assert.Nil(t, urlEntry.Digest)
}

func TestRecordToCatalog_NoExtensionsWhenOptionsEmpty(t *testing.T) {
	t.Parallel()

	entry, err := RecordToCatalog(singleModuleRecord(t, "plain-agent"),
		WithScanReports(nil), WithUsageMetrics(nil))
	require.NoError(t, err)

	assert.Empty(t, entry.GetExtensions())
}

func TestCIDFromIdentifier(t *testing.T) {
	t.Parallel()

	for identifier, want := range map[string]string{
		"urn:air:org.agntcy:cid:baeare123":       "baeare123",
		"urn:air:org.agntcy:cid:baeare123:a2a-0": "baeare123",
		"urn:air:labs.example.com:agent:travel":  "",
		"urn:air:org.agntcy:cid:":                "",
	} {
		cid, ok := CIDFromIdentifier(identifier)
		assert.Equal(t, want, cid, identifier)
		assert.Equal(t, want != "", ok, identifier)
	}
}
