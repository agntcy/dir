// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	corev1 "github.com/agntcy/dir/api/core/v1"
	searchv1 "github.com/agntcy/dir/api/search/v1"
	"github.com/agntcy/dir/client/streaming"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

type recordingClient struct {
	pushed []*corev1.Record
}

func (c *recordingClient) Push(_ context.Context, record *corev1.Record) (*corev1.RecordRef, error) {
	c.pushed = append(c.pushed, record)

	return &corev1.RecordRef{Cid: "pushed"}, nil
}

func (c *recordingClient) SearchCIDs(context.Context, *searchv1.SearchCIDsRequest) (streaming.StreamResult[searchv1.SearchCIDsResponse], error) {
	return nil, nil //nolint:nilnil // The test never reads the result.
}

func (c *recordingClient) PullBatch(context.Context, []*corev1.RecordRef) ([]*corev1.Record, error) {
	return nil, nil
}

func testRecord(t *testing.T, name string) *corev1.Record {
	t.Helper()

	data, err := structpb.NewStruct(map[string]any{
		"name":           name,
		"version":        "1.0.0",
		"schema_version": "1.1.0",
		"description":    "test record",
		"skills":         []any{map[string]any{"name": "old/skill"}},
	})
	require.NoError(t, err)

	return &corev1.Record{Data: data}
}

func TestOverlayClientAppliesOverlayBeforePush(t *testing.T) {
	inner := &recordingClient{}
	c := &overlayClient{
		ClientInterface: inner,
		overlay: recordOverlay{
			replaceSkills: []enricherconfig.TaxonomyClass{{Name: "new/skill", ID: 5}},
			modules:       []map[string]any{{"name": "external/platform"}},
		},
	}

	ref, err := c.Push(t.Context(), testRecord(t, "example.com/a"))
	require.NoError(t, err)
	assert.Equal(t, "pushed", ref.GetCid())

	require.Len(t, inner.pushed, 1)

	fields := inner.pushed[0].GetData().GetFields()
	skill := fields["skills"].GetListValue().GetValues()[0].GetStructValue().GetFields()
	assert.Equal(t, "new/skill", skill["name"].GetStringValue())
	assert.InDelta(t, 5, skill["id"].GetNumberValue(), 0)
	assert.Equal(t, "external/platform", fields["modules"].GetListValue().GetValues()[0].GetStructValue().GetFields()["name"].GetStringValue())
}

func TestOverlayClientRejectsRecordWithoutData(t *testing.T) {
	inner := &recordingClient{}
	c := &overlayClient{ClientInterface: inner, overlay: recordOverlay{modules: []map[string]any{{"name": "m"}}}}

	_, err := c.Push(t.Context(), &corev1.Record{})
	require.Error(t, err)
	assert.Empty(t, inner.pushed, "a record the overlay cannot change is not pushed")
}

func TestImporterClientSkipsWrapperWithoutOverlay(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "static", "--type", "mcp-registry", "--url", "https://example.com",
		"--skill", "a/b", "--domain", "c/d")
	require.NoError(t, o.loadConfig(flags))

	assert.False(t, o.recordOverlay().needed())
}

func writeDryRunRecord(t *testing.T, dir string, rec *corev1.Record) string {
	t.Helper()

	payload, err := rec.GetData().MarshalJSON()
	require.NoError(t, err)

	path := filepath.Join(dir, rec.GetCid()+".record.json")
	require.NoError(t, os.WriteFile(path, payload, 0o600))

	return path
}

func TestOverlayDryRunFileRenamesToNewCID(t *testing.T) {
	dir := t.TempDir()
	rec := testRecord(t, "example.com/a")
	old := writeDryRunRecord(t, dir, rec)

	over := recordOverlay{replaceSkills: []enricherconfig.TaxonomyClass{{Name: "new/skill"}}}
	require.NoError(t, overlayDryRunFile(old, over))

	files := dryRunFiles(dir)
	require.Len(t, files, 1)
	assert.NotContains(t, files, filepath.Base(old), "the file is named after the updated record's CID")
}

// TestApplyOverlayToDryRunDirLeavesEarlierRecordsAlone checks that an
// --output-dir that already holds records from an earlier run is not rewritten:
// only the files this run produced get the overlay.
func TestApplyOverlayToDryRunDirLeavesEarlierRecordsAlone(t *testing.T) {
	dir := t.TempDir()
	earlier := writeDryRunRecord(t, dir, testRecord(t, "example.com/earlier"))
	earlierBytes, err := os.ReadFile(earlier)
	require.NoError(t, err)

	before := dryRunFiles(dir)
	require.Len(t, before, 1)

	// The "run" adds a new record file.
	fresh := writeDryRunRecord(t, dir, testRecord(t, "example.com/fresh"))

	over := recordOverlay{replaceSkills: []enricherconfig.TaxonomyClass{{Name: "new/skill"}}}
	require.NoError(t, applyOverlayToDryRunDir(dir, over, before))

	got, err := os.ReadFile(earlier)
	require.NoError(t, err, "the earlier record keeps its name")
	assert.Equal(t, string(earlierBytes), string(got), "and its content")

	_, err = os.Stat(fresh)
	assert.True(t, os.IsNotExist(err), "the new record was rewritten under its new CID")

	assert.Len(t, dryRunFiles(dir), 2)
}

func TestApplyOverlayToDryRunDirRewritesFilesTheRunOverwrote(t *testing.T) {
	dir := t.TempDir()
	path := writeDryRunRecord(t, dir, testRecord(t, "example.com/a"))
	before := dryRunFiles(dir)

	// The run wrote the same file again, so its modification time moved.
	future := time.Now().Add(time.Hour)
	require.NoError(t, os.Chtimes(path, future, future))

	over := recordOverlay{replaceSkills: []enricherconfig.TaxonomyClass{{Name: "new/skill"}}}
	require.NoError(t, applyOverlayToDryRunDir(dir, over, before))

	_, err := os.Stat(path)
	assert.True(t, os.IsNotExist(err))
}

func TestApplyOverlayToDryRunDirNeedsNothingWithoutOverlay(t *testing.T) {
	require.NoError(t, applyOverlayToDryRunDir(filepath.Join(t.TempDir(), "missing"), recordOverlay{}, nil))
}
