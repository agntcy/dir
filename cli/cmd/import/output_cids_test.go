// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agntcy/dir-importer/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteOutputCIDs_JSONL(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "cids.jsonl")
	records := []types.ImportRecord{
		{CID: "bafyimported", ImportStatus: types.ImportStatusImported},
		{CID: "bafyskipped", ImportStatus: types.ImportStatusSkipped},
	}

	require.NoError(t, writeOutputCIDs(path, records))

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Zero(t, info.Mode().Perm()&0o077, "CID file should not be group- or world-accessible")

	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	require.Len(t, lines, 2)

	var imported types.ImportRecord
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &imported))
	assert.Equal(t, "bafyimported", imported.CID)
	assert.Equal(t, types.ImportStatusImported, imported.ImportStatus)

	var skipped types.ImportRecord
	require.NoError(t, json.Unmarshal([]byte(lines[1]), &skipped))
	assert.Equal(t, "bafyskipped", skipped.CID)
	assert.Equal(t, types.ImportStatusSkipped, skipped.ImportStatus)
}

func TestWriteOutputCIDs_EmptyDoesNotCreateFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "cids.jsonl")

	require.NoError(t, writeOutputCIDs(path, nil))
	require.NoError(t, writeOutputCIDs("", []types.ImportRecord{{
		CID:          "bafyimported",
		ImportStatus: types.ImportStatusImported,
	}}))

	_, err := os.Stat(path)
	require.ErrorIs(t, err, os.ErrNotExist)
}
