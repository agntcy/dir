// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"fmt"
	"slices"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"google.golang.org/protobuf/encoding/protojson"
)

// exportFormatter returns exportfmt's formatter for formatName. The
// ai-catalog format also writes the nested catalog of a record with several
// artifacts, which its catalog entry links, hosted by this Directory.
func (c *aiFinderController) exportFormatter(formatName string) (exportfmt.Formatter, error) {
	formatter, err := exportfmt.GetFormatter(formatName)
	if err != nil || formatName != exportfmt.FormatAICatalog {
		return formatter, err //nolint:wrapcheck // the caller lists the known formats
	}

	return nestedCatalogFormatter{stored: formatter, host: c.catalogHost(), publicURL: c.cfg.PublicURL}, nil
}

// nestedCatalogFormatter writes the nested catalog of a record with several
// artifacts, and the AI Catalog any other record stores, as stored.
type nestedCatalogFormatter struct {
	stored    exportfmt.Formatter
	host      *catalogv1.HostInfo
	publicURL string
}

func (f nestedCatalogFormatter) Format(record *corev1.Record) ([]byte, error) {
	adapter, err := record.Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", exportfmt.ErrUnsupportedRecord, err)
	}

	catalogModules := 0

	for _, module := range adapter.GetModules() {
		if slices.Contains(catalogv1.KnownCatalogModuleNames(), module.GetName()) {
			catalogModules++
		}
	}

	if catalogModules < 2 { //nolint:mnd // one artifact has no nested catalog
		return f.stored.Format(record) //nolint:wrapcheck // exportfmt names the problem
	}

	// The entries link the record's exports under this Directory's public URL.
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

func (f nestedCatalogFormatter) FileExtension() string {
	return exportfmt.ExtJSON
}
