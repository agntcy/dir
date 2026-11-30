// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/agntcy/dir-importer/factory"
	"github.com/agntcy/dir-importer/types"
	signcmd "github.com/agntcy/dir/cli/cmd/sign"
	"github.com/agntcy/dir/cli/presenter"
	ctxUtils "github.com/agntcy/dir/cli/util/context"
	"github.com/spf13/cobra"
)

var Command = &cobra.Command{
	Use:   "import",
	Short: "Import MCP, A2A, Agent Skill, OASF, or AI Catalog records into DIR from a registry, file, or directory",
	Long: `Import MCP server, A2A AgentCard, Agent Skill, OASF, or AI Catalog records into DIR. Records are transformed, enriched, optionally
scanned, then pushed. The same pipeline runs for every source.

Import kinds (--type):
  mcp            Local JSON: one MCP server object or a JSON array, or a directory of such files (--file-path)
  mcp-registry   HTTP MCP registry, e.g. v0.1 list API (--url)
  a2a            Local JSON: one A2A AgentCard or an array of cards, or a directory of such files (--file-path)
  agent-skill    Local directory: one Agent Skills folder containing SKILL.md (--file-path); see https://agentskills.io/specification
  oasf           Local JSON: records already in OASF format, or a directory of such files (--file-path); re-imports --dry-run output
  ai-catalog     Local JSON: an AI Catalog document (application/ai-catalog+json), or a directory of such files (--file-path)

For mcp, a2a, oasf and ai-catalog, --file-path may be a directory, in which case every *.json
file directly inside it is imported. The search is not recursive, and a file that
fails to parse is reported without stopping the rest of the run.

An AI Catalog entry becomes one OASF record. Inline module data is copied through.
URL-only entries are rejected and not fetched. Skills and domains restored from
catalog tags are kept; entries without those tags still go through the configured enricher.

Without --config, <home>/.agntcy/dir/import.config.yaml is used; it is created from
the built-in defaults (LLM enricher) on first run so it can be edited.

Examples:
  dirctl import --config import.config.yaml
  dirctl import --config import.config.yaml --filter=search=analytics --dry-run --output-dir=./out

  dirctl import --type=mcp-registry --url=https://registry.modelcontextprotocol.io/v0.1
  dirctl import --type=mcp --file-path=./servers.json
  dirctl import --type=a2a --file-path=./agent.json
  dirctl import --type=a2a --file-path=./agent-cards/
  dirctl import --type=agent-skill --file-path=./my-skill
  dirctl import --type=ai-catalog --file-path=./ai-catalog.json

  dirctl import --type=mcp-registry --url=https://registry.modelcontextprotocol.io/v0.1 --sign --key=./cosign.key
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
	// for the extractor enricher when the import finishes.
	if opts.extractorCloser != nil {
		defer func() { _ = opts.extractorCloser.Close() }()
	}

	if err := configureSigning(cmd, c); err != nil {
		return fmt.Errorf("failed to sign record: %w", err)
	}

	if err := opts.Validate(); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	if err := checkMCPServerInstalled(opts.Enricher); err != nil {
		return err
	}

	importer, err := factory.Create(cmd.Context(), c, opts.Config)
	if err != nil {
		return fmt.Errorf("failed to create importer: %w", err)
	}

	var result *types.ImportResult

	if opts.DryRun {
		result = importer.DryRun(cmd.Context())
	} else {
		result = importer.Run(cmd.Context())
	}

	printSummary(cmd, result)

	if opts.OutputCIDFile != "" && len(result.ImportedCIDs) > 0 {
		content := strings.Join(result.ImportedCIDs, "\n") + "\n"

		if err := os.WriteFile(opts.OutputCIDFile, []byte(content), 0o600); err != nil { //nolint:mnd
			return fmt.Errorf("failed to write CIDs to file: %w", err)
		}

		presenter.Printf(cmd, "CIDs written to: %s\n", opts.OutputCIDFile)
	}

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
