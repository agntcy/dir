// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"cmp"
	"context"
	"encoding/base64"
	"slices"
	"strings"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	signv1 "github.com/agntcy/dir/api/sign/v1"
	"github.com/agntcy/dir/server/types"
	ocidigest "github.com/opencontainers/go-digest"
	httpbodypb "google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

// Bounds on what GetAgent adds to each scan report summary.
const (
	maxReportFindings      = 20
	maxFindingMessageRunes = 300
	maxReportEntries       = 200
)

// addScanDetails adds to each report summary of the entry's scan manifest,
// from the latest ScanReport referrer of its scanner, the findings and, for a
// scanned AI Catalog, the verdict on each of its entries, worst first. Only
// GetAgent adds them: listings keep the summary. The entry is left as it is
// when the referrers cannot be read.
func (c *aiFinderController) addScanDetails(ctx context.Context, cid string, entry *catalogv1.CatalogEntry) {
	summaries := entry.GetExtensions()[catalogv1.ScanResultExtensionKey].GetStructValue().GetFields()["reports"].GetListValue().GetValues()

	refStore, ok := c.store.(types.ReferrerStoreAPI)
	if !ok || len(summaries) == 0 {
		return
	}

	reports := map[string]*securityv1.ScanReport{}

	err := refStore.WalkReferrers(ctx, cid, corev1.ScanReportReferrerType, func(ref *corev1.RecordReferrer) error {
		report := &securityv1.ScanReport{}
		if report.UnmarshalReferrer(ref) != nil || report.GetScannerType() == securityv1.ScannerType_SCANNER_TYPE_UNSPECIFIED {
			return nil //nolint:nilerr // A report no summary names is skipped.
		}

		scanner := strings.TrimPrefix(report.GetScannerType().String(), "SCANNER_TYPE_")
		if prev := reports[scanner]; prev == nil || report.GetScannedAt() > prev.GetScannedAt() {
			reports[scanner] = report
		}

		return nil
	})
	if err != nil {
		aiFinderLogger.Warn("failed to read scan reports", "cid", cid, "error", err)

		return
	}

	for _, summary := range summaries {
		fields := summary.GetStructValue().GetFields()

		report, ok := reports[strings.ToUpper(fields["scannerType"].GetStringValue())]
		if !ok {
			continue
		}

		fields["findings"] = worstFirst(report.GetFindings(), maxReportFindings, (*securityv1.Finding).GetSeverity, func(f *securityv1.Finding) map[string]any {
			item := map[string]any{"severity": f.GetSeverity().ShortName(), "message": truncateRunes(f.GetMessage(), maxFindingMessageRunes)}
			if f.GetLocation() != "" {
				item["location"] = f.GetLocation()
			}

			return item
		})

		if len(report.GetEntries()) > 0 {
			fields["entries"] = worstFirst(report.GetEntries(), maxReportEntries, (*securityv1.EntryScan).GetMaxSeverity, func(e *securityv1.EntryScan) map[string]any {
				item := map[string]any{
					"identifier": e.GetIdentifier(), "isSafe": e.GetIsSafe(), "maxSeverity": e.GetMaxSeverity().ShortName(),
					"findingCount": e.GetFindingCount(), "status": strings.ToLower(strings.TrimPrefix(e.GetStatus().String(), "SCAN_STATUS_")),
				}
				if e.GetVersion() != "" {
					item["version"] = e.GetVersion()
				}

				if e.GetDigest() != "" {
					item["digest"] = e.GetDigest()
				}

				return item
			})
		}
	}
}

// worstFirst lists at most n items, the most severe first, each as item makes it.
func worstFirst[T any](items []T, n int, severity func(T) securityv1.Severity, item func(T) map[string]any) *structpb.Value {
	sorted := slices.Clone(items)
	slices.SortStableFunc(sorted, func(a, b T) int { return cmp.Compare(severity(b), severity(a)) })

	list := make([]any, 0, min(len(sorted), n))
	for _, value := range sorted[:min(len(sorted), n)] {
		list = append(list, item(value))
	}

	value, _ := structpb.NewValue(list)

	return value
}

// truncateRunes cuts s to at most n runes, marking a cut with an ellipsis.
func truncateRunes(s string, n int) string {
	if runes := []rune(s); len(runes) > n {
		return string(runes[:n-1]) + "…"
	}

	return s
}

// directoryExtensionPrefix begins the keys of the extensions only this
// Directory can vouch for: scans, usage, trust status, artifact details.
const directoryExtensionPrefix = "org.agntcy.dir."

// documentEntries returns entries as an AI Catalog document lists them:
// without this Directory's own data (see withoutDirectoryData), and, when
// flatten is set, with a record of several artifacts replaced by its
// artifacts of mediaTypes.
func documentEntries(entries []*catalogv1.CatalogEntry, mediaTypes []string, flatten bool) []*catalogv1.CatalogEntry {
	out := make([]*catalogv1.CatalogEntry, 0, len(entries))

	for _, entry := range entries {
		nested := nestedEntries(entry)
		if !flatten || nested == nil {
			out = append(out, withoutDirectoryData(entry))

			continue
		}

		for _, artifact := range nested {
			if slices.Contains(mediaTypes, artifact.GetType()) {
				out = append(out, withoutDirectoryData(artifact))
			}
		}
	}

	return out
}

// nestedEntries returns the entries of the catalog entry embeds, or nil.
func nestedEntries(entry *catalogv1.CatalogEntry) []*catalogv1.CatalogEntry {
	if entry.GetType() != catalogv1.CatalogMediaType || entry.GetData() == nil {
		return nil
	}

	raw, err := entry.GetData().MarshalJSON()
	if err != nil {
		return nil
	}

	catalog := &catalogv1.AICatalog{}
	if protojson.Unmarshal(raw, catalog) != nil {
		return nil
	}

	return catalog.GetEntries()
}

// withoutDirectoryData leaves out of an entry what only this Directory vouches
// for and a reader of the document cannot check: its own extensions, and the
// Trust Manifests in which it attests the record signatures it verified,
// which it does not sign. GET /v1/agents serves both.
func withoutDirectoryData(entry *catalogv1.CatalogEntry) *catalogv1.CatalogEntry {
	entry.TrustManifests = nil

	for key := range entry.GetExtensions() {
		if strings.HasPrefix(key, directoryExtensionPrefix) {
			delete(entry.GetExtensions(), key)
		}
	}

	return entry
}

// GetAgentSignature serves the bytes of one signature over the record whose
// digest is req.digest: what a record-signature attestation points at.
func (c *aiFinderController) GetAgentSignature(ctx context.Context, req *catalogv1.GetAgentSignatureRequest) (*httpbodypb.HttpBody, error) {
	cid, want := strings.TrimSpace(req.GetCid()), strings.TrimSpace(req.GetDigest())
	if cid == "" || want == "" {
		return nil, status.Error(codes.InvalidArgument, "cid and digest are required") //nolint:wrapcheck
	}

	refStore, ok := c.store.(types.ReferrerStoreAPI)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "signatures are not served by this registry") //nolint:wrapcheck
	}

	if err := c.gate.Check(ctx, cid); err != nil {
		st := status.Convert(err)

		return nil, status.Error(st.Code(), st.Message()) //nolint:wrapcheck
	}

	var found *httpbodypb.HttpBody

	err := refStore.WalkReferrers(ctx, cid, corev1.SignatureReferrerType, func(ref *corev1.RecordReferrer) error {
		sig := &signv1.Signature{}
		if found != nil || sig.UnmarshalReferrer(ref) != nil {
			return nil //nolint:nilerr // A referrer that is not a signature is skipped.
		}

		// The bytes the signature check records, and so the attestation's digest:
		// a keyless signature's Sigstore bundle, or a key signature itself.
		raw := []byte(sig.GetContentBundle())
		if len(raw) == 0 {
			var err error
			if raw, err = base64.StdEncoding.DecodeString(sig.GetSignature()); err != nil {
				raw = []byte(sig.GetSignature())
			}
		}

		if ocidigest.FromBytes(raw).String() == want {
			contentType := sig.GetContentType()
			if contentType == "" {
				contentType = "application/octet-stream"
			}

			found = &httpbodypb.HttpBody{ContentType: contentType, Data: raw}
		}

		return nil
	})
	if err != nil {
		aiFinderLogger.Warn("failed to read signatures", "cid", cid, "error", err)

		return nil, status.Error(codes.Internal, "failed to read signatures") //nolint:wrapcheck
	}

	if found == nil {
		return nil, status.Errorf(codes.NotFound, "no signature %q on record %q", want, cid)
	}

	return found, nil
}
