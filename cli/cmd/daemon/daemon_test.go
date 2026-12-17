// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package daemon

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/agntcy/dir/reconciler/recordevents"
	synctask "github.com/agntcy/dir/reconciler/tasks/sync"
	policyconfig "github.com/agntcy/dir/server/policy/config"
	storeconfig "github.com/agntcy/dir/server/store/oci/config"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigUsesMacOSFriendlyLocalRegistryPort(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()

	require.NoError(t, err)
	require.Equal(t, "localhost:5555", cfg.Server.Store.OCI.RegistryAddress)
	require.Equal(t, "localhost:5555", cfg.Reconciler.LocalRegistry.RegistryAddress)
}

// TestLoadConfigHearsOfPushesByDefault asserts that the reconciler listens for
// records being pushed whether the config is the embedded default or a file of
// the user's that says nothing about it, since a file passed with --config is
// read as-is.
func TestLoadConfigHearsOfPushesByDefault(t *testing.T) {
	originalOpts := opts

	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Run("embedded default", func(t *testing.T) {
		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.True(t, cfg.Reconciler.RecordEvents.Enabled)
		require.Equal(t, recordevents.DefaultWindow, cfg.Reconciler.RecordEvents.Window)
		require.Equal(t, recordevents.DefaultReconnectDelay, cfg.Reconciler.RecordEvents.ReconnectDelay)
	})

	t.Run("a file that does not mention it", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  indexer:\n    enabled: true\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.True(t, cfg.Reconciler.RecordEvents.Enabled)
		require.Equal(t, recordevents.DefaultWindow, cfg.Reconciler.RecordEvents.Window)
	})

	t.Run("a file that turns it off and tunes it", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  record_events:\n    enabled: false\n    window: 9s\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.RecordEvents.Enabled)
		require.Equal(t, 9*time.Second, cfg.Reconciler.RecordEvents.Window)
	})
}

// TestLoadConfigKeepsSyncInDryRunByDefault asserts that sync stays in dry run
// unless the config says otherwise. Sync creates syncs against peers found on
// the routing network, and a file passed with --config is read as-is, so a file
// that enables sync without mentioning dry_run must not get live syncs.
func TestLoadConfigKeepsSyncInDryRunByDefault(t *testing.T) {
	originalOpts := opts

	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Run("embedded default", func(t *testing.T) {
		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Sync.Enabled)
		require.True(t, cfg.Reconciler.Sync.DryRun)
	})

	t.Run("a file that enables it and says nothing else", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  sync:\n    enabled: true\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.True(t, cfg.Reconciler.Sync.Enabled)
		require.True(t, cfg.Reconciler.Sync.DryRun)
		require.Equal(t, synctask.DefaultInterval, cfg.Reconciler.Sync.Interval)
		require.Equal(t, synctask.DefaultLimit, cfg.Reconciler.Sync.Limit)
		require.Empty(t, cfg.Reconciler.Sync.Criteria.Domains)
		require.Empty(t, cfg.Reconciler.Sync.Criteria.Skills)
	})

	t.Run("a file that asks for live syncs", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  sync:\n    enabled: true\n    dry_run: false\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Sync.DryRun)
	})

	t.Run("an env override asking for live syncs", func(t *testing.T) {
		t.Setenv("DIRECTORY_DAEMON_RECONCILER_SYNC_DRY_RUN", "false")

		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Sync.DryRun)
	})
}

// TestLoadConfigKeepsPublishInDryRunByDefault asserts that publish stays in
// dry run unless the config says otherwise. Publish announces local records
// to the routing network, and a file passed with --config is read as-is, so a
// file that enables publish without mentioning dry_run must not announce.
func TestLoadConfigKeepsPublishInDryRunByDefault(t *testing.T) {
	originalOpts := opts

	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Run("embedded default", func(t *testing.T) {
		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Publish.Enabled)
		require.True(t, cfg.Reconciler.Publish.DryRun)
		require.Empty(t, cfg.Reconciler.Publish.Criteria.Domains)
		require.Empty(t, cfg.Reconciler.Publish.Criteria.Skills)
		require.Nil(t, cfg.Reconciler.Publish.Criteria.Trusted)
	})

	t.Run("a file that enables it and says nothing else", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  publish:\n    enabled: true\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.True(t, cfg.Reconciler.Publish.Enabled)
		require.True(t, cfg.Reconciler.Publish.DryRun)
		require.Equal(t, 24*time.Hour, cfg.Reconciler.Publish.Interval)
		require.Equal(t, 100, cfg.Reconciler.Publish.Limit)
		require.Empty(t, cfg.Reconciler.Publish.Criteria.Domains)
		require.Empty(t, cfg.Reconciler.Publish.Criteria.Skills)
		require.Nil(t, cfg.Reconciler.Publish.Criteria.Trusted)
	})

	t.Run("a file that asks for live publishes", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  publish:\n    enabled: true\n    dry_run: false\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Publish.DryRun)
	})

	t.Run("an env override asking for live publishes", func(t *testing.T) {
		t.Setenv("DIRECTORY_DAEMON_RECONCILER_PUBLISH_DRY_RUN", "false")

		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.False(t, cfg.Reconciler.Publish.DryRun)
	})

	t.Run("a file that publishes only untrusted records", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "daemon.yaml")
		require.NoError(t, os.WriteFile(file, []byte("reconciler:\n  publish:\n    criteria:\n      trusted: false\n"), 0o600))

		opts = &Options{DataDir: t.TempDir(), ConfigFile: file}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.NotNil(t, cfg.Reconciler.Publish.Criteria.Trusted)
		require.False(t, *cfg.Reconciler.Publish.Criteria.Trusted)
	})

	t.Run("an env override selecting trusted records", func(t *testing.T) {
		t.Setenv("DIRECTORY_DAEMON_RECONCILER_PUBLISH_CRITERIA_TRUSTED", "true")

		opts = &Options{DataDir: t.TempDir()}

		cfg, err := loadConfig()

		require.NoError(t, err)
		require.NotNil(t, cfg.Reconciler.Publish.Criteria.Trusted)
		require.True(t, *cfg.Reconciler.Publish.Criteria.Trusted)
	})
}

// TestLoadConfigPolicyBlocks asserts that the policy blocks of the embedded
// daemon.config.yaml reach the config structs.
//
// Worth asserting because the failure is silent: a key that does not bind
// leaves the list empty, which is indistinguishable from a node configured to
// validate nothing. The default would stop checking pushed records against the
// OASF schema and nothing would say so.
func TestLoadConfigPolicyBlocks(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()
	require.NoError(t, err)

	operations := cfg.Server.Policy.Operations
	require.Len(t, operations, 1, "the default validates pushed records against the OASF schema")
	require.Equal(t, policyconfig.ProviderOASF, operations[0].Provider)
	require.Equal(t, "https://schema.oasf.outshift.com", operations[0].SchemaURL)
	require.Equal(t, "oasf:schema", operations[0].PolicyID())
	require.Equal(t,
		[]string{policyconfig.OpPush, policyconfig.OpAutosync, policyconfig.OpIndex},
		operations[0].Ops)

	require.Empty(t, cfg.Server.Policy.Evaluations, "no policy is evaluated by default")

	require.NoError(t, cfg.Server.Policy.Validate())
}

// TestLoadConfigRepublishEnvOverride asserts that the republish settings can be
// overridden by environment alone. AutomaticEnv only resolves keys viper already
// knows, so this depends on republish_interval being declared in the embedded
// daemon.config.yaml and on the GossipSub keys being registered in
// registerServerDefaults. The GossipSub interval is unset by default, so the
// routing package uses republish_interval for it.
func TestLoadConfigRepublishEnvOverride(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, 22*time.Hour, cfg.Server.Routing.RepublishInterval)
	require.Zero(t, cfg.Server.Routing.GossipSub.RepublishInterval)

	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_REPUBLISH_INTERVAL", "10m")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_GOSSIPSUB_REPUBLISH_INTERVAL", "5m")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_GOSSIPSUB_REPUBLISH_DELAY", "2ms")

	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, 10*time.Minute, cfg.Server.Routing.RepublishInterval)
	require.Equal(t, 5*time.Minute, cfg.Server.Routing.GossipSub.RepublishInterval)
	require.Equal(t, 2*time.Millisecond, cfg.Server.Routing.GossipSub.RepublishDelay)
}

// TestLoadConfigDHTEnvOverride asserts that the DHT tuning and network keys,
// which are commented out in the embedded daemon.config.yaml, can be set by
// environment.
func TestLoadConfigDHTEnvOverride(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_REFRESH_INTERVAL", "5m")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_RECORD_TTL", "12h")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_CLEANUP_INTERVAL", "6h")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_MAX_LABEL_AGE", "3h")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_BUCKET_SIZE", "15")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_CONCURRENCY", "3")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_DISABLE_PRIVATE_IPS", "true")

	cfg, err := loadConfig()
	require.NoError(t, err)

	r := cfg.Server.Routing
	require.Equal(t, 5*time.Minute, r.RefreshInterval)
	require.Equal(t, 12*time.Hour, r.RecordTTL)
	require.Equal(t, 6*time.Hour, r.CleanupInterval)
	require.Equal(t, 3*time.Hour, r.MaxLabelAge)
	require.Equal(t, 15, r.BucketSize)
	require.Equal(t, 3, r.Concurrency)
	require.True(t, r.DisablePrivateIPs)
}

// TestLoadConfigANSEnvOverride asserts that the ans:// identity scheme, which
// is commented out in the embedded daemon.config.yaml, can be configured by
// environment alone, with its lists comma-separated. This depends on its keys
// being registered in registerReconcilerDefaults.
func TestLoadConfigANSEnvOverride(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.False(t, cfg.Reconciler.Identity.ANS.Enabled)
	require.Empty(t, cfg.Reconciler.Identity.ANS.TrustedLogHosts)

	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_ENABLED", "true")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_TRUSTED_LOG_HOSTS", "log.example.com,log2.example.com:8443")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_ROOT_KEYS", "example-log+1a2b3c4d+AjBZ")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_ALLOW_UNPINNED_ROOT_KEYS", "true")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_ROOT_KEYS_TTL", "5m")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_STATUS_CACHE_TTL", "20s")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_STALE_GRACE", "2h")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_TIMEOUT", "3s")
	t.Setenv("DIRECTORY_DAEMON_RECONCILER_IDENTITY_ANS_CLOCK_SKEW", "5s")

	cfg, err = loadConfig()
	require.NoError(t, err)

	ans := cfg.Reconciler.Identity.ANS
	require.True(t, ans.Enabled)
	require.Equal(t, []string{"log.example.com", "log2.example.com:8443"}, ans.TrustedLogHosts)
	require.Equal(t, []string{"example-log+1a2b3c4d+AjBZ"}, ans.RootKeys)
	require.True(t, ans.AllowUnpinnedRootKeys)
	require.Equal(t, 5*time.Minute, ans.RootKeysTTL)
	require.Equal(t, 20*time.Second, ans.StatusCacheTTL)
	require.Equal(t, 2*time.Hour, ans.StaleGrace)
	require.Equal(t, 3*time.Second, ans.Timeout)
	require.Equal(t, 5*time.Second, ans.ClockSkew)
}

// TestLoadConfigRoutingAddressEnvOverride asserts that the advertised routing
// endpoints can be set by environment alone. They have no default and are absent
// from the embedded daemon.config.yaml, so this depends on them being registered
// in registerServerDefaults.
func TestLoadConfigRoutingAddressEnvOverride(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.Server.Routing.DirectoryAPIAddress)
	require.Empty(t, cfg.Server.Routing.DirectoryOCIAddress)

	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_DIRECTORY_API_ADDRESS", "dir.example.com:8888")
	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_DIRECTORY_OCI_ADDRESS", "ghcr.io/org/agents")

	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, "dir.example.com:8888", cfg.Server.Routing.DirectoryAPIAddress)
	require.Equal(t, "ghcr.io/org/agents", cfg.Server.Routing.DirectoryOCIAddress)
}

// TestLoadConfigRoutingAddressEnvOverrideWithUserConfig asserts the same holds
// for a user-supplied config file that does not declare the keys, since --config
// is read as-is without merging the embedded defaults.
func TestLoadConfigRoutingAddressEnvOverrideWithUserConfig(t *testing.T) {
	originalOpts := opts
	dataDir := t.TempDir()

	configPath := filepath.Join(dataDir, DefaultConfigFile)
	require.NoError(t, os.WriteFile(configPath, []byte(defaultConfigYAML), 0o600))

	opts = &Options{DataDir: dataDir, ConfigFile: configPath}

	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Setenv("DIRECTORY_DAEMON_SERVER_ROUTING_DIRECTORY_OCI_ADDRESS", "ghcr.io/org/agents")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "ghcr.io/org/agents", cfg.Server.Routing.DirectoryOCIAddress)
}

// TestLoadConfigExtractorEnvOverride asserts the extractor settings can be set
// by environment alone. They have no defaults and are absent from the embedded
// daemon.config.yaml, so this depends on them being registered in
// registerServerDefaults — AutomaticEnv cannot discover keys Viper has never
// seen.
func TestLoadConfigExtractorEnvOverride(t *testing.T) {
	originalOpts := opts
	opts = &Options{DataDir: t.TempDir()}
	t.Cleanup(func() {
		opts = originalOpts
	})

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.Server.Extractor.RemoteAddr)
	require.Empty(t, cfg.Server.Extractor.AssetDir)
	require.Empty(t, cfg.Server.Extractor.OASFURL)

	t.Setenv("DIRECTORY_DAEMON_SERVER_EXTRACTOR_REMOTE_ADDR", "localhost:31234")
	t.Setenv("DIRECTORY_DAEMON_SERVER_EXTRACTOR_ASSET_DIR", "/tmp/assets")
	t.Setenv("DIRECTORY_DAEMON_SERVER_EXTRACTOR_OASF_URL", "https://schema.example.com")

	cfg, err = loadConfig()
	require.NoError(t, err)
	require.Equal(t, "localhost:31234", cfg.Server.Extractor.RemoteAddr)
	require.Equal(t, "/tmp/assets", cfg.Server.Extractor.AssetDir)
	require.Equal(t, "https://schema.example.com", cfg.Server.Extractor.OASFURL)
}

// TestLoadConfigExtractorEnvOverrideWithUserConfig asserts the same holds for a
// user-supplied config file that does not declare the keys, since --config is
// read as-is without merging the embedded defaults.
func TestLoadConfigExtractorEnvOverrideWithUserConfig(t *testing.T) {
	originalOpts := opts
	dataDir := t.TempDir()

	configPath := filepath.Join(dataDir, DefaultConfigFile)
	require.NoError(t, os.WriteFile(configPath, []byte(defaultConfigYAML), 0o600))

	opts = &Options{DataDir: dataDir, ConfigFile: configPath}

	t.Cleanup(func() {
		opts = originalOpts
	})

	t.Setenv("DIRECTORY_DAEMON_SERVER_EXTRACTOR_REMOTE_ADDR", "oasf-sdk:31234")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "oasf-sdk:31234", cfg.Server.Extractor.RemoteAddr)
}

// TestLoadConfigLocalRegistryCredentialEnvOverride asserts that the reconciler
// local registry credentials can be set by environment alone, including for a
// user-supplied config file that does not declare them, so a token never has to
// be written into the config.
func TestLoadConfigLocalRegistryCredentialEnvOverride(t *testing.T) {
	dataDir := t.TempDir()

	configPath := filepath.Join(dataDir, DefaultConfigFile)
	require.NoError(t, os.WriteFile(configPath, []byte(defaultConfigYAML), 0o600))

	for name, configFile := range map[string]string{
		"embedded config":    "",
		"user-supplied file": configPath,
	} {
		t.Run(name, func(t *testing.T) {
			originalOpts := opts
			opts = &Options{DataDir: dataDir, ConfigFile: configFile}

			t.Cleanup(func() {
				opts = originalOpts
			})

			cfg, err := loadConfig()
			require.NoError(t, err)
			require.Empty(t, cfg.Reconciler.LocalRegistry.Username)
			require.Empty(t, cfg.Reconciler.LocalRegistry.Password)

			t.Setenv("DIRECTORY_DAEMON_RECONCILER_LOCAL_REGISTRY_AUTH_CONFIG_USERNAME", "registry-user")
			t.Setenv("DIRECTORY_DAEMON_RECONCILER_LOCAL_REGISTRY_AUTH_CONFIG_PASSWORD", "registry-token")

			cfg, err = loadConfig()
			require.NoError(t, err)
			require.Equal(t, "registry-user", cfg.Reconciler.LocalRegistry.Username)
			require.Equal(t, "registry-token", cfg.Reconciler.LocalRegistry.Password)
		})
	}
}

// TestEmbeddedZot tests the embedded Zot server.
func TestEmbeddedZot(t *testing.T) {
	address := storeconfig.DefaultRegistryAddress
	rootDirectory := "/tmp/agntcy/dir/oci/"

	go func() {
		ctx := runEmbeddedZot(context.Background(), address, rootDirectory)

		defer ctx.Done()
	}()

	var (
		zotIsReady bool
		err        error
	)

	for range 10 {
		zotIsReady, err = isZotReady(address)
		if err == nil && zotIsReady {
			break
		}

		time.Sleep(1 * time.Second)
	}

	require.NoError(t, err)
	require.True(t, zotIsReady)
}

// TestRunEmbeddedZotPortInUseShutsDownOnce asserts that an embedded zot whose
// port is already taken stops without shutting the controller down twice: the
// second Shutdown closes the metrics stop channel again and panics with
// "close of closed channel". The returned context must also carry the bind
// error as its cause so the daemon exits nonzero.
func TestRunEmbeddedZotPortInUseShutsDownOnce(t *testing.T) {
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = listener.Close()
	})

	// The controller keeps cache.db open for the life of the process, so a
	// t.TempDir would fail to remove it on Windows.
	rootDirectory, err := os.MkdirTemp("", "dir-embedded-zot-") //nolint:usetesting // t.TempDir fails its cleanup on Windows, see above
	require.NoError(t, err)

	t.Cleanup(func() {
		_ = os.RemoveAll(rootDirectory)
	})

	ctx := runEmbeddedZot(context.Background(), listener.Addr().String(), rootDirectory)

	select {
	case <-ctx.Done():
	case <-time.After(30 * time.Second):
		t.Fatal("embedded zot did not stop after failing to bind its port")
	}

	// On the buggy code the goroutine waiting on ctx.Done calls Shutdown a
	// second time right after cancellation, which panics.
	time.Sleep(100 * time.Millisecond)

	cause := context.Cause(ctx)
	require.Error(t, cause)
	require.NotErrorIs(t, cause, context.Canceled)
}
