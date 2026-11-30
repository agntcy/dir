// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package indexer

import (
	"context"
	"fmt"

	ocistore "github.com/agntcy/dir/server/store/oci"
)

// sweepOrphanRows removes the index rows of records the registry no longer
// holds, when the orphan sweep is enabled and due.
//
// A row is a candidate when its CID is not among the tags of snapshot, the
// registry listing this run took. A candidate is removed only once the
// registry answers a resolve of its CID with a definite not-found: a record
// pushed after the listing has a row and a tag the listing missed, and a
// registry that fails to answer says nothing about whether the record is
// there.
//
// The index is listed through the query search uses, so a row the policy gate
// hides is not swept; it is not served either.
func (t *Task) sweepOrphanRows(ctx context.Context, snapshot *registrySnapshot) {
	if !t.orphanSweepDue(snapshot) {
		return
	}

	indexed, err := t.db.GetRecordCIDs()
	if err != nil {
		logger.Warn("Failed to list indexed records, orphan sweep skipped", "error", err)

		return
	}

	t.lastSweep = snapshot.Timestamp

	listed := make(map[string]struct{}, len(snapshot.Tags))
	for _, tag := range snapshot.Tags {
		listed[tag] = struct{}{}
	}

	var candidates, removed, failed int

	for _, cid := range indexed {
		if _, ok := listed[cid]; ok {
			continue
		}

		if err := ctx.Err(); err != nil {
			logger.Warn("Orphan sweep interrupted", "error", err)

			break
		}

		candidates++

		ok, err := t.removeOrphanRow(ctx, cid)
		if err != nil {
			logger.Warn("Failed to remove orphaned index row", "cid", cid, "error", err)

			failed++

			continue
		}

		if ok {
			removed++
		}
	}

	logger.Info("Orphan sweep complete", "indexed", len(indexed), "candidates", candidates, "removed", removed, "failed", failed)
}

// orphanSweepDue reports whether this run sweeps the index for orphaned rows.
//
// Without a registry that resolves tags no candidate can be confirmed, so
// nothing is swept. Nor is anything swept while the registry lists no
// records: that is also what a reconciler pointed at the wrong repository
// sees, where every row resolves as missing, and removing them all on that
// evidence would empty the index.
func (t *Task) orphanSweepDue(snapshot *registrySnapshot) bool {
	if !t.config.OrphanSweep.Enabled || t.manifests == nil {
		return false
	}

	if len(snapshot.Tags) == 0 {
		logger.Debug("Registry lists no records, orphan sweep skipped")

		return false
	}

	if t.lastSweep.IsZero() {
		return true
	}

	return snapshot.Timestamp.Sub(t.lastSweep) >= t.config.OrphanSweep.GetInterval()
}

// removeOrphanRow removes the index row of cid if the registry definitely no
// longer holds the record, and reports whether it did.
//
// The registry is asked directly rather than through the store, whose Lookup
// reports every failure to resolve as not found. A record pushed again after
// the resolve and before the removal loses its row, and gets it back on the
// next run: its tag was not in this run's listing, so that run indexes it as
// new.
func (t *Task) removeOrphanRow(ctx context.Context, cid string) (bool, error) {
	_, err := t.manifests.Resolve(ctx, cid)
	if err == nil {
		logger.Debug("Record was pushed after the registry was listed, keeping its index row", "cid", cid)

		return false, nil
	}

	if !ocistore.IsNotFound(err) {
		logger.Warn("Could not check that an indexed record still exists, keeping its index row", "cid", cid, "error", err)

		return false, nil
	}

	if err := t.db.RemoveRecord(cid); err != nil {
		return false, fmt.Errorf("failed to remove index row: %w", err)
	}

	logger.Info("Removed the index row of a record the registry no longer holds", "cid", cid)

	return true, nil
}
