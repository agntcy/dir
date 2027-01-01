// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"fmt"
	"maps"
	"os"
	"strings"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	"github.com/agntcy/dir-importer/config"
	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	"github.com/agntcy/dir-importer/enricher/toolhost"
	clientconfig "github.com/agntcy/dir/client/config"
	"github.com/agntcy/dir/utils/extractor"
	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

// importFileConfig mirrors the YAML config file with explicit yaml tags.
// Fields intentionally absent: sign.* (CLI-only) and output_cids (CLI-only).
type importFileConfig struct {
	Type          string             `yaml:"type"`
	URL           string             `yaml:"url"`
	FilePath      string             `yaml:"file_path"`
	Filters       map[string]string  `yaml:"filters"`
	Limit         int                `yaml:"limit"`
	DryRun        bool               `yaml:"dry_run"`
	OutputDir     string             `yaml:"output_dir"`
	Force         bool               `yaml:"force"`
	Debug         bool               `yaml:"debug"`
	Authors       []string           `yaml:"authors"`
	SchemaVersion string             `yaml:"schema_version"`
	Enricher      enricherFileConfig `yaml:"enricher"`
}

type enricherFileConfig struct {
	LLM       *llmEnricherFileConfig       `yaml:"llm"`
	Static    *staticEnricherFileConfig    `yaml:"static"`
	Extractor *extractorEnricherFileConfig `yaml:"extractor"`
}

// extractorEnricherFileConfig configures the local OASF extractor enricher.
// Both fields are optional: when absent the extractor uses the config saved by
// `dirctl init`; explicit values override it.
type extractorEnricherFileConfig struct {
	OASFUrl    string `yaml:"oasf_url"`
	AssetDir   string `yaml:"asset_dir"`
	RemoteAddr string `yaml:"remote_addr"`
}

type llmEnricherFileConfig struct {
	ToolHost              *toolHostFileConfig `yaml:"tool_host"`
	SkillsPromptTemplate  string              `yaml:"skills_prompt_template"`
	DomainsPromptTemplate string              `yaml:"domains_prompt_template"`
	RequestsPerMinute     int                 `yaml:"requests_per_minute"`
}

type staticEnricherFileConfig struct {
	Skills  []taxonomyEntry `yaml:"skills"`
	Domains []taxonomyEntry `yaml:"domains"`
	Modules []moduleFile    `yaml:"modules"`
}

// moduleFile is one entry of enricher.static.modules: the module name and its
// data fields, appended to every record the import produces.
type moduleFile struct {
	Name string         `yaml:"name"`
	Data map[string]any `yaml:"data"`
}

type toolHostFileConfig struct {
	Model      string                         `yaml:"model"`
	MaxSteps   int                            `yaml:"max_steps"`
	MCPServers map[string]mcpServerFileConfig `yaml:"mcp_servers"`
}

type mcpServerFileConfig struct {
	Command string         `yaml:"command"`
	Args    []string       `yaml:"args"`
	Env     map[string]any `yaml:"env"`
}

type taxonomyEntry struct {
	Name string `yaml:"name"`
	ID   uint32 `yaml:"id"`
}

// loadConfig populates the importer config (o.Config) from the optional --config
// YAML file and the command-line flags, with precedence: config file < flags.
//
//nolint:nestif
func (o *options) loadConfig(flags *pflag.FlagSet) error {
	fileHasEnricher := false

	var (
		fileStatic    *enricherconfig.StaticConfig
		fileExtractor *extractorEnricherFileConfig
	)

	// SchemaVersion comes only from the config file (below) and is not flag-backed,
	// so flag resets never clear it. Reset it up front so a prior in-process
	// invocation — the e2e suite reuses this command's package-level options —
	// cannot leak its value into this run and stamp records with the wrong version.
	o.SchemaVersion = ""

	// The same applies to the state a previous invocation left behind: the
	// enricher, the resolved extractor and the auto-provision marker are not
	// flag-backed either, so none of them may leak into this run (for example a
	// stale needsAutoProvision into a --mode static run).
	o.needsAutoProvision = false
	// Close a closer left by a previous invocation instead of dropping it.
	o.closeExtractor()
	o.Enricher = enricherconfig.Config{}
	o.mergedSkills, o.mergedDomains, o.parsedModules, o.fileModules = nil, nil, nil, nil

	configFile := o.ConfigFile
	if configFile == "" {
		configFile = o.implicitConfigFile
	}

	if configFile != "" {
		var err error

		fileStatic, fileExtractor, fileHasEnricher, err = o.applyFileAndRestoreFlags(flags, configFile)
		if err != nil {
			return err
		}
	}

	// --type binds to a plain string (TypeFlag); map it onto the typed field,
	// letting an explicit flag override any type set by the file.
	if o.TypeFlag != "" {
		o.Type = config.ImportType(o.TypeFlag)
	}

	if err := o.applyInlineSettings(flags, fileHasEnricher, fileStatic, fileExtractor); err != nil {
		return err
	}

	return nil
}

// applyFileAndRestoreFlags loads the YAML config, then puts explicitly-set
// flags back so they stay above the file. The flags share storage with the
// config.Config fields, so applying the file would otherwise overwrite them.
//
// The extractor enricher is only returned, not resolved: resolving it loads the
// model (or dials a remote server), which --mode static and --mode llm never
// need. configureAutoEnricher resolves it once the mode is known.
func (o *options) applyFileAndRestoreFlags(flags *pflag.FlagSet, configFile string) (*enricherconfig.StaticConfig, *extractorEnricherFileConfig, bool, error) {
	fc, err := parseConfigFile(configFile)
	if err != nil {
		return nil, nil, false, err
	}

	fileModules, err := staticModulesFromFile(fc.Enricher.Static)
	if err != nil {
		return nil, nil, false, err
	}

	o.fileModules = fileModules

	fileHasEnricher := fc.Enricher.LLM != nil || fc.Enricher.Static != nil || fc.Enricher.Extractor != nil
	snap := snapshotFlagOverrides(flags, o)

	applyFileConfig(fc, &o.Config)
	fileStatic := o.Enricher.Static

	snap.restore(flags, o)

	return fileStatic, fc.Enricher.Extractor, fileHasEnricher, nil
}

// staticModulesFromFile converts enricher.static.modules from --config into the
// module maps appended to each record, rejecting missing and repeated names.
func staticModulesFromFile(static *staticEnricherFileConfig) ([]map[string]any, error) {
	if static == nil || len(static.Modules) == 0 {
		return nil, nil
	}

	seen := make(map[string]int, len(static.Modules))
	modules := make([]map[string]any, 0, len(static.Modules))

	for i, m := range static.Modules {
		name := strings.TrimSpace(m.Name)
		if name == "" {
			return nil, fmt.Errorf("enricher.static.modules[%d]: module must have a name", i)
		}

		if first, dup := seen[name]; dup {
			return nil, fmt.Errorf("enricher.static.modules[%d]: module %q is already given by enricher.static.modules[%d]", i, name, first)
		}

		seen[name] = i

		mod := map[string]any{"name": name}
		if m.Data != nil {
			mod["data"] = m.Data
		}

		modules = append(modules, mod)
	}

	return modules, nil
}

type flagOverrides struct {
	scalars map[string]string
	filters map[string]string
	skills  []string
	domains []string
	modules []string
	authors []string
	mode    string
	has     map[string]bool
}

func snapshotFlagOverrides(flags *pflag.FlagSet, o *options) flagOverrides {
	arrayFlags := map[string]struct{}{"filter": {}, "skill": {}, "domain": {}, "module": {}, "author": {}, "mode": {}}
	snap := flagOverrides{scalars: map[string]string{}, has: map[string]bool{}}

	flags.Visit(func(f *pflag.Flag) {
		if _, skip := arrayFlags[f.Name]; skip {
			return
		}

		snap.scalars[f.Name] = f.Value.String()
	})

	if flags.Changed("filter") {
		snap.filters = maps.Clone(o.Filters)
	}

	snap.skills, snap.domains, snap.modules, snap.authors = o.Skills, o.Domains, o.Modules, o.Authors
	snap.mode = o.Mode

	for _, name := range []string{"skill", "domain", "module", "author", "mode"} {
		snap.has[name] = flags.Changed(name)
	}

	return snap
}

func (s flagOverrides) restore(flags *pflag.FlagSet, o *options) {
	for name, value := range s.scalars {
		_ = flags.Set(name, value)
	}

	if s.filters != nil {
		o.Filters = s.filters
	}

	if s.has["skill"] {
		o.Skills = s.skills
	}

	if s.has["domain"] {
		o.Domains = s.domains
	}

	if s.has["module"] {
		o.Modules = s.modules
	}

	if s.has["author"] {
		o.Authors = s.authors
	}

	if s.has["mode"] {
		o.Mode = s.mode
	}
}

// parseConfigFile reads and decodes the YAML config file into importFileConfig.
// Non-zero defaults are pre-seeded so unmentioned fields retain their defaults.
func parseConfigFile(path string) (importFileConfig, error) {
	var fc importFileConfig

	data, err := os.ReadFile(path)
	if err != nil {
		return fc, fmt.Errorf("failed to read import config file %q: %w", path, err)
	}

	if err := yaml.Unmarshal(data, &fc); err != nil {
		return fc, fmt.Errorf("failed to parse import config file %q: %w", path, err)
	}

	return fc, nil
}

// applyFileConfig copies the decoded file config onto cfg.
func applyFileConfig(fc importFileConfig, cfg *config.Config) {
	if fc.Type != "" {
		cfg.Type = config.ImportType(fc.Type)
	}

	if fc.URL != "" {
		cfg.RegistryURL = fc.URL
	}

	if fc.FilePath != "" {
		cfg.FilePath = fc.FilePath
	}

	if fc.Filters != nil {
		cfg.Filters = fc.Filters
	}

	if fc.Limit != 0 {
		cfg.Limit = fc.Limit
	}

	cfg.DryRun = fc.DryRun

	if fc.OutputDir != "" {
		cfg.OutputDir = fc.OutputDir
	}

	cfg.Force = fc.Force
	cfg.Debug = fc.Debug

	if len(fc.Authors) > 0 {
		cfg.Authors = fc.Authors
	}

	if fc.SchemaVersion != "" {
		cfg.SchemaVersion = fc.SchemaVersion
	}

	if fc.Enricher.LLM != nil {
		llm := fc.Enricher.LLM
		llmCfg := &enricherconfig.LLMConfig{
			RequestsPerMinute:     llm.RequestsPerMinute,
			SkillsPromptTemplate:  llm.SkillsPromptTemplate,
			DomainsPromptTemplate: llm.DomainsPromptTemplate,
		}

		if llmCfg.RequestsPerMinute == 0 {
			llmCfg.RequestsPerMinute = enricherconfig.DefaultRequestsPerMinute
		}

		if llm.ToolHost != nil {
			llmCfg.ToolHost = toToolHostConfig(*llm.ToolHost)
		} else {
			llmCfg.ToolHost = defaultToolHostConfig()
		}

		cfg.Enricher = enricherconfig.Config{LLM: llmCfg}
	} else if fc.Enricher.Static != nil {
		staticCfg := &enricherconfig.StaticConfig{}

		for _, s := range fc.Enricher.Static.Skills {
			staticCfg.Skills = append(staticCfg.Skills,
				typesv1.Skill_builder{Name: s.Name, Id: s.ID}.Build())
		}

		for _, d := range fc.Enricher.Static.Domains {
			staticCfg.Domains = append(staticCfg.Domains,
				typesv1.Domain_builder{Name: d.Name, Id: d.ID}.Build())
		}

		cfg.Enricher = enricherconfig.Config{Static: staticCfg}
	}
}

func toToolHostConfig(fc toolHostFileConfig) toolhost.Config {
	servers := make(map[string]toolhost.MCPServerConfig, len(fc.MCPServers))

	for name, s := range fc.MCPServers {
		servers[name] = toolhost.MCPServerConfig{
			Command: s.Command,
			Args:    s.Args,
			Env:     s.Env,
		}
	}

	return toolhost.Config{
		Model:      fc.Model,
		MaxSteps:   fc.MaxSteps,
		MCPServers: servers,
	}
}

// loadExtractorFromConfig resolves the OASF extractor for the extractor enricher.
// When the file config sets no fields it defers to the config saved by `dirctl
// init` (honoring a persisted RemoteAddr); explicit values override it. It
// resolves the remote backend when an address is set, otherwise the local
// in-process extractor. The caller owns the returned extractor and must Close it.
func loadExtractorFromConfig(fc *extractorEnricherFileConfig) (extractor.Extractor, error) {
	if fc.OASFUrl == "" && fc.AssetDir == "" && fc.RemoteAddr == "" {
		ext, err := clientconfig.ResolveConfigured()
		if err != nil {
			return nil, fmt.Errorf("resolve configured extractor: %w", err)
		}

		return ext, nil
	}

	ext, err := extractor.ResolveExtractor(extractor.Config{
		OASFURL:    fc.OASFUrl,
		AssetDir:   fc.AssetDir,
		RemoteAddr: fc.RemoteAddr,
	})
	if err != nil {
		return nil, fmt.Errorf("resolve extractor: %w", err)
	}

	return ext, nil
}

// defaultToolHostConfig is the built-in enricher tool host used when neither the
// config file nor enrichment-skip provides one.
func defaultToolHostConfig() toolhost.Config {
	return toolhost.Config{
		Model:    "azure:gpt-4o",
		MaxSteps: 10, //nolint:mnd
		MCPServers: map[string]toolhost.MCPServerConfig{
			"dir-mcp-server": {
				Command: dirMCPBinary,
				Env: map[string]any{
					"OASF_API_VALIDATION_SCHEMA_URL": "https://schema.oasf.outshift.com",
					"DIRECTORY_CLIENT_AUTH_MODE":     "insecure",
				},
			},
		},
	}
}
