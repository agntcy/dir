// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	coretypes "github.com/agntcy/dir/api/core/types"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	ocidigest "github.com/opencontainers/go-digest"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// CatalogMediaType is the media type used for a container
	// entry carrying an embedded or nested AI Catalog.
	CatalogMediaType = "application/ai-catalog+json"

	// CatalogHostURN is the authority segment used in entry URNs
	// ("urn:air:<host>:cid:<cid>[:<suffix>]").
	CatalogHostURN = "org.agntcy"

	// CatalogSpecVersion is the AI Catalog spec version.
	CatalogSpecVersion = "1.0"

	// Protocol-specific media types supported by AI Catalog.
	ProtocolA2ACardJsonMediaType       = "application/a2a-agent-card+json"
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
		MediaType: ProtocolMCPCardJsonMediaType, Label: "MCP", Suffix: "mcp",
	},
	A2AModuleName: {
		MediaType: ProtocolA2ACardJsonMediaType, Label: "A2A", Suffix: "a2a",
	},
	AgentSkillsModuleName: {
		// Markdown vs bundle is resolved from module data in getModuleMediaType.
		MediaType: ProtocolAgentSkillsMdMediaType, Label: "Skill", Suffix: "skill",
	},
	AICatalogModuleName: {
		MediaType: CatalogMediaType, Label: "AI Catalog", Suffix: "catalog",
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
	scanReports      []ScanReportSummary
	entryScanResults []EntryScanResult
	usageMetrics     UsageMetricsData
	trustStatus      *TrustStatus
}

type ConvertOption func(*convertOptions)

func WithSignatures(signatures []coretypes.ObjectSignature) ConvertOption {
	return func(opts *convertOptions) {
		opts.signatures = signatures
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

	// Get trust manifest for the given record
	trustManifest := catalogSignatures(recordCid, options.signatures)

	// Extract valid modules
	modules := knownCatalogModules(record)
	if len(modules) == 0 {
		return nil, errors.New("record has no known catalog modules")
	}

	// Single known module — leaf entry on the parent URN.
	if len(modules) == 1 {
		entry := moduleToCatalogEntry(modules[0])
		if entry == nil {
			return nil, errors.New("failed to project module to catalog entry")
		}

		injectEntryScanManifests(entry, modules[0], options.entryScanResults)

		result := &CatalogEntry{
			Identifier:    catalogURN(recordCid, ""),
			DisplayName:   recordName,
			Version:       new(record.GetVersion()),
			Description:   new(record.GetDescription()),
			UpdatedAt:     new(record.GetCreatedAt()),
			Type:          entry.GetType(),
			Artifact:      entry.GetArtifact(),
			Tags:          append(catalogTags(record), entry.GetTags()...),
			TrustManifest: trustManifest,
		}
		injectScanManifest(result, options.scanReports)
		injectUsageMetrics(result, options.usageMetrics)
		injectTrustStatus(result, options.trustStatus)

		return result, nil
	}

	// Multiple known modules — container entry on the parent URN with nested entries for each module.
	entries := make([]*CatalogEntry, 0, len(modules))
	moduleSuffixes := make(map[string]int)

	for _, module := range modules {
		entry := moduleToCatalogEntry(module)
		if entry == nil {
			return nil, fmt.Errorf("failed to project module %q to catalog entry", module.GetName())
		}

		injectEntryScanManifests(entry, module, options.entryScanResults)

		projection := catalogModules[module.GetName()]
		suffixIndex := moduleSuffixes[projection.Suffix]
		moduleSuffixes[projection.Suffix] = suffixIndex + 1
		suffix := fmt.Sprintf("%s-%d", projection.Suffix, suffixIndex)
		entries = append(entries, &CatalogEntry{
			Identifier:  catalogURN(recordCid, suffix),
			DisplayName: fmt.Sprintf("%s - %s", recordName, projection.Label),
			Type:        entry.GetType(),
			Artifact:    entry.GetArtifact(),
			Tags:        entry.GetTags(),
		})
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
		Identifier:  catalogURN(recordCid, ""),
		DisplayName: recordName,
		Description: new(record.GetDescription()),
		Version:     new(record.GetVersion()),
		UpdatedAt:   new(record.GetCreatedAt()),
		Type:        CatalogMediaType,
		Tags:        catalogTags(record),
		Artifact: &CatalogEntry_Data{
			Data: structpb.NewStructValue(container),
		},
		TrustManifest: trustManifest,
	}
	injectScanManifest(containerEntry, options.scanReports)
	injectUsageMetrics(containerEntry, options.usageMetrics)
	injectTrustStatus(containerEntry, options.trustStatus)

	return containerEntry, nil
}

// moduleToCatalogEntry builds a leaf catalog entry for a single module.
//
// A catalog entry requires exactly one of `url` or `data`. Integration modules
// carry their structured data inline. An AI Catalog module carries the catalog
// document on the OASF artifact, and embedded json or data becomes the entry
// data. artifact.urls is a mirror of that document and is not projected.
func moduleToCatalogEntry(module coretypes.Module) *CatalogEntry {
	proj, known := catalogModules[module.GetName()]
	if !known {
		return nil
	}

	artifact, ok := moduleCatalogArtifact(module)
	if !ok {
		return nil
	}

	return &CatalogEntry{
		Type:     getModuleMediaType(module, proj),
		Artifact: artifact,
		Tags:     getAnnotationTags(module.GetAnnotations()),
	}
}

// moduleCatalogArtifact returns the entry payload. An AI Catalog document is
// the embedded module artifact: json, or data when json is absent. A descriptor
// that only has urls does not project, because the schema requires the
// document itself. An A2A entry is the Agent Card the module holds under
// card_data, and an MCP entry is the Server Card made from the server.json it
// holds under mcp_data. Other modules keep projecting module data.
func moduleCatalogArtifact(module coretypes.Module) (isCatalogEntry_Artifact, bool) {
	if module.GetName() != AICatalogModuleName {
		document := module.GetData()

		switch module.GetName() {
		case A2AModuleName:
			if card, ok := document["card_data"].(map[string]any); ok {
				document = card
			}
		case MCPModuleName:
			if card, ok := mcpServerCard(document); ok {
				document = card
			}
		}

		data, err := structpb.NewStruct(document)
		if err != nil {
			return nil, false
		}

		return &CatalogEntry_Data{Data: structpb.NewStructValue(data)}, true
	}

	artifact := module.GetArtifact()
	if artifact == nil {
		return nil, false
	}

	if artifact.JSON != nil {
		data, err := structpb.NewStruct(artifact.JSON)
		if err != nil {
			return nil, false
		}

		return &CatalogEntry_Data{Data: structpb.NewStructValue(data)}, true
	}

	if len(artifact.Data) > 0 {
		var document map[string]any
		if err := json.Unmarshal(artifact.Data, &document); err != nil {
			return nil, false
		}

		data, err := structpb.NewStruct(document)
		if err != nil {
			return nil, false
		}

		return &CatalogEntry_Data{Data: structpb.NewStructValue(data)}, true
	}

	return nil, false
}

// serverCardMembers are the members an MCP Server Card shares with the MCP
// Registry's server.json.
var serverCardMembers = []string{
	"name", "title", "description", "version", "websiteUrl", "icons", "repository", "remotes", "_meta",
}

// mcpServerCard returns the MCP Server Card for the server.json an
// integration/mcp module holds: under mcp_data.server, as OASF defines it, or
// directly under mcp_data, as the records in the public catalog do. The card is
// the members it shares with server.json, with the card's $schema. Packages are
// left out, because a card describes how to reach the server remotely, so a
// server without remotes gets a card that names it but has nothing to connect
// to. It reports false when there is no server.json with a name, so the module
// data is projected instead of an empty card.
func mcpServerCard(module map[string]any) (map[string]any, bool) {
	server, _ := module["mcp_data"].(map[string]any)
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

		// An AI Catalog module is projectable from its artifact. Other modules
		// are projectable from their structured data.
		if module.GetName() == AICatalogModuleName {
			if _, ok := moduleCatalogArtifact(module); !ok {
				continue
			}
		} else if module.GetData() == nil {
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

// catalogURN builds "urn:air:<host>:cid:<cid>" with an optional ":<suffix>"
// used to disambiguate nested entries inside a container.
func catalogURN(cid, suffix string) string {
	base := fmt.Sprintf("urn:air:%s:cid:%s", CatalogHostURN, cid)
	if suffix == "" {
		return base
	}

	return base + ":" + suffix
}

func GetCatalogUrnFor(values ...string) string {
	return fmt.Sprintf("urn:air:%s:%s", CatalogHostURN, strings.Join(values, ":"))
}

func catalogSignatures(cid string, signatures []coretypes.ObjectSignature) *TrustManifest {
	var (
		provenanceLinks []*ProvenanceLink
		attestations    []*Attestation
	)

	for _, sig := range signatures {
		if len(sig.GetSignature()) == 0 {
			continue
		}

		signatureBytes, err := base64.StdEncoding.DecodeString(sig.GetSignature())
		if err != nil {
			signatureBytes = []byte(sig.GetSignature())
		}

		sigDigest := ocidigest.FromBytes(signatureBytes).String()
		signer := fmt.Sprintf("urn:air:%s:signer:%s", CatalogHostURN, getSignatureIdentifier(sig))

		mediaType := sig.GetContentType()
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}

		provenanceLinks = append(provenanceLinks, &ProvenanceLink{
			Relation:     "derivedFrom",
			SourceId:     signer,
			SignatureRef: &sigDigest,
		})

		attestations = append(attestations, &Attestation{
			Type:        "publisher-identity",
			Uri:         fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(signatureBytes)),
			Digest:      &sigDigest,
			Size:        new(uint64(len(signatureBytes))),
			Description: new(fmt.Sprintf("Verified signature by %s", signer)),
		})
	}

	if len(attestations) == 0 {
		return nil
	}

	return &TrustManifest{
		Identity:     catalogURN(cid, ""),
		IdentityType: new("did"),
		Attestations: attestations,
		Provenance:   provenanceLinks,
	}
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

func getSignatureIdentifier(sig coretypes.ObjectSignature) string {
	switch sig.GetSignerType() {
	case "key":
		return fmt.Sprintf("key:%s:%s", sig.GetSignerAlgorithm(), sig.GetSignerPublicKey())
	case "oidc":
		signer := trimPrefixes(sig.GetSignerIssuer(), "https://", "http://")
		subject := trimPrefixes(sig.GetSignerSubject(), "https://", "http://")

		return fmt.Sprintf("oidc:%s:%s:%s", sig.GetSignerCertificateIssuer(), signer, subject)
	default:
		return ""
	}
}

func trimPrefixes(s string, prefixes ...string) string {
	for _, prefix := range prefixes {
		s = strings.TrimPrefix(s, prefix)
	}

	return s
}
