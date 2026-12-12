// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scan

import (
	"context"
	"errors"
	"testing"
	"time"

	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	gormdb "github.com/agntcy/dir/server/database/gorm"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/scanner"
)

// runDB returns the same records on every pass, as GetRecordsNeedingScan does
// for records that have no scan_reports row.
type runDB struct {
	types.DatabaseAPI

	cids    []string
	upserts int
}

func (d *runDB) GetRecordsNeedingScan(time.Duration) ([]coretypes.Record, error) {
	records := make([]coretypes.Record, 0, len(d.cids))
	for _, cid := range d.cids {
		records = append(records, &gormdb.Record{RecordCID: cid})
	}

	return records, nil
}

func (d *runDB) UpsertScanReport(types.ScanReportObject, types.ScanSchedule) error {
	d.upserts++

	return nil
}

func (d *runDB) ReplaceScanResults(string, string, []types.ScanResultObject) error { return nil }

type runStore struct {
	types.StoreAPI

	records map[string]*corev1.Record
	pulls   map[string]int
}

func (s *runStore) Pull(_ context.Context, ref *corev1.RecordRef) (*corev1.Record, error) {
	s.pulls[ref.GetCid()]++

	return s.records[ref.GetCid()], nil
}

// runRunner fails on the records it applies to, which stores a result for
// them, and reports every other record as not applicable.
type runRunner struct {
	appliesTo *corev1.Record
}

func (r runRunner) Name() string { return "mcp" }

func (r runRunner) Run(_ context.Context, record *corev1.Record) (*scanner.ScanResult, []*scanner.ScanResult, error) {
	if record == r.appliesTo {
		return nil, nil, errors.New("scanner crashed")
	}

	return &scanner.ScanResult{Skipped: true, SkippedReason: "no MCP server"}, nil, nil
}

// A record no runner applies to stores no result, so the database offers it on
// every pass; it is looked at once and then left alone until its TTL ends.
func TestRun_RemembersRecordsNoRunnerAppliesTo(t *testing.T) {
	t.Parallel()

	scanned := &corev1.Record{}
	store := &runStore{
		records: map[string]*corev1.Record{"not-applicable": {}, "scanned": scanned},
		pulls:   map[string]int{},
	}
	db := &runDB{cids: []string{"not-applicable", "scanned"}}
	task := &Task{
		config:        Config{TTL: time.Hour},
		db:            db,
		store:         store,
		runners:       []scanner.Runner{runRunner{appliesTo: scanned}},
		notApplicable: map[string]time.Time{},
	}

	for range 3 {
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
	}

	if got := store.pulls["not-applicable"]; got != 1 {
		t.Errorf("record no runner applies to was pulled %d times, want 1", got)
	}

	if got := store.pulls["scanned"]; got != 3 {
		t.Errorf("record with a stored result was pulled %d times, want 3", got)
	}

	if db.upserts != 3 {
		t.Errorf("stored %d results, want 3: none for the record no runner applies to", db.upserts)
	}

	until := task.notApplicable["not-applicable"]
	if left := time.Until(until); left <= 0 || left > time.Hour {
		t.Errorf("record is left alone until %v, want within the 1h TTL", until)
	}

	// Once the TTL has passed, the record is looked at again.
	task.notApplicable["not-applicable"] = time.Now().Add(-time.Second)

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got := store.pulls["not-applicable"]; got != 2 {
		t.Errorf("after the TTL the record was pulled %d times in all, want 2", got)
	}
}
