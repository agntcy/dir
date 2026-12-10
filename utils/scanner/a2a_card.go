// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"errors"
	"fmt"

	"google.golang.org/protobuf/types/known/structpb"
)

// fetchCardReferences fetches the AgentCards that AI Catalog entries point to
// by url. A url shared by several entries is fetched once, and each entry is
// then checked against its own digest. A card that cannot be used is returned
// as a skipped result for that entry.
func (r *A2ARunner) fetchCardReferences(ctx context.Context, refs []catalogReference) ([]a2aCard, []*ScanResult) {
	var (
		cards   []a2aCard
		skipped []*ScanResult
	)

	documents := make(map[string]*fetchedDocument)

	for _, ref := range refs {
		doc := documents[ref.url]
		if doc == nil {
			doc = r.fetchDocument(ctx, ref.url)
			documents[ref.url] = doc
		}

		card, reason, err := doc.cardFor(ref.digest)
		if err != nil {
			a2aLogger.Warn("A2A agent card not usable, skipping", "url", logSafe(ref.url), "target", ref.target, "error", logSafe(err.Error()))

			skipped = append(skipped, &ScanResult{
				Target:        ref.target,
				Skipped:       true,
				SkippedReason: fmt.Sprintf("agent card %s: %s", ref.url, err),
				FailureReason: reason,
			})

			continue
		}

		cards = append(cards, a2aCard{target: ref.target, card: card})
	}

	return cards, skipped
}

// fetchedDocument is the body at one URL. The fetch does not consult a digest:
// several entries can pin different hashes of the same URL, and each pin is
// checked when that entry asks for the card.
type fetchedDocument struct {
	body        []byte
	fetchReason FailureReason
	fetchErr    error

	card         map[string]any
	decodeReason FailureReason
	decodeErr    error
	decoded      bool
}

// fetchDocument fetches rawURL without applying an entry digest.
func (r *A2ARunner) fetchDocument(ctx context.Context, rawURL string) *fetchedDocument {
	body, reason, err := fetchReference(ctx, r.fetch, catalogReference{url: rawURL}, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport)

	return &fetchedDocument{body: body, fetchReason: reason, fetchErr: err}
}

// cardFor returns the AgentCard for an entry that pins digest. A fetch failure
// applies to every entry. A digest mismatch is reported for that entry alone,
// and the body is decoded only after a pin matches.
func (d *fetchedDocument) cardFor(digest string) (map[string]any, FailureReason, error) {
	if d.fetchErr != nil {
		return nil, d.fetchReason, d.fetchErr
	}

	if err := verifyDigest(d.body, digest); err != nil {
		return nil, FailureEndpointURLInvalid, err
	}

	if !d.decoded {
		d.card, d.decodeReason, d.decodeErr = decodeAgentCard(d.body)
		d.decoded = true
	}

	if d.decodeErr != nil {
		return nil, d.decodeReason, d.decodeErr
	}

	return d.card, FailureNone, nil
}

// decodeAgentCard decodes an AgentCard document. On failure it returns the
// reason the card could not be used.
func decodeAgentCard(body []byte) (map[string]any, FailureReason, error) {
	document := &structpb.Struct{}
	if err := document.UnmarshalJSON(body); err != nil {
		return nil, FailureEndpointUnreachable, errors.New("not a JSON object")
	}

	card := entryA2ACard(structpb.NewStructValue(document))
	if len(card) == 0 {
		return nil, FailureEndpointUnreachable, errors.New("empty agent card")
	}

	return card, FailureNone, nil
}
