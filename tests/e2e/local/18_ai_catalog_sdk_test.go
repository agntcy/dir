// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package local

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Agent-Card/ai-catalog-go/catalog"
	"github.com/Agent-Card/ai-catalog-go/validate"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/agntcy/dir/tests/e2e/shared/testdata"
	"github.com/agntcy/dir/tests/e2e/shared/utils"
	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"
	"google.golang.org/protobuf/encoding/protojson"
)

const catalogSDKSpecVersion = "1.0"

var _ = ginkgo.Describe("AI Catalog Go SDK conformance", func() {
	ginkgo.BeforeEach(func() {
		utils.ResetCLIState()
	})

	var (
		tempDir      string
		recordCID    string
		skillCID     string
		directoryCID string
	)

	ginkgo.Context("HTTP Catalog endpoints", ginkgo.Ordered, ginkgo.Serial, func() {
		ginkgo.BeforeAll(func() {
			utils.ResetCLIState()

			if testEnv.Config.GatewayAddress == "" {
				ginkgo.Skip("HTTP gateway address not configured for this environment")
			}

			var err error

			tempDir, err = os.MkdirTemp("", "ai-catalog-sdk-e2e-*")
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			recordCID = pushCatalogFixture(filepath.Join(tempDir, "ai-catalog-projection-record.json"), testdata.AICatalogProjectionRecordJSON)
			skillCID = pushCatalogFixture(filepath.Join(tempDir, "skill-record.json"), testdata.CatalogSkillRecordJSON)

			directoryCID = pushCatalogFixture(filepath.Join(tempDir, "directory-record.json"), testdata.DirectoryRecordJSON)
		})

		ginkgo.AfterAll(func() {
			for _, cid := range []string{recordCID, skillCID, directoryCID} {
				if cid != "" {
					_ = testEnv.CLI.Delete(cid).ShouldSucceed()
				}
			}

			if tempDir != "" {
				_ = os.RemoveAll(tempDir)
			}
		})

		ginkgo.It("loads the well-known document as nested catalogs", func(ctx ginkgo.SpecContext) {
			endpoint := strings.TrimRight(testEnv.Config.GatewayAddress, "/") + catalog.WellKnownPath
			status, headers, body := getCatalogHTTP(ctx, http.MethodGet, endpoint, nil)

			gomega.Expect(status).To(gomega.Equal(http.StatusOK))
			gomega.Expect(headers.Get("Content-Type")).To(gomega.Equal(catalogv1.CatalogMediaType))

			var wire catalogv1.AICatalog
			gomega.Expect(protojson.Unmarshal(body, &wire)).To(gomega.Succeed())
			gomega.Expect(wire.GetSpecVersion()).To(gomega.Equal(catalogSDKSpecVersion))
			gomega.Expect(wire.GetHost()).NotTo(gomega.BeNil())
			gomega.Expect(wire.GetHost().GetDisplayName()).NotTo(gomega.BeEmpty())
			gomega.Expect(wire.GetHost().GetIdentifier()).NotTo(gomega.BeEmpty())
			gomega.Expect(wire.GetEntries()).To(gomega.HaveLen(4))

			expectedFilters := map[string]string{
				"A2A Agents":   catalog.MediaTypeA2AAgentCard,
				"MCP Servers":  catalogv1.ProtocolMCPServerJsonMediaType + "," + catalog.MediaTypeMCPServerCard,
				"Agent Skills": catalog.MediaTypeAgentSkillsMarkdown + "," + catalog.MediaTypeAgentSkillsGzip,
				"AI Catalogs":  catalog.MediaTypeCatalog,
			}
			seen := make(map[string]struct{}, len(wire.GetEntries()))

			for _, entry := range wire.GetEntries() {
				mediaType, ok := expectedFilters[entry.GetDisplayName()]
				gomega.Expect(ok).To(gomega.BeTrue(), "unexpected nested catalog %q", entry.GetDisplayName())
				_, duplicate := seen[entry.GetDisplayName()]
				gomega.Expect(duplicate).To(gomega.BeFalse(), "duplicate nested catalog %q", entry.GetDisplayName())
				seen[entry.GetDisplayName()] = struct{}{}
				gomega.Expect(entry.GetType()).To(gomega.Equal(catalog.MediaTypeCatalog))
				gomega.Expect(entry.GetIdentifier()).To(gomega.HavePrefix("urn:air:"))

				nestedURL, err := url.Parse(entry.GetUrl())
				gomega.Expect(err).NotTo(gomega.HaveOccurred())
				gomega.Expect(nestedURL.Path).To(gomega.Equal("/v1/catalog"))
				gomega.Expect(nestedURL.Query().Get("filter")).To(gomega.Equal("type=" + mediaType))
			}

			gomega.Expect(seen).To(gomega.Equal(map[string]struct{}{
				"A2A Agents":   {},
				"MCP Servers":  {},
				"Agent Skills": {},
				"AI Catalogs":  {},
			}))

			doc, err := parseCatalogDocument(body)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(doc.SpecVersion).To(gomega.Equal(catalogSDKSpecVersion))
			gomega.Expect(doc.GetByType(catalog.MediaTypeCatalog)).To(gomega.HaveLen(4))
			gomega.Expect(json.Valid(body)).To(gomega.BeTrue())

			result := validate.Validate(doc)
			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)

			nested := wire.GetEntries()[0]
			nestedURL, err := url.Parse(nested.GetUrl())
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			nestedEndpoint := catalogEndpoint(nestedURL.Path)
			if nestedURL.RawQuery != "" {
				nestedEndpoint += "?" + nestedURL.RawQuery
			}

			nestedStatus, _, nestedBody := getCatalogHTTP(ctx, http.MethodGet, nestedEndpoint, nil)
			gomega.Expect(nestedStatus).To(gomega.Equal(http.StatusOK))

			nestedDoc, err := parseCatalogDocument(nestedBody)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			nestedResult := validate.Validate(nestedDoc)
			gomega.Expect(nestedResult.IsValid).To(gomega.BeTrue(), "nested catalog validation errors: %+v", nestedResult.Errors)
		})

		ginkgo.It("validates MCP and A2A projections with the SDK", func(ctx ginkgo.SpecContext) {
			var response catalogv1.ListAgentsResponse

			var responseBody []byte

			gomega.Eventually(func(g gomega.Gomega) {
				status, _, body := getCatalogHTTP(ctx, http.MethodGet, catalogEndpoint("/v1/agents"), nil)
				g.Expect(status).To(gomega.Equal(http.StatusOK))
				g.Expect(protojson.Unmarshal(body, &response)).To(gomega.Succeed())
				g.Expect(findCatalogEntry(response.GetResults(), recordCID)).NotTo(gomega.BeNil())

				responseBody = body
			}).WithContext(ctx).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(gomega.Succeed())

			wireEntry := findCatalogEntry(response.GetResults(), recordCID)
			gomega.Expect(wireEntry.GetType()).To(gomega.Equal(catalog.MediaTypeCatalog))
			gomega.Expect(wireEntry.GetTags()).NotTo(gomega.BeEmpty())
			// Under the gateway's public URL the nested catalog is linked at the
			// record's ai-catalog export.
			gomega.Expect(wireEntry.GetUrl()).To(gomega.HaveSuffix("/v1/agents/" + url.PathEscape(recordCID) + "/export?format=ai-catalog"))

			entry, err := parseCatalogEntryFromListResponse(responseBody, recordCID)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			doc := &catalog.AICatalog{
				SpecVersion: catalogSDKSpecVersion,
				Entries:     []catalog.CatalogEntry{entry},
			}
			result := validate.Validate(doc)
			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)
			gomega.Expect(doc.GetByType(catalog.MediaTypeCatalog)).To(gomega.HaveLen(1))
			gomega.Expect(entry.Type).To(gomega.Equal(catalog.MediaTypeCatalog))
			gomega.Expect(doc.Search("ai_catalog_sdk_projection_record")).To(gomega.HaveLen(1))

			nestedStatus, _, nestedBody := getCatalogHTTP(ctx, http.MethodGet,
				catalogEndpoint("/v1/agents/"+url.PathEscape(recordCID)+"/export?format=ai-catalog"), nil)
			gomega.Expect(nestedStatus).To(gomega.Equal(http.StatusOK))

			nested, err := catalog.Parse(nestedBody)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())
			gomega.Expect(nested.Entries).To(gomega.HaveLen(2))
			gomega.Expect(nested.GetByType(catalog.MediaTypeA2AAgentCard)).To(gomega.HaveLen(1))
			gomega.Expect(nested.GetByType(catalog.MediaTypeMCPServerCard)).To(gomega.HaveLen(1))
		})

		ginkgo.It("validates the Agent Skill projection with the SDK", func(ctx ginkgo.SpecContext) {
			query := url.Values{"filter": {"displayName=code-review"}}.Encode()

			var response catalogv1.ListAgentsResponse

			var responseBody []byte

			gomega.Eventually(func(g gomega.Gomega) {
				status, _, body := getCatalogHTTP(ctx, http.MethodGet, catalogEndpoint("/v1/agents?"+query), nil)
				g.Expect(status).To(gomega.Equal(http.StatusOK))
				g.Expect(protojson.Unmarshal(body, &response)).To(gomega.Succeed())
				g.Expect(findCatalogEntry(response.GetResults(), skillCID)).NotTo(gomega.BeNil())

				responseBody = body
			}).WithContext(ctx).WithTimeout(30 * time.Second).WithPolling(time.Second).Should(gomega.Succeed())

			wireEntry := findCatalogEntry(response.GetResults(), skillCID)
			gomega.Expect(wireEntry.GetType()).To(gomega.Equal(catalog.MediaTypeAgentSkillsMarkdown))
			// The skill's artifact is linked at the record's export, under its digest.
			gomega.Expect(wireEntry.GetUrl()).To(gomega.HaveSuffix("/v1/agents/" + url.PathEscape(skillCID) + "/export?format=agent-skill"))
			gomega.Expect(wireEntry.GetDigest()).To(gomega.HavePrefix("sha256:"))

			entry, err := parseCatalogEntryFromListResponse(responseBody, skillCID)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			doc := &catalog.AICatalog{
				SpecVersion: catalogSDKSpecVersion,
				Entries:     []catalog.CatalogEntry{entry},
			}
			result := validate.Validate(doc)
			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)

			gomega.Expect(doc.GetByType(catalog.MediaTypeAgentSkillsMarkdown)).To(gomega.HaveLen(1))
		})

		ginkgo.It("returns the same SDK-compatible entry from the detail endpoint", func(ctx ginkgo.SpecContext) {
			endpoint := catalogEndpoint("/v1/agents/" + url.PathEscape(recordCID))
			status, _, body := getCatalogHTTP(ctx, http.MethodGet, endpoint, nil)
			gomega.Expect(status).To(gomega.Equal(http.StatusOK))

			var wireEntry catalogv1.CatalogEntry
			gomega.Expect(protojson.Unmarshal(body, &wireEntry)).To(gomega.Succeed())
			gomega.Expect(wireEntry.GetIdentifier()).To(gomega.ContainSubstring(recordCID))

			entry, err := parseCatalogEntry(body)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			result := validate.Validate(&catalog.AICatalog{
				SpecVersion: catalogSDKSpecVersion,
				Entries:     []catalog.CatalogEntry{entry},
			})

			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)
		})

		ginkgo.It("exposes identity and signature metadata for SDK trust analysis", func(ctx ginkgo.SpecContext) {
			if _, err := exec.LookPath("cosign"); err != nil {
				ginkgo.Skip("cosign is not installed — install cosign to enable signature E2E tests")
			}

			paths := setupSignTestPaths()
			defer os.RemoveAll(paths.tempDir)

			previousPassword, hadPassword := os.LookupEnv("COSIGN_PASSWORD")

			gomega.Expect(os.Setenv("COSIGN_PASSWORD", "testpassword")).To(gomega.Succeed())

			defer func() {
				if hadPassword {
					_ = os.Setenv("COSIGN_PASSWORD", previousPassword)
				} else {
					_ = os.Unsetenv("COSIGN_PASSWORD")
				}
			}()

			utils.GenerateCosignKeyPair(paths.tempDir, "testpassword")
			testEnv.CLI.Sign(recordCID, paths.privateKey).ShouldSucceed()

			var response catalogv1.ListAgentsResponse

			var responseBody []byte

			gomega.Eventually(func(g gomega.Gomega) {
				status, _, body := getCatalogHTTP(ctx, http.MethodGet, catalogEndpoint("/v1/agents"), nil)
				g.Expect(status).To(gomega.Equal(http.StatusOK))
				g.Expect(protojson.Unmarshal(body, &response)).To(gomega.Succeed())
				entry := findCatalogEntry(response.GetResults(), recordCID)

				responseBody = body

				g.Expect(entry).NotTo(gomega.BeNil())
				// A record with several artifacts links its nested catalog, which is
				// generated when it is served: the entry has a url and no digest.
				g.Expect(entry.GetUrl()).NotTo(gomega.BeEmpty())
				g.Expect(entry.GetDigest()).To(gomega.BeEmpty())
				g.Expect(entry.GetTrustManifests()).To(gomega.HaveLen(1))
				manifest := entry.GetTrustManifests()[0]
				// The Directory asserts the manifest under its catalogs' host.identifier,
				// and names the record's key signer, as a did:key, in its extensions.
				wellKnownStatus, _, wellKnownBody := getCatalogHTTP(ctx, http.MethodGet, catalogEndpoint("/.well-known/ai-catalog.json"), nil)
				g.Expect(wellKnownStatus).To(gomega.Equal(http.StatusOK))

				var wellKnown catalogv1.AICatalog
				g.Expect(protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(wellKnownBody, &wellKnown)).To(gomega.Succeed())
				g.Expect(manifest.GetContributor()).To(gomega.Equal(wellKnown.GetHost().GetIdentifier()))
				signer := manifest.GetExtensions()[catalogv1.SignerExtensionKey].GetStructValue().AsMap()
				g.Expect(signer["identity"]).To(gomega.HavePrefix("did:key:z"))
				g.Expect(manifest.GetSignature()).To(gomega.BeNil())
				g.Expect(manifest.GetAttestations()).To(gomega.HaveLen(1))
				attestation := manifest.GetAttestations()[0]
				g.Expect(attestation.GetType()).To(gomega.Equal("record-signature"))
				g.Expect(attestation.GetUri()).To(gomega.HaveSuffix("/v1/agents/" + recordCID + "/signatures/" + attestation.GetDigest()))
				g.Expect(attestation.GetDigest()).To(gomega.MatchRegexp(`^sha256:[0-9a-f]{64}$`))
				g.Expect(attestation.GetSize()).To(gomega.BeNumerically(">", 0))
				g.Expect(attestation.GetDescription()).NotTo(gomega.BeEmpty())
			}).WithContext(ctx).WithTimeout(45 * time.Second).WithPolling(2 * time.Second).Should(gomega.Succeed())

			wireEntry := findCatalogEntry(response.GetResults(), recordCID)
			entry, err := parseCatalogEntryFromListResponse(responseBody, recordCID)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			doc := &catalog.AICatalog{
				SpecVersion: catalogSDKSpecVersion,
				Entries:     []catalog.CatalogEntry{entry},
			}
			result := validate.Validate(doc)
			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)
			gomega.Expect(entry.TrustManifests).NotTo(gomega.BeEmpty())
			gomega.Expect(entry.TrustManifests[0].Contributor).To(gomega.Equal(wireEntry.GetTrustManifests()[0].GetContributor()))
		})

		ginkgo.It("parses natural-language search results with the SDK", func(ctx ginkgo.SpecContext) {
			if !extractorManifestExists() {
				ginkgo.Skip("OASF extractor not provisioned — run `dirctl init` to enable natural-language search tests")
			}

			requestBody, err := json.Marshal(map[string]any{
				"query":    "I need a MCP server to connect to a agntcy directory",
				"pageSize": 20,
			})
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			var response catalogv1.SearchAgentsResponse

			var responseBody []byte

			gomega.Eventually(func(g gomega.Gomega) {
				status, _, body := getCatalogHTTP(ctx, http.MethodPost, catalogEndpoint("/v1/search"), requestBody)
				g.Expect(status).To(gomega.Equal(http.StatusOK))
				g.Expect(protojson.Unmarshal(body, &response)).To(gomega.Succeed())
				g.Expect(findCatalogEntry(response.GetResults(), directoryCID)).NotTo(gomega.BeNil())

				responseBody = body
			}).WithContext(ctx).WithTimeout(45 * time.Second).WithPolling(2 * time.Second).Should(gomega.Succeed())

			entries, err := parseCatalogEntriesFromListResponse(responseBody)
			gomega.Expect(err).NotTo(gomega.HaveOccurred())

			doc := &catalog.AICatalog{
				SpecVersion: catalogSDKSpecVersion,
				Entries:     entries,
			}

			result := validate.Validate(doc)
			gomega.Expect(result.IsValid).To(gomega.BeTrue(), "SDK validation errors: %+v", result.Errors)

			directoryEntry := findCatalogEntry(response.GetResults(), directoryCID)
			adaptedEntry, found := doc.GetByID(directoryEntry.GetIdentifier())

			gomega.Expect(found).To(gomega.BeTrue())
			gomega.Expect(adaptedEntry).NotTo(gomega.BeNil())

			gomega.Expect(doc.Search("directory")).NotTo(gomega.BeEmpty())
		})
	})
})

func pushCatalogFixture(path string, data []byte) string {
	gomega.Expect(os.WriteFile(path, data, 0o600)).To(gomega.Succeed())
	cid := testEnv.CLI.Push(path).WithArgs("--output", "raw").ShouldSucceed()
	gomega.Expect(cid).NotTo(gomega.BeEmpty())

	return cid
}

func catalogEndpoint(path string) string {
	return strings.TrimRight(testEnv.Config.GatewayAddress, "/") + path
}

func getCatalogHTTP(ctx context.Context, method, endpoint string, body []byte) (int, http.Header, []byte) {
	var reader io.Reader

	if body != nil {
		reader = strings.NewReader(string(body))
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := http.DefaultClient.Do(req)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	defer func() { _ = resp.Body.Close() }()

	responseBody, err := io.ReadAll(resp.Body)
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	return resp.StatusCode, resp.Header, responseBody
}

func findCatalogEntry(entries []*catalogv1.CatalogEntry, cid string) *catalogv1.CatalogEntry {
	for _, entry := range entries {
		if strings.Contains(entry.GetIdentifier(), cid) {
			return entry
		}
	}

	return nil
}

func extractorManifestExists() bool {
	home, err := os.UserHomeDir()
	gomega.Expect(err).NotTo(gomega.HaveOccurred())

	_, err = os.Stat(filepath.Join(home, ".agntcy", "oasf-sdk", "extractor", "manifest.json"))

	return err == nil
}

func parseCatalogDocument(raw []byte) (*catalog.AICatalog, error) {
	normalized, err := normalizeCatalogWireJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("normalize catalog document: %w", err)
	}

	doc, err := catalog.Parse(normalized)
	if err != nil {
		return nil, fmt.Errorf("parse catalog document: %w", err)
	}

	return doc, nil
}

func parseCatalogEntry(raw []byte) (catalog.CatalogEntry, error) {
	normalized, err := normalizeCatalogWireJSON(raw)
	if err != nil {
		return catalog.CatalogEntry{}, fmt.Errorf("normalize catalog entry: %w", err)
	}

	var entry catalog.CatalogEntry
	if err := json.Unmarshal(normalized, &entry); err != nil {
		return catalog.CatalogEntry{}, fmt.Errorf("parse catalog entry: %w", err)
	}

	if entry.Identifier == "" {
		return catalog.CatalogEntry{}, fmt.Errorf("catalog entry has no identifier")
	}

	// A nested catalog the entry links instead of embedding is read from its url.
	if entry.Type == catalog.MediaTypeCatalog && len(entry.Data) > 0 {
		if _, err := catalog.Parse(entry.Data); err != nil {
			return catalog.CatalogEntry{}, fmt.Errorf("parse nested catalog %q: %w", entry.Identifier, err)
		}
	}

	return entry, nil
}

func normalizeCatalogWireJSON(raw []byte) ([]byte, error) {
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, fmt.Errorf("decode wire JSON: %w", err)
	}

	if err := normalizeCatalogObjectJSON(value); err != nil {
		return nil, err
	}

	normalized, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode normalized wire JSON: %w", err)
	}

	return normalized, nil
}

// normalizeCatalogObjectJSON walks a catalog document or a single entry and
// rewrites protojson 64-bit integers (JSON strings) so encoding/json can
// unmarshal them into the SDK's numeric fields.
func normalizeCatalogObjectJSON(value map[string]any) error {
	if err := normalizeTrustManifestList(value["trustManifests"]); err != nil {
		return err
	}

	if nested, ok := value["data"].(map[string]any); ok {
		if err := normalizeCatalogObjectJSON(nested); err != nil {
			return err
		}
	}

	entries, ok := value["entries"].([]any)
	if !ok {
		return nil
	}

	for _, item := range entries {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}

		if err := normalizeCatalogObjectJSON(entry); err != nil {
			return err
		}
	}

	return nil
}

func normalizeTrustManifestList(manifests any) error {
	items, ok := manifests.([]any)
	if !ok {
		return nil
	}

	for _, manifest := range items {
		if err := normalizeTrustManifestJSON(manifest); err != nil {
			return err
		}
	}

	return nil
}

func normalizeTrustManifestJSON(manifest any) error {
	value, ok := manifest.(map[string]any)
	if !ok {
		return nil
	}

	attestations, ok := value["attestations"].([]any)
	if !ok {
		return nil
	}

	for _, item := range attestations {
		if err := normalizeAttestationJSON(item); err != nil {
			return err
		}
	}

	return nil
}

func normalizeAttestationJSON(value any) error {
	attestation, ok := value.(map[string]any)
	if !ok {
		return nil
	}

	size, ok := attestation["size"].(string)
	if !ok {
		return nil
	}

	parsed, err := strconv.ParseUint(size, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid attestation size %q: %w", size, err)
	}

	attestation["size"] = parsed

	return nil
}

func parseCatalogEntriesFromListResponse(body []byte) ([]catalog.CatalogEntry, error) {
	var response struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, fmt.Errorf("parse catalog list response: %w", err)
	}

	entries := make([]catalog.CatalogEntry, 0, len(response.Results))
	for _, rawEntry := range response.Results {
		entry, err := parseCatalogEntry(rawEntry)
		if err != nil {
			return nil, err
		}

		entries = append(entries, entry)
	}

	return entries, nil
}

func parseCatalogEntryFromListResponse(body []byte, cid string) (catalog.CatalogEntry, error) {
	entries, err := parseCatalogEntriesFromListResponse(body)
	if err != nil {
		return catalog.CatalogEntry{}, err
	}

	for _, entry := range entries {
		if strings.Contains(entry.Identifier, cid) {
			return entry, nil
		}
	}

	return catalog.CatalogEntry{}, fmt.Errorf("catalog entry containing %q not found", cid)
}

// Directory serves AI Catalog documents with protojson, so the SDK must read
// that output as is: trustManifests with a contributor, and the attestation
// size as a JSON number (protojson writes 64-bit integers as strings).
func TestParseCatalogDocument_ProtoJSONTrustManifests(t *testing.T) {
	t.Parallel()

	const contributor = "did:key:z6MkhaXgBZDvotDkL5257faiztiGiC2QtKLGpbnnEGta2doK"

	wire := &catalogv1.AICatalog{
		SpecVersion: catalogSDKSpecVersion,
		Host: &catalogv1.HostInfo{
			DisplayName: "AGNTCY Directory",
			Identifier:  new("http://localhost:19892"),
		},
		Entries: []*catalogv1.CatalogEntry{{
			Identifier:  "urn:air:org.agntcy:cid:abc",
			DisplayName: "signed",
			Type:        "application/a2a-agent-card+json",
			Artifact:    &catalogv1.CatalogEntry_Url{Url: "https://example.com/agent-card.json"},
			TrustManifests: []*catalogv1.TrustManifest{{
				Contributor: contributor,
				Attestations: []*catalogv1.Attestation{{
					Type:   "record-signature",
					Uri:    "data:application/octet-stream;base64,YQ==",
					Digest: new("sha256:" + strings.Repeat("a", 64)),
					Size:   new(uint32(1)),
				}},
			}},
		}},
	}

	raw, err := protojson.Marshal(wire)
	if err != nil {
		t.Fatalf("protojson.Marshal: %v", err)
	}

	doc, err := catalog.Parse(raw)
	if err != nil {
		t.Fatalf("SDK could not parse Directory's protojson output: %v\n%s", err, raw)
	}

	result := validate.Validate(doc)
	if !result.IsValid {
		t.Fatalf("catalog invalid: %+v", result.Errors)
	}

	if len(doc.Entries) != 1 || len(doc.Entries[0].TrustManifests) != 1 {
		t.Fatalf("trust manifest was not parsed: %+v", doc.Entries)
	}

	manifest := doc.Entries[0].TrustManifests[0]
	if manifest.Contributor != contributor {
		t.Fatalf("contributor = %q", manifest.Contributor)
	}

	if len(manifest.Attestations) != 1 || manifest.Attestations[0].Size == nil || *manifest.Attestations[0].Size != 1 {
		t.Fatalf("attestation size = %+v", manifest.Attestations)
	}
}
