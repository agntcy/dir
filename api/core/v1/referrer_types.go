// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

// Referrer type constants for the high-level Dir Store API.
const (
	// PublicKeyReferrerType is the type for PublicKey referrers.
	PublicKeyReferrerType = "agntcy.dir.sign.v1.PublicKey"

	// SignatureReferrerType is the type for Signature referrers.
	SignatureReferrerType = "agntcy.dir.sign.v1.Signature"

	// ScanReportReferrerType is the type for ScanReport referrers.
	ScanReportReferrerType = "agntcy.dir.security.v1.ScanReport"

	// IdentityClaimReferrerType is the type for identity.v1.Claim referrers
	// asserting a record's own identity (CLAIM_ROLE_IDENTITY).
	IdentityClaimReferrerType = "agntcy.dir.identity.v1.IdentityClaim"

	// OwnershipClaimReferrerType is the type for identity.v1.Claim referrers
	// asserting a record's owner (CLAIM_ROLE_OWNER).
	OwnershipClaimReferrerType = "agntcy.dir.identity.v1.OwnershipClaim"
)

// VerifiableReferrerTypes lists the referrer types that a node can verify
// locally and therefore accepts over remote sync. Unsigned remote assertions
// such as ScanReportReferrerType are intentionally excluded.
var VerifiableReferrerTypes = []string{
	SignatureReferrerType,
	PublicKeyReferrerType,
	IdentityClaimReferrerType,
	OwnershipClaimReferrerType,
}

// Annotation keys written on referrer manifests by the storage layer.
// Referrers live in the same repository as the records they describe, so these
// keys are also how consumers tell a referrer manifest apart from a record one.
const (
	// ReferrerTypeAnnotationKey holds the referrer type. Its presence marks a
	// manifest as a referrer rather than a record.
	ReferrerTypeAnnotationKey = "agntcy.dir.referrer.type"

	// ReferrerCreatedAtAnnotationKey holds the referrer creation timestamp.
	ReferrerCreatedAtAnnotationKey = "agntcy.dir.referrer.created_at"

	// ReferrerAnnotationPrefix namespaces custom annotations copied from the referrer.
	ReferrerAnnotationPrefix = "agntcy.dir.referrer.annotation."
)
