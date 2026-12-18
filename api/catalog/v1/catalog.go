// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	coretypes "github.com/agntcy/dir/api/core/types"
	"github.com/agntcy/dir/api/exportfmt"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// CatalogMediaType is the media type used for a container
	// entry carrying an embedded or nested AI Catalog.
	CatalogMediaType = "application/ai-catalog+json"

	// recordRefName begins the {name} of a record's identifiers, which the
	// record's CID ends: urn:air:<publisher>:org.agntcy/ref/<cid>[:<kind>].
	recordRefName = "org.agntcy/ref/"

	// CatalogSpecVersion is the AI Catalog spec version.
	CatalogSpecVersion = "1.0"

	// Protocol-specific media types supported by AI Catalog.
	ProtocolA2ACardJsonMediaType       = "application/a2a-agent-card+json"
	ProtocolMCPServerJsonMediaType     = "application/mcp-server+json"
	ProtocolMCPCardJsonMediaType       = "application/mcp-server-card+json"
	ProtocolAgentSkillsMdMediaType     = "application/agent-skills+md"
	ProtocolAgentSkillsBundleMediaType = "application/agent-skills+gzip"

	// MCPServerCardSchema is the $schema of the MCP Server Cards projected from
	// integration/mcp modules.
	MCPServerCardSchema = "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json"

	// OASF module names.
	A2AModuleName         = "integration/a2a"
	MCPModuleName         = "integration/mcp"
	AgentSkillsModuleName = "core/language_model/agentskills"
	AICatalogModuleName   = "integration/ai_catalog"

	TrustStatusMetadataKey    = "org.agntcy.dir.trust.v1.Status"
	ScanResultExtensionKey    = "org.agntcy.dir.security.v1.ScanResult"
	UsageMetricsExtensionKey  = "org.agntcy.dir.usage.v1.Metrics"
	CatalogPagingExtensionKey = "org.agntcy.dir.catalog.v1.Paging"
	SignerExtensionKey        = "org.agntcy.dir.security.v1.Signer"
	// ArtifactExtensionKey holds what the module artifact says beyond the
	// entry's own fields: its size in bytes. The DIR API serves it; AI
	// Catalog documents leave it out.
	ArtifactExtensionKey = "org.agntcy.dir.core.v1.Artifact"

	verificationStatusVerified = "verified"
)

// catalogModuleProjection captures the per-module projection rules: the
// media type a module advertises, the URN suffix used to disambiguate the
// module's entry inside a multi-module container, and a short human label
// used to synthesise nested display names.
type catalogModuleProjection struct {
	MediaType string
	Label     string
	Suffix    string
	// Format is the export format that serves the module's stored artifact.
	Format string
}

func KnownCatalogModuleNames() []string {
	names := make([]string, 0, len(catalogModules))
	for name := range catalogModules {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

// catalogModules maps OASF integration module names onto their AI Catalog
// projection rules. A record is projectable only if it carries at least
// one of these modules.
//
// Mapped from OASF module names: https://schema.oasf.outshift.com/modules
var catalogModules = map[string]catalogModuleProjection{
	MCPModuleName: {
		// A module without an artifact projects a Server Card; one with an
		// artifact, its server.json (see artifactType).
		MediaType: ProtocolMCPCardJsonMediaType, Label: "MCP", Suffix: "mcp", Format: exportfmt.FormatMCP,
	},
	A2AModuleName: {
		MediaType: ProtocolA2ACardJsonMediaType, Label: "A2A", Suffix: "a2a", Format: exportfmt.FormatA2A,
	},
	AgentSkillsModuleName: {
		// Markdown vs bundle is resolved from module data in getModuleMediaType.
		MediaType: ProtocolAgentSkillsMdMediaType, Label: "Skill", Suffix: "skill", Format: exportfmt.FormatAgentSkill,
	},
	AICatalogModuleName: {
		MediaType: CatalogMediaType, Label: "AI Catalog", Suffix: "catalog", Format: exportfmt.FormatAICatalog,
	},
}

// ScanReportSummary summarizes one scanner's result for embedding in catalog metadata.
type ScanReportSummary interface {
	GetScannerType() string
	GetIsSafe() bool
	GetMaxSeverity() string
	GetUpdatedAt() time.Time
}

// UsageMetricsData holds per-record usage counters for embedding in catalog metadata.
type UsageMetricsData interface {
	GetPullCount() uint64
	GetLookupCount() uint64
	GetProviderCount() uint32
}

type TrustStatus struct {
	Trusted  bool
	Verified bool
}

type convertOptions struct {
	signatures       []coretypes.ObjectSignature
	trustContributor string
	scanReports      []ScanReportSummary
	entryScanResults []EntryScanResult
	usageMetrics     UsageMetricsData
	trustStatus      *TrustStatus
	publicURL        string
	inlineNested     bool
}

type ConvertOption func(*convertOptions)

// WithPublicURL names the Directory's public URL: the publisher of the entry
// identifiers is its host, and an embedded artifact is linked at its export
// under it.
func WithPublicURL(publicURL string) ConvertOption {
	return func(opts *convertOptions) {
		opts.publicURL = strings.TrimRight(publicURL, "/")
	}
}

// WithInlineNested embeds the nested catalog of a record with several
// artifacts, as its ai-catalog export serves it, instead of linking it there.
func WithInlineNested() ConvertOption {
	return func(opts *convertOptions) {
		opts.inlineNested = true
	}
}

func WithSignatures(signatures []coretypes.ObjectSignature) ConvertOption {
	return func(opts *convertOptions) {
		opts.signatures = signatures
	}
}

// WithTrustContributor names the party that asserts the entry's Trust
// Manifests: this Directory, as its catalogs' host.identifier names it.
// Without it the entry carries no Trust Manifests, because each needs a
// contributor.
func WithTrustContributor(contributor string) ConvertOption {
	return func(opts *convertOptions) {
		opts.trustContributor = contributor
	}
}

// WithScanReports embeds scan report summaries as extensions[ScanResultExtensionKey] in the entry.
func WithScanReports(reports []ScanReportSummary) ConvertOption {
	return func(opts *convertOptions) {
		opts.scanReports = reports
	}
}

// WithUsageMetrics embeds usage counters as extensions[UsageMetricsExtensionKey] in the entry.
func WithUsageMetrics(metrics UsageMetricsData) ConvertOption {
	return func(opts *convertOptions) {
		opts.usageMetrics = metrics
	}
}

func WithTrustStatus(status TrustStatus) ConvertOption {
	return func(opts *convertOptions) {
		opts.trustStatus = &status
	}
}

// DeriveTrustStatus derives a record's trust status: Verified when its ownership
// claim is verified, Trusted when any signature is verified.
func DeriveTrustStatus(signatureStatuses []string, ownerClaimStatus string) TrustStatus {
	status := TrustStatus{
		Verified: strings.EqualFold(ownerClaimStatus, verificationStatusVerified),
	}

	for _, signatureStatus := range signatureStatuses {
		if strings.EqualFold(signatureStatus, verificationStatusVerified) {
			status.Trusted = true

			break
		}
	}

	return status
}

// RecordToCatalog projects an OASF record onto its AI Catalog entry
// representation, returned as a structpb.Struct. The result depends
// on how many known integration modules the record carries.
//
//   - 0 known modules → error; a catalog entry MUST point at an artifact
//     and there is nothing to project.
//   - 1 known module  → a LEAF entry whose media_type matches the module
//     (e.g. "application/a2a-agent-card+json") and whose `data` is the
//     module's structured data.
//   - 2+ known modules → a CONTAINER entry with media_type
//     "application/ai-catalog+json" whose `data` embeds a nested AI Catalog
//     with one entry per known module.
//
// The projection is deliberately pure: trust/identity metadata (e.g.
// signature-derived TrustManifests) and any publisher/host data beyond the
// URN host are layered on by the caller and intentionally not produced
// here.
func RecordToCatalog(record coretypes.Record, opts ...ConvertOption) (*CatalogEntry, error) {
	if record == nil {
		return nil, errors.New("record is nil")
	}

	// Apply options
	options := &convertOptions{}
	for _, opt := range opts {
		opt(options)
	}

	// Get common record details
	recordCid := record.GetCid()
	recordName := record.GetName()
	identifier := func(kind string) string {
		return Identifier(options.publicURL, recordRefName+recordCid, kind)
	}

	// Trust manifests from the record's verified signatures
	trustManifests := catalogTrustManifests(options.signatures, options.trustContributor, options.publicURL, recordCid)

	// Extract valid modules
	modules := knownCatalogModules(record)
	if len(modules) == 0 {
		return nil, errors.New("record has no known catalog modules")
	}

	// Single known module — leaf entry on the parent URN.
	if len(modules) == 1 {
		entry := moduleToCatalogEntry(modules[0], recordCid, options.publicURL)
		if entry == nil {
			return nil, errors.New("failed to project module to catalog entry")
		}

		injectEntryScanManifests(entry, modules[0], options.entryScanResults)

		result := &CatalogEntry{
			Identifier:     identifier(catalogModules[modules[0].GetName()].Suffix),
			DisplayName:    recordName,
			Version:        new(record.GetVersion()),
			Description:    new(record.GetDescription()),
			UpdatedAt:      new(record.GetCreatedAt()),
			Type:           entry.GetType(),
			Artifact:       entry.GetArtifact(),
			Digest:         entry.Digest,
			Tags:           append(catalogTags(record), entry.GetTags()...),
			TrustManifests: trustManifests,
			Extensions:     entry.GetExtensions(),
		}
		injectScanManifest(result, options.scanReports)
		injectUsageMetrics(result, options.usageMetrics)
		injectTrustStatus(result, options.trustStatus)

		if err := setDataDigest(result); err != nil {
			return nil, err
		}

		return result, nil
	}

	// Multiple known modules — container entry on the parent URN with nested entries for each module.
	entries := make([]*CatalogEntry, 0, len(modules))

	for _, module := range modules {
		entry := moduleToCatalogEntry(module, recordCid, options.publicURL)
		if entry == nil {
			return nil, fmt.Errorf("failed to project module %q to catalog entry", module.GetName())
		}

		injectEntryScanManifests(entry, module, options.entryScanResults)

		projection := catalogModules[module.GetName()]
		nested := &CatalogEntry{
			Identifier:  identifier(projection.Suffix),
			DisplayName: fmt.Sprintf("%s - %s", recordName, projection.Label),
			Version:     new(record.GetVersion()),
			Type:        entry.GetType(),
			Artifact:    entry.GetArtifact(),
			Digest:      entry.Digest,
			Tags:        entry.GetTags(),
			Extensions:  entry.GetExtensions(),
		}

		if err := setDataDigest(nested); err != nil {
			return nil, err
		}

		entries = append(entries, nested)
	}

	// Sort entries by identifier for deterministic output
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].GetIdentifier() < entries[j].GetIdentifier()
	})

	// Create container entry with nested catalog data
	container, err := objectToStruct(&AICatalog{
		SpecVersion: CatalogSpecVersion,
		Entries:     entries,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to convert container to proto: %w", err)
	}

	containerEntry := &CatalogEntry{
		Identifier:  identifier(""),
		DisplayName: recordName,
		Description: new(record.GetDescription()),
		Version:     new(record.GetVersion()),
		UpdatedAt:   new(record.GetCreatedAt()),
		Type:        CatalogMediaType,
		Tags:        catalogTags(record),
		Artifact: &CatalogEntry_Data{
			Data: structpb.NewStructValue(container),
		},
		TrustManifests: trustManifests,
	}
	// Under a public URL the nested catalog is linked at the record's
	// ai-catalog export, which serves it. The link has no digest: the export is
	// built when it is read.
	if options.publicURL != "" && !options.inlineNested {
		containerEntry.Artifact = &CatalogEntry_Url{Url: NestedCatalogURL(options.publicURL, recordCid)}
	}

	injectScanManifest(containerEntry, options.scanReports)
	injectUsageMetrics(containerEntry, options.usageMetrics)
	injectTrustStatus(containerEntry, options.trustStatus)

	if err := setDataDigest(containerEntry); err != nil {
		return nil, err
	}

	return containerEntry, nil
}

// moduleToCatalogEntry builds a leaf catalog entry for a single module.
//
// A catalog entry requires exactly one of `url` or `data`. A module's
// artifact is its payload, named by url under the artifact's media type and
// digest: its first url when it is only linked, else the record's export in
// the module's format under publicURL, which serves the stored bytes. A module
// of an older record without an artifact projects its module data.
func moduleToCatalogEntry(module coretypes.Module, recordCID, publicURL string) *CatalogEntry {
	proj, known := catalogModules[module.GetName()]
	if !known {
		return nil
	}

	entry := &CatalogEntry{
		Type: getModuleMediaType(module, proj),
		Tags: getAnnotationTags(module.GetAnnotations()),
	}

	artifact := module.GetArtifact()
	if !hasPayload(artifact) {
		data, ok := moduleDataArtifact(module)
		if !ok {
			return nil
		}

		entry.Artifact = data

		return entry
	}

	link := strings.TrimRight(publicURL, "/") + "/v1/agents/" + url.PathEscape(recordCID) + "/export?" + url.Values{"format": {proj.Format}}.Encode()
	if len(artifact.Data) == 0 && artifact.JSON == nil {
		link = artifact.URLs[0]
	}

	entry.Type = artifactType(artifact, proj)
	entry.Artifact = &CatalogEntry_Url{Url: link}

	if digest := artifact.Digest; digest != "" {
		entry.Digest = &digest
	}

	if artifact.Size > 0 {
		entry.Extensions = map[string]*structpb.Value{
			ArtifactExtensionKey: structpb.NewStructValue(&structpb.Struct{Fields: map[string]*structpb.Value{
				"size": structpb.NewNumberValue(float64(artifact.Size)),
			}}),
		}
	}

	return entry
}

// hasPayload reports whether an artifact embeds or links its payload.
func hasPayload(artifact *coretypes.ModuleArtifact) bool {
	return artifact != nil && (len(artifact.Data) > 0 || artifact.JSON != nil || len(artifact.URLs) > 0)
}

// catalogMediaTypes are the AI Catalog entry types an artifact's media type
// is taken as.
var catalogMediaTypes = []string{
	ProtocolA2ACardJsonMediaType, ProtocolMCPServerJsonMediaType, ProtocolMCPCardJsonMediaType,
	ProtocolAgentSkillsMdMediaType, ProtocolAgentSkillsBundleMediaType, CatalogMediaType,
}

// artifactType is the entry type of an artifact: its media type when that is
// an AI Catalog type, else the module's, where an MCP artifact is a server.json.
func artifactType(artifact *coretypes.ModuleArtifact, proj catalogModuleProjection) string {
	if slices.Contains(catalogMediaTypes, artifact.MediaType) {
		return artifact.MediaType
	}

	if proj.Format == exportfmt.FormatMCP {
		return ProtocolMCPServerJsonMediaType
	}

	return proj.MediaType
}

// moduleCatalogArtifact reports whether a module projects: by its artifact,
// or, without one, by its module data.
func moduleCatalogArtifact(module coretypes.Module) (isCatalogEntry_Artifact, bool) {
	if hasPayload(module.GetArtifact()) {
		return &CatalogEntry_Url{}, true
	}

	return moduleDataArtifact(module)
}

// moduleDataArtifact projects module data, for a module without an artifact.
// An AI Catalog module has nothing to project without one.
func moduleDataArtifact(module coretypes.Module) (isCatalogEntry_Artifact, bool) {
	document := module.GetData()
	if document == nil || module.GetName() == AICatalogModuleName {
		return nil, false
	}

	switch module.GetName() {
	case A2AModuleName:
		if card, ok := document["card_data"].(map[string]any); ok {
			document = card
		}
	case MCPModuleName:
		server, _ := document["mcp_data"].(map[string]any)
		if card, ok := mcpServerCard(server); ok {
			document = card
		}
	}

	return structArtifact(document)
}

func structArtifact(document map[string]any) (isCatalogEntry_Artifact, bool) {
	data, err := structpb.NewStruct(document)
	if err != nil {
		return nil, false
	}

	return &CatalogEntry_Data{Data: structpb.NewStructValue(data)}, true
}

// serverCardMembers are the members an MCP Server Card shares with the MCP
// Registry's server.json.
var serverCardMembers = []string{
	"name", "title", "description", "version", "websiteUrl", "icons", "repository", "remotes", "_meta",
}

// mcpServerCard returns the MCP Server Card for a server.json: the module's
// artifact, or what an older record holds under mcp_data, either directly or
// under mcp_data.server, as OASF 1.0 defines it. The card is
// the members it shares with server.json, with the card's $schema. Packages are
// left out, because a card describes how to reach the server remotely, so a
// server without remotes gets a card that names it but has nothing to connect
// to. It reports false when there is no server.json with a name, so the module
// data is projected instead of an empty card.
func mcpServerCard(server map[string]any) (map[string]any, bool) {
	if nested, ok := server["server"].(map[string]any); ok {
		server = nested
	}

	if name, _ := server["name"].(string); name == "" {
		return nil, false
	}

	card := map[string]any{"$schema": MCPServerCardSchema}

	for _, member := range serverCardMembers {
		if value, ok := server[member]; ok {
			card[member] = value
		}
	}

	return card, true
}

func getModuleMediaType(module coretypes.Module, proj catalogModuleProjection) string {
	if module.GetName() == AgentSkillsModuleName {
		return module.GetArtifactMediaType()
	}

	return proj.MediaType
}

// recordModule is a module and its position in the record's module list, the
// N of the "/modules/N" pointers that scan results target.
type recordModule struct {
	coretypes.Module

	index int
}

// knownCatalogModules returns the record's modules that have a catalog
// projection rule, sorted by name for deterministic output.
func knownCatalogModules(rd coretypes.Record) []recordModule {
	modules := rd.GetModules()
	out := make([]recordModule, 0, len(modules))

	for index, module := range modules {
		// Skip modules with no known projection rule
		if _, known := catalogModules[module.GetName()]; !known {
			continue
		}

		if _, ok := moduleCatalogArtifact(module); !ok {
			continue
		}

		out = append(out, recordModule{Module: module, index: index})
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].GetName() < out[j].GetName() })

	return out
}

// catalogTags assembles the OASF-taxonomy + annotation tag list shared by
// leaf and container entries: one tag per skill and domain
// ("oasf:v<schema>:skills:<name>" / "oasf:v<schema>:domain:<name>"),
// followed by record annotations ("key" or "key=value").
func catalogTags(rd coretypes.Record) []string {
	out := make([]string, 0)

	for _, skill := range rd.GetSkills() {
		out = append(out, SkillTag(rd.GetSchemaVersion(), skill.GetName()))
	}

	for _, domain := range rd.GetDomains() {
		out = append(out, DomainTag(rd.GetSchemaVersion(), domain.GetName()))
	}

	// Sort output before appending annotation tags
	sort.Strings(out)

	// Append annotation tags
	out = append(out, getAnnotationTags(rd.GetAnnotations())...)

	return out
}

// SkillTag formats an OASF skill as a catalog tag.
func SkillTag(schemaVersion, skillName string) string {
	return fmt.Sprintf("oasf:%s:skills:%s", schemaVersion, skillName)
}

// DomainTag formats an OASF domain as a catalog tag.
func DomainTag(schemaVersion, domainName string) string {
	return fmt.Sprintf("oasf:%s:domains:%s", schemaVersion, domainName)
}

// AnnotationTag formats a record annotation as a catalog tag.
func AnnotationTag(key, value string) string {
	if value == "" {
		return key
	}

	return fmt.Sprintf("%s=%s", key, value)
}

// TagLabel formats an OASF skill or domain name for display.
func TagLabel(name string) string {
	if name == "" {
		return ""
	}

	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}

	return formatLabel(name)
}

func AnnotationLabel(key, value string) string {
	tag := AnnotationTag(key, value)
	parts := strings.Split(tag, ":")
	last := parts[len(parts)-1]

	return strings.ReplaceAll(last, "_", " ")
}

func formatLabel(name string) string {
	parts := strings.Split(name, "_")
	for i, part := range parts {
		if part == "" {
			continue
		}

		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}

	return strings.Join(parts, " ")
}

// Identifier is the AI Catalog identifier urn:air:<publisher>:<name>:<kind>,
// without :<kind> when kind is empty. The publisher is the host of publicURL,
// or localhost without one.
func Identifier(publicURL, name, kind string) string {
	publisher := "localhost"
	if u, err := url.Parse(publicURL); err == nil && u.Hostname() != "" {
		publisher = strings.ToLower(u.Hostname())
	}

	return strings.TrimSuffix("urn:air:"+publisher+":"+name+":"+kind, ":")
}

// NestedCatalogURL is the URL of the nested catalog of a record with several
// artifacts: its ai-catalog export under publicURL.
func NestedCatalogURL(publicURL, cid string) string {
	return strings.TrimRight(publicURL, "/") + "/v1/agents/" + url.PathEscape(cid) + "/export?format=ai-catalog"
}

// CIDFromIdentifier returns the CID of the record a Directory entry
// identifier, urn:air:<publisher>:org.agntcy/ref/<cid>[:<kind>], names.
func CIDFromIdentifier(identifier string) (string, bool) {
	rest, ok := strings.CutPrefix(identifier, "urn:air:")
	if ok {
		_, rest, _ = strings.Cut(rest, ":")
		rest, ok = strings.CutPrefix(rest, recordRefName)
	}

	if cid, _, _ := strings.Cut(rest, ":"); ok && cid != "" {
		return cid, true
	}

	return "", false
}

func buildScanManifestValue(reports []ScanReportSummary) (*structpb.Value, error) {
	allSafe := true
	maxSev := securityv1.ScanSeverityNone
	reportList := make([]any, 0, len(reports))

	for _, r := range reports {
		if !r.GetIsSafe() {
			allSafe = false
		}

		if securityv1.ScanSeverityIndex(r.GetMaxSeverity()) > securityv1.ScanSeverityIndex(maxSev) {
			maxSev = r.GetMaxSeverity()
		}

		reportList = append(reportList, map[string]any{
			"scannerType": r.GetScannerType(),
			"isSafe":      r.GetIsSafe(),
			"maxSeverity": r.GetMaxSeverity(),
			"updatedAt":   r.GetUpdatedAt().UTC().Format(time.RFC3339),
		})
	}

	return structpb.NewValue(map[string]any{ //nolint:wrapcheck
		"isSafe":      allSafe,
		"maxSeverity": maxSev,
		"reports":     reportList,
	})
}

func injectScanManifest(entry *CatalogEntry, reports []ScanReportSummary) {
	if len(reports) == 0 {
		return
	}

	val, err := buildScanManifestValue(reports)
	if err != nil {
		return
	}

	if entry.Extensions == nil {
		entry.Extensions = make(map[string]*structpb.Value)
	}

	entry.Extensions[ScanResultExtensionKey] = val
}

func injectUsageMetrics(entry *CatalogEntry, metrics UsageMetricsData) {
	if metrics == nil {
		return
	}

	val, err := structpb.NewValue(map[string]any{
		"pullCount":     metrics.GetPullCount(),
		"lookupCount":   metrics.GetLookupCount(),
		"providerCount": metrics.GetProviderCount(),
	})
	if err != nil {
		return
	}

	if entry.Extensions == nil {
		entry.Extensions = make(map[string]*structpb.Value)
	}

	entry.Extensions[UsageMetricsExtensionKey] = val
}

func injectTrustStatus(entry *CatalogEntry, status *TrustStatus) {
	if status == nil {
		return
	}

	val, err := structpb.NewValue(map[string]any{
		"trusted":  status.Trusted,
		"verified": status.Verified,
	})
	if err != nil {
		return
	}

	if entry.Extensions == nil {
		entry.Extensions = make(map[string]*structpb.Value)
	}

	entry.Extensions[TrustStatusMetadataKey] = val
}

func objectToStruct(goObj proto.Message) (*structpb.Struct, error) {
	data, err := protojson.Marshal(goObj)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal Go struct to JSON: %w", err)
	}

	result := &structpb.Struct{}
	if err := result.UnmarshalJSON(data); err != nil {
		return nil, fmt.Errorf("failed to unmarshal JSON to protobuf struct: %w", err)
	}

	return result, nil
}

func getAnnotationTags(annotations map[string]string) []string {
	var annotationTags []string

	for key, value := range annotations {
		annotationTags = append(annotationTags, AnnotationTag(key, value))
	}

	sort.Strings(annotationTags)

	return annotationTags
}
