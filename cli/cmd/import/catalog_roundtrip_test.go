// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/agntcy/dir-importer/fetcher"
	"github.com/agntcy/dir-importer/transformer"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestAICatalogExportImportRoundTrip(t *testing.T) {
	const raw = `{
	  "schema_version": "1.0.0",
	  "name": "test-a2a-agent",
	  "version": "1.0.0",
	  "description": "A test A2A agent",
	  "created_at": "2024-01-01T00:00:00Z",
	  "skills": [{"name": "/example/skill"}],
	  "domains": [{"name": "/example/domain"}],
	  "modules": [
	    {
	      "name": "integration/a2a",
	      "data": {
	        "card_data": {"name": "test-a2a-agent"},
	        "card_schema_version": "v1.0.0"
	      }
	    }
	  ]
	}`

	var data structpb.Struct
	require.NoError(t, protojson.Unmarshal([]byte(raw), &data))

	formatter, err := exportfmt.GetFormatter(exportfmt.FormatAICatalog)
	require.NoError(t, err)

	exported, err := formatter.Format(&corev1.Record{Data: &data})
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "ai-catalog.json")
	require.NoError(t, os.WriteFile(path, exported, 0o600))

	fetch, err := fetcher.NewAICatalogFileFetcher(path)
	require.NoError(t, err)

	itemCh, errCh := fetch.Fetch(context.Background())

	var got *corev1.Record

	tr := transformer.NewTransformer(false, nil, "1.0.0")

	for itemCh != nil || errCh != nil {
		select {
		case item, ok := <-itemCh:
			if !ok {
				itemCh = nil

				continue
			}

			record, convErr := tr.TransformRecord(item)
			require.NoError(t, convErr)

			got = record
		case convErr, ok := <-errCh:
			if !ok {
				errCh = nil

				continue
			}

			require.NoError(t, convErr)
		}
	}

	require.NotNil(t, got)

	decoded, err := got.Decode()
	require.NoError(t, err)
	assert.Equal(t, "test-a2a-agent", decoded.GetName())
	assert.Equal(t, "1.0.0", decoded.GetVersion())
	assert.Equal(t, "1.0.0", decoded.GetSchemaVersion())
	assert.Equal(t, "A test A2A agent", decoded.GetDescription())
	assert.Equal(t, "2024-01-01T00:00:00Z", decoded.GetCreatedAt())
	require.Len(t, decoded.GetSkills(), 1)
	assert.Equal(t, "/example/skill", decoded.GetSkills()[0].GetName())
	require.Len(t, decoded.GetDomains(), 1)
	assert.Equal(t, "/example/domain", decoded.GetDomains()[0].GetName())
	require.Len(t, decoded.GetModules(), 1)
	assert.Equal(t, "integration/a2a", decoded.GetModules()[0].GetName())

	card, ok := decoded.GetModules()[0].GetData()["card_data"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "test-a2a-agent", card["name"])
}
