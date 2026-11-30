// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt_test

import (
	"testing"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestAICatalogFormatter_LeafEntry(t *testing.T) {
	formatter, err := exportfmt.GetFormatter(exportfmt.FormatAICatalog)
	require.NoError(t, err)

	output, err := formatter.Format(newA2ATestRecord(t))
	require.NoError(t, err)
	assert.Equal(t, exportfmt.ExtJSON, formatter.FileExtension())

	var doc catalogv1.AICatalog
	require.NoError(t, protojson.Unmarshal(output, &doc))
	assert.Equal(t, catalogv1.CatalogSpecVersion, doc.GetSpecVersion())
	assert.Nil(t, doc.GetHost())
	require.Len(t, doc.GetEntries(), 1)

	entry := doc.GetEntries()[0]
	assert.Equal(t, "test-a2a-agent", entry.GetDisplayName())
	assert.Equal(t, "1.0.0", entry.GetVersion())
	assert.Equal(t, catalogv1.ProtocolA2ACardJsonMediaType, entry.GetType())
	assert.Contains(t, entry.GetIdentifier(), "urn:air:org.agntcy:cid:")
	require.NotNil(t, entry.GetData().GetStructValue())
	assert.Contains(t, entry.GetData().GetStructValue().AsMap(), "card_data")
}

func TestAICatalogFormatter_ContainerEntry(t *testing.T) {
	formatter, err := exportfmt.GetFormatter(exportfmt.FormatAICatalog)
	require.NoError(t, err)

	output, err := formatter.Format(newMultiModuleRecord(t))
	require.NoError(t, err)

	var doc catalogv1.AICatalog
	require.NoError(t, protojson.Unmarshal(output, &doc))
	require.Len(t, doc.GetEntries(), 1)

	entry := doc.GetEntries()[0]
	assert.Equal(t, catalogv1.CatalogMediaType, entry.GetType())

	nestedRaw, err := protojson.Marshal(entry.GetData().GetStructValue())
	require.NoError(t, err)

	var nested catalogv1.AICatalog
	require.NoError(t, protojson.Unmarshal(nestedRaw, &nested))
	require.Len(t, nested.GetEntries(), 2)

	types := []string{nested.GetEntries()[0].GetType(), nested.GetEntries()[1].GetType()}
	assert.ElementsMatch(t, []string{
		catalogv1.ProtocolA2ACardJsonMediaType,
		catalogv1.ProtocolMCPCardJsonMediaType,
	}, types)
}

func TestAICatalogFormatter_UnsupportedRecord(t *testing.T) {
	formatter, err := exportfmt.GetFormatter(exportfmt.FormatAICatalog)
	require.NoError(t, err)

	_, err = formatter.Format(newPlainRecord(t))
	require.Error(t, err)
	assert.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
}

func TestFormatCatalog_SkipsUnsupported(t *testing.T) {
	raw, n, err := exportfmt.FormatCatalog([]*corev1.Record{
		newPlainRecord(t),
		newA2ATestRecord(t),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	var doc catalogv1.AICatalog
	require.NoError(t, protojson.Unmarshal(raw, &doc))
	require.Len(t, doc.GetEntries(), 1)
	assert.Equal(t, "test-a2a-agent", doc.GetEntries()[0].GetDisplayName())
}

func TestKnownFormatsIncludesAICatalog(t *testing.T) {
	assert.Contains(t, exportfmt.KnownFormats(), exportfmt.FormatAICatalog)
}

func newPlainRecord(t *testing.T) *corev1.Record {
	t.Helper()

	const raw = `{
	  "schema_version": "1.0.0",
	  "name": "plain",
	  "version": "1.0.0",
	  "description": "A record with no catalog module"
	}`

	var data structpb.Struct
	require.NoError(t, protojson.Unmarshal([]byte(raw), &data))

	return &corev1.Record{Data: &data}
}

func newMultiModuleRecord(t *testing.T) *corev1.Record {
	t.Helper()

	const raw = `{
	  "schema_version": "1.0.0",
	  "name": "test-multi",
	  "version": "2.0.0",
	  "description": "A record with two catalog modules",
	  "modules": [
	    {
	      "name": "integration/a2a",
	      "data": {"card_data": {"name": "test-multi"}}
	    },
	    {
	      "name": "integration/mcp",
	      "data": {"name": "test-multi"}
	    }
	  ]
	}`

	var data structpb.Struct
	require.NoError(t, protojson.Unmarshal([]byte(raw), &data))

	return &corev1.Record{Data: &data}
}
