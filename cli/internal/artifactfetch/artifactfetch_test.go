// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package artifactfetch

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/agntcy/oasf-sdk/pkg/descriptor"
	"github.com/agntcy/oasf-sdk/pkg/translator"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

// local reaches the test servers, which listen on plain http on loopback.
var local = Options{AllowHTTP: true, AllowPrivate: true}

var skillMD = []byte("---\nname: linked\ndescription: A linked skill.\n---\n# Linked\n")

// serve serves payload and counts the requests.
func serve(t *testing.T, payload []byte) (string, *atomic.Int32) {
	t.Helper()

	var hits atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)

		_, _ = w.Write(payload)
	}))
	t.Cleanup(server.Close)

	return server.URL + "/SKILL.md", &hits
}

// skillRecord returns a record whose skill module links skillMD at url, under
// digest.
func skillRecord(t *testing.T, url, digest string) *corev1.Record {
	t.Helper()

	data, err := structpb.NewStruct(map[string]any{
		"schema_version": "1.2.0",
		"name":           "linked",
		"version":        "1.0.0",
		"modules": []any{map[string]any{
			"name": translator.AgentSkillsModuleName,
			"artifact": map[string]any{
				"media_type": "text/markdown",
				"digest":     digest,
				"size":       len(skillMD),
				"urls":       []any{url},
			},
		}},
	})
	require.NoError(t, err)

	return &corev1.Record{Data: data}
}

func sha(payload []byte) string {
	sum := sha256.Sum256(payload)

	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestEmbed_FetchesTheLinkedSkill(t *testing.T) {
	url, hits := serve(t, skillMD)
	record := skillRecord(t, url, sha(skillMD))

	embedded, err := Embed(t.Context(), local, record, translator.AgentSkillsModuleName)
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())

	formatter, err := exportfmt.GetFormatter(exportfmt.FormatAgentSkill)
	require.NoError(t, err)

	out, err := formatter.Format(embedded)
	require.NoError(t, err)
	assert.Equal(t, skillMD, out)

	// The pulled record is left as it was.
	_, err = formatter.Format(record)
	require.ErrorIs(t, err, descriptor.ErrNotEmbedded)
}

func TestEmbed_FetchesOnlyTheNamedModules(t *testing.T) {
	url, hits := serve(t, skillMD)
	record := skillRecord(t, url, sha(skillMD))

	embedded, err := Embed(t.Context(), local, record, translator.MCPModuleName)
	require.NoError(t, err)
	assert.Same(t, record, embedded)
	assert.Zero(t, hits.Load())
}

func TestEmbed_RefusesBytesThatDoNotMatch(t *testing.T) {
	url, _ := serve(t, []byte("tampered"))

	_, err := Embed(t.Context(), local, skillRecord(t, url, sha(skillMD)), translator.AgentSkillsModuleName)
	require.ErrorIs(t, err, descriptor.ErrSizeMismatch)
}

func TestEmbed_RefusesHTTPAndLocalAddressesByDefault(t *testing.T) {
	url, hits := serve(t, skillMD)

	_, err := Embed(t.Context(), Options{}, skillRecord(t, url, sha(skillMD)), translator.AgentSkillsModuleName)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--allow-http")
	assert.Zero(t, hits.Load())

	// Each flag allows one thing: http to a local address needs both.
	_, err = Embed(t.Context(), Options{AllowHTTP: true}, skillRecord(t, url, sha(skillMD)), translator.AgentSkillsModuleName)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--allow-private")
	assert.NotContains(t, err.Error(), "--allow-http")
	assert.Zero(t, hits.Load())
}

func TestEmbed_RefusesAnArtifactOverMaxSize(t *testing.T) {
	url, hits := serve(t, skillMD)

	_, err := Embed(t.Context(), Options{AllowHTTP: true, AllowPrivate: true, MaxSize: 8}, skillRecord(t, url, sha(skillMD)), translator.AgentSkillsModuleName)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--max-artifact-size")
	assert.Zero(t, hits.Load())
}
