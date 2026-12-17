// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package export

import (
	"github.com/agntcy/dir/cli/cmd/search"
	"github.com/agntcy/dir/cli/internal/artifactfetch"
	"github.com/agntcy/dir/cli/presenter"
)

var opts = &options{}

type options struct {
	Format      string
	OutputFile  string
	OutputDir   string
	Limit       uint32
	AllVersions bool
	Filters     search.Filters
	Artifacts   artifactfetch.Options
}

func init() {
	flags := Command.Flags()
	flags.StringVar(&opts.Format, "format", "", "Export format: agent-skill, a2a, mcp, ai-catalog, mcp-ghcopilot, mcp-claudecode, mcp-cursor (required). For raw OASF records use `dirctl pull`.")
	flags.StringVar(&opts.OutputFile, "output-file", "", "File path to write the exported data (default: stdout)")
	flags.StringVar(&opts.OutputDir, "output-dir", "", "Directory for batch export from search results")
	flags.Uint32Var(&opts.Limit, "limit", 100, "Maximum number of records to export in batch mode") //nolint:mnd
	flags.BoolVar(&opts.AllVersions, "all-versions", false, "Keep all versions in batch export (default: latest per name wins)")

	artifactfetch.AddFlags(flags, &opts.Artifacts)
	search.RegisterFilterFlags(Command, &opts.Filters)
	presenter.AddOutputFlags(Command)
}
