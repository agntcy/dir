// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package indexer implements the reconciliation task for indexing records.
// It monitors the local OCI registry for new records and indexes them into
// the database to enable search functionality, and removes from the database
// the records the registry no longer holds.
package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/server/ingest"
	"github.com/agntcy/dir/server/policy"
	policyconfig "github.com/agntcy/dir/server/policy/config"
	ocistore "github.com/agntcy/dir/server/store/oci"
	ociconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/logging"
	"oras.land/oras-go/v2/registry"
)

var logger = logging.Logger("reconciler/indexer")

// errDeletedWhileIndexing reports a record deleted between the indexer's pull
// and its write, whose row the indexer removed again.
var errDeletedWhileIndexing = errors.New("record was deleted while it was indexed")

// errInvalidArtifact marks a record with an invalid module artifact, which the
// indexer skips: a push rejects it, but registry sync bypasses ingest.
var errInvalidArtifact = errors.New("record has an invalid module artifact")

// Task implements the indexer reconciliation task.
// It scans the local OCI registry for unindexed records and adds them to the database.
type Task struct {
	config         Config
	db             types.SearchDatabaseAPI
	store          types.StoreAPI
	ociConfig      ociconfig.Config
	repo           registry.TagLister
	policyRegistry *policy.Registry

	// manifests reads manifests behind tags to separate records from referrers.
	// It is nil when repo does not support manifest reads.
	manifests manifestReader

	// onIndexed is called after a run that indexed a record. It may be nil.
	onIndexed func()

	mu           sync.Mutex
	lastSnapshot *registrySnapshot

	// lastSweep is the time of the registry listing the last orphan sweep
	// compared the index with. It is zero until the first sweep.
	lastSweep time.Time
}

// registrySnapshot represents a point-in-time view of registry tags.
type registrySnapshot struct {
	Timestamp   time.Time
	Tags        []string
	ContentHash string
}

// emptySnapshot is an empty snapshot for initialization.
var emptySnapshot = &registrySnapshot{
	Tags:        []string{},
	ContentHash: "",
}

// NewTask creates a new indexer reconciliation task.
func NewTask(config Config, localRegistry ociconfig.Config, store types.StoreAPI, repo registry.TagLister, db types.SearchDatabaseAPI, policyRegistry *policy.Registry) (*Task, error) {
	manifests, ok := repo.(manifestReader)
	if !ok && repo != nil {
		logger.Warn("Registry cannot read manifests, referrer tags will be indexed as records", "type", fmt.Sprintf("%T", repo))
	}

	return &Task{
		config:         config,
		db:             db,
		store:          store,
		ociConfig:      localRegistry,
		repo:           repo,
		policyRegistry: policyRegistry,
		manifests:      manifests,
		lastSnapshot:   emptySnapshot,
	}, nil
}

// TaskName is the name the task runs under, which is what another task asks
// the service to run it by.
const TaskName = "indexer"

// Name returns the task name.
func (t *Task) Name() string {
	return TaskName
}

// OnIndexed sets a function the task calls after a run that indexed at least
// one record, so that what depends on the index need not wait for its own
// interval. It must be set before the task runs and must not block: it is
// called with the task's lock held.
func (t *Task) OnIndexed(f func()) {
	t.onIndexed = f
}

// Interval returns how often this task should run.
func (t *Task) Interval() time.Duration {
	return t.config.GetInterval()
}

// IsEnabled returns whether this task is enabled.
func (t *Task) IsEnabled() bool {
	return t.config.Enabled
}

// Run executes the reconciliation logic.
func (t *Task) Run(ctx context.Context) error {
	logger.Debug("Running indexer reconciliation")

	t.mu.Lock()
	defer t.mu.Unlock()

	// Get current registry snapshot
	snapshot, err := t.createRegistrySnapshot(ctx)
	if err != nil {
		return fmt.Errorf("failed to create registry snapshot: %w", err)
	}

	// Compare with last snapshot to detect new tags
	newTags := t.detectNewTags(t.lastSnapshot, snapshot)
	if len(newTags) == 0 {
		logger.Debug("No new records to index")

		t.lastSnapshot = snapshot

		t.sweepOrphanRows(ctx, snapshot)

		return nil
	}

	logger.Info("Found new tags to process", "count", len(newTags))

	// Process each new tag
	var indexedCount, skippedCount, failedCount int

	for _, tag := range newTags {
		// Referrers share the repository with records and are tagged with their
		// own CID, so they must be filtered out before attempting to index them.
		isReferrer, err := t.isReferrerTag(ctx, tag)
		if err != nil {
			logger.Warn("Failed to inspect manifest, handling tag as a record", "tag", tag, "error", err)
		}

		if isReferrer {
			logger.Debug("Skipping referrer tag", "tag", tag)

			skippedCount++

			continue
		}

		err = t.indexRecord(ctx, tag)
		if errors.Is(err, errDeletedWhileIndexing) {
			logger.Info("Record was deleted while it was indexed, its row is removed", "tag", tag)

			skippedCount++

			continue
		}

		if errors.Is(err, errInvalidArtifact) {
			logger.Warn("Skipping record", "tag", tag, "error", err)

			skippedCount++

			continue
		}

		if err != nil {
			logger.Error("Failed to index record", "tag", tag, "error", err)

			failedCount++

			continue
		}

		indexedCount++
	}

	logger.Info("Indexing complete", "indexed", indexedCount, "skipped", skippedCount, "failed", failedCount)

	// Update last snapshot
	t.lastSnapshot = snapshot

	t.sweepOrphanRows(ctx, snapshot)

	if indexedCount > 0 && t.onIndexed != nil {
		t.onIndexed()
	}

	return nil
}

// createRegistrySnapshot creates a snapshot of the current registry state.
func (t *Task) createRegistrySnapshot(ctx context.Context) (*registrySnapshot, error) {
	var tags []string

	err := t.repo.Tags(ctx, "", func(tagDescriptors []string) error {
		// Filter tags to only include valid CIDs
		for _, tag := range tagDescriptors {
			if corev1.IsValidCID(tag) {
				tags = append(tags, tag)
			} else {
				logger.Debug("Skipping non-CID tag", "tag", tag)
			}
		}

		return nil
	})
	if err != nil {
		// A repository not created yet has no records.
		if ocistore.IsNotFound(err) {
			logger.Debug("Repository not found yet, returning empty snapshot", "error", err)

			return emptySnapshot, nil
		}

		return nil, fmt.Errorf("failed to list repository tags: %w", err)
	}

	// Create content hash for quick comparison
	contentHash := createContentHash(tags)

	return &registrySnapshot{
		Timestamp:   time.Now(),
		Tags:        tags,
		ContentHash: contentHash,
	}, nil
}

// detectNewTags compares two snapshots and returns new tags.
func (t *Task) detectNewTags(oldSnapshot, newSnapshot *registrySnapshot) []string {
	// If content hashes match, no changes
	if oldSnapshot.ContentHash == newSnapshot.ContentHash {
		return nil
	}

	// Create set of old tags for efficient lookup
	oldTags := make(map[string]struct{})
	for _, tag := range oldSnapshot.Tags {
		oldTags[tag] = struct{}{}
	}

	// Find new tags
	var newTags []string

	for _, tag := range newSnapshot.Tags {
		if _, ok := oldTags[tag]; !ok {
			newTags = append(newTags, tag)
		}
	}

	return newTags
}

// indexedAtOption is the indexed_at option for cid, when an index policy is
// configured, so that the lookup is paid for only where it can be read.
//
// A store error is returned rather than swallowed: a policy that decides on an
// age must not silently decide on an absence the lookup failed to fill.
func (t *Task) indexedAtOption(cid string) ([]policy.DecideOption, error) {
	if len(t.policyRegistry.OperationIDs(policyconfig.OpIndex)) == 0 {
		return nil, nil
	}

	indexedAt, err := t.db.GetRecordIndexedAt(cid)
	if err != nil {
		return nil, fmt.Errorf("failed to read when the record was indexed: %w", err)
	}

	return []policy.DecideOption{policy.IndexedAt(indexedAt)}, nil
}

// indexRecord indexes a single record from the registry into the database.
func (t *Task) indexRecord(ctx context.Context, tag string) error {
	logger.Debug("Indexing record", "tag", tag)

	// Pull record from local store
	recordRef := &corev1.RecordRef{Cid: tag}

	record, err := t.store.Pull(ctx, recordRef)
	if err != nil {
		return fmt.Errorf("failed to pull record from local store: %w", err)
	}

	// The row this decision is about is written below, so an indexed_at exists
	// only for a record that is already in the index - one re-walked after a
	// restart, say. Read rather than assumed: a record being indexed for the
	// first time has no such time, and the policy is told it has none rather
	// than being told 1970.
	//
	// Only when a policy is configured to decide at index: the lookup costs a
	// query, and without one the default path has no use for the answer.
	opts, err := t.indexedAtOption(record.GetCid())
	if err != nil {
		return err
	}

	isValid, validationErrors, err := t.policyRegistry.Decide(ctx, policyconfig.OpIndex, record, opts...)
	if err != nil {
		return fmt.Errorf("failed to validate record: %w", err)
	}

	if !isValid {
		return fmt.Errorf("record validation failed: %v", validationErrors)
	}

	// Get reader for the record content
	adapter, err := record.Decode()
	if err != nil {
		return fmt.Errorf("failed to get record adapter: %w", err)
	}

	// The artifacts are checked as ingest checks them on a push.
	if err := ingest.ValidateArtifacts(adapter, ingest.WithHTTPSOnly(t.config.HTTPSOnly)); err != nil {
		return fmt.Errorf("%w: %w", errInvalidArtifact, err)
	}

	// Add to database
	if err := t.db.AddRecord(adapter); err != nil {
		// Check if this is a duplicate record error - if so, it's not really an error
		if isDuplicateRecordError(err) {
			logger.Debug("Record already indexed, skipping", "cid", tag)

			return nil
		}

		return fmt.Errorf("failed to add record to database: %w", err)
	}

	if err := t.removeIfDeleted(ctx, tag); err != nil {
		return err
	}

	// If this record has signature referrers in the store (e.g. synced with referrers),
	// mark it as signed so the signature task will verify it.
	if refStore, ok := t.store.(types.ReferrerStoreAPI); ok {
		var hasSignatures bool

		_ = refStore.WalkReferrers(ctx, tag, corev1.SignatureReferrerType, func(*corev1.RecordReferrer) error {
			hasSignatures = true

			return nil
		})
		if hasSignatures {
			if err := t.db.SetRecordSigned(tag); err != nil {
				logger.Warn("Failed to mark record as signed", "cid", tag, "error", err)
			} else {
				logger.Debug("Record marked as signed (has signature referrers in store)", "cid", tag)
			}
		}
	}

	logger.Info("Successfully indexed record", "cid", tag)

	return nil
}

// removeIfDeleted removes the row just written for cid when the registry no
// longer holds the record, and then returns errDeletedWhileIndexing.
//
// A delete removes the record from the store and then its row. One that ran
// between indexRecord's pull and its write left behind the row written after
// it, with no record to serve: search and name resolution would keep
// returning a CID that every lookup reports missing. Checking after the
// write, not before it, closes that window: a delete not seen here has yet to
// remove the row, and will.
//
// Only a definite not-found removes the row. The store's own Lookup reports
// every failure to resolve as not found, so the registry is asked directly,
// and a registry that cannot answer leaves the row as it is. Without a
// registry that resolves tags, nothing is checked.
func (t *Task) removeIfDeleted(ctx context.Context, cid string) error {
	if t.manifests == nil {
		return nil
	}

	_, err := t.manifests.Resolve(ctx, cid)
	if err == nil {
		return nil
	}

	if !ocistore.IsNotFound(err) {
		logger.Warn("Could not check that an indexed record still exists, keeping its row", "cid", cid, "error", err)

		return nil
	}

	if err := t.db.RemoveRecord(cid); err != nil {
		return fmt.Errorf("failed to remove the row of a record deleted while it was indexed: %w", err)
	}

	return errDeletedWhileIndexing
}

// isDuplicateRecordError checks if the error indicates a duplicate record.
func isDuplicateRecordError(err error) bool {
	if err == nil {
		return false
	}

	errStr := strings.ToLower(err.Error())

	return strings.Contains(errStr, "duplicate") ||
		strings.Contains(errStr, "already exists") ||
		strings.Contains(errStr, "unique constraint") ||
		strings.Contains(errStr, "primary key")
}

// createContentHash creates a hash of the tags for quick comparison.
func createContentHash(tags []string) string {
	hasher := sha256.New()

	for _, tag := range tags {
		hasher.Write([]byte(tag))
	}

	return hex.EncodeToString(hasher.Sum(nil))
}
