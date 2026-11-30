// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt

import (
	"errors"
	"fmt"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func init() {
	RegisterFormatter(FormatAICatalog, &catalogFormatter{})
}

type catalogFormatter struct{}

func (f *catalogFormatter) Format(record *corev1.Record) ([]byte, error) {
	entry, err := catalogEntry(record)
	if err != nil {
		return nil, err
	}

	return marshalCatalog([]*catalogv1.CatalogEntry{entry})
}

func (f *catalogFormatter) FileExtension() string {
	return ExtJSON
}

// FormatCatalog renders records as one AI Catalog document.
// Records that cannot be projected are skipped. It returns the document, the
// number of entries written, and an error when no entry could be produced or a
// record failed for a reason other than having no catalog module.
func FormatCatalog(records []*corev1.Record) ([]byte, int, error) {
	entries := make([]*catalogv1.CatalogEntry, 0, len(records))

	for _, record := range records {
		entry, err := catalogEntry(record)
		if err != nil {
			if errors.Is(err, ErrUnsupportedRecord) {
				continue
			}

			return nil, 0, err
		}

		entries = append(entries, entry)
	}

	if len(entries) == 0 {
		return nil, 0, errors.New("no records contain a module the AI Catalog can project")
	}

	raw, err := marshalCatalog(entries)
	if err != nil {
		return nil, 0, err
	}

	return raw, len(entries), nil
}

// catalogEntry projects one OASF record onto a catalog entry. Trust, scan, and
// usage metadata are left unset: this path only has the record.
func catalogEntry(record *corev1.Record) (*catalogv1.CatalogEntry, error) {
	if record == nil || record.GetData() == nil {
		return nil, fmt.Errorf("record contains no data")
	}

	decoded, err := record.Decode()
	if err != nil {
		return nil, fmt.Errorf("failed to decode record: %w", err)
	}

	entry, err := catalogv1.RecordToCatalog(decoded)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedRecord, err)
	}

	return entry, nil
}

func marshalCatalog(entries []*catalogv1.CatalogEntry) ([]byte, error) {
	raw, err := protojson.MarshalOptions{
		Multiline: true,
		Indent:    "  ",
	}.Marshal(&catalogv1.AICatalog{
		SpecVersion: catalogv1.CatalogSpecVersion,
		Entries:     entries,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal AI Catalog: %w", err)
	}

	return append(raw, '\n'), nil
}
