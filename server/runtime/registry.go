// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

// Package runtime serves agntcy.dir.runtime.v1.DiscoveryService by federating
// over other servers of it, so that a Directory can list the workloads of
// several runtimes without being able to read any of them itself.
package runtime

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	"github.com/agntcy/dir/server/config"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

var logger = logging.Logger("server/runtime")

// provider is one configured discovery service.
type provider struct {
	name   string
	client runtimev1.DiscoveryServiceClient
	conn   *grpc.ClientConn
}

// Registry answers DiscoveryService from a set of providers.
type Registry struct {
	runtimev1.UnimplementedDiscoveryServiceServer

	providers []*provider
}

// NewRegistry dials every configured provider.
//
// A provider whose configuration cannot be used is dropped with a warning rather
// than failing startup: one unusable entry must not take the Directory down, and
// the rest of the fleet is still listable. Only a configuration that names no
// usable provider at all is an error, because a registry that can answer nothing
// would report every runtime as empty.
func NewRegistry(cfgs []config.ProviderConfig) (*Registry, error) {
	seen := make(map[string]struct{}, len(cfgs))
	providers := make([]*provider, 0, len(cfgs))

	for _, cfg := range cfgs {
		p, err := dial(cfg, seen)
		if err != nil {
			logger.Warn("Discovery provider is not usable and is skipped", "provider", cfg.Name, "error", err)

			continue
		}

		seen[strings.ToLower(p.name)] = struct{}{}
		providers = append(providers, p)

		logger.Info("Discovery provider configured", "provider", p.name, "address", cfg.Address, "insecure", cfg.Insecure)
	}

	if len(providers) == 0 {
		return nil, errors.New("no usable discovery provider is configured")
	}

	return &Registry{providers: providers}, nil
}

// dial builds one provider's client. The connection is lazy, so a provider that
// is down when the Directory starts is not an error here; it reports itself when
// a call reaches it.
func dial(cfg config.ProviderConfig, seen map[string]struct{}) (*provider, error) {
	if cfg.Name == "" {
		return nil, errors.New("provider has no name")
	}

	if cfg.Address == "" {
		return nil, errors.New("provider has no address")
	}

	if _, duplicate := seen[strings.ToLower(cfg.Name)]; duplicate {
		return nil, errors.New("another provider already has this name")
	}

	creds, err := transportCredentials(cfg)
	if err != nil {
		return nil, err
	}

	conn, err := grpc.NewClient(cfg.Address, grpc.WithTransportCredentials(creds))
	if err != nil {
		return nil, fmt.Errorf("failed to create client for %s: %w", cfg.Address, err)
	}

	return &provider{name: cfg.Name, client: runtimev1.NewDiscoveryServiceClient(conn), conn: conn}, nil
}

func transportCredentials(cfg config.ProviderConfig) (credentials.TransportCredentials, error) {
	if cfg.Insecure {
		return insecure.NewCredentials(), nil
	}

	tlsConfig := &tls.Config{ServerName: cfg.ServerName, MinVersion: tls.VersionTLS12}

	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA file: %w", err)
		}

		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("CA file %s holds no certificate", cfg.CAFile)
		}

		tlsConfig.RootCAs = pool
	}

	return credentials.NewTLS(tlsConfig), nil
}

// Close releases every provider connection.
func (r *Registry) Close() error {
	var errs error

	for _, p := range r.providers {
		if err := p.conn.Close(); err != nil {
			errs = errors.Join(errs, fmt.Errorf("provider %s: %w", p.name, err))
		}
	}

	return errs
}

// Providers returns the configured provider names, in configuration order.
func (r *Registry) Providers() []string {
	names := make([]string, 0, len(r.providers))
	for _, p := range r.providers {
		names = append(names, p.name)
	}

	return names
}

// ListWorkloads asks every selected provider at once and merges their answers.
//
// The request is forwarded whole, so each provider filters its own workloads
// against its own accepted schema servers rather than having the merge do it
// here with this server's idea of them.
//
// A provider that fails is named in the DegradedProvidersTrailer and does not
// fail the call. The call fails only when no provider answered, which is a
// different thing from every provider being empty.
func (r *Registry) ListWorkloads(req *runtimev1.ListWorkloadsRequest, stream runtimev1.DiscoveryService_ListWorkloadsServer) error {
	selected := r.selected(req.GetProviders())
	if len(selected) == 0 {
		return status.Errorf(codes.InvalidArgument, "no configured provider matches %v", req.GetProviders())
	}

	// The provider filter is answered by asking fewer providers, so it is not part
	// of what a provider is asked.
	forwarded := cloneWithoutProviders(req)

	var (
		sendMu   sync.Mutex
		failedMu sync.Mutex
		failed   []string
		wg       sync.WaitGroup
	)

	for _, p := range selected {
		wg.Go(func() {
			err := p.forward(stream.Context(), forwarded, stream, &sendMu)
			if err == nil {
				return
			}

			logger.Warn("Discovery provider failed to answer", "provider", p.name, "error", err)

			failedMu.Lock()
			defer failedMu.Unlock()

			failed = append(failed, fmt.Sprintf("%s: %s", p.name, rootMessage(err)))
		})
	}

	wg.Wait()

	if len(failed) == len(selected) {
		return status.Errorf(codes.Unavailable, "no discovery provider answered: %s", strings.Join(failed, "; "))
	}

	if len(failed) > 0 {
		stream.SetTrailer(metadata.Pairs(trailerPairs(failed)...))
	}

	return nil
}

// forward streams one provider's workloads onto the merged stream, stamping each
// with the provider it was read from.
//
// The stamp is applied here, by the server that opened the connection, rather
// than trusted from the provider: a provider naming itself is a claim by the
// component whose authority is in question.
func (p *provider) forward(
	ctx context.Context,
	req *runtimev1.ListWorkloadsRequest,
	out runtimev1.DiscoveryService_ListWorkloadsServer,
	sendMu *sync.Mutex,
) error {
	in, err := p.client.ListWorkloads(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to call provider: %w", err)
	}

	for {
		workload, err := in.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
				return nil
			}

			return fmt.Errorf("failed to read from provider: %w", err)
		}

		workload.Provider = p.name

		// gRPC streams take one sender at a time, and every provider shares this one.
		sendMu.Lock()
		err = out.Send(workload)
		sendMu.Unlock()

		if err != nil {
			return fmt.Errorf("failed to forward workload: %w", err)
		}
	}
}

// GetWorkload returns the first workload any provider has under the given ID or
// hostname.
//
// Those names are unique within a runtime but not across providers, so the
// answer names the provider it came from and a caller that cares which one must
// say so with ListWorkloads.
func (r *Registry) GetWorkload(ctx context.Context, req *runtimev1.GetWorkloadRequest) (*runtimev1.Workload, error) {
	type answer struct {
		workload *runtimev1.Workload
		provider string
	}

	answers := make(chan answer, len(r.providers))

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup

	for _, p := range r.providers {
		wg.Go(func() {
			workload, err := p.client.GetWorkload(ctx, req)
			if err != nil || workload == nil {
				return
			}

			answers <- answer{workload: workload, provider: p.name}
		})
	}

	wg.Wait()
	close(answers)

	for a := range answers {
		a.workload.Provider = a.provider

		return a.workload, nil
	}

	return nil, status.Errorf(codes.NotFound, "no provider has a workload with id or hostname %q", req.GetId())
}

// selected returns the providers to ask: those named, or all of them when none
// are named.
func (r *Registry) selected(names []string) []*provider {
	if len(names) == 0 {
		return r.providers
	}

	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[strings.ToLower(name)] = struct{}{}
	}

	var selected []*provider

	for _, p := range r.providers {
		if _, ok := wanted[strings.ToLower(p.name)]; ok {
			selected = append(selected, p)
		}
	}

	return selected
}

func cloneWithoutProviders(req *runtimev1.ListWorkloadsRequest) *runtimev1.ListWorkloadsRequest {
	if req == nil {
		return nil
	}

	forwarded, _ := proto.Clone(req).(*runtimev1.ListWorkloadsRequest)
	forwarded.Providers = nil

	return forwarded
}

func trailerPairs(failed []string) []string {
	pairs := make([]string, 0, len(failed)*2) //nolint:mnd
	for _, f := range failed {
		pairs = append(pairs, runtimev1.DegradedProvidersTrailer, f)
	}

	return pairs
}

// rootMessage is the provider's own message, without the gRPC status prefix, so
// that what reaches the caller reads as a reason rather than as a stack of
// wrappers.
func rootMessage(err error) string {
	if s, ok := status.FromError(errors.Unwrap(err)); ok {
		return s.Message()
	}

	return err.Error()
}
