// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package indexer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	ociconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/server/types"
	ocidigest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// sweptRegistry lists the tags it is told were there when the indexer listed
// them, and resolves the records it holds now: a record pushed after the
// listing is held but not listed. Any other CID is not found, unless the test
// says the registry fails to answer for it.
type sweptRegistry struct {
	listed     []string
	held       []string
	resolveErr map[string]error
}

func (r *sweptRegistry) Tags(_ context.Context, _ string, fn func([]string) error) error {
	return fn(r.listed)
}

func (r *sweptRegistry) Resolve(_ context.Context, reference string) (ocispec.Descriptor, error) {
	if err := r.resolveErr[reference]; err != nil {
		return ocispec.Descriptor{}, err
	}

	if slices.Contains(r.held, reference) {
		// Not an image manifest, so the indexer takes the tag for a record
		// without fetching the manifest.
		return ocispec.Descriptor{MediaType: "application/octet-stream"}, nil
	}

	return ocispec.Descriptor{}, fmt.Errorf("%s: %w", reference, errdef.ErrNotFound)
}

func (r *sweptRegistry) Fetch(context.Context, ocispec.Descriptor) (io.ReadCloser, error) {
	return nil, errors.New("not served")
}

// sweptDB holds the index rows the test gives it and records the ones removed.
type sweptDB struct {
	types.SearchDatabaseAPI

	rows      []string
	listErr   error
	removeErr map[string]error
	listings  int
	removed   []string
}

func (d *sweptDB) AddRecord(coretypes.Record) error {
	return nil
}

func (d *sweptDB) GetRecordCIDs(...types.FilterOption) ([]string, error) {
	d.listings++

	if d.listErr != nil {
		return nil, d.listErr
	}

	return slices.Clone(d.rows), nil
}

func (d *sweptDB) RemoveRecord(cid string) error {
	if err, ok := d.removeErr[cid]; ok {
		return err
	}

	d.removed = append(d.removed, cid)

	return nil
}

// cidOf is a valid record CID derived from name.
func cidOf(t *testing.T, name string) string {
	t.Helper()

	cid, err := corev1.ConvertDigestToCID(ocidigest.FromString(name))
	require.NoError(t, err)

	return cid
}

func sweepConfig() Config {
	return Config{Enabled: true, OrphanSweep: OrphanSweepConfig{Enabled: true, Interval: time.Hour}}
}

func newSweepTask(t *testing.T, cfg Config, reg *sweptRegistry, db *sweptDB) *Task {
	t.Helper()

	task, err := NewTask(cfg, ociconfig.Config{}, &storeOf{}, reg, db, nil)
	require.NoError(t, err)

	return task
}

func TestRun_SweepsOnlyTheRowsOfRecordsTheRegistryNoLongerHolds(t *testing.T) {
	t.Parallel()

	var (
		listed  = cidOf(t, "listed")
		gone    = cidOf(t, "gone")
		late    = cidOf(t, "pushed after the listing")
		unknown = cidOf(t, "registry cannot answer")
	)

	reg := &sweptRegistry{
		listed: []string{listed},
		held:   []string{listed, late},
		resolveErr: map[string]error{
			unknown: &errcode.ErrorResponse{StatusCode: http.StatusServiceUnavailable},
		},
	}
	db := &sweptDB{rows: []string{listed, gone, late, unknown}}

	task := newSweepTask(t, sweepConfig(), reg, db)

	require.NoError(t, task.Run(t.Context()))
	assert.Equal(t, []string{gone}, db.removed,
		"only the row whose record resolves as not found is removed: one pushed after the listing, "+
			"or one the registry fails to answer for, is kept")
}

func TestSweepOrphanRows(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	other := cidOf(t, "other")

	tests := []struct {
		name        string
		held        []string
		resolveErr  error
		wantRemoved []string
	}{
		{
			name:        "a row whose tag is gone is removed",
			held:        []string{listed},
			wantRemoved: []string{other},
		},
		{
			name:        "a not-found answered over HTTP is a not-found",
			held:        []string{listed},
			resolveErr:  &errcode.ErrorResponse{StatusCode: http.StatusNotFound},
			wantRemoved: []string{other},
		},
		{
			name: "a row whose record was pushed after the listing is kept",
			held: []string{listed, other},
		},
		{
			name:       "a row the registry fails to answer for is kept",
			held:       []string{listed},
			resolveErr: errors.New("connection refused"),
		},
		{
			name:       "a row the registry refuses to answer for is kept",
			held:       []string{listed},
			resolveErr: &errcode.ErrorResponse{StatusCode: http.StatusUnauthorized},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			reg := &sweptRegistry{
				listed:     []string{listed},
				held:       tc.held,
				resolveErr: map[string]error{other: tc.resolveErr},
			}
			db := &sweptDB{rows: []string{listed, other}}
			task := newSweepTask(t, sweepConfig(), reg, db)

			task.sweepOrphanRows(t.Context(), &registrySnapshot{Timestamp: time.Now(), Tags: []string{listed}})

			assert.Equal(t, tc.wantRemoved, db.removed)
		})
	}
}

func TestSweepOrphanRows_GoesOnPastARowItCannotRemove(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	stuck := cidOf(t, "stuck")
	gone := cidOf(t, "gone")

	reg := &sweptRegistry{listed: []string{listed}, held: []string{listed}}
	db := &sweptDB{
		rows:      []string{listed, stuck, gone},
		removeErr: map[string]error{stuck: errors.New("database unavailable")},
	}
	task := newSweepTask(t, sweepConfig(), reg, db)

	task.sweepOrphanRows(t.Context(), &registrySnapshot{Timestamp: time.Now(), Tags: []string{listed}})

	assert.Equal(t, []string{gone}, db.removed)
}

func TestSweepOrphanRows_StopsWhenItsRunIsCancelled(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	gone := cidOf(t, "gone")

	reg := &sweptRegistry{listed: []string{listed}, held: []string{listed}}
	db := &sweptDB{rows: []string{listed, gone}}
	task := newSweepTask(t, sweepConfig(), reg, db)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	task.sweepOrphanRows(ctx, &registrySnapshot{Timestamp: time.Now(), Tags: []string{listed}})

	assert.Empty(t, db.removed, "no candidate is resolved or removed once the run is cancelled")
}

func TestSweepOrphanRows_RunsAtMostOncePerInterval(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	reg := &sweptRegistry{listed: []string{listed}, held: []string{listed}}
	db := &sweptDB{rows: []string{listed}}
	task := newSweepTask(t, sweepConfig(), reg, db)

	start := time.Now()
	sweep := func(at time.Time) {
		task.sweepOrphanRows(t.Context(), &registrySnapshot{Timestamp: at, Tags: []string{listed}})
	}

	sweep(start)
	assert.Equal(t, 1, db.listings, "the first run sweeps")

	sweep(start.Add(time.Hour - time.Second))
	assert.Equal(t, 1, db.listings, "a run within the interval does not")

	sweep(start.Add(time.Hour))
	assert.Equal(t, 2, db.listings, "the first run an interval later does")
}

func TestSweepOrphanRows_TriesAgainAfterAFailedListing(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	gone := cidOf(t, "gone")
	reg := &sweptRegistry{listed: []string{listed}, held: []string{listed}}
	db := &sweptDB{rows: []string{listed, gone}, listErr: errors.New("database unavailable")}
	task := newSweepTask(t, sweepConfig(), reg, db)

	snapshot := &registrySnapshot{Timestamp: time.Now(), Tags: []string{listed}}

	task.sweepOrphanRows(t.Context(), snapshot)
	assert.Empty(t, db.removed)

	db.listErr = nil

	task.sweepOrphanRows(t.Context(), snapshot)
	assert.Equal(t, []string{gone}, db.removed, "a sweep that could not list the index is not counted as one")
}

func TestSweepOrphanRows_DoesNotSweep(t *testing.T) {
	t.Parallel()

	listed := cidOf(t, "listed")
	gone := cidOf(t, "gone")

	t.Run("when it is disabled", func(t *testing.T) {
		t.Parallel()

		reg := &sweptRegistry{listed: []string{listed}, held: []string{listed}}
		db := &sweptDB{rows: []string{listed, gone}}
		task := newSweepTask(t, Config{Enabled: true}, reg, db)

		require.NoError(t, task.Run(t.Context()))
		assert.Zero(t, db.listings)
		assert.Empty(t, db.removed)
	})

	t.Run("when the registry lists no records", func(t *testing.T) {
		t.Parallel()

		// What a reconciler pointed at the wrong repository sees: every row
		// would resolve as not found there.
		reg := &sweptRegistry{}
		db := &sweptDB{rows: []string{listed, gone}}
		task := newSweepTask(t, sweepConfig(), reg, db)

		require.NoError(t, task.Run(t.Context()))
		assert.Zero(t, db.listings)
		assert.Empty(t, db.removed)
	})

	t.Run("when the registry cannot resolve tags", func(t *testing.T) {
		t.Parallel()

		db := &sweptDB{rows: []string{listed, gone}}

		task, err := NewTask(sweepConfig(), ociconfig.Config{}, &storeOf{}, &registryOf{tags: []string{listed}}, db, nil)
		require.NoError(t, err)

		require.NoError(t, task.Run(t.Context()))
		assert.Zero(t, db.listings)
		assert.Empty(t, db.removed)
	})
}
