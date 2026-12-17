// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"strings"
	"testing"

	coretypes "github.com/agntcy/dir/api/core/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A record indexed before modules kept their artifact gets it on the next
// AddRecord, which the indexer's first run performs for every record.
func TestAddRecord_BackfillsMissingArtifacts(t *testing.T) {
	db, err := New(testDB(t))
	require.NoError(t, err)

	const cid = "baeareibackfill"

	legacy := &recordFixture{cid: cid, name: "legacy", version: "1.0.0", modules: []coretypes.Module{
		&moduleFixture{id: 1, name: "integration/a2a", data: map[string]any{"card_schema_version": "v1.0.0"}},
	}}
	require.NoError(t, db.AddRecord(legacy))

	artifact := &coretypes.ModuleArtifact{
		MediaType: "application/a2a-agent-card+json",
		Digest:    "sha256:2747cebe164471aef37e53a53c2010b850a88da3251f7c3a634ce06ab7bb4e6e",
		Size:      1041,
		URLs:      []string{"https://agent.example/.well-known/agent-card.json"},
	}
	current := &recordFixture{cid: cid, name: "legacy", version: "1.0.0", modules: []coretypes.Module{
		&moduleFixture{id: 1, name: "integration/a2a", data: map[string]any{"card_schema_version": "v1.0.0"}, artifact: artifact},
	}}
	require.NoError(t, db.AddRecord(current))

	var modules []Module
	require.NoError(t, db.gormDB.Where("record_cid = ?", cid).Find(&modules).Error)
	require.Len(t, modules, 1)
	assert.Equal(t, artifact, modules[0].GetArtifact())
	assert.Equal(t, artifact.Digest, modules[0].ArtifactDigest)
}

// A row indexed before modules kept the artifact digest gets it on the same pass.
func TestAddRecord_BackfillsMissingArtifactDigest(t *testing.T) {
	db, err := New(testDB(t))
	require.NoError(t, err)

	const cid = "baeareibackfilldigest"

	artifact := &coretypes.ModuleArtifact{
		Digest: "sha256:" + strings.Repeat("a", 64),
		Size:   1,
		URLs:   []string{"https://example.com/.well-known/ai-catalog.json"},
	}
	record := &recordFixture{cid: cid, name: "catalog", version: "1.0.0", modules: []coretypes.Module{
		&moduleFixture{id: 205, name: "integration/ai_catalog", data: map[string]any{"spec_version": "0.9"}, artifact: artifact},
	}}
	require.NoError(t, db.AddRecord(record))
	require.NoError(t, db.gormDB.Model(&Module{}).Where("record_cid = ?", cid).
		Update("artifact_digest", "").Error)

	require.NoError(t, db.AddRecord(record))

	var modules []Module
	require.NoError(t, db.gormDB.Where("record_cid = ?", cid).Find(&modules).Error)
	require.Len(t, modules, 1)
	assert.Equal(t, artifact.Digest, modules[0].ArtifactDigest)
	assert.Equal(t, artifact, modules[0].GetArtifact())
}

// An AI Catalog row stored before the artifact kept its media type, digest and
// size reads as it did, and the next AddRecord fills in the missing fields.
func TestAddRecord_BackfillsArtifactFields(t *testing.T) {
	db, err := New(testDB(t))
	require.NoError(t, err)

	const cid = "baeareibackfillfields"

	artifact := &coretypes.ModuleArtifact{
		MediaType: "application/ai-catalog+json",
		Digest:    "sha256:" + strings.Repeat("c", 64),
		Size:      2,
		JSON:      map[string]any{"specVersion": "1.0", "entries": []any{}},
	}
	record := &recordFixture{cid: cid, name: "catalog", version: "1.0.0", modules: []coretypes.Module{
		&moduleFixture{id: 205, name: "integration/ai_catalog", data: map[string]any{"spec_version": "1.0"}, artifact: artifact},
	}}
	require.NoError(t, db.AddRecord(record))

	// The shape the column had before: urls, json and data only.
	require.NoError(t, db.gormDB.Model(&Module{}).Where("record_cid = ?", cid).Updates(map[string]any{
		"artifact":        `{"json":{"entries":[],"specVersion":"1.0"},"data":"e30="}`,
		"artifact_digest": nil,
	}).Error)

	var modules []Module
	require.NoError(t, db.gormDB.Where("record_cid = ?", cid).Find(&modules).Error)
	require.Len(t, modules, 1)
	assert.Equal(t, &coretypes.ModuleArtifact{
		JSON: map[string]any{"specVersion": "1.0", "entries": []any{}},
		Data: []byte("{}"),
	}, modules[0].GetArtifact())
	assert.Empty(t, modules[0].ArtifactDigest)

	require.NoError(t, db.AddRecord(record))

	modules = nil
	require.NoError(t, db.gormDB.Where("record_cid = ?", cid).Find(&modules).Error)
	require.Len(t, modules, 1)
	assert.Equal(t, artifact, modules[0].GetArtifact())
	assert.Equal(t, artifact.Digest, modules[0].ArtifactDigest)
}

// An artifact that embeds an empty JSON object keeps it through storage, so
// it still has a payload when read back.
func TestAddRecord_KeepsAnEmptyJSONPayload(t *testing.T) {
	db, err := New(testDB(t))
	require.NoError(t, err)

	const cid = "baeareiemptyjson"

	artifact := &coretypes.ModuleArtifact{
		MediaType: "application/json",
		Digest:    "sha256:" + strings.Repeat("d", 64),
		Size:      2,
		JSON:      map[string]any{},
	}
	record := &recordFixture{cid: cid, name: "empty-json", version: "1.0.0", modules: []coretypes.Module{
		&moduleFixture{id: 1, name: "integration/mcp", data: map[string]any{"name": "x"}, artifact: artifact},
	}}
	require.NoError(t, db.AddRecord(record))

	var modules []Module
	require.NoError(t, db.gormDB.Where("record_cid = ?", cid).Find(&modules).Error)
	require.Len(t, modules, 1)
	require.NotNil(t, modules[0].GetArtifact().JSON, "the empty JSON payload survives storage")
	assert.Equal(t, artifact, modules[0].GetArtifact())
}
