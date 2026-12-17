// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package importcmd

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	impconfig "github.com/agntcy/dir-importer/config"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type wellKnownOf struct {
	catalogv1.AIFinderServiceClient

	host string
}

func (w wellKnownOf) GetWellKnownCatalog(context.Context, *catalogv1.GetWellKnownCatalogRequest, ...grpc.CallOption) (*catalogv1.GetWellKnownCatalogResponse, error) {
	return &catalogv1.GetWellKnownCatalogResponse{Catalog: &catalogv1.AICatalog{
		Host: &catalogv1.HostInfo{DisplayName: "AGNTCY Directory", Identifier: &w.host},
	}}, nil
}

// A Directory refuses its own catalog, takes another Directory's, and a publisher's.
func TestRefuseOwnCatalog(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

		return path
	}
	registry := write("registry.json", `{"specVersion":"1.0","host":{"displayName":"AGNTCY Directory","identifier":"https://registry.example"},"entries":[]}`)
	publisher := write("publisher.json", `{"specVersion":"0.9","host":{"displayName":"Acme","identifier":"https://acme.example"},"entries":[]}`)

	own := wellKnownOf{host: "https://registry.example"}
	catalog := func(path string) *impconfig.Config {
		return &impconfig.Config{Type: impconfig.ImportTypeAICatalog, FilePath: path}
	}

	require.ErrorContains(t, refuseOwnCatalog(t.Context(), own, catalog(registry)), "this Directory's own AI Catalog")
	assert.NoError(t, refuseOwnCatalog(t.Context(), wellKnownOf{host: "https://hub.example"}, catalog(registry)))
	assert.NoError(t, refuseOwnCatalog(t.Context(), own, catalog(publisher)))
	require.ErrorContains(t, refuseOwnCatalog(t.Context(), own, catalog(dir)), "registry.json")

	// A dry run pushes nothing, and other import kinds are not catalogs.
	dryRun := catalog(registry)
	dryRun.DryRun = true
	assert.NoError(t, refuseOwnCatalog(t.Context(), own, dryRun))
	assert.NoError(t, refuseOwnCatalog(t.Context(), own, &impconfig.Config{Type: impconfig.ImportTypeA2A, FilePath: registry}))
}
