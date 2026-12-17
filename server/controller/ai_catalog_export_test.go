// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"encoding/json"
	"strings"
	"testing"

	oasftypesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/agntcy/dir/server/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func exportAICatalog(t *testing.T, modules ...*oasftypesv1.Module) ([]byte, error) {
	t.Helper()

	record := corev1.New(&oasftypesv1.Record{SchemaVersion: "1.2.0", Name: "example", Version: "1.0.0", Modules: modules})
	ctrl := NewAIFinderController("hostId", &fakeCatalogDB{}, servesEverything(),
		config.HTTPGatewayConfig{PublicURL: "https://dir.example"}, &fakeStoreAPI{record: record})

	resp, err := ctrl.ExportAgent(t.Context(), &catalogv1.ExportAgentRequest{Cid: "cid123", Format: exportfmt.FormatAICatalog})
	if err != nil {
		return nil, err //nolint:wrapcheck // the tests read its status
	}

	return resp.GetData(), nil
}

func artifactModule(t *testing.T, name, mediaType string, payload []byte) *oasftypesv1.Module {
	t.Helper()

	data, err := structpb.NewStruct(map[string]any{"name": name})
	require.NoError(t, err)

	return &oasftypesv1.Module{Name: name, Data: data, Artifact: &oasftypesv1.Descriptor{
		MediaType: mediaType, Digest: "sha256:" + strings.Repeat("ab", 32), Data: payload,
	}}
}

func TestExportAgent_AICatalog(t *testing.T) {
	t.Run("an AI Catalog record serves the document it stores, as stored", func(t *testing.T) {
		stored := []byte("{\n  \"specVersion\": \"1.0\",\n  \"entries\": []\n}\n")

		got, err := exportAICatalog(t, artifactModule(t, catalogv1.AICatalogModuleName, catalogv1.CatalogMediaType, stored))
		require.NoError(t, err)
		assert.Equal(t, string(stored), string(got))
	})

	t.Run("a record with several artifacts serves its nested catalog, hosted by this Directory", func(t *testing.T) {
		got, err := exportAICatalog(t,
			artifactModule(t, catalogv1.A2AModuleName, catalogv1.ProtocolA2ACardJsonMediaType, []byte(`{"name":"agent"}`)),
			artifactModule(t, catalogv1.MCPModuleName, catalogv1.ProtocolMCPServerJsonMediaType, []byte(`{"name":"io.example/server"}`)),
		)
		require.NoError(t, err)

		var doc struct {
			Host struct {
				Identifier string `json:"identifier"`
			} `json:"host"`
			Entries []struct {
				Type string `json:"type"`
			} `json:"entries"`
		}
		require.NoError(t, json.Unmarshal(got, &doc))
		assert.Equal(t, "https://dir.example", doc.Host.Identifier)
		require.Len(t, doc.Entries, 2)
		assert.ElementsMatch(t, []string{catalogv1.ProtocolA2ACardJsonMediaType, catalogv1.ProtocolMCPServerJsonMediaType},
			[]string{doc.Entries[0].Type, doc.Entries[1].Type})
	})

	t.Run("a record with one other artifact is exported in that artifact's format", func(t *testing.T) {
		_, err := exportAICatalog(t, artifactModule(t, catalogv1.A2AModuleName, catalogv1.ProtocolA2ACardJsonMediaType, []byte(`{"name":"agent"}`)))
		require.Error(t, err)
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	})
}

func TestParseAgentFilter_IdentifierAndDigest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)

	f, err := parseAgentFilter("identifier=urn:air:dir.example:org.agntcy/ref/baeare1:a2a AND digest=" + digest)
	require.NoError(t, err)
	assert.Equal(t, []string{"urn:air:dir.example:org.agntcy/ref/baeare1:a2a"}, f.Identifiers)
	assert.Equal(t, []string{digest}, f.Digests)

	_, err = parseAgentFilter("digest=abc")
	require.ErrorContains(t, err, "invalid digest")

	// An identifier that names no Directory record matches nothing.
	_, ok := buildCatalogFilterOptions(agentFilter{Identifiers: []string{"urn:air:labs.example.com:agent:travel"}}, nil, 10, 0)
	assert.False(t, ok)
}
