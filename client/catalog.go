// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package client

import (
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
)

// AIFinder returns the Directory's AI Finder service (agntcy.dir.catalog.v1)
// on the client's connection: its records as AI Catalog entries, with their
// trust and scan status.
func (c *Client) AIFinder() catalogv1.AIFinderServiceClient {
	return catalogv1.NewAIFinderServiceClient(c.conn)
}
