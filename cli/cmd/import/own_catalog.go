// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	impconfig "github.com/agntcy/dir-importer/config"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
)

// refuseOwnCatalog stops the import of this Directory's own AI Catalog: one
// whose host is this Directory. Importing it would list the import in the
// Directory's next catalog, which a crawler would import again, and so on.
// Another Directory's catalog is fine: a Directory that indexes catalogs, such
// as the AI Catalog Explorer's, imports them.
//
// Only an ai-catalog import that pushes is checked. Its file path is a file,
// or a directory whose *.json files are imported. When the Directory cannot be
// asked who it is, the import goes on.
func refuseOwnCatalog(ctx context.Context, finder catalogv1.AIFinderServiceClient, cfg *impconfig.Config) error {
	if cfg.Type != impconfig.ImportTypeAICatalog || cfg.DryRun {
		return nil
	}

	hosts := catalogHosts(cfg.FilePath)
	if len(hosts) == 0 {
		return nil
	}

	resp, err := finder.GetWellKnownCatalog(ctx, &catalogv1.GetWellKnownCatalogRequest{})
	if err != nil {
		return nil //nolint:nilerr // Unknown identity: the import is not refused.
	}

	own := resp.GetCatalog().GetHost().GetIdentifier()
	for file, host := range hosts {
		if own != "" && host == own {
			return fmt.Errorf("%s is this Directory's own AI Catalog (host %s): importing it would list the import in that catalog, again on every crawl", file, own)
		}
	}

	return nil
}

// catalogHosts maps each catalog file under path to its host identifier.
func catalogHosts(path string) map[string]string {
	files := []string{path}

	if info, err := os.Stat(path); err == nil && info.IsDir() {
		files, _ = filepath.Glob(filepath.Join(path, "*.json"))
	}

	hosts := map[string]string{}

	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		var doc struct {
			Host struct {
				Identifier string `json:"identifier"`
			} `json:"host"`
		}

		if json.Unmarshal(raw, &doc) == nil && doc.Host.Identifier != "" {
			hosts[file] = doc.Host.Identifier
		}
	}

	return hosts
}
