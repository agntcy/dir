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
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func exportAICatalog(t *testing.T, modules ...*oasftypesv1.Module) ([]byte, error) {
	t.Helper()

	body, err := exportAICatalogBody(t, modules...)

	return body.GetData(), err
}

func exportAICatalogBody(t *testing.T, modules ...*oasftypesv1.Module) (*httpbody.HttpBody, error) {
	t.Helper()

	record := corev1.New(&oasftypesv1.Record{SchemaVersion: "1.2.0", Name: "example", Version: "1.0.0", Modules: modules})
	ctrl := NewAIFinderController("hostId", &fakeCatalogDB{}, servesEverything(),
		config.HTTPGatewayConfig{PublicURL: "https://dir.example"}, &fakeStoreAPI{record: record})

	return ctrl.ExportAgent(t.Context(), &catalogv1.ExportAgentRequest{Cid: "cid123", Format: exportfmt.FormatAICatalog}) //nolint:wrapcheck // the tests read its status
}

// Only a nested catalog this Directory generates is an AI Catalog response,
// the one its gateway signs; a stored catalog keeps its publisher's signature.
func TestExportAgent_AICatalogContentType(t *testing.T) {
	stored, err := exportAICatalogBody(t, artifactModule(t, catalogv1.AICatalogModuleName, catalogv1.CatalogMediaType, []byte(`{"specVersion":"1.0","entries":[]}`)))
	require.NoError(t, err)
	assert.NotEqual(t, catalogv1.CatalogMediaType, stored.GetContentType())

	nested, err := exportAICatalogBody(t,
		artifactModule(t, catalogv1.A2AModuleName, catalogv1.ProtocolA2ACardJsonMediaType, []byte(`{"name":"agent"}`)),
		artifactModule(t, catalogv1.MCPModuleName, catalogv1.ProtocolMCPServerJsonMediaType, []byte(`{"name":"io.example/server"}`)),
	)
	require.NoError(t, err)
	assert.Equal(t, catalogv1.CatalogMediaType, nested.GetContentType())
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

func TestParseAgentFilter_Digest(t *testing.T) {
	digest := "sha256:" + strings.Repeat("ab", 32)

	f, err := parseAgentFilter("digest=" + digest)
	require.NoError(t, err)
	assert.Equal(t, []string{digest}, f.Digests)

	_, err = parseAgentFilter("digest=abc")
	require.ErrorContains(t, err, "invalid digest")

	_, err = parseAgentFilter("identifier=urn:air:dir.example:org.agntcy/ref/baeare1:a2a")
	require.ErrorContains(t, err, "unknown filter field")
}
