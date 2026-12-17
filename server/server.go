// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	runtimeserver "github.com/agntcy/dir-runtime/server"
	runtimestoretypes "github.com/agntcy/dir-runtime/store/types"
	catalogv1 "github.com/agntcy/dir/api/catalog/v1"
	eventsv1 "github.com/agntcy/dir/api/events/v1"
	identityv1 "github.com/agntcy/dir/api/identity/v1"
	routingv1 "github.com/agntcy/dir/api/routing/v1"
	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	searchv1 "github.com/agntcy/dir/api/search/v1"
	signv1 "github.com/agntcy/dir/api/sign/v1"
	storev1 "github.com/agntcy/dir/api/store/v1"
	"github.com/agntcy/dir/api/version"
	"github.com/agntcy/dir/server/authn"
	"github.com/agntcy/dir/server/authz"
	"github.com/agntcy/dir/server/config"
	"github.com/agntcy/dir/server/controller"
	"github.com/agntcy/dir/server/events"
	"github.com/agntcy/dir/server/gateway"
	"github.com/agntcy/dir/server/healthcheck"
	"github.com/agntcy/dir/server/ingest"
	"github.com/agntcy/dir/server/metrics"
	grpclogging "github.com/agntcy/dir/server/middleware/logging"
	grpcratelimit "github.com/agntcy/dir/server/middleware/ratelimit"
	grpcrecovery "github.com/agntcy/dir/server/middleware/recovery"
	"github.com/agntcy/dir/server/policy"
	"github.com/agntcy/dir/server/publication"
	"github.com/agntcy/dir/server/routing"
	serverruntime "github.com/agntcy/dir/server/runtime"
	"github.com/agntcy/dir/server/skill"
	"github.com/agntcy/dir/server/store"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/extractor"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"
)

const (
	// bytesToMB is the conversion factor from bytes to megabytes.
	bytesToMB = 1024 * 1024
)

var (
	_      types.API = &Server{}
	logger           = logging.Logger("server")
)

type Server struct {
	options            types.APIOptions
	store              types.StoreAPI
	routing            types.RoutingAPI
	database           types.DatabaseAPI
	policyRegistry     *policy.Registry
	eventService       *events.Service
	authnService       *authn.Service
	authzService       *authz.Service
	publicationService *publication.Service
	health             *healthcheck.Checker
	grpcServer         *grpc.Server
	metricsServer      *metrics.Server
	httpGateway        *gateway.Server
	oasfExtractor      extractor.Extractor
	runtimeRegistry    *serverruntime.Registry
}

// buildConnectionOptions creates gRPC server options for connection management.
// These options configure connection limits, keepalive parameters, and message size limits
// to prevent resource exhaustion and detect dead connections.
//
// Connection management is applied BEFORE all interceptors to ensure limits are enforced
// at the lowest level, protecting all other server components.
func buildConnectionOptions(cfg config.ConnectionConfig) []grpc.ServerOption {
	opts := []grpc.ServerOption{
		// Connection limits - prevent resource monopolization
		grpc.MaxConcurrentStreams(cfg.MaxConcurrentStreams),
		grpc.MaxRecvMsgSize(cfg.MaxRecvMsgSize),
		grpc.MaxSendMsgSize(cfg.MaxSendMsgSize),
		grpc.ConnectionTimeout(cfg.ConnectionTimeout),

		// Keepalive parameters - detect dead connections and rotate aged connections
		grpc.KeepaliveParams(keepalive.ServerParameters{
			MaxConnectionIdle:     cfg.Keepalive.MaxConnectionIdle,
			MaxConnectionAge:      cfg.Keepalive.MaxConnectionAge,
			MaxConnectionAgeGrace: cfg.Keepalive.MaxConnectionAgeGrace,
			Time:                  cfg.Keepalive.Time,
			Timeout:               cfg.Keepalive.Timeout,
		}),

		// Keepalive enforcement policy - prevent client abuse
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             cfg.Keepalive.MinTime,
			PermitWithoutStream: cfg.Keepalive.PermitWithoutStream,
		}),
	}

	logger.Info("Connection management configured",
		"max_concurrent_streams", cfg.MaxConcurrentStreams,
		"max_recv_msg_size_mb", cfg.MaxRecvMsgSize/bytesToMB,
		"max_send_msg_size_mb", cfg.MaxSendMsgSize/bytesToMB,
		"connection_timeout", cfg.ConnectionTimeout,
		"max_connection_idle", cfg.Keepalive.MaxConnectionIdle,
		"max_connection_age", cfg.Keepalive.MaxConnectionAge,
		"keepalive_time", cfg.Keepalive.Time,
		"keepalive_timeout", cfg.Keepalive.Timeout,
	)

	return opts
}

func Run(ctx context.Context, cfg *config.Config) error {
	errCh := make(chan error)

	server, err := New(ctx, cfg)
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}

	// Start server
	if err := server.Start(ctx); err != nil {
		return fmt.Errorf("failed to start server: %w", err)
	}
	defer server.Close(ctx)

	// Wait for deactivation
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)

	select {
	case <-ctx.Done():
		return fmt.Errorf("stopping server due to context cancellation: %w", ctx.Err())
	case sig := <-sigCh:
		return fmt.Errorf("stopping server due to signal: %v", sig)
	case err := <-errCh:
		return fmt.Errorf("stopping server due to error: %w", err)
	}
}

type ServerOptions struct {
	database     types.DatabaseAPI
	runtimeStore runtimestoretypes.StoreReader
}

type ServerOption func(*ServerOptions)

func WithDatabase(database types.DatabaseAPI) ServerOption {
	return func(opts *ServerOptions) {
		opts.database = database
	}
}

// WithRuntimeStore supplies the workloads DiscoveryService serves, and is what
// decides where they come from: a store a co-located discovery writes into, or
// a reader federating over remote providers. Without it the service is not
// registered, however runtime.enabled is set.
func WithRuntimeStore(store runtimestoretypes.StoreReader) ServerOption {
	return func(opts *ServerOptions) {
		opts.runtimeStore = store
	}
}

// resolveGatewayExtractor resolves the OASF extractor for the gateway when the
// HTTP gateway is enabled. It returns the extractor (for the caller to Close on
// shutdown) and the AI Finder option that injects it. When the gateway is
// disabled or resolution fails it returns (nil, nil) — a non-fatal outcome that
// leaves the server running with no extractor, so extractor-backed
// functionality stays unavailable until one is configured. The resolved backend
// is logged.
func resolveGatewayExtractor(cfg *config.Config) (extractor.Extractor, []controller.AIFinderOption) {
	if !cfg.HTTPGateway.Enabled {
		return nil, nil
	}

	extCfg := extractor.Config{
		OASFURL:    cfg.Extractor.OASFURL,
		AssetDir:   cfg.Extractor.AssetDir,
		RemoteAddr: cfg.Extractor.RemoteAddr,
	}

	ext, err := extractor.ResolveExtractor(extCfg)
	if err != nil {
		logger.Warn("OASF extractor unavailable; extractor-backed functionality is disabled until one is configured", "error", err)

		return nil, nil
	}

	if extCfg.RemoteAddr != "" {
		logger.Info("OASF extractor resolved for gateway", "backend", "remote", "address", extCfg.RemoteAddr)
	} else {
		logger.Info("OASF extractor resolved for gateway", "backend", "local", "asset_dir", extCfg.Resolve().AssetDir)
	}

	return ext, []controller.AIFinderOption{controller.WithExtractor(ext)}
}

//nolint:cyclop // This function has been at the limit; refactoring is out of scope.
func New(ctx context.Context, cfg *config.Config, opts ...ServerOption) (*Server, error) {
	logger.Debug("Creating server with config", "config", cfg, "version", version.String())

	var o ServerOptions
	for _, opt := range opts {
		opt(&o)
	}

	// Load options
	options := types.NewOptions(cfg)
	serverOpts := []grpc.ServerOption{}
	clientOpts := []grpc.DialOption{}

	// Add connection management options FIRST (lowest level - applies to all connections)
	// This must be before interceptors to ensure connection limits protect all server components
	connConfig := cfg.Connection.WithDefaults()
	connectionOpts := buildConnectionOptions(connConfig)
	serverOpts = append(serverOpts, connectionOpts...)

	// Add panic recovery interceptors (after connection management, before other interceptors)
	// This prevents server crashes from panics in handlers or other interceptors
	serverOpts = append(serverOpts, grpcrecovery.ServerOptions()...)

	// Add rate limiting interceptors (after recovery, before logging and auth)
	// This protects authentication and other downstream processes from DDoS attacks
	if cfg.RateLimit.Enabled {
		rateLimitOpts, err := grpcratelimit.ServerOptions(&cfg.RateLimit)
		if err != nil {
			return nil, fmt.Errorf("failed to create rate limit interceptors: %w", err)
		}

		serverOpts = append(serverOpts, rateLimitOpts...)

		logger.Info("Rate limiting enabled",
			"global_rps", cfg.RateLimit.GlobalRPS,
			"per_client_rps", cfg.RateLimit.PerClientRPS,
		)
	}

	// Initialize metrics server (if enabled)
	var metricsServer *metrics.Server

	if cfg.Metrics.Enabled {
		metricsServer = metrics.New(cfg.Metrics.Address)

		// Add gRPC metrics interceptors (after recovery/rate limit, before logging)
		// Metrics should capture all requests, independent of logging configuration
		metricsOpts := metrics.ServerOptions()
		serverOpts = append(serverOpts, metricsOpts...)

		logger.Info("Metrics enabled", "address", cfg.Metrics.Address)
	}

	// Add gRPC logging interceptors (after metrics, before auth/authz)
	grpcLogger := logging.Logger("grpc")
	loggingOpts := grpclogging.ServerOptions(grpcLogger, cfg.Logging.Verbose)
	serverOpts = append(serverOpts, loggingOpts...)

	// Create event service first (so other services can emit events)
	eventService := events.New()
	safeEventBus := events.NewSafeEventBus(eventService.Bus())

	// Add event bus to options for other services
	options = options.WithEventBus(safeEventBus)

	// Create APIs
	storeAPI, err := store.New(options) //nolint:staticcheck
	if err != nil {
		return nil, fmt.Errorf("failed to create store: %w", err)
	}

	// Database must be created before routing so the shared ingestion service
	// (used by both the store controller and DHT autosync) can be wired in.
	// The APIs read through servedDB, which applies the enforced content
	// policies; ingestion and the reconciler use databaseAPI, which applies
	// none.
	databaseAPI, err := openDatabase(cfg, o.database)
	if err != nil {
		return nil, err
	}

	// The registry, the resolver that follows policy versions, and the gated
	// view of the database are built together because each needs the others;
	// see wirePolicies.
	policies, err := wirePolicies(ctx, cfg, databaseAPI, metricsServer)
	if err != nil {
		return nil, fmt.Errorf("failed to create policy registry: %w", err)
	}

	servedDB, policyRegistry, enforced := policies.Served, policies.Registry, policies.Enforcement

	// Shared ingestion service: single authoritative path for persisting
	// records/referrers (content store + search index + referrer DB state).
	ingestor := ingest.New(storeAPI, databaseAPI)

	// Every read of one record by CID passes the same gate: the operation
	// policies configured at pull.
	recordGate := policies.Gate

	routingAPI, err := routing.New(ctx, storeAPI, ingestor, policyRegistry, recordGate, options)
	if err != nil {
		return nil, fmt.Errorf("failed to create routing: %w", err)
	}

	// Create authentication service if enabled
	var authnService *authn.Service
	if cfg.Authn.Enabled {
		authnService, err = authn.New(ctx, cfg.Authn)
		if err != nil {
			return nil, fmt.Errorf("failed to create authn service: %w", err)
		}

		//nolint:contextcheck
		serverOpts = append(serverOpts, authnService.GetServerOptions()...)
		clientOpts = append(clientOpts, authnService.GetClientOptions()...)
	}

	var authzService *authz.Service
	if cfg.Authz.Enabled {
		authzService, err = authz.New(ctx, cfg.Authz)
		if err != nil {
			return nil, fmt.Errorf("failed to create authz service: %w", err)
		}

		//nolint:contextcheck
		serverOpts = append(serverOpts, authzService.GetServerOptions()...)
	}

	// Create publication service
	publicationService, err := publication.New(servedDB, recordGate, storeAPI, routingAPI, options)
	if err != nil {
		return nil, fmt.Errorf("failed to create publication service: %w", err)
	}

	// Create a server
	grpcServer := grpc.NewServer(serverOpts...)

	// Create health checker
	healthChecker := healthcheck.New()

	// Register APIs
	eventsv1.RegisterEventServiceServer(grpcServer, controller.NewEventsController(eventService))
	storev1.RegisterStoreServiceServer(grpcServer, controller.NewStoreController(storeAPI, servedDB, ingestor, options.EventBus(), policyRegistry, recordGate))
	routingv1.RegisterRoutingServiceServer(grpcServer, controller.NewRoutingController(routingAPI, storeAPI, publicationService))
	routingv1.RegisterPublicationServiceServer(grpcServer, controller.NewPublicationController(servedDB, options))
	searchv1.RegisterSearchServiceServer(grpcServer, controller.NewSearchController(servedDB, storeAPI))
	storev1.RegisterSyncServiceServer(grpcServer, controller.NewSyncController(servedDB, options))
	signv1.RegisterSignServiceServer(grpcServer, controller.NewSignController(servedDB))
	identityv1.RegisterIdentityServiceServer(grpcServer, controller.NewIdentityController(servedDB, recordGate))

	gwExtractor, aiFinderOpts := resolveGatewayExtractor(cfg)

	catalogv1.RegisterAIFinderServiceServer(grpcServer, controller.NewAIFinderController(routingAPI.GetPeerID(), servedDB, recordGate, cfg.HTTPGateway, storeAPI, aiFinderOpts...))
	registerPolicyAudit(grpcServer, cfg.Authz.Enabled, databaseAPI, storeAPI, enforced)

	runtimeRegistry, err := registerRuntime(grpcServer, cfg.Runtime, o.runtimeStore)
	if err != nil {
		return nil, err
	}

	// Register health service
	healthChecker.Register(grpcServer)

	// Register reflection service
	reflection.Register(grpcServer)

	// Initialize metrics after service registration
	if metricsServer != nil {
		metrics.InitializeMetrics(grpcServer, metricsServer)

		logger.Info("gRPC metrics registered")
	}

	// Build the HTTP gateway sidecar if enabled.
	var httpGateway *gateway.Server

	if cfg.HTTPGateway.Enabled {
		gwCfg := cfg.HTTPGateway.WithDefaults()

		// The gateway dials the gRPC server over loopback, so keep the
		// configured port but force the host to 127.0.0.1.
		_, grpcPort, _ := net.SplitHostPort(cfg.ListenAddress)
		grpcEndpoint := net.JoinHostPort("127.0.0.1", grpcPort)

		httpGateway, err = newHTTPGateway(ctx, gwCfg, grpcEndpoint, clientOpts)
		if err != nil {
			// The extractor's remote gRPC connection is not yet owned by a Server
			// (Close won't run), so release it here to avoid leaking it.
			if gwExtractor != nil {
				_ = gwExtractor.Close()
			}

			return nil, fmt.Errorf("failed to create HTTP gateway: %w", err)
		}

		logger.Info("HTTP gateway configured", "address", gwCfg.ListenAddress, "grpc_endpoint", grpcEndpoint)
	}

	return &Server{
		options:            options,
		store:              storeAPI,
		routing:            routingAPI,
		database:           databaseAPI,
		policyRegistry:     policyRegistry,
		eventService:       eventService,
		authnService:       authnService,
		authzService:       authzService,
		publicationService: publicationService,
		health:             healthChecker,
		grpcServer:         grpcServer,
		metricsServer:      metricsServer,
		httpGateway:        httpGateway,
		oasfExtractor:      gwExtractor,
		runtimeRegistry:    runtimeRegistry,
	}, nil
}

// registerRuntime registers DiscoveryService when it is enabled and a source of
// workloads was supplied.
//
// Both are required rather than either: a server told to serve workloads it has
// no source for would answer every call with an empty list, which reads as "no
// agents are running" rather than as a misconfiguration.
func registerRuntime(grpcServer *grpc.Server, cfg config.RuntimeConfig, store runtimestoretypes.StoreReader) (*serverruntime.Registry, error) {
	if !cfg.Enabled {
		return nil, nil //nolint:nilnil
	}

	// Providers win over a local store: a Directory configured to federate is
	// answering for other people's runtimes, and quietly serving its own instead
	// would be the wrong answer rather than a smaller one.
	if len(cfg.Providers) > 0 {
		registry, err := serverruntime.NewRegistry(cfg.Providers)
		if err != nil {
			return nil, fmt.Errorf("failed to configure discovery providers: %w", err)
		}

		runtimev1.RegisterDiscoveryServiceServer(grpcServer, registry)

		logger.Info("Runtime discovery service registered over providers", "providers", registry.Providers())

		return registry, nil
	}

	if store == nil {
		logger.Warn("Runtime discovery is enabled but no workload source was supplied; DiscoveryService is not registered")

		return nil, nil //nolint:nilnil
	}

	if err := runtimeserver.Register(grpcServer, store, runtimeserver.WithAcceptedSchemaURLs(cfg.OASFSchemaURLs)); err != nil {
		return nil, fmt.Errorf("failed to register runtime discovery service: %w", err)
	}

	logger.Info("Runtime discovery service registered", "oasf_schema_urls", cfg.OASFSchemaURLs)

	return nil, nil //nolint:nilnil
}

func (s Server) GRPCServer() *grpc.Server { return s.grpcServer }

// PolicyRegistry returns the policy registry built at server setup.
// Embedding processes (e.g. the daemon) share it with the reconciler.
func (s Server) PolicyRegistry() *policy.Registry {
	return s.policyRegistry
}

func (s Server) Options() types.APIOptions { return s.options }

func (s Server) Store() types.StoreAPI { return s.store }

func (s Server) Routing() types.RoutingAPI { return s.routing }

func (s Server) Database() types.DatabaseAPI { return s.database }

// EventBus returns the bus the server publishes its events on. Embedding
// processes (e.g. the daemon) share it with the reconciler, which listens for
// records being pushed.
func (s Server) EventBus() *events.EventBus { return s.eventService.Bus() }

// Close gracefully shuts down all server components.
// Complexity is acceptable for cleanup functions with independent service shutdowns.
//
//nolint:cyclop // Cleanup function requires checking each service independently
func (s Server) Close(ctx context.Context) {
	// Stop health check monitoring
	if s.health != nil {
		stopCtx, cancel := context.WithTimeout(ctx, 5*time.Second) //nolint:mnd
		defer cancel()

		if err := s.health.Stop(stopCtx); err != nil {
			logger.Error("Failed to stop health check service", "error", err)
		}
	}

	// Stop event service
	if s.eventService != nil {
		if err := s.eventService.Stop(); err != nil {
			logger.Error("Failed to stop event service", "error", err)
		}
	}

	// Stop metrics server
	if s.metricsServer != nil {
		stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second) //nolint:mnd
		defer cancel()

		if err := s.metricsServer.Stop(stopCtx); err != nil {
			logger.Error("Failed to stop metrics server", "error", err)
		}
	}

	// Stop routing service (closes GossipSub, p2p server, DHT)
	if s.routing != nil {
		if err := s.routing.Stop(); err != nil {
			logger.Error("Failed to stop routing service", "error", err)
		}
	}

	// Stop authn service if running
	if s.authnService != nil {
		if err := s.authnService.Stop(); err != nil {
			logger.Error("Failed to stop authn service", "error", err)
		}
	}

	// Stop authz service if running
	if s.authzService != nil {
		if err := s.authzService.Stop(); err != nil {
			logger.Error("Failed to stop authz service", "error", err)
		}
	}

	// Stop publication service if running
	if s.publicationService != nil {
		if err := s.publicationService.Stop(); err != nil {
			logger.Error("Failed to stop publication service", "error", err)
		}
	}

	// Stop HTTP gateway before grpcServer.GracefulStop to close its loopback conn first.
	if s.httpGateway != nil {
		stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second) //nolint:mnd
		defer cancel()

		if err := s.httpGateway.Stop(stopCtx); err != nil {
			logger.Error("Failed to stop HTTP gateway", "error", err)
		}
	}

	s.grpcServer.GracefulStop()

	// Provider connections are closed after GracefulStop, for the same reason as the
	// extractor below: an in-flight listing is still reading from them until it drains.
	if s.runtimeRegistry != nil {
		if err := s.runtimeRegistry.Close(); err != nil {
			logger.Error("Failed to close discovery providers", "error", err)
		}
	}

	// Release the OASF extractor (closes the remote gRPC connection, if any) after
	// GracefulStop has drained in-flight requests — an in-flight call may still be
	// using it until then.
	if s.oasfExtractor != nil {
		if err := s.oasfExtractor.Close(); err != nil {
			logger.Error("Failed to close OASF extractor", "error", err)
		}
	}
}

// Start launches the gRPC server, metrics, publication service, and health checks.
// It returns immediately after starting background goroutines.
// Use Close to shut down.
func (s Server) Start(ctx context.Context) error {
	// Start metrics server
	if s.metricsServer != nil {
		if err := s.metricsServer.Start(); err != nil {
			return fmt.Errorf("failed to start metrics server: %w", err)
		}

		logger.Info("Metrics server started")
	}

	// Start publication service
	if s.publicationService != nil {
		if err := s.publicationService.Start(ctx); err != nil {
			return fmt.Errorf("failed to start publication service: %w", err)
		}

		logger.Info("Publication service started")
	}

	// Create a listener on TCP port
	listen, err := net.Listen("tcp", s.Options().Config().ListenAddress) //nolint:noctx
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.Options().Config().ListenAddress, err)
	}

	// Add readiness checks
	s.health.AddReadinessCheck("database", s.database.IsReady)
	s.health.AddReadinessCheck("publication", s.publicationService.IsReady)
	s.health.AddReadinessCheck("store", s.store.IsReady)
	s.health.AddReadinessCheck("routing", s.routing.IsReady)

	// Start health check monitoring
	if err := s.health.Start(ctx); err != nil {
		return fmt.Errorf("failed to start health check monitoring: %w", err)
	}

	// Serve gRPC server in the background
	go func() {
		logger.Info("Server starting", "address", s.Options().Config().ListenAddress)

		if err := s.grpcServer.Serve(listen); err != nil {
			logger.Error("Failed to start server", "error", err)
		}
	}()

	// Start the HTTP gateway sidecar when configured.
	if s.httpGateway != nil {
		if err := s.httpGateway.Start(); err != nil {
			return fmt.Errorf("failed to start HTTP gateway: %w", err)
		}
	}

	// Best-effort, non-blocking: a failure here must not block startup.
	go func() {
		if err := skill.Publish(ctx, s.store, s.database, s.policyRegistry); err != nil {
			logger.Warn("Failed to publish DIR skill record", "error", err)
		}
	}()

	return nil
}

// newHTTPGateway builds the HTTP gateway, with the AI Catalog signer when a
// signing key is configured.
func newHTTPGateway(ctx context.Context, cfg config.HTTPGatewayConfig, grpcEndpoint string, dialOpts []grpc.DialOption) (*gateway.Server, error) {
	signer, err := catalogSignerFromConfig(cfg)
	if err != nil {
		return nil, err
	}

	return gateway.New(ctx, gateway.Options{ //nolint:wrapcheck // New wraps it as "failed to create HTTP gateway"
		HTTPAddress:      cfg.ListenAddress,
		GRPCEndpoint:     grpcEndpoint,
		GRPCDialOptions:  dialOpts,
		RegisterHandlers: gateway.RegisterAIFinder,
		CatalogSigner:    signer,
		UIConfig: gateway.UIConfig{
			CatalogTitle: cfg.CatalogTitle,
		},
	})
}

// catalogSignerFromConfig returns the gateway's AI Catalog signer, or nil when
// no signing key is configured.
func catalogSignerFromConfig(cfg config.HTTPGatewayConfig) (*gateway.CatalogSigner, error) {
	if cfg.CatalogSigningKeyFile == "" {
		return nil, nil //nolint:nilnil
	}

	did, err := cfg.OperatorDID()
	if err != nil {
		return nil, fmt.Errorf("catalog signing: %w", err)
	}

	keyPEM, err := os.ReadFile(cfg.CatalogSigningKeyFile)
	if err != nil {
		return nil, fmt.Errorf("read catalog signing key: %w", err)
	}

	signer, err := gateway.NewCatalogSigner(did, keyPEM, cfg.CatalogSignatureLifetime)
	if err != nil {
		return nil, fmt.Errorf("catalog signing: %w", err)
	}

	logger.Info("AI Catalog documents are signed", "signer", did)

	return signer, nil
}
