// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	authn "github.com/agntcy/dir/server/authn/config"
	authz "github.com/agntcy/dir/server/authz/config"
	dbconfig "github.com/agntcy/dir/server/database/config"
	events "github.com/agntcy/dir/server/events/config"
	ratelimitconfig "github.com/agntcy/dir/server/middleware/ratelimit/config"
	policy "github.com/agntcy/dir/server/policy/config"
	publication "github.com/agntcy/dir/server/publication/config"
	routing "github.com/agntcy/dir/server/routing/config"
	store "github.com/agntcy/dir/server/store/config"
	oci "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/utils/env"
	"github.com/agntcy/dir/utils/logging"
	"github.com/mitchellh/mapstructure"
	"github.com/spf13/viper"
)

const (
	// Config params.

	DefaultEnvPrefix  = "DIRECTORY_SERVER"
	DefaultConfigName = "server.config"
	DefaultConfigType = "yml"
	DefaultConfigPath = "/etc/agntcy/dir"

	// API configuration.

	DefaultListenAddress = "0.0.0.0:8888"

	// Connection management configuration.
	// These defaults are based on production gRPC best practices and provide
	// a balance between resource efficiency and connection stability.

	// DefaultMaxConcurrentStreams limits concurrent RPC streams per connection.
	// This prevents a single connection from monopolizing server resources.
	// Value: 1000 is industry standard, sufficient for most clients.
	DefaultMaxConcurrentStreams = 1000

	// DefaultMaxRecvMsgSize limits maximum received message size (4 MB).
	// Protects against memory exhaustion from large messages.
	// Value: 4 MB covers 99% of OCI artifacts and metadata.
	DefaultMaxRecvMsgSize = 4 * 1024 * 1024

	// DefaultMaxSendMsgSize limits maximum sent message size (4 MB).
	// Value: 4 MB matches receive limit for consistency.
	DefaultMaxSendMsgSize = 4 * 1024 * 1024

	// DefaultConnectionTimeout limits time for connection establishment (120 seconds).
	// Prevents hanging connection attempts from slow clients.
	// Value: 2 minutes allows for slow networks without wasting resources.
	DefaultConnectionTimeout = 120 * time.Second

	// DefaultMaxConnectionIdle closes idle connections after this duration (15 minutes).
	// An idle connection has no active RPC streams.
	// Value: 15 minutes balances resource cleanup vs connection churn.
	DefaultMaxConnectionIdle = 15 * time.Minute

	// DefaultMaxConnectionAge forces connection rotation after this duration (30 minutes).
	// Prevents long-lived connections from accumulating issues.
	// Value: 30 minutes ensures regular TLS session rotation for security.
	DefaultMaxConnectionAge = 30 * time.Minute

	// DefaultMaxConnectionAgeGrace is grace period after MaxConnectionAge (5 minutes).
	// Allows inflight RPCs to complete before force-closing connection.
	// Value: 5 minutes provides sufficient time for most operations.
	DefaultMaxConnectionAgeGrace = 5 * time.Minute

	// DefaultKeepaliveTime is interval for sending keepalive pings (5 minutes).
	// Detects dead connections when client crashes or network partitions.
	// Value: 5 minutes detects issues fast without excessive traffic.
	DefaultKeepaliveTime = 5 * time.Minute

	// DefaultKeepaliveTimeout is wait time for keepalive ping response (1 minute).
	// Connection is closed if no pong received within this timeout.
	// Value: 1 minute allows for network delays without long waits.
	DefaultKeepaliveTimeout = 1 * time.Minute

	// DefaultMinTime is minimum time between client keepalive pings (1 minute).
	// Prevents clients from abusing keepalive by sending excessive pings.
	// Value: 1 minute prevents abuse while allowing reasonable client detection.
	DefaultMinTime = 1 * time.Minute

	// DefaultPermitWithoutStream allows keepalive pings without active streams.
	// Enables clients to detect dead connections even when idle.
	// Value: true provides better connection health detection.
	DefaultPermitWithoutStream = true

	// Metrics configuration.

	// DefaultMetricsEnabled enables Prometheus metrics collection.
	DefaultMetricsEnabled = true

	// DefaultMetricsAddress is the default listen address for the metrics HTTP server.
	DefaultMetricsAddress = ":9090"

	// HTTP gateway (grpc-gateway) configuration.

	// DefaultHTTPGatewayEnabled controls whether the REST gateway runs by default.
	DefaultHTTPGatewayEnabled = false

	// DefaultHTTPGatewayAddress is the default gateway listen address.
	DefaultHTTPGatewayAddress = ":8889"

	// DefaultHTTPGatewayPublicURL is the default public base URL for the gateway.
	DefaultHTTPGatewayPublicURL = "http://localhost:8889"

	// DefaultHTTPGatewayCatalogTitle is the default AI Catalog UI title.
	DefaultHTTPGatewayCatalogTitle = "AI Catalog"

	// DefaultCatalogSignatureLifetime is how long a signed AI Catalog document
	// stays verifiable after the gateway serves it.
	DefaultCatalogSignatureLifetime = 24 * time.Hour
)

var logger = logging.Logger("config")

type Config struct {
	// API configuration
	ListenAddress string `json:"listen_address,omitempty" mapstructure:"listen_address"`

	// Logging configuration
	Logging LoggingConfig `json:"logging" mapstructure:"logging"`

	// Connection management configuration
	Connection ConnectionConfig `json:"connection" mapstructure:"connection"`

	// Rate limiting configuration
	RateLimit ratelimitconfig.Config `json:"ratelimit" mapstructure:"ratelimit"`

	// Authn configuration (JWT or X.509 authentication)
	Authn authn.Config `json:"authn" mapstructure:"authn"`

	// Authz configuration
	Authz authz.Config `json:"authz" mapstructure:"authz"`

	// Policy holds the policies that produce a verdict per record, the
	// policies that decide at an operation, the directory named OPA files
	// are loaded from, and how reads enforce the verdicts.
	Policy policy.Config `json:"policy" mapstructure:"policy"`

	// Store configuration
	Store store.Config `json:"store" mapstructure:"store"`

	// Routing configuration
	Routing routing.Config `json:"routing" mapstructure:"routing"`

	// Database configuration
	Database dbconfig.Config `json:"database" mapstructure:"database"`

	// Sync configuration
	Sync SyncConfig `json:"sync" mapstructure:"sync"`

	// Publication configuration
	Publication publication.Config `json:"publication" mapstructure:"publication"`

	// Events configuration
	Events events.Config `json:"events" mapstructure:"events"`

	// Metrics configuration
	Metrics MetricsConfig `json:"metrics" mapstructure:"metrics"`

	// HTTPGateway exposes the gRPC services over HTTP/JSON via grpc-gateway.
	HTTPGateway HTTPGatewayConfig `json:"http_gateway,omitzero" mapstructure:"http_gateway"`

	// Extractor configures the OASF taxonomy extractor available to the gateway.
	// Only consulted when the HTTP gateway is enabled.
	Extractor ExtractorConfig `json:"extractor,omitzero" mapstructure:"extractor"`

	// Runtime configures the runtime discovery service this server exposes.
	Runtime RuntimeConfig `json:"runtime,omitzero" mapstructure:"runtime"`
}

// RuntimeConfig configures serving agntcy.dir.runtime.v1.DiscoveryService: the
// workloads running the agents this Directory holds records for.
//
// Only what serving takes. Where the workloads are read from is the caller's to
// supply, through server.WithRuntimeStore, because a process that also discovers
// them configures far more than a process that only serves them — adapters, an
// ownership ID, a resolver — none of which this server has any use for.
type RuntimeConfig struct {
	// Enabled toggles the discovery service. Without a workload source supplied by
	// the caller it stays unregistered regardless.
	Enabled bool `json:"enabled,omitempty" mapstructure:"enabled"`

	// OASFSchemaURLs are the OASF schema servers whose A2A card extensions are read
	// when filtering workloads by agent. Defaults to runtimev1.DefaultOASFSchemaURL.
	OASFSchemaURLs []string `json:"oasf_schema_urls,omitempty" mapstructure:"oasf_schema_urls"`

	// Providers are the discovery services this server federates over, each serving
	// the workloads of one runtime it can see. When any are configured they are the
	// source of workloads, in place of a store supplied by the caller.
	//
	// Adding a cluster is adding an entry here. Nothing about a provider needs to be
	// a dir-runtime server: anything serving DiscoveryService can be one.
	Providers []ProviderConfig `json:"providers,omitempty" mapstructure:"providers"`
}

// ProviderConfig is one discovery service to federate over.
type ProviderConfig struct {
	// Name identifies the provider, and is recorded on every workload read from it.
	// It must be unique and is the value --provider filters on.
	Name string `json:"name" mapstructure:"name"`

	// Address is the provider's gRPC address, e.g. "dir-runtime-kind:8080".
	Address string `json:"address" mapstructure:"address"`

	// Insecure dials the provider in plaintext. Only for a provider reached over a
	// network the deployment itself restricts, e.g. one in the same cluster behind a
	// NetworkPolicy.
	Insecure bool `json:"insecure,omitempty" mapstructure:"insecure"`

	// CAFile verifies the provider against this PEM bundle instead of the system
	// roots. Optional.
	CAFile string `json:"ca_file,omitempty" mapstructure:"ca_file"`

	// ServerName overrides the name verified in the provider's certificate, for a
	// provider dialled by an address its certificate does not name. Optional.
	ServerName string `json:"server_name,omitempty" mapstructure:"server_name"`
}

// AdvertisedOCIAddress returns the OCI endpoint this node advertises to peers
// over routing, as the scheme-less registry/repository value carried in the
// "/oci/<addr>" multiaddr. routing.directory_oci_address wins when set;
// otherwise it is derived from store.oci.advertised_registry_address so the
// public endpoint only has to be configured once. Empty means this node
// advertises no OCI address.
func (c *Config) AdvertisedOCIAddress() string {
	if c.Routing.DirectoryOCIAddress != "" {
		return c.Routing.DirectoryOCIAddress
	}

	return c.Store.OCI.GetAdvertisedRepositoryURL()
}

// HTTPGatewayConfig configures the in-process grpc-gateway sidecar.
// It is disabled by default.
type HTTPGatewayConfig struct {
	// Enabled toggles the HTTP gateway sidecar.
	Enabled bool `json:"enabled,omitempty" mapstructure:"enabled"`

	// ListenAddress is the HTTP gateway listen address (e.g. ":8889").
	ListenAddress string `json:"listen_address,omitempty" mapstructure:"listen_address"`

	// PublicURL is the public base URL for the gateway (e.g. "https://api.example.com").
	PublicURL string `json:"public_url,omitempty" mapstructure:"public_url"`

	// CatalogTitle is the display name shown in the embedded AI Catalog UI.
	CatalogTitle string `json:"catalog_title,omitempty" mapstructure:"catalog_title"`

	// CatalogSigningKeyFile is a PEM file with a P-256 private key. When set,
	// the gateway signs every AI Catalog document it serves as the catalog
	// operator, the did:web of PublicURL, and serves that DID's document at
	// /.well-known/did.json.
	CatalogSigningKeyFile string `json:"catalog_signing_key_file,omitempty" mapstructure:"catalog_signing_key_file"`

	// CatalogSignatureLifetime is how long a signed AI Catalog document stays
	// verifiable: each signature's expiresAt is this long after its issuedAt,
	// so an old copy of the catalog stops verifying.
	CatalogSignatureLifetime time.Duration `json:"catalog_signature_lifetime,omitempty" mapstructure:"catalog_signature_lifetime"`
}

// OperatorDID is the root did:web of PublicURL, which signs the catalog when
// CatalogSigningKeyFile is set. AI Catalog's did:web profile requires an https
// URL whose host is a lowercase domain name without a port, and a root DID: a
// path would be dropped, while the DID document is served at the gateway's own
// root.
func (c HTTPGatewayConfig) OperatorDID() (string, error) {
	u, err := url.Parse(c.PublicURL)
	if err != nil {
		return "", fmt.Errorf("parse public_url: %w", err)
	}

	host := u.Hostname()
	if u.Scheme != "https" || u.Port() != "" || host == "" || host != strings.ToLower(host) || net.ParseIP(host) != nil ||
		strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("public_url %q must be https with a lowercase domain name, no port and no path to sign the catalog as did:web", c.PublicURL)
	}

	return "did:web:" + host, nil
}

// WithDefaults returns a copy with empty fields filled from package defaults.
func (c HTTPGatewayConfig) WithDefaults() HTTPGatewayConfig {
	out := c

	if out.ListenAddress == "" {
		out.ListenAddress = DefaultHTTPGatewayAddress
	}

	if out.PublicURL == "" {
		out.PublicURL = DefaultHTTPGatewayPublicURL
	}

	if strings.TrimSpace(out.CatalogTitle) == "" {
		out.CatalogTitle = DefaultHTTPGatewayCatalogTitle
	}

	if out.CatalogSignatureLifetime == 0 {
		out.CatalogSignatureLifetime = DefaultCatalogSignatureLifetime
	}

	return out
}

// ExtractorConfig configures the OASF taxonomy extractor for the gateway's
// natural-language search. When RemoteAddr is set the gateway dials that gRPC
// OASF-SDK server; otherwise it loads locally-provisioned assets under AssetDir.
type ExtractorConfig struct {
	// RemoteAddr is a gRPC OASF-SDK server address (e.g. "oasf-sdk:5000").
	// Empty selects the local in-process backend loaded from AssetDir.
	RemoteAddr string `json:"remote_addr,omitempty" mapstructure:"remote_addr"`

	// AssetDir is the local extractor asset directory. Empty uses the oasf-sdk
	// default (~/.agntcy/oasf-sdk/extractor), the location dirctl init provisions.
	AssetDir string `json:"asset_dir,omitempty" mapstructure:"asset_dir"`

	// OASFURL is the OASF schema endpoint used when loading local assets. Empty
	// uses the oasf-sdk default.
	OASFURL string `json:"oasf_url,omitempty" mapstructure:"oasf_url"`
}

type SyncConfig struct {
	// AuthConfig holds authentication configuration for sync operations.
	AuthConfig oci.AuthConfig `json:"auth_config" mapstructure:"auth_config"`
}

// LoggingConfig defines gRPC request/response logging configuration.
type LoggingConfig struct {
	// Verbose enables verbose logging mode (includes request/response payloads).
	// Default: false (production mode - logs only start/finish with metadata).
	Verbose bool `json:"verbose,omitempty" mapstructure:"verbose"`
}

// ConnectionConfig defines gRPC connection management configuration.
// These settings control connection lifecycle, resource limits, and keepalive behavior
// to prevent resource exhaustion and detect dead connections.
type ConnectionConfig struct {
	// MaxConcurrentStreams limits concurrent RPCs per connection.
	// Prevents a single connection from monopolizing server resources.
	// Default: 1000
	MaxConcurrentStreams uint32 `json:"max_concurrent_streams,omitempty" mapstructure:"max_concurrent_streams"`

	// MaxRecvMsgSize limits the maximum message size the server can receive (in bytes).
	// Protects against memory exhaustion from large messages.
	// Default: 4194304 (4 MB)
	MaxRecvMsgSize int `json:"max_recv_msg_size,omitempty" mapstructure:"max_recv_msg_size"`

	// MaxSendMsgSize limits the maximum message size the server can send (in bytes).
	// Default: 4194304 (4 MB)
	MaxSendMsgSize int `json:"max_send_msg_size,omitempty" mapstructure:"max_send_msg_size"`

	// ConnectionTimeout limits the time for connection establishment.
	// Prevents hanging connection attempts from slow clients.
	// Default: 120s (2 minutes)
	ConnectionTimeout time.Duration `json:"connection_timeout,omitempty" mapstructure:"connection_timeout"`

	// Keepalive configuration for connection health management.
	Keepalive KeepaliveConfig `json:"keepalive" mapstructure:"keepalive"`
}

// KeepaliveConfig defines keepalive parameters for connection health.
// Keepalive pings detect dead connections (client crash, network partition)
// and automatically close idle or aged connections to free resources.
type KeepaliveConfig struct {
	// MaxConnectionIdle is the duration after which idle connections are closed.
	// An idle connection has no active RPC streams.
	// Default: 15m (15 minutes)
	MaxConnectionIdle time.Duration `json:"max_connection_idle,omitempty" mapstructure:"max_connection_idle"`

	// MaxConnectionAge is the maximum duration a connection may exist.
	// Forces connection rotation to prevent resource leaks and ensure TLS session rotation.
	// Default: 30m (30 minutes)
	MaxConnectionAge time.Duration `json:"max_connection_age,omitempty" mapstructure:"max_connection_age"`

	// MaxConnectionAgeGrace is the grace period after MaxConnectionAge
	// to allow inflight RPCs to complete before force-closing the connection.
	// Default: 5m (5 minutes)
	MaxConnectionAgeGrace time.Duration `json:"max_connection_age_grace,omitempty" mapstructure:"max_connection_age_grace"`

	// Time is the duration after which a keepalive ping is sent
	// on idle connections to check if the connection is still alive.
	// Default: 5m (5 minutes)
	Time time.Duration `json:"time,omitempty" mapstructure:"time"`

	// Timeout is the duration the server waits for a keepalive ping response.
	// If no response is received, the connection is closed.
	// Default: 1m (1 minute)
	Timeout time.Duration `json:"timeout,omitempty" mapstructure:"timeout"`

	// MinTime is the minimum duration clients should wait between keepalive pings.
	// Prevents clients from abusing keepalive by sending excessive pings.
	// Default: 1m (1 minute)
	MinTime time.Duration `json:"min_time,omitempty" mapstructure:"min_time"`

	// PermitWithoutStream allows clients to send keepalive pings
	// even when there are no active RPC streams.
	// Enables clients to detect dead connections proactively.
	// Default: true
	PermitWithoutStream bool `json:"permit_without_stream,omitempty" mapstructure:"permit_without_stream"`
}

// MetricsConfig holds Prometheus metrics configuration.
type MetricsConfig struct {
	// Enabled enables Prometheus metrics collection.
	// Default: true
	Enabled bool `json:"enabled,omitempty" mapstructure:"enabled"`

	// Address is the HTTP listen address for the metrics endpoint.
	// The metrics server runs on a separate port from the gRPC server.
	// Default: ":9090"
	Address string `json:"address,omitempty" mapstructure:"address"`
}

// DefaultConnectionConfig returns connection configuration with production-safe defaults.
// These defaults are based on industry best practices for production gRPC deployments
// and provide a balance between resource efficiency, connection stability, and security.
func DefaultConnectionConfig() ConnectionConfig {
	return ConnectionConfig{
		MaxConcurrentStreams: DefaultMaxConcurrentStreams,
		MaxRecvMsgSize:       DefaultMaxRecvMsgSize,
		MaxSendMsgSize:       DefaultMaxSendMsgSize,
		ConnectionTimeout:    DefaultConnectionTimeout,
		Keepalive: KeepaliveConfig{
			MaxConnectionIdle:     DefaultMaxConnectionIdle,
			MaxConnectionAge:      DefaultMaxConnectionAge,
			MaxConnectionAgeGrace: DefaultMaxConnectionAgeGrace,
			Time:                  DefaultKeepaliveTime,
			Timeout:               DefaultKeepaliveTimeout,
			MinTime:               DefaultMinTime,
			PermitWithoutStream:   DefaultPermitWithoutStream,
		},
	}
}

// WithDefaults returns the connection configuration with defaults applied
// if the configuration is not set or has zero values.
// This method checks if MaxConcurrentStreams is 0 (indicating unset configuration)
// and returns the default configuration in that case.
func (c ConnectionConfig) WithDefaults() ConnectionConfig {
	// If MaxConcurrentStreams is 0, the config was not set - use defaults
	if c.MaxConcurrentStreams == 0 {
		return DefaultConnectionConfig()
	}

	return c
}

type ConfigOptions struct {
	file string
}

type ConfigOption func(*ConfigOptions)

func WithFile(file string) ConfigOption {
	return func(opts *ConfigOptions) {
		opts.file = file
	}
}

//nolint:maintidx
func LoadConfig(opts ...ConfigOption) (*Config, error) {
	var options ConfigOptions
	for _, opt := range opts {
		opt(&options)
	}

	v := viper.NewWithOptions(
		viper.KeyDelimiter("."),
		viper.EnvKeyReplacer(env.KeyReplacer),
	)

	if options.file != "" {
		v.SetConfigFile(options.file)
	} else {
		v.SetConfigName(DefaultConfigName)
	}

	v.SetConfigType(DefaultConfigType)
	v.AddConfigPath(DefaultConfigPath)
	v.SetEnvPrefix(DefaultEnvPrefix)
	v.AllowEmptyEnv(true)
	v.AutomaticEnv()

	// Read the config file
	if err := v.ReadInConfig(); err != nil {
		fileNotFoundError := viper.ConfigFileNotFoundError{}
		if errors.As(err, &fileNotFoundError) {
			logger.Info("Config file not found, use defaults.")
		} else {
			return nil, fmt.Errorf("failed to read configuration file: %w", err)
		}
	}

	//
	// API configuration
	//
	_ = v.BindEnv("listen_address")
	v.SetDefault("listen_address", DefaultListenAddress)

	//
	// Logging configuration (gRPC request/response logging)
	//
	_ = v.BindEnv("logging.verbose")
	v.SetDefault("logging.verbose", false)

	//
	// Rate limiting configuration
	//
	_ = v.BindEnv("ratelimit.enabled")
	v.SetDefault("ratelimit.enabled", false)

	_ = v.BindEnv("ratelimit.global_rps")
	v.SetDefault("ratelimit.global_rps", 0.0)

	_ = v.BindEnv("ratelimit.global_burst")
	v.SetDefault("ratelimit.global_burst", 0)

	_ = v.BindEnv("ratelimit.per_client_rps")
	v.SetDefault("ratelimit.per_client_rps", 0.0)

	_ = v.BindEnv("ratelimit.per_client_burst")
	v.SetDefault("ratelimit.per_client_burst", 0)

	// Note: method_limits (per-method rate limit overrides) can only be configured
	// via YAML/JSON config file due to its complex nested map structure.
	// Environment variable configuration for method limits is not supported.
	// Example config:
	//   ratelimit:
	//     method_limits:
	//       "/agntcy.dir.store.v1.StoreService/CreateRecord":
	//         rps: 50
	//         burst: 100

	//
	// Authn configuration (authentication: JWT or X.509)
	//
	_ = v.BindEnv("authn.enabled")
	v.SetDefault("authn.enabled", "false")

	_ = v.BindEnv("authn.mode")
	v.SetDefault("authn.mode", "x509")

	_ = v.BindEnv("authn.socket_path")
	v.SetDefault("authn.socket_path", "")

	_ = v.BindEnv("authn.audiences")
	v.SetDefault("authn.audiences", "")

	//
	// Authz configuration (authorization policies)
	//
	_ = v.BindEnv("authz.enabled")
	v.SetDefault("authz.enabled", "false")

	_ = v.BindEnv("authz.enforcer_policy_file_path")
	v.SetDefault("authz.enforcer_policy_file_path", DefaultConfigPath+"/authz_policies.csv")

	//
	// Policy directory (named .rego files loaded by opa validators)
	//
	_ = v.BindEnv("policy.dir")
	v.SetDefault("policy.dir", DefaultConfigPath+"/policies")

	_ = v.BindEnv("policy.refresh_interval")
	v.SetDefault("policy.refresh_interval", policy.DefaultRefreshInterval)

	//
	// Store configuration
	//
	_ = v.BindEnv("store.provider")
	v.SetDefault("store.provider", store.DefaultProvider)

	_ = v.BindEnv("store.oci.local_dir")
	v.SetDefault("store.oci.local_dir", "")

	_ = v.BindEnv("store.oci.cache_dir")
	v.SetDefault("store.oci.cache_dir", "")

	_ = v.BindEnv("store.oci.registry_address")
	v.SetDefault("store.oci.registry_address", oci.DefaultRegistryAddress)

	_ = v.BindEnv("store.oci.advertised_registry_address")
	v.SetDefault("store.oci.advertised_registry_address", "")

	_ = v.BindEnv("store.oci.advertised_insecure")
	v.SetDefault("store.oci.advertised_insecure", false)

	_ = v.BindEnv("store.oci.repository_name")
	v.SetDefault("store.oci.repository_name", oci.DefaultRepositoryName)

	_ = v.BindEnv("store.oci.auth_config.insecure")
	v.SetDefault("store.oci.auth_config.insecure", oci.DefaultAuthConfigInsecure)

	_ = v.BindEnv("store.oci.auth_config.username")
	_ = v.BindEnv("store.oci.auth_config.password")
	_ = v.BindEnv("store.oci.auth_config.access_token")
	_ = v.BindEnv("store.oci.auth_config.refresh_token")

	//
	// Routing configuration
	//
	_ = v.BindEnv("routing.listen_address")
	v.SetDefault("routing.listen_address", routing.DefaultListenAddress)

	_ = v.BindEnv("routing.directory_api_address")
	v.SetDefault("routing.directory_api_address", "")

	_ = v.BindEnv("routing.directory_oci_address")
	v.SetDefault("routing.directory_oci_address", "")

	_ = v.BindEnv("routing.bootstrap_peers")
	v.SetDefault("routing.bootstrap_peers", strings.Join(routing.DefaultBootstrapPeers, ","))

	_ = v.BindEnv("routing.key_path")
	v.SetDefault("routing.key_path", "")

	_ = v.BindEnv("routing.datastore_dir")
	v.SetDefault("routing.datastore_dir", "")

	// Note: No defaults set for the DHT settings below. A zero value means the
	// routing package falls back to its constants (see server/routing/constants.go).
	_ = v.BindEnv("routing.refresh_interval")

	_ = v.BindEnv("routing.republish_interval")

	_ = v.BindEnv("routing.record_ttl")

	_ = v.BindEnv("routing.cleanup_interval")

	_ = v.BindEnv("routing.max_label_age")

	_ = v.BindEnv("routing.bucket_size")

	_ = v.BindEnv("routing.concurrency")

	//
	// Routing GossipSub configuration
	// Note: Only enable/disable and the republish settings are configurable. Protocol
	// parameters (topic, message size) are hardcoded in server/routing/pubsub/constants.go
	// for network compatibility.
	//
	_ = v.BindEnv("routing.gossipsub.enabled")
	v.SetDefault("routing.gossipsub.enabled", routing.DefaultGossipSubEnabled)

	// No default: a zero interval means routing.republish_interval is used,
	// and a zero delay means the routing package uses its constant.
	_ = v.BindEnv("routing.gossipsub.republish_interval")

	_ = v.BindEnv("routing.gossipsub.republish_delay")

	//
	// Routing autosync configuration (DHT-based record + referrer sync).
	// Note: routing.autosync.peerlist is a list of objects and is configured via
	// config file/YAML only (it cannot be bound to a single environment variable).
	//
	_ = v.BindEnv("routing.autosync.enabled")
	v.SetDefault("routing.autosync.enabled", routing.DefaultAutosyncEnabled)

	//
	// Routing relay configuration (circuit-relay v2 for NAT traversal).
	// Note: routing.static_relays is a list and is configured via config
	// file/YAML only (it cannot be bound to a single environment variable).
	//
	_ = v.BindEnv("routing.relay_service")
	v.SetDefault("routing.relay_service", routing.DefaultRelayServiceEnabled)

	_ = v.BindEnv("routing.force_reachability_private")
	v.SetDefault("routing.force_reachability_private", routing.DefaultForceReachabilityPrivate)

	_ = v.BindEnv("routing.force_reachability_public")
	v.SetDefault("routing.force_reachability_public", routing.DefaultForceReachabilityPublic)

	_ = v.BindEnv("routing.disable_private_ips")
	v.SetDefault("routing.disable_private_ips", routing.DefaultDisablePrivateIPs)

	//
	// Database configuration
	//
	_ = v.BindEnv("database.type")
	v.SetDefault("database.type", dbconfig.DefaultType)

	// SQLite configuration
	_ = v.BindEnv("database.sqlite.path")
	v.SetDefault("database.sqlite.path", dbconfig.DefaultSQLitePath)

	// PostgreSQL configuration
	_ = v.BindEnv("database.postgres.host")
	v.SetDefault("database.postgres.host", dbconfig.DefaultPostgresHost)

	_ = v.BindEnv("database.postgres.port")
	v.SetDefault("database.postgres.port", dbconfig.DefaultPostgresPort)

	_ = v.BindEnv("database.postgres.database")
	v.SetDefault("database.postgres.database", dbconfig.DefaultPostgresDatabase)

	_ = v.BindEnv("database.postgres.username")
	_ = v.BindEnv("database.postgres.password")

	_ = v.BindEnv("database.postgres.ssl_mode")
	v.SetDefault("database.postgres.ssl_mode", dbconfig.DefaultPostgresSSLMode)

	//
	// Sync configuration
	//
	_ = v.BindEnv("sync.auth_config.username")
	_ = v.BindEnv("sync.auth_config.password")

	//
	// Publication configuration
	//

	_ = v.BindEnv("publication.scheduler_interval")
	v.SetDefault("publication.scheduler_interval", publication.DefaultPublicationSchedulerInterval)

	_ = v.BindEnv("publication.worker_count")
	v.SetDefault("publication.worker_count", publication.DefaultPublicationWorkerCount)

	_ = v.BindEnv("publication.worker_timeout")
	v.SetDefault("publication.worker_timeout", publication.DefaultPublicationWorkerTimeout)

	//
	// Events configuration
	//

	_ = v.BindEnv("events.subscriber_buffer_size")
	v.SetDefault("events.subscriber_buffer_size", events.DefaultSubscriberBufferSize)

	_ = v.BindEnv("events.log_slow_consumers")
	v.SetDefault("events.log_slow_consumers", events.DefaultLogSlowConsumers)

	_ = v.BindEnv("events.log_published_events")
	v.SetDefault("events.log_published_events", events.DefaultLogPublishedEvents)

	//
	// Metrics configuration
	//
	_ = v.BindEnv("metrics.enabled")
	v.SetDefault("metrics.enabled", DefaultMetricsEnabled)

	_ = v.BindEnv("metrics.address")
	v.SetDefault("metrics.address", DefaultMetricsAddress)

	//
	// Connection management configuration
	//
	// Design Decision: No environment variables for connection management.
	// Rationale:
	//   - 11 env vars would be too many and too technical for most users
	//   - Production-safe defaults work for 90% of deployments
	//   - Advanced users can use YAML config file for fine-grained control
	//   - Follows industry best practices (Kubernetes, Prometheus, etc.)
	//
	// For advanced configuration, use YAML config file:
	//   connection:
	//     max_concurrent_streams: 2000
	//     max_recv_msg_size: 8388608  # 8 MB
	//     keepalive:
	//       max_connection_idle: 10m
	//       # ... other settings
	//
	// No viper defaults needed - defaults are applied via ConnectionConfig.WithDefaults()
	// after loading to ensure clean separation between loading and defaulting logic.

	//
	// Gateway configuration
	//
	_ = v.BindEnv("http_gateway.enabled")
	v.SetDefault("http_gateway.enabled", DefaultHTTPGatewayEnabled)

	_ = v.BindEnv("http_gateway.listen_address")
	v.SetDefault("http_gateway.listen_address", DefaultHTTPGatewayAddress)

	_ = v.BindEnv("http_gateway.public_url")
	v.SetDefault("http_gateway.public_url", DefaultHTTPGatewayPublicURL)

	_ = v.BindEnv("http_gateway.catalog_title")
	v.SetDefault("http_gateway.catalog_title", DefaultHTTPGatewayCatalogTitle)

	_ = v.BindEnv("http_gateway.catalog_signing_key_file")

	_ = v.BindEnv("http_gateway.catalog_signature_lifetime")
	v.SetDefault("http_gateway.catalog_signature_lifetime", DefaultCatalogSignatureLifetime)

	//
	// Extractor configuration (gateway natural-language search)
	//
	_ = v.BindEnv("extractor.remote_addr")
	v.SetDefault("extractor.remote_addr", "")

	_ = v.BindEnv("extractor.asset_dir")
	v.SetDefault("extractor.asset_dir", "")

	_ = v.BindEnv("extractor.oasf_url")
	v.SetDefault("extractor.oasf_url", "")

	// Load configuration into struct
	decodeHooks := mapstructure.ComposeDecodeHookFunc(
		mapstructure.TextUnmarshallerHookFunc(),
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
	)

	if err := policy.CheckRetired(v, policy.KeyLocation{EnvPrefix: DefaultEnvPrefix}); err != nil {
		return nil, fmt.Errorf("invalid server config: %w", err)
	}

	// Before the unmarshal, which is what would otherwise empty the block, so
	// that the variable is named rather than left to a decoder error about a
	// string where a list was expected — or, for the block itself, to nothing
	// at all.
	if err := policy.CheckFileOnly(policy.KeyLocation{EnvPrefix: DefaultEnvPrefix}); err != nil {
		return nil, fmt.Errorf("invalid server config: %w", err)
	}

	// The same holds for every other block: a variable over one replaces all
	// of its settings, even when empty.
	if err := env.CheckBlocks(DefaultEnvPrefix, v.AllKeys()); err != nil {
		return nil, fmt.Errorf("invalid server config: %w", err)
	}

	config := &Config{}
	if err := v.Unmarshal(config, viper.DecodeHook(decodeHooks)); err != nil {
		return nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	if err := config.Policy.ValidateRefreshInterval(); err != nil {
		return nil, fmt.Errorf("invalid server config: %w", err)
	}

	// Apply connection management defaults if not configured
	// This happens after unmarshal so YAML config takes precedence over defaults
	config.Connection = config.Connection.WithDefaults()

	return config, nil
}
