// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	securityv1 "github.com/agntcy/dir/api/security/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// Scan statuses of an entry scan manifest. A scanner run either completed or
// failed; a scanner or entry with both is partial.
const (
	entryScanStatusCompleted = "completed"
	entryScanStatusPartial   = "partial"
	entryScanStatusFailed    = "failed"
)

// EntryScanResult is one scanner run against a value in a record, located by
// an RFC 6901 JSON pointer. Runs against an AI Catalog entry have a target of
// "/modules/N/artifact/json/entries/I" or "/modules/N/artifact/data/entries/I".
type EntryScanResult interface {
	GetTarget() string
	GetScannerType() string
	GetIsSafe() bool
	GetMaxSeverity() string
	GetFindingCount() int
	GetStatus() string
	GetUpdatedAt() time.Time
}

// WithEntryScanResults embeds a scan manifest in each AI Catalog entry that
// results target, as extensions[ScanResultExtensionKey] on that entry.
func WithEntryScanResults(results []EntryScanResult) ConvertOption {
	return func(opts *convertOptions) {
		opts.entryScanResults = results
	}
}

// injectEntryScanManifests sets the scan manifest of every entry of an AI
// Catalog module's document. The document is publisher data, so a manifest
// already present on an entry is removed first: only this registry's scans
// may appear under ScanResultExtensionKey. An entry no result targets has no
// manifest, which reads as not scanned.
func injectEntryScanManifests(entry *CatalogEntry, module recordModule, results []EntryScanResult) {
	if module.GetName() != AICatalogModuleName {
		return
	}

	document := entry.GetData().GetStructValue()
	if document == nil {
		return
	}

	byEntry := entryScanResultsByIndex(module.index, results)

	for i, value := range document.GetFields()["entries"].GetListValue().GetValues() {
		if catalogEntry := value.GetStructValue(); catalogEntry != nil {
			setEntryScanManifest(catalogEntry, byEntry[i])
		}
	}
}

// entryScanResultsByIndex groups the results that target an entry of the
// module at moduleIndex by entry index. Other targets are ignored.
func entryScanResultsByIndex(moduleIndex int, results []EntryScanResult) map[int][]EntryScanResult {
	prefix := fmt.Sprintf("/modules/%d/artifact/", moduleIndex)
	byEntry := make(map[int][]EntryScanResult)

	for _, result := range results {
		rest, ok := strings.CutPrefix(result.GetTarget(), prefix)
		if !ok {
			continue
		}

		index, ok := entryIndex(rest)
		if !ok {
			continue
		}

		byEntry[index] = append(byEntry[index], result)
	}

	return byEntry
}

// entryIndex parses "json/entries/I" or "data/entries/I". A pointer into an
// entry, rather than to it, does not parse.
func entryIndex(pointer string) (int, bool) {
	for _, base := range []string{"json/entries/", "data/entries/"} {
		digits, ok := strings.CutPrefix(pointer, base)
		if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
			continue
		}

		index, err := strconv.Atoi(digits)
		if err != nil {
			return 0, false
		}

		return index, true
	}

	return 0, false
}

func setEntryScanManifest(entry *structpb.Struct, results []EntryScanResult) {
	if entry.Fields == nil {
		entry.Fields = make(map[string]*structpb.Value)
	}

	extensions := entry.GetFields()["extensions"].GetStructValue()
	if extensions != nil {
		delete(extensions.GetFields(), ScanResultExtensionKey)
	}

	if len(results) == 0 {
		return
	}

	manifest, err := buildEntryScanManifestValue(results)
	if err != nil {
		return
	}

	if extensions == nil {
		extensions = &structpb.Struct{Fields: make(map[string]*structpb.Value)}
		entry.Fields["extensions"] = structpb.NewStructValue(extensions)
	}

	if extensions.Fields == nil {
		extensions.Fields = make(map[string]*structpb.Value)
	}

	extensions.Fields[ScanResultExtensionKey] = manifest
}

// entryScannerSummary combines one scanner's runs against an entry. An MCP
// entry has one run per endpoint and subcommand.
type entryScannerSummary struct {
	completed    int
	failed       int
	isSafe       bool
	maxSeverity  string
	findingCount int
	updatedAt    time.Time
}

func (s *entryScannerSummary) status() string {
	switch {
	case s.failed == 0:
		return entryScanStatusCompleted
	case s.completed == 0:
		return entryScanStatusFailed
	default:
		return entryScanStatusPartial
	}
}

// buildEntryScanManifestValue builds the manifest of one entry. It has the
// shape of the record's manifest, plus a status and a finding count. A failed
// run reached no verdict, so it never makes a scanner safe: a scanner whose
// every run failed is reported with isSafe false and status failed, and the
// entry is safe only when some scanner completed and every scanner that
// completed found it safe.
func buildEntryScanManifestValue(results []EntryScanResult) (*structpb.Value, error) {
	byScanner := summarizeEntryScanners(results)

	scanners := make([]string, 0, len(byScanner))
	for scanner := range byScanner {
		scanners = append(scanners, scanner)
	}

	sort.Strings(scanners)

	var (
		reports           = make([]any, 0, len(scanners))
		anyCompleted      bool
		allCompleted      = true
		entrySafe         = true
		entrySeverity     = securityv1.ScanSeverityNone
		entryFindingCount int
	)

	for _, scanner := range scanners {
		summary := byScanner[scanner]
		status := summary.status()
		allCompleted = allCompleted && status == entryScanStatusCompleted

		if summary.completed > 0 {
			anyCompleted = true
			entrySafe = entrySafe && summary.isSafe
			entrySeverity = higherSeverity(entrySeverity, summary.maxSeverity)
		}

		entryFindingCount += summary.findingCount

		reports = append(reports, map[string]any{
			"scannerType":  scanner,
			"status":       status,
			"isSafe":       summary.completed > 0 && summary.isSafe,
			"maxSeverity":  summary.maxSeverity,
			"findingCount": summary.findingCount,
			"updatedAt":    summary.updatedAt.UTC().Format(time.RFC3339),
		})
	}

	entryStatus := entryScanStatusPartial

	switch {
	case allCompleted:
		entryStatus = entryScanStatusCompleted
	case !anyCompleted:
		entryStatus = entryScanStatusFailed
	}

	return structpb.NewValue(map[string]any{ //nolint:wrapcheck
		"status":       entryStatus,
		"isSafe":       anyCompleted && entrySafe,
		"maxSeverity":  entrySeverity,
		"findingCount": entryFindingCount,
		"reports":      reports,
	})
}

// summarizeEntryScanners combines an entry's runs per scanner type.
func summarizeEntryScanners(results []EntryScanResult) map[string]*entryScannerSummary {
	byScanner := make(map[string]*entryScannerSummary)

	for _, result := range results {
		summary, ok := byScanner[result.GetScannerType()]
		if !ok {
			summary = &entryScannerSummary{isSafe: true, maxSeverity: securityv1.ScanSeverityNone}
			byScanner[result.GetScannerType()] = summary
		}

		if result.GetUpdatedAt().After(summary.updatedAt) {
			summary.updatedAt = result.GetUpdatedAt()
		}

		if result.GetStatus() != entryScanStatusCompleted {
			summary.failed++

			continue
		}

		summary.completed++
		summary.findingCount += result.GetFindingCount()
		summary.isSafe = summary.isSafe && result.GetIsSafe()
		summary.maxSeverity = higherSeverity(summary.maxSeverity, result.GetMaxSeverity())
	}

	return byScanner
}

func higherSeverity(a, b string) string {
	if securityv1.ScanSeverityIndex(b) > securityv1.ScanSeverityIndex(a) {
		return b
	}

	return a
}
