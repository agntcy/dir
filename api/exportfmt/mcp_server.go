// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"encoding/json"
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"github.com/agntcy/oasf-sdk/pkg/translator"
)

func init() {
	RegisterFormatter(FormatMCP, &mcpServerFormatter{})
}

// mcpServerFormatter writes the MCP server definition (server.json) the
// record's integration/mcp artifact stores, as stored.
type mcpServerFormatter struct{}

func (f *mcpServerFormatter) Format(record *corev1.Record) ([]byte, error) {
	decoded, err := record.Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedRecord, err)
	}

	for _, module := range decoded.GetModules() {
		a := module.GetArtifact()
		if module.GetName() != translator.MCPModuleName || a == nil {
			continue
		}

		switch {
		case len(a.Data) > 0:
			return a.Data, nil
		case a.JSON != nil:
			return json.Marshal(a.JSON) //nolint:wrapcheck // a decoded JSON object always marshals
		case len(a.URLs) > 0:
			return nil, fmt.Errorf("%w: %s artifact: %w", ErrUnsupportedRecord, translator.MCPModuleName, descriptor.ErrNotEmbedded)
		}
	}

	return nil, fmt.Errorf("%w: the record has no %s artifact", ErrUnsupportedRecord, translator.MCPModuleName)
}

func (f *mcpServerFormatter) FileExtension() string {
	return ExtJSON
}
