// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/agntcy/dir-importer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSkillMarkdown = `---
name: code-review
description: Review code for bugs and style.
---

Use this skill when users ask for code review.
`

const testSkillScript = "#!/bin/sh\necho review\n"

// skillBundle returns a gzip tar archive of the files, in the order given,
// the shape `dirctl export --format agent-skill` writes for a bundled skill.
func skillBundle(t *testing.T, files ...[2]string) []byte {
	t.Helper()

	var buf bytes.Buffer

	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	for _, f := range files {
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name:     f[0],
			Mode:     0o644,
			Size:     int64(len(f[1])),
			Typeflag: tar.TypeReg,
		}))

		_, err := tw.Write([]byte(f[1]))
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())

	return buf.Bytes()
}

func writeFile(t *testing.T, name string, content []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, content, 0o600))

	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	b, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(b)
}

// stage stages path as an agent-skill --file-path.
func stage(path string) (string, func(), error) {
	cfg := config.Config{Type: config.ImportTypeAgentSkill, FilePath: path}
	cleanup, err := stageSkillInput(&cfg)

	return cfg.FilePath, cleanup, err
}

func TestStageSkillInput(t *testing.T) {
	bundle := skillBundle(t,
		[2]string{"SKILL.md", testSkillMarkdown},
		[2]string{"scripts/review.sh", testSkillScript},
	)

	t.Run("a directory is read as it is", func(t *testing.T) {
		dir := t.TempDir()

		got, cleanup, err := stage(dir)
		require.NoError(t, err)

		cleanup()
		assert.Equal(t, dir, got)
		assert.DirExists(t, dir, "cleanup leaves a directory it did not create")
	})

	t.Run("a missing path is left for the importer to report", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing")

		got, cleanup, err := stage(missing)
		require.NoError(t, err)

		cleanup()
		assert.Equal(t, missing, got)
	})

	t.Run("another import type is left as it is", func(t *testing.T) {
		path := writeFile(t, "SKILL.md", []byte(testSkillMarkdown))
		cfg := config.Config{Type: config.ImportTypeMCP, FilePath: path}

		cleanup, err := stageSkillInput(&cfg)
		require.NoError(t, err)

		cleanup()
		assert.Equal(t, path, cfg.FilePath)
	})

	t.Run("a SKILL.md is staged as a skill directory", func(t *testing.T) {
		got, cleanup, err := stage(writeFile(t, "SKILL.md", []byte(testSkillMarkdown)))
		require.NoError(t, err)

		assert.Equal(t, testSkillMarkdown, readFile(t, filepath.Join(got, "SKILL.md")))

		entries, err := os.ReadDir(got)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "only SKILL.md")

		cleanup()
		assert.NoDirExists(t, filepath.Dir(got), "cleanup removes the staged skill")
	})

	for _, name := range []string{"code-review.tar.gz", "code-review.tgz", "code-review.gzip", "skill.TAR.GZ"} {
		t.Run("a bundle "+name+" is unpacked", func(t *testing.T) {
			got, cleanup, err := stage(writeFile(t, name, bundle))
			require.NoError(t, err)

			defer cleanup()

			assert.Equal(t, testSkillMarkdown, readFile(t, filepath.Join(got, "SKILL.md")))
			assert.Equal(t, testSkillScript, readFile(t, filepath.Join(got, "scripts", "review.sh")))
		})
	}

	t.Run("a bundle that escapes its directory is refused", func(t *testing.T) {
		escaping := skillBundle(t,
			[2]string{"SKILL.md", testSkillMarkdown},
			[2]string{"../outside.txt", "x"},
		)

		_, _, err := stage(writeFile(t, "escape.tar.gz", escaping))
		require.ErrorContains(t, err, "non-local tar path")
	})

	t.Run("any other file is refused", func(t *testing.T) {
		_, _, err := stage(writeFile(t, "skill.json", []byte(`{"name":"x"}`)))
		require.ErrorContains(t, err, "must be a skill directory, a SKILL.md file or a gzip tar skill bundle (.tar.gz, .tgz, .gzip)")
	})
}
