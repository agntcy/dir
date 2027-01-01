// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"io"

	"github.com/agntcy/dir-importer/config"
	signcmd "github.com/agntcy/dir/cli/cmd/sign"
	"github.com/spf13/pflag"
)

var opts = &options{}

const (
	modeAuto   = "auto"
	modeLLM    = "llm"
	modeStatic = "static"
)

type options struct {
	config.Config
	TypeFlag      string
	Sign          bool
	OutputCIDFile string
	OutputFormat  string
	ConfigFile    string

	// implicitConfigFile is the default config file used when --config is not
	// given. It is set by runImport, never by a flag.
	implicitConfigFile string

	// extractorCloser holds the resolved OASF extractor (when the extractor
	// enricher is used) so runImport can release it — importantly its remote gRPC
	// connection — after the import finishes.
	extractorCloser io.Closer

	// Mode is --mode: auto, llm, or static. Empty means: use the config file's
	// enricher when one is set, otherwise auto.
	Mode string

	// Skills, Domains, Modules and the inherited Authors field are the repeatable
	// inline flags. They are merged with any static entries from --config.
	Skills  []string
	Domains []string
	Modules []string

	// parsedModules is the decoded --module values (inline JSON or @path),
	// merged with the modules from the config file (a flag replaces a config
	// module with the same name).
	parsedModules []map[string]any

	// fileModules are the modules from enricher.static.modules in --config,
	// before the --module flags are merged on top.
	fileModules []map[string]any

	// needsAutoProvision is set when mode auto was selected but the local model
	// is not available yet. runImport provisions it and resolves the extractor.
	needsAutoProvision bool

	// mergedSkills and mergedDomains are the file static entries plus flag values,
	// with the numeric ids from the file kept.
	mergedSkills  []taxonomyEntryID
	mergedDomains []taxonomyEntryID
}

func init() {
	addImportFlags(Command.Flags(), opts)
	signcmd.AddSigningFlags(Command.Flags())
}

// addImportFlags registers the import flags on fs, binding them to o.
func addImportFlags(fs *pflag.FlagSet, o *options) {
	fs.StringVar(&o.ConfigFile, "config", "", "Path to a YAML import config file. Values are overridden by command-line flags")

	fs.StringVar(&o.FilePath, "file-path", "", "Path to source: JSON file, or directory of *.json files, for mcp/a2a/oasf; skill directory for agent-skill")

	fs.StringVar(&o.TypeFlag, "type", "", "Import kind: mcp, mcp-registry, a2a, agent-skill (local Agent Skills directory with SKILL.md), or oasf")
	fs.StringVar(&o.RegistryURL, "url", "", "Registry base URL (required when --type=mcp-registry)")
	fs.StringToStringVar(&o.Filters, "filter", nil, "Filters (key=value)")
	fs.IntVar(&o.Limit, "limit", 0, "Maximum number of records to import (0 = no limit)")

	fs.StringVar(&o.Mode, "mode", "", "How skills and domains are filled: auto (local model), llm, or static (only values set by hand). Default: auto when no enricher is set in --config")
	fs.StringArrayVar(&o.Skills, "skill", nil, "OASF skill name to set on every record (repeatable; no numeric id required)")
	fs.StringArrayVar(&o.Domains, "domain", nil, "OASF domain name to set on every record (repeatable; no numeric id required)")
	fs.StringArrayVar(&o.Modules, "module", nil, "Module to append: inline JSON object, @path, or path to a module JSON file (repeatable; replaces a config module with the same name; fails if the record already has a module with that name)")
	fs.StringArrayVar(&o.Authors, "author", nil, "Author string (repeatable; overrides authors derived from the source)")

	fs.BoolVar(&o.Sign, "sign", false, "Sign records after pushing")
	fs.StringVar(&o.OutputCIDFile, "output-cids", "", "File to write imported CIDs (one per line, for deferred signing)")
	fs.StringVarP(&o.OutputFormat, "output", "o", outputFormatHuman, "Output format: human (summary) or jsonl (one result object per line; run-level errors and the dry-run note go to stderr)")

	fs.BoolVar(&o.DryRun, "dry-run", false, "Preview without importing; transformed records are written to --output-dir (one JSON file per record) so they can be re-imported later via `dirctl import`")
	fs.StringVar(&o.OutputDir, "output-dir", "", "Directory to write per-record JSON files when --dry-run is set (defaults to ./import-dry-run-<timestamp> in the current working directory)")
	fs.BoolVar(&o.Force, "force", false, "Force push even if record already exists")
	fs.BoolVar(&o.Debug, "debug", false, "Enable debug output for deduplication and validation failures")
}
