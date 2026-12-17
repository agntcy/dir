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

// aiCatalogModuleName is the module whose artifact the ai-catalog format
// writes: catalogv1.AICatalogModuleName, not imported, as catalog/v1 imports
// this package.
const aiCatalogModuleName = "integration/ai_catalog"

func init() {
	RegisterFormatter(FormatMCP, &storedFormatter{module: translator.MCPModuleName})
	RegisterFormatter(FormatAICatalog, &storedFormatter{module: aiCatalogModuleName})
}

// storedFormatter writes the document the artifact of the record's module
// stores, as stored: the MCP server definition (server.json) for mcp, the AI
// Catalog for ai-catalog. Its bytes match the artifact's digest, and an AI
// Catalog's publisher signature still verifies.
type storedFormatter struct {
	module string
}

func (f *storedFormatter) Format(record *corev1.Record) ([]byte, error) {
	payload, ok, err := storedPayload(record, f.module)
	if !ok && err == nil {
		err = fmt.Errorf("%w: the record has no %s artifact", ErrUnsupportedRecord, f.module)
	}

	return payload, err
}

func (f *storedFormatter) FileExtension() string {
	return ExtJSON
}

// storedPayload returns the payload the artifact of the record's module named
// moduleName embeds, as stored: its data, or its json. ok is false when the
// module has no artifact, as in records from before OASF 1.2.0. A payload that
// is only linked fails with descriptor.ErrNotEmbedded. Every error wraps
// ErrUnsupportedRecord.
func storedPayload(record *corev1.Record, moduleName string) ([]byte, bool, error) {
	decoded, err := record.Decode()
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrUnsupportedRecord, err)
	}

	for _, module := range decoded.GetModules() {
		a := module.GetArtifact()
		if module.GetName() != moduleName || a == nil {
			continue
		}

		switch {
		case len(a.Data) > 0:
			return a.Data, true, nil
		case a.JSON != nil:
			payload, err := json.Marshal(a.JSON)
			if err != nil {
				return nil, true, fmt.Errorf("%w: %s artifact json: %w", ErrUnsupportedRecord, moduleName, err)
			}

			return payload, true, nil
		case len(a.URLs) > 0:
			return nil, true, fmt.Errorf("%w: %s artifact: %w", ErrUnsupportedRecord, moduleName, descriptor.ErrNotEmbedded)
		}
	}

	return nil, false, nil
}
