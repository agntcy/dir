// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package indexer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	typesv1alpha1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1alpha1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/server/ingest"
	"github.com/agntcy/dir/server/policy"
	policyconfig "github.com/agntcy/dir/server/policy/config"
	ociconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/server/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateContentHash(t *testing.T) {
	tests := []struct {
		name string
		tags []string
	}{
		{"empty", []string{}},
		{"single", []string{"bafybeigdyrzt5sfp7udm7hu76uh7y26nf3efuylqabf3oclgtqy55fbzdi"}},
		{"multiple", []string{"cid1", "cid2", "cid3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := createContentHash(tt.tags)
			assert.NotEmpty(t, h)
			// Same input must produce same hash
			assert.Equal(t, h, createContentHash(tt.tags))
		})
	}
}

func TestCreateContentHash_OrderMatters(t *testing.T) {
	h1 := createContentHash([]string{"a", "b"})
	h2 := createContentHash([]string{"b", "a"})
	assert.NotEqual(t, h1, h2)
}

func TestDetectNewTags(t *testing.T) {
	task, _ := NewTask(Config{}, ociconfig.Config{}, nil, nil, nil, nil)

	tests := []struct {
		name        string
		oldSnapshot *registrySnapshot
		newSnapshot *registrySnapshot
		wantCount   int
	}{
		{
			name:        "same hash no new",
			oldSnapshot: &registrySnapshot{Tags: []string{"a", "b"}, ContentHash: createContentHash([]string{"a", "b"})},
			newSnapshot: &registrySnapshot{Tags: []string{"a", "b"}, ContentHash: createContentHash([]string{"a", "b"})},
			wantCount:   0,
		},
		{
			name:        "new tags",
			oldSnapshot: &registrySnapshot{Tags: []string{"a"}, ContentHash: createContentHash([]string{"a"})},
			newSnapshot: &registrySnapshot{Tags: []string{"a", "b", "c"}, ContentHash: createContentHash([]string{"a", "b", "c"})},
			wantCount:   2,
		},
		{
			name:        "empty old",
			oldSnapshot: &registrySnapshot{Tags: []string{}, ContentHash: createContentHash([]string{})},
			newSnapshot: &registrySnapshot{Tags: []string{"x"}, ContentHash: createContentHash([]string{"x"})},
			wantCount:   1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := task.detectNewTags(tt.oldSnapshot, tt.newSnapshot)
			assert.Len(t, got, tt.wantCount)
		})
	}
}

func TestIsDuplicateRecordError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"duplicate", errors.New("duplicate key value"), true},
		{"already exists", errors.New("record already exists"), true},
		{"unique constraint", errors.New("UNIQUE constraint failed"), true},
		{"primary key", errors.New("primary key violation"), true},
		{"other", errors.New("some other error"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isDuplicateRecordError(tt.err))
		})
	}
}

// --- OnIndexed ---

// registryOf lists the tags it is given.
type registryOf struct{ tags []string }

func (r *registryOf) Tags(_ context.Context, _ string, fn func([]string) error) error {
	return fn(r.tags)
}

// storeOf serves a record for each tag it is given, or fails the pull.
type storeOf struct {
	types.StoreAPI

	pullErr error
}

func (s *storeOf) Pull(context.Context, *corev1.RecordRef) (*corev1.Record, error) {
	if s.pullErr != nil {
		return nil, s.pullErr
	}

	return corev1.New(&typesv1alpha1.Record{Name: "agent", SchemaVersion: "0.7.0"}), nil
}

// searchDB accepts every record it is given, and reports the index time the
// test says the row holds.
type searchDB struct {
	types.SearchDatabaseAPI

	indexedAt time.Time
	added     int
}

func (d *searchDB) AddRecord(coretypes.Record) error {
	d.added++

	return nil
}

func (d *searchDB) GetRecordIndexedAt(string) (time.Time, error) {
	return d.indexedAt, nil
}

const indexedCID = "baeareidp4vt6jw7tirdvk6qlcuqndobz24yejxovcjgcuv3qnnhwzqz4mi"

func TestRun_TellsWhatDependsOnTheIndexWhenItIndexedARecord(t *testing.T) {
	t.Parallel()

	db := &searchDB{}

	task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, &storeOf{}, &registryOf{tags: []string{indexedCID}}, db, nil)
	require.NoError(t, err)

	var told int

	task.OnIndexed(func() { told++ })

	require.NoError(t, task.Run(t.Context()))
	assert.Equal(t, 1, db.added)
	assert.Equal(t, 1, told, "a run that indexed a record tells the policy task to look")

	// Nothing new in the registry: nothing to tell.
	require.NoError(t, task.Run(t.Context()))
	assert.Equal(t, 1, told, "a run that found nothing new says nothing")
}

func TestRun_SaysNothingWhenNothingWasIndexed(t *testing.T) {
	t.Parallel()

	t.Run("an empty registry", func(t *testing.T) {
		t.Parallel()

		task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, &storeOf{}, &registryOf{}, &searchDB{}, nil)
		require.NoError(t, err)

		told := false

		task.OnIndexed(func() { told = true })

		require.NoError(t, task.Run(t.Context()))
		assert.False(t, told)
	})

	t.Run("a record that could not be indexed", func(t *testing.T) {
		t.Parallel()

		db := &searchDB{}
		store := &storeOf{pullErr: errors.New("registry unavailable")}

		task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, store, &registryOf{tags: []string{indexedCID}}, db, nil)
		require.NoError(t, err)

		told := false

		task.OnIndexed(func() { told = true })

		require.NoError(t, task.Run(t.Context()))
		assert.Zero(t, db.added)
		assert.False(t, told, "a failure indexes nothing, so there is nothing new to evaluate")
	})

	t.Run("no one is listening", func(t *testing.T) {
		t.Parallel()

		task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, &storeOf{}, &registryOf{tags: []string{indexedCID}}, &searchDB{}, nil)
		require.NoError(t, err)

		assert.NotPanics(t, func() { _ = task.Run(t.Context()) })
	})
}

// --- artifacts ---

// recordStore serves the records it holds by CID.
type recordStore struct {
	types.StoreAPI

	records map[string]*corev1.Record
}

func (s *recordStore) Pull(_ context.Context, ref *corev1.RecordRef) (*corev1.Record, error) {
	return s.records[ref.GetCid()], nil
}

// skillRecord is a record whose skill is linked at url.
func skillRecord(name, url string) *corev1.Record {
	return corev1.New(&typesv1.Record{
		Name:          name,
		Version:       "1.0.0",
		SchemaVersion: "1.0.0",
		Modules: []*typesv1.Module{{
			Name: "core/language_model/agentskills",
			Artifact: &typesv1.Descriptor{
				MediaType: "application/agent-skills+md",
				Digest:    "sha256:" + strings.Repeat("a", 64),
				Size:      8,
				Urls:      []string{url},
			},
		}},
	})
}

// A record that arrives through registry sync bypasses ingest, so the indexer
// checks its artifacts as a push would: it skips a record with an invalid one
// and goes on indexing the rest. http and https URLs are both accepted unless
// the indexer is configured for https only.
func TestRun_SkipsARecordWithAnInvalidArtifact(t *testing.T) {
	t.Parallel()

	secure := skillRecord("secure", "https://example.com/SKILL.md")
	plain := skillRecord("plain", "http://example.com/SKILL.md")
	invalid := skillRecord("invalid", "ftp://example.com/SKILL.md")
	records := []*corev1.Record{secure, plain, invalid}

	for _, tc := range []struct {
		name      string
		httpsOnly bool
		wantAdded int
		rejected  []*corev1.Record
	}{
		{name: "http and https", wantAdded: 2, rejected: []*corev1.Record{invalid}},
		{name: "https only", httpsOnly: true, wantAdded: 1, rejected: []*corev1.Record{plain, invalid}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			store := &recordStore{records: map[string]*corev1.Record{}}
			tags := make([]string, 0, len(records))

			for _, record := range records {
				store.records[record.GetCid()] = record
				tags = append(tags, record.GetCid())
			}

			db := &searchDB{}

			task, err := NewTask(Config{Enabled: true, HTTPSOnly: tc.httpsOnly}, ociconfig.Config{}, store,
				&registryOf{tags: tags}, db, nil)
			require.NoError(t, err)

			require.NoError(t, task.Run(t.Context()))
			assert.Equal(t, tc.wantAdded, db.added, "only the records with a valid artifact are indexed")

			for _, record := range tc.rejected {
				err = task.indexRecord(t.Context(), record.GetCid())
				require.ErrorIs(t, err, errInvalidArtifact)
				require.ErrorIs(t, err, ingest.ErrInvalidArtifactURL)
			}
		})
	}
}

// --- indexed_at ---

// An index policy can decide on how long a record has already been here. The
// value is the row the index holds, which the indexer reads before it writes
// one, so a record being indexed for the first time has no index time: the
// policy is told that rather than being told 1970.
func TestRun_PassesTheIndexedAtOfTheRecord(t *testing.T) {
	t.Parallel()

	// The age rule from the policy design, as an admission gate at index: do
	// not re-index a record that has been here longer than the window. A record
	// with no index time yet answers "not that old" through orValue(now).
	reg, err := policy.NewRegistry(t.Context(), nil, policyconfig.Operations{{
		Provider:    policyconfig.ProviderCEL,
		Ops:         []string{policyconfig.OpIndex},
		Name:        "drop-aged",
		Expressions: []string{`!(indexed_at.orValue(now) < now - duration('168h'))`},
	}}, "")
	require.NoError(t, err)

	tests := []struct {
		name      string
		indexedAt time.Time
		wantAdded int
	}{
		{"a record indexed long ago is refused", time.Now().Add(-200 * time.Hour), 0},
		{"a record indexed recently is accepted", time.Now().Add(-time.Hour), 1},
		{"a record with no row yet is accepted", time.Time{}, 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			db := &searchDB{indexedAt: tc.indexedAt}

			task, err := NewTask(Config{Enabled: true}, ociconfig.Config{}, &storeOf{},
				&registryOf{tags: []string{indexedCID}}, db, reg)
			require.NoError(t, err)

			require.NoError(t, task.Run(t.Context()), "a refused record is a failed record, not a failed run")
			assert.Equal(t, tc.wantAdded, db.added)
		})
	}
}
