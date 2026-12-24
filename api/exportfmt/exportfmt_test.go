// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package exportfmt_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	oasfv1alpha1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1alpha1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"github.com/agntcy/oasf-sdk/pkg/translator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"
)

func newTestRecord() *corev1.Record {
	return corev1.New(&oasfv1alpha1.Record{
		Name:          "test-agent",
		SchemaVersion: "v0.5.0",
		Description:   "A test agent for export formatting",
		Version:       "1.0.0",
	})
}

const testA2ARecordJSON = `{
  "schema_version": "1.0.0",
  "name": "test-a2a-agent",
  "version": "1.0.0",
  "description": "A test A2A agent",
  "modules": [
    {
      "name": "integration/a2a",
      "data": {
        "card_data": {
          "name": "test-a2a-agent",
          "description": "A test A2A agent",
          "version": "1.0.0",
          "protocolVersions": ["0.2.6"],
          "supportedInterfaces": [
            {
              "url": "https://example.com/a2a",
              "protocolBinding": "HTTP+JSON"
            }
          ],
          "capabilities": {},
          "defaultInputModes": ["text"],
          "defaultOutputModes": ["text"],
          "skills": [
            {
              "id": "test-skill",
              "name": "Test Skill",
              "description": "A skill for testing"
            }
          ]
        },
        "card_schema_version": "v1.0.0"
      }
    }
  ]
}`

func newA2ATestRecord(t *testing.T) *corev1.Record {
	t.Helper()

	var data structpb.Struct

	require.NoError(t, protojson.Unmarshal([]byte(testA2ARecordJSON), &data))

	return &corev1.Record{Data: &data}
}

const testMCPGHCopilotRecordJSON = `{
  "schema_version": "1.0.0",
  "name": "io.example/code-review-server",
  "version": "1.0.0",
  "description": "MCP server for code review",
  "modules": [
    {
      "name": "integration/mcp",
      "data": {
        "name": "io.example/code-review-server",
        "connections": [
          {
            "type": "stdio",
            "command": "npx",
            "args": ["@example/code-review-server@1.0.0"],
            "env_vars": [
              {
                "name": "API_KEY",
                "description": "API key for authentication"
              }
            ]
          }
        ]
      }
    }
  ]
}`

func newMCPGHCopilotTestRecord(t *testing.T) *corev1.Record {
	t.Helper()

	var data structpb.Struct

	require.NoError(t, protojson.Unmarshal([]byte(testMCPGHCopilotRecordJSON), &data))

	return &corev1.Record{Data: &data}
}

const testSkillMarkdown = `---
name: code-review
description: Review code for bugs and style.
---

Use this skill when users ask for code review.
`

func newSkillTestRecord(t *testing.T) *corev1.Record {
	t.Helper()

	skillInput, err := structpb.NewStruct(map[string]any{
		"skillMarkdown": testSkillMarkdown,
	})
	require.NoError(t, err)

	recordStruct, err := translator.SkillMarkdownToRecord(skillInput)
	require.NoError(t, err)

	return &corev1.Record{Data: recordStruct}
}

func newSkillBundleTestRecord(t *testing.T) *corev1.Record {
	t.Helper()

	skillInput, err := structpb.NewStruct(map[string]any{
		"skillMarkdown": testSkillMarkdown,
		"skillArchive":  skillBundleArchiveBase64(t),
	})
	require.NoError(t, err)

	recordStruct, err := translator.SkillBundleToRecord(skillInput)
	require.NoError(t, err)

	return &corev1.Record{Data: recordStruct}
}

func skillBundleArchiveBase64(t *testing.T) string {
	t.Helper()

	var buf bytes.Buffer

	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	content := []byte(testSkillMarkdown)
	hdr := &tar.Header{Name: "SKILL.md", Mode: 0o600, Size: int64(len(content))}
	require.NoError(t, tw.WriteHeader(hdr))
	_, err := tw.Write(content)
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gzw.Close())

	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestGetFormatter(t *testing.T) {
	t.Run("returns oasf formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("oasf")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns a2a formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("a2a")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns agent-skill formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("agent-skill")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns agent-skill-bundle formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("agent-skill-bundle")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns skill alias formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("skill")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns mcp-ghcopilot formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("mcp-ghcopilot")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns mcp-claudecode formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("mcp-claudecode")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns mcp-cursor formatter", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("mcp-cursor")
		require.NoError(t, err)
		assert.NotNil(t, f)
	})

	t.Run("returns error for unknown format", func(t *testing.T) {
		f, err := exportfmt.GetFormatter("nonexistent")
		assert.Nil(t, f)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported export format")
	})
}

func TestKnownFormats(t *testing.T) {
	formats := exportfmt.KnownFormats()
	assert.Contains(t, formats, "oasf")
	assert.Contains(t, formats, "a2a")
	assert.Contains(t, formats, "agent-skill")
	assert.Contains(t, formats, "agent-skill-bundle")
	assert.Contains(t, formats, "skill")
	assert.Contains(t, formats, "mcp")
	assert.Contains(t, formats, "mcp-ghcopilot")
	assert.Contains(t, formats, "mcp-cursor")
	assert.Contains(t, formats, "mcp-claudecode")
}

func TestOASFFormatter_Format(t *testing.T) {
	f, err := exportfmt.GetFormatter("oasf")
	require.NoError(t, err)

	t.Run("formats a valid record as JSON", func(t *testing.T) {
		record := newTestRecord()

		output, err := f.Format(record)
		require.NoError(t, err)
		assert.NotEmpty(t, output)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(output, &parsed))
		assert.Equal(t, "test-agent", parsed["name"])
		assert.Equal(t, "A test agent for export formatting", parsed["description"])
	})

	t.Run("returns error for record with nil data", func(t *testing.T) {
		record := &corev1.Record{}

		_, err := f.Format(record)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "record contains no data")
	})
}

func TestOASFFormatter_FileExtension(t *testing.T) {
	f, err := exportfmt.GetFormatter("oasf")
	require.NoError(t, err)
	assert.Equal(t, ".json", f.FileExtension())
}

func TestA2AFormatter_Format(t *testing.T) {
	f, err := exportfmt.GetFormatter("a2a")
	require.NoError(t, err)

	t.Run("formats a record with A2A module data", func(t *testing.T) {
		record := newA2ATestRecord(t)

		output, err := f.Format(record)
		require.NoError(t, err)
		assert.NotEmpty(t, output)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(output, &parsed))
		assert.Equal(t, "test-a2a-agent", parsed["name"])
	})

	t.Run("returns error for record with nil data", func(t *testing.T) {
		record := &corev1.Record{}

		_, err := f.Format(record)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "record contains no data")
	})

	t.Run("returns error for record without A2A module data", func(t *testing.T) {
		record := newTestRecord()

		_, err := f.Format(record)
		require.Error(t, err)
		assert.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
	})
}

func TestA2AFormatter_FileExtension(t *testing.T) {
	f, err := exportfmt.GetFormatter("a2a")
	require.NoError(t, err)
	assert.Equal(t, ".json", f.FileExtension())
}

func TestSkillFormatter_Format(t *testing.T) {
	f, err := exportfmt.GetFormatter("agent-skill")
	require.NoError(t, err)

	t.Run("round-trips skill markdown", func(t *testing.T) {
		record := newSkillTestRecord(t)

		output, err := f.Format(record)
		require.NoError(t, err)
		assert.NotEmpty(t, output)
		assert.Contains(t, string(output), "name: code-review")
		assert.Contains(t, string(output), "Review code for bugs and style.")
		assert.Contains(t, string(output), "Use this skill when users ask for code review.")
	})

	t.Run("returns error for record with nil data", func(t *testing.T) {
		record := &corev1.Record{}

		_, err := f.Format(record)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "record contains no data")
	})

	t.Run("returns error for record without skill data", func(t *testing.T) {
		record := newTestRecord()

		_, err := f.Format(record)
		require.Error(t, err)
		assert.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
	})
}

func TestSkillFormatter_FileExtension(t *testing.T) {
	f, err := exportfmt.GetFormatter("agent-skill")
	require.NoError(t, err)
	assert.Equal(t, ".md", f.FileExtension())
}

func TestSkillFormatter_FormatsABundle(t *testing.T) {
	record := newSkillBundleTestRecord(t)
	wantArchive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
	require.NoError(t, err)

	// agent-skill-bundle is an alias of agent-skill.
	for _, name := range []string{"agent-skill", "agent-skill-bundle"} {
		f, err := exportfmt.GetFormatter(name)
		require.NoError(t, err)

		output, err := f.Format(record)
		require.NoError(t, err)
		assert.Equal(t, wantArchive, output, name)
		assert.Equal(t, ".gzip", exportfmt.ExtensionFor(f, output), name)
	}
}

func TestExtensionFor_MarkdownSkill(t *testing.T) {
	f, err := exportfmt.GetFormatter("agent-skill")
	require.NoError(t, err)

	output, err := f.Format(newSkillTestRecord(t))
	require.NoError(t, err)
	assert.Equal(t, ".md", exportfmt.ExtensionFor(f, output))
}

func newMCPArtifactRecord(t *testing.T, artifact map[string]any) *corev1.Record {
	t.Helper()

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.2.0",
		"name":           "io.example/hello",
		"version":        "1.0.0",
		"modules":        []any{map[string]any{"name": "integration/mcp", "artifact": artifact}},
	})
	require.NoError(t, err)

	return &corev1.Record{Data: data}
}

func TestMCPServerFormatter_Format(t *testing.T) {
	f, err := exportfmt.GetFormatter("mcp")
	require.NoError(t, err)
	assert.Equal(t, ".json", f.FileExtension())

	serverJSON := []byte(`{"name":"io.example/hello", "version":"1.0.0", "x-custom":{"a":1}}`)

	t.Run("writes the stored server.json as is", func(t *testing.T) {
		record := newMCPArtifactRecord(t, map[string]any{
			"media_type": "application/mcp-server+json",
			"digest":     "sha256:00",
			"data":       base64.StdEncoding.EncodeToString(serverJSON),
		})

		output, err := f.Format(record)
		require.NoError(t, err)
		// Byte for byte, not merely the same JSON.
		assert.True(t, bytes.Equal(serverJSON, output), "got %s", output)
	})

	t.Run("refuses a linked artifact until it is fetched", func(t *testing.T) {
		record := newMCPArtifactRecord(t, map[string]any{
			"digest": "sha256:00",
			"urls":   []any{"https://example.com/server.json"},
		})

		_, err := f.Format(record)
		require.ErrorIs(t, err, descriptor.ErrNotEmbedded)
	})

	t.Run("refuses a record without the MCP artifact", func(t *testing.T) {
		_, err := f.Format(newTestRecord())
		require.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
	})
}

func TestExtractSkillBundleArchive(t *testing.T) {
	t.Run("extracts gzip tar archive", func(t *testing.T) {
		dir := t.TempDir()
		archive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
		require.NoError(t, err)

		require.NoError(t, exportfmt.ExtractSkillBundleArchive(archive, dir))

		data, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
		require.NoError(t, err)
		assert.Contains(t, string(data), "name: code-review")
	})

	t.Run("rejects path traversal", func(t *testing.T) {
		dir := t.TempDir()

		var buf bytes.Buffer

		gzipWriter := gzip.NewWriter(&buf)
		tarWriter := tar.NewWriter(gzipWriter)
		header := &tar.Header{Name: "../escape.txt", Mode: 0o600, Size: 4, Typeflag: tar.TypeReg}
		require.NoError(t, tarWriter.WriteHeader(header))
		_, err := tarWriter.Write([]byte("evil"))
		require.NoError(t, err)
		require.NoError(t, tarWriter.Close())
		require.NoError(t, gzipWriter.Close())

		err = exportfmt.ExtractSkillBundleArchive(buf.Bytes(), dir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "non-local")
	})
}

func TestSkillMarkdownFromArchive(t *testing.T) {
	archive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
	require.NoError(t, err)

	md, err := exportfmt.SkillMarkdownFromArchive(archive)
	require.NoError(t, err)
	assert.Contains(t, md, "name: code-review")

	plain := []byte("---\nname: plain\ndescription: x\n---\n")
	md, err = exportfmt.SkillMarkdownFromArchive(plain)
	require.NoError(t, err)
	assert.Equal(t, string(plain), md)
}

func TestSkillBundleFiles(t *testing.T) {
	t.Run("lists a bundle's regular files in archive order", func(t *testing.T) {
		var buf bytes.Buffer

		gzw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gzw)

		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: "references/", Mode: 0o755, Typeflag: tar.TypeDir,
		}))

		for _, name := range []string{"SKILL.md", "references/api.md"} {
			content := []byte("body of " + name)
			require.NoError(t, tw.WriteHeader(&tar.Header{
				Name: name, Mode: 0o600, Size: int64(len(content)), Typeflag: tar.TypeReg,
			}))
			_, err := tw.Write(content)
			require.NoError(t, err)
		}

		require.NoError(t, tw.Close())
		require.NoError(t, gzw.Close())

		files, err := exportfmt.SkillBundleFiles(buf.Bytes())
		require.NoError(t, err)
		// The directory entry is not a file, so it is not listed.
		assert.Equal(t, []string{"SKILL.md", filepath.Join("references", "api.md")}, files)
	})

	t.Run("reports the one file a plain SKILL.md artifact extracts to", func(t *testing.T) {
		files, err := exportfmt.SkillBundleFiles([]byte("---\nname: plain\n---\n"))
		require.NoError(t, err)
		assert.Equal(t, []string{"SKILL.md"}, files)
	})

	t.Run("rejects an empty archive", func(t *testing.T) {
		_, err := exportfmt.SkillBundleFiles(nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty")
	})

	t.Run("rejects a bundle with no regular files", func(t *testing.T) {
		var buf bytes.Buffer

		gzw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gzw)
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: "refs/", Mode: 0o755, Typeflag: tar.TypeDir}))
		require.NoError(t, tw.Close())
		require.NoError(t, gzw.Close())

		_, err := exportfmt.SkillBundleFiles(buf.Bytes())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no regular files")
	})

	t.Run("rejects a path that escapes the extraction directory", func(t *testing.T) {
		var buf bytes.Buffer

		gzw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gzw)
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name: "../escape.txt", Mode: 0o600, Size: 0, Typeflag: tar.TypeReg,
		}))
		require.NoError(t, tw.Close())
		require.NoError(t, gzw.Close())

		_, err := exportfmt.SkillBundleFiles(buf.Bytes())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "non-local")
	})
}

func TestSkillBundleMatchesDir(t *testing.T) {
	archive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
	require.NoError(t, err)

	dir := t.TempDir()
	matches, err := exportfmt.SkillBundleMatchesDir(archive, dir)
	require.NoError(t, err)
	assert.False(t, matches)

	require.NoError(t, exportfmt.ExtractSkillBundleArchive(archive, dir))

	matches, err = exportfmt.SkillBundleMatchesDir(archive, dir)
	require.NoError(t, err)
	assert.True(t, matches)
}

func TestSkillBundleMatchesDirRejectsStaleFiles(t *testing.T) {
	archive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, exportfmt.ExtractSkillBundleArchive(archive, dir))

	stale := filepath.Join(dir, "scripts", "removed.sh")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o755))
	require.NoError(t, os.WriteFile(stale, []byte("#!/bin/sh\n"), 0o600))

	matches, err := exportfmt.SkillBundleMatchesDir(archive, dir)
	require.NoError(t, err)
	assert.False(t, matches)
}

func TestExtractSkillBundleArchiveRemovesStaleFiles(t *testing.T) {
	archive, err := base64.StdEncoding.DecodeString(skillBundleArchiveBase64(t))
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, exportfmt.ExtractSkillBundleArchive(archive, dir))

	stale := filepath.Join(dir, "scripts", "removed.sh")
	require.NoError(t, os.MkdirAll(filepath.Dir(stale), 0o755))
	require.NoError(t, os.WriteFile(stale, []byte("#!/bin/sh\n"), 0o600))

	require.NoError(t, exportfmt.ExtractSkillBundleArchive(archive, dir))

	_, err = os.Stat(stale)
	require.True(t, os.IsNotExist(err))

	matches, err := exportfmt.SkillBundleMatchesDir(archive, dir)
	require.NoError(t, err)
	assert.True(t, matches)
}

func TestMCPGHCopilotFormatter_Format(t *testing.T) {
	f, err := exportfmt.GetFormatter("mcp-ghcopilot")
	require.NoError(t, err)

	t.Run("formats a record with MCP module data into GHCopilot config", func(t *testing.T) {
		record := newMCPGHCopilotTestRecord(t)

		output, err := f.Format(record)
		require.NoError(t, err)
		assert.NotEmpty(t, output)

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(output, &parsed))

		servers, ok := parsed["servers"].(map[string]any)
		require.True(t, ok, "output should contain a 'servers' map")
		assert.NotEmpty(t, servers, "servers map should not be empty")

		server, ok := servers["io.example/code-review"].(map[string]any)
		require.True(t, ok, "servers should contain the normalized server name")
		assert.Equal(t, "npx", server["command"])

		inputs, ok := parsed["inputs"].([]any)
		require.True(t, ok, "output should contain an 'inputs' array")
		assert.NotEmpty(t, inputs, "inputs should contain the API_KEY entry")
	})

	t.Run("returns error for record with nil data", func(t *testing.T) {
		record := &corev1.Record{}

		_, err := f.Format(record)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "record contains no data")
	})

	t.Run("returns error for record without MCP module data", func(t *testing.T) {
		record := newTestRecord()

		_, err := f.Format(record)
		require.Error(t, err)
		assert.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
	})
}

func TestMCPGHCopilotFormatter_FileExtension(t *testing.T) {
	f, err := exportfmt.GetFormatter("mcp-ghcopilot")
	require.NoError(t, err)
	assert.Equal(t, ".json", f.FileExtension())
}

func TestContentTypeForExtension(t *testing.T) {
	assert.Equal(t, "application/json", exportfmt.ContentTypeForExtension(".json"))
	assert.Equal(t, "text/markdown", exportfmt.ContentTypeForExtension(".md"))
	assert.Equal(t, "application/gzip", exportfmt.ContentTypeForExtension(".gzip"))
	assert.Equal(t, "application/octet-stream", exportfmt.ContentTypeForExtension(".bin"))
}

func TestA2AFormatter_WritesTheStoredCard(t *testing.T) {
	f, err := exportfmt.GetFormatter("a2a")
	require.NoError(t, err)

	stored := []byte("{ \"name\": \"Echo Agent\",\n  \"url\": \"https://echo.example/a2a\" }\n")

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.2.0",
		"name":           "echo",
		"version":        "1.0.0",
		"modules": []any{map[string]any{
			"name": "integration/a2a",
			"data": map[string]any{"url": "https://echo.example/a2a"},
			"artifact": map[string]any{
				"media_type": "application/a2a-agent-card+json",
				"digest":     "sha256:00",
				"data":       base64.StdEncoding.EncodeToString(stored),
			},
		}},
	})
	require.NoError(t, err)

	output, err := f.Format(&corev1.Record{Data: data})
	require.NoError(t, err)
	// Byte for byte, so the bytes match the artifact's digest.
	assert.True(t, bytes.Equal(stored, output), "got %s", output)
}

func TestAICatalogFormatter_WritesTheStoredCatalog(t *testing.T) {
	f, err := exportfmt.GetFormatter("ai-catalog")
	require.NoError(t, err)
	assert.Equal(t, ".json", f.FileExtension())

	stored := []byte("{\n  \"specVersion\": \"1.0\",\n  \"entries\": []\n}\n")

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.2.0",
		"name":           "catalog",
		"version":        "1.0.0",
		"modules": []any{map[string]any{
			"name": "integration/ai_catalog",
			"data": map[string]any{"spec_version": "1.0"},
			"artifact": map[string]any{
				"media_type": "application/ai-catalog+json",
				"digest":     "sha256:00",
				"data":       base64.StdEncoding.EncodeToString(stored),
			},
		}},
	})
	require.NoError(t, err)

	output, err := f.Format(&corev1.Record{Data: data})
	require.NoError(t, err)
	// Byte for byte, so its digest and its publisher's signature still verify.
	assert.True(t, bytes.Equal(stored, output), "got %s", output)

	_, err = f.Format(newTestRecord())
	require.ErrorIs(t, err, exportfmt.ErrUnsupportedRecord)
}
