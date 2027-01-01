// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	enricherconfig "github.com/agntcy/dir-importer/enricher/config"
	clientconfig "github.com/agntcy/dir/client/config"
	"github.com/agntcy/dir/utils/extractor"
	"github.com/spf13/pflag"
)

// applyInlineSettings applies --mode and the repeatable --skill/--domain/--module
// flags on top of the file config. Existing --config enrichers keep working
// unless --mode is given. fileExtractor is the file's extractor enricher, if
// any; it is only resolved when the mode is auto.
func (o *options) applyInlineSettings(flags *pflag.FlagSet, fileHasEnricher bool, fileStatic *enricherconfig.StaticConfig, fileExtractor *extractorEnricherFileConfig) error {
	if err := o.parseModules(); err != nil {
		return err
	}

	mode, err := o.resolveMode(flags, fileHasEnricher, fileExtractor != nil)
	if err != nil {
		return err
	}

	skills := mergeEntries(staticSkills(fileStatic), o.Skills)
	domains := mergeEntries(staticDomains(fileStatic), o.Domains)
	o.mergedSkills = skills
	o.mergedDomains = domains

	// When every taxonomy field the user cares about is set by hand, no
	// automatic fill is needed — skip the model and the LLM.
	if mode != modeStatic && len(skills) > 0 && len(domains) > 0 {
		mode = modeStatic
	}

	switch mode {
	case modeStatic:
		o.Enricher = enricherconfig.Config{Static: staticConfigFromEntries(skills, domains)}
	case modeLLM:
		if o.Enricher.LLM == nil {
			o.Enricher = enricherconfig.Config{
				LLM: &enricherconfig.LLMConfig{
					ToolHost:          defaultToolHostConfig(),
					RequestsPerMinute: enricherconfig.DefaultRequestsPerMinute,
				},
			}
		}

		o.Enricher.Static = nil
		o.Enricher.Extractor = nil
	case modeAuto:
		o.Enricher = enricherconfig.Config{}

		if err := o.configureAutoEnricher(skills, domains, fileExtractor); err != nil {
			return err
		}
	}

	return nil
}

func (o *options) resolveMode(flags *pflag.FlagSet, fileHasEnricher, fileHasExtractor bool) (string, error) {
	if flags.Changed("mode") {
		switch strings.ToLower(strings.TrimSpace(o.Mode)) {
		case modeAuto, modeLLM, modeStatic:
			return strings.ToLower(strings.TrimSpace(o.Mode)), nil
		case "":
			return "", errors.New("--mode must be auto, llm, or static")
		default:
			return "", fmt.Errorf("unknown --mode %q (want auto, llm, or static)", o.Mode)
		}
	}

	if fileHasEnricher {
		switch {
		case fileHasExtractor:
			return modeAuto, nil
		case o.Enricher.Static != nil:
			return modeStatic, nil
		default:
			return modeLLM, nil
		}
	}

	return modeAuto, nil
}

// configureAutoEnricher sets the extractor enricher. fileCfg is the extractor
// section of --config, or nil. With no explicit settings the extractor saved by
// `dirctl init` is used, and when the local model is not there yet the enricher
// stays pending until runImport provisions it. Explicit settings never fall back:
// a missing asset directory or an unreachable server is an error.
func (o *options) configureAutoEnricher(skills, domains []taxonomyEntryID, fileCfg *extractorEnricherFileConfig) error {
	o.closeExtractor()

	explicit := fileCfg != nil && (fileCfg.OASFUrl != "" || fileCfg.AssetDir != "" || fileCfg.RemoteAddr != "")
	if fileCfg == nil {
		fileCfg = &extractorEnricherFileConfig{}
	}

	ext, err := loadExtractorFromConfig(fileCfg)
	if err != nil {
		// The local model is not ready yet: keep a pending enricher so
		// Validate can pass after runImport provisions it, and so tests can
		// inspect the chosen mode without downloading assets.
		if !explicit && isMissingExtractor(err) {
			o.needsAutoProvision = true
			o.Enricher = enricherconfig.Config{
				Extractor: &enricherconfig.ExtractorConfig{
					Extractor: pendingExtractor{},
				},
			}
			o.wrapExtractor(skills, domains)

			return nil
		}

		return fmt.Errorf("extractor enricher: %w", err)
	}

	o.extractorCloser = ext

	// Scope the extractor to the same OASF version the transformer stamps on
	// the record (its schema_version, defaulting to transformer.DefaultSchemaVersion
	// when unset) so the assigned classes validate against the record's schema.
	schemaVersion := o.SchemaVersion
	if schemaVersion == "" {
		schemaVersion = defaultSchemaVersion()
	}

	o.Enricher = enricherconfig.Config{
		Extractor: &enricherconfig.ExtractorConfig{
			Extractor: &oasfExtractorAdapter{ext: ext, schemaVersion: schemaVersion},
		},
	}
	o.wrapExtractor(skills, domains)

	return nil
}

// closeExtractor releases the extractor resolved earlier, if any.
func (o *options) closeExtractor() {
	if o.extractorCloser != nil {
		_ = o.extractorCloser.Close()
		o.extractorCloser = nil
	}
}

func (o *options) wrapExtractor(skills, domains []taxonomyEntryID) {
	if o.Enricher.Extractor == nil || o.Enricher.Extractor.Extractor == nil {
		return
	}

	if len(skills) == 0 && len(domains) == 0 {
		return
	}

	o.Enricher.Extractor.Extractor = &overrideExtractor{
		inner:   o.Enricher.Extractor.Extractor,
		skills:  entriesToTaxonomy(skills),
		domains: entriesToTaxonomy(domains),
	}
}

func (o *options) parseModules() error {
	flagModules := make([]map[string]any, 0, len(o.Modules))
	seen := map[string]int{}

	for i, raw := range o.Modules {
		mod, err := parseModuleFlag(raw)
		if err != nil {
			return fmt.Errorf("--module[%d]: %w", i, err)
		}

		name, _ := mod["name"].(string)

		if first, dup := seen[name]; dup {
			return fmt.Errorf("--module[%d]: module %q is already given by --module[%d]", i, name, first)
		}

		seen[name] = i

		flagModules = append(flagModules, mod)
	}

	o.parsedModules = mergeModules(o.fileModules, flagModules)

	return nil
}

// mergeModules adds the --module flags on top of the modules from the config
// file: a flag with the same name replaces the config module in place.
func mergeModules(fromFile, fromFlags []map[string]any) []map[string]any {
	if len(fromFile) == 0 && len(fromFlags) == 0 {
		return nil
	}

	out := make([]map[string]any, 0, len(fromFile)+len(fromFlags))
	index := make(map[string]int, len(fromFile)+len(fromFlags))

	for _, mod := range fromFile {
		name, _ := mod["name"].(string)
		index[name] = len(out)

		out = append(out, mod)
	}

	for _, mod := range fromFlags {
		name, _ := mod["name"].(string)
		if at, ok := index[name]; ok {
			out[at] = mod

			continue
		}

		index[name] = len(out)

		out = append(out, mod)
	}

	return out
}

func parseModuleFlag(raw string) (map[string]any, error) {
	payload := strings.TrimSpace(raw)
	if payload == "" {
		return nil, errors.New("value is empty")
	}

	path := ""
	if rest, ok := strings.CutPrefix(payload, "@"); ok {
		path = strings.TrimSpace(rest)
		if path == "" {
			return nil, errors.New("@path is empty")
		}
	} else if !strings.HasPrefix(payload, "{") && !strings.HasPrefix(payload, "[") {
		path = payload
	}

	if path != "" {
		data, err := os.ReadFile(path) //nolint:gosec // Path is a user-supplied --module value.
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}

		payload = string(data)
	}

	var mod map[string]any
	if err := json.Unmarshal([]byte(payload), &mod); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}

	name, _ := mod["name"].(string)
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("module JSON must include a string name")
	}

	return mod, nil
}

type taxonomyEntryID struct {
	Name string
	ID   uint32
}

func mergeEntries(fromFile []taxonomyEntryID, fromFlags []string) []taxonomyEntryID {
	seen := map[string]int{}
	out := make([]taxonomyEntryID, 0, len(fromFile)+len(fromFlags))

	for _, e := range fromFile {
		e.Name = strings.TrimSpace(e.Name)
		if e.Name == "" {
			continue
		}

		if _, ok := seen[e.Name]; ok {
			continue
		}

		seen[e.Name] = len(out)
		out = append(out, e)
	}

	for _, name := range fromFlags {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}

		if _, ok := seen[name]; ok {
			continue
		}

		seen[name] = len(out)
		out = append(out, taxonomyEntryID{Name: name})
	}

	return out
}

func staticSkills(cfg *enricherconfig.StaticConfig) []taxonomyEntryID {
	if cfg == nil {
		return nil
	}

	out := make([]taxonomyEntryID, 0, len(cfg.Skills))
	for _, s := range cfg.Skills {
		if s != nil && s.GetName() != "" {
			out = append(out, taxonomyEntryID{Name: s.GetName(), ID: s.GetId()})
		}
	}

	return out
}

func staticDomains(cfg *enricherconfig.StaticConfig) []taxonomyEntryID {
	if cfg == nil {
		return nil
	}

	out := make([]taxonomyEntryID, 0, len(cfg.Domains))
	for _, d := range cfg.Domains {
		if d != nil && d.GetName() != "" {
			out = append(out, taxonomyEntryID{Name: d.GetName(), ID: d.GetId()})
		}
	}

	return out
}

func staticConfigFromEntries(skills, domains []taxonomyEntryID) *enricherconfig.StaticConfig {
	cfg := &enricherconfig.StaticConfig{}

	for _, e := range skills {
		cfg.Skills = append(cfg.Skills, typesv1.Skill_builder{Name: e.Name, Id: e.ID}.Build())
	}

	for _, e := range domains {
		cfg.Domains = append(cfg.Domains, typesv1.Domain_builder{Name: e.Name, Id: e.ID}.Build())
	}

	return cfg
}

// entriesToTaxonomy converts hand-set entries to enricher taxonomy classes,
// keeping any numeric id.
func entriesToTaxonomy(entries []taxonomyEntryID) []enricherconfig.TaxonomyClass {
	out := make([]enricherconfig.TaxonomyClass, 0, len(entries))
	for _, e := range entries {
		out = append(out, enricherconfig.TaxonomyClass{Name: e.Name, ID: e.ID})
	}

	return out
}

// isMissingExtractor reports whether err means the local extractor has not been
// set up (as opposed to, say, a failed lookup or an unreadable config file).
func isMissingExtractor(err error) bool {
	return errors.Is(err, extractor.ErrNotProvisioned) || errors.Is(err, clientconfig.ErrExtractorNotConfigured)
}
