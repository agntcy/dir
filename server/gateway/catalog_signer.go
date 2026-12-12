// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
)

const (
	// catalogSignatureProfile is AI Catalog's did:web signer profile.
	catalogSignatureProfile = "did-web-v1"
	// catalogJWSType marks a JWS over a catalog root, not a Trust Manifest.
	catalogJWSType = "ai-catalog+jws"
	// catalogKeyFragment names the signing key in the operator's DID document.
	catalogKeyFragment = "#catalog-key"
	// p256CoordinateSize is the byte length of a P-256 coordinate and of each
	// half of an ES256 signature.
	p256CoordinateSize = 32
	// es256SignatureSize is the byte length of an ES256 signature, r || s.
	es256SignatureSize = 2 * p256CoordinateSize
)

var (
	errNotP256Key        = errors.New("catalog signing key must be a P-256 (ES256) private key")
	errSignatureLifetime = errors.New("catalog signature lifetime must be at least a second")
)

// CatalogSigner signs the AI Catalog documents the gateway serves as their
// operator, under AI Catalog's did:web catalog profile: a detached ES256 JWS
// whose signer is the operator's root did:web, which the document's
// host.identifier names.
type CatalogSigner struct {
	did      string
	key      *ecdsa.PrivateKey
	lifetime time.Duration
	now      func() time.Time
}

// NewCatalogSigner returns a signer for did with a PEM-encoded P-256 private
// key, in SEC 1 or PKCS #8 form, whose signatures expire lifetime after they
// are issued.
func NewCatalogSigner(did string, keyPEM []byte, lifetime time.Duration) (*CatalogSigner, error) {
	if lifetime < time.Second {
		return nil, errSignatureLifetime
	}

	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("catalog signing key has no PEM block")
	}

	var (
		key any
		err error
	)

	if block.Type == "EC PRIVATE KEY" {
		key, err = x509.ParseECPrivateKey(block.Bytes)
	} else {
		key, err = x509.ParsePKCS8PrivateKey(block.Bytes)
	}

	if err != nil {
		return nil, fmt.Errorf("parse catalog signing key: %w", err)
	}

	ecKey, ok := key.(*ecdsa.PrivateKey)
	if !ok || ecKey.Curve != elliptic.P256() {
		return nil, errNotP256Key
	}

	return &CatalogSigner{did: did, key: ecKey, lifetime: lifetime, now: time.Now}, nil
}

func (s *CatalogSigner) keyID() string { return s.did + catalogKeyFragment }

// Sign returns a catalog document with a root signature: a detached JWS over
// the JCS form of the document, including the signature without its jws.
func (s *CatalogSigner) Sign(document []byte) ([]byte, error) {
	var members map[string]json.RawMessage
	if err := json.Unmarshal(document, &members); err != nil {
		return nil, fmt.Errorf("parse catalog document: %w", err)
	}

	issuedAt := s.now().UTC().Truncate(time.Second)
	signature := map[string]string{
		"signer":    s.did,
		"profile":   catalogSignatureProfile,
		"issuedAt":  issuedAt.Format(time.RFC3339),
		"expiresAt": issuedAt.Add(s.lifetime).Format(time.RFC3339),
	}

	unsigned, err := withSignature(members, signature)
	if err != nil {
		return nil, err
	}

	payload, err := jsoncanonicalizer.Transform(unsigned)
	if err != nil {
		return nil, fmt.Errorf("canonicalize catalog document: %w", err)
	}

	header, err := json.Marshal(map[string]string{"alg": "ES256", "typ": catalogJWSType, "kid": s.keyID()})
	if err != nil {
		return nil, fmt.Errorf("encode JWS header: %w", err)
	}

	encodedHeader := base64.RawURLEncoding.EncodeToString(header)
	digest := sha256.Sum256([]byte(encodedHeader + "." + base64.RawURLEncoding.EncodeToString(payload)))

	r, sv, err := ecdsa.Sign(rand.Reader, s.key, digest[:])
	if err != nil {
		return nil, fmt.Errorf("sign catalog document: %w", err)
	}

	raw := make([]byte, es256SignatureSize)
	r.FillBytes(raw[:p256CoordinateSize])
	sv.FillBytes(raw[p256CoordinateSize:])

	signature["jws"] = encodedHeader + ".." + base64.RawURLEncoding.EncodeToString(raw)

	return withSignature(members, signature)
}

// DIDDocument is the operator's DID document, which authorizes the signing
// key for assertions.
func (s *CatalogSigner) DIDDocument() ([]byte, error) {
	point, err := s.key.PublicKey.Bytes()
	if err != nil {
		return nil, fmt.Errorf("encode catalog signing key: %w", err)
	}

	x, y := point[1:1+p256CoordinateSize], point[1+p256CoordinateSize:]

	document, err := json.Marshal(map[string]any{
		"@context": []string{"https://www.w3.org/ns/did/v1", "https://w3id.org/security/suites/jws-2020/v1"},
		"id":       s.did,
		"verificationMethod": []any{map[string]any{
			"id":         s.keyID(),
			"type":       "JsonWebKey2020",
			"controller": s.did,
			"publicKeyJwk": map[string]string{
				"kty": "EC",
				"crv": "P-256",
				"x":   base64.RawURLEncoding.EncodeToString(x),
				"y":   base64.RawURLEncoding.EncodeToString(y),
				"alg": "ES256",
				"use": "sig",
			},
		}},
		"assertionMethod": []string{s.keyID()},
	})
	if err != nil {
		return nil, fmt.Errorf("encode DID document: %w", err)
	}

	return document, nil
}

// withSignature encodes members with signature set to value, without HTML
// escaping.
func withSignature(members map[string]json.RawMessage, value any) ([]byte, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode signature: %w", err)
	}

	members["signature"] = raw

	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(members); err != nil {
		return nil, fmt.Errorf("encode catalog document: %w", err)
	}

	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

// signingMarshaler signs every AI Catalog document it marshals, over the exact
// JSON the gateway sends.
type signingMarshaler struct {
	runtime.Marshaler

	signer *CatalogSigner
}

func (m *signingMarshaler) Marshal(v any) ([]byte, error) {
	document, err := m.Marshaler.Marshal(v)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}

	if _, ok := v.(*catalogv1.AICatalog); !ok {
		return document, nil
	}

	return m.signer.Sign(document)
}
