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

var Command = &cobra.Command{
	Use:   "import",
	Short: "Import MCP, A2A, Agent Skill, or OASF records into DIR from a registry, file, or directory",
	Long: `Import MCP server, A2A AgentCard, Agent Skill, or OASF records into DIR. Records are transformed, enriched, optionally
scanned, then pushed. The same pipeline runs for every source.

Import kinds (--type):
  mcp            Local JSON: one MCP server object or a JSON array, or a directory of such files (--file-path)
  mcp-registry   HTTP MCP registry, e.g. v0.1 list API (--url)
  a2a            Local JSON: one A2A AgentCard or an array of cards, or a directory of such files (--file-path)
  agent-skill    Local directory: one Agent Skills folder containing SKILL.md (--file-path); see https://agentskills.io/specification
  oasf           Local JSON: records already in OASF format, or a directory of such files (--file-path); re-imports --dry-run output

For mcp, a2a and oasf, --file-path may be a directory, in which case every *.json
file directly inside it is imported. The search is not recursive, and a file that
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
`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runImport(cmd)
	},
}

func runImport(cmd *cobra.Command) error {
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

	// Print the summary first so the importer's own errors are not hidden by an
	// overlay failure.
	printSummary(cmd, result)

	if overlayErr != nil {
		return overlayErr
	}

	if err := writeImportedCIDs(cmd, result, opts.OutputCIDFile); err != nil {
		return err
	}

	return nil
}

func writeImportedCIDs(cmd *cobra.Command, result *types.ImportResult, path string) error {
	if path == "" || len(result.ImportedCIDs) == 0 {
		return nil
	}

	content := strings.Join(result.ImportedCIDs, "\n") + "\n"

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil { //nolint:mnd
		return fmt.Errorf("failed to write CIDs to file: %w", err)
	}

	presenter.Printf(cmd, "CIDs written to: %s\n", path)

	return nil
}

func printSummary(cmd *cobra.Command, result *types.ImportResult) {
	maxErrors := 10

	presenter.Printf(cmd, "\n=== Import Summary ===\n")
	presenter.Printf(cmd, "Total records:   %d\n", result.TotalRecords)
	presenter.Printf(cmd, "Imported:        %d\n", result.ImportedCount)
	presenter.Printf(cmd, "Skipped:         %d\n", result.SkippedCount)
	presenter.Printf(cmd, "Failed:          %d\n", result.FailedCount)

	if len(result.Errors) > 0 {
		presenter.Printf(cmd, "\n=== Errors ===\n")

		for i, err := range result.Errors {
			if i < maxErrors {
				presenter.Printf(cmd, "  - %v\n", err)
			}
		}

		if len(result.Errors) > maxErrors {
			presenter.Printf(cmd, "  ... and %d more errors\n", len(result.Errors)-maxErrors)
		}
	}

	if opts.DryRun {
		presenter.Printf(cmd, "\nNote: This was a dry run. No records were actually imported.\n")

		if result.OutputDir != "" {
			presenter.Printf(cmd, "Records saved to directory: %s\n", result.OutputDir)
			presenter.Printf(cmd, "Each record is written as <cid>.record.json and can be re-imported via dirctl push.\n")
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
