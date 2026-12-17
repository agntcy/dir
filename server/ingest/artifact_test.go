// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

func artifactTestRecord(artifact *typesv1.Descriptor) *corev1.Record {
	return corev1.New(&typesv1.Record{
		Name:          "artifact-record",
		Version:       "1.0.0",
		SchemaVersion: "1.2.0-dev",
		Modules: []*typesv1.Module{{
			Name:     "core/language_model/agentskills",
			Data:     &structpb.Struct{Fields: map[string]*structpb.Value{"skill_file": structpb.NewStringValue("SKILL.md")}},
			Artifact: artifact,
		}},
	})
}

func TestImportRecord_ValidatesModuleArtifacts(t *testing.T) {
	payload := []byte("# skill\n")
	sum := sha256.Sum256(payload)
	digest := "sha256:" + hex.EncodeToString(sum[:])
	size := uint64(len(payload))

	for _, tc := range []struct {
		name      string
		artifact  *typesv1.Descriptor
		httpsOnly bool
		wantErr   error
	}{
		{name: "no artifact"},
		{name: "embedded (data, digest)", artifact: &typesv1.Descriptor{MediaType: "application/agent-skills+md", Digest: digest, Size: size, Data: payload}},
		{name: "embedded without size", artifact: &typesv1.Descriptor{Digest: digest, Data: payload}},
		{name: "linked over https", artifact: &typesv1.Descriptor{MediaType: "application/agent-skills+md", Digest: digest, Size: size, Urls: []string{"https://example.com/SKILL.md"}}},
		{name: "linked over http", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"http://localhost:8080/SKILL.md"}}},
		{name: "linked over https, https only", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"https://example.com/SKILL.md"}}, httpsOnly: true},
		{name: "embedded and linked", artifact: &typesv1.Descriptor{Digest: digest, Data: payload, Urls: []string{"https://example.com/SKILL.md"}}},
		{name: "linked over http, https only", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"http://example.com/SKILL.md"}}, httpsOnly: true, wantErr: ErrInvalidArtifactURL},
		{name: "embedded bytes do not match the digest", artifact: &typesv1.Descriptor{Digest: digest, Size: 5, Data: []byte("other")}, wantErr: descriptor.ErrDigestMismatch},
		{name: "embedded bytes do not match the size", artifact: &typesv1.Descriptor{Digest: digest, Size: size + 1, Data: payload}, wantErr: descriptor.ErrSizeMismatch},
		{name: "unsupported digest", artifact: &typesv1.Descriptor{Digest: "md5:0123", Size: size, Urls: []string{"https://example.com/SKILL.md"}}, wantErr: descriptor.ErrUnsupportedDigest},
		{name: "embedded without digest", artifact: &typesv1.Descriptor{Data: payload}, wantErr: descriptor.ErrUnsupportedDigest},
		{name: "no payload", artifact: &typesv1.Descriptor{MediaType: "application/agent-skills+md", Digest: digest, Size: size}, wantErr: descriptor.ErrNoPayload},
		{name: "linked without size", artifact: &typesv1.Descriptor{Digest: digest, Urls: []string{"https://example.com/SKILL.md"}}, wantErr: ErrLinkedArtifactWithoutSize},
		{name: "url without a host", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"https:///SKILL.md"}}, wantErr: ErrInvalidArtifactURL},
		{name: "relative url", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"/SKILL.md"}}, wantErr: ErrInvalidArtifactURL},
		{name: "ftp url", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"ftp://example.com/SKILL.md"}}, wantErr: ErrInvalidArtifactURL},
		{name: "one bad url among good ones", artifact: &typesv1.Descriptor{Digest: digest, Size: size, Urls: []string{"https://example.com/SKILL.md", "file:///SKILL.md"}}, wantErr: ErrInvalidArtifactURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &mockStore{pushRef: &corev1.RecordRef{Cid: "cid-1"}}
			db := &mockDB{}
			record := artifactTestRecord(tc.artifact)

			decoded, err := record.Decode()
			require.NoError(t, err)

			validateErr := ValidateArtifacts(decoded, WithHTTPSOnly(tc.httpsOnly))

			_, err = New(store, db, WithHTTPSOnly(tc.httpsOnly)).ImportRecord(t.Context(), record)
			if tc.wantErr == nil {
				require.NoError(t, validateErr)
				require.NoError(t, err)
				assert.Equal(t, 1, store.pushCalls)
				assert.Equal(t, 1, db.addRecordCalls)

				return
			}

			require.ErrorIs(t, validateErr, tc.wantErr)
			require.ErrorContains(t, validateErr, "modules[0] (core/language_model/agentskills)")
			require.Error(t, err)
			assert.Equal(t, codes.InvalidArgument, status.Code(err))
			assert.Equal(t, 0, store.pushCalls, "an invalid artifact must not reach the store")
			assert.Equal(t, 0, db.addRecordCalls)
		})
	}
}

// A record that does not decode has no artifacts to check. The store, the
// source of truth, decides on it, and the search index does not get it.
func TestImportRecord_StoresARecordThatDoesNotDecode(t *testing.T) {
	store := &mockStore{pushRef: &corev1.RecordRef{Cid: "cid-1"}}
	db := &mockDB{}

	record := &corev1.Record{Data: &structpb.Struct{Fields: map[string]*structpb.Value{
		"schema_version": structpb.NewStringValue("9.9.9"),
		"name":           structpb.NewStringValue("undecodable"),
	}}}
	_, err := record.Decode()
	require.Error(t, err)

	ref, err := New(store, db).ImportRecord(t.Context(), record)
	require.NoError(t, err)
	assert.Equal(t, "cid-1", ref.GetCid())
	assert.Equal(t, 1, store.pushCalls)
	assert.Zero(t, db.addRecordCalls)
}

// A record with a module artifact that does not decode, such as artifact data
// that is not base64, is refused: its artifact cannot be checked.
func TestImportRecord_RefusesAnArtifactThatDoesNotDecode(t *testing.T) {
	store := &mockStore{pushRef: &corev1.RecordRef{Cid: "cid-1"}}

	record := &corev1.Record{Data: &structpb.Struct{Fields: map[string]*structpb.Value{
		"schema_version": structpb.NewStringValue("1.2.0-dev"),
		"name":           structpb.NewStringValue("bad-data"),
		"version":        structpb.NewStringValue("1.0.0"),
		"modules": structpb.NewListValue(&structpb.ListValue{Values: []*structpb.Value{
			structpb.NewStructValue(&structpb.Struct{Fields: map[string]*structpb.Value{
				"name": structpb.NewStringValue("integration/mcp"),
				"artifact": structpb.NewStructValue(&structpb.Struct{Fields: map[string]*structpb.Value{
					"digest": structpb.NewStringValue("sha256:" + hex.EncodeToString(make([]byte, sha256.Size))),
					"data":   structpb.NewStringValue("not base64!"),
				}}),
			}}),
		}}),
	}}}
	_, err := record.Decode()
	require.Error(t, err)

	_, err = New(store, &mockDB{}).ImportRecord(t.Context(), record)
	require.Error(t, err)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Zero(t, store.pushCalls)
}

// An explicit empty artifact is refused: it names no payload.
func TestImportRecord_RefusesAnEmptyArtifact(t *testing.T) {
	store := &mockStore{pushRef: &corev1.RecordRef{Cid: "cid-1"}}

	_, err := New(store, &mockDB{}).ImportRecord(t.Context(), artifactTestRecord(&typesv1.Descriptor{}))
	require.ErrorIs(t, err, descriptor.ErrNoPayload)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Zero(t, store.pushCalls)
}

// dir-importer embeds an AI Catalog as the artifact's json, with the digest of
// its json.Marshal form (transformer/catalog.go). Embedded json is not checked
// against the digest, which names bytes a JSON value does not keep, so such a
// record is accepted.
func TestImportRecord_AcceptsJSONEmbeddedAICatalog(t *testing.T) {
	document := map[string]any{
		"specVersion": "1.0",
		"host":        map[string]any{"displayName": "Example <host>"},
		"entries": []any{map[string]any{
			"identifier": "urn:air:example.com:agent",
			"type":       "application/a2a-agent-card+json",
			"url":        "https://example.com/agent.json",
		}},
	}

	canonical, err := json.Marshal(document)
	require.NoError(t, err)

	sum := sha256.Sum256(canonical)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	data, err := structpb.NewStruct(map[string]any{
		"name":           "example.com",
		"version":        "v1.0.0",
		"schema_version": "1.0.0",
		"description":    "AI Catalog published by example.com",
		"authors":        []any{"Unknown"},
		"created_at":     "2026-01-01T00:00:00Z",
		"modules": []any{map[string]any{
			"name": "integration/ai_catalog",
			"data": map[string]any{"spec_version": "1.0"},
			"artifact": map[string]any{
				"media_type": "application/ai-catalog+json",
				"digest":     digest,
				"size":       len(canonical),
				"json":       document,
			},
		}},
	})
	require.NoError(t, err)

	record := &corev1.Record{Data: data}

	decoded, err := record.Decode()
	require.NoError(t, err)
	require.NoError(t, ValidateArtifacts(decoded))

	store := &mockStore{pushRef: &corev1.RecordRef{Cid: "cid-1"}}
	_, err = New(store, &mockDB{}).ImportRecord(t.Context(), record)
	require.NoError(t, err)
	assert.Equal(t, 1, store.pushCalls)
}
