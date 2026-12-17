// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/agntcy/dir-runtime/discovery"
	discoveryConfig "github.com/agntcy/dir-runtime/discovery/config"
	resolver "github.com/agntcy/dir-runtime/discovery/resolver/config"
	runtimetypes "github.com/agntcy/dir-runtime/discovery/types"
	runtimestore "github.com/agntcy/dir-runtime/store"
	runtimestoretypes "github.com/agntcy/dir-runtime/store/types"
	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	networkinit "github.com/agntcy/dir/cli/cmd/network/init"
	"github.com/agntcy/dir/reconciler/recordevents"
	reconciler "github.com/agntcy/dir/reconciler/service"
	"github.com/agntcy/dir/server"
	ocilib "github.com/agntcy/dir/server/store/oci"
	"github.com/agntcy/dir/utils/logging"
	"github.com/spf13/cobra"
	ocistore "oras.land/oras-go/v2/content/oci"
	"oras.land/oras-go/v2/registry"
)

var logger = logging.Logger("daemon")

var startCmd = &cobra.Command{
	Use:   "start",
	Short: "Start the local directory daemon",
	Long: `Start the gRPC apiserver and reconciler in a single process.

Without --config, <data-dir>/daemon.config.yaml is used; it is created from the
built-in defaults on first start so it can be edited.
When --config is provided, the file is read as the complete configuration.

The daemon blocks until SIGINT or SIGTERM is received.`,
	RunE: runStart,
}

//nolint:cyclop
func runStart(cmd *cobra.Command, _ []string) error {
	// `daemon start` bundles the apiserver and reconciler in-process, so it
	// keeps their stdout logging behavior rather than the stderr default
	// cli.go sets for normal dirctl commands.
	logging.SetDefaultOutput(os.Stdout)

	running, pid, err := readPID()
	if err != nil {
		return err
	}

	if running {
		return fmt.Errorf("daemon already running (pid %d)", pid)
	}

	if err := os.MkdirAll(opts.DataDir, 0o700); err != nil { //nolint:mnd
		return fmt.Errorf("failed to create data directory %s: %w", opts.DataDir, err)
	}

	if opts.ConfigFile == "" {
		if err := ensureDefaultConfig(); err != nil {
			return err
		}
	}

	cfg, err := loadConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if cfg.Server.Routing.KeyPath != "" {
		if err := ensureKeyFile(cfg.Server.Routing.KeyPath); err != nil {
			return fmt.Errorf("failed to ensure peer identity key: %w", err)
		}
	}

	ctx, cancel := context.WithCancel(cmd.Context())
	defer cancel()

	zotCtx := context.Background()

	if cfg.Server.Store.OCI.LocalDir != "" {
		zotCtx = runEmbeddedZot(ctx, cfg.Server.Store.OCI.RegistryAddress, cfg.Server.Store.OCI.LocalDir)

		cfg.Server.Store.OCI.LocalDir = ""
	}

	// Create ephemeral runtime store
	discoveryErrCh := make(chan error, 1)

	var (
		serverOpts   []server.ServerOption
		runtimeStore runtimestoretypes.Store
	)

	// The store is created before the server, which registers DiscoveryService
	// over it. Discovery itself starts after the server exists, so nothing writes
	// workloads into a store that failed to be served.
	// A daemon with providers configured federates over them instead of discovering
	// workloads itself: the providers answer DiscoveryService, so anything local
	// discovery wrote would be served to nobody. A node that wants both can list
	// itself among its own providers.
	if cfg.Runtime.Enabled && len(cfg.Runtime.Providers) > 0 {
		logger.Info("Runtime discovery is federating over providers; local discovery is not started",
			"providers", len(cfg.Runtime.Providers))
	}

	if cfg.Runtime.Enabled && len(cfg.Runtime.Providers) == 0 {
		logger.Info("Runtime discovery enabled, starting services")

		// dir-runtime's stores, adapters and resolvers log through the daemon's logger,
		// so runtime discovery's output has the daemon's format and fields.
		discovery.SetDefaultLogger(logger.With("runtime", "discovery"))

		runtimeStore, err = runtimestore.New(cfg.Runtime.Store)
		if err != nil {
			return fmt.Errorf("failed to create runtime store: %w", err)
		}
		defer runtimeStore.Close()

		cfg.Runtime.InstanceID, err = cfg.Runtime.EffectiveInstanceID(opts.DataDir)
		if err != nil {
			return fmt.Errorf("failed to configure runtime discovery ownership: %w", err)
		}

		logger.Info("Runtime discovery instance selected", "instance_id", cfg.Runtime.InstanceID)

		warnLegacyRuntimeWorkloads(ctx, cfg.Runtime, runtimeStore)

		serverOpts = append(serverOpts, server.WithRuntimeStore(runtimeStore))
	}

	// The daemon is configured under runtime, not server.runtime: one section
	// describes both discovering workloads and serving them. The server is given
	// the part of it that serving takes.
	cfg.Server.Runtime = cfg.Runtime.RuntimeConfig

	// Create API server
	srv, err := server.New(ctx, &cfg.Server, serverOpts...)
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}

	if runtimeStore != nil {
		startRuntimeDiscovery(ctx, cfg.Runtime, cfg.Runtime.EffectiveResolver(cfg.Server.ListenAddress), runtimeStore, discoveryErrCh)
	}

	// Start API server
	if err := srv.Start(ctx); err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}
	defer srv.Close(ctx)

	logger.Info("Server started", "address", cfg.Server.ListenAddress)

	tagLister, err := newTagLister(cfg)
	if err != nil {
		return fmt.Errorf("failed to create OCI tag lister for indexer: %w", err)
	}

	svc, err := reconciler.New(&cfg.Reconciler, srv.Database(), srv.Store(), tagLister, srv.PolicyRegistry(), srv.Routing())
	if err != nil {
		return fmt.Errorf("failed to create reconciler: %w", err)
	}

	// The reconciler shares the server's process, so it hears of a push from
	// the server's event bus and indexes the record without waiting for its
	// interval.
	svc.WatchRecords(recordevents.NewBusSource(srv.EventBus()))

	if err := svc.Start(ctx); err != nil {
		return fmt.Errorf("failed to start reconciler: %w", err)
	}

	defer func() {
		if err := svc.Stop(); err != nil {
			logger.Error("Failed to stop reconciler", "error", err)
		}
	}()

	logger.Info("Reconciler started")

	if err := writePIDFile(); err != nil {
		return fmt.Errorf("failed to write PID file: %w", err)
	}

	defer removePIDFile()

	logger.Info("Daemon ready", "data_dir", opts.DataDir, "config", opts.ConfigFilePath(), "pid", os.Getpid())

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	return waitForShutdown(ctx, sigCh, discoveryErrCh, zotCtx.Done())
}

func warnLegacyRuntimeWorkloads(ctx context.Context, cfg RuntimeConfig, store runtimestoretypes.Store) {
	if cfg.InstanceID == "" {
		return
	}

	workloads, err := store.ListWorkloads(ctx)
	if err != nil {
		logger.Warn("Could not inspect existing runtime workloads for migration", "error", err)

		return
	}

	for _, adapterType := range cfg.EffectiveAdapterTypes() {
		if count := countLegacyWorkloads(workloads, adapterType); count > 0 {
			logger.Warn("Unowned runtime workloads cannot be pruned by this instance",
				"adapter", adapterType, "count", count)
		}
	}
}

func countLegacyWorkloads(workloads []*runtimev1.Workload, adapterType string) int {
	count := 0

	for _, workload := range workloads {
		if workload.GetRuntime() == adapterType && workload.GetAnnotations()[discovery.InstanceAnnotation] == "" {
			count++
		}
	}

	return count
}

// waitForShutdown blocks until the daemon should stop. Runtime discovery failing for
// every adapter is returned as an error, so `dirctl daemon start` exits nonzero and a
// service manager can restart it; the other reasons are a normal shutdown.
func waitForShutdown(ctx context.Context, sigCh <-chan os.Signal, discoveryErrCh <-chan error, zotDone <-chan struct{}) error {
	select {
	case sig := <-sigCh:
		logger.Info("Received signal, shutting down", "signal", sig)
	case err := <-discoveryErrCh:
		logger.Error("Runtime discovery service error", "error", err)

		return err
	case <-zotDone:
		logger.Info("zot context cancelled, shutting down")
	case <-ctx.Done():
		logger.Info("Context cancelled, shutting down")
	}

	return nil
}

// ensureKeyFile generates a persistent Ed25519 identity key if one does not
// already exist at path. Uses the same PKCS#8 PEM format as `dirctl network init`.
func ensureKeyFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("failed to stat key file: %w", err)
	}

	_, pemData, err := networkinit.GenerateED25519OpenSSLKey()
	if err != nil {
		return fmt.Errorf("failed to generate Ed25519 key: %w", err)
	}

	if err := os.WriteFile(path, pemData, 0o600); err != nil { //nolint:mnd
		return fmt.Errorf("failed to write key file: %w", err)
	}

	logger.Info("Generated persistent peer identity key", "path", path)

	return nil
}

// newTagLister returns a registry.TagLister for the reconciler's indexer.
// When a local OCI directory is configured, a local oci.Store is opened.
// Otherwise a remote ORAS repository is created from the OCI config.
func newTagLister(cfg *DaemonConfig) (registry.TagLister, error) {
	if dir := cfg.Server.Store.OCI.LocalDir; dir != "" {
		repo, err := ocistore.New(dir)
		if err != nil {
			return nil, fmt.Errorf("failed to open local OCI store: %w", err)
		}

		return repo, nil
	}

	repo, err := ocilib.NewORASRepository(cfg.Server.Store.OCI)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to remote OCI registry: %w", err)
	}

	return repo, nil
}

// startRuntimeDiscovery runs one discovery per configured runtime, all writing to store.
// A runtime that fails is logged and skipped; errCh receives an error only once every
// runtime has failed, so the daemon keeps running while any discovery does.
func startRuntimeDiscovery(
	ctx context.Context,
	cfg RuntimeConfig,
	resolverCfg resolver.Config,
	store runtimestoretypes.Store,
	errCh chan<- error,
) {
	adapterTypes := cfg.EffectiveAdapterTypes()
	if len(adapterTypes) == 0 {
		errCh <- errors.New("runtime discovery enabled but no runtime adapter configured")

		return
	}

	if ignored := cfg.IgnoredAdapterType(); ignored != "" {
		logger.Warn("runtime.adapter.type is ignored because runtime.adapter_types is set; "+
			"choose runtimes with runtime.adapter_types (DIRECTORY_DAEMON_RUNTIME_ADAPTER_TYPES, comma-separated)",
			"adapter_type", ignored, "adapter_types", adapterTypes)
	}

	var (
		mu     sync.Mutex
		failed int
	)

	for _, adapterType := range adapterTypes {
		adapterCfg := cfg.Adapter
		adapterCfg.Type = runtimetypes.RuntimeType(adapterType)

		go func() {
			logger.Info("Starting runtime discovery", "adapter", adapterType)

			err := discovery.Run(ctx,
				discovery.WithConfig(&discoveryConfig.Config{
					Workers:    discoveryConfig.DefaultWorkers,
					InstanceID: cfg.InstanceID,
					Runtime:    adapterCfg,
					Resolver:   resolverCfg,
				}),
				discovery.WithStore(store),
				discovery.WithLogger(logger.With("runtime", "discovery", "adapter", adapterType)),
			)
			if err == nil || ctx.Err() != nil {
				return
			}

			logger.Error("Runtime discovery failed", "adapter", adapterType, "error", err)

			mu.Lock()
			failed++
			allFailed := failed == len(adapterTypes)
			mu.Unlock()

			if allFailed {
				errCh <- fmt.Errorf("runtime discovery failed for every adapter (last: %s): %w", adapterType, err)
			}
		}()
	}
}
