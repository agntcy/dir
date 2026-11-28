// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package indexer

import (
	"context"
	"errors"
	"testing"

	typesv1alpha1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1alpha1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	ociconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/server/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"oras.land/oras-go/v2/errdef"
)

// tagRegistry lists its tags and resolves each to a record manifest, until
// resolveErr says otherwise.
type tagRegistry struct {
	fakeManifestReader

	tags []string
}

func (r *tagRegistry) Tags(_ context.Context, _ string, fn func([]string) error) error {
	return fn(r.tags)
}

// rowsDB counts the rows the index holds for the one record under test, and
// fails every removal with removeErr when it is set.
type rowsDB struct {
	types.SearchDatabaseAPI

	rows      int
	removeErr error
}

func (d *rowsDB) AddRecord(coretypes.Record) error {
	d.rows++

	return nil
}

func (d *rowsDB) RemoveRecord(string) error {
	if d.removeErr != nil {
		return d.removeErr
	}

	if d.rows > 0 {
		d.rows--
	}

	return nil
}

// pullingStore serves the record, and runs afterPull once it has: what
// happens to the record between the indexer's pull and its write.
type pullingStore struct {
	types.StoreAPI

	afterPull func()
}

func (s *pullingStore) Pull(context.Context, *corev1.RecordRef) (*corev1.Record, error) {
	if s.afterPull != nil {
		s.afterPull()
	}

	return corev1.New(&typesv1alpha1.Record{Name: "agent", SchemaVersion: "0.7.0"}), nil
}

// indexOnce runs a task over one tag and reports how many rows the index ends
// with and whether the task said it indexed a record.
func indexOnce(t *testing.T, registry *tagRegistry, db *rowsDB, afterPull func()) (int, bool) {
	t.Helper()

	task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, &pullingStore{afterPull: afterPull}, registry, db, nil)
	require.NoError(t, err)

	var indexed bool

	task.OnIndexed(func() { indexed = true })

	require.NoError(t, task.Run(t.Context()))

	return db.rows, indexed
}

// A delete removes the record from the store and then its row. One that lands
// between the indexer's pull and its write must not leave the row the
// indexer writes after it: name resolution would keep returning the record,
// and every lookup of it would fail (#2547).
func TestRun_RemovesTheRowOfARecordDeletedWhileItWasIndexed(t *testing.T) {
	t.Parallel()

	registry := &tagRegistry{tags: []string{indexedCID}}
	db := &rowsDB{rows: 1} // the push that stored the record also indexed it

	rows, indexed := indexOnce(t, registry, db, func() {
		registry.resolveErr = errdef.ErrNotFound

		require.NoError(t, db.RemoveRecord(indexedCID))
	})

	assert.Zero(t, rows, "no row may outlive the deleted record")
	assert.False(t, indexed, "a record whose row was removed again was not indexed")
}

// A row the index refuses to remove is a failure to index the record, not a
// row that was removed.
func TestIndexRecord_FailsWhenTheRowOfADeletedRecordCannotBeRemoved(t *testing.T) {
	t.Parallel()

	errRemove := errors.New("database is locked")
	registry := &tagRegistry{tags: []string{indexedCID}}
	db := &rowsDB{removeErr: errRemove}
	store := &pullingStore{afterPull: func() { registry.resolveErr = errdef.ErrNotFound }}

	task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, store, registry, db, nil)
	require.NoError(t, err)

	err = task.indexRecord(t.Context(), indexedCID)
	require.ErrorIs(t, err, errRemove)
	require.NotErrorIs(t, err, errDeletedWhileIndexing)
	assert.Equal(t, 1, db.rows, "the row the index refused to remove is still there")
}

// Only a registry that says the record is gone removes the row: one that
// cannot answer leaves the row of a record that most likely still exists.
func TestRun_KeepsTheRowWhenTheRegistryCannotSay(t *testing.T) {
	t.Parallel()

	registry := &tagRegistry{tags: []string{indexedCID}}
	db := &rowsDB{}

	rows, indexed := indexOnce(t, registry, db, func() {
		registry.resolveErr = errors.New("connection reset by peer")
	})

	assert.Equal(t, 1, rows)
	assert.True(t, indexed)
}

func TestRun_KeepsTheRowOfAStoredRecord(t *testing.T) {
	t.Parallel()

	rows, indexed := indexOnce(t, &tagRegistry{tags: []string{indexedCID}}, &rowsDB{}, nil)

	assert.Equal(t, 1, rows)
	assert.True(t, indexed)
}
