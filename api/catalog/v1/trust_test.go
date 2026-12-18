// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"math"
	"testing"

	oasftypesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	ocidigest "github.com/opencontainers/go-digest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

// testP384Key is a P-384 public key with an even y coordinate, so its
// compressed point starts with 0x02 (the P-256 test vector's y is odd).
const testP384Key = `-----BEGIN PUBLIC KEY-----
MHYwEAYHKoZIzj0CAQYFK4EEACIDYgAEpZjM6lrWvjl2ISRSvXEi+afB03t3s8+r
1JQMeHD0MtoeP7DKW3WhjvYiSpA0LpDGwSVM0REYmCF8SZj6F82ngaU6cB7AS/EQ
lzjL0O/aRSE6G1QhDtbyIwzR48HZNeaA
-----END PUBLIC KEY-----
`

func publicKeyPEM(t *testing.T, key any) string {
	t.Helper()

	der, err := x509.MarshalPKIXPublicKey(key)
	require.NoError(t, err)

	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestDidKey_KeyTypes(t *testing.T) {
	t.Parallel()

	// RFC 8032's first Ed25519 test vector.
	ed25519Key, err := hex.DecodeString("d75a980182b10ab7d54bfed3c964073a0ee172f3daa62325af021a68f707511a")
	require.NoError(t, err)

	p521Key, err := ecdsa.GenerateKey(elliptic.P521(), rand.Reader)
	require.NoError(t, err)

	x25519Key, err := ecdh.X25519().NewPublicKey(make([]byte, 32))
	require.NoError(t, err)

	tests := []struct {
		name string
		pem  string
		want string
	}{
		{
			name: "P-384, compressed with an even y",
			pem:  testP384Key,
			want: "did:key:z82LkrbSp5ugzrNsK5LkDUo7yuaz2cbKVdq6y5FV6JWRjyutpb2QJjbpwTCFZhaPtkkzhTB",
		},
		{
			name: "Ed25519",
			pem:  publicKeyPEM(t, ed25519.PublicKey(ed25519Key)),
			want: "did:key:z6MktwupdmLXVVqTzCw4i46r4uGyosGXRnR3XjN4Zq7oMMsw",
		},
		{name: "P-521 has no did:key here", pem: publicKeyPEM(t, &p521Key.PublicKey)},
		{name: "X25519 is not a signing key", pem: publicKeyPEM(t, x25519Key)},
		{name: "not a public key", pem: string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("not der")}))},
		{name: "not PEM", pem: "not a key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := didKey(tt.pem)
			assert.Equal(t, tt.want != "", ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCatalogTrustManifests_RawSignatureAndUnknownSigner(t *testing.T) {
	t.Parallel()

	manifests := catalogTrustManifests([]coretypes.ObjectSignature{
		// A signature that is not base64 is attested as its raw bytes.
		fakeSignature{signature: "raw signature", status: "verified", signerType: "key", publicKey: testP384Key},
		// A signer of an unknown type has no URI form.
		fakeSignature{signature: "raw signature", status: "verified", signerType: "x509"},
	}, "https://ai-catalog.example", "https://ai-catalog.example", "cid123")

	require.Len(t, manifests, 1)
	assert.Equal(t, map[string]any{
		"identity": "did:key:z82LkrbSp5ugzrNsK5LkDUo7yuaz2cbKVdq6y5FV6JWRjyutpb2QJjbpwTCFZhaPtkkzhTB",
	}, manifests[0].GetExtensions()[SignerExtensionKey].GetStructValue().AsMap())
	require.Len(t, manifests[0].GetAttestations(), 1)

	attestation := manifests[0].GetAttestations()[0]
	// The attestation points at the signature on the DIR API instead of embedding it.
	assert.Equal(t, "https://ai-catalog.example/v1/agents/cid123/signatures/"+attestation.GetDigest(), attestation.GetUri())
	assert.Equal(t, ocidigest.FromBytes([]byte("raw signature")).String(), attestation.GetDigest())
	assert.Equal(t, uint32(len("raw signature")), attestation.GetSize())
}

func TestSetDataDigest_DataThatIsNotJSON(t *testing.T) {
	t.Parallel()

	entry := &CatalogEntry{Artifact: &CatalogEntry_Data{Data: structpb.NewNumberValue(math.NaN())}}
	require.ErrorContains(t, setDataDigest(entry), "marshal entry data")
	assert.Nil(t, entry.Digest)
}

// notJSONRecord wraps a record so that one of its modules holds data that
// has no JSON form, which a record decoded from JSON never does.
type notJSONRecord struct {
	coretypes.Record

	notJSON string
}

type notJSONModule struct{ coretypes.Module }

func (m notJSONModule) GetData() map[string]any { return map[string]any{"value": math.NaN()} }

func (r notJSONRecord) GetModules() []coretypes.Module {
	modules := r.Record.GetModules()
	for i, module := range modules {
		if module.GetName() == r.notJSON {
			modules[i] = notJSONModule{module}
		}
	}

	return modules
}

func TestRecordToCatalog_DataThatIsNotJSON(t *testing.T) {
	t.Parallel()

	module := func(name string) *oasftypesv1.Module {
		return &oasftypesv1.Module{Name: name, Data: &structpb.Struct{Fields: map[string]*structpb.Value{"key": structpb.NewStringValue("value")}}}
	}

	tests := []struct {
		name    string
		modules []*oasftypesv1.Module
	}{
		{name: "leaf entry", modules: []*oasftypesv1.Module{module("integration/mcp")}},
		{name: "nested entry", modules: []*oasftypesv1.Module{module("integration/a2a"), module("integration/mcp")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			record, err := corev1.New(&oasftypesv1.Record{
				SchemaVersion: "1.0.0", Name: "not-json", Version: "1.0.0", Modules: tt.modules,
			}).Decode()
			require.NoError(t, err)

			_, err = RecordToCatalog(notJSONRecord{Record: record, notJSON: "integration/mcp"})
			require.ErrorContains(t, err, "marshal entry data")
		})
	}
}
