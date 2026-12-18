// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package controller

import (
	"fmt"
	"slices"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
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

	if !generatesNestedCatalog(adapter) {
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

	// Served on its own, the nested catalog is this Directory's, and as a
	// catalog document it carries no Directory-only data.
	nested.Host = f.host
	for _, e := range nested.GetEntries() {
		withoutDirectoryData(e)
	}

	return protojson.Marshal(nested) //nolint:wrapcheck // a valid catalog always marshals
}

// generatesNestedCatalog reports whether the record has several artifacts, so
// that its ai-catalog export is a nested catalog this Directory generates
// rather than a catalog it stores as its publisher served it.
func generatesNestedCatalog(record interface{ GetModules() []coretypes.Module }) bool {
	catalogModules := 0

	for _, module := range record.GetModules() {
		if slices.Contains(catalogv1.KnownCatalogModuleNames(), module.GetName()) {
			catalogModules++
		}
	}

	return catalogModules > 1
}

func (f nestedCatalogFormatter) FileExtension() string {
	return exportfmt.ExtJSON
}

// exportContentType is the Content-Type of an export. A nested catalog this
// Directory generates is an AI Catalog, which the gateway signs as its
// operator; a stored catalog keeps its publisher's signature and is sent as
// plain JSON, so the gateway never signs another operator's document.
func exportContentType(formatter exportfmt.Formatter, record *corev1.Record, data []byte) string {
	if _, ok := formatter.(nestedCatalogFormatter); ok {
		if adapter, err := record.Decode(); err == nil && generatesNestedCatalog(adapter) {
			return catalogv1.CatalogMediaType
		}
	}

	return exportfmt.ContentTypeForExtension(exportfmt.ExtensionFor(formatter, data))
}
