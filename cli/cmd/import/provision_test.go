// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	clientconfig "github.com/agntcy/dir/client/config"
	"github.com/agntcy/dir/utils/extractor"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newProvisionCommand() (*cobra.Command, *bytes.Buffer) {
	cmd := &cobra.Command{Use: "import"}
	out := &bytes.Buffer{}
	cmd.SetOut(out)
	cmd.SetErr(out)

	return cmd, out
}

func TestEnsureAutoExtractorDoesNothingUnlessPending(t *testing.T) {
	isolateHome(t)

	cmd, out := newProvisionCommand()
	o := &options{}

	require.NoError(t, o.ensureAutoExtractor(cmd))
	assert.Empty(t, out.String())

	saved, err := clientconfig.LoadExtractor("")
	require.NoError(t, err)
	assert.Nil(t, saved, "nothing is saved when nothing is provisioned")
}

// TestEnsureAutoExtractorUsesSavedRemote resolves the extractor from a saved
// remote address without downloading anything.
func TestEnsureAutoExtractorUsesSavedRemote(t *testing.T) {
	isolateHome(t)

	require.NoError(t, clientconfig.SaveExtractor("", &clientconfig.Extractor{RemoteAddr: "localhost:1"}))

	o := &options{needsAutoProvision: true}
	o.mergedSkills = []taxonomyEntryID{{Name: "a/b", ID: 7}}
	t.Cleanup(o.closeExtractor)

	cmd, out := newProvisionCommand()
	require.NoError(t, o.ensureAutoExtractor(cmd))

	assert.False(t, o.needsAutoProvision)
	assert.NotNil(t, o.extractorCloser)
	require.NotNil(t, o.Enricher.Extractor)
	assert.IsType(t, &overrideExtractor{}, o.Enricher.Extractor.Extractor)
	assert.NotContains(t, out.String(), "Setting up the local model")
}

// TestEnsureAutoExtractorSavesConfigForExistingAssets covers assets that are
// already on disk while nothing was saved: the config is written (so later
// commands find the assets) and the extractor is resolved from the config chosen
// here, not from the still-empty saved file, which used to fail with "not
// configured".
func TestEnsureAutoExtractorSavesConfigForExistingAssets(t *testing.T) {
	isolateHome(t)

	assetDir := extractor.DefaultAssetDir()
	require.NoError(t, os.MkdirAll(assetDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(assetDir, "manifest.json"), []byte("{}"), 0o600))

	saved, err := clientconfig.LoadExtractor("")
	require.NoError(t, err)
	require.Nil(t, saved)

	o := &options{needsAutoProvision: true}
	t.Cleanup(o.closeExtractor)

	cmd, out := newProvisionCommand()
	err = o.ensureAutoExtractor(cmd)

	// The fake manifest is not a real model, so loading it fails. The failure
	// must come from loading those assets, not from the missing saved config.
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "not configured")
	assert.NotContains(t, out.String(), "Setting up the local model", "existing assets are not downloaded again")

	saved, err = clientconfig.LoadExtractor("")
	require.NoError(t, err)
	require.NotNil(t, saved, "the config for the existing assets is saved")
	assert.Equal(t, assetDir, saved.AssetDir)
}
