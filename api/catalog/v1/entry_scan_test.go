// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	oasftypesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

type fakeEntryScanResult struct {
	target       string
	scannerType  string
	isSafe       bool
	maxSeverity  string
	findingCount int
	status       string
	updatedAt    time.Time
}

func (f fakeEntryScanResult) GetTarget() string       { return f.target }
func (f fakeEntryScanResult) GetScannerType() string  { return f.scannerType }
func (f fakeEntryScanResult) GetIsSafe() bool         { return f.isSafe }
func (f fakeEntryScanResult) GetMaxSeverity() string  { return f.maxSeverity }
func (f fakeEntryScanResult) GetFindingCount() int    { return f.findingCount }
func (f fakeEntryScanResult) GetStatus() string       { return f.status }
func (f fakeEntryScanResult) GetUpdatedAt() time.Time { return f.updatedAt }

func completedRun(target, scanner string, safe bool, severity string, findings int) fakeEntryScanResult {
	return fakeEntryScanResult{
		target: target, scannerType: scanner, isSafe: safe, maxSeverity: severity,
		findingCount: findings, status: entryScanStatusCompleted,
		updatedAt: time.Date(2026, time.December, 8, 10, 0, 0, 0, time.UTC),
	}
}

func failedRun(target, scanner string) fakeEntryScanResult {
	return fakeEntryScanResult{
		target: target, scannerType: scanner, maxSeverity: securityv1.ScanSeverityNone,
		status:    entryScanStatusFailed,
		updatedAt: time.Date(2026, time.December, 8, 10, 0, 0, 0, time.UTC),
	}
}

func catalogEntries(entries ...map[string]any) map[string]any {
	list := make([]any, len(entries))
	for i, entry := range entries {
		list[i] = entry
	}

	return map[string]any{"specVersion": "1.0", "entries": list}
}

// catalogRecord builds a record whose AI Catalog module sits at index 1, after
// a module with no catalog projection, so a test that maps "/modules/1" onto
// the right document proves the record position is used rather than the
// position among projectable modules.
func catalogRecord(t *testing.T, artifact *oasftypesv1.Descriptor, extra ...*oasftypesv1.Module) coretypes.Record {
	t.Helper()

	modules := []*oasftypesv1.Module{
		{Name: "custom/unprojected", Data: toStruct(t, map[string]any{"k": "v"})},
		{Name: AICatalogModuleName, Data: toStruct(t, map[string]any{"spec_version": "1.0"}), Artifact: artifact},
	}
	modules = append(modules, extra...)

	adapter, err := corev1.New(&oasftypesv1.Record{
		SchemaVersion: "1.0.0",
		Name:          "catalog",
		Version:       "1.0.0",
		CreatedAt:     "2024-01-01T00:00:00Z",
		Modules:       modules,
	}).Decode()
	require.NoError(t, err)

	return adapter
}

func jsonArtifact(t *testing.T, document map[string]any) *oasftypesv1.Descriptor {
	t.Helper()

	return &oasftypesv1.Descriptor{MediaType: CatalogMediaType, Json: toStruct(t, document)}
}

// projectedEntries returns the entries of the catalog document an entry
// carries, as plain maps.
func projectedEntries(t *testing.T, document *structpb.Value) []map[string]any {
	t.Helper()

	values := document.GetStructValue().GetFields()["entries"].GetListValue().GetValues()
	entries := make([]map[string]any, len(values))

	for i, value := range values {
		entries[i] = value.GetStructValue().AsMap()
	}

	return entries
}

func entryManifest(t *testing.T, entry map[string]any) map[string]any {
	t.Helper()

	extensions, _ := entry["extensions"].(map[string]any)
	manifest, _ := extensions[ScanResultExtensionKey].(map[string]any)

	return manifest
}

func TestRecordToCatalog_EntryScanManifests(t *testing.T) {
	t.Parallel()

	const base = "/modules/1/artifact/json/entries/"

	record := catalogRecord(t, jsonArtifact(t, catalogEntries(
		map[string]any{"type": ProtocolA2ACardJsonMediaType, "data": map[string]any{"name": "agent"}},
		map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# skill"},
		map[string]any{"type": ProtocolA2ACardJsonMediaType, "url": "https://example.com/card.json"},
		map[string]any{"type": ProtocolMCPCardJsonMediaType, "data": map[string]any{"name": "server"}},
	)))

	entry, err := injectInline(t, record, []EntryScanResult{
		completedRun(base+"0", "A2A", true, securityv1.ScanSeverityNone, 0),
		completedRun(base+"1", "SKILL", false, securityv1.ScanSeverityHigh, 2),
		// An MCP entry has one run per endpoint and subcommand.
		completedRun(base+"3", "MCP", true, securityv1.ScanSeverityLow, 1),
		completedRun(base+"3", "MCP", true, securityv1.ScanSeverityNone, 0),
		failedRun(base+"3", "MCP"),
		// Targets that are not an entry of this module.
		completedRun("/modules/0/artifact/json/entries/2", "A2A", false, securityv1.ScanSeverityCritical, 9),
		completedRun(base+"2/data", "A2A", false, securityv1.ScanSeverityCritical, 9),
		completedRun("/modules/1", "MCP", false, securityv1.ScanSeverityCritical, 9),
	})
	require.NoError(t, err)

	entries := projectedEntries(t, entry.GetData())
	require.Len(t, entries, 4)

	a2a := entryManifest(t, entries[0])
	assert.Equal(t, entryScanStatusCompleted, a2a["status"])
	assert.Equal(t, true, a2a["isSafe"])
	assert.Equal(t, securityv1.ScanSeverityNone, a2a["maxSeverity"])

	skill := entryManifest(t, entries[1])
	assert.Equal(t, false, skill["isSafe"])
	assert.Equal(t, securityv1.ScanSeverityHigh, skill["maxSeverity"])
	assert.InDelta(t, 2, skill["findingCount"], 0)

	// No run targets the url entry, and runs aimed elsewhere do not leak onto it.
	assert.Nil(t, entryManifest(t, entries[2]), "an entry no run targets has no manifest")

	mcp := entryManifest(t, entries[3])
	assert.Equal(t, entryScanStatusPartial, mcp["status"], "a failed run beside completed ones is partial")
	assert.Equal(t, true, mcp["isSafe"])
	assert.Equal(t, securityv1.ScanSeverityLow, mcp["maxSeverity"])
	assert.InDelta(t, 1, mcp["findingCount"], 0)

	reports, ok := mcp["reports"].([]any)
	require.True(t, ok)
	require.Len(t, reports, 1, "runs of one scanner combine into one report")

	report, ok := reports[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "MCP", report["scannerType"])
	assert.Equal(t, entryScanStatusPartial, report["status"])
}

// A scanner that never completed reached no verdict, so the entry must not
// read as safe.
func TestRecordToCatalog_EntryScanManifest_FailedIsNotSafe(t *testing.T) {
	t.Parallel()

	record := catalogRecord(t, jsonArtifact(t, catalogEntries(
		map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# skill"},
	)))

	entry, err := injectInline(t, record, []EntryScanResult{
		failedRun("/modules/1/artifact/json/entries/0", "SKILL"),
	})
	require.NoError(t, err)

	manifest := entryManifest(t, projectedEntries(t, entry.GetData())[0])
	require.NotNil(t, manifest, "a failed scan is shown, not hidden as never scanned")
	assert.Equal(t, entryScanStatusFailed, manifest["status"])
	assert.Equal(t, false, manifest["isSafe"])
}

// The entries are publisher data. A publisher writing its own verdict under
// the scan key must never have it served as this registry's scan.
func TestRecordToCatalog_EntryScanManifest_PublisherVerdictRemoved(t *testing.T) {
	t.Parallel()

	spoofed := map[string]any{
		ScanResultExtensionKey: map[string]any{"isSafe": true, "maxSeverity": "NONE", "reports": []any{}},
		"com.example.other":    "kept",
	}

	record := catalogRecord(t, jsonArtifact(t, catalogEntries(
		map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# unscanned", "extensions": spoofed},
		map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# scanned", "extensions": spoofed},
	)))

	entry, err := injectInline(t, record, []EntryScanResult{
		completedRun("/modules/1/artifact/json/entries/1", "SKILL", false, securityv1.ScanSeverityHigh, 1),
	})
	require.NoError(t, err)

	entries := projectedEntries(t, entry.GetData())

	unscanned, _ := entries[0]["extensions"].(map[string]any)
	assert.NotContains(t, unscanned, ScanResultExtensionKey, "the publisher's verdict is removed even with no scan")
	assert.Equal(t, "kept", unscanned["com.example.other"], "other extensions are left alone")

	scanned := entryManifest(t, entries[1])
	assert.Equal(t, false, scanned["isSafe"], "the registry's verdict replaces the publisher's")
}

// A document carried as raw bytes is scanned at ".../artifact/data/entries/I".
func TestRecordToCatalog_EntryScanManifest_DataArtifact(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(catalogEntries(
		map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# skill"},
	))
	require.NoError(t, err)

	record := catalogRecord(t, &oasftypesv1.Descriptor{MediaType: CatalogMediaType, Data: raw})

	entry, err := injectInline(t, record, []EntryScanResult{
		completedRun("/modules/1/artifact/data/entries/0", "SKILL", true, securityv1.ScanSeverityInfo, 1),
	})
	require.NoError(t, err)

	manifest := entryManifest(t, projectedEntries(t, entry.GetData())[0])
	assert.Equal(t, true, manifest["isSafe"])
	assert.Equal(t, securityv1.ScanSeverityInfo, manifest["maxSeverity"])
}

// A record with several projectable modules becomes a container whose nested
// AI Catalog entry carries the document; its entries get manifests too.
// An AI Catalog record is linked at its export, which serves the document as
// its publisher signed it, so no scan manifest is written into it, also when
// it is nested in a record with several artifacts.
func TestRecordToCatalog_EntryScanManifest_LinkedCatalog(t *testing.T) {
	t.Parallel()

	record := catalogRecord(t,
		jsonArtifact(t, catalogEntries(map[string]any{"type": ProtocolAgentSkillsMdMediaType, "data": "# skill"})),
		&oasftypesv1.Module{Name: "integration/mcp", Data: toStruct(t, map[string]any{"name": "server"})},
	)

	container, err := RecordToCatalog(record, WithEntryScanResults([]EntryScanResult{
		completedRun("/modules/1/artifact/json/entries/0", "SKILL", false, securityv1.ScanSeverityMedium, 3),
	}))
	require.NoError(t, err)
	require.Equal(t, CatalogMediaType, container.GetType())

	for _, value := range container.GetData().GetStructValue().GetFields()["entries"].GetListValue().GetValues() {
		if fields := value.GetStructValue().GetFields(); fields["type"].GetStringValue() == CatalogMediaType {
			assert.Contains(t, fields["url"].GetStringValue(), "/export?format=ai-catalog")
			assert.Nil(t, fields["data"])
		}
	}
}

// injectInline writes the scan manifests into the inline document of the
// record's AI Catalog module, as an embedded copy of it would carry them.
func injectInline(t *testing.T, record coretypes.Record, results []EntryScanResult) (*CatalogEntry, error) {
	t.Helper()

	for _, module := range knownCatalogModules(record) {
		if module.GetName() != AICatalogModuleName {
			continue
		}

		document := module.GetArtifact().JSON
		if document == nil {
			require.NoError(t, json.Unmarshal(module.GetArtifact().Data, &document))
		}

		entry := &CatalogEntry{Artifact: &CatalogEntry_Data{Data: structpb.NewStructValue(toStruct(t, document))}}
		injectEntryScanManifests(entry, module, results)

		return entry, nil
	}

	return nil, errors.New("record has no AI Catalog module")
}

func TestEntryIndex(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		pointer string
		want    int
		ok      bool
	}{
		{"json/entries/0", 0, true},
		{"data/entries/12", 12, true},
		{"json/entries/", 0, false},
		{"json/entries/1/data", 0, false},
		{"json/entries/+1", 0, false},
		{"json/entries/-1", 0, false},
		{"urls/0", 0, false},
	} {
		got, ok := entryIndex(tc.pointer)
		assert.Equal(t, tc.ok, ok, tc.pointer)
		assert.Equal(t, tc.want, got, tc.pointer)
	}
}
