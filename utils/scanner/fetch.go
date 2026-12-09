// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/agntcy/dir/utils/safefetch"
)

// documentFetcher fetches a document a record points to. *safefetch.Client
// satisfies it.
type documentFetcher interface {
	Get(ctx context.Context, rawURL string) ([]byte, error)
}

// newDocumentFetcher returns a fetcher that applies the same address and
// scheme policy as the endpoint scan, enforced when the connection is opened.
func newDocumentFetcher(allowPrivate, allowInsecure bool) documentFetcher {
	var opts []safefetch.Option

	if allowInsecure {
		opts = append(opts, safefetch.WithAllowHTTP())
	}

	if allowPrivate {
		opts = append(opts, safefetch.WithAllowPrivate())
	}

	return safefetch.New(opts...)
}

// fetchReference fetches the document an AI Catalog entry points to by url.
// The url is publisher-controlled, so it passes the endpoint URL check before
// it is requested, the fetch refuses non-public addresses at dial time unless
// private endpoints are allowed, and a document that does not match the
// entry's digest is refused. On failure it returns the reason the document
// could not be used.
func fetchReference(ctx context.Context, fetcher documentFetcher, ref catalogReference, allowPrivate, allowInsecure bool) ([]byte, FailureReason, error) {
	if err := validateEndpointURL(ref.url, allowPrivate, allowInsecure); err != nil {
		return nil, FailureEndpointURLInvalid, err
	}

	body, err := fetcher.Get(ctx, ref.url)
	if err != nil {
		err = fmt.Errorf("fetch: %w", err)

		if errors.Is(err, safefetch.ErrDisallowedAddress) {
			return nil, FailureEndpointURLInvalid, err
		}

		return nil, FailureEndpointUnreachable, err
	}

	if err := verifyDigest(body, ref.digest); err != nil {
		return nil, FailureEndpointURLInvalid, err
	}

	return body, FailureNone, nil
}

// verifyDigest checks body against an AI Catalog "sha256:<hex>" digest. An
// empty digest pins nothing and always passes. Any other algorithm is refused
// rather than skipped, so a pin is never silently ignored.
func verifyDigest(body []byte, digest string) error {
	if digest == "" {
		return nil
	}

	algorithm, want, ok := strings.Cut(digest, ":")
	if !ok || algorithm != "sha256" {
		return fmt.Errorf("unsupported digest %q", digest)
	}

	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, want) {
		return fmt.Errorf("digest mismatch: entry pins %s, document is sha256:%s", digest, got)
	}

	return nil
}
