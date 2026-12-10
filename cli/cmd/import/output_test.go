// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/agntcy/dir-importer/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateOutputFormat(t *testing.T) {
	t.Parallel()

	require.NoError(t, validateOutputFormat(outputFormatHuman))
	require.NoError(t, validateOutputFormat(outputFormatJSONL))

	err := validateOutputFormat("json")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported output format")
}

func TestPrintImportResultJSONLReplacesSummary(t *testing.T) {
	withOutputFormat(t, outputFormatJSONL, false)

	cmd, stdout, stderr := newOutputCmd()
	result := &types.ImportResult{
		TotalRecords:  3,
		ImportedCount: 1,
		SkippedCount:  1,
		FailedCount:   1,
		Errors:        []error{errors.New("fetch error: registry unavailable")},
		Records: []types.ImportRecord{
			{Index: 0, CID: "bafyimported", ImportStatus: types.ImportStatusImported},
			{Index: 1, CID: "bafyskipped", ImportStatus: types.ImportStatusSkipped},
			{Index: 2, ImportStatus: types.ImportStatusFailed, Error: "push failed"},
		},
	}

	require.NoError(t, printImportResult(cmd, result))

	out := stdout.String()
	assert.NotContains(t, out, "Import Summary")
	assert.NotContains(t, out, "fetch error")
	assert.Contains(t, stderr.String(), "fetch error: registry unavailable")
	assert.NotContains(t, stderr.String(), "dry run")

	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	require.Len(t, lines, 3)
	assert.JSONEq(t, `{"index":0,"cid":"bafyimported","importStatus":"imported"}`, lines[0])
	assert.JSONEq(t, `{"index":1,"cid":"bafyskipped","importStatus":"skipped"}`, lines[1])
	assert.JSONEq(t, `{"index":2,"importStatus":"failed","error":"push failed"}`, lines[2])
}

func TestPrintImportResultJSONLPreview(t *testing.T) {
	withOutputFormat(t, outputFormatJSONL, true)

	cmd, stdout, stderr := newOutputCmd()
	result := &types.ImportResult{
		OutputDir: "import-dry-run-test",
		Records: []types.ImportRecord{
			{Index: 0, CID: "bafypreview", ImportStatus: types.ImportStatusPreview},
		},
	}

	require.NoError(t, printImportResult(cmd, result))

	out := stdout.String()
	errOut := stderr.String()

	assert.NotContains(t, out, "dry run")
	assert.NotContains(t, out, "import-dry-run-test")
	assert.Contains(t, errOut, "This was a dry run. No records were actually imported.")
	assert.Contains(t, errOut, "Records saved to directory: import-dry-run-test")
	assert.JSONEq(t, `{"index":0,"cid":"bafypreview","importStatus":"preview"}`, strings.TrimSpace(out))
}

func TestPrintImportResultJSONLFetchErrorWithoutRecords(t *testing.T) {
	withOutputFormat(t, outputFormatJSONL, false)

	cmd, stdout, stderr := newOutputCmd()
	result := &types.ImportResult{
		Errors: []error{errors.New("fetch error: registry unavailable")},
	}

	require.NoError(t, printImportResult(cmd, result))

	assert.Empty(t, stdout.String())
	assert.Contains(t, stderr.String(), "fetch error: registry unavailable")
}

func TestPrintImportResultJSONLEmpty(t *testing.T) {
	withOutputFormat(t, outputFormatJSONL, false)

	cmd, stdout, stderr := newOutputCmd()

	require.NoError(t, printImportResult(cmd, &types.ImportResult{}))
	assert.Empty(t, stdout.String())
	assert.Empty(t, stderr.String())
}

func TestPrintImportResultHumanSummary(t *testing.T) {
	withOutputFormat(t, outputFormatHuman, false)

	cmd, stdout, stderr := newOutputCmd()
	result := &types.ImportResult{
		TotalRecords:  1,
		ImportedCount: 1,
		Errors:        []error{errors.New("fetch error: registry unavailable")},
		Records: []types.ImportRecord{
			{Index: 0, CID: "bafyimported", ImportStatus: types.ImportStatusImported},
		},
	}

	require.NoError(t, printImportResult(cmd, result))

	out := stdout.String()
	assert.Contains(t, out, "=== Import Summary ===")
	assert.Contains(t, out, "Imported:        1")
	assert.Contains(t, out, "fetch error: registry unavailable")
	assert.NotContains(t, out, "bafyimported")
	assert.Empty(t, stderr.String())
}

func TestPrintImportResultRejectsUnknownFormat(t *testing.T) {
	withOutputFormat(t, "raw", false)

	cmd, stdout, stderr := newOutputCmd()
	err := printImportResult(cmd, &types.ImportResult{})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported output format")
	assert.Empty(t, stdout.String())
	assert.Empty(t, stderr.String())
}

func withOutputFormat(t *testing.T, format string, dryRun bool) {
	t.Helper()

	originalFormat, originalDryRun := opts.OutputFormat, opts.DryRun
	opts.OutputFormat = format
	opts.DryRun = dryRun

	t.Cleanup(func() {
		opts.OutputFormat = originalFormat
		opts.DryRun = originalDryRun
	})
}

func newOutputCmd() (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	cmd := &cobra.Command{}
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}

	cmd.SetOut(stdout)
	cmd.SetErr(stderr)

	return cmd, stdout, stderr
}
