// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"testing"

	"github.com/agntcy/dir/server/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
