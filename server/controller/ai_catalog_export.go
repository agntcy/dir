// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"encoding/json"
	"fmt"
	"slices"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"google.golang.org/protobuf/encoding/protojson"
)

// formatAICatalog is the export format of a record's AI Catalog: the one it
// stores, or the nested catalog of a record with several artifacts, which its
// catalog entry links.
const formatAICatalog = "ai-catalog"

// exportFormatter returns the formatter for formatName: exportfmt's, or the
// ai-catalog format, whose nested catalogs name this Directory as their host.
func (c *aiFinderController) exportFormatter(formatName string) (exportfmt.Formatter, error) {
	if formatName == formatAICatalog {
		return aiCatalogFormatter{host: c.catalogHost(), publicURL: c.cfg.PublicURL}, nil
	}

	return exportfmt.GetFormatter(formatName) //nolint:wrapcheck // the caller lists the known formats
}

type aiCatalogFormatter struct {
	host      *catalogv1.HostInfo
	publicURL string
}

func (f aiCatalogFormatter) Format(record *corev1.Record) ([]byte, error) {
	adapter, err := record.Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", exportfmt.ErrUnsupportedRecord, err)
	}

	var catalogModules []string

	for _, module := range adapter.GetModules() {
		if slices.Contains(catalogv1.KnownCatalogModuleNames(), module.GetName()) {
			catalogModules = append(catalogModules, module.GetName())
		}
	}

	// An AI Catalog record serves the document it stores, as stored.
	if len(catalogModules) == 1 && catalogModules[0] == catalogv1.AICatalogModuleName {
		return storedCatalog(adapter)
	}

	if len(catalogModules) < 2 { //nolint:mnd // one artifact is exported in its own format
		return nil, fmt.Errorf("%w: the record has one artifact; export it in its own format", exportfmt.ErrUnsupportedRecord)
	}

	entry, err := catalogv1.RecordToCatalog(adapter, catalogv1.WithPublicURL(f.publicURL), catalogv1.WithInlineNested())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", exportfmt.ErrUnsupportedRecord, err)
	}

	raw, err := protojson.Marshal(entry.GetData())
	if err != nil {
		return nil, fmt.Errorf("marshal nested catalog: %w", err)
	}

	nested := &catalogv1.AICatalog{}
	if err := protojson.Unmarshal(raw, nested); err != nil {
		return nil, fmt.Errorf("read nested catalog: %w", err)
	}

	// Served on its own, the nested catalog is this Directory's.
	nested.Host = f.host

	return protojson.Marshal(nested) //nolint:wrapcheck // a valid catalog always marshals
}

// storedCatalog returns the AI Catalog document the record embeds.
func storedCatalog(record coretypes.Record) ([]byte, error) {
	for _, module := range record.GetModules() {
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

	return nil, fmt.Errorf("%w: the record's AI Catalog is not embedded", exportfmt.ErrUnsupportedRecord)
}

func (f aiCatalogFormatter) FileExtension() string {
	return exportfmt.ExtJSON
}
