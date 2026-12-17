// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"encoding/json"
	"fmt"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
)

// formatAICatalog is the export format of the AI Catalog a record stores,
// which its catalog entry links.
const formatAICatalog = "ai-catalog"

// exportFormatter returns the formatter for formatName: exportfmt's, or the
// ai-catalog format.
func (c *aiFinderController) exportFormatter(formatName string) (exportfmt.Formatter, error) {
	if formatName == formatAICatalog {
		return aiCatalogFormatter{}, nil
	}

	return exportfmt.GetFormatter(formatName) //nolint:wrapcheck // the caller lists the known formats
}

// aiCatalogFormatter writes the AI Catalog document a record stores, as
// stored, so it matches the artifact's digest and its publisher's signature.
type aiCatalogFormatter struct{}

func (f aiCatalogFormatter) Format(record *corev1.Record) ([]byte, error) {
	adapter, err := record.Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", exportfmt.ErrUnsupportedRecord, err)
	}

	for _, module := range adapter.GetModules() {
		a := module.GetArtifact()
		if module.GetName() != catalogv1.AICatalogModuleName || a == nil {
			continue
		}

		if len(a.Data) > 0 {
			return a.Data, nil
		}

		if a.JSON != nil {
			return json.Marshal(a.JSON) //nolint:wrapcheck // a decoded JSON object always marshals
		}
	}

	return nil, fmt.Errorf("%w: the record has no embedded AI Catalog", exportfmt.ErrUnsupportedRecord)
}

func (f aiCatalogFormatter) FileExtension() string {
	return exportfmt.ExtJSON
}
