// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scan

import (
	"testing"

	scanv1 "github.com/agntcy/dir/api/security/v1"
	"github.com/agntcy/dir/utils/scanner"
)

func TestBuildScanReport_RollsUpCatalogEntries(t *testing.T) {
	t.Parallel()

	entry := "/modules/1/artifact/json/entries/0"
	other := "/modules/1/artifact/data/entries/2"
	names := map[string]scanner.CatalogEntryName{
		entry: {Identifier: "urn:example:weather", Version: "2.0.0"},
		other: {Identifier: "urn:example:cards"},
	}

	report := buildScanReport("mcp", &scanner.ScanResult{Safe: false, Version: "1.2.3"}, []*scanner.ScanResult{
		// The record and the module are not entries.
		completed("", true, scanner.SeverityInfo, 1),
		completed("/modules/1", false, scanner.SeverityError, 4),
		// A pointer into an entry is not the entry.
		completed(entry+"/tools/0", false, scanner.SeverityError, 9),
		completed(entry, true, scanner.SeverityInfo, 0),
		completed(entry, false, scanner.SeverityError, 2),
		failed(entry),
		completed(other, true, scanner.SeverityWarning, 1),
	}, names)

	if len(report.GetEntries()) != 2 {
		t.Fatalf("entries = %d, want 2: %+v", len(report.GetEntries()), report.GetEntries())
	}

	// Ordered by identifier. "cards" sorts before "weather".
	gotOther := report.GetEntries()[0]
	if gotOther.GetIdentifier() != "urn:example:cards" || gotOther.GetVersion() != "" || !gotOther.GetIsSafe() ||
		gotOther.GetStatus() != scanv1.ScanStatus_SCAN_STATUS_COMPLETED ||
		gotOther.GetFindingCount() != 1 ||
		gotOther.GetMaxSeverity() != scanv1.Severity_SEVERITY_MEDIUM {
		t.Errorf("other entry = %+v", gotOther)
	}

	got := report.GetEntries()[1]
	if got.GetIdentifier() != "urn:example:weather" || got.GetVersion() != "2.0.0" || got.GetIsSafe() ||
		got.GetStatus() != scanv1.ScanStatus_SCAN_STATUS_PARTIAL ||
		got.GetFindingCount() != 2 ||
		got.GetMaxSeverity() != scanv1.Severity_SEVERITY_HIGH {
		t.Errorf("entry = %+v", got)
	}
}

func TestBuildScanReport_FailedEntryIsNotSafe(t *testing.T) {
	t.Parallel()

	entry := "/modules/0/artifact/json/entries/3"

	report := buildScanReport("mcp", &scanner.ScanResult{}, []*scanner.ScanResult{
		failed(entry),
		failed(entry),
	}, map[string]scanner.CatalogEntryName{
		entry: {Identifier: "urn:example:weather", Version: "1.0.0"},
	})

	if len(report.GetEntries()) != 1 {
		t.Fatalf("entries = %d", len(report.GetEntries()))
	}

	got := report.GetEntries()[0]
	if got.GetIsSafe() || got.GetStatus() != scanv1.ScanStatus_SCAN_STATUS_FAILED ||
		got.GetFindingCount() != 0 || got.GetMaxSeverity() != scanv1.Severity_SEVERITY_NONE {
		t.Errorf("failed entry = %+v", got)
	}
}

func TestBuildScanReport_NoEntriesOmitsTheField(t *testing.T) {
	t.Parallel()

	report := buildScanReport("skill", &scanner.ScanResult{Safe: true}, []*scanner.ScanResult{
		completed("/modules/0", true, scanner.SeverityInfo, 0),
	}, nil)

	if report.GetEntries() != nil {
		t.Errorf("module target should not produce entries, got %+v", report.GetEntries())
	}
}

func completed(target string, safe bool, severity scanner.FindingSeverity, n int) *scanner.ScanResult {
	findings := make([]scanner.Finding, n)
	for i := range findings {
		findings[i] = scanner.Finding{Severity: severity, Message: "issue"}
	}

	return &scanner.ScanResult{Target: target, Safe: safe, Findings: findings}
}

func failed(target string) *scanner.ScanResult {
	return &scanner.ScanResult{Target: target, Skipped: true, FailureReason: scanner.FailureEndpointUnreachable}
}
