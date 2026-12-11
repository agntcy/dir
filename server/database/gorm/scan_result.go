// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"fmt"
	"time"

	"github.com/agntcy/dir/server/types"
	"gorm.io/gorm"
)

// ScanResult stores one scanner invocation.
//
// A scan replaces every row for its record and scanner, so the table holds
// the latest invocations rather than a history. Several rows may share a
// target when one value is scanned more than once (each MCP subcommand).
// Those rows differ by scan_type. The unique key is
// (record_cid, scanner_type, target, scan_type). The merged verdict stays
// on scan_reports.
type ScanResult struct {
	ID          uint   `gorm:"column:id;primaryKey;autoIncrement"`
	RecordCID   string `gorm:"column:record_cid;not null;uniqueIndex:idx_scan_results_invocation,priority:1"`
	ScannerType string `gorm:"column:scanner_type;not null;uniqueIndex:idx_scan_results_invocation,priority:2"` // MCP, SKILL, or A2A
	// Target is an RFC 6901 JSON pointer. The empty string is the record.
	// A module is "/modules/N". A value nested under that module extends the pointer.
	Target string `gorm:"column:target;not null;default:'';uniqueIndex:idx_scan_results_invocation,priority:3"`
	// ScanType distinguishes invocations that share a target. MCP source scans
	// use "behavioral"; MCP endpoint scans use the subcommand name. Empty for
	// skill and A2A.
	ScanType string `gorm:"column:scan_type;not null;default:'';uniqueIndex:idx_scan_results_invocation,priority:4"`

	// IsSafe, MaxSeverity, and Status are this invocation's own verdict. Status
	// is completed when it ran and failed when it did not. MaxSeverity is the
	// highest finding, or NONE. FindingCount is how many findings this
	// invocation reported. The finding payloads stay in the referrer.
	IsSafe       bool   `gorm:"column:is_safe;not null;default:false"`
	MaxSeverity  string `gorm:"column:max_severity;not null;default:NONE"`
	FindingCount int    `gorm:"column:finding_count;not null;default:0"`
	Status       string `gorm:"column:status;not null;default:completed"` // "completed" or "failed"

	// FailureReason and FailureDetail describe a failed invocation. Both are
	// empty when it completed.
	FailureReason string `gorm:"column:failure_reason"`
	FailureDetail string `gorm:"column:failure_detail"`

	// Command is the scanner argv rendered for printf. Each "%s" is a value
	// that varies per invocation: a temporary path, or the endpoint URL.
	// Args holds those values, in the same order. Both are empty when no
	// process was started.
	Command string   `gorm:"column:command;not null;default:''"`
	Args    []string `gorm:"column:args;serializer:json;not null"`

	CreatedAt time.Time `gorm:"column:created_at;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

var _ types.ScanResultObject = (*ScanResult)(nil)

func (s *ScanResult) GetScannerType() string   { return s.ScannerType }
func (s *ScanResult) GetUpdatedAt() time.Time  { return s.UpdatedAt }
func (s *ScanResult) GetTarget() string        { return s.Target }
func (s *ScanResult) GetScanType() string      { return s.ScanType }
func (s *ScanResult) GetIsSafe() bool          { return s.IsSafe }
func (s *ScanResult) GetMaxSeverity() string   { return s.MaxSeverity }
func (s *ScanResult) GetFindingCount() int     { return s.FindingCount }
func (s *ScanResult) GetStatus() string        { return s.Status }
func (s *ScanResult) GetFailureReason() string { return s.FailureReason }
func (s *ScanResult) GetFailureDetail() string { return s.FailureDetail }
func (s *ScanResult) GetCommand() string       { return s.Command }
func (s *ScanResult) GetArgs() []string        { return s.Args }

// ReplaceScanResults deletes the invocation rows for one record and scanner and
// inserts results. recordCID and scannerType identify the set; the objects
// carry the target and the invocation's failure.
func (d *DB) ReplaceScanResults(recordCID, scannerType string, results []types.ScanResultObject) error {
	now := time.Now()

	err := d.gormDB.Transaction(func(tx *gorm.DB) error {
		err := tx.Where("record_cid = ? AND scanner_type = ?", recordCID, scannerType).
			Delete(&ScanResult{}).Error
		if err != nil {
			return fmt.Errorf("delete scan results: %w", err)
		}

		if len(results) == 0 {
			return nil
		}

		rows := make([]ScanResult, 0, len(results))

		for _, result := range results {
			if result == nil {
				continue
			}

			args := result.GetArgs()
			if args == nil {
				args = []string{}
			}

			rows = append(rows, ScanResult{
				RecordCID:     recordCID,
				ScannerType:   scannerType,
				Target:        result.GetTarget(),
				ScanType:      result.GetScanType(),
				IsSafe:        result.GetIsSafe(),
				MaxSeverity:   result.GetMaxSeverity(),
				FindingCount:  result.GetFindingCount(),
				Status:        result.GetStatus(),
				FailureReason: result.GetFailureReason(),
				FailureDetail: result.GetFailureDetail(),
				Command:       result.GetCommand(),
				Args:          args,
				CreatedAt:     now,
				UpdatedAt:     now,
			})
		}

		if len(rows) == 0 {
			return nil
		}

		if err := tx.Create(&rows).Error; err != nil {
			return fmt.Errorf("insert scan results: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("replace scan results: %w", err)
	}

	return nil
}
