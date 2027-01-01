// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	"github.com/agntcy/dir-importer/transformer"
	"github.com/agntcy/oasf-sdk/pkg/validator"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

// newTestOptions builds an isolated options struct and flag set, then parses the
// given command-line args. It registers the flags that loadConfig consults
// (mirroring the subset of import.go's init relevant to config loading) so each
// test runs against a fresh, isolated flag set rather than the global command.
func newTestOptions(t *testing.T, args ...string) (*options, *pflag.FlagSet) {
	t.Helper()

	o := &options{}
	flags := pflag.NewFlagSet("import", pflag.ContinueOnError)
	addImportFlags(flags, o)

	require.NoError(t, flags.Parse(args))

	// Release any extractor the test resolved.
	t.Cleanup(o.closeExtractor)

	return o, flags
}

// TestMain points HOME and XDG_CONFIG_HOME at an empty temp directory for the
// whole package, so no test reads or writes the developer's ~/.agntcy,
// ~/.config/dir or model assets (config loading and the extractor both resolve
// paths from them). Tests that need a home of their own use isolateHome.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "dirctl-import-test-home-")
	if err != nil {
		panic(err)
	}

	for key, value := range map[string]string{
		"HOME":            home,
		"USERPROFILE":     home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
	} {
		if err := os.Setenv(key, value); err != nil {
			panic(err)
		}
	}

	code := m.Run()

	_ = os.RemoveAll(home)

	os.Exit(code)
}

// isolateHome gives one (non-parallel) test a home of its own.
func isolateHome(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "import.config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600)) //nolint:gosec // G703: path is inside t.TempDir().

	return path
}

func TestTypeAndURLFromFlagsWithoutFile(t *testing.T) {
	o, flags := newTestOptions(t, "--type", "mcp-registry", "--url", "https://registry.example.com/v0.1")

	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, "mcp-registry", string(o.Type))
	assert.Equal(t, "https://registry.example.com/v0.1", o.RegistryURL)
	require.NoError(t, o.Validate())
}

func TestLoadConfigDefaultsWithoutFile(t *testing.T) {
	o, flags := newTestOptions(t)

	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Extractor, "default mode is auto")
	assert.Nil(t, o.Enricher.LLM)
	assert.True(t, o.needsAutoProvision || o.Enricher.Extractor.Extractor != nil)
}

func TestLoadConfigFromFile(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
filters:
  search: analytics
limit: 100
enricher:
  llm:
    requests_per_minute: 7
    tool_host:
      model: azure:gpt-4o
      max_steps: 12
      mcp_servers:
        dir-mcp-server:
          command: dir-mcp
          env:
            OASF_API_VALIDATION_SCHEMA_URL: https://schema.oasf.outshift.com
`)

	o, flags := newTestOptions(t, "--config", path)
	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, "mcp-registry", string(o.Type))
	assert.Equal(t, "https://registry.example.com/v0.1", o.RegistryURL)
	assert.Equal(t, map[string]string{"search": "analytics"}, o.Filters)
	assert.Equal(t, 100, o.Limit)
	require.NotNil(t, o.Enricher.LLM)
	assert.Equal(t, 7, o.Enricher.LLM.RequestsPerMinute)
	assert.Equal(t, 12, o.Enricher.LLM.ToolHost.MaxSteps)
}

// TestSignIsFlagOnly verifies that signing is driven by flags and that a sign:
// block in the config file does not enable signing.
func TestSignIsFlagOnly(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
sign:
  enabled: true
`)

	// Config requests signing, but no --sign flag: signing stays off.
	o, flags := newTestOptions(t, "--config", path)
	require.NoError(t, o.loadConfig(flags))
	assert.False(t, o.Sign)

	// --sign flag enables it regardless of the config file.
	o, flags = newTestOptions(t, "--config", path, "--sign")
	require.NoError(t, o.loadConfig(flags))
	assert.True(t, o.Sign)
}

// TestToolHostEnvKeysPreserveCase guards against viper lowercasing env var
// names in the enricher tool-host MCP server configuration.
func TestToolHostEnvKeysPreserveCase(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  llm:
    tool_host:
      model: azure:gpt-4o
      mcp_servers:
        dir-mcp-server:
          command: dir-mcp
          env:
            OASF_API_VALIDATION_SCHEMA_URL: https://schema.oasf.outshift.com
            DIRECTORY_CLIENT_AUTH_MODE: insecure
`)

	o, flags := newTestOptions(t, "--config", path)
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.LLM)
	server, ok := o.Enricher.LLM.ToolHost.MCPServers["dir-mcp-server"]
	require.True(t, ok)
	assert.Equal(t, "https://schema.oasf.outshift.com", server.Env["OASF_API_VALIDATION_SCHEMA_URL"])
	assert.Equal(t, "insecure", server.Env["DIRECTORY_CLIENT_AUTH_MODE"])
}

func TestFlagOverridesConfigFile(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://config.example.com/v0.1
limit: 100
`)

	o, flags := newTestOptions(t, "--config", path, "--url", "https://flag.example.com/v0.1", "--limit", "5")
	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, "https://flag.example.com/v0.1", o.RegistryURL)
	assert.Equal(t, 5, o.Limit)
}

func TestFilterFlagOverridesConfigFilters(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://config.example.com/v0.1
filters:
  search: analytics
`)

	o, flags := newTestOptions(t, "--config", path, "--filter", "search=devtools")
	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, map[string]string{"search": "devtools"}, o.Filters)
}

func TestLoadConfigExtractorEnricherRequiresProvisionedAssets(t *testing.T) {
	t.Parallel()

	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  extractor:
    asset_dir: `+filepath.Join(t.TempDir(), "missing-extractor")+`
`)

	o, flags := newTestOptions(t, "--config", path)
	err := o.loadConfig(flags)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "extractor enricher")
	assert.Contains(t, err.Error(), "dirctl init")
}

func TestLoadConfigStaticEnricher(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  static:
    skills:
      - name: natural_language_processing/text_completion
        id: 10201
    domains:
      - name: technology
        id: 1
`)

	o, flags := newTestOptions(t, "--config", path)
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Static)
	require.Len(t, o.Enricher.Static.Skills, 1)
	assert.Equal(t, "natural_language_processing/text_completion", o.Enricher.Static.Skills[0].GetName())
	assert.Equal(t, uint32(10201), o.Enricher.Static.Skills[0].GetId())
	require.Len(t, o.Enricher.Static.Domains, 1)
	assert.Equal(t, "technology", o.Enricher.Static.Domains[0].GetName())
	assert.Equal(t, uint32(1), o.Enricher.Static.Domains[0].GetId())

	require.NoError(t, o.Enricher.Validate())
}

// TestLoadConfigStaticModules loads enricher.static.modules and checks they
// reach the module list appended to each record.
func TestLoadConfigStaticModules(t *testing.T) {
	path := writeConfig(t, `
type: agent-skill
file_path: skills/release-notes
enricher:
  static:
    skills:
      - name: natural_language_processing/text_completion
        id: 10201
    modules:
      - name: external/platform
        data:
          owner: alice@example.com
          visibility: org
`)

	o, flags := newTestOptions(t, "--config", path)
	require.NoError(t, o.loadConfig(flags))

	require.Len(t, o.parsedModules, 1)
	assert.Equal(t, "external/platform", o.parsedModules[0]["name"])
	assert.Equal(t, map[string]any{"owner": "alice@example.com", "visibility": "org"}, o.parsedModules[0]["data"])
	require.True(t, o.recordOverlay().needed())
}

func TestLoadConfigStaticModulesRequireUniqueNames(t *testing.T) {
	t.Run("missing name", func(t *testing.T) {
		path := writeConfig(t, `
enricher:
  static:
    modules:
      - data:
          owner: alice@example.com
`)

		o, flags := newTestOptions(t, "--config", path)
		err := o.loadConfig(flags)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "enricher.static.modules[0]: module must have a name")
	})

	t.Run("duplicate name", func(t *testing.T) {
		path := writeConfig(t, `
enricher:
  static:
    modules:
      - name: external/platform
        data: {owner: alice}
      - name: external/platform
        data: {owner: bob}
`)

		o, flags := newTestOptions(t, "--config", path)
		err := o.loadConfig(flags)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `module "external/platform" is already given by enricher.static.modules[0]`)
	})
}

// referenceWithEnricher returns the committed reference file with the commented
// `enricher:` section reduced to the single named block (llm, static or
// extractor) and uncommented.
func referenceWithEnricher(t *testing.T, block string) string {
	t.Helper()

	raw, err := os.ReadFile("import.config.yaml")
	require.NoError(t, err)

	var (
		out      []string
		inRegion bool
		current  string
		found    bool
	)

	for line := range strings.SplitSeq(string(raw), "\n") {
		switch {
		case line == "# enricher:":
			inRegion = true

			out = append(out, "enricher:")
		case inRegion && strings.HasPrefix(line, "schema_version:"):
			inRegion = false

			out = append(out, line)
		case !inRegion:
			out = append(out, line)
		case strings.HasPrefix(line, "#   # "):
			// A description comment ends the previous block.
			current = ""
		case strings.HasPrefix(line, "#   ") && !strings.HasPrefix(line, "#    "):
			current = strings.TrimSuffix(strings.TrimPrefix(line, "#   "), ":")
			if current == block {
				found = true

				out = append(out, strings.TrimPrefix(line, "# "))
			}
		case current == block && strings.HasPrefix(line, "#    "):
			out = append(out, strings.TrimPrefix(line, "# "))
		}
	}

	require.True(t, found, "reference config has no commented %q enricher block", block)

	return strings.Join(out, "\n")
}

// TestReferenceConfigIsValid ensures the committed reference file keeps parsing,
// both as shipped (no enricher, so auto) and with the llm block uncommented.
func TestReferenceConfigIsValid(t *testing.T) {
	o, flags := newTestOptions(t, "--config", "import.config.yaml")
	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, "mcp-registry", string(o.Type))
	assert.Nil(t, o.Enricher.LLM, "the shipped reference file sets no enricher")
	assert.Nil(t, o.Enricher.Static)
	require.NotNil(t, o.Enricher.Extractor, "no enricher means --mode auto")

	o, flags = newTestOptions(t, "--config", writeConfig(t, referenceWithEnricher(t, "llm")))
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.LLM)
	assert.Equal(t, "azure:gpt-4o", o.Enricher.LLM.ToolHost.Model)

	server, ok := o.Enricher.LLM.ToolHost.MCPServers["dir-mcp-server"]
	require.True(t, ok)
	assert.Equal(t, "https://schema.oasf.outshift.com", server.Env["OASF_API_VALIDATION_SCHEMA_URL"])
}

// TestReferenceExtractorEnricherIsValid uncomments the extractor example. Its
// remote_addr selects the remote backend, which is dialed lazily.
func TestReferenceExtractorEnricherIsValid(t *testing.T) {
	o, flags := newTestOptions(t, "--config", writeConfig(t, referenceWithEnricher(t, "extractor")))
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Extractor)
	assert.Nil(t, o.Enricher.LLM)
	assert.NotNil(t, o.extractorCloser)
}

// TestReferenceStaticEnricherIsValid uncomments the static enricher example in
// the reference file and validates its taxonomy against OASF.
func TestReferenceStaticEnricherIsValid(t *testing.T) {
	o, flags := newTestOptions(t, "--config", writeConfig(t, referenceWithEnricher(t, "static")))
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Static)
	require.NoError(t, o.Enricher.Validate())

	validateStaticEnricherAgainstOASF(t, o.Enricher.Static)
}

// validateStaticEnricherAgainstOASF stamps the static skills/domains on a minimal
// record and validates it against the live OASF schema server, so renamed or
// removed taxonomy classes are caught. It runs only when OASF_SCHEMA_URL is set,
// keeping the default unit run off the network:
//
//	OASF_SCHEMA_URL=https://schema.oasf.outshift.com go test ./cmd/import/...
func validateStaticEnricherAgainstOASF(t *testing.T, static *enricherconfig.StaticConfig) {
	t.Helper()

	schemaURL := os.Getenv("OASF_SCHEMA_URL")
	if schemaURL == "" {
		t.Skip("set OASF_SCHEMA_URL to validate the static enricher taxonomy against OASF")
	}

	require.NotEmpty(t, static.Skills)
	require.NotEmpty(t, static.Domains)

	skills := make([]any, 0, len(static.Skills))
	for _, s := range static.Skills {
		skills = append(skills, map[string]any{"name": s.GetName(), "id": float64(s.GetId())})
	}

	domains := make([]any, 0, len(static.Domains))
	for _, d := range static.Domains {
		domains = append(domains, map[string]any{"name": d.GetName(), "id": float64(d.GetId())})
	}

	record, err := structpb.NewStruct(map[string]any{
		"name":           "example.com/static-enricher-test",
		"version":        "1.0.0",
		"schema_version": transformer.DefaultSchemaVersion,
		"description":    "Record used to validate the static enricher taxonomy.",
		"authors":        []any{"AGNTCY"},
		"created_at":     "2026-01-01T00:00:00Z",
		"locators":       []any{map[string]any{"type": "url", "urls": []any{"https://example.com"}}},
		"skills":         skills,
		"domains":        domains,
	})
	require.NoError(t, err)

	v, err := validator.New(schemaURL)
	require.NoError(t, err)

	valid, errs, _, err := v.ValidateRecord(t.Context(), record)
	require.NoError(t, err)
	assert.True(t, valid, "static enricher taxonomy is not valid OASF: %v", errs)
}

// TestLoadConfigClearsStateFromPreviousRun covers the in-process reuse of the
// package-level options (the e2e suite runs the command repeatedly): nothing
// that is not flag-backed may leak from one invocation into the next.
func TestLoadConfigClearsStateFromPreviousRun(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "static", "--type", "mcp-registry", "--url", "https://example.com",
		"--skill", "a/b", "--domain", "c/d")

	o.needsAutoProvision = true
	o.extractorCloser = io.NopCloser(strings.NewReader(""))
	o.Enricher = enricherconfig.Config{
		LLM: &enricherconfig.LLMConfig{ToolHost: defaultToolHostConfig()},
	}

	require.NoError(t, o.loadConfig(flags))

	assert.False(t, o.needsAutoProvision, "a stale auto-provision marker must not survive into a --mode static run")
	assert.Nil(t, o.extractorCloser)
	assert.Nil(t, o.Enricher.LLM, "a stale LLM config must not survive into a --mode static run")
	require.NotNil(t, o.Enricher.Static)
}

// TestFileExtractorIsNotLoadedOutsideAutoMode checks that the extractor section
// of --config is resolved only when the mode needs it, so --mode static and
// --mode llm never load the model or dial a server.
func TestFileExtractorIsNotLoadedOutsideAutoMode(t *testing.T) {
	cfg := `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  extractor:
    asset_dir: ` + filepath.Join(t.TempDir(), "missing-extractor") + `
`

	for _, args := range [][]string{
		{"--mode", "static", "--skill", "a/b", "--domain", "c/d"},
		{"--mode", "llm"},
		{"--skill", "a/b", "--domain", "c/d"},
	} {
		o, flags := newTestOptions(t, append([]string{"--config", writeConfig(t, cfg)}, args...)...)
		require.NoError(t, o.loadConfig(flags), args)
		assert.Nil(t, o.extractorCloser, args)
		assert.False(t, o.needsAutoProvision, args)
	}
}

// TestFileExtractorSettingsSurviveInlineFlags checks that an extractor section
// with explicit settings is used together with inline flags, instead of being
// replaced by the defaults, and that the file's static ids are kept.
func TestFileExtractorSettingsSurviveInlineFlags(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  static:
    skills:
      - name: natural_language_processing/text_completion
        id: 10201
  extractor:
    remote_addr: localhost:1
`)

	o, flags := newTestOptions(t, "--config", path, "--skill", "extra/skill")
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.extractorCloser, "the remote extractor named in the file is used")
	assert.False(t, o.needsAutoProvision)
	require.NotNil(t, o.Enricher.Extractor)

	override, ok := o.Enricher.Extractor.Extractor.(*overrideExtractor)
	require.True(t, ok, "hand-set entries wrap the extractor")
	assert.Equal(t, []enricherconfig.TaxonomyClass{
		{Name: "natural_language_processing/text_completion", ID: 10201},
		{Name: "extra/skill"},
	}, override.skills)
	assert.Empty(t, override.domains, "domains are left to the extractor")
}

// TestLLMModeKeepsStaticEntriesFromConfig checks that skills and domains that
// come from the config file's static block, not only from flags, replace the
// LLM's choice in --mode llm, ids included.
func TestLLMModeKeepsStaticEntriesFromConfig(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  static:
    skills:
      - name: natural_language_processing/text_completion
        id: 10201
`)

	o, flags := newTestOptions(t, "--config", path, "--mode", "llm")
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.LLM)

	over := o.recordOverlay()
	assert.Equal(t, []enricherconfig.TaxonomyClass{{Name: "natural_language_processing/text_completion", ID: 10201}}, over.replaceSkills)
	assert.Nil(t, over.replaceDomains)
}
