// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/types/known/structpb"
)

// resolveCardReferences fetches the MCP server cards that AI Catalog entries
// point to by url and returns the remotes each card lists, attributed to the
// entry that pointed at it. A remote already in seen is not returned again,
// and seen is updated with every remote returned.
//
// Card URLs come from publisher-controlled record data, so each one passes the
// endpoint URL check before it is fetched, the fetch refuses non-public
// addresses at dial time unless private endpoints are allowed, and a card that
// does not match the entry's digest is not used. A card that cannot be used is
// recorded as a skipped result for its entry.
func (r *MCPRunner) resolveCardReferences(ctx context.Context, refs []catalogReference, seen map[string]struct{}) ([]locatedEndpoint, []*ScanResult) {
	var (
		located []locatedEndpoint
		skipped []*ScanResult
	)

	fetched := make(map[string]struct{})

	for _, ref := range refs {
		if _, dup := fetched[ref.url]; dup {
			continue
		}

		fetched[ref.url] = struct{}{}

		card, reason, err := r.fetchCard(ctx, ref)
		if err != nil {
			mcpLogger.Warn("MCP server card not usable, skipping", "url", logSafe(ref.url), "target", ref.target, "error", logSafe(err.Error()))

			skipped = append(skipped, &ScanResult{
				Target:        ref.target,
				Skipped:       true,
				SkippedReason: fmt.Sprintf("server card %s: %s", ref.url, err),
				FailureReason: reason,
			})

			continue
		}

		for _, conn := range remoteConnections(card, "remotes") {
			if _, dup := seen[conn.url]; dup {
				continue
			}

			seen[conn.url] = struct{}{}

			located = append(located, locatedEndpoint{url: conn.url, target: ref.target})
		}
	}

	return located, skipped
}

// fetchCard fetches and decodes the server card ref points to. On failure it
// returns the reason the card could not be used.
func (r *MCPRunner) fetchCard(ctx context.Context, ref catalogReference) (*structpb.Struct, FailureReason, error) {
	body, reason, err := fetchReference(ctx, r.fetch, ref, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport)
	if err != nil {
		return nil, reason, err
	}

	card := &structpb.Struct{}
	if err := card.UnmarshalJSON(body); err != nil {
		return nil, FailureEndpointUnreachable, fmt.Errorf("not a JSON object: %w", err)
	}

	return card, FailureNone, nil
}
