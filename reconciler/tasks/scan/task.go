// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package scan implements the security scan reconciler task.
// It scans records that have no recent scan result using mcp-scanner and
// skill-scanner, then persists the outcome as OCI referrers and DB rows.
package scan

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
	scanv1 "github.com/agntcy/dir/api/security/v1"
	gormdb "github.com/agntcy/dir/server/database/gorm"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/logging"
	"github.com/agntcy/dir/utils/scanner"
)

var logger = logging.Logger("reconciler/scan")

// Task implements the security scan reconciler task.
type Task struct {
	config   Config
	db       types.DatabaseAPI
	store    types.StoreAPI
	refStore types.ReferrerStoreAPI
	runners  []scanner.Runner

	// notApplicable holds the records no runner applies to, each until its scan
	// TTL ends. No scan_reports row is written for them, so without this
	// GetRecordsNeedingScan returns them on every pass. Run is never called
	// concurrently, so the map needs no lock.
	notApplicable map[string]time.Time
}

// NewTask creates a new scan task.
// store must implement both types.StoreAPI and types.ReferrerStoreAPI.
func NewTask(config Config, db types.DatabaseAPI, store types.StoreAPI, refStore types.ReferrerStoreAPI) (*Task, error) {
	runners := []scanner.Runner{
		scanner.NewMCPRunner(scanner.MCPConfig{
			CLIPath:                config.GetMCPCLIPath(),
			ProcessTimeout:         config.GetProcessTimeout(),
			DisableEndpointScan:    config.DisableEndpointScan,
			AllowPrivateEndpoints:  config.AllowPrivateEndpoints,
			AllowInsecureTransport: config.AllowInsecureTransport,
		}),
		scanner.NewSkillRunner(scanner.SkillConfig{
			CLIPath:                config.GetSkillCLIPath(),
			ProcessTimeout:         config.GetProcessTimeout(),
			DisableURLFetch:        config.DisableEndpointScan,
			AllowPrivateEndpoints:  config.AllowPrivateEndpoints,
			AllowInsecureTransport: config.AllowInsecureTransport,
		}),
		scanner.NewA2ARunner(scanner.A2AConfig{
			CLIPath:                config.GetA2ACLIPath(),
			ProcessTimeout:         config.GetProcessTimeout(),
			DisableURLFetch:        config.DisableEndpointScan,
			AllowPrivateEndpoints:  config.AllowPrivateEndpoints,
			AllowInsecureTransport: config.AllowInsecureTransport,
		}),
	}

	// SCANNER_TYPE_UNSPECIFIED is the bucket every third-party scanner lands
	// in, so a runner missing from toProtoScannerType would publish reports
	// indistinguishable from theirs. Fail at startup rather than let pruning
	// silently skip that runner's reports for the life of the deployment.
	for _, r := range runners {
		if toProtoScannerType(r.Name()) == scanv1.ScannerType_SCANNER_TYPE_UNSPECIFIED {
			return nil, fmt.Errorf("scan runner %q has no ScannerType enum value", r.Name())
		}
	}

	return &Task{
		config:        config,
		db:            db,
		store:         store,
		refStore:      refStore,
		runners:       runners,
		notApplicable: map[string]time.Time{},
	}, nil
}

// Name returns the task name.
func (t *Task) Name() string { return "scan" }

// Interval returns how often this task should run.
func (t *Task) Interval() time.Duration { return t.config.GetInterval() }

// IsEnabled returns whether this task is enabled.
func (t *Task) IsEnabled() bool { return t.config.Enabled }

// Run fetches records that have no recent scan result and scans each one.
func (t *Task) Run(ctx context.Context) error {
	logger.Debug("Running security scan task")

	records, err := t.db.GetRecordsNeedingScan(t.config.GetTTL())
	if err != nil {
		return fmt.Errorf("get records needing scan: %w", err)
	}

	now := time.Now()

	maps.DeleteFunc(t.notApplicable, func(_ string, until time.Time) bool { return !now.Before(until) })

	pending := records[:0]

	for _, r := range records {
		if _, known := t.notApplicable[r.GetCid()]; !known {
			pending = append(pending, r)
		}
	}

	if len(pending) == 0 {
		logger.Info("No records need scanning")

		return nil
	}

	logger.Info("Processing records for security scan", "count", len(pending))

	var succeeded, failed, notApplicable int

	for _, r := range pending {
		cid := r.GetCid()

		applied, err := t.scanRecord(ctx, cid)

		switch {
		case err != nil:
			logger.Warn("Scan failed for record", "cid", cid, "error", err)

			failed++
		case !applied:
			t.notApplicable[cid] = now.Add(t.config.GetTTL())
			notApplicable++
		default:
			succeeded++
		}
	}

	logger.Info("Security scan complete", "succeeded", succeeded, "failed", failed, "not_applicable", notApplicable)

	return nil
}

// scanRecord pulls the record from the store, runs each runner, and persists results.
// A failure for one runner does not abort the others. It reports whether a
// result was stored: when a runner applied to the record, or when sub-catalogs
// it could not fetch left no runner anything to scan.
func (t *Task) scanRecord(ctx context.Context, recordCID string) (bool, error) {
	rec, err := t.store.Pull(ctx, &corev1.RecordRef{Cid: recordCID})
	if err != nil {
		return false, fmt.Errorf("pull record: %w", err)
	}

	// A linked AI Catalog, and the sub-catalogs it links, are fetched once, so
	// the entry names and every runner read the same documents. One that
	// cannot be had leaves its entries unscanned. A sub-catalog that cannot be
	// had is a failed entry of each runner's scan, so it shows, and the scan
	// is partial, or failed when nothing else was scanned.
	var subCatalogs []*scanner.ScanResult

	if !t.config.DisableEndpointScan {
		embedded, err := scanner.EmbedLinkedCatalog(ctx, rec, t.config.AllowPrivateEndpoints, t.config.AllowInsecureTransport)
		if err != nil {
			logger.Warn("Linked AI Catalog not fetched", "cid", recordCID, "error", oneLine(err.Error()))
		}

		rec, subCatalogs = scanner.EmbedSubCatalogs(ctx, embedded, t.config.AllowPrivateEndpoints, t.config.AllowInsecureTransport)
		for _, s := range subCatalogs {
			logger.Warn("Sub-catalog not fetched", "cid", recordCID, "target", s.Target, "reason", s.FailureReason, "detail", oneLine(s.SkippedReason))
		}
	}

	var (
		anyErr  error
		applied bool
	)

	// Resolved once: every runner's report names entries the same way.
	entryNames := scanner.CatalogEntryNames(rec)

	for _, r := range t.runners {
		result, invocations, err := r.Run(ctx, rec)
		if err != nil {
			logger.Warn("Runner failed", "runner", r.Name(), "cid", recordCID, "error", err)
			anyErr = err

			// Persisted, not just logged: an unrecorded failure matches
			// GetRecordsNeedingScan on every pass, forever. No invocation
			// exists yet, so the row is this synthetic failure.
			applied = true

			t.recordOutcome(recordCID, r.Name(), &scanner.ScanResult{
				Skipped:       true,
				SkippedReason: err.Error(),
				FailureReason: scanner.ClassifyError(ctx, err),
			}, nil, nil)

			continue
		}

		if result.Skipped {
			if !result.FailureReason.IsFailure() {
				// Nothing of this runner's type to scan. Recording it would
				// mark every MCP-only record as failed for the skill and a2a
				// runners.
				logger.Debug("Runner not applicable to record", "runner", r.Name(), "cid", recordCID, "reason", oneLine(result.SkippedReason))

				continue
			}

			logger.Warn("Runner could not scan record", "runner", r.Name(), "cid", recordCID,
				"reason", result.FailureReason, "detail", oneLine(result.SkippedReason))

			applied = true

			t.recordOutcome(recordCID, r.Name(), result, invocations, nil)

			continue
		}

		for _, notice := range result.Notices {
			logger.Warn("Scan coverage reduced", "runner", r.Name(), "cid", recordCID, "notice", notice)
		}

		if len(subCatalogs) > 0 {
			invocations = append(invocations, subCatalogs...)
			result.Partial = true

			if result.SkippedReason == "" {
				result.SkippedReason, result.FailureReason = subCatalogs[0].SkippedReason, subCatalogs[0].FailureReason
			}
		}

		report := buildScanReport(r.Name(), result, invocations, entryNames)

		// Push as OCI referrer - failure is logged but does not block the gate.
		if pushErr := t.pushReferrer(ctx, recordCID, report); pushErr != nil {
			logger.Warn("Failed to push scan referrer", "runner", r.Name(), "cid", recordCID, "error", pushErr)
		}

		applied = true

		t.recordOutcome(recordCID, r.Name(), result, invocations, report)
	}

	// No runner had anything to scan, but what the sub-catalogs list could
	// not be seen, so the record is not one with nothing to scan.
	if !applied && len(subCatalogs) > 0 {
		t.recordSubCatalogFailure(recordCID, subCatalogs)

		applied = true
	}

	return applied, anyErr
}

// recordSubCatalogFailure stores the sub-catalogs that could not be fetched as
// each runner's failed scan, for a record that left no runner anything else to
// scan. Without a row, the record would be remembered as not applicable until
// its TTL ends; with one, it is retried on the failure's backoff.
func (t *Task) recordSubCatalogFailure(recordCID string, subCatalogs []*scanner.ScanResult) {
	result := &scanner.ScanResult{
		Skipped:       true,
		SkippedReason: subCatalogs[0].SkippedReason,
		FailureReason: subCatalogs[0].FailureReason,
	}

	for _, r := range t.runners {
		logger.Warn("Runner could not scan record", "runner", r.Name(), "cid", recordCID,
			"reason", result.FailureReason, "detail", oneLine(result.SkippedReason))

		t.recordOutcome(recordCID, r.Name(), result, subCatalogs, nil)
	}
}

// recordOutcome upserts the scan_reports row for one runner. A write failure is
// non-fatal.
//
// A row is written whether or not the scan reached a verdict, while the OCI
// referrer is pushed only for verdicts. Referrers sync to peers, and "I could
// not clone this repository" describes this node's network position rather than
// the record.
func (t *Task) recordOutcome(recordCID, runnerName string, result *scanner.ScanResult, invocations []*scanner.ScanResult, report *scanv1.ScanReport) {
	row := &gormdb.ScanReport{
		RecordCID:   recordCID,
		ScannerType: strings.ToUpper(runnerName),
		// False for every failure, since Safe is false whenever nothing ran.
		// The status gate in the safety filters is the real mechanism; this is
		// the backstop for a query that forgets it.
		IsSafe:        result.Safe,
		MaxSeverity:   scanv1.ScanSeverityNone,
		Status:        scanStatus(result),
		FailureReason: string(result.FailureReason),
		FailureDetail: result.SkippedReason,
		// This task ran the scanner. A referrer pushed alongside the row is
		// this node's report; ingest of a peer's report writes imported instead.
		Source: types.ScanSourceLocal,
	}

	if report != nil {
		row.MaxSeverity = maxSeverityString(report.GetFindings())
		row.FindingCount = len(report.GetFindings())
	}

	if err := t.db.UpsertScanReport(row, t.scanSchedule(result.FailureReason)); err != nil {
		logger.Warn("Failed to upsert scan report", "runner", runnerName, "cid", recordCID, "error", err)
	}

	t.recordInvocations(recordCID, runnerName, result, invocations)
}

// recordInvocations replaces the scan-result rows for one runner. A write failure
// is non-fatal. An empty invocation list is stored as one row for the record,
// which is how a runner that failed before producing any is kept.
func (t *Task) recordInvocations(recordCID, runnerName string, result *scanner.ScanResult, invocations []*scanner.ScanResult) {
	if len(invocations) == 0 {
		invocations = []*scanner.ScanResult{result}
	}

	rows := make([]types.ScanResultObject, len(invocations))
	for i, invocation := range invocations {
		rows[i] = invocationRow(invocation)
	}

	if err := t.db.ReplaceScanResults(recordCID, strings.ToUpper(runnerName), rows); err != nil {
		logger.Warn("Failed to store scan results", "runner", runnerName, "cid", recordCID, "error", err)
	}
}

func invocationRow(result *scanner.ScanResult) *gormdb.ScanResult {
	if result == nil {
		return &gormdb.ScanResult{
			MaxSeverity: scanv1.ScanSeverityNone,
			Status:      types.ScanStatusFailed,
			Args:        []string{},
		}
	}

	args := result.Args
	if args == nil {
		args = []string{}
	}

	return &gormdb.ScanResult{
		Target:        result.Target,
		ScanType:      result.ScanType,
		IsSafe:        result.Safe,
		MaxSeverity:   result.HighestSeverity(),
		FindingCount:  len(result.Findings),
		Status:        result.InvocationStatus(),
		FailureReason: string(result.FailureReason),
		FailureDetail: result.SkippedReason,
		Command:       result.Command,
		Args:          args,
	}
}

// scanSchedule returns the retry schedule to write with an outcome.
//
// A record is immutable, so a failure it caused backs off to the TTL. Other
// failures keep the shorter cap, so a misconfigured deployment recovers within
// a day of the fix.
func (t *Task) scanSchedule(reason scanner.FailureReason) types.ScanSchedule {
	schedule := t.config.ScanSchedule()

	if reason.IsPublisherFault() {
		schedule.RetryMax = schedule.FreshFor
	}

	return schedule
}

// scanStatus maps a ScanResult onto the persisted status.
func scanStatus(result *scanner.ScanResult) string {
	switch {
	case result.Skipped:
		return types.ScanStatusFailed
	case result.Partial:
		return types.ScanStatusPartial
	default:
		return types.ScanStatusCompleted
	}
}

// pushReferrer marshals the ScanReport, stores it as an OCI referrer, and
// prunes the reports the same scanner left behind on earlier runs.
func (t *Task) pushReferrer(ctx context.Context, recordCID string, report *scanv1.ScanReport) error {
	referrer, err := report.MarshalReferrer()
	if err != nil {
		return fmt.Errorf("marshal scan report: %w", err)
	}

	ref, err := t.refStore.PushReferrer(ctx, recordCID, referrer)
	if err != nil {
		return fmt.Errorf("push referrer: %w", err)
	}

	// After the push, not before: a scan whose report is byte-identical to the
	// previous one resolves to the same CID, and pruning first would delete the
	// referrer this push just re-created.
	t.pruneScanReferrers(ctx, recordCID, report.GetScannerType(), ref.GetCid())

	return nil
}

// pruneScanReferrers deletes the scan report referrers left by earlier runs of
// scannerType, keeping keepCID.
func (t *Task) pruneScanReferrers(ctx context.Context, recordCID string, scannerType scanv1.ScannerType, keepCID string) {
	// UNSPECIFIED names the set of scanners this enum does not know rather than
	// one scanner, so it cannot identify which reports an earlier run of the
	// same producer left behind. Pruning on it would delete the reports of
	// every third party that pushed one. NewTask rejects runners that map here,
	// so this guards against a future caller rather than today's.
	if scannerType == scanv1.ScannerType_SCANNER_TYPE_UNSPECIFIED {
		return
	}

	var superseded []string

	err := t.refStore.WalkReferrers(ctx, recordCID, corev1.ScanReportReferrerType, func(ref *corev1.RecordReferrer) error {
		// The store's type filter maps every referrer type except signatures and public keys
		// onto one shared media type, so the walk also yields other custom referrers. Check the
		// type here instead of trusting the filter.
		if ref.GetType() != corev1.ScanReportReferrerType {
			return nil
		}

		cid := ref.GetReferrerRef().GetCid()
		if cid == "" || cid == keepCID {
			return nil
		}

		// Scoped by scanner type, so the MCP runner never deletes the report
		// the A2A runner wrote for the same record.
		existing := &scanv1.ScanReport{}
		if err := existing.UnmarshalReferrer(ref); err != nil {
			logger.Debug("Skipping unparsable scan report referrer", "cid", recordCID, "referrer", cid, "error", err)

			return nil
		}

		if existing.GetScannerType() == scannerType {
			superseded = append(superseded, cid)
		}

		return nil
	})
	if err != nil {
		logger.Warn("Failed to list scan report referrers for pruning", "cid", recordCID, "error", err)

		return
	}

	if len(superseded) == 0 {
		return
	}

	// One call rather than one per report: a delete needs the referrer's manifest descriptor,
	// which only a walk supplies, so DeleteReferrer repeats the whole walk every time.
	deleted, err := t.refStore.DeleteReferrers(ctx, recordCID, superseded, corev1.ScanReportReferrerType)
	if err != nil {
		logger.Warn("Failed to delete superseded scan report referrers", "cid", recordCID,
			"deleted", len(deleted), "superseded", len(superseded), "error", err)

		return
	}

	logger.Debug("Deleted superseded scan report referrers",
		"cid", recordCID, "count", len(deleted), "scanner", scannerType.String())
}

// buildScanReport converts a runner name + ScanResult into a scanv1.ScanReport proto.
// invocations are the runs behind the merged result. entryNames maps a scan
// target to the catalog entry it scanned. Entries are named by identifier and
// version; a target with no name is left off the report.
func buildScanReport(runnerName string, result *scanner.ScanResult, invocations []*scanner.ScanResult, entryNames map[string]scanner.CatalogEntryName) *scanv1.ScanReport {
	// A finding from one catalog entry's scan names that entry as its location,
	// so a client can show it on the entry. A finding several entries report is
	// listed once for each of them.
	locations := make(map[scanner.Finding][]string)

	for _, invocation := range invocations {
		if invocation == nil {
			continue
		}

		if name := entryNames[invocation.Target]; name.Identifier != "" {
			for _, f := range invocation.Findings {
				if !slices.Contains(locations[f], name.Identifier) {
					locations[f] = append(locations[f], name.Identifier)
				}
			}
		}
	}

	var findings []*scanv1.Finding

	listed := make(map[scanner.Finding]bool)

	for _, f := range result.Findings {
		where := locations[f]
		if len(where) == 0 {
			where = []string{""}
		} else if listed[f] {
			continue
		}

		listed[f] = true

		for _, location := range where {
			findings = append(findings, &scanv1.Finding{
				Severity: toProtoSeverity(f.Severity),
				Message:  f.Message,
				Location: location,
			})
		}
	}

	maxSev := scanv1.Severity_SEVERITY_NONE
	for _, f := range findings {
		if f.GetSeverity() > maxSev {
			maxSev = f.GetSeverity()
		}
	}

	return &scanv1.ScanReport{
		ScannerType:    toProtoScannerType(runnerName),
		ScannerVersion: result.Version,
		IsSafe:         result.Safe,
		ScannedAt:      time.Now().UTC().Format(time.RFC3339),
		MaxSeverity:    maxSev,
		Findings:       findings,
		Analyzers:      result.Analyzers,
		Entries:        entryScans(invocations, entryNames),
	}
}

// entryRollup combines the invocations that share one catalog entry.
type entryRollup struct {
	completed    int
	failed       int
	safe         bool
	maxSeverity  string
	findingCount int
	digest       string
}

// entryName is the catalog identity several invocations can share.
type entryName struct {
	identifier string
	version    string
}

// entryScans rolls invocations up by catalog entry. A target that is the
// record, a module, or an entry with no identifier is omitted. An entry of a
// sub-catalog also counts toward the sub-catalog's entry, so that entry has
// the verdict on what it lists. The slice is ordered by identifier, then
// version, so two scans of the same invocations produce the same report.
func entryScans(invocations []*scanner.ScanResult, names map[string]scanner.CatalogEntryName) []*scanv1.EntryScan {
	byName := make(map[entryName]*entryRollup)

	for _, invocation := range invocations {
		if invocation == nil {
			continue
		}

		name, ok := names[invocation.Target]
		if !ok || name.Identifier == "" {
			continue
		}

		for _, n := range []*scanner.CatalogEntryName{&name, name.SubCatalog} {
			if n != nil {
				rollUp(byName, *n, invocation)
			}
		}
	}

	if len(byName) == 0 {
		return nil
	}

	keys := slices.Collect(maps.Keys(byName))
	slices.SortFunc(keys, func(a, b entryName) int {
		return cmp.Or(cmp.Compare(a.identifier, b.identifier), cmp.Compare(a.version, b.version))
	})

	entries := make([]*scanv1.EntryScan, 0, len(keys))
	for _, key := range keys {
		roll := byName[key]
		safe := roll.completed > 0 && roll.safe

		entries = append(entries, &scanv1.EntryScan{
			Identifier:   key.identifier,
			Version:      key.version,
			IsSafe:       safe,
			MaxSeverity:  severityFromName(roll.maxSeverity),
			Status:       entryStatus(roll.completed, roll.failed),
			FindingCount: fitInt32(roll.findingCount),
			Digest:       roll.digest,
		})
	}

	return entries
}

// rollUp counts invocation toward the entry name.
func rollUp(byName map[entryName]*entryRollup, name scanner.CatalogEntryName, invocation *scanner.ScanResult) {
	key := entryName{identifier: name.Identifier, version: name.Version}

	roll, ok := byName[key]
	if !ok {
		roll = &entryRollup{safe: true, maxSeverity: scanv1.ScanSeverityNone, digest: name.Digest}
		byName[key] = roll
	}

	// A skipped invocation did not run. Its findings are not a verdict.
	if invocation.InvocationStatus() != types.ScanStatusCompleted {
		roll.failed++

		return
	}

	roll.completed++
	roll.findingCount += len(invocation.Findings)
	roll.safe = roll.safe && invocation.Safe

	if scanv1.ScanSeverityIndex(invocation.HighestSeverity()) > scanv1.ScanSeverityIndex(roll.maxSeverity) {
		roll.maxSeverity = invocation.HighestSeverity()
	}
}

func entryStatus(completed, failed int) scanv1.ScanStatus {
	switch {
	case completed > 0 && failed == 0:
		return scanv1.ScanStatus_SCAN_STATUS_COMPLETED
	case completed == 0:
		return scanv1.ScanStatus_SCAN_STATUS_FAILED
	default:
		return scanv1.ScanStatus_SCAN_STATUS_PARTIAL
	}
}

func severityFromName(name string) scanv1.Severity {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case scanv1.ScanSeverityNone:
		return scanv1.Severity_SEVERITY_NONE
	case scanv1.ScanSeverityInfo:
		return scanv1.Severity_SEVERITY_INFO
	case scanv1.ScanSeverityLow:
		return scanv1.Severity_SEVERITY_LOW
	case scanv1.ScanSeverityMedium:
		return scanv1.Severity_SEVERITY_MEDIUM
	case scanv1.ScanSeverityHigh:
		return scanv1.Severity_SEVERITY_HIGH
	case scanv1.ScanSeverityCritical:
		return scanv1.Severity_SEVERITY_CRITICAL
	default:
		return scanv1.Severity_SEVERITY_NONE
	}
}

// fitInt32 narrows n to the proto int32 range. A finding count is never
// negative; a count past MaxInt32 is stored as MaxInt32.
func fitInt32(n int) int32 {
	if n <= 0 {
		return 0
	}

	if n > math.MaxInt32 {
		return math.MaxInt32
	}

	return int32(n)
}

// maxSeverityString returns the short severity name (e.g. "HIGH") from a set of findings.
func maxSeverityString(findings []*scanv1.Finding) string {
	var maxSev scanv1.Severity

	for _, f := range findings {
		if f.GetSeverity() > maxSev {
			maxSev = f.GetSeverity()
		}
	}

	if maxSev == scanv1.Severity_SEVERITY_UNSPECIFIED {
		return scanv1.ScanSeverityNone
	}

	return maxSev.ShortName()
}

// toProtoScannerType maps a runner name to the scanv1.ScannerType enum.
func toProtoScannerType(name string) scanv1.ScannerType {
	switch strings.ToLower(name) {
	case "mcp":
		return scanv1.ScannerType_SCANNER_TYPE_MCP
	case "skill":
		return scanv1.ScannerType_SCANNER_TYPE_SKILL
	case "a2a":
		return scanv1.ScannerType_SCANNER_TYPE_A2A
	default:
		return scanv1.ScannerType_SCANNER_TYPE_UNSPECIFIED
	}
}

// toProtoSeverity maps the normalized FindingSeverity to the scanv1.Severity enum.
func toProtoSeverity(s scanner.FindingSeverity) scanv1.Severity {
	switch s {
	case scanner.SeverityError:
		return scanv1.Severity_SEVERITY_HIGH
	case scanner.SeverityWarning:
		return scanv1.Severity_SEVERITY_MEDIUM
	case scanner.SeverityInfo:
		return scanv1.Severity_SEVERITY_INFO
	}

	return scanv1.Severity_SEVERITY_INFO
}

// oneLine keeps scanner output on one line. SkippedReason can carry text from
// the record (a repository URL) or from a server the record names (an error
// body), so logging it raw would let that party forge extra log entries.
func oneLine(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " ")
}
