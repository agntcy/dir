// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"testing"
	"time"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCatalogSigner_KeyForms(t *testing.T) {
	t.Parallel()

	// A SEC 1 key signs like a PKCS #8 one.
	key, _ := testSigningKey(t, elliptic.P256())
	sec1, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	signer, err := NewCatalogSigner(testOperatorDID, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: sec1}), testSignatureLifetime)
	require.NoError(t, err)

	signed, err := signer.Sign([]byte(`{"specVersion":"0.9","entries":[]}`))
	require.NoError(t, err)

	_, valid := verifyCatalogJWS(t, signed, &key.PublicKey)
	assert.True(t, valid)

	for _, keyType := range []string{"EC PRIVATE KEY", "PRIVATE KEY"} {
		_, err := NewCatalogSigner(testOperatorDID, pem.EncodeToMemory(&pem.Block{Type: keyType, Bytes: []byte("not der")}), testSignatureLifetime)
		require.ErrorContains(t, err, "parse catalog signing key", keyType)
	}
}

func TestCatalogSigner_DocumentsItCannotSign(t *testing.T) {
	t.Parallel()

	_, keyPEM := testSigningKey(t, elliptic.P256())
	signer, err := NewCatalogSigner(testOperatorDID, keyPEM, testSignatureLifetime)
	require.NoError(t, err)

	_, err = signer.Sign([]byte(`[]`))
	require.ErrorContains(t, err, "parse catalog document")

	// JCS has no form for a number outside the IEEE 754 double range.
	_, err = signer.Sign([]byte(`{"specVersion":"0.9","size":1e400}`))
	require.ErrorContains(t, err, "canonicalize catalog document")
}

func TestWithSignature_EncodingErrors(t *testing.T) {
	t.Parallel()

	_, err := withSignature(map[string]json.RawMessage{}, func() {})
	require.ErrorContains(t, err, "encode signature")

	_, err = withSignature(map[string]json.RawMessage{"entries": json.RawMessage("[")}, "x")
	require.ErrorContains(t, err, "encode catalog document")
}

// A key on a curve crypto/ecdsa has no encoding for cannot be published in a
// DID document, and the gateway refuses a signer that holds one.
func TestCatalogSigner_UnusableKey(t *testing.T) {
	t.Parallel()

	key, _ := testSigningKey(t, elliptic.P256())
	key.Curve = elliptic.P256().Params()
	signer := &CatalogSigner{did: testOperatorDID, key: key, now: time.Now}

	_, err := signer.DIDDocument()
	require.ErrorContains(t, err, "encode catalog signing key")

	_, err = New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     "127.0.0.1:1",
		RegisterHandlers: RegisterAIFinder,
		CatalogSigner:    signer,
	})
	require.ErrorContains(t, err, "encode catalog signing key")
}

type failingMarshaler struct{ runtime.Marshaler }

func (failingMarshaler) Marshal(any) ([]byte, error) { return nil, errors.New("marshal failed") }

func TestSigningMarshaler_ReturnsMarshalErrors(t *testing.T) {
	t.Parallel()

	_, keyPEM := testSigningKey(t, elliptic.P256())
	signer, err := NewCatalogSigner(testOperatorDID, keyPEM, testSignatureLifetime)
	require.NoError(t, err)

	marshaler := &signingMarshaler{Marshaler: failingMarshaler{}, signer: signer}
	_, err = marshaler.Marshal(&catalogv1.AICatalog{})
	require.EqualError(t, err, "marshal failed")
}
