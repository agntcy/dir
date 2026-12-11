// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"testing"
	"time"

	"github.com/agntcy/dir/server/types"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestReplaceScanResults_ReplacesTheScannerSet(t *testing.T) {
	db := setupScanDB(t)
	seedScanRecord(t, db, scanTestCID)

	first := []types.ScanResultObject{
		&ScanResult{
			Target: "", IsSafe: false, MaxSeverity: "NONE", Status: types.ScanStatusFailed,
			FailureReason: "source-unreachable", FailureDetail: "clone failed",
		},
		&ScanResult{
			Target: "/modules/0", IsSafe: false, MaxSeverity: "HIGH", FindingCount: 2, Status: types.ScanStatusCompleted,
			FailureReason: "endpoint-unreachable", FailureDetail: "refused",
			Command: "mcp-scanner behavioral %s --output %s",
			Args:    []string{"/tmp/mcp-scan/servers/weather", "/tmp/mcp-scan-out/scan-result.json"},
		},
	}
	require.NoError(t, db.ReplaceScanResults(scanTestCID, "MCP", first))

	var stored []ScanResult
	require.NoError(t, db.gormDB.Where("record_cid = ? AND scanner_type = ?", scanTestCID, "MCP").
		Order("id").Find(&stored).Error)
	require.Len(t, stored, 2)
	assert.Empty(t, stored[0].Target)
	assert.False(t, stored[0].IsSafe)
	assert.Equal(t, "NONE", stored[0].MaxSeverity)
	assert.Equal(t, types.ScanStatusFailed, stored[0].Status)
	assert.Equal(t, "source-unreachable", stored[0].FailureReason)
	assert.Equal(t, "clone failed", stored[0].FailureDetail)
	assert.Empty(t, stored[0].Command)
	assert.Empty(t, stored[0].Args)
	assert.Equal(t, "/modules/0", stored[1].Target)
	assert.Equal(t, "HIGH", stored[1].MaxSeverity)
	assert.Equal(t, 2, stored[1].FindingCount)
	assert.Equal(t, types.ScanStatusCompleted, stored[1].Status)
	assert.Equal(t, "mcp-scanner behavioral %s --output %s", stored[1].Command)
	assert.Equal(t, []string{"/tmp/mcp-scan/servers/weather", "/tmp/mcp-scan-out/scan-result.json"}, stored[1].Args)
	assert.NotZero(t, stored[0].ID)
	assert.False(t, stored[0].CreatedAt.IsZero())
	assert.False(t, stored[0].UpdatedAt.IsZero())

	require.NoError(t, db.ReplaceScanResults(scanTestCID, "SKILL", []types.ScanResultObject{
		&ScanResult{Target: "/modules/0"},
	}))

	second := []types.ScanResultObject{
		&ScanResult{Target: "/modules/1"},
	}
	require.NoError(t, db.ReplaceScanResults(scanTestCID, "MCP", second))

	require.NoError(t, db.gormDB.Where("record_cid = ? AND scanner_type = ?", scanTestCID, "MCP").
		Order("id").Find(&stored).Error)
	require.Len(t, stored, 1)
	assert.Equal(t, "/modules/1", stored[0].Target)
	assert.Empty(t, stored[0].FailureReason)

	var skill int64
	require.NoError(t, db.gormDB.Model(&ScanResult{}).
		Where("record_cid = ? AND scanner_type = ?", scanTestCID, "SKILL").
		Count(&skill).Error)
	assert.Equal(t, int64(1), skill)
}

func TestReplaceScanResults_ScanTypeDistinguishesOneTarget(t *testing.T) {
	db := setupScanDB(t)
	seedScanRecord(t, db, scanTestCID)

	require.NoError(t, db.ReplaceScanResults(scanTestCID, "MCP", []types.ScanResultObject{
		&ScanResult{Target: "/modules/0", ScanType: "remote", Status: types.ScanStatusCompleted, IsSafe: true, MaxSeverity: "NONE"},
		&ScanResult{Target: "/modules/0", ScanType: "prompts", Status: types.ScanStatusCompleted, IsSafe: false, MaxSeverity: "HIGH", FindingCount: 1},
	}))

	var stored []ScanResult
	require.NoError(t, db.gormDB.Where("record_cid = ?", scanTestCID).Order("scan_type").Find(&stored).Error)
	require.Len(t, stored, 2)
	assert.Equal(t, "prompts", stored[0].ScanType)
	assert.Equal(t, "remote", stored[1].ScanType)
	assert.Equal(t, "/modules/0", stored[0].Target)
	assert.Equal(t, "/modules/0", stored[1].Target)

	err := db.ReplaceScanResults(scanTestCID, "MCP", []types.ScanResultObject{
		&ScanResult{Target: "/modules/0", ScanType: "remote"},
		&ScanResult{Target: "/modules/0", ScanType: "remote"},
	})
	require.Error(t, err)

	// The failed replace rolls back, so the previous pair is still stored.
	require.NoError(t, db.gormDB.Where("record_cid = ?", scanTestCID).Order("scan_type").Find(&stored).Error)
	require.Len(t, stored, 2)
	assert.Equal(t, "prompts", stored[0].ScanType)
	assert.Equal(t, "remote", stored[1].ScanType)
}

// legacyScanResult is scan_results before migration 009: no scan_type, and no
// unique key on (record_cid, scanner_type, target, scan_type).
type legacyScanResult struct {
	ID            uint      `gorm:"column:id;primaryKey;autoIncrement"`
	RecordCID     string    `gorm:"column:record_cid;not null;index"`
	ScannerType   string    `gorm:"column:scanner_type;not null"`
	Target        string    `gorm:"column:target;not null;default:''"`
	IsSafe        bool      `gorm:"column:is_safe;not null;default:false"`
	MaxSeverity   string    `gorm:"column:max_severity;not null;default:NONE"`
	FindingCount  int       `gorm:"column:finding_count;not null;default:0"`
	Status        string    `gorm:"column:status;not null;default:completed"`
	FailureReason string    `gorm:"column:failure_reason"`
	FailureDetail string    `gorm:"column:failure_detail"`
	Command       string    `gorm:"column:command;not null;default:''"`
	Args          []string  `gorm:"column:args;serializer:json;not null"`
	CreatedAt     time.Time `gorm:"column:created_at;not null"`
	UpdatedAt     time.Time `gorm:"column:updated_at;not null"`
}

func (legacyScanResult) TableName() string { return "scan_results" }

// Two invocations of one target, written before scan_type existed, collapse to
// one row so the unique index can be created. A different target is kept.
func TestNew_UpgradesPre009ScanResults(t *testing.T) {
	gdb, err := gorm.Open(sqlite.Open("file::memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, gdb.AutoMigrate(&legacyScanResult{}))

	now := time.Now()
	row := func(target, severity string) legacyScanResult {
		return legacyScanResult{
			RecordCID: scanTestCID, ScannerType: "MCP", Target: target,
			MaxSeverity: severity, Status: types.ScanStatusCompleted,
			Args: []string{}, CreatedAt: now, UpdatedAt: now,
		}
	}
	require.NoError(t, gdb.Create(&[]legacyScanResult{
		row("/modules/0", "HIGH"),
		row("/modules/0", "NONE"),
		row("/modules/1", "NONE"),
	}).Error)

	db, err := New(gdb)
	require.NoError(t, err)

	var stored []ScanResult
	require.NoError(t, db.gormDB.Where("record_cid = ?", scanTestCID).Order("target").Find(&stored).Error)
	require.Len(t, stored, 2)
	assert.Equal(t, "/modules/0", stored[0].Target)
	assert.Empty(t, stored[0].ScanType)
	assert.Equal(t, "/modules/1", stored[1].Target)

	seedScanRecord(t, db, scanTestCID)
	err = db.ReplaceScanResults(scanTestCID, "MCP", []types.ScanResultObject{
		&ScanResult{Target: "/modules/0", ScanType: "remote"},
		&ScanResult{Target: "/modules/0", ScanType: "remote"},
	})
	require.Error(t, err)
}

func TestReplaceScanResults_EmptyClears(t *testing.T) {
	db := setupScanDB(t)
	seedScanRecord(t, db, scanTestCID)

	require.NoError(t, db.ReplaceScanResults(scanTestCID, "MCP", []types.ScanResultObject{
		&ScanResult{Target: "/modules/0"},
	}))
	require.NoError(t, db.ReplaceScanResults(scanTestCID, "MCP", nil))

	var n int64
	require.NoError(t, db.gormDB.Model(&ScanResult{}).Where("record_cid = ?", scanTestCID).Count(&n).Error)
	assert.Zero(t, n)
}
