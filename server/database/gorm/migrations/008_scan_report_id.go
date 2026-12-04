// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package migrations

import (
	"fmt"

	"gorm.io/gorm"
)

func init() {
	register(Migration{
		ID:      "008_scan_report_id",
		Details: "Drop scan_reports so AutoMigrate recreates it with an id primary key.",
		Run:     runScanReportID,
	})
}

// runScanReportID drops scan_reports. Scan rows are derived and will be
// produced again. AutoMigrate runs after the custom migrations and creates
// the table from the current model, whose primary key is the auto-incremented id.
func runScanReportID(db *gorm.DB) error {
	if !db.Migrator().HasTable(scanReportsTable) {
		return nil
	}

	if err := db.Migrator().DropTable(scanReportsTable); err != nil {
		return fmt.Errorf("drop %s table: %w", scanReportsTable, err)
	}

	return nil
}
