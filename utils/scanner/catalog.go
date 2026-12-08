// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"fmt"
	"slices"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	aiCatalogModuleName = "integration/ai_catalog"

	catalogTypeA2ACard   = "application/a2a-agent-card+json"
	catalogTypeMCPCard   = "application/mcp-server-card+json"
	catalogTypeSkillMD   = "application/agent-skills+md"
	catalogTypeSkillGzip = "application/agent-skills+gzip"
)

var catalogLogger = logging.Logger("utils/scanner/catalog")

// catalogEntry is one inline entry of an AI Catalog module.
type catalogEntry struct {
	target    string
	entryType string
	data      *structpb.Value
}

// recordCatalogEntries returns the inline entries of every AI Catalog module
// in the record whose type is one of entryTypes, in record order.
func recordCatalogEntries(record *corev1.Record, entryTypes ...string) []catalogEntry {
	if record == nil {
		return nil
	}

	decoded, err := record.Decode()
	if err != nil || !decoded.HasV1() {
		return nil
	}

	var entries []catalogEntry

	for moduleIndex, mod := range decoded.GetV1().GetModules() {
		entries = append(entries, catalogEntries(moduleIndex, mod, entryTypes...)...)
	}

	return entries
}

// catalogEntries returns the inline entries of mod whose type is one of
// entryTypes, when mod is an AI Catalog module. An entry that references its
// artifact by url is skipped: the url is publisher-chosen, so it is not
// fetched. Nested catalogs are not descended into.
//
// The target is "/modules/N/artifact/json/entries/I" for an embedded document.
// For a document carried as raw bytes it is "/modules/N/artifact/data/entries/I",
// a path into the decoded document.
func catalogEntries(moduleIndex int, mod *typesv1.Module, entryTypes ...string) []catalogEntry {
	if mod.GetName() != aiCatalogModuleName {
		return nil
	}

	document, base := catalogDocument(moduleIndex, mod.GetArtifact())
	if document == nil {
		return nil
	}

	var entries []catalogEntry

	for entryIndex, value := range document.GetFields()["entries"].GetListValue().GetValues() {
		entry := value.GetStructValue()

		entryType := entry.GetFields()["type"].GetStringValue()
		if !slices.Contains(entryTypes, entryType) {
			continue
		}

		data := entry.GetFields()["data"]
		if data == nil {
			continue
		}

		if _, isNull := data.GetKind().(*structpb.Value_NullValue); isNull {
			continue
		}

		entries = append(entries, catalogEntry{
			target:    fmt.Sprintf("%s/entries/%d", base, entryIndex),
			entryType: entryType,
			data:      data,
		})
	}

	return entries
}

// catalogDocument returns the AI Catalog document an artifact carries and the
// target it lives at. A descriptor with only urls has no document to read.
func catalogDocument(moduleIndex int, artifact *typesv1.Descriptor) (*structpb.Struct, string) {
	base := fmt.Sprintf("/modules/%d/artifact", moduleIndex)

	if document := artifact.GetJson(); document != nil {
		return document, base + "/json"
	}

	raw := artifact.GetData()
	if len(raw) == 0 {
		return nil, ""
	}

	document := &structpb.Struct{}
	if err := document.UnmarshalJSON(raw); err != nil {
		catalogLogger.Warn("AI Catalog artifact data is not a JSON object, skipping", "module", moduleIndex, "error", err)

		return nil, ""
	}

	return document, base + "/data"
}
