// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"context"
	"encoding/base64"
	"maps"
	"slices"
	"testing"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	signv1 "github.com/agntcy/dir/api/sign/v1"
	"github.com/agntcy/dir/server/config"
	ocidigest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
)

// referrerStore serves the referrers it holds.
type referrerStore struct {
	fakeStoreAPI

	referrers []*corev1.RecordReferrer
}

func (s *referrerStore) PushReferrer(context.Context, string, *corev1.RecordReferrer) (*corev1.ReferrerRef, error) {
	return nil, errNotImplemented
}

func (s *referrerStore) WalkReferrers(_ context.Context, _ string, _ string, walkFn func(*corev1.RecordReferrer) error) error {
	for _, ref := range s.referrers {
		if err := walkFn(ref); err != nil {
			return err
		}
	}

	return nil
}

func (s *referrerStore) DeleteReferrer(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}

func (s *referrerStore) DeleteReferrers(context.Context, string, []string, string) ([]string, error) {
	return nil, nil
}

func scanReferrer(t *testing.T, report *securityv1.ScanReport) *corev1.RecordReferrer {
	t.Helper()

	ref, err := report.MarshalReferrer()
	require.NoError(t, err)

	return ref
}

// GetAgent adds, from the latest report of each scanner, its findings and the
// verdict on each catalog entry it scanned; listings keep the summary.
func TestGetAgent_AddsScanDetails(t *testing.T) {
	t.Parallel()

	manifest, err := structpb.NewValue(map[string]any{
		"isSafe": false, "maxSeverity": "HIGH",
		"reports": []any{map[string]any{"scannerType": "MCP", "isSafe": false, "maxSeverity": "HIGH"}},
	})
	require.NoError(t, err)

	catalog := entry("cid123")
	catalog.Extensions = map[string]*structpb.Value{catalogv1.ScanResultExtensionKey: manifest}

	store := &referrerStore{referrers: []*corev1.RecordReferrer{
		scanReferrer(t, &securityv1.ScanReport{ScannerType: securityv1.ScannerType_SCANNER_TYPE_MCP, ScannedAt: "2026-12-01T00:00:00Z"}),
		scanReferrer(t, &securityv1.ScanReport{
			ScannerType: securityv1.ScannerType_SCANNER_TYPE_MCP, ScannedAt: "2026-12-02T00:00:00Z",
			Findings: []*securityv1.Finding{
				{Severity: securityv1.Severity_SEVERITY_LOW, Message: "no timeout", Location: "urn:air:acme.test:weather:mcp"},
				{Severity: securityv1.Severity_SEVERITY_HIGH, Message: "poisoned tool", Location: "urn:air:acme.test:mailer:mcp"},
			},
			Entries: []*securityv1.EntryScan{
				{Identifier: "urn:air:acme.test:weather:mcp", IsSafe: true, MaxSeverity: securityv1.Severity_SEVERITY_LOW, Status: securityv1.ScanStatus_SCAN_STATUS_COMPLETED},
				{Identifier: "urn:air:acme.test:mailer:mcp", Version: "1.0.0", Digest: "sha256:abc", MaxSeverity: securityv1.Severity_SEVERITY_HIGH, Status: securityv1.ScanStatus_SCAN_STATUS_COMPLETED, FindingCount: 1},
			},
		}),
	}}

	ctrl := NewAIFinderController("hostId", &fakeCatalogDB{entries: []*catalogv1.CatalogEntry{catalog}}, servesEverything(), config.HTTPGatewayConfig{}, store)

	resp, err := ctrl.GetAgent(context.Background(), &catalogv1.GetAgentRequest{Cid: "cid123"})
	require.NoError(t, err)

	report := resp.GetEntry().GetExtensions()[catalogv1.ScanResultExtensionKey].GetStructValue().GetFields()["reports"].GetListValue().GetValues()[0].GetStructValue().AsMap()

	assert.Equal(t, []any{
		map[string]any{"severity": "HIGH", "message": "poisoned tool", "location": "urn:air:acme.test:mailer:mcp"},
		map[string]any{"severity": "LOW", "message": "no timeout", "location": "urn:air:acme.test:weather:mcp"},
	}, report["findings"])
	assert.Equal(t, []any{
		map[string]any{"identifier": "urn:air:acme.test:mailer:mcp", "version": "1.0.0", "digest": "sha256:abc", "isSafe": false, "maxSeverity": "HIGH", "findingCount": float64(1), "status": "completed"},
		map[string]any{"identifier": "urn:air:acme.test:weather:mcp", "isSafe": true, "maxSeverity": "LOW", "findingCount": float64(0), "status": "completed"},
	}, report["entries"])
}

// A catalog document leaves out Directory-only extensions and Trust Manifests,
// and a type-filtered one lists a record with several artifacts as its
// artifact of that type.
func TestDocumentEntries(t *testing.T) {
	t.Parallel()

	nested, err := structpb.NewStruct(map[string]any{"specVersion": "1.0", "entries": []any{
		map[string]any{
			"identifier": "urn:air:r.test:org.agntcy/ref/c:mcp", "type": catalogv1.ProtocolMCPServerJsonMediaType, "url": "https://r.test/mcp", "digest": "sha256:aa",
			"extensions": map[string]any{catalogv1.ArtifactExtensionKey: map[string]any{"size": 10}},
		},
		map[string]any{"identifier": "urn:air:r.test:org.agntcy/ref/c:skill", "type": catalogv1.ProtocolAgentSkillsBundleMediaType, "url": "https://r.test/skill", "digest": "sha256:bb"},
	}})
	require.NoError(t, err)

	scan := structpb.NewBoolValue(true)
	signed := []*catalogv1.TrustManifest{{Contributor: "did:web:r.test"}}
	container := func() *catalogv1.CatalogEntry {
		return &catalogv1.CatalogEntry{
			Identifier: "urn:air:r.test:org.agntcy/ref/c", Type: catalogv1.CatalogMediaType,
			Artifact: &catalogv1.CatalogEntry_Data{Data: structpb.NewStructValue(nested)}, TrustManifests: signed,
			Extensions: map[string]*structpb.Value{catalogv1.ScanResultExtensionKey: scan, "com.example.kept": scan},
		}
	}

	kept := documentEntries([]*catalogv1.CatalogEntry{container()}, nil, false)
	require.Len(t, kept, 1)
	assert.Equal(t, []string{"com.example.kept"}, slices.Collect(maps.Keys(kept[0].GetExtensions())))
	assert.Empty(t, kept[0].GetTrustManifests(), "the Directory does not sign what it attests")

	flat := documentEntries([]*catalogv1.CatalogEntry{container()}, []string{catalogv1.ProtocolMCPServerJsonMediaType, catalogv1.ProtocolMCPCardJsonMediaType}, true)
	require.Len(t, flat, 1)
	assert.Equal(t, "urn:air:r.test:org.agntcy/ref/c:mcp", flat[0].GetIdentifier())
	assert.Equal(t, "sha256:aa", flat[0].GetDigest())
	assert.Empty(t, flat[0].GetExtensions())
	assert.Empty(t, flat[0].GetTrustManifests())
}

// Each signature on a record is served by its own digest, so a record signed
// several times has an attestation URL per signature.
func TestGetAgentSignature(t *testing.T) {
	t.Parallel()

	signature := func(raw, contentType string) *corev1.RecordReferrer {
		ref, err := (&signv1.Signature{Signature: base64.StdEncoding.EncodeToString([]byte(raw)), ContentType: contentType}).MarshalReferrer()
		require.NoError(t, err)

		return ref
	}

	// A keyless signature is attested, and served, as its Sigstore bundle.
	keyless, err := (&signv1.Signature{
		Signature: base64.StdEncoding.EncodeToString([]byte("raw keyless")), ContentBundle: "bundle",
		ContentType: "application/vnd.dev.sigstore.bundle.v0.3+json",
	}).MarshalReferrer()
	require.NoError(t, err)

	store := &referrerStore{referrers: []*corev1.RecordReferrer{
		signature("first", ""),
		signature("second", "application/vnd.dev.sigstore.bundle.v0.3+json"),
		keyless,
	}}
	ctrl := NewAIFinderController("hostId", &fakeCatalogDB{}, servesEverything(), config.HTTPGatewayConfig{}, store)

	for raw, contentType := range map[string]string{
		"first": "application/octet-stream", "second": "application/vnd.dev.sigstore.bundle.v0.3+json",
		"bundle": "application/vnd.dev.sigstore.bundle.v0.3+json",
	} {
		body, err := ctrl.GetAgentSignature(context.Background(), &catalogv1.GetAgentSignatureRequest{Cid: "cid123", Digest: ocidigest.FromBytes([]byte(raw)).String()})
		require.NoError(t, err)
		assert.Equal(t, raw, string(body.GetData()))
		assert.Equal(t, contentType, body.GetContentType())
	}

	_, err = ctrl.GetAgentSignature(context.Background(), &catalogv1.GetAgentSignatureRequest{Cid: "cid123", Digest: ocidigest.FromBytes([]byte("other")).String()})
	assert.Equal(t, codes.NotFound, status.Code(err))
}
