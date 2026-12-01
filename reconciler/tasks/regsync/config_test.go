// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package regsync

import (
	"testing"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfig_GetInterval(t *testing.T) {
	tests := []struct {
		name     string
		interval time.Duration
		want     time.Duration
	}{
		{"zero uses default", 0, DefaultInterval},
		{"custom interval", 1 * time.Minute, 1 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{Interval: tt.interval}
			assert.Equal(t, tt.want, c.GetInterval())
		})
	}
}

func TestConfig_GetConfigPath(t *testing.T) {
	tests := []struct {
		name       string
		configPath string
		want       string
	}{
		{"empty uses default", "", DefaultConfigPath},
		{"custom path", "/custom/regsync.yaml", "/custom/regsync.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{ConfigPath: tt.configPath}
			assert.Equal(t, tt.want, c.GetConfigPath())
		})
	}
}

func TestConfig_GetTimeout(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{
		{"zero uses default", 0, DefaultTimeout},
		{"custom timeout", 5 * time.Minute, 5 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{Timeout: tt.timeout}
			assert.Equal(t, tt.want, c.GetTimeout())
		})
	}
}

func TestNewRegsyncConfig_ReferrerFilters(t *testing.T) {
	cfg := NewRegsyncConfig()
	require.NotNil(t, cfg.Defaults)
	require.Len(t, cfg.Defaults.ReferrerFilters, len(corev1.VerifiableReferrerTypes))

	gotTypes := make([]string, 0, len(cfg.Defaults.ReferrerFilters))
	for _, f := range cfg.Defaults.ReferrerFilters {
		gotTypes = append(gotTypes, f.Annotations[corev1.ReferrerTypeAnnotationKey])
	}

	assert.Equal(t, corev1.VerifiableReferrerTypes, gotTypes)
	assert.NotContains(t, gotTypes, corev1.ScanReportReferrerType)
}
