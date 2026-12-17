// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	impconfig "github.com/agntcy/dir-importer/config"
	"github.com/agntcy/dir-importer/factory"
	"github.com/agntcy/dir-importer/types"
	signcmd "github.com/agntcy/dir/cli/cmd/sign"
	"github.com/agntcy/dir/cli/presenter"
	ctxUtils "github.com/agntcy/dir/cli/util/context"
	"github.com/agntcy/dir/client"
	"github.com/spf13/cobra"
)

const (
	outputFormatHuman = "human"
	outputFormatJSONL = "jsonl"
)

// validateOutputFormat allow-lists --output. The value selects a printer; it is
// never used as a path or a command.
func validateOutputFormat(format string) error {
	switch format {
	case outputFormatHuman, outputFormatJSONL:
		return nil
	default:
		return fmt.Errorf("unsupported output format %q: supported formats are %s and %s", format, outputFormatHuman, outputFormatJSONL)
	}
}

var Command = &cobra.Command{
	Use:   "import",
	Short: "Import MCP, A2A, Agent Skill, AI Catalog, or OASF records into DIR from a registry, file, or directory",
	Long: `Import MCP server, A2A AgentCard, Agent Skill, AI Catalog, or OASF records into DIR. Records are transformed,
enriched, optionally scanned, then pushed. The same pipeline runs for every source.

Import kinds (--type):
  mcp            Local JSON: one MCP server object or a JSON array, or a directory of such files (--file-path)
  mcp-registry   HTTP MCP registry, e.g. v0.1 list API (--url)
  a2a            Local JSON: one A2A AgentCard or an array of cards, or a directory of such files (--file-path)
  agent-skill    Local Agent Skill (--file-path): a folder containing SKILL.md, a SKILL.md file, or a gzip tar
                 skill bundle (.tar.gz, .tgz, .gzip) with SKILL.md at its root, as 'dirctl export --format
                 agent-skill' writes them; see https://agentskills.io/specification
  ai-catalog     Local JSON: one AI Catalog document, or a directory of such files (--file-path); each document becomes
                 one record that stores it as published
  oasf           Local JSON: records already in OASF format, or a directory of such files (--file-path); re-imports --dry-run output

For mcp, a2a, ai-catalog and oasf, --file-path may be a directory, in which case every
*.json file directly inside it is imported. The search is not recursive, and a file that
fails to parse is reported without stopping the rest of the run.

Without --config, <home>/.agntcy/dir/import.config.yaml is used; it is created from
the built-in defaults on first run so it can be edited. The defaults set no
enricher, so skills and domains are filled with --mode auto.

Examples:
  dirctl import --config import.config.yaml
  dirctl import --config import.config.yaml --filter=search=analytics --dry-run --output-dir=./out

  dirctl import --type=mcp-registry --url=https://registry.modelcontextprotocol.io/v0.1
  dirctl import --type=mcp --file-path=./servers.json
  dirctl import --type=a2a --file-path=./agent.json
  dirctl import --type=a2a --file-path=./agent-cards/
  dirctl import --type=agent-skill --file-path=./my-skill
  dirctl import --type=agent-skill --file-path=./SKILL.md
  dirctl import --type=agent-skill --file-path=./skill.gzip
  dirctl import --type=ai-catalog --file-path=./ai-catalog.json

  dirctl import --type=mcp-registry --url=https://registry.modelcontextprotocol.io/v0.1 --sign --key=./cosign.key

  # Nothing set: skills and domains are filled by the local model (--mode auto is the default)
  dirctl import --type agent-skill --file-path skills/release-notes

  # Skills set by hand; domains still filled automatically
  dirctl import --type agent-skill --file-path skills/release-notes \
    --skill software_engineering/code_documentation/project_documentation

  # Nothing is filled automatically and no model is used
  dirctl import --mode static --type mcp --file-path mcp/repo-wiki.json \
    --author "Platform Tools team" \
    --skill software_engineering/code_documentation/api_documentation \
    --domain technology/software_engineering \
    --module '{"name":"external/platform","data":{"owner":"alice@example.com"}}'

  dirctl import --type=mcp --file-path=./servers.json --output=jsonl
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runImport(cmd)
	},
}

func runImport(cmd *cobra.Command) error {
	if err := validateOutputFormat(opts.OutputFormat); err != nil {
		return err
	}

	c, ok := ctxUtils.GetClientFromContext(cmd.Context())
	if !ok {
		return errors.New("failed to get client from context")
	}

	// Without --config, use (and create on first run) the default config file so
	// it can be edited. A failure to write it is not fatal: the built-in
	// defaults are used instead.
	opts.implicitConfigFile = ""

	if opts.ConfigFile == "" {
		path := defaultConfigPath()
		if err := ensureDefaultConfig(path); err != nil {
			cmd.PrintErrf("warning: %v\n", err)
		} else {
			opts.implicitConfigFile = path
		}
	}

	if err := opts.loadConfig(cmd.Flags()); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// Release the OASF extractor (and its remote gRPC connection, if any) resolved
	// for the extractor enricher when the import finishes. It is read at exit
	// because ensureAutoExtractor may replace it.
	defer opts.closeExtractor()

	if err := configureSigning(cmd, c); err != nil {
		return fmt.Errorf("failed to sign record: %w", err)
	}

	if err := opts.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	// Only now, with the invocation known to be valid, download the local model.
	if err := opts.ensureAutoExtractor(cmd); err != nil {
		return err
	}

	if err := checkMCPServerInstalled(opts.Enricher); err != nil {
		return err
	}

	// A SKILL.md or skill bundle file is read as a skill directory.
	cleanup, err := stageSkillInput(&opts.Config)
	if err != nil {
		return err
	}
	defer cleanup()

	impClient := importerClient(c, opts)

	importer, err := factory.Create(cmd.Context(), impClient, opts.Config)
	if err != nil {
		return fmt.Errorf("failed to create importer: %w", err)
	}

	var result *types.ImportResult

	var overlayErr error

	if opts.DryRun {
		before := dryRunFiles(opts.OutputDir)

		result = importer.DryRun(cmd.Context())
		overlayErr = applyOverlayToDryRunDir(result.OutputDir, opts.recordOverlay(), before, result)
	} else {
		result = importer.Run(cmd.Context())
	}

	// printImportResult runs first so the importer's own errors are not hidden by
	// an overlay failure.
	if err := printImportResult(cmd, result); err != nil {
		return err
	}

	if overlayErr != nil {
		return overlayErr
	}

	return writeImportedCIDs(cmd, result.ImportedCIDs)
}

// writeImportedCIDs writes one CID per line when --output-cids is set and the
// import produced CIDs. The confirmation goes to stderr under --output=jsonl,
// so the result stream stays one JSON object per line.
func writeImportedCIDs(cmd *cobra.Command, cids []string) error {
	if opts.OutputCIDFile == "" || len(cids) == 0 {
		return nil
	}

	content := strings.Join(cids, "\n") + "\n"

	if err := os.WriteFile(opts.OutputCIDFile, []byte(content), 0o600); err != nil { //nolint:mnd
		return fmt.Errorf("failed to write CIDs to file: %w", err)
	}

	presenter.PrintSmartf(cmd, "CIDs written to: %s\n", opts.OutputCIDFile)

	return nil
}

// printImportResult writes the human summary, or one JSON object per record when
// --output=jsonl. JSONL replaces the summary: each line is an imported, skipped,
// failed, or previewed record (index, cid, importStatus, error). Decode and fetch
// errors that never became a record, and the dry-run note, go to stderr so the
// JSONL stream stays one object per line, as the CID-file confirmation does.
func printImportResult(cmd *cobra.Command, result *types.ImportResult) error {
	switch opts.OutputFormat {
	case outputFormatJSONL:
		if err := types.WriteImportRecordsJSONL(cmd.OutOrStdout(), result.Records); err != nil {
			return fmt.Errorf("failed to write import results: %w", err)
		}

		printImportNotices(cmd, result, presenter.Errorf)

		return nil
	case outputFormatHuman:
		printSummary(cmd, result)

		return nil
	default:
		return fmt.Errorf("unsupported output format %q", opts.OutputFormat)
	}
}

func printSummary(cmd *cobra.Command, result *types.ImportResult) {
	presenter.Printf(cmd, "\n=== Import Summary ===\n")
	presenter.Printf(cmd, "Total records:   %d\n", result.TotalRecords)
	presenter.Printf(cmd, "Imported:        %d\n", result.ImportedCount)
	presenter.Printf(cmd, "Skipped:         %d\n", result.SkippedCount)
	presenter.Printf(cmd, "Failed:          %d\n", result.FailedCount)

	printImportNotices(cmd, result, presenter.Printf)
}

// printImportNotices writes run-level errors and the dry-run note. These are not
// per-record rows: a failed registry fetch can produce Errors and zero records.
// printf is stdout for the human summary and stderr for JSONL.
func printImportNotices(cmd *cobra.Command, result *types.ImportResult, printf func(*cobra.Command, string, ...any)) {
	const maxErrors = 10

	if len(result.Errors) > 0 {
		printf(cmd, "\n=== Errors ===\n")

		for i, err := range result.Errors {
			if i < maxErrors {
				printf(cmd, "  - %v\n", err)
			}
		}

		if len(result.Errors) > maxErrors {
			printf(cmd, "  ... and %d more errors\n", len(result.Errors)-maxErrors)
		}
	}

	if opts.DryRun {
		printf(cmd, "\nNote: This was a dry run. No records were actually imported.\n")

		if result.OutputDir != "" {
			printf(cmd, "Records saved to directory: %s\n", result.OutputDir)
			printf(cmd, "Each record is written as <cid>.record.json and can be re-imported via dirctl push.\n")
		}
	}
}

// configureSigning sets opts.SignFunc when --sign is set, with the signing
// options resolved once for the whole import.
func configureSigning(cmd *cobra.Command, c signcmd.Signer) error {
	if !opts.Sign {
		return nil
	}

	signRecord, err := signcmd.NewSigner(cmd, c)
	if err != nil {
		return err //nolint:wrapcheck // Wrapped by the caller.
	}

	opts.SignFunc = signRecord

	return nil
}

func importerClient(c *client.Client, o *options) impconfig.ClientInterface {
	over := o.recordOverlay()
	if !over.needed() {
		return c
	}

	return &overlayClient{ClientInterface: c, overlay: over}
}
