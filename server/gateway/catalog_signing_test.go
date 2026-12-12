// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"crypto/elliptic"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type signedFinder struct {
	catalogv1.UnimplementedAIFinderServiceServer
}

func (signedFinder) GetWellKnownCatalog(context.Context, *catalogv1.GetWellKnownCatalogRequest) (*catalogv1.GetWellKnownCatalogResponse, error) {
	return &catalogv1.GetWellKnownCatalogResponse{Catalog: &catalogv1.AICatalog{
		SpecVersion: "1.0",
		Host:        &catalogv1.HostInfo{DisplayName: "Directory", Identifier: new(testOperatorDID)},
	}}, nil
}

func (signedFinder) GetAgent(context.Context, *catalogv1.GetAgentRequest) (*catalogv1.GetAgentResponse, error) {
	return &catalogv1.GetAgentResponse{Entry: &catalogv1.CatalogEntry{Identifier: "urn:air:example.com:agent"}}, nil
}

// TestGateway_SignsCatalogDocuments runs the real handlers in front of a gRPC
// AI Finder: catalog documents are signed, other responses are not, and the
// signer's DID document is served.
func TestGateway_SignsCatalogDocuments(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	grpcServer := grpc.NewServer()
	catalogv1.RegisterAIFinderServiceServer(grpcServer, signedFinder{})

	go func() { _ = grpcServer.Serve(listener) }()

	t.Cleanup(grpcServer.Stop)

	key, keyPEM := testSigningKey(t, elliptic.P256())
	signer, err := NewCatalogSigner(testOperatorDID, keyPEM, testSignatureLifetime)
	require.NoError(t, err)

	server, err := New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     listener.Addr().String(),
		RegisterHandlers: RegisterAIFinder,
		CatalogSigner:    signer,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	get := func(path string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		server.httpServer.Handler.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusOK, recorder.Code, path)

		return recorder
	}

	catalog := get("/.well-known/ai-catalog.json").Body.Bytes()
	_, valid := verifyCatalogJWS(t, catalog, &key.PublicKey)
	assert.True(t, valid)

	var agent map[string]any
	require.NoError(t, json.Unmarshal(get("/v1/agents/bafy").Body.Bytes(), &agent))
	assert.NotContains(t, agent, "signature")

	did := get("/.well-known/did.json")
	assert.Equal(t, "application/did+json", did.Header().Get("Content-Type"))

	want, err := signer.DIDDocument()
	require.NoError(t, err)
	assert.JSONEq(t, string(want), did.Body.String())
}

// Without a signer the catalog stays unsigned and no DID document is served.
func TestGateway_NoSignerNoDIDDocument(t *testing.T) {
	server, err := New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     "127.0.0.1:1",
		RegisterHandlers: RegisterAIFinder,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/.well-known/did.json", nil)
	server.httpServer.Handler.ServeHTTP(recorder, request)
	assert.NotContains(t, recorder.Header().Get("Content-Type"), "did+json")
}
