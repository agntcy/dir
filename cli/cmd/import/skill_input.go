// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	impconfig "github.com/agntcy/dir-importer/config"
	"github.com/agntcy/dir/api/exportfmt"
)

// skillFile matches a SKILL.md or a gzip tar skill bundle file name.
var skillFile = regexp.MustCompile(`(?i)\.(md|tar\.gz|tgz|gzip)$`)

// stageSkillInput lets an agent-skill import read a SKILL.md or a gzip tar
// skill bundle, as `dirctl export --format agent-skill` writes them: it unpacks
// the file into a temporary skill directory, points cfg.FilePath at it, and
// returns the function that removes it. Any other import, directory, or path
// that cannot be read, is left as it is.
func stageSkillInput(cfg *impconfig.Config) (func(), error) {
	if info, err := os.Stat(cfg.FilePath); cfg.Type != impconfig.ImportTypeAgentSkill || err != nil || info.IsDir() {
		return func() {}, nil //nolint:nilerr // the importer reports a path it cannot read
	}

	if !skillFile.MatchString(cfg.FilePath) {
		return nil, fmt.Errorf("agent-skill --file-path %s must be a skill directory, a SKILL.md file "+
			"or a gzip tar skill bundle (.tar.gz, .tgz, .gzip)", cfg.FilePath)
	}

	content, err := os.ReadFile(cfg.FilePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read skill file: %w", err)
	}

	tmp, err := os.MkdirTemp("", "dirctl-import-skill-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create a directory for the skill: %w", err)
	}

	cleanup := func() { _ = os.RemoveAll(tmp) }
	dir := filepath.Join(tmp, "skill")

	// A bundle is unpacked; anything else is written as <dir>/SKILL.md.
	if err := exportfmt.ExtractSkillBundleArchive(content, dir); err != nil {
		cleanup()

		return nil, fmt.Errorf("failed to unpack %s: %w", cfg.FilePath, err)
	}

	cfg.FilePath = dir

	return cleanup, nil
}
