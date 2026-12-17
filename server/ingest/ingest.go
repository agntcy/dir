// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package ingest provides a single, authoritative code path for persisting
// records and referrers with full parity to a normal push:
// content store + search index + referrer-derived database state.
//
// It is used by the gRPC store controller and by DHT-based autosync so that
// content received from any source is stored and indexed identically.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/grpcerr"
	"github.com/agntcy/dir/utils/logging"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"google.golang.org/grpc/codes"
)

var logger = logging.Logger("ingest")

var (
	// ErrInvalidArtifactURL is returned for a module artifact URL that is not
	// absolute, has no host, or has a scheme other than those allowed.
	ErrInvalidArtifactURL = errors.New("invalid artifact URL")

	// ErrLinkedArtifactWithoutSize is returned for a module artifact that
	// links its payload without embedding it and does not give its size.
	ErrLinkedArtifactWithoutSize = errors.New("a payload that is only linked needs its size")
)

// Option configures an Ingestor and ValidateArtifacts.
type Option func(*options)

type options struct {
	httpsOnly bool
}

// WithHTTPSOnly accepts only https URLs in module artifacts when on. Off, the
// default, accepts http and https.
func WithHTTPSOnly(on bool) Option {
	return func(o *options) { o.httpsOnly = on }
}

func newOptions(opts []Option) options {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	return o
}

// Ingestor persists records and referrers with full parity to a normal push.
//
// Implementations store the content in the object store and keep the search
// database (and referrer-derived state such as the signed flag and scan report
// summaries) consistent, mirroring the behavior of the gRPC store controller.
type Ingestor interface {
	// ImportRecord pushes a record to the content store and adds it to the
	// search index. Search indexing failures are logged but not fatal (the
	// content store is the source of truth), matching the store controller.
	ImportRecord(ctx context.Context, record *corev1.Record) (*corev1.RecordRef, error)

	// ImportReferrer pushes a referrer to the content store and applies the
	// referrer-derived database side-effects for its type:
	//   - Signature  -> mark the record signed + invalidate cached verifications
	//   - PublicKey  -> invalidate cached verifications
	// Remote ScanReport referrers are stored as content only and never written to
	// the scan_reports table, so scan verdicts always come from local scanners.
	// Database side-effects are logged but not fatal (the referrer is already
	// stored), matching the store controller.
	ImportReferrer(ctx context.Context, recordCID string, referrer *corev1.RecordReferrer) (*corev1.ReferrerRef, error)
}

type ingestor struct {
	store   types.StoreAPI
	db      types.DatabaseAPI
	options options
}

// New creates an Ingestor backed by the given content store and database. It
// refuses a record whose module artifacts fail ValidateArtifacts under opts.
func New(store types.StoreAPI, db types.DatabaseAPI, opts ...Option) Ingestor {
	return &ingestor{store: store, db: db, options: newOptions(opts)}
}

func (i *ingestor) ImportRecord(ctx context.Context, record *corev1.Record) (*corev1.RecordRef, error) {
	// A record that does not decode is left to the store, and is not indexed,
	// unless it has a module artifact: that could not be checked, so it is refused.
	recordData, decodeErr := record.Decode()
	switch {
	case decodeErr == nil:
		if err := validateArtifacts(recordData, i.options); err != nil {
			return nil, grpcerr.Wrap(err, codes.InvalidArgument, "record has an invalid module artifact")
		}
	case hasModuleArtifact(record):
		return nil, grpcerr.Wrap(decodeErr, codes.InvalidArgument, "record has a module artifact but does not decode")
	}

	// Push the record to the content store (source of truth).
	pushedRef, err := i.store.Push(ctx, record)
	if err != nil {
		// Callers log it: the store controller through the gRPC interceptor,
		// autosync on its own.
		return nil, grpcerr.Wrap(err, codes.Internal, "failed to push record to store")
	}

	logger.Info("Record pushed to store successfully", "cid", pushedRef.GetCid())

	// Add record to search index for discoverability.
	// Indexing failures are logged but do not fail the import.
	if decodeErr != nil {
		logger.Error("Failed to decode record for search index", "error", decodeErr, "cid", pushedRef.GetCid())

		return pushedRef, nil
	}

	if err := i.db.AddRecord(recordData); err != nil {
		logger.Error("Failed to add record to search index", "error", err, "cid", pushedRef.GetCid())
	} else {
		logger.Debug("Record added to search index successfully", "cid", pushedRef.GetCid())
	}

	return pushedRef, nil
}

func (i *ingestor) ImportReferrer(ctx context.Context, recordCID string, referrer *corev1.RecordReferrer) (*corev1.ReferrerRef, error) {
	// The referrer store handles type-specific storage logic.
	refStore, ok := i.store.(types.ReferrerStoreAPI)
	if !ok {
		return nil, fmt.Errorf("referrer storage not supported by current store implementation")
	}

	referrerRef, err := refStore.PushReferrer(ctx, recordCID, referrer)
	if err != nil {
		return nil, grpcerr.Wrap(err, codes.Internal, "failed to push referrer for record "+recordCID)
	}

	i.applyReferrerDBEffects(recordCID, referrer)

	logger.Debug("Referrer ingested successfully", "cid", recordCID, "type", referrer.GetType())

	return referrerRef, nil
}

// applyReferrerDBEffects updates referrer-derived database state based on the
// referrer type. All failures are logged but non-fatal: the referrer has
// already been stored, so the content store remains the source of truth.
func (i *ingestor) applyReferrerDBEffects(recordCID string, referrer *corev1.RecordReferrer) {
	referrerType := referrer.GetType()

	// If this is a signature referrer, mark the record as signed.
	if referrerType == corev1.SignatureReferrerType {
		if err := i.db.SetRecordSigned(recordCID); err != nil {
			logger.Warn("Failed to mark record as signed", "error", err, "cid", recordCID)
		} else {
			logger.Debug("Record marked as signed", "cid", recordCID)
		}
	}

	// Invalidate cached signature verifications when a signature or public key
	// is added so the reconciler re-verifies the record and picks up all signers
	// (e.g. the key signer after a public key is pushed).
	if referrerType == corev1.SignatureReferrerType || referrerType == corev1.PublicKeyReferrerType {
		if err := i.db.InvalidateSignatureVerificationsForRecord(recordCID); err != nil {
			logger.Warn("Failed to invalidate signature verification cache", "error", err, "cid", recordCID)
		} else {
			logger.Debug("Signature verification cache invalidated for record", "cid", recordCID)
		}
	}
}

// ValidateArtifacts checks, without fetching anything, that every module
// artifact of record describes its payload consistently. An artifact must
// embed its payload (data or json) or link it (urls), and name a digest that
// descriptor.ValidDigest accepts. Each URL must be absolute, with a host and
// the http or https scheme, or https only with WithHTTPSOnly. Embedded data
// must match the digest, and the size unless it is 0. Embedded json is not
// checked: the digest names bytes that a JSON value does not keep. A payload
// that is only linked needs its size. A module without an artifact passes.
func ValidateArtifacts(record coretypes.Record, opts ...Option) error {
	return validateArtifacts(record, newOptions(opts))
}

func validateArtifacts(record coretypes.Record, o options) error {
	for index, module := range record.GetModules() {
		if err := validateArtifact(module.GetArtifact(), o); err != nil {
			return fmt.Errorf("modules[%d] (%s): %w", index, module.GetName(), err)
		}
	}

	return nil
}

func validateArtifact(artifact *coretypes.ModuleArtifact, o options) error {
	if artifact == nil {
		return nil
	}

	embedded := len(artifact.Data) > 0 || artifact.JSON != nil
	if !embedded && len(artifact.URLs) == 0 {
		return fmt.Errorf("artifact: %w", descriptor.ErrNoPayload)
	}

	if !descriptor.ValidDigest(artifact.Digest) {
		return fmt.Errorf("%w %q", descriptor.ErrUnsupportedDigest, artifact.Digest)
	}

	for _, rawURL := range artifact.URLs {
		if err := checkArtifactURL(rawURL, o.httpsOnly); err != nil {
			return err
		}
	}

	switch {
	case len(artifact.Data) > 0:
		pin := &typesv1.Descriptor{Digest: artifact.Digest, Size: artifact.Size}
		if err := descriptor.Verify(pin, artifact.Data); err != nil {
			return fmt.Errorf("embedded data: %w", err)
		}
	case !embedded && artifact.Size == 0:
		return ErrLinkedArtifactWithoutSize
	}

	return nil
}

// checkArtifactURL refuses rawURL unless it is absolute, with a host and the
// https scheme, or the http scheme when httpsOnly is not set.
func checkArtifactURL(rawURL string, httpsOnly bool) error {
	want := "http or https"
	if httpsOnly {
		want = "https"
	}

	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && (httpsOnly || u.Scheme != "http")) {
		return fmt.Errorf("%w %q: want an absolute %s URL with a host", ErrInvalidArtifactURL, rawURL, want)
	}

	return nil
}

// hasModuleArtifact reports whether any module of the record's data has an artifact.
func hasModuleArtifact(record *corev1.Record) bool {
	for _, module := range record.GetData().GetFields()["modules"].GetListValue().GetValues() {
		if _, ok := module.GetStructValue().GetFields()["artifact"]; ok {
			return true
		}
	}

	return false
}
