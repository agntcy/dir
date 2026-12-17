// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"strings"
	"testing"

	oasftypesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/server/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestExportAgent_AICatalogAsStored(t *testing.T) {
	stored := []byte("{\n  \"specVersion\": \"1.0\",\n  \"entries\": []\n}\n")

	export := func(name string) ([]byte, error) {
		data, err := structpb.NewStruct(map[string]any{"name": name})
		require.NoError(t, err)

		record := corev1.New(&oasftypesv1.Record{SchemaVersion: "1.2.0", Name: "example", Version: "1.0.0", Modules: []*oasftypesv1.Module{{
			Name: name, Data: data,
			Artifact: &oasftypesv1.Descriptor{MediaType: catalogv1.CatalogMediaType, Digest: "sha256:" + strings.Repeat("ab", 32), Data: stored},
		}}})
		ctrl := NewAIFinderController("hostId", &fakeCatalogDB{}, servesEverything(), config.HTTPGatewayConfig{}, &fakeStoreAPI{record: record})

		resp, err := ctrl.ExportAgent(t.Context(), &catalogv1.ExportAgentRequest{Cid: "cid123", Format: formatAICatalog})
		if err != nil {
			return nil, err //nolint:wrapcheck // the test reads its status
		}

		return resp.GetData(), nil
	}

	got, err := export(catalogv1.AICatalogModuleName)
	require.NoError(t, err)
	assert.Equal(t, string(stored), string(got))

	_, err = export(catalogv1.A2AModuleName)
	require.Error(t, err)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
}
