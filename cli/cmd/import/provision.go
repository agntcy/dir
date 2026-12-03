// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"fmt"

	"github.com/agntcy/dir/cli/presenter"
	clientconfig "github.com/agntcy/dir/client/config"
	extractor "github.com/agntcy/dir/utils/extractor"
	"github.com/spf13/cobra"
)

// ensureAutoExtractor provisions the local OASF model when --mode auto needs
// it, then resolves the extractor. --mode static and --mode llm never download.
func (o *options) ensureAutoExtractor(cmd *cobra.Command) error {
	if !o.needsAutoProvision {
		return nil
	}

	saved, err := clientconfig.LoadExtractor("")
	if err != nil {
		return fmt.Errorf("load extractor config: %w", err)
	}

	if saved != nil && saved.RemoteAddr != "" {
		return o.reloadAutoExtractor()
	}

	cfg := extractor.Config{
		OASFURL:  extractor.DefaultOASFURL,
		AssetDir: extractor.DefaultAssetDir(),
	}
	if saved != nil {
		if saved.OASFURL != "" {
			cfg.OASFURL = saved.OASFURL
		}

		if saved.AssetDir != "" {
			cfg.AssetDir = saved.AssetDir
		}
	}

	if extractor.IsProvisioned(cfg) {
		return o.reloadAutoExtractor()
	}

	presenter.Printf(cmd, "Setting up the local model (~89 MB) in %s.\n", cfg.AssetDir)

	if err := extractor.Provision(cmd.Context(), cfg); err != nil {
		return fmt.Errorf("failed to set up the local model: %w. Run `dirctl init` or retry with --mode static", err)
	}

	if err := clientconfig.SaveExtractor("", &clientconfig.Extractor{
		OASFURL:  cfg.OASFURL,
		AssetDir: cfg.AssetDir,
	}); err != nil {
		cmd.PrintErrf("warning: provisioned the model but could not save its config: %v\n", err)
	}

	return o.reloadAutoExtractor()
}

func (o *options) reloadAutoExtractor() error {
	o.needsAutoProvision = false
	o.Enricher.Extractor = nil

	if o.extractorCloser != nil {
		_ = o.extractorCloser.Close()
		o.extractorCloser = nil
	}

	if err := o.configureAutoEnricher(o.mergedSkills, o.mergedDomains); err != nil {
		return err
	}

	if o.needsAutoProvision {
		return fmt.Errorf("local model was provisioned but could not be loaded; run `dirctl init` or pass --mode static")
	}

	return nil
}
