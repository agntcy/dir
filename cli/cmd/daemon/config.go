// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	_ "embed"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"

	resolvera2a "github.com/agntcy/dir-runtime/discovery/resolver/a2a"
	resolver "github.com/agntcy/dir-runtime/discovery/resolver/config"
	resolveroasf "github.com/agntcy/dir-runtime/discovery/resolver/oasf"
	runtime "github.com/agntcy/dir-runtime/discovery/runtime/config"
	adapterdocker "github.com/agntcy/dir-runtime/discovery/runtime/docker"
	adapterk8s "github.com/agntcy/dir-runtime/discovery/runtime/k8s"
	adapterprocess "github.com/agntcy/dir-runtime/discovery/runtime/process"
	runtimestore "github.com/agntcy/dir-runtime/store/config"
	runtimestoresql "github.com/agntcy/dir-runtime/store/sql"
	runtimev1 "github.com/agntcy/dir/api/runtime/v1"
	"github.com/agntcy/dir/client"
	ansresolver "github.com/agntcy/dir/client/utils/identity/resolvers/ans"
	reconcilerconfig "github.com/agntcy/dir/reconciler/config"
	"github.com/agntcy/dir/reconciler/recordevents"
	identitytask "github.com/agntcy/dir/reconciler/tasks/identity"
	publishtask "github.com/agntcy/dir/reconciler/tasks/publish"
	synctask "github.com/agntcy/dir/reconciler/tasks/sync"
	serverconfig "github.com/agntcy/dir/server/config"
	dbconfig "github.com/agntcy/dir/server/database/config"
	policyconfig "github.com/agntcy/dir/server/policy/config"
	routingconfig "github.com/agntcy/dir/server/routing/config"
	storeconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/agntcy/dir/utils/env"
	"github.com/mitchellh/mapstructure"
	"github.com/spf13/viper"
)

const (
	// DefaultConfigFile is the default daemon config filename, stored under DataDir.
	DefaultConfigFile = "daemon.config.yaml"

	// DefaultEnvPrefix is the environment variable prefix for daemon configuration.
	DefaultEnvPrefix = "DIRECTORY_DAEMON"
)

// DaemonConfig is the top-level daemon configuration combining component settings.
type DaemonConfig struct {
	Server     serverconfig.Config     `json:"server"     mapstructure:"server"`
	Reconciler reconcilerconfig.Config `json:"reconciler" mapstructure:"reconciler"`
	Runtime    RuntimeConfig           `json:"runtime"    mapstructure:"runtime"`
}

// RuntimeConfig holds configuration for the runtime adapter and resolver used by
// the discovery and runtime server services.
type RuntimeConfig struct {
	Enabled bool           `json:"enabled" mapstructure:"enabled"`
	Adapter runtime.Config `json:"adapter" mapstructure:"adapter"`
	// InstanceID scopes workload ownership when multiple daemons share a store.
	// If unset for a shared store, a persistent ID is created in the data directory.
	InstanceID string `json:"instance_id,omitempty" mapstructure:"instance_id"`
	// AdapterTypes lists the runtimes to discover workloads in (e.g. docker, process,
	// kubernetes). Each runs its own discovery, configured by its section under Adapter,
	// and all write to Store. When empty, Adapter.Type is used alone, or docker when
	// that is unset too.
	AdapterTypes []string            `json:"adapter_types,omitempty" mapstructure:"adapter_types"`
	Resolver     resolver.Config     `json:"resolver"                mapstructure:"resolver"`
	Store        runtimestore.Config `json:"store"                   mapstructure:"store"`
	// OASFSchemaURLs are the OASF schema servers whose A2A card extensions are read when
	// listing workloads by agent. Defaults to runtimev1.DefaultOASFSchemaURL.
	OASFSchemaURLs []string `json:"oasf_schema_urls,omitempty" mapstructure:"oasf_schema_urls"`
}

// EffectiveResolver returns the resolver configuration with the OASF resolver's
// Directory client defaulting to this daemon itself (its listen address, without
// auth). The resolver otherwise builds a client from the environment, which fails
// when dirctl has cached logins for several OIDC issuers, and would query a remote
// Directory rather than the local one.
func (c RuntimeConfig) EffectiveResolver(listenAddress string) resolver.Config {
	r := c.Resolver
	if r.OASF.Enabled && r.OASF.Client == nil {
		r.OASF.Client = &client.Config{
			ServerAddress: localDialAddress(listenAddress),
			AuthMode:      "insecure",
		}
	}

	return r
}

// localDialAddress turns a listen address into one this host can dial: an
// unspecified host (0.0.0.0, ::, or none) becomes 127.0.0.1.
func localDialAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}

	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	return net.JoinHostPort(host, port)
}

// EffectiveAdapterTypes returns the runtimes to run discovery for: AdapterTypes, or else
// Adapter.Type, so configs written before AdapterTypes existed keep working, or else docker.
func (c RuntimeConfig) EffectiveAdapterTypes() []string {
	if len(c.AdapterTypes) > 0 {
		return c.AdapterTypes
	}

	if c.Adapter.Type != "" {
		return []string{string(c.Adapter.Type)}
	}

	return []string{string(adapterdocker.RuntimeType)}
}

// IgnoredAdapterType returns Adapter.Type when EffectiveAdapterTypes discards it because
// AdapterTypes is set too, and "" otherwise.
func (c RuntimeConfig) IgnoredAdapterType() string {
	if len(c.AdapterTypes) == 0 {
		return ""
	}

	return string(c.Adapter.Type)
}

func registerServerDefaults(v *viper.Viper) {
	v.SetDefault("server.store.oci.registry_address", storeconfig.DefaultRegistryAddress)
	v.SetDefault("server.store.oci.repository_name", storeconfig.DefaultRepositoryName)

	// The advertised registry endpoint is absent from daemon.config.yaml, so it
	// needs registering here for AutomaticEnv. Empty means peers are told to use
	// the dialed registry address. Mirrors server/config.
	_ = v.BindEnv("server.store.oci.advertised_registry_address")
	v.SetDefault("server.store.oci.advertised_registry_address", "")

	_ = v.BindEnv("server.store.oci.advertised_insecure")
	v.SetDefault("server.store.oci.advertised_insecure", false)

	// The advertised routing endpoints have no default and are absent from
	// daemon.config.yaml, so they must be registered here for AutomaticEnv to
	// resolve them. Mirrors server/config.
	_ = v.BindEnv("server.routing.directory_api_address")
	v.SetDefault("server.routing.directory_api_address", "")

	_ = v.BindEnv("server.routing.directory_oci_address")
	v.SetDefault("server.routing.directory_oci_address", "")

	// DHT tuning keys are commented out in daemon.config.yaml. No defaults: a
	// zero value means the routing package uses its constants.
	_ = v.BindEnv("server.routing.refresh_interval")
	_ = v.BindEnv("server.routing.record_ttl")
	_ = v.BindEnv("server.routing.cleanup_interval")
	_ = v.BindEnv("server.routing.max_label_age")
	_ = v.BindEnv("server.routing.bucket_size")
	_ = v.BindEnv("server.routing.concurrency")
	_ = v.BindEnv("server.routing.dht_reprovide_interval")
	_ = v.BindEnv("server.routing.gossipsub.reprovide_interval")
	_ = v.BindEnv("server.routing.gossipsub.reprovide_delay")
	_ = v.BindEnv("server.routing.disable_private_ips")

	// Extractor config likewise has no defaults and is absent from
	// daemon.config.yaml, so register it here for AutomaticEnv. Mirrors
	// server/config. An empty remote_addr falls back to the locally provisioned
	// in-process extractor; set it (e.g.
	// DIRECTORY_DAEMON_SERVER_EXTRACTOR_REMOTE_ADDR=localhost:31234) to point the
	// node at a running OASF-SDK server instead.
	_ = v.BindEnv("server.extractor.remote_addr")
	v.SetDefault("server.extractor.remote_addr", "")

	_ = v.BindEnv("server.extractor.asset_dir")
	v.SetDefault("server.extractor.asset_dir", "")

	_ = v.BindEnv("server.extractor.oasf_url")
	v.SetDefault("server.extractor.oasf_url", "")

	_ = v.BindEnv("server.policy.dir")
	v.SetDefault("server.policy.dir", "policies")

	// Bound although nothing defaults it, because viper reads a variable
	// only for a key it already knows, and this one is absent from the
	// embedded config. Unbound, the variable the migration from
	// policy.enforcement.refresh_interval sends an operator to would be
	// read by the apiserver, which binds it, and silently ignored here.
	_ = v.BindEnv("server.policy.refresh_interval")
}

func registerReconcilerDefaults(v *viper.Viper) {
	v.SetDefault("reconciler.local_registry.registry_address", storeconfig.DefaultRegistryAddress)
	v.SetDefault("reconciler.local_registry.repository_name", storeconfig.DefaultRepositoryName)
	v.SetDefault("reconciler.local_registry.auth_config.insecure", true)
	v.SetDefault("reconciler.database.type", "sqlite")
	v.SetDefault("reconciler.database.sqlite.path", dbconfig.DefaultSQLitePath)

	// The daemon runs the server and the reconciler in one process, so the
	// reconciler can hear of every push.
	v.SetDefault("reconciler.record_events.enabled", true)
	v.SetDefault("reconciler.record_events.window", recordevents.DefaultWindow)
	v.SetDefault("reconciler.record_events.reconnect_delay", recordevents.DefaultReconnectDelay)

	// The ans:// identity scheme is commented out in daemon.config.yaml, so its
	// keys are registered here for AutomaticEnv. Lists take a comma-separated
	// value.
	v.SetDefault("reconciler.identity.ans.enabled", false)
	v.SetDefault("reconciler.identity.ans.trusted_log_hosts", []string{})
	v.SetDefault("reconciler.identity.ans.root_keys", []string{})
	v.SetDefault("reconciler.identity.ans.allow_unpinned_root_keys", false)
	v.SetDefault("reconciler.identity.ans.root_keys_ttl", ansresolver.DefaultRootKeysTTL)
	v.SetDefault("reconciler.identity.ans.status_cache_ttl", ansresolver.DefaultStatusCacheTTL)
	v.SetDefault("reconciler.identity.ans.stale_grace", identitytask.DefaultANSStaleGrace)
	v.SetDefault("reconciler.identity.ans.timeout", ansresolver.DefaultTimeout)
	v.SetDefault("reconciler.identity.ans.clock_skew", ansresolver.DefaultClockSkew)

	// Sync creates syncs against peers found on the routing network, so a
	// config file that enables it without mentioning dry_run must not fall
	// through to the zero value. Mirrors reconciler/config.
	v.SetDefault("reconciler.sync.enabled", false)
	v.SetDefault("reconciler.sync.interval", synctask.DefaultInterval)
	v.SetDefault("reconciler.sync.criteria.domains", []string{})
	v.SetDefault("reconciler.sync.criteria.skills", []string{})
	v.SetDefault("reconciler.sync.limit", synctask.DefaultLimit)
	v.SetDefault("reconciler.sync.dry_run", true)

	// Publish announces local records to the routing network, so a config
	// file that enables it without mentioning dry_run must not fall through
	// to the zero value. Mirrors reconciler/config.
	v.SetDefault("reconciler.publish.enabled", false)
	v.SetDefault("reconciler.publish.interval", publishtask.DefaultInterval)
	v.SetDefault("reconciler.publish.criteria.domains", []string{})
	v.SetDefault("reconciler.publish.criteria.skills", []string{})
	// No default: unset applies no signature filter. false would publish
	// only records with no verified signature.
	_ = v.BindEnv("reconciler.publish.criteria.trusted")
	v.SetDefault("reconciler.publish.limit", publishtask.DefaultLimit)
	v.SetDefault("reconciler.publish.dry_run", true)
}

func registerRuntimeDefaults(v *viper.Viper) {
	v.SetDefault("runtime.enabled", false)
	_ = v.BindEnv("runtime.instance_id")

	// Store configuration
	v.SetDefault("runtime.store.type", runtimestoresql.StoreTypeSqlite)
	v.SetDefault("runtime.store.sqlite.path", runtimestoresql.DefaultPath)

	// adapter.type has no default, so a non-empty value means someone set it and
	// startRuntimeDiscovery can warn when adapter_types overrides it. Register it so
	// the environment variable still applies.
	_ = v.BindEnv("runtime.adapter.type")

	// Docker adapter
	// Docker host mode is required for the adapter to access the Docker socket when the daemon runs in a process.
	// Users should disable host mode if they run the daemon as a container and ensure socket/networking access is properly configured.
	v.SetDefault("runtime.adapter.docker.host", adapterdocker.DefaultHost)
	v.SetDefault("runtime.adapter.docker.host_mode", true)
	v.SetDefault("runtime.adapter.docker.label_key", adapterdocker.DefaultLabelKey)
	v.SetDefault("runtime.adapter.docker.label_value", adapterdocker.DefaultLabelValue)

	// adapter_types has no default, so a config that only sets adapter.type keeps running
	// that one adapter; register it so the environment variable still applies.
	_ = v.BindEnv("runtime.adapter_types")

	// Process adapter
	v.SetDefault("runtime.adapter.process.dir", adapterprocess.DefaultDir)
	v.SetDefault("runtime.adapter.process.poll_interval", adapterprocess.DefaultPollInterval)
	v.SetDefault("runtime.adapter.process.label_key", adapterprocess.DefaultLabelKey)
	v.SetDefault("runtime.adapter.process.label_value", adapterprocess.DefaultLabelValue)
	v.SetDefault("runtime.adapter.process.keep_stale", false)

	// Schema servers whose card extensions are read when listing workloads by agent
	v.SetDefault("runtime.oasf_schema_urls", []string{runtimev1.DefaultOASFSchemaURL})

	// K8s adapter
	v.SetDefault("runtime.adapter.kubernetes.kubeconfig", "")
	v.SetDefault("runtime.adapter.kubernetes.namespace", adapterk8s.DefaultNamespace)
	v.SetDefault("runtime.adapter.kubernetes.label_key", adapterk8s.DefaultLabelKey)
	v.SetDefault("runtime.adapter.kubernetes.label_value", adapterk8s.DefaultLabelValue)

	// A2A resolver
	v.SetDefault("runtime.resolver.a2a.enabled", true)
	v.SetDefault("runtime.resolver.a2a.timeout", resolvera2a.DefaultTimeout)
	v.SetDefault("runtime.resolver.a2a.paths", resolvera2a.DefaultDiscoveryPaths)
	v.SetDefault("runtime.resolver.a2a.label_key", resolvera2a.DefaultLabelKey)
	v.SetDefault("runtime.resolver.a2a.label_value", resolvera2a.DefaultLabelValue)

	// OASF resolver
	v.SetDefault("runtime.resolver.oasf.enabled", true)
	v.SetDefault("runtime.resolver.oasf.timeout", resolveroasf.DefaultTimeout)
	v.SetDefault("runtime.resolver.oasf.label_key", resolveroasf.DefaultLabelKey)
}

//go:embed daemon.config.yaml
var defaultConfigYAML string

// loadConfig loads the daemon configuration. When the user provides a config
// file via --config, that file is read as-is (no defaults merged). Otherwise
// <data-dir>/daemon.config.yaml is read when present (runStart writes it on first
// start); otherwise the embedded daemon.config.yaml is used.
func loadConfig() (*DaemonConfig, error) {
	v := viper.NewWithOptions(
		viper.KeyDelimiter("."),
		viper.EnvKeyReplacer(env.KeyReplacer),
	)

	v.SetConfigType("yaml")
	v.SetEnvPrefix(DefaultEnvPrefix)
	v.AllowEmptyEnv(true)
	v.AutomaticEnv()

	bindCredentialEnvVars(v)
	registerRuntimeDefaults(v)
	registerServerDefaults(v)
	registerReconcilerDefaults(v)

	if err := readConfigSource(v); err != nil {
		return nil, err
	}

	decodeHooks := mapstructure.ComposeDecodeHookFunc(
		mapstructure.TextUnmarshallerHookFunc(),
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToSliceHookFunc(","),
	)

	// The daemon holds two copies of the policy block, the server's and the
	// reconciler's, and reads both with its own environment prefix: neither
	// half of either location can be borrowed from another loader.
	policyBlocks := []policyconfig.KeyLocation{
		{KeyPrefix: "server.", EnvPrefix: DefaultEnvPrefix},
		{KeyPrefix: "reconciler.", EnvPrefix: DefaultEnvPrefix},
	}

	if err := policyconfig.CheckRetired(v, policyBlocks...); err != nil {
		// Which file to edit is the one thing the error cannot say and the
		// callers say nothing about either. It is worth saying only about a
		// setting the file carries: the daemon writes daemon.config.yaml on
		// first start, so there is nearly always a file to name, and naming
		// it for a variable's mistake sends the operator to edit a config
		// the key is not in.
		var refused *policyconfig.RetiredError
		if source := v.ConfigFileUsed(); source != "" && errors.As(err, &refused) && refused.InFile {
			return nil, fmt.Errorf("%s: %w", source, err)
		}

		//nolint:wrapcheck // the error is complete, and the only prefix available here would be wrong
		return nil, err
	}

	// No file-naming branch here: a variable is the only way one of these is
	// set, so there is never a file to send the operator to.
	if err := policyconfig.CheckFileOnly(policyBlocks...); err != nil {
		//nolint:wrapcheck // the error is complete, and the only prefix available here would be wrong
		return nil, err
	}

	// A variable over any other block empties it just the same, and the
	// reconciler block carries nothing the daemon needs to start, so emptying
	// it is silent. The blocks are read from the keys viper already holds.
	if err := env.CheckBlocks(DefaultEnvPrefix, v.AllKeys()); err != nil {
		//nolint:wrapcheck // the error is complete, and the only prefix available here would be wrong
		return nil, err
	}

	if err := routingconfig.CheckRemovedKeys(v.InConfig, v.ConfigFileUsed(), "server.routing.", DefaultEnvPrefix); err != nil {
		//nolint:wrapcheck // the error is complete: it names the key and where it was set
		return nil, err
	}

	cfg := &DaemonConfig{}
	if err := v.Unmarshal(cfg, viper.DecodeHook(decodeHooks)); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	if err := cfg.Server.Policy.ValidateRefreshInterval(); err != nil {
		return nil, fmt.Errorf("invalid daemon config: server %w", err)
	}

	cfg.Server.Connection = cfg.Server.Connection.WithDefaults()
	resolveRelativePaths(cfg)

	return cfg, nil
}

// readConfigSource reads the explicit --config file, else <data-dir>/daemon.config.yaml
// when present, else the embedded defaults.
func readConfigSource(v *viper.Viper) error {
	path := opts.ConfigFilePath()

	if _, statErr := os.Stat(path); opts.ConfigFile != "" || statErr == nil {
		v.SetConfigFile(path)

		if err := v.ReadInConfig(); err != nil {
			return fmt.Errorf("failed to read config file: %w", err)
		}

		return nil
	}

	if err := v.ReadConfig(strings.NewReader(defaultConfigYAML)); err != nil {
		return fmt.Errorf("failed to load embedded default config: %w", err)
	}

	return nil
}

// bindCredentialEnvVars registers credential keys so that AutomaticEnv can
// resolve them. Without explicit BindEnv calls, viper cannot discover keys
// that never appear in a config file.
func bindCredentialEnvVars(v *viper.Viper) {
	_ = v.BindEnv("server.database.postgres.username")
	_ = v.BindEnv("server.database.postgres.password")

	_ = v.BindEnv("server.routing.bootstrap_peers")

	_ = v.BindEnv("server.store.oci.auth_config.username")
	_ = v.BindEnv("server.store.oci.auth_config.password")
	_ = v.BindEnv("server.store.oci.auth_config.access_token")
	_ = v.BindEnv("server.store.oci.auth_config.refresh_token")

	_ = v.BindEnv("server.sync.auth_config.username")
	_ = v.BindEnv("server.sync.auth_config.password")

	_ = v.BindEnv("reconciler.local_registry.auth_config.username")
	_ = v.BindEnv("reconciler.local_registry.auth_config.password")
}

// resolveRelativePaths resolves non-empty path fields against opts.DataDir
// when they are relative. Empty paths are left for the service to default.
// Absolute paths set by the user are left as-is.
func resolveRelativePaths(cfg *DaemonConfig) {
	resolve := func(p string) string {
		if p == "" || filepath.IsAbs(p) {
			return p
		}

		return filepath.Join(opts.DataDir, p)
	}

	cfg.Server.Store.OCI.LocalDir = resolve(cfg.Server.Store.OCI.LocalDir)
	cfg.Server.Routing.KeyPath = resolve(cfg.Server.Routing.KeyPath)
	cfg.Server.Routing.DatastoreDir = resolve(cfg.Server.Routing.DatastoreDir)
	cfg.Server.Database.SQLite.Path = resolve(cfg.Server.Database.SQLite.Path)
	cfg.Server.Policy.Dir = resolve(cfg.Server.Policy.Dir)
}
