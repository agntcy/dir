// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// moduleArtifact returns the artifact of the first module named name that
// has a payload, and the module's index. It returns nil when no such module
// has one, as in older records, which keep the payload in module data.
func moduleArtifact(modules []*typesv1.Module, name string) (int, *typesv1.Descriptor) {
	for i, mod := range modules {
		if a := mod.GetArtifact(); mod.GetName() == name && hasPayload(a) {
			return i, a
		}
	}

	return -1, nil
}

// hasPayload reports whether an artifact embeds or links a payload.
func hasPayload(artifact *typesv1.Descriptor) bool {
	return descriptor.Embedded(artifact) || descriptor.Linked(artifact)
}

// embedLinkedArtifact returns record with the payload that the artifact of its
// first module named name only links to fetched and embedded as artifact.data,
// so a runner reads it as it reads an embedded one. The record is returned as
// is when that artifact embeds its payload or there is none. A payload that
// cannot be had leaves the record as is and is returned as a skipped result
// for the module.
func embedLinkedArtifact(ctx context.Context, fetcher documentFetcher, record *corev1.Record, name string, allowPrivate, allowInsecure bool) (*corev1.Record, []*ScanResult) {
	index, artifact := moduleArtifact(recordModules(record), name)
	if artifact == nil || descriptor.Embedded(artifact) {
		return record, nil
	}

	payload, reason, err := fetchArtifact(ctx, fetcher, artifact, allowPrivate, allowInsecure)
	if err != nil {
		return record, []*ScanResult{{
			Target:        fmt.Sprintf("/modules/%d", index),
			Skipped:       true,
			SkippedReason: fmt.Sprintf("%s artifact: %s", name, err),
			FailureReason: reason,
		}}
	}

	embedded := proto.CloneOf(record)

	module := embedded.GetData().GetFields()["modules"].GetListValue().GetValues()[index].GetStructValue()
	module.GetFields()["artifact"].GetStructValue().Fields["data"] = structpb.NewStringValue(base64.StdEncoding.EncodeToString(payload))

	return embedded, nil
}

// EmbedLinkedCatalog returns record with the AI Catalog that the artifact of
// its AI Catalog module only links to fetched, checked against the artifact's
// digest and size, and embedded as artifact.data. The catalog's entries are
// then named and scanned as an embedded catalog's are. The record is returned
// as is when its catalog is embedded or it has none. A catalog that cannot be
// had leaves the record as is and is the error. allowPrivate and
// allowInsecure apply the endpoint rules to the catalog's urls.
func EmbedLinkedCatalog(ctx context.Context, record *corev1.Record, allowPrivate, allowInsecure bool) (*corev1.Record, error) {
	return embedLinkedCatalog(ctx, newDocumentFetcher(allowPrivate, allowInsecure), record, allowPrivate, allowInsecure)
}

func embedLinkedCatalog(ctx context.Context, fetcher documentFetcher, record *corev1.Record, allowPrivate, allowInsecure bool) (*corev1.Record, error) {
	embedded, unusable := embedLinkedArtifact(ctx, fetcher, record, aiCatalogModuleName, allowPrivate, allowInsecure)
	if len(unusable) > 0 {
		return record, errors.New(unusable[0].SkippedReason)
	}

	return embedded, nil
}

// maxSubCatalogs bounds how many sub-catalogs of one catalog a scan fetches.
const maxSubCatalogs = 5

// EmbedSubCatalogs returns record with each sub-catalog its AI Catalog links
// (an entry of type application/ai-catalog+json with a url and no data)
// fetched as an AI Catalog reference is, checked against the entry's digest,
// and embedded as that entry's data. The sub-catalogs' entries are then named
// and scanned with the catalog's own, and their verdicts roll up into the
// sub-catalog's entry. Only the catalog's own entries are followed, among the
// maxCatalogEntries a scan reads and at most maxSubCatalogs of them: a
// sub-catalog's sub-catalogs are not. One that
// cannot be had stays linked, its entries unscanned, and is returned as a
// skipped result for its entry. The record is returned as is when there is
// nothing to embed.
func EmbedSubCatalogs(ctx context.Context, record *corev1.Record, allowPrivate, allowInsecure bool) (*corev1.Record, []*ScanResult) {
	return embedSubCatalogs(ctx, newDocumentFetcher(allowPrivate, allowInsecure), record, allowPrivate, allowInsecure)
}

func embedSubCatalogs(ctx context.Context, fetcher documentFetcher, record *corev1.Record, allowPrivate, allowInsecure bool) (*corev1.Record, []*ScanResult) {
	index, artifact := moduleArtifact(recordModules(record), aiCatalogModuleName)
	if artifact == nil {
		return record, nil
	}

	document, base := artifactDocument(index, artifact)
	if document == nil {
		return record, nil
	}

	fetched, embedded := 0, 0

	var unusable []*ScanResult

	for i, value := range document.GetFields()["entries"].GetListValue().GetValues() {
		if i == maxCatalogEntries {
			break
		}

		entry := value.GetStructValue()
		ref := catalogReference{
			target: fmt.Sprintf("%s/entries/%d", base, i),
			url:    entry.GetFields()["url"].GetStringValue(),
			digest: entry.GetFields()["digest"].GetStringValue(),
		}

		if canonicalEntryType(entry.GetFields()["type"].GetStringValue()) != catalogTypeCatalog || inlineData(entry) != nil || ref.url == "" {
			continue
		}

		if fetched == maxSubCatalogs {
			catalogLogger.Warn("catalog links more sub-catalogs than a scan follows", "limit", maxSubCatalogs)

			break
		}

		fetched++

		body, reason, err := fetchReference(ctx, fetcher, ref, allowPrivate, allowInsecure)

		sub := &structpb.Struct{}
		if err == nil {
			if err = sub.UnmarshalJSON(body); err != nil {
				reason, err = FailureEndpointURLInvalid, fmt.Errorf("not a JSON object: %w", err)
			}
		}

		if err != nil {
			unusable = append(unusable, &ScanResult{
				Target:        ref.target,
				Skipped:       true,
				SkippedReason: fmt.Sprintf("sub-catalog %s: %s", ref.url, err),
				FailureReason: reason,
			})

			continue
		}

		entry.Fields["data"] = structpb.NewStructValue(sub)
		embedded++
	}

	if embedded == 0 {
		return record, unusable
	}

	return withArtifactDocument(record, index, document, strings.HasSuffix(base, "/json")), unusable
}

// withArtifactDocument returns a copy of record whose module index carries
// document as its artifact: as artifact.json when asJSON is set, as the bytes
// of artifact.data otherwise, so scan targets keep their form.
func withArtifactDocument(record *corev1.Record, index int, document *structpb.Struct, asJSON bool) *corev1.Record {
	field, value := "json", structpb.NewStructValue(document)

	if !asJSON {
		raw, err := document.MarshalJSON()
		if err != nil {
			return record
		}

		field, value = "data", structpb.NewStringValue(base64.StdEncoding.EncodeToString(raw))
	}

	embedded := proto.CloneOf(record)
	module := embedded.GetData().GetFields()["modules"].GetListValue().GetValues()[index].GetStructValue()
	module.GetFields()["artifact"].GetStructValue().Fields[field] = value

	return embedded
}

// fetchArtifact fetches the payload a module artifact links to: the body of
// the first of its urls that matches the artifact's digest and size. Each url
// is checked and fetched as an AI Catalog reference is. On failure it returns
// the reason the payload could not be had and why each url failed.
func fetchArtifact(ctx context.Context, fetcher documentFetcher, artifact *typesv1.Descriptor, allowPrivate, allowInsecure bool) ([]byte, FailureReason, error) {
	// Nothing fetched could be checked against such a pin.
	if !descriptor.ValidDigest(artifact.GetDigest()) {
		return nil, FailureEndpointURLInvalid, fmt.Errorf("unsupported digest %q", artifact.GetDigest())
	}

	var (
		reason FailureReason
		failed []string
	)

	for _, u := range artifact.GetUrls() {
		body, why, err := fetchReference(ctx, fetcher, catalogReference{url: u}, allowPrivate, allowInsecure)
		if err == nil {
			if err = descriptor.Verify(artifact, body); err == nil {
				return body, FailureNone, nil
			}

			why = FailureEndpointURLInvalid
		}

		failed = append(failed, fmt.Sprintf("%s: %s", u, err))
		reason = why
	}

	return nil, reason, errors.New(strings.Join(failed, "; "))
}
