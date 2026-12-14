// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testOperatorDID       = "did:web:ai-catalog.example"
	testSignatureLifetime = time.Hour
)

func testSigningKey(t *testing.T, curve elliptic.Curve) (*ecdsa.PrivateKey, []byte) {
	t.Helper()

	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)

	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	return key, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

// verifyCatalogJWS checks a signed catalog the way an AI Catalog verifier does:
// the payload is the document without signature.jws, canonicalized with JCS.
func verifyCatalogJWS(t *testing.T, signed []byte, key *ecdsa.PublicKey) (map[string]string, bool) {
	t.Helper()

	var document map[string]any
	require.NoError(t, json.Unmarshal(signed, &document))

	signature, ok := document["signature"].(map[string]any)
	require.True(t, ok, "no signature")

	jws, ok := signature["jws"].(string)
	require.True(t, ok)
	delete(signature, "jws")

	parts := strings.Split(jws, ".")
	require.Len(t, parts, 3)
	require.Empty(t, parts[1], "the payload is detached")

	rawHeader, err := base64.RawURLEncoding.DecodeString(parts[0])
	require.NoError(t, err)

	var header map[string]string
	require.NoError(t, json.Unmarshal(rawHeader, &header))

	unsigned, err := json.Marshal(document)
	require.NoError(t, err)
	payload, err := jsoncanonicalizer.Transform(unsigned)
	require.NoError(t, err)

	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	require.Len(t, sig, 64)

	digest := sha256.Sum256([]byte(parts[0] + "." + base64.RawURLEncoding.EncodeToString(payload)))
	valid := ecdsa.Verify(key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))

	return header, valid
}

func TestCatalogSigner_SignsTheDocumentAsServed(t *testing.T) {
	t.Parallel()

	key, keyPEM := testSigningKey(t, elliptic.P256())
	signer, err := NewCatalogSigner(testOperatorDID, keyPEM, testSignatureLifetime)
	require.NoError(t, err)

	signer.now = func() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }

	document := `{"specVersion":"1.0","host":{"displayName":"Directory","identifier":"did:web:ai-catalog.example"},` +
		`"entries":[{"identifier":"a","type":"application/json","data":{"n":1.5,"s":"<&>","z":[]}}],"extensions":{}}`

	signed, err := signer.Sign([]byte(document))
	require.NoError(t, err)

	header, valid := verifyCatalogJWS(t, signed, &key.PublicKey)
	assert.True(t, valid)
	assert.Equal(t, map[string]string{"alg": "ES256", "typ": "ai-catalog+jws", "kid": testOperatorDID + "#catalog-key"}, header)

	var parsed struct {
		Signature map[string]string `json:"signature"`
		Entries   []map[string]any  `json:"entries"`
	}
	require.NoError(t, json.Unmarshal(signed, &parsed))
	assert.Equal(t, testOperatorDID, parsed.Signature["signer"])
	assert.Equal(t, "did-web-v1", parsed.Signature["profile"])
	assert.Equal(t, "2026-12-12T10:00:00Z", parsed.Signature["issuedAt"])
	assert.Equal(t, "2026-12-12T11:00:00Z", parsed.Signature["expiresAt"])
	assert.Equal(t, map[string]any{"n": 1.5, "s": "<&>", "z": []any{}}, parsed.Entries[0]["data"])

	// Any change to the document breaks the signature.
	tampered := strings.Replace(string(signed), `"identifier":"a"`, `"identifier":"b"`, 1)
	_, valid = verifyCatalogJWS(t, []byte(tampered), &key.PublicKey)
	assert.False(t, valid)
}

func TestNewCatalogSigner_RequiresAP256Key(t *testing.T) {
	t.Parallel()

	_, p384 := testSigningKey(t, elliptic.P384())
	_, err := NewCatalogSigner(testOperatorDID, p384, testSignatureLifetime)
	require.ErrorIs(t, err, errNotP256Key)

	_, err = NewCatalogSigner(testOperatorDID, []byte("not a key"), testSignatureLifetime)
	require.Error(t, err)

	// expiresAt is a whole second after issuedAt at the earliest.
	_, p256 := testSigningKey(t, elliptic.P256())
	_, err = NewCatalogSigner(testOperatorDID, p256, time.Second-1)
	require.ErrorIs(t, err, errSignatureLifetime)
}

func TestCatalogSigner_DIDDocumentAuthorizesTheKey(t *testing.T) {
	t.Parallel()

	key, keyPEM := testSigningKey(t, elliptic.P256())
	signer, err := NewCatalogSigner(testOperatorDID, keyPEM, testSignatureLifetime)
	require.NoError(t, err)

	raw, err := signer.DIDDocument()
	require.NoError(t, err)

	var document struct {
		ID                 string   `json:"id"`
		AssertionMethod    []string `json:"assertionMethod"`
		VerificationMethod []struct {
			ID           string            `json:"id"`
			Controller   string            `json:"controller"`
			PublicKeyJwk map[string]string `json:"publicKeyJwk"`
		} `json:"verificationMethod"`
	}
	require.NoError(t, json.Unmarshal(raw, &document))

	assert.Equal(t, testOperatorDID, document.ID)
	assert.Equal(t, []string{testOperatorDID + "#catalog-key"}, document.AssertionMethod)
	require.Len(t, document.VerificationMethod, 1)

	method := document.VerificationMethod[0]
	assert.Equal(t, testOperatorDID+"#catalog-key", method.ID)
	assert.Equal(t, testOperatorDID, method.Controller)
	assert.Equal(t, "P-256", method.PublicKeyJwk["crv"])

	x, err := base64.RawURLEncoding.DecodeString(method.PublicKeyJwk["x"])
	require.NoError(t, err)
	assert.Equal(t, key.X.FillBytes(make([]byte, 32)), x) //nolint:staticcheck
}
