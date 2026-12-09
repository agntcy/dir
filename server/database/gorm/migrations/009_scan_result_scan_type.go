// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package migrations

import (
	"fmt"

	"gorm.io/gorm"
)

const scanResultsTable = "scan_results"

// scanResultScanTypeRow is a minimal scan_results projection for migration 009.
// Declared here rather than reusing gorm.ScanResult, which will keep changing:
// a migration must describe the schema as it was when written.
type scanResultScanTypeRow struct {
	ScanType string `gorm:"column:scan_type;not null;default:''"`
}

func (scanResultScanTypeRow) TableName() string { return scanResultsTable }

func init() {
	register(Migration{
		ID:      "009_scan_result_scan_type",
		Details: "Record which MCP scan produced a scan_results row, and keep one row per record, scanner, target, and scan type.",
		Run:     runScanResultScanType,
	})
}

// runScanResultScanType adds scan_results.scan_type and a unique index on
// (record_cid, scanner_type, target, scan_type).
//
// The column is added here rather than left to AutoMigrate because custom
// migrations run first (see migrate in ../migration.go). Existing rows were
// written before scan_type existed, so several invocations of one target all
// land on the empty value and cannot share the new key. One row of each
// duplicate group is kept; the next scan replaces the set with a scan_type
// on every invocation.
func runScanResultScanType(db *gorm.DB) error {
	if !db.Migrator().HasTable(scanResultsTable) {
		return nil
	}

	if !db.Migrator().HasColumn(&scanResultScanTypeRow{}, "ScanType") {
		if err := db.Migrator().AddColumn(&scanResultScanTypeRow{}, "ScanType"); err != nil {
			return fmt.Errorf("add scan_results column scan_type: %w", err)
		}
	}

	// The extra select is required: SQLite rejects a DELETE that reads the
	// same table directly. Postgres accepts this form too.
	err := db.Exec(`
		DELETE FROM scan_results
		WHERE id NOT IN (
			SELECT id FROM (
				SELECT MIN(id) AS id
				FROM scan_results
				GROUP BY record_cid, scanner_type, target, scan_type
			) AS kept
		)`).Error
	if err != nil {
		return fmt.Errorf("drop duplicate scan_results rows: %w", err)
	}

	err = db.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_scan_results_invocation
		ON scan_results (record_cid, scanner_type, target, scan_type)`).Error
	if err != nil {
		return fmt.Errorf("create scan_results unique index: %w", err)
	}

	return nil
}
