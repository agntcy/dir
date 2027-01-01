// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	corev1 "github.com/agntcy/dir/api/core/v1"
	clientconfig "github.com/agntcy/dir/client/config"
	"github.com/agntcy/dir/utils/extractor"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestModeFlagSelectsStaticWithoutConfig(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "static", "--type", "mcp-registry", "--url", "https://example.com",
		"--skill", "software_engineering/code_documentation/project_documentation",
		"--domain", "technology/software_engineering")

	require.NoError(t, o.loadConfig(flags))
	require.NoError(t, o.Validate())

	require.NotNil(t, o.Enricher.Static)
	assert.Nil(t, o.Enricher.LLM)
	assert.Len(t, o.Enricher.Static.Skills, 1)
	assert.Equal(t, "software_engineering/code_documentation/project_documentation", o.Enricher.Static.Skills[0].GetName())
	assert.Equal(t, "technology/software_engineering", o.Enricher.Static.Domains[0].GetName())
	assert.False(t, o.needsAutoProvision)
}

func TestModeFlagSelectsLLM(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "llm", "--type", "mcp-registry", "--url", "https://example.com")

	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.LLM)
	assert.Nil(t, o.Enricher.Static)
	assert.Equal(t, "azure:gpt-4o", o.Enricher.LLM.ToolHost.Model)
}

func TestUnknownModeIsRejected(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "magic")

	err := o.loadConfig(flags)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown --mode")
}

func TestInlineSkillsMergeWithStaticConfig(t *testing.T) {
	path := writeConfig(t, `
type: mcp-registry
url: https://registry.example.com/v0.1
enricher:
  static:
    skills:
      - name: natural_language_processing/text_completion
        id: 10201
`)

	o, flags := newTestOptions(t, "--config", path, "--skill", "software_engineering/code_documentation/api_documentation")
	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Static)
	require.Len(t, o.Enricher.Static.Skills, 2)
	assert.Equal(t, "natural_language_processing/text_completion", o.Enricher.Static.Skills[0].GetName())
	assert.Equal(t, "software_engineering/code_documentation/api_documentation", o.Enricher.Static.Skills[1].GetName())
}

func TestBothSkillAndDomainFlagsSkipAuto(t *testing.T) {
	o, flags := newTestOptions(t, "--type", "mcp-registry", "--url", "https://example.com",
		"--skill", "software_engineering/code_documentation/project_documentation",
		"--domain", "technology/software_engineering")

	require.NoError(t, o.loadConfig(flags))

	require.NotNil(t, o.Enricher.Static)
	assert.False(t, o.needsAutoProvision)
}

func TestAuthorFlagBindsToConfig(t *testing.T) {
	o, flags := newTestOptions(t, "--mode", "static", "--author", "Ada", "--author", "Grace")
	require.NoError(t, o.loadConfig(flags))
	assert.Equal(t, []string{"Ada", "Grace"}, o.Authors)
}

func TestParseModuleFlagJSONAndFile(t *testing.T) {
	mod, err := parseModuleFlag(`{"name":"external/platform","data":{"owner":"alice@example.com"}}`)
	require.NoError(t, err)
	assert.Equal(t, "external/platform", mod["name"])

	path := filepath.Join(t.TempDir(), "mod.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"name":"external/team","data":{"team":"tools"}}`), 0o600))

	mod, err = parseModuleFlag("@" + path)
	require.NoError(t, err)
	assert.Equal(t, "external/team", mod["name"])

	// A bare path is accepted as well as the @path form.
	mod, err = parseModuleFlag(path)
	require.NoError(t, err)
	assert.Equal(t, "external/team", mod["name"])

	_, err = parseModuleFlag(`{"data":{}}`)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "name")
}

func TestFlagModuleReplacesConfigModule(t *testing.T) {
	path := writeConfig(t, `
type: agent-skill
file_path: skills/release-notes
enricher:
  static:
    modules:
      - name: external/platform
        data:
          owner: from-file
          team: platform
      - name: external/audit
        data:
          sink: file
`)

	modPath := filepath.Join(t.TempDir(), "platform.json")
	require.NoError(t, os.WriteFile(modPath, []byte(`{"name":"external/platform","data":{"owner":"from-flag"}}`), 0o600))

	o, flags := newTestOptions(t, "--config", path,
		"--module", modPath,
		"--module", `{"name":"external/extra","data":{"k":"v"}}`)
	require.NoError(t, o.loadConfig(flags))

	require.Len(t, o.parsedModules, 3)
	assert.Equal(t, "external/platform", o.parsedModules[0]["name"])
	assert.Equal(t, map[string]any{"owner": "from-flag"}, o.parsedModules[0]["data"], "the flag replaces the config module")
	assert.Equal(t, "external/audit", o.parsedModules[1]["name"])
	assert.Equal(t, "external/extra", o.parsedModules[2]["name"])
}

func TestAppendModulesRejectsSameName(t *testing.T) {
	data, err := structpb.NewStruct(map[string]any{
		"modules": []any{map[string]any{"name": "external/platform", "data": map[string]any{"owner": "old"}}},
	})
	require.NoError(t, err)

	err = appendModules(data, []map[string]any{
		{"name": "external/audit", "data": map[string]any{"ok": true}},
		{"name": "external/platform", "data": map[string]any{"owner": "alice@example.com"}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "external/platform" already exists`)

	// the record keeps the module the importer generated
	list := data.GetFields()["modules"].GetListValue().GetValues()
	require.Len(t, list, 1)
	assert.Equal(t, "old", list[0].GetStructValue().GetFields()["data"].GetStructValue().GetFields()["owner"].GetStringValue())
}

func TestAppendModulesRejectsRepeatedFlagName(t *testing.T) {
	data, err := structpb.NewStruct(map[string]any{})
	require.NoError(t, err)

	err = appendModules(data, []map[string]any{
		{"name": "external/audit", "data": map[string]any{"ok": true}},
		{"name": "external/audit", "data": map[string]any{"ok": false}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "external/audit" already exists`)
}

func TestAppendModulesAppendsNewModules(t *testing.T) {
	data, err := structpb.NewStruct(map[string]any{
		"modules": []any{map[string]any{"name": "integration/mcp"}},
	})
	require.NoError(t, err)

	require.NoError(t, appendModules(data, []map[string]any{
		{"name": "external/platform", "data": map[string]any{"owner": "alice@example.com"}},
	}))

	list := data.GetFields()["modules"].GetListValue().GetValues()
	require.Len(t, list, 2)
	assert.Equal(t, "integration/mcp", list[0].GetStructValue().GetFields()["name"].GetStringValue())
	assert.Equal(t, "external/platform", list[1].GetStructValue().GetFields()["name"].GetStringValue())
}

func TestRecordOverlayReplacesSkillsAndAppendsModules(t *testing.T) {
	data, err := structpb.NewStruct(map[string]any{
		"name":    "example.com/rec",
		"skills":  []any{map[string]any{"name": "old/skill"}},
		"domains": []any{map[string]any{"name": "old/domain"}},
	})
	require.NoError(t, err)

	rec := &corev1.Record{Data: data}
	over := recordOverlay{
		replaceSkills: []enricherconfig.TaxonomyClass{{Name: "software_engineering/code_documentation/api_documentation"}},
		modules:       []map[string]any{{"name": "external/platform", "data": map[string]any{"owner": "ada"}}},
	}
	require.NoError(t, over.apply(rec))

	skills := rec.GetData().GetFields()["skills"].GetListValue().GetValues()
	require.Len(t, skills, 1)
	assert.Equal(t, "software_engineering/code_documentation/api_documentation", skills[0].GetStructValue().GetFields()["name"].GetStringValue())
	assert.Equal(t, "old/domain", rec.GetData().GetFields()["domains"].GetListValue().GetValues()[0].GetStructValue().GetFields()["name"].GetStringValue())
	assert.Equal(t, "external/platform", rec.GetData().GetFields()["modules"].GetListValue().GetValues()[0].GetStructValue().GetFields()["name"].GetStringValue())
}

type stubExtractor struct {
	skills, domains []enricherconfig.TaxonomyClass
}

func (s stubExtractor) Extract(context.Context, string) (enricherconfig.ExtractResult, error) {
	return enricherconfig.ExtractResult{Skills: s.skills, Domains: s.domains}, nil
}

func TestOverrideExtractorKeepsHandSetSkills(t *testing.T) {
	inner := stubExtractor{
		skills:  []enricherconfig.TaxonomyClass{{Name: "auto/skill"}},
		domains: []enricherconfig.TaxonomyClass{{Name: "auto/domain"}},
	}
	ext := &overrideExtractor{
		inner:  inner,
		skills: []enricherconfig.TaxonomyClass{{Name: "hand/skill"}},
	}

	res, err := ext.Extract(t.Context(), "text")
	require.NoError(t, err)
	assert.Equal(t, []enricherconfig.TaxonomyClass{{Name: "hand/skill"}}, res.Skills)
	assert.Equal(t, []enricherconfig.TaxonomyClass{{Name: "auto/domain"}}, res.Domains)
}

func TestIsMissingExtractorUsesSentinelErrors(t *testing.T) {
	assert.True(t, isMissingExtractor(fmt.Errorf("wrapped: %w", clientconfig.ErrExtractorNotConfigured)))
	assert.True(t, isMissingExtractor(fmt.Errorf("wrapped: %w", extractor.ErrNotProvisioned)))

	// Text that merely looks similar must not be taken for a missing model: a
	// failed DNS lookup of a remote extractor, or a missing config file.
	assert.False(t, isMissingExtractor(errors.New("lookup extractor.example: no such host: not found")))
	assert.False(t, isMissingExtractor(errors.New("open import.config.yaml: file not found")))
	assert.False(t, isMissingExtractor(nil))
}

func TestParseModulesRejectsDuplicateNames(t *testing.T) {
	o, flags := newTestOptions(t,
		"--module", `{"name":"a"}`,
		"--module", `{"name":"b"}`,
		"--module", `{"name":"a"}`)

	err := o.loadConfig(flags)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `module "a" is already given by --module[0]`)
}

func TestLoadConfigClosesExtractorLeftByPreviousRun(t *testing.T) {
	o, flags := newTestOptions(t)

	closer := &countingCloser{}
	o.extractorCloser = closer
	o.parsedModules = []map[string]any{{"name": "stale"}}

	require.NoError(t, o.loadConfig(flags))

	assert.Equal(t, 1, closer.closed, "a closer left by an earlier invocation is closed")
	assert.Nil(t, o.parsedModules)
}

type countingCloser struct{ closed int }

func (c *countingCloser) Close() error {
	c.closed++

	return nil
}
