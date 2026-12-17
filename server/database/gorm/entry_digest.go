// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gorm

import (
	"fmt"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	coretypes "github.com/agntcy/dir/api/core/types"
)

// EntryDigest is a digest the AI Catalog of a record lists: one of its
// integration/ai_catalog module's entry_digests. A digest search finds the
// catalogs that hold an entry through it.
type EntryDigest struct {
	ID        uint   `gorm:"primarykey"`
	RecordCID string `gorm:"column:record_cid;not null;index"`
	Digest    string `gorm:"not null;index"`
}

// convertEntryDigests returns the distinct entry digests the record's AI
// Catalog modules list.
func convertEntryDigests(modules []coretypes.Module, recordCID string) []EntryDigest {
	var (
		result []EntryDigest
		seen   = map[string]bool{}
	)

	for _, module := range modules {
		if module.GetName() != catalogv1.AICatalogModuleName {
			continue
		}

		values, _ := module.GetData()["entry_digests"].([]any)
		for _, value := range values {
			if digest, ok := value.(string); ok && digest != "" && !seen[digest] {
				seen[digest] = true
				result = append(result, EntryDigest{RecordCID: recordCID, Digest: digest})
			}
		}
	}

	return result
}

// backfillEntryDigests stores the entry digests of a record indexed before
// they were kept.
func (d *DB) backfillEntryDigests(cid string, modules []coretypes.Module) error {
	want := convertEntryDigests(modules, cid)
	if len(want) == 0 {
		return nil
	}

	var count int64
	if err := d.gormDB.Model(&EntryDigest{}).Where("record_cid = ?", cid).Count(&count).Error; err != nil {
		return fmt.Errorf("failed to count entry digests: %w", err)
	}

	if count > 0 {
		return nil
	}

	if err := d.gormDB.Create(&want).Error; err != nil {
		return fmt.Errorf("failed to backfill entry digests: %w", err)
	}

	return nil
}
