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
	"github.com/agntcy/dir/utils/extractor"
	"github.com/spf13/pflag"
)

// applyInlineSettings applies --mode and the repeatable --skill/--domain/--module
// flags on top of the file config. Existing --config enrichers keep working
// unless --mode is given.
func (o *options) applyInlineSettings(flags *pflag.FlagSet, fileHasEnricher bool, fileStatic *enricherconfig.StaticConfig) error {
	if err := o.parseModules(); err != nil {
		return err
	}

	mode, err := o.resolveMode(flags, fileHasEnricher)
	if err != nil {
		return err
	}

	skills := mergeEntries(staticSkills(fileStatic), o.Skills)
	domains := mergeEntries(staticDomains(fileStatic), o.Domains)
	o.mergedSkills = entryNames(skills)
	o.mergedDomains = entryNames(domains)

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
		if err := o.configureAutoEnricher(entryNames(skills), entryNames(domains)); err != nil {
			return err
		}
	}

	return nil
}

func (o *options) resolveMode(flags *pflag.FlagSet, fileHasEnricher bool) (string, error) {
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
		case o.Enricher.Static != nil:
			return modeStatic, nil
		case o.Enricher.Extractor != nil:
			return modeAuto, nil
		default:
			return modeLLM, nil
		}
	}

	return modeAuto, nil
}

func (o *options) configureAutoEnricher(skills, domains []string) error {
	ext, err := o.resolveExtractor()
	if err != nil {
		// The local model is not ready yet: keep a pending enricher so
		// Validate can pass after runImport provisions it, and so tests can
		// inspect the chosen mode without downloading assets.
		if isMissingExtractor(err) {
			o.needsAutoProvision = true
			o.Enricher = enricherconfig.Config{
				Extractor: &enricherconfig.ExtractorConfig{
					Extractor: pendingExtractor{},
				},
			}
			o.wrapExtractor(skills, domains)

			return nil
		}

		return err
	}

	o.extractorCloser = ext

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

func (o *options) wrapExtractor(skills, domains []string) {
	if o.Enricher.Extractor == nil || o.Enricher.Extractor.Extractor == nil {
		return
	}

	if len(skills) == 0 && len(domains) == 0 {
		return
	}

	o.Enricher.Extractor.Extractor = &overrideExtractor{
		inner:   o.Enricher.Extractor.Extractor,
		skills:  namesToTaxonomy(skills),
		domains: namesToTaxonomy(domains),
	}
}

func (o *options) resolveExtractor() (extractor.Extractor, error) {
	ext, err := loadExtractorFromConfig(&extractorEnricherFileConfig{})
	if err != nil {
		return nil, fmt.Errorf("extractor enricher: %w", err)
	}

	return ext, nil
}

func (o *options) parseModules() error {
	o.parsedModules = nil

	for i, raw := range o.Modules {
		mod, err := parseModuleFlag(raw)
		if err != nil {
			return fmt.Errorf("--module[%d]: %w", i, err)
		}

		o.parsedModules = append(o.parsedModules, mod)
	}

	return nil
}

func parseModuleFlag(raw string) (map[string]any, error) {
	payload := strings.TrimSpace(raw)
	if payload == "" {
		return nil, errors.New("value is empty")
	}

	if path, ok := strings.CutPrefix(payload, "@"); ok {
		path = strings.TrimSpace(path)
		if path == "" {
			return nil, errors.New("@path is empty")
		}

		data, err := os.ReadFile(path) //nolint:gosec // Path is a user-supplied --module @file.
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

func entryNames(entries []taxonomyEntryID) []string {
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name)
	}

	return names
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

func namesToTaxonomy(names []string) []enricherconfig.TaxonomyClass {
	out := make([]enricherconfig.TaxonomyClass, 0, len(names))
	for _, name := range names {
		out = append(out, enricherconfig.TaxonomyClass{Name: name})
	}

	return out
}

func isMissingExtractor(err error) bool {
	if err == nil {
		return false
	}

	msg := strings.ToLower(err.Error())

	return strings.Contains(msg, "dirctl init") ||
		strings.Contains(msg, "not provisioned") ||
		strings.Contains(msg, "not found")
}
