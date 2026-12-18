// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/grpc"
)

func noopRegister(context.Context, *runtime.ServeMux, *grpc.ClientConn) error { return nil }

func TestNew_Validation(t *testing.T) {
	tests := []struct {
		name string
		opts Options
	}{
		{
			name: "missing http address",
			opts: Options{GRPCEndpoint: "127.0.0.1:8888", RegisterHandlers: noopRegister},
		},
		{
			name: "missing grpc endpoint",
			opts: Options{HTTPAddress: ":8889", RegisterHandlers: noopRegister},
		},
		{
			name: "missing register handlers",
			opts: Options{HTTPAddress: ":8889", GRPCEndpoint: "127.0.0.1:8888"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, err := New(context.Background(), tt.opts)
			require.Error(t, err)
			assert.Nil(t, server)
		})
	}
}

func TestNew_RegistrationFailure(t *testing.T) {
	wantErr := errors.New("boom")

	server, err := New(context.Background(), Options{
		HTTPAddress:  ":0",
		GRPCEndpoint: "127.0.0.1:8888",
		RegisterHandlers: func(context.Context, *runtime.ServeMux, *grpc.ClientConn) error {
			return wantErr
		},
	})

	require.ErrorIs(t, err, wantErr)
	assert.Nil(t, server)
}

func TestNew_RegisterAIFinder(t *testing.T) {
	// Routes wire up even though the gRPC service is not served yet (lazy conn).
	server, err := New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     "127.0.0.1:8888",
		RegisterHandlers: RegisterAIFinder,
	})
	require.NoError(t, err)
	require.NotNil(t, server)
	t.Cleanup(func() { _ = server.Stop(context.Background()) })
}

func TestStartStop(t *testing.T) {
	server, err := New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     "127.0.0.1:8888",
		RegisterHandlers: noopRegister,
	})
	require.NoError(t, err)

	require.NoError(t, server.Start())
	require.NoError(t, server.Stop(context.Background()))
}

// TestHTTPBodyMarshaler verifies the HttpBody contract New() installs: raw
// bytes verbatim with the supplied Content-Type, JSON fallback otherwise.
func TestHTTPBodyMarshaler(t *testing.T) {
	marshaler := &runtime.HTTPBodyMarshaler{Marshaler: &runtime.JSONPb{}}

	t.Run("returns Data bytes verbatim for HttpBody", func(t *testing.T) {
		body := &httpbody.HttpBody{
			ContentType: "text/markdown; charset=utf-8",
			Data:        []byte("# SKILL.md\n\nhello\n"),
		}

		got, err := marshaler.Marshal(body)
		require.NoError(t, err)
		assert.Equal(t, body.GetData(), got)
	})

	t.Run("uses ContentType from HttpBody", func(t *testing.T) {
		body := &httpbody.HttpBody{
			ContentType: "application/json",
			Data:        []byte("{\"ok\":true}\n"),
		}

		assert.Equal(t, "application/json", marshaler.ContentType(body))
	})

	t.Run("falls back to JSONPb for non-HttpBody messages", func(t *testing.T) {
		assert.Equal(t, "application/json", marshaler.ContentType("not an HttpBody"))
	})
}

type fakeFinder struct {
	catalogv1.UnimplementedAIFinderServiceServer
}

func (fakeFinder) GetWellKnownCatalog(context.Context, *catalogv1.GetWellKnownCatalogRequest) (*catalogv1.GetWellKnownCatalogResponse, error) {
	return &catalogv1.GetWellKnownCatalogResponse{Catalog: &catalogv1.AICatalog{SpecVersion: "1.0"}}, nil
}

func (fakeFinder) GetCatalog(context.Context, *catalogv1.GetCatalogRequest) (*catalogv1.GetCatalogResponse, error) {
	return &catalogv1.GetCatalogResponse{Catalog: &catalogv1.AICatalog{SpecVersion: "1.0"}}, nil
}

func (fakeFinder) GetAgent(context.Context, *catalogv1.GetAgentRequest) (*catalogv1.GetAgentResponse, error) {
	return &catalogv1.GetAgentResponse{Entry: &catalogv1.CatalogEntry{Identifier: "urn:air:example.com:agent"}}, nil
}

// TestCatalogContentType checks the Content-Type of each kind of response
// through the gateway, in front of a gRPC AI Finder.
func TestCatalogContentType(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	grpcServer := grpc.NewServer()
	catalogv1.RegisterAIFinderServiceServer(grpcServer, fakeFinder{})

	go func() { _ = grpcServer.Serve(listener) }()

	t.Cleanup(grpcServer.Stop)

	server, err := New(context.Background(), Options{
		HTTPAddress:      ":0",
		GRPCEndpoint:     listener.Addr().String(),
		RegisterHandlers: RegisterAIFinder,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Stop(context.Background()) })

	for path, want := range map[string]string{
		"/.well-known/ai-catalog.json":                                  "application/ai-catalog+json",
		"/v1/catalog?filter=type%3Dapplication%2Fa2a-agent-card%2Bjson": "application/ai-catalog+json",
		"/v1/agents/bafy": "application/json",
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		server.httpServer.Handler.ServeHTTP(recorder, request)

		require.Equal(t, http.StatusOK, recorder.Code, path)
		assert.Equal(t, want, recorder.Header().Get("Content-Type"), path)
	}
}

func TestWithEntryIdentifiers(t *testing.T) {
	t.Parallel()

	const cid = "baeareic6wmqc2q3ts4n3ihvmpev4se23ckuif6xyceiloe4lml7tlbg7su"

	var got string

	handler := withEntryIdentifiers(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.URL.Path }))

	for path, want := range map[string]string{
		"/v1/agents/urn:air:registry.test:org.agntcy/ref/" + cid + ":a2a":        "/v1/agents/" + cid,
		"/v1/agents/urn:air:registry.test:org.agntcy/ref/" + cid:                 "/v1/agents/" + cid,
		"/v1/agents/" + cid:                                                      "/v1/agents/" + cid,
		"/v1/agents/" + cid + "/export":                                          "/v1/agents/" + cid + "/export",
		"/v1/agents/urn:air:registry.test:org.agntcy/ref/" + cid + ":mcp/export": "/v1/agents/urn:air:registry.test:org.agntcy/ref/" + cid + ":mcp/export",
		"/v1/agents/urn:air:acme.test:weather:mcp":                               "/v1/agents/urn:air:acme.test:weather:mcp",
	} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, path, nil))
		assert.Equal(t, want, got, path)
	}
}
