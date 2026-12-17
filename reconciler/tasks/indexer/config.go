// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package indexer

import (
	"time"
)

const (
	// DefaultInterval is the default reconciliation interval for the indexer.
	DefaultInterval = 1 * time.Hour

	// DefaultOrphanSweepEnabled is whether the indexer removes, by default,
	// the index rows of records the registry no longer holds.
	DefaultOrphanSweepEnabled = true

	// DefaultOrphanSweepInterval is the default least time between two
	// orphan sweeps. A sweep lists every row of the index, so it does not run
	// on every indexer run.
	DefaultOrphanSweepInterval = 1 * time.Hour

	// DefaultHTTPSOnly is whether the module artifact URLs of a record the
	// indexer indexes must be https, by default.
	DefaultHTTPSOnly = false
)

// Config holds the configuration for the indexer reconciliation task.
type Config struct {
	// Enabled determines if the indexer task should run.
	Enabled bool `json:"enabled,omitempty" mapstructure:"enabled"`

	// Interval is how often to check for unindexed records.
	Interval time.Duration `json:"interval,omitempty" mapstructure:"interval"`

	// OrphanSweep removes the index rows of records the registry no longer
	// holds.
	OrphanSweep OrphanSweepConfig `json:"orphan_sweep" mapstructure:"orphan_sweep"`

	// HTTPSOnly accepts only https URLs in module artifacts, as the server's
	// ingest.https_only does on push. By default http and https are both
	// accepted. A record with another URL is not indexed.
	HTTPSOnly bool `json:"https_only,omitempty" mapstructure:"https_only"`
}

// OrphanSweepConfig holds the configuration for the indexer's orphan sweep.
//
// A delete removes the record from the registry and then its index row. A
// process stopped between the two leaves a row whose record is gone, which
// search and name resolution keep returning while every lookup of it fails.
// The sweep finds those rows and removes them.
type OrphanSweepConfig struct {
	// Enabled determines if the indexer sweeps the index for orphaned rows.
	Enabled bool `json:"enabled,omitempty" mapstructure:"enabled"`

	// Interval is the least time between two sweeps. A sweep runs as part of
	// an indexer run, the first one at least this long after the previous
	// sweep, so the time between two is this rounded up to the indexer's
	// next run.
	Interval time.Duration `json:"interval,omitempty" mapstructure:"interval"`
}

// GetInterval returns the interval with default fallback.
func (c *Config) GetInterval() time.Duration {
	if c.Interval == 0 {
		return DefaultInterval
	}

	return c.Interval
}

// GetInterval returns the sweep interval with default fallback.
func (c *OrphanSweepConfig) GetInterval() time.Duration {
	if c.Interval == 0 {
		return DefaultOrphanSweepInterval
	}

	return c.Interval
}
