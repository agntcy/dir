// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agntcy/dir/server/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeSigningKey(t *testing.T, curve elliptic.Curve) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	require.NoError(t, err)

	der, err := x509.MarshalPKCS8PrivateKey(key)
	require.NoError(t, err)

	path := filepath.Join(t.TempDir(), "catalog-signing.pem")
	require.NoError(t, os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600))

	return path
}

func TestCatalogSignerFromConfig(t *testing.T) {
	t.Parallel()

	p256 := writeSigningKey(t, elliptic.P256())
	p384 := writeSigningKey(t, elliptic.P384())
	publicURL := "https://ai-catalog.example"

	tests := []struct {
		name    string
		cfg     config.HTTPGatewayConfig
		wantDID string
		wantErr string
	}{
		{name: "no signing key", cfg: config.HTTPGatewayConfig{CatalogSignatureLifetime: time.Hour, PublicURL: publicURL}},
		{
			name:    "signs as the did:web of public_url",
			cfg:     config.HTTPGatewayConfig{CatalogSignatureLifetime: time.Hour, PublicURL: publicURL, CatalogSigningKeyFile: p256},
			wantDID: "did:web:ai-catalog.example",
		},
		{
			name:    "public_url has no did:web",
			cfg:     config.HTTPGatewayConfig{CatalogSignatureLifetime: time.Hour, PublicURL: "http://localhost:8889", CatalogSigningKeyFile: p256},
			wantErr: "catalog signing: public_url",
		},
		{
			name:    "missing key file",
			cfg:     config.HTTPGatewayConfig{CatalogSignatureLifetime: time.Hour, PublicURL: publicURL, CatalogSigningKeyFile: filepath.Join(t.TempDir(), "missing.pem")},
			wantErr: "read catalog signing key",
		},
		{
			name: "signature lifetime under a second",
			cfg: config.HTTPGatewayConfig{
				CatalogSignatureLifetime: time.Millisecond, PublicURL: publicURL, CatalogSigningKeyFile: p256,
			},
			wantErr: "catalog signing: catalog signature lifetime",
		},
		{
			name:    "not a P-256 key",
			cfg:     config.HTTPGatewayConfig{CatalogSignatureLifetime: time.Hour, PublicURL: publicURL, CatalogSigningKeyFile: p384},
			wantErr: "catalog signing: catalog signing key must be a P-256",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			signer, err := catalogSignerFromConfig(tt.cfg)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)

			if tt.wantDID == "" {
				assert.Nil(t, signer)

				return
			}

			document, err := signer.DIDDocument()
			require.NoError(t, err)

			var did struct {
				ID string `json:"id"`
			}
			require.NoError(t, json.Unmarshal(document, &did))
			assert.Equal(t, tt.wantDID, did.ID)
		})
	}
}

func TestNewHTTPGateway(t *testing.T) {
	t.Parallel()

	cfg := config.HTTPGatewayConfig{
		CatalogSignatureLifetime: time.Hour,
		ListenAddress:            "127.0.0.1:0",
		PublicURL:                "https://ai-catalog.example",
		CatalogSigningKeyFile:    writeSigningKey(t, elliptic.P256()),
	}

	gateway, err := newHTTPGateway(context.Background(), cfg, "127.0.0.1:1", nil)
	require.NoError(t, err)
	require.NotNil(t, gateway)
	require.NoError(t, gateway.Stop(context.Background()))

	cfg.PublicURL = "http://localhost:8889"
	_, err = newHTTPGateway(context.Background(), cfg, "127.0.0.1:1", nil)
	require.ErrorContains(t, err, "catalog signing")
}
