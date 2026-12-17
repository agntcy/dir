// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"fmt"
	"mime"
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
	catalogTypeAISkill   = "application/ai-skill"
	// catalogTypeSkillMarkdown is a SKILL.md published as markdown with the
	// agent skills profile.
	catalogTypeSkillMarkdown = `text/markdown; profile="urn:air:agent-skills"`

	agentSkillsProfile = "urn:air:agent-skills"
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
	var entries []catalogEntry

	for moduleIndex, mod := range recordModules(record) {
		entries = append(entries, catalogEntries(moduleIndex, mod, entryTypes...)...)
	}

	return entries
}

// catalogReference is an AI Catalog entry that points to its artifact by url
// instead of carrying it inline.
type catalogReference struct {
	target string
	url    string
	// digest is the entry's "sha256:<hex>" pin on the artifact, or empty.
	digest string
}

// recordCatalogReferences returns the url-only entries of every AI Catalog
// module in the record whose type is one of entryTypes, in record order.
func recordCatalogReferences(record *corev1.Record, entryTypes ...string) []catalogReference {
	var refs []catalogReference

	for moduleIndex, mod := range recordModules(record) {
		refs = append(refs, catalogReferences(moduleIndex, mod, entryTypes...)...)
	}

	return refs
}

// recordModules decodes the record and returns its modules, or nil when the
// record is not a decodable v1 record.
func recordModules(record *corev1.Record) []*typesv1.Module {
	if record == nil {
		return nil
	}

	decoded, err := record.Decode()
	if err != nil || !decoded.HasV1() {
		return nil
	}

	return decoded.GetV1().GetModules()
}

// catalogEntries returns the inline entries of mod whose type is one of
// entryTypes, when mod is an AI Catalog module. An entry that references its
// artifact by url is left to catalogReferences. Nested catalogs are not
// descended into.
//
// The target is "/modules/N/artifact/json/entries/I" for an embedded document.
// For a document carried as raw bytes it is "/modules/N/artifact/data/entries/I",
// a path into the decoded document.
func catalogEntries(moduleIndex int, mod *typesv1.Module, entryTypes ...string) []catalogEntry {
	var entries []catalogEntry

	forEachCatalogEntry(moduleIndex, mod, entryTypes, func(target string, entry *structpb.Struct) {
		if data := inlineData(entry); data != nil {
			entries = append(entries, catalogEntry{
				target:    target,
				entryType: canonicalEntryType(entry.GetFields()["type"].GetStringValue()),
				data:      data,
			})
		}
	})

	return entries
}

// catalogReferences returns the entries of mod whose type is one of entryTypes
// and that carry a url and no inline data, when mod is an AI Catalog module.
// Targets follow catalogEntries.
func catalogReferences(moduleIndex int, mod *typesv1.Module, entryTypes ...string) []catalogReference {
	var refs []catalogReference

	forEachCatalogEntry(moduleIndex, mod, entryTypes, func(target string, entry *structpb.Struct) {
		if inlineData(entry) != nil {
			return
		}

		if u := entry.GetFields()["url"].GetStringValue(); u != "" {
			refs = append(refs, catalogReference{
				target: target,
				url:    u,
				digest: entry.GetFields()["digest"].GetStringValue(),
			})
		}
	})

	return refs
}

// forEachCatalogEntry calls fn with the target and body of every entry of mod
// whose type is one of entryTypes, when mod is an AI Catalog module.
func forEachCatalogEntry(moduleIndex int, mod *typesv1.Module, entryTypes []string, fn func(target string, entry *structpb.Struct)) {
	if mod.GetName() != aiCatalogModuleName {
		return
	}

	document, base := artifactDocument(moduleIndex, mod.GetArtifact())
	if document == nil {
		return
	}

	for entryIndex, value := range document.GetFields()["entries"].GetListValue().GetValues() {
		entry := value.GetStructValue()
		if !slices.Contains(entryTypes, canonicalEntryType(entry.GetFields()["type"].GetStringValue())) {
			continue
		}

		fn(fmt.Sprintf("%s/entries/%d", base, entryIndex), entry)
	}
}

// canonicalEntryType returns the media type an entry's type is matched by:
// lowercased and without parameters, so "Application/MCP-Server-Card+JSON;
// charset=utf-8" is an MCP server card. The agent skills profile of
// text/markdown is the exception, since that parameter is what makes the
// markdown a skill. A type that does not parse is returned unchanged.
func canonicalEntryType(raw string) string {
	mediaType, params, err := mime.ParseMediaType(raw)
	if err != nil {
		return raw
	}

	if mediaType == "text/markdown" && params["profile"] == agentSkillsProfile {
		return catalogTypeSkillMarkdown
	}

	return mediaType
}

// inlineData returns the entry's inline artifact, or nil when it has none.
func inlineData(entry *structpb.Struct) *structpb.Value {
	data := entry.GetFields()["data"]
	if data == nil {
		return nil
	}

	if _, isNull := data.GetKind().(*structpb.Value_NullValue); isNull {
		return nil
	}

	return data
}

// CatalogEntryName is the identity of one AI Catalog entry. Identifier is
// unique within a catalog on its own when Version is empty, and together with
// Version when the entry sets one.
type CatalogEntryName struct {
	Identifier string
	Version    string
}

// CatalogEntryNames maps each AI Catalog entry's JSON pointer to its name.
// Scanners record that pointer as a ScanResult target. An entry with no
// identifier is omitted, and nested catalogs are not walked: a nested entry
// is data of its parent, not an entry of this record's catalog.
func CatalogEntryNames(record *corev1.Record) map[string]CatalogEntryName {
	names := make(map[string]CatalogEntryName)

	for moduleIndex, mod := range recordModules(record) {
		if mod.GetName() != aiCatalogModuleName {
			continue
		}

		document, base := artifactDocument(moduleIndex, mod.GetArtifact())
		if document == nil {
			continue
		}

		for entryIndex, value := range document.GetFields()["entries"].GetListValue().GetValues() {
			entry := value.GetStructValue()
			if entry == nil {
				continue
			}

			identifier := entry.GetFields()["identifier"].GetStringValue()
			if identifier == "" {
				continue
			}

			names[fmt.Sprintf("%s/entries/%d", base, entryIndex)] = CatalogEntryName{
				Identifier: identifier,
				Version:    entry.GetFields()["version"].GetStringValue(),
			}
		}
	}

	if len(names) == 0 {
		return nil
	}

	return names
}

// artifactDocument returns the JSON document an artifact embeds, such as an AI
// Catalog, and the target it lives at. A descriptor with only urls has no
// document to read.
func artifactDocument(moduleIndex int, artifact *typesv1.Descriptor) (*structpb.Struct, string) {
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
		catalogLogger.Warn("artifact data is not a JSON object, skipping", "module", moduleIndex, "error", err)

		return nil, ""
	}

	return document, base + "/data"
}
