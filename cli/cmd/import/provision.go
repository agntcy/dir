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
		return o.reloadAutoExtractor(&extractorEnricherFileConfig{
			OASFUrl:    saved.OASFURL,
			AssetDir:   saved.AssetDir,
			RemoteAddr: saved.RemoteAddr,
		})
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

	provisionNow := !extractor.IsProvisioned(cfg)

	if provisionNow {
		presenter.Printf(cmd, "Setting up the local model (~89 MB) in %s.\n", cfg.AssetDir)

		if err := extractor.Provision(cmd.Context(), cfg); err != nil {
			return fmt.Errorf("failed to set up the local model: %w. Run `dirctl init` or retry with --mode static", err)
		}
	}

	// Save the config after a fresh download, and also when the assets were
	// already there but nothing was saved, so later commands find them.
	if provisionNow || saved == nil {
		if err := clientconfig.SaveExtractor("", &clientconfig.Extractor{
			OASFURL:  cfg.OASFURL,
			AssetDir: cfg.AssetDir,
		}); err != nil {
			cmd.PrintErrf("warning: could not save the extractor config: %v\n", err)
		}
	}

	// Resolve from the config chosen above, not from the saved file: saving may
	// have failed, or never have run.
	return o.reloadAutoExtractor(&extractorEnricherFileConfig{OASFUrl: cfg.OASFURL, AssetDir: cfg.AssetDir})
}

func (o *options) reloadAutoExtractor(cfg *extractorEnricherFileConfig) error {
	o.needsAutoProvision = false
	o.Enricher.Extractor = nil

	return o.configureAutoEnricher(o.mergedSkills, o.mergedDomains, cfg)
}
