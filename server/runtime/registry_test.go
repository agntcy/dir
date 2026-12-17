// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package runtime_test

import (
	"errors"
	"io"
	"net"
	"sort"
	"testing"

	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	"github.com/agntcy/dir/server/config"
	serverruntime "github.com/agntcy/dir/server/runtime"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// fakeProvider is a discovery service that serves a fixed list of workloads, or
// fails, and records what it was asked.
type fakeProvider struct {
	runtimev1.UnimplementedDiscoveryServiceServer

	workloads []*runtimev1.Workload
	fail      bool
	got       *runtimev1.ListWorkloadsRequest
}

func (f *fakeProvider) ListWorkloads(req *runtimev1.ListWorkloadsRequest, stream runtimev1.DiscoveryService_ListWorkloadsServer) error {
	f.got = req

	if f.fail {
		//nolint:wrapcheck
		return status.Error(codes.Unavailable, "this provider is down")
	}

	for _, w := range f.workloads {
		if err := stream.Send(w); err != nil {
			return err //nolint:wrapcheck
		}
	}

	return nil
}

// serve starts s on a loopback address and returns it.
func serve(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()

	var lc net.ListenConfig

	listener, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := grpc.NewServer()
	register(srv)

	go func() { _ = srv.Serve(listener) }()

	t.Cleanup(srv.Stop)

	return listener.Addr().String()
}

// federation starts the given providers, a registry over them and a client of
// the registry.
func federation(t *testing.T, providers map[string]*fakeProvider) runtimev1.DiscoveryServiceClient {
	t.Helper()

	cfgs := make([]config.ProviderConfig, 0, len(providers))

	for _, name := range sortedKeys(providers) {
		provider := providers[name]
		addr := serve(t, func(s *grpc.Server) { runtimev1.RegisterDiscoveryServiceServer(s, provider) })
		cfgs = append(cfgs, config.ProviderConfig{Name: name, Address: addr, Insecure: true})
	}

	registry, err := serverruntime.NewRegistry(cfgs)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	t.Cleanup(func() { _ = registry.Close() })

	addr := serve(t, func(s *grpc.Server) { runtimev1.RegisterDiscoveryServiceServer(s, registry) })

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("dial registry: %v", err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	return runtimev1.NewDiscoveryServiceClient(conn)
}

// list collects a listing and the degraded providers reported with it.
func list(t *testing.T, client runtimev1.DiscoveryServiceClient, req *runtimev1.ListWorkloadsRequest) ([]*runtimev1.Workload, []string, error) {
	t.Helper()

	var trailer metadata.MD

	stream, err := client.ListWorkloads(t.Context(), req, grpc.Trailer(&trailer))
	if err != nil {
		return nil, nil, err //nolint:wrapcheck
	}

	var workloads []*runtimev1.Workload

	for {
		workload, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return workloads, trailer.Get(runtimev1.DegradedProvidersTrailer), err //nolint:wrapcheck
		}

		workloads = append(workloads, workload)
	}

	return workloads, trailer.Get(runtimev1.DegradedProvidersTrailer), nil
}

func TestListWorkloads_MergesProvidersAndStampsEachWorkload(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{
		"kind": {workloads: []*runtimev1.Workload{{Id: "a"}, {Id: "b"}}},
		"dev":  {workloads: []*runtimev1.Workload{{Id: "c"}}},
	})

	workloads, degraded, err := list(t, client, &runtimev1.ListWorkloadsRequest{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	if len(degraded) != 0 {
		t.Fatalf("no provider failed but %v was reported degraded", degraded)
	}

	stamped := map[string]string{}
	for _, w := range workloads {
		stamped[w.GetId()] = w.GetProvider()
	}

	want := map[string]string{"a": "kind", "b": "kind", "c": "dev"}
	for id, provider := range want {
		if stamped[id] != provider {
			t.Errorf("workload %q came back from provider %q, want %q", id, stamped[id], provider)
		}
	}

	if len(stamped) != len(want) {
		t.Errorf("got %d workloads, want %d: %v", len(stamped), len(want), stamped)
	}
}

func TestListWorkloads_OverridesWhatAProviderClaimsAboutItself(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{
		"kind": {workloads: []*runtimev1.Workload{{Id: "a", Provider: "dev"}}},
	})

	workloads, _, err := list(t, client, &runtimev1.ListWorkloadsRequest{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	if got := workloads[0].GetProvider(); got != "kind" {
		t.Fatalf("the provider's own claim was kept: got %q, want %q", got, "kind")
	}
}

func TestListWorkloads_ADownProviderIsAWarningNotAFailure(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{
		"kind": {workloads: []*runtimev1.Workload{{Id: "a"}}},
		"dev":  {fail: true},
	})

	workloads, degraded, err := list(t, client, &runtimev1.ListWorkloadsRequest{})
	if err != nil {
		t.Fatalf("one provider was down and the call failed: %v", err)
	}

	if len(workloads) != 1 || workloads[0].GetId() != "a" {
		t.Fatalf("the healthy provider's workloads did not come back: %v", workloads)
	}

	if len(degraded) != 1 || degraded[0] != "dev: this provider is down" {
		t.Fatalf("degraded providers were not reported: %v", degraded)
	}
}

func TestListWorkloads_FailsOnlyWhenNoProviderAnswered(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{
		"kind": {fail: true},
		"dev":  {fail: true},
	})

	if _, _, err := list(t, client, &runtimev1.ListWorkloadsRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("every provider was down: got %v, want Unavailable", err)
	}
}

func TestListWorkloads_ForwardsTheFiltersButNotTheProviderFilter(t *testing.T) {
	kind := &fakeProvider{workloads: []*runtimev1.Workload{{Id: "a"}}}
	dev := &fakeProvider{workloads: []*runtimev1.Workload{{Id: "c"}}}
	client := federation(t, map[string]*fakeProvider{"kind": kind, "dev": dev})

	_, _, err := list(t, client, &runtimev1.ListWorkloadsRequest{
		Providers: []string{"KIND"},
		Skills:    []string{"natural_language_processing/*"},
	})
	if err != nil {
		t.Fatalf("list: %v", err)
	}

	if kind.got == nil {
		t.Fatal("the named provider was not asked")
	}

	if dev.got != nil {
		t.Fatalf("a provider that was not named was asked anyway: %v", dev.got)
	}

	if len(kind.got.GetSkills()) != 1 || kind.got.GetSkills()[0] != "natural_language_processing/*" {
		t.Errorf("the skill filter was not forwarded: %v", kind.got.GetSkills())
	}

	if len(kind.got.GetProviders()) != 0 {
		t.Errorf("the provider filter was forwarded to a provider: %v", kind.got.GetProviders())
	}
}

func TestListWorkloads_RejectsAProviderFilterNamingNoConfiguredProvider(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{"kind": {}})

	_, _, err := list(t, client, &runtimev1.ListWorkloadsRequest{Providers: []string{"nowhere"}})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("got %v, want InvalidArgument", err)
	}
}

func TestNewRegistry_SkipsUnusableProvidersAndFailsOnlyWhenNoneAreLeft(t *testing.T) {
	tests := []struct {
		name  string
		cfgs  []config.ProviderConfig
		kept  []string
		fails bool
	}{
		{
			name: "an entry with no address is dropped, the rest survive",
			cfgs: []config.ProviderConfig{
				{Name: "broken", Insecure: true},
				{Name: "kind", Address: "127.0.0.1:1", Insecure: true},
			},
			kept: []string{"kind"},
		},
		{
			name: "a duplicate name is dropped, the first one wins",
			cfgs: []config.ProviderConfig{
				{Name: "kind", Address: "127.0.0.1:1", Insecure: true},
				{Name: "KIND", Address: "127.0.0.1:2", Insecure: true},
			},
			kept: []string{"kind"},
		},
		{
			name:  "a CA file that does not exist drops its provider",
			cfgs:  []config.ProviderConfig{{Name: "kind", Address: "127.0.0.1:1", CAFile: "/nonexistent.pem"}},
			fails: true,
		},
		{
			name:  "nothing configured is an error",
			cfgs:  nil,
			fails: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			registry, err := serverruntime.NewRegistry(test.cfgs)
			if test.fails {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}

			if err != nil {
				t.Fatalf("NewRegistry: %v", err)
			}

			defer registry.Close() //nolint:errcheck

			if got := registry.Providers(); len(got) != len(test.kept) || got[0] != test.kept[0] {
				t.Fatalf("got providers %v, want %v", got, test.kept)
			}
		})
	}
}

// TestNewRegistry_DoesNotNeedAProviderToBeUpYet pins that a provider which is
// down at startup is configured anyway: the Directory must come up without the
// runtimes it federates over.
func TestNewRegistry_DoesNotNeedAProviderToBeUpYet(t *testing.T) {
	registry, err := serverruntime.NewRegistry([]config.ProviderConfig{
		{Name: "down", Address: "127.0.0.1:1", Insecure: true},
	})
	if err != nil {
		t.Fatalf("a provider that is down blocked startup: %v", err)
	}

	defer registry.Close() //nolint:errcheck
}

func TestGetWorkload_AnswersFromWhicheverProviderHasIt(t *testing.T) {
	client := federation(t, map[string]*fakeProvider{
		"kind": {},
		"dev":  {},
	})

	_, err := client.GetWorkload(t.Context(), &runtimev1.GetWorkloadRequest{Id: "missing"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("got %v, want NotFound", err)
	}
}

func sortedKeys(m map[string]*fakeProvider) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}
