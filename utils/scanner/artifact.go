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
