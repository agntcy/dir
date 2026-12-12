// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"sort"

	coretypes "github.com/agntcy/dir/api/core/types"
	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/mr-tron/base58"
	ocidigest "github.com/opencontainers/go-digest"
	"google.golang.org/protobuf/encoding/protojson"
)

// signatureVerified is the status of a signature this Directory verified.
const signatureVerified = "verified"

// SEC 1 compressed point prefixes, for an even and an odd y coordinate.
const (
	compressedEvenY byte = 0x02
	compressedOddY  byte = 0x03
	bitsPerByte          = 8
)

// multicodec prefixes (unsigned varints) of the public key types a did:key
// can carry.
var (
	multicodecP256    = []byte{0x80, 0x24}
	multicodecP384    = []byte{0x81, 0x24}
	multicodecEd25519 = []byte{0xed, 0x01}
)

// catalogTrustManifests returns one Trust Manifest per signer of the record,
// holding that signer's verified signatures as attestations. A signature this
// Directory did not verify, or whose signer has no URI form, is left out.
func catalogTrustManifests(signatures []coretypes.ObjectSignature) []*TrustManifest {
	byContributor := map[string]*TrustManifest{}

	for _, sig := range signatures {
		if sig.GetStatus() != signatureVerified || sig.GetSignature() == "" {
			continue
		}

		contributor, ok := signerURI(sig)
		if !ok {
			continue
		}

		signatureBytes, err := base64.StdEncoding.DecodeString(sig.GetSignature())
		if err != nil {
			signatureBytes = []byte(sig.GetSignature())
		}

		mediaType := sig.GetContentType()
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}

		manifest := byContributor[contributor]
		if manifest == nil {
			manifest = &TrustManifest{Contributor: contributor}
			byContributor[contributor] = manifest
		}

		attestation := &Attestation{
			Type:        "record-signature",
			Uri:         fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(signatureBytes)),
			Digest:      new(ocidigest.FromBytes(signatureBytes).String()),
			Description: new("Signature over the record, verified by this Directory"),
		}
		if n := len(signatureBytes); n <= math.MaxUint32 {
			attestation.Size = new(uint32(n))
		}

		manifest.Attestations = append(manifest.Attestations, attestation)
	}

	manifests := make([]*TrustManifest, 0, len(byContributor))
	for _, manifest := range byContributor {
		manifests = append(manifests, manifest)
	}

	sort.Slice(manifests, func(i, j int) bool { return manifests[i].GetContributor() < manifests[j].GetContributor() })

	return manifests
}

// signerURI is the absolute URI of a signer: a did:key for a key, and for a
// keyless (OIDC) signer its subject when that is a URI, or a mailto: URI when
// it is an email address.
func signerURI(sig coretypes.ObjectSignature) (string, bool) {
	switch sig.GetSignerType() {
	case "key":
		return didKey(sig.GetSignerPublicKey())
	case "oidc":
		subject := sig.GetSignerSubject()
		if u, err := url.Parse(subject); err == nil && u.IsAbs() && u.Opaque == "" && u.Host != "" {
			return subject, true
		}

		if address, err := mail.ParseAddress(subject); err == nil && address.Address == subject {
			return "mailto:" + subject, true
		}

		return "", false
	default:
		return "", false
	}
}

// didKey returns the did:key of a PEM-encoded P-256, P-384 or Ed25519 public key.
func didKey(publicKeyPEM string) (string, bool) {
	block, _ := pem.Decode([]byte(publicKeyPEM))
	if block == nil {
		return "", false
	}

	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return "", false
	}

	var encoded []byte

	switch key := key.(type) {
	case *ecdsa.PublicKey:
		point, err := key.Bytes()
		if err != nil {
			return "", false
		}

		switch key.Curve {
		case elliptic.P256():
			encoded = append(append([]byte{}, multicodecP256...), compressPoint(point, key.Curve)...)
		case elliptic.P384():
			encoded = append(append([]byte{}, multicodecP384...), compressPoint(point, key.Curve)...)
		default:
			return "", false
		}
	case ed25519.PublicKey:
		encoded = append(append([]byte{}, multicodecEd25519...), key...)
	default:
		return "", false
	}

	return "did:key:z" + base58.Encode(encoded), true
}

// compressPoint turns an uncompressed SEC 1 point into its compressed form.
func compressPoint(uncompressed []byte, curve elliptic.Curve) []byte {
	size := (curve.Params().BitSize + bitsPerByte - 1) / bitsPerByte
	x, y := uncompressed[1:1+size], uncompressed[1+size:]

	prefix := compressedEvenY
	if y[len(y)-1]&1 == 1 {
		prefix = compressedOddY
	}

	return append([]byte{prefix}, x...)
}

// setDataDigest sets an inline entry's digest: the SHA-256 of its
// JCS-canonicalized (RFC 8785) data, as AI Catalog defines it.
func setDataDigest(entry *CatalogEntry) error {
	data := entry.GetData()
	if data == nil {
		return nil
	}

	raw, err := protojson.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal entry data: %w", err)
	}

	canonical, err := jsoncanonicalizer.Transform(raw)
	if err != nil {
		return fmt.Errorf("canonicalize entry data: %w", err)
	}

	sum := sha256.Sum256(canonical)
	entry.Digest = new("sha256:" + hex.EncodeToString(sum[:]))

	return nil
}
