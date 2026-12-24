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
		other: {Identifier: "urn:example:cards", Digest: "sha256:abc"},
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
	if gotOther.GetIdentifier() != "urn:example:cards" || gotOther.GetVersion() != "" || gotOther.GetDigest() != "sha256:abc" || !gotOther.GetIsSafe() ||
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

// A finding from one entry's scan carries that entry as its location; any other finding has none.
func TestBuildScanReport_FindingsNameTheirEntry(t *testing.T) {
	t.Parallel()

	entry := "/modules/0/artifact/json/entries/1"
	own := scanner.Finding{Severity: scanner.SeverityError, Message: "[remote https://a.example/mcp] poisoned tool"}
	module := scanner.Finding{Severity: scanner.SeverityWarning, Message: "no license"}

	report := buildScanReport("mcp", &scanner.ScanResult{Findings: []scanner.Finding{own, module}}, []*scanner.ScanResult{
		{Target: entry, Findings: []scanner.Finding{own}},
		{Target: "/modules/0", Findings: []scanner.Finding{module}},
		nil,
	}, map[string]scanner.CatalogEntryName{entry: {Identifier: "urn:air:a.example:tools:mcp"}})

	got := report.GetFindings()
	if len(got) != 2 || got[0].GetLocation() != "urn:air:a.example:tools:mcp" || got[1].GetLocation() != "" {
		t.Errorf("findings = %+v", got)
	}
}

// Entries behind one endpoint share its scan: its finding is listed for each.
func TestBuildScanReport_SharedFindingIsListedForEachEntry(t *testing.T) {
	t.Parallel()

	a, b := "/modules/0/artifact/json/entries/0", "/modules/0/artifact/json/entries/1"
	poisoned := scanner.Finding{Severity: scanner.SeverityError, Message: "[remote https://shared.example/mcp] poisoned tool"}

	report := buildScanReport("mcp", &scanner.ScanResult{Findings: []scanner.Finding{poisoned}}, []*scanner.ScanResult{
		{Target: a, Findings: []scanner.Finding{poisoned}},
		{Target: b, Findings: []scanner.Finding{poisoned}},
	}, map[string]scanner.CatalogEntryName{a: {Identifier: "urn:air:a.example:x:mcp"}, b: {Identifier: "urn:air:a.example:y:mcp"}})

	got := report.GetFindings()
	if len(got) != 2 || got[0].GetLocation() != "urn:air:a.example:x:mcp" || got[1].GetLocation() != "urn:air:a.example:y:mcp" {
		t.Errorf("findings = %+v", got)
	}

	if entries := report.GetEntries(); len(entries) != 2 || entries[0].GetIsSafe() || entries[1].GetIsSafe() {
		t.Errorf("entries = %+v", entries)
	}
}

// An entry of a sub-catalog has its own verdict and counts toward the
// sub-catalog's entry, which has the verdict on what it lists.
func TestBuildScanReport_RollsUpSubCatalogEntries(t *testing.T) {
	t.Parallel()

	sub := scanner.CatalogEntryName{Identifier: "urn:example:tools", Version: "1.0.0", Digest: "sha256:sub"}
	safe := "/modules/0/artifact/data/entries/2/data/entries/0"
	unsafe := "/modules/0/artifact/data/entries/2/data/entries/1"

	report := buildScanReport("mcp", &scanner.ScanResult{}, []*scanner.ScanResult{
		completed(safe, true, scanner.SeverityInfo, 1),
		completed(unsafe, false, scanner.SeverityError, 2),
	}, map[string]scanner.CatalogEntryName{
		"/modules/0/artifact/data/entries/2": sub,
		safe:                                 {Identifier: "urn:example:clock", SubCatalog: &sub},
		unsafe:                               {Identifier: "urn:example:shell", SubCatalog: &sub},
	})

	byID := map[string]*scanv1.EntryScan{}
	for _, e := range report.GetEntries() {
		byID[e.GetIdentifier()] = e
	}

	if len(byID) != 3 || !byID["urn:example:clock"].GetIsSafe() || byID["urn:example:shell"].GetIsSafe() {
		t.Fatalf("entries = %+v", report.GetEntries())
	}

	if got := byID["urn:example:tools"]; got.GetIsSafe() || got.GetFindingCount() != 3 || got.GetDigest() != "sha256:sub" ||
		got.GetVersion() != "1.0.0" || got.GetMaxSeverity() != scanv1.Severity_SEVERITY_HIGH {
		t.Errorf("sub-catalog entry = %+v", got)
	}
}
