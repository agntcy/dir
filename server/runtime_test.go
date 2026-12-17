// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"testing"

	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	"github.com/agntcy/dir/server/config"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

const discoveryService = "agntcy.dir.runtime.v1.DiscoveryService"

// emptyWorkloadStore is a workload source with nothing in it: registration is
// what these tests are about, not what gets served.
type emptyWorkloadStore struct{}

func (emptyWorkloadStore) GetWorkload(context.Context, string) (*runtimev1.Workload, error) {
	return nil, nil //nolint:nilnil
}

func (emptyWorkloadStore) ListWorkloadIDs(context.Context) (map[string]struct{}, error) {
	return nil, nil //nolint:nilnil
}

func (emptyWorkloadStore) ListWorkloads(context.Context) ([]*runtimev1.Workload, error) {
	return nil, nil
}

func (emptyWorkloadStore) WatchWorkloads(context.Context, func(*runtimev1.Workload, bool)) error {
	return nil
}

func (emptyWorkloadStore) Close() error { return nil }

func TestRegisterRuntime(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		enabled  bool
		store    bool
		register bool
	}{
		{name: "enabled with a workload source", enabled: true, store: true, register: true},
		{name: "enabled without one", enabled: true, store: false, register: false},
		{name: "disabled", enabled: false, store: true, register: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			grpcServer := grpc.NewServer()

			var store *emptyWorkloadStore
			if tc.store {
				store = &emptyWorkloadStore{}
			}

			// A nil interface rather than a typed nil: WithRuntimeStore is not called
			// at all when nothing supplies workloads.
			var err error
			if store == nil {
				_, err = registerRuntime(grpcServer, config.RuntimeConfig{Enabled: tc.enabled}, nil)
			} else {
				_, err = registerRuntime(grpcServer, config.RuntimeConfig{Enabled: tc.enabled}, store)
			}

			require.NoError(t, err)

			_, registered := grpcServer.GetServiceInfo()[discoveryService]
			require.Equal(t, tc.register, registered)
		})
	}
}

func TestRegisterRuntime_RejectsAnUnusableSchemaURL(t *testing.T) {
	t.Parallel()

	cfg := config.RuntimeConfig{Enabled: true, OASFSchemaURLs: []string{"ftp://schema.example.com"}}

	_, err := registerRuntime(grpc.NewServer(), cfg, &emptyWorkloadStore{})
	require.ErrorContains(t, err, "scheme must be https")
}

// TestRegisterRuntime_ProvidersAreServedInsteadOfTheStore pins which source wins
// when a server is given both: a Directory told to federate answers for the
// runtimes it federates over, not for its own.
func TestRegisterRuntime_ProvidersAreServedInsteadOfTheStore(t *testing.T) {
	t.Parallel()

	cfg := config.RuntimeConfig{
		Enabled:   true,
		Providers: []config.ProviderConfig{{Name: "kind", Address: "127.0.0.1:1", Insecure: true}},
	}

	grpcServer := grpc.NewServer()

	registry, err := registerRuntime(grpcServer, cfg, &emptyWorkloadStore{})
	require.NoError(t, err)
	require.NotNil(t, registry)

	defer registry.Close() //nolint:errcheck

	_, registered := grpcServer.GetServiceInfo()[discoveryService]
	require.True(t, registered)
	require.Equal(t, []string{"kind"}, registry.Providers())
}

// TestRegisterRuntime_FailsWhenNoConfiguredProviderIsUsable keeps a server from
// coming up answering every runtime as empty.
func TestRegisterRuntime_FailsWhenNoConfiguredProviderIsUsable(t *testing.T) {
	t.Parallel()

	cfg := config.RuntimeConfig{
		Enabled:   true,
		Providers: []config.ProviderConfig{{Name: "nameless"}},
	}

	_, err := registerRuntime(grpc.NewServer(), cfg, nil)
	require.ErrorContains(t, err, "no usable discovery provider")
}
