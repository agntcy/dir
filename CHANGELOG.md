# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **Gateway**: with `http_gateway.catalog_signing_key_file` set to a P-256 private key (Helm: `httpGateway.catalogSigning.existingSecret`), the gateway signs every AI Catalog document it serves as the catalog operator, under the spec's `did:web` catalog profile, and serves the operator's DID document at `/.well-known/did.json`. The operator is the `did:web` of `public_url`, which must then be https with no port and no path; it becomes the catalogs' `host.identifier` and the contributor of their Trust Manifests. Each signature expires after `http_gateway.catalog_signature_lifetime` (Helm: `httpGateway.catalogSigning.signatureLifetime`, default 24h) (#2626)
- **Server**: Directory stores the artifact descriptor of every module and checks it on push and sync, refusing a record whose artifact has no payload, an invalid digest or URL, or embedded bytes that do not match. Artifact URLs may be http or https; `ingest.https_only` (server) and `indexer.https_only` (reconciler) require https (#2643)
- **CLI**: `dirctl export`, `dirctl install`, `dirctl install run` and `dirctl install upgrade` fetch the module artifact they need when the record only links it, over https, and check it against the artifact's digest and size. `--allow-http` also allows plain http, `--allow-private` private or local addresses (the scan's `allow_insecure_transport` and `allow_private_endpoints`); `--max-artifact-size` bounds the payload (default 64 MiB). A batch `dirctl export` skips, with a warning, a record whose artifact cannot be fetched, and a batch `--format agent-skill` export of a markdown skill replaces `<output-dir>/<name>/` as a bundle's does (#2644)
- **CLI**: `dirctl export --format mcp` writes the MCP server definition (`server.json`) a record stores, as stored, and `--format a2a` writes the stored Agent Card as stored, so both match their artifact's digest (#2644)
- **CLI**: `dirctl import --type ai-catalog` is documented: it imports one AI Catalog document, or a directory of them, each as one record that stores the document as published. `dirctl export --format ai-catalog` (and `format=ai-catalog` in the export API) writes that document back as stored, so its digest and its publisher's signature still verify (#2646)
- **API**: the AI Catalog filter takes `digest=` (records with a module artifact of that digest), and `type=application/mcp-server+json`. Catalog listings (`/v1/agents`, `/v1/catalog`) link the nested catalog of a record with several artifacts at its `ai-catalog` export, which serves it; a record's detail (`/v1/agents/<cid>`) embeds it. The well-known catalog lists four sub-catalogs: A2A, MCP (`server.json` and Server Cards), Agent Skills (SKILL.md and bundles) and AI Catalogs (#2651)
- **Reconciler**: the A2A, MCP and skill scans read the Agent Card, `server.json` or skill from the module's `artifact`, where OASF 1.2.0 records keep it, fetch one the record only links (unless `disable_endpoint_scan` is set) under the scan's private-address and http settings, checked against the artifact's digest and size, and read `card_data` or module data only for records without an artifact (#2654)
- **Reconciler**: a linked AI Catalog is fetched the same way and its entries are scanned as an embedded catalog's are, each finding names the catalog entry it came from as its `location`, each `ScanReport` entry carries the entry's `digest`, and the MCP scan reads `application/mcp-server+json` entries, the type Directory publishes MCP servers as; an endpoint several entries declare is scanned once and every entry gets its verdict (#2654)
- **Reconciler**: the scan also fetches the sub-catalogs an AI Catalog links (up to 5, one level down, each checked against its entry's digest) and scans their entries with the catalog's; each has its own verdict, and the sub-catalog's entry gets the verdict on what it lists. A sub-catalog that cannot be fetched is a failed entry, and the scan is partial, or failed and retried on its backoff when nothing else was scanned. A scan reads the first 20 entries of a catalog and of each sub-catalog (#2654)

### Security
- **Deps**: bump Go to 1.27.5 (CVE-2026-97044, CVE-2026-97047, CVE-2026-97048, CVE-2026-97049, CVE-2026-97050, CVE-2026-97053), `golang.org/x/net` to v0.64.0 and grpc-health-probe to v0.4.64, and refresh the busybox and Python base image digests
- **Deps**: zot v2.1.24 (Helm chart v0.1.139) and the Bitnami PostgreSQL image digest, which pick up patched `containerd`, `golang.org/x/net`, OpenSSL, krb5, glibc and SQLite packages
- **Helm**: leave out Zot's `helm test` hook pods, which pull `alpine:3.18`. Nothing runs `helm test`, and deployments are unchanged, but Alpine 3.18 is past end of life, so it no longer receives security updates and scanners report it as having no data rather than as clean. Anything that resolves images by rendering the chart no longer picks it up
- **Reconciler**: the scan task strips line breaks from the scanner's skip reason before logging it, so a record or the server it names cannot forge log entries
- **Gateway UI**: `cross-spawn` 7.1.2 and `minimatch` 11.0.12 in the dev toolchain (GHSA-ghv9-86vm-4v8m, GHSA-m6qr-m48x-3xhh, GHSA-w3gc-668g-rf8f, GHSA-cf2h-pxjq-68xw, GHSA-c859-jr93-m5j4, GHSA-hqmv-qgp3-jx75)
- **Docs**: `wcmatch` 11.2 in the MkDocs stack (GHSA-53pm-wgxf-c6qf), which needs Python 3.11 or later

### Changed
- **CLI**: `dirctl export --format agent-skill` writes a skill bundle archive when that is what the record stores, so `agent-skill-bundle` is no longer listed; it stays as an alias, also in the `ExportAgent` API, whose responses now carry `application/gzip` for a bundle whichever of the two is asked for (#2644)
- **CLI**: `dirctl import` uses dir-importer v1.6.0 and its default config stamps records with OASF 1.2.0, so the imported A2A card, MCP server or skill is only in its module's `artifact`, with its digest and size. A config saved by an earlier `dirctl import` keeps its `schema_version`. With `--mode auto`, a local OASF model set up before OASF 1.2.0 was published needs `dirctl init --yes` once (#2645)
- **API**: **BREAKING**: AI Catalog entries link each module's artifact under the artifact's digest and media type: an embedded artifact at the record's export (`/v1/agents/<cid>/export?format=a2a|mcp|agent-skill|ai-catalog`, which serves it as stored), a linked one at its own URL. Identifiers are `urn:air:<public_url host>:org.agntcy/ref/<cid>[:<kind>]`, and the well-known sub-catalogs are `urn:air:<host>:org.agntcy/catalog:<kind>`. Modules without an artifact are projected from module data as before (#2648)
- **API**: **BREAKING**: AI Catalog entries carry spec 0.9's `trustManifests` instead of `trustManifest`. The Directory is each manifest's `contributor`, under its catalogs' `host.identifier`, with one manifest per signer whose signature it verified; the signer, and for a keyless signature its OIDC issuer, are in the manifest's `org.agntcy.dir.security.v1.Signer` extension. `Attestation.size` is a JSON number instead of a string, signatures that failed verification are no longer listed, and inline entries carry a `digest`, the SHA-256 of their JCS-canonical data (#2625)
- **Routing**: The DHT and GossipSub republish tasks now run separately. `routing.republish_interval` still sets the interval for both, and its default is now 22h (was 36h). Provider records and remote labels are kept for 48h. `routing.gossipsub.republish_interval` can set a different interval for GossipSub only, and `routing.gossipsub.republish_delay` (default 5ms) sets the pause between two records in a GossipSub round (#2503)

### Fixed
- **Server**: SQLite enables foreign keys on every pooled connection, not only the first. On the others, deleting a record did not cascade to its modules, skills and locators, and a record pushed again after a delete listed each module twice (#2641)
- **Gateway UI**: the detail view shows the document an entry links by `url` with its `digest` (only the link and digest when it cannot be fetched), lists the entries of a linked nested catalog, and downloads an entry from its `url`; it no longer reads a CID out of identifiers (#2655)
- **Gateway**: `GET /v1/agents/{id}` also takes an entry identifier, and adds to each scan report summary that scanner's findings and, for an AI Catalog, the verdict on each of its entries; the UI shows one artifact and a catalog differently, with each catalog entry's scan (#2655)
- **Gateway**: AI Catalog documents (`/.well-known/ai-catalog.json`, `/v1/catalog`, nested exports) leave out Directory-only extensions, which `GET /v1/agents` keeps along with the artifact size; a type-filtered `/v1/catalog` lists a record with several artifacts as its artifact of that type; record-signature attestations point at `GET /v1/agents/{cid}/signatures/{digest}` instead of embedding the signature (#2655)
- **Gateway**: `GET /v1/catalog` (and the well-known's sub-catalogs) with no `page_size` serves its default page of 20 entries, with the next page's token in its paging extension, instead of an index of nested pages of 100 (#2622): a catalog stays one document of a bounded size (#2655)
- **Gateway**: the Trust Manifests in which this Directory attests the record signatures it verified are served on `GET /v1/agents` only: it does not sign them, so AI Catalog documents leave them out (#2655)

## [v1.9.2] - 2026-11-25

### Added
- **Docs**: a Rust SDK page, linked from the SDK index and the README (#2518)

### Changed
- **Docs**: the content-policy page documents `source` on signature, scan and identity facts. A scan can be local, imported or unspecified; a signature or identity claim is local only when this node has stored a result (#2529)

### Fixed
- **Client**: the default server address is `127.0.0.1:8888`. `0.0.0.0:8888` is not a dial address, so a client with no server configured could not connect to a local daemon (#2536)
- **Client**: an `Unavailable` connection error names the server address that was dialled. The gRPC status code and details are unchanged (#2535)
- **CLI**: the daemon warns when `runtime.adapter.type` (`DIRECTORY_DAEMON_RUNTIME_ADAPTER_TYPE`) is ignored because `runtime.adapter_types` is set. The list still wins. `runtime.adapter.type` no longer has a default, so a config that sets neither still runs docker alone (#2534)
- **CI**: the agent-skills import workflow parses again. Replacing `DIRCTL_PATH` with `DIR_MCP_PATH` had dropped the step's `env` key, so GitHub rejected the file on every push (#2520)

### Security
- **CLI**: the `dir-ctl` image upgrades every Alpine package at build, so `libcrypto3` and `libssl3` pick up 3.5.9-r1 (CVE-2026-88822, CVE-2026-88823, CVE-2026-95691, CVE-2026-95692, CVE-2026-107496) (#2522)
- **Deps**: `containerd` v2.4.2 (CVE-2026-95839) and `mcp-go` v1.6.0 (#2521, #2537)
- **Deps**: zot Go module v2.1.23 and Helm chart v0.1.134, Bitnami PostgreSQL chart 18.12.20 and its image digest, and Go module patches including `go.yaml.in/yaml/v3` v3.0.6 (#2508, #2505, #2527, #2507)

## [v1.9.1] - 2026-11-18

### Added
- **Policy**: `ScanFacts` and `ScannerResult` carry a `failure_reason`, so a policy can tell a local scanner outage (`scanner-timeout`, `scanner-crashed`) from a defect of the record or its endpoint (`source-unreachable`, `endpoint-url-invalid`). `ScanFacts.failure_reason` is set when every failed scanner agrees, and a change of reason invalidates the cached verdicts that read it (#2501)

### Changed
- **CLI**: `dirctl routing list` and `dirctl routing search` print a column-aligned table instead of one `%v` line; `search` also shows the providing peer, the match score and the matched labels. The `json`, `jsonl` and `raw` outputs are unchanged (#2495)
- **Deps**: gateway UI updates: `vite` v8.3.6, `svelte` v5.57.3, `tailwindcss` v4.3.5 (#2506)

### Fixed
- **Policy**: a negative `policy.refresh_interval` is refused at load. It used to load and made every request start a refresh (#2496)
- **Policy**: the verified and revoked signature projections pick the signer with the lowest `signer_key`, so the projected signer no longer depends on verification time or row order (#2502)

### Security
- **Deps**: bump Go to 1.27.4 (stdlib CVE-2026-97054), grpc-health-probe to v0.4.63, cosign to v3.1.4 and sigstore to v1.11.3. The `ThalesIgnite/crypto11` replace is removed, because cosign now imports `eclipse-keypont/crypto11` directly. Renovate now moves the Go version and the `golang` builder image in one PR (#2510)
- **Deps**: `go.opentelemetry.io/otel/sdk/log` v1.47.0, fixing the attribute length limit bypass CVE-2026-128085 / GHSA-q7gw-24fr-5p69 (#2504)

## [v1.9.0] - 2026-11-11

### Added
- **Identity**: AGNTCY identity claims and badge verification. A record names an `agntcy://` Agent ID in `agntcy.dir/identity`; the reconciler checks the claim with an external verifier and, by default, requires an Agent Badge that binds that Agent ID to the record CID. The integration is opt-in. An expired claim that had verified invalidates the policy verdicts that depended on it (#2292)
- **API**: `GET /v1/catalog` returns an AI Catalog document for a filtered page of entries, used by nested-catalog URLs in the well-known document (#2448)
- **Search**: `RecordSummary` carries `trusted`, `verified` and an optional `safe`, matching the `TRUSTED`, `VERIFIED` and `SCAN_SAFE` filters and the AI Catalog badges; `safe` is unset when no scanner reached a verdict (#2399)
- **API**: nested-catalog entries in the well-known AI Catalog are tagged with the content they list: `a2a`, `mcp` or `skills` (#2492)
- **Policy**: reads are decided by operation policies at `pull` and `search`. Each policy names the verdicts it requires and carries its own mode (`off`, `shadow` or `enforce`); `shadow` logs the decision and still serves the record. A `search` policy is compiled into the query. Evaluation policies can read what this node has observed: signature, scan and identity claims, including `finding_count` and whether a scan report was produced locally or imported. `indexed_at` is the time this node first indexed the record. A metadata change supersedes only the cached verdicts that read it, and a policy version change is logged when its records are re-evaluated (#2425, #2434, #2450, #2416, #2426, #2430, #2447, #2429, #2431, #2432, #2489)
- **Policy**: OPA and CEL policies are checked when they load. A verdict key must name a configured evaluation policy, and an evaluation policy cannot read verdicts (#2453, #2445)
- **CLI**: `dirctl init` can install the security scanners (#2421)
- **CLI**: `dirctl daemon` drops descriptors of processes that have exited and tells a reused PID from the original, configured with `runtime.adapter.process` (#2373)
- **Reconciler**: the sync and publish jobs take `criteria.skills`. Publish also takes `criteria.trusted`: unset applies no signature filter, `true` keeps records with a verified signature, and `false` keeps records with none (#2391, #2395)
- **Skill**: references for identity claims, content policies and runtime workloads, including the notes for upgrading a v1.8 node (#2378)

### Changed
- **Client**: **BREAKING**: `resolvers.Resolver.Resolve` now accepts `opts ...resolvers.Option`. External resolver implementations must add this variadic parameter; implementations that do not need claim input or validity output may ignore it. Existing call sites remain compatible (#2292)
- **API**: **BREAKING**: the well-known AI Catalog is a regular `AICatalog` document. `collections` and `WellKnownCatalog` are removed; protocol groupings are nested-catalog `entries` pointing at `GET /v1/catalog`. Identifiers use `urn:air:`, `mediaType` is dropped in favour of `type`, and `metadata` is renamed `extensions` with reverse-DNS keys (#2448)
- **API**: **BREAKING**: `Workload.addresses` and `Workload.ports` are removed; read endpoints from `locators`. The `DiscoveredWorkload` CRD drops the Addresses and Ports print columns (#2299)
- **Policy**: **BREAKING**: the `policy.enforcement` block is removed. The policies it named, and the single `search` and `fetch` modes, are written as policies at `pull` and `search`, each with its own mode. `fetch` is named `pull`, and `dir_policy_gate_fetches_excluded_total` is now `dir_policy_gate_pulls_excluded_total`. `refresh_interval` moves to `policy.refresh_interval`. A configuration or environment variable that still sets the retired block, or that sets `policy.operations`, `policy.evaluations` or the whole `policy` block, is refused at startup and the replacement is named. A read whose verdicts cannot be loaded is refused rather than served (#2455, #2458, #2465)
- **Helm**: the dirctl chart's policy CronJobs are removed. Prune, sync and publish run as reconciler tasks (#2393)
- **Reconciler**: the sync job no longer falls back to the `network_security` domain when none is configured. An empty domain list stays empty, and the job requires at least one domain or skill (#2392)
- **CLI**: `dirctl runtime list --output json` and `--output jsonl` print each workload as discovery returns it. The text summary groups repeated locators, skills, domains and authors under one label and prints the runtime once (#2366)
- **CLI**: `dirctl daemon` writes its default configuration to disk, and that default leaves the scanner off (#2418, #2420)
- **Helm**: the OASF subchart is pulled from `oasf-server` v2. One server image serves every schema version, each schema mounted from `ghcr.io/agntcy/oasf-schema`. Schema 0.7.0 is no longer served (#2451)
- **Deps**: bump Go to 1.27.3, `golang.org/x/crypto` to the post-`openpgp`-removal pseudo-version (GO-2026-5932), zot to v2.1.23 (Helm chart v0.1.132), grpc-health-probe to v0.4.61, cisco-ai-skill-scanner to 2.3.2, the PostgreSQL and Alpine image digests, and the gateway UI to SvelteKit 3 with `undici`/`minimatch` patched. The reconciler scanner image now installs the patched `litellm` over mcp-scanner's exact pin and rebuilds skill-scanner's cel-go helper with the pinned Go toolchain instead of shipping the wheel's prebuilt binary. Also `grpc-gateway` v2.33.0, `libp2p` v0.51.0, `oras-go` v2.7.0, SPIRE v1.15.5, `ans-sdk-go` v0.1.20, `prometheus/client_golang` v1.25.0, `zitadel/oidc` v3.51.14 and `golang.org/x/mod` v0.42.0 (#2413, #2442, #2444, #2410, #2409, #2386, #2385, #2388)

### Fixed
- **Server**: referrer pull responses are carried as protojson bytes (#2463)
- **Importer**: the static enricher is selected by its correct name, and import writes a default configuration when `--config` is omitted (#2417)
- **Reconciler**: the publish job rejects an invalid `limit` or `interval` (#2394)
- **Docs**: `dirctl import` help documents directory input and the OASF type (#2032)

### Security
- **Reconciler**: the scanner image no longer carries the Go stdlib CVEs of skill-scanner's bundled cel-go helper or `litellm` CVE-2026-114612 / GHSA-g5ff-637f-6q2m
- **UI**: `undici` CVE-2026-* advisories (8) and `minimatch` GHSA-g3hv-75wg-m249 are resolved; `@sveltejs/kit` GHSA-27mw-82g8-phjj and GHSA-pfhg-q3qv-9q6r by the SvelteKit 3 upgrade
- **Deps**: updates for `klauspost/compress` v1.20.2 (#2460), `golang.org/x/net` v0.62.0 (#2423), `github.com/go-jose/go-jose/v4` v4.1.6 (#2422) and `github.com/go-chi/chi/v5` v5.4.0 (#2401)

## [v1.8.0] - 2026-10-15

### Added
- **Identity**: verifiable identity and ownership claims. A record declares its subjects in the `agntcy.dir/identity` and `agntcy.dir/owner` annotations; the publisher signs a claim and pushes it as a referrer, and the reconciler verifies it against the subject's current keys. Includes `identity.v1` claim types (#2221), claim signing and verification with detached JWS (#2223), key resolvers for `dns:`, `https://`, `did:web`, `did:key` and `spiffe://` subjects with an SSRF-guarded `safefetch` client (#2242), claim storage, `IdentityService` (`GetIdentityStatus`, `Resolve`) and claim search filters (#2257), the Go SDK and `dirctl identity` commands (#2261), the reconciler verification task (#2262), and documentation (#2289, #2212)
- **Identity**: `ans://` claims verify through the Agent Name Service. The claim's identity certificate is trusted once a transparency log on `reconciler.identity.ans.trusted_log_hosts` attests it for the agent; `dirctl identity claim --cert` takes the certificate (#2173, #2174, #2300, #2304)
- **Policy**: content policy framework (#2205). Validators gain `opa` (#2204) and `cel` (#2224) providers and an `evaluate` op that turns a validator into a content policy (#2266); per-record verdicts are persisted (#2226) and produced by a new reconciler policy task (#2229), which runs as soon as a record is pushed (#2271)
- **Policy**: enforcement of content policies on every read path. The database gate covers search, catalog, resolve and filter values (#2235); reads by CID, referrers and export (#2237); the peer RPC (#2238); and explicit-CID publication and identity status lookups (#2241). Enforcement is configured per kind of read (`search`, `fetch`) as `off`, `shadow` or `enforce` and is reported through `dir_policy_gate_*` metrics (#2248). A new policy is enforced once its verdicts cover the records (#2249). `PolicyAuditService` serves excluded records to named auditors and logs every call (#2253). A candidate policy can be tried before it is deployed (#2275). End-to-end coverage in `tests/e2e/policy` (#2267)
- **Reconciler**: `prune-untrusted` job (#2220) with a signature status filter, `prune.criteria.signature_statuses` (`verified`, `failed`, `unsigned`) (#2312), and `sync-netsec` job (#2298), which move the `prune-untrusted` and `sync-netsec` Kubernetes CronJobs into the reconciler (#2136, #2294)
- **Runtime**: transport-neutral `locators` on workloads (#2302). `ListWorkloadsRequest` filters workloads by name, skills, domains, authors, schema versions, locator protocols, runtime types and reachability (#2332)
- **Search**: `ListRecordSummaries` RPC for paginated, database-backed record summaries (#2328, #2259)
- **CLI**: per-context `sigstore` settings for `dirctl sign`, `push --sign`, `import --sign` and `verify`, also set with `DIRECTORY_CLIENT_SIGSTORE_*` (#2260)
- **CLI**: `dirctl` is published to WinGet as `AGNTCY.dirctl`, with a Windows zip attached to each stable release and a privacy policy in `cli/PRIVACY.md` (#2335, #2334)
- **UI**: AI Catalog filters, sort and pagination are kept in the URL (#2311, #1937)
- **UI**: gateway static files are rebuilt on Renovate updates, with a pre-commit warning when they are stale (#2324)

### Changed
- **Dir**: **BREAKING**: `naming.v1` is removed. Identity claims replace domain-name verification, so the naming API, `dirctl naming`, the `naming` server config, the name reconciler task, its Helm values and environment variables, and the `name_verifications` table (migration `005_drop_name_verifications`) are gone. `Client.Resolve` now calls `IdentityService.Resolve`; `dirctl identity resolve` and `install outdated` keep working (#2263, #2219)
- **CLI**: **BREAKING**: `dirctl mcp serve` and the embedded `dir-mcp` dependency are removed. Install `dir-mcp` separately; `dirctl import` with the LLM enricher now launches it from `PATH` and stops with install instructions when it is missing. `Client.GetVerificationInfo` and `GetVerificationInfoByName` are removed, use `GetIdentityStatus`. The built-in `org.agntcy/directory` record is skill-only, and MCP entries written by earlier `dirctl init` runs are still removed by `dirctl uninstall` (#2297)
- **Dir**: **BREAKING**: `RequestRegistryCredentials` is granted only by an authorization rule that names the caller's SPIFFE ID (exactly, or a prefix ending in `*`); a trust-domain rule no longer grants it. Deployments that let peers sync through a trust-domain rule must add a rule naming each peer, for example `p,spiffe://partner.org/ns/dir/sa/dir-apiserver,/agntcy.dir.store.v1.SyncService/RequestRegistryCredentials`. The default Helm and OpenShift policies named a service path that matched nothing and are corrected (#2246, #2245)
- **Dir**: `oasf_api_validation` is replaced by a `validators` list (`provider`, `op`, `config`) (#2158), nested under `policy` (#2303). The `content_policies` ConfigMap is renamed `policies` (#2210). The policies directory holds OPA and CEL files as well as other policy content
- **API**: `Workload.addresses` and `Workload.ports` are deprecated in favour of `locators` and are still populated (#2302, #2299)
- **Deps**: bump Go to 1.27.2, zot to v2.1.22, grpc-health-probe to v0.4.59, cisco-ai-mcp-scanner to 4.8.6, PostgreSQL, Helm zot chart (v0.1.125, v0.1.126), `golang.org/x/*`, `google.golang.org/grpc` v1.84.0, `libp2p` v0.50.0, `opa` v1.21.0, `grpc-gateway` v2.31.0, `sigstore` v1.11.0, `k8s.io/apimachinery` v0.37.1, `zitadel/oidc` v3.51.3, `go-spiffe` v2.8.2, and other modules (#2190, #2192, #2195, #2200, #2202, #2203, #2230, #2280, #2283, #2285, #2286, #2287, #2288, #2317, #2326)

### Fixed
- **Client**: signatures from `dirctl sign --key` with an Ed25519 key (Ed25519ph) now verify (#2243, #2231)
- **Client**: client connections no longer perform gRPC service-config resolution (#2269, #2258)
- **Dir**: `IsReady` counts only a real registry not-found or unsupported answer as reachable (#2252)
- **Dir**: annotation search matches the key and the value on the same row (#2356)
- **API**: a nil request in `MatchesFilters` matches everything (#2360)
- **UI**: `vite.config.ts` (#2331)
- **CI**: the `Success` gate fails explicitly and reports on merge groups (#2247)
- **Docs**: link check skips `okta.com` (#2273)
- **Tests**: event stream timeout test matches the timeout status code (#2255)

### Security
- **Deps**: updates for `golang.org/x/net` v0.60.0 (#2306), `containerd` v2.3.6 (#2185), `golang.org/x/crypto` v0.57.0 (#2201), `google.golang.org/grpc` v1.84.0 (#2203), `sigstore/rekor` v1.5.4, which drops `golang.org/x/crypto/openpgp` (GO-2026-5932) (#2225), `brace-expansion` (#2272), `urllib3` (#2254), and the PostgreSQL and zot images used by the test environments (#2236)
- **Deps**: Go 1.27.2 and refreshed images clear the fixable Go standard library, `golang.org/x/net`, `litellm` and `zlib` findings from the `dir-apiserver`, `dir-ctl` and `dir-reconciler` images, and log injection in the HTTP gateway is fixed (#2362)

## [v1.7.1] - 2026-09-22

### Added
- **Search**: `ListFilterValues` RPC for distinct filter values (#2121, #2012)
- **CLI**: `dirctl install upgrade [name...]` moves installed packages to a newer version, with `--pre`, `--include-pinned`, `--agents`, `--project`, `--dry-run`, and `--yes`. Every replacement is fetched before anything is touched, so a record that cannot be pulled leaves the existing install alone; a server key the new version renamed is then stripped by name from the manifest row, since only the row knows what the old version wrote. Naming a package upgrades it even if pinned and releases the pin; one package failing does not strand the rest of the run (#2156, #2030)
- **CLI**: `dirctl install prune` drops manifest rows whose artifacts are gone, with `--dry-run`. Rows go stale when a skill folder is deleted by hand or a repository is moved after a `--project` install (#2134, #2133)
- **CLI**: `dirctl search -o raw | dirctl install` installs every piped reference, one per line (#2134, #2133)
- **CLI**: `dirctl install list` lists installed packages, and `dirctl install list <name>` one package's installed artifacts (#2132, #2029)
- **CLI**: `dirctl install outdated` reports packages with a newer version, with `--all`, `--exit-code`, `--pre`, and `--include-pinned` (#2132, #2029)
- **CLI**: `dirctl install pin` / `unpin` hold an installed package at its version and release the hold (#2132, #2029)
- **CLI**: `-o raw` prints one value per line for list results, instead of Go's unsplittable `[a b]` form. Affects `search`, `delete`, and `routing list` (#2134, #2133)
- **CLI**: semver comparison and the install manifest (#2123)
- **Dir**: policies directory config and Helm ConfigMap for policy files (#2151)
- **Helm**: optional OASF-SDK extractor server subchart (#2073)
- **Scan**: persist scan failures and expose them to search (#2095)
- **UI**: recommend catalog tags from a description (#2105)
- **UI**: warning icon for unsafe records (#2094)

### Changed
- **Catalog**: `GET /v1/tags` no longer returns record annotations as tags (#2012)
- **CLI**: installing a skill replaces its folder's whole contents instead of writing one file into it, so a reference file the new version dropped is no longer orphaned. The folder is `dirctl`'s, named after the record: nothing you add inside it survives a reinstall, and the way to change an installed skill is to push a new version and upgrade. The bundle path already behaved this way; single-file skills now match it (#2156, #2030)
- **CLI**: `dirctl init` records what its MCP server & skills step installs in the install manifest, with `origin: builtin`, so `org.agntcy/directory` shows up in `dirctl install list`, is version-checked against the `dirctl` binary by `install outdated`, and can be removed by `dirctl uninstall`. `dirctl init --remove` clears the rows too (#2156, #2030)
- **CLI**: **BREAKING** — a bare name resolves to the highest semantic version rather than the most recently pushed record. Affects `dirctl pull`, `info`, `export`, `install`, and `naming verify`. Pushing v1.9.0 after v2.0.0 used to make `dirctl install cisco.com/agent` install v1.9.0 while `dirctl install outdated` called v2.0.0 the latest, so a package one version behind reported as up to date. Releases beat prereleases; versions semver cannot order still fall back to newest-pushed (#2156, #2030)
- **CLI**: **BREAKING** — batch install and uninstall by search filters are removed. `--name`, `--module`, `--skill`, `--domain`, `--locator`, `--author`, `--version`, and `--limit` come off `dirctl install` and `dirctl uninstall`; filtering belongs to `dirctl search`, and `dirctl search | dirctl install` replaces the install half. `uninstall` takes one reference. `--all-versions` goes with them: two versions of one package share a skill folder and an MCP key, so only the highest is installed (#2134, #2133)
- **CLI**: **BREAKING** — the install manifest is the single source of truth for what is installed. `dirctl uninstall` reads it and never contacts the Directory, so it works with the server down or after the record has been deleted upstream, touches only the agents that actually hold the package, and reports a reference with no row as not installed. Packages installed by v1.7.0 or earlier have no row and are invisible to it; re-install them to record one (#2134, #2133)
- **CLI**: **BREAKING** — the manifest's `scope` is now `global` or a repository path, replacing the `project` literal, and `--project` installs are recorded. One manifest covers every repository on the machine. It is a local record and must not be committed: it holds absolute paths (#2134, #2133)
- **CLI**: **BREAKING** — install and uninstall no longer print a line per unchanged agent. Skips and failures stay, and the tally still counts every outcome (#2134, #2133)
- **CLI**: **BREAKING** — `dirctl install list` no longer shows detected agents. That view is now `dirctl install agents`; `install list` lists installed packages (#2132, #2029)
- **CLI**: the install manifest records the server address each package was installed from, so a version check never compares a row against a Directory it did not come from. The address rather than the context name, since an endpoint override leaves the name in place (#2132, #2029)
- **Deps**: bump Go to 1.27.1, PostgreSQL, Zot, Alpine 3.24, dir-importer, dir-mcp, and other modules (#2084, #2168, #2111, #2116, #1990, #2131, #2112)

### Fixed
- **CLI**: the MCP server entry installed for the built-in `org.agntcy/directory` package honours `--context` and the connection flags. It read `current_context` regardless, so `dirctl --context prod init` wrote an entry pointing `dirctl mcp serve` at a different Directory than the command itself used (#2156, #2030)
- **CLI**: keep dirctl logs off stdout (#2016)
- **UI**: remove the Verified catalog filter (#2117)
- **Extractor**: restrict extractor results (#2106)
- **Store**: stop tagging referrers with their CID (#2108)
- **Routing**: fix routing query prefixes (#2053)
- **Search**: prevent orphaned search-index rows on OCI delete (#2067)
- **Scanner**: make MCP source and endpoint scans produce results (#2041)
- **Reconciler**: skip referrer tags in the indexer (#2049)
- **Reconciler**: readiness probe (#2071)

### Security
- **Deps**: updates for OpenTelemetry OTLP exporters, `containerd`, `golang.org/x/crypto`, `google.golang.org/grpc`, `etcd`, `moby/buildkit`, and scanned npm/python dependencies (#2162, #2163, #2130, #2098, #2074, #2092, #2044, #2055, #2114, #2056)

## [v1.7.0] - 2026-08-18

### Added
- **Search**: POST `/v1/search` with `dirctl search` parity (#2005)
- **Catalog**: POST `/v1/extract` for OASF taxonomy extraction (#2023)
- **Dir**: extractor in import-records workflow (#2015)
- **Routing**: `dirctl routing publish --all` support (#1988)
- **Dir**: split Directory API and OCI addresses for routing advertisement (#2021)
- **Client/CLI**: refresh OIDC token on the fly (#2026)
- **Extractor**: move OASF extractor to utils and unify resolution for dirctl and gateway (#2002)
- **Skill**: fix and update Directory skills (#2004)
- **Docs**: guide for choosing a Directory setup (#1970)

### Changed
- **GitHub**: additional vendor prefixes for import records (#2013, #2007)
- **Deps**: update `prometheus/client_golang`, `k8s.io/apimachinery`, `buf.build/go/protovalidate`, GitHub Actions, and `pymdown-extensions` (#1959, #1946, #2033, #1947, #1998)
- **Docs**: sidebar and link updates (#2011)

### Fixed
- **GitHub**: renew Directory token while signing records (#2034)
- **Dir**: upgrade dir-importer (#2020)
- **UI**: distinguish catalog status icons (#1955)
- **UI**: remove "all" media type filter (#1982)

### Security
- **Deps**: update `golang.org/x/mod` (#2024) and `github.com/go-git/go-git/v5` (#1997)

## [v1.6.3] - 2026-08-07

### Added
- **CLI**: `dirctl daemon config init` command (#1931)
- **CLI**: batch delete via variadic CIDs and `--stdin` (#1978)
- **CLI**: expose `RecordQuery` negation as exclude filters (#1987)
- **Search**: `CountRecords` RPC (#1962)
- **Search**: support negating a `RecordQuery` for exclude filters (#1983)
- **Dir**: configurable OIDC scopes (#1984)
- **Dir**: expand MCP scanner coverage with YARA/readiness and remote runner (#1775)
- **Dir**: separate filter counts and total counts on AI Catalog UI (#1927)
- **Helm**: configurable policy CronJobs in the dirctl chart (#1994)
- **Docs**: document Zot storage config for remote object storage (#1954)
- **Docs/Skill**: add security scanner install step to setup reference (#1961)

### Changed
- **CLI**: switch dirctl image runtime to Alpine (#1979)
- **CLI**: shared pluggable extractor (#1925)
- **Deps**: update Go patches (#1811)
- **Deps**: bump bitnami/postgresql digest (CVE-2026-40469), `pion/dtls/v3`, and `pion/stun/v3` (#1952, #1956, #1957)

### Fixed
- **Dir**: fix deleting from database (#1951)
- **Config**: preserve unknown top-level config sections across writes (#1942)
- **Catalog**: use decimal pagination tokens (#1936)
- **Tests**: start discovery workload after its record exists (#1941)

## [v1.6.2] - 2026-07-29

### Added
- **CLI**: `--project` scope flag for `dirctl install` and `dirctl uninstall` (#1894)
- **Dir**: `ListTags` endpoint for listing record tags (#1877)
- **Dir**: `TrustStatus` and Verified badge support (#1899)
- **Dir**: trusted, verified, and safe record filters (#1896)
- **Dir**: `Annotations` field in `RecordFilters` (#1898)
- **Dir**: tags filter for `ListAgents` endpoint (#1897)
- **UI**: Use `total_count` in `ListAgents` and AI Catalog UI (#1875)
- **UI**: Use new `ListTags` API in UI (#1893)

### Changed
- **Reconciler**: Bump scanner versions (#1879)
- **Deps**: Align and bump Zot and PostgreSQL across all environments (#1923)
- **Deps**: Update Helm Zot chart to v0.1.122, GitHub Actions, `golang.org/x/mod`, `klauspost/compress` (security), `cel-go` (security), `quic-go/webtransport-go` (security), `golang.org/x/text` (security), SPIRE (#1827–#1900)

### Fixed
- **Dir**: Backfill `artifact_media_type` column for existing records (#1924)
- **Dir**: Index `artifact.media_type` in database (#1911)
- **Dir**: Fix `ListAgent`'s tags filter (#1916)
- **Dir**: Fix type filter handling for skills (#1902)
- **Dir**: Apply catalog module filter to SQL (#1901)
- **Dir**: Fix `IsReady` errors (#1881)
- **Dir**: Remove `DisclaimerBanner` (#1871)
- **Routing**: Allow advertised routing addresses to be set via environment (#1913)
- **Routing**: Allow republish interval override via environment (#1912)
- **Datastore**: Synchronize in-memory routing datastore (#1890)
- **Database**: Resolve ambiguous column reference in usage metrics upserts (#1873)
- **Reconciler**: Allow local registry credentials to be set via environment (#1915)
- **CLI**: Avoid blocking on non-interactive key passwords (#1891)
- **CLI**: Register cloud KMS providers (#1892)
- **CLI**: Fix import extractor schema version scope (#1870)
- **Init**: Project client context connection env onto the DIR MCP entry (#1876)
- **UI**: Fix 404 page (#1921)
- **CI**: Stop concatenating per-module versions into `RELEASE_VERSION` (#1910)

## [v1.6.1] - 2026-07-22

### Added
- **Dir**: JWT-TLS authentication mode (#1857)
- **Routing**: Configurable republish interval with default (#1858)
- **Docs**: Document NL search, a2a-scanner, and extractor enrichment (#1851)

### Changed
- **Deps**: Bump `golang.org/x/crypto` to v0.54.0 (#1830)

### Fixed
- **Import**: Reset `SchemaVersion` per `loadConfig` to avoid in-process leak (#1863)
- **Import**: Align extractor-enriched record schema version with OASF latest (#1862)
- **Dir**: Increase database connection pool size (#1850)

### Tests
- **E2E**: Add extractor enricher coverage for `dirctl import` (#1849)

## [v1.6.0] - 2026-07-17

### Added
- **Security**: Automated security scanning with MCP, skill, and A2A scanners; `ScanReport` proto; scan search filters; pull support; and AI Finder UI surfacing (#1744, #1738, #1746, #1757, #1760, #1773, #1776)
- **Reconciler**: Scan task with bundled Cisco scanners in the reconciler image and Azure OpenAI key binding (#1773, #1823)
- **Search**: Natural-language query support in `dirctl search`, `SearchService`, and `dirctl routing search`; OASF extractor provisioning in `dirctl init` (#1756, #1770, #1783, #1813)
- **Search**: Record usage metrics tracking and popularity sort modes (#1708)
- **Routing**: DHT autosync manager, trigger, worker, and `routing.autosync` configuration; NAT hardening for autosync (#1797, #1798, #1800, #1802, #1808)
- **API**: `ListReferrers` and `PullReferrer` RPCs; shared ingestion service (`Ingestor`); OCI address in discovery response (#1799, #1798, #1820)
- **API**: Skill bundle support and extraction on batch export (#1706, #1741)
- **CLI**: `dirctl init` to install Directory Agent Skill and MCP server; default local context seeding; `dirctl install`; batch install (#1764, #1745, #1763, #1787)
- **CLI**: MCP Claude Code and Cursor export formats (#1766, #1767)
- **CLI**: `--config` flag on `dirctl import` (#1715)
- **Catalog**: Real usage metrics replacing placeholder stats (#1812)
- **Helm**: Metrics reconciler task wiring (#1819)
- **Workflows**: Integration-aware DIR agent skill (#1700)
- **Docs**: Community section updates and Discord links (#1761, #1782, #1817, #1825, #1826)

### Changed
- **CLI**: Move raw OASF retrieval to `dirctl pull`; drop `--format=oasf` from export (#1707)
- **CLI/Importer**: Bump dir-importer and upgrade to OASF 1.1.0 (#1806, #1821)
- **CLI**: Bump dir-import, dir-mcp, and dir-runtime dependencies (#1821)
- **Reconciler**: Pin Cisco scanner package versions (#1833, #1840)
- **Reconciler**: Upgrade `grpc-health-probe` to v0.4.53 (#1837)
- **Dir**: Rename Agent Skill media type (#1721)
- **Docs/SDK**: Split and update SDK documentation (#1759)
- **CI**: Refactor Renovate bot configuration (#1748)
- **Deps**: Bump Go to 1.26.5 (#1805)
- **Deps**: Update SPIRE, Zot, PostgreSQL, libp2p-kad-dht, gRPC, Helm Zot chart, GitHub Actions, cosign, regclient, oras-go, and other module dependencies (#1684–#1840, #1713–#1769, #1786, #1805)

### Fixed
- **Search**: PostgreSQL database search (#1807)
- **Reconciler**: Add `git` to Dockerfile for MCP scanner clone support; create nonroot home directory in container images (#1810, #1816)
- **Reconciler**: Downgrade mcp-scanner and skill-scanner versions for LiteLLM compatibility (#1836)
- **CLI/Agent Skill**: Patch sync flow in agent skill (#1834)
- **Client**: Populate `Signature` field correctly for key-based signatures (#1710)
- **Helm**: Roll apiserver pods when ConfigMap changes (#1675)
- **Build**: Correct `golang:1.26.5` image digest in Dockerfiles (#1809)
- **Tests**: Revert OASF schema version from 1.1.0 back to 1.0.0 (#1815)
- **Tests**: Update OASF test skill values (#1785)
- **Dirctl**: Remove env var patch for v1.4 brew in v1.5 (#1679)

### Security
- **Dependencies**: Security updates for `oras.land/oras-go/v2`, `github.com/regclient/regclient`, and containerd (#1711, #1786, #1681, #1682)

## [v1.5.0] - 2026-06-17

### Added
- **API**: `AIFinderService` catalog models and AI Catalog well-known endpoint (#1579, #1590)
- **API**: Full record to AI Catalog mappings (#1609)
- **API**: Well-known identifier and identity resolution (#1623)
- **API**: AI Finder HTTP API via grpc-gateway sidecar and AI Finder UI (#1582, #1595)
- **API**: Add native Directory `SKILL.md` for agent tooling (#1640)
- **UI**: AI Catalog UI design alignment fixes (#1622)
- **UI**: About page, favicon, customizable title, and paginated AI Catalog first load (#1658, #1638)
- **UI**: Static asset cache headers, gzip, and self-hosted fonts (#1653)
- **Docs**: In-repo documentation site with main and community pages (#1591, #1585, #1594)
- **Docs**: `dev` (main) and `latest` (vX.Y.Z) docs deployment (#1611)
- **Docs**: Get Started trim/reorder, main-page refactor, and ARD specification (#1656, #1619, #1652)
- **CLI**: Agent Skill import workflow (#1617)
- **CLI**: AI Finder agent export (#1610)

### Changed
- **CLI**: Bump dir-importer and adapt to new enricher config API (#1570)
- **Docs**: Prune outdated pages, consolidate CLI install instructions, refresh diagrams, and update release documentation (#1657, #1646, #1647, #1650, #1615, #1589, #1552)
- **Helm**: Production follow-up changes (#1580)
- **Deps**: Docs CI workflow updates (#1649)
- **Deps**: Update Homebrew formula version (#1568)
- **Deps**: Bump Go to 1.26.4 (#1668)
- **Deps**: Update SPIRE, Zot, PostgreSQL, Busybox, GitHub Actions, OASF SDK protobufs, Helm Zot chart, `sigstore-go`, `yq`, and other module dependencies (#1560–#1664, #1602, #1630–#1636, #1669)

### Fixed
- **API**: Enable authenticated client usage for HTTP gateway (#1614)
- **API**: AI Catalog name (#1654)
- **API**: Config unit tests (#1592)
- **CLI**: Completion context skip (#1566)
- **CLI**: Homebrew formula fixes and missing env in latest formulae (#1567, #1569, #1608)
- **Docs**: Restore header shadow (#1655)
- **Helm**: Drop unused `federatesWith` SPIRE config for services (#1625)
- **CI**: Harden import-records workflow for nightly catalog sync (#1651)
- **Deps**: Security update for `quic-go` (#1583)

## [v1.4.0] - 2026-05-28

### Added
- **API**: Annotation-based search support (#1442)
- **API**: Integration tests for the server module (#1093)
- **CLI**: Batch routing publish and batch unpublish (#1526, #1530)
- **CLI**: `dirctl doctor network diagnose` command (#1515)
- **CLI**: Reusable client configuration (#1496)
- **CLI**: Refresh expired OIDC tokens from `dirctl auth status` (#1516)
- **CLI**: `--output-dir` option on the import command (#1498)
- **Helm**: OpenShift install support and documentation (#1423)

### Changed
- **API**: Remove deprecated validator globals from core/v1 (#1458)
- **API**: Enhance credential negotiation with client config builder from context (#1499)
- **API**: Cleanup and v1.3.0 release alignment (#1495)
- **Helm**: Clarify auto-resolve behavior in chart values comments (#1477)
- **Deps**: Improve daemon/runtime e2e tests with better context usage and timeouts (#1513)
- **Deps**: Update Homebrew formula version (#1463)
- **Deps**: Bump Go to 1.26.3 (#1504, #1506)
- **Deps**: Update SPIRE, Zot, PostgreSQL, libp2p-kad-dht, Kubernetes, GitHub Actions, CodeQL, and other module dependencies (#1455, #1456, #1479–#1549)

### Fixed
- **CLI**: Skip auth for local-only commands and fix local registry default port (#1471, #1473)
- **API**: Renovate runner (#1467)
- **Tests**: Naming test and test suite initializer error logging (#1491, #1523)
- **Tests**: Handle mTLS healthchecks in e2e tests (#1550)
- **Deps**: Security updates for `golang.org/x/crypto`, `golang.org/x/net`, `golang.org/x/sys`, containerd, go-git, and modelcontextprotocol/registry (#1492, #1521, #1522, #1534–#1539)

## [v1.3.0] - 2026-05-05

### Added
- **CLI**: Export command with A2A, Agent Skill, MCP GitHub Copilot, and batch export formats (#1319, #1327, #1330, #1338)
- **Client/CLI**: Auto-refresh and per-issuer caching for OIDC credentials (#1328, #1400)
- **Dirctl/Daemon**: Embedded Zot and regsync support in daemon mode (#1422, #1429)
- **Reconciler**: Sync from public OCI registries without credential negotiation (#1375)
- **Importer**: Dedup checker support for all supported types (#1331)
- **Dir/Helm**: Dedicated Envoy timeout handling for EventService/Listen and testbed bootstrap defaults (#1334, #1387)
- **API**: Runtime `DiscoveryService` and Workload API (#1444)

### Changed
- **Release**: Split API and server release flows and tag only server modules with root artifacts (#1447, #1446)
- **Dir**: Migrate SDKs, GUI, importer, MCP package, and runtime module out of this repository (#1323, #1403, #1401, #1406, #1416)
- **Dir**: Remove stale documentation, tasks, references, and unused variables (#1417, #1427)
- **API**: Inject validator instances and deprecate global validator initialization (#1421)
- **Reconciler**: Use forked process execution for regsync (#1428)
- **Dir/Helm**: Decouple OIDC gateway and replace local Envoy authz dependency with the OIDC gateway OCI chart (#1373, #1378, #1384)
- **Server**: Use BusyBox for coverage and reconciler images (#1367, #1315)
- **Workflows**: Remove server build steps from reusable release workflow and SDK-specific Renovate sync steps (#1322, #1329)
- **Dependencies**: Update Go patches, Kubernetes, Helm releases, PostgreSQL, Zot, GitHub Actions, and other module dependencies (#1344, #1345, #1346, #1370, #1391, #1392, #1393, #1412, #1413, #1414, #1415, #1439, #1440, #1441, #1460)

### Fixed
- **CI**: Update to v1.2.0, unify `dirctl` paths, enable hidden paths, fix brew path, and remove multimod verify (#1192, #1314, #1434, #1450)
- **CLI**: Expired OIDC token error message and stale auth command help text (#1325, #1324)
- **Dirctl**: Add insecure setting to daemon default configuration (#1432)
- **E2E**: Flaky tests and export batch test placement (#1311, #1395)
- **Workflow**: Update import command to use MCP registry type (#1335)
- **Importer**: Configuration file handling (#1380)
- **Dir**: Renovate errors and linter issues (#1337, #1459)

### Security
- **Dependencies**: Security updates for `go-git`, `azure/go-ntlmssp`, and `distribution/distribution` (#1431, #1430, #1454)

## [v1.2.0] - 2026-04-13

### Added
- **Dir**: Multiprovider OIDC-based external authorization module (#1034)
- **Dir**: DeleteReferrer API support (#993)
- **CLI**: `dirctl daemon` command (#1200)
- **CLI/Daemon**: Daemon configuration file support (#1218)
- **CLI/Daemon**: Peer-ready routing defaults (#1268)
- **SDK**: OIDC auth support for Python SDK (#1201)
- **SDK**: OIDC auth support for JavaScript/TypeScript SDK (#1219)
- **Dir**: SQLite support and configuration for server database (#1195)
- **Runtime**: Runtime discovery component integration in daemon (#1277)
- **Runtime**: Runtime client methods and daemon tests (#1283)
- **Importer**: File fetcher support (#1217)
- **Importer**: Agent skill import from file (#1276)
- **Release**: Publish `dir-apiserver` binaries for multiple platforms (#1179)
- **Authz**: Constrained wildcard matching for GitHub workflow principals (#1167)

### Changed
- **Importer**: Revamp importer module (#1092)
- **Dir**: Refactor PullReferrer implementation (#1067)
- **OIDC**: Replace Zitadel with Dex as OIDC provider (#1216)
- **CLI/Client**: Simplify OIDC client and add device flow support (#1220)
- **Dir/CI**: Reusable `build-dirctl` and GitHub OIDC token actions (#1168)
- **Dir/CI**: Follow new OIDC pattern in import-records workflow (#1177)
- **Workflows**: Pin demo and import workflows to `dirctl` version (#1207)
- **Tests**: Remove e2e-production suite and update README (#1241)
- **Deps**: OASF SDK 1.0.5 support (#1298)
- **Dir/Helm**: Add latest Helm releases and render routing service annotations (#1290, #1309)
- **Dependencies**: Update JavaScript, Go patches, GitHub Actions, uv, and Helm/Zot/PostgreSQL packages (#1306, #1305, #1303, #1302, #1304, #1301)

### Fixed
- **Importer**: Import workflow command paths and flags handling (#1090, #1226, #1230)
- **Importer**: Revert import command type in workflow (#1238)
- **Tests**: Flaky e2e network tests due to shared data and sync timeout (#1182)
- **CI**: Switch to native Kind networking for e2e tests (#1199)
- **CI**: Include `package-lock.json` in Docker builds for SDK e2e tests (#1142)
- **CI/Cron**: Security scanning artifact names, permissions, and schedule fixes (#1152, #1183)
- **Renovate**: Resolve buf dependencies and adjust deps handling (#1109, #1147)
- **Dir**: Skip pre-commit install when hooksPath is set (#1215)
- **Dir**: Test file check fix and remove parallel lint runs (#1214, #1227)
- **Dirctl**: Use UTC millisecond timestamps for cached tokens (#1284)
- **Dir/Helm**: Helm version fix (#1294)

### Security
- **Dependencies**: Replace Docker with Moby in dependency set (#1299)
- **Dir**: Package upgrades to address security alerts (#1291)
- **Dependencies**: Security bumps for `golang.org/x/crypto`, OpenTelemetry SDK/exporters, AWS eventstream, and `go-jose` (#1307, #1289, #1288, #1279, #1246)

## [v1.1.0] - 2026-03-19

### Added
- **Dir**: Referrer CIDs (#1027)
- **Dir**: Validation for referrer record CIDs (#1035)
- **Dir**: Protovalidate (#1030)
- **Reconciler**: Signature verification task (#985)
- **Importer**: Behavioral scanner (#1043)
- **Importer**: Allowed tools in MCP server configuration (#1051)
- **Importer**: Security scanner boilerplate (#1014)
- **Tests**: Production-like E2E test suite and Taskfile updates (#1050)
- **Tests**: E2E tests for the referrer API (#1003)
- **Dir**: Delve debugger (#1020)
- **MCP**: Name verification MCP tool (#982)

### Changed
- **Dir**: Refactor PushReferrer (#1065)
- **Dir**: Update SPIRE image (#1069)
- **Dependencies**: Bump oasf-sdk to v1.0.3 across Go modules (#1079, #1062)
- **SDK**: Update Python SDK pyasn1 package (#1066)
- **Dir**: Update Go modules (#1077)
- **CI**: Update actions (#1070)
- **CI**: Collect coverage and upload at once (#1038)
- **CI**: Migrate deprecated release actions to softprops/action-gh-release (#1052)
- **Dir**: Bump SPIRE to 1.14.2 and unify container scan image list (#1044)
- **Dir**: Fix vulnerable MCP SDK Go package (#1040)
- **CI**: Update reusable actions version (#1037)
- **Dir**: Documentation and repo cleanup (#1032)
- **Dir**: Split up Taskfile tasks (#1025)
- **Dir**: Update Zot image version (#1022)
- **Docker**: Refactor Dockerfile build arguments (#1015)
- **Workflows**: Change default dry_run to 'false' in import-records.yaml (#977)
- **Reconciler**: Migrate reverification to reconciler name task (#976)
- **Dir**: Add dir-demo-bot (#972)
- **Toolchain**: Bump Go to 1.26.0 and golangci-lint to 2.10.1 (#975)
- **CI**: Bump days to mark items stale (#970)
- **Packaging**: Update brew formula version (#965)
- **CI**: Update DMG and ZIP file names in GUI CI workflow (#978)
- **Dir**: Update PostgreSQL (#995, #1000)
- **SDK**: Update packages and example package-lock.json (#997, #996, #1028)
- **Dependencies**: Bump modelcontextprotocol/go-sdk 1.3.0 → 1.3.1 in /mcp (#992)
- **SDK**: Bump rollup 4.55.1 → 4.59.0 in dir-js (#990)
- **Docs**: Update README for Directory CLI and installation (#987)
- **Docs**: Add verify name MCP tool (#983)
- **Tests**: Move E2E to tests and add MCP tests to CI (#1016)
- **Importer**: Extend unit tests (#998)

### Fixed
- **Importer**: Go version (#1049)
- **CI**: List image task path (#1045)
- **Reconciler**: Debug image (#1024)
- **Install/Docker**: Compose health checks (#1017)
- **Dir**: PostgreSQL version in Docker Compose (#1000)
- **Dir**: Coverage test run (#953)

### Security
- **Dir**: Fix vulnerable MCP SDK Go package (#1040)

## [v1.0.0] - 2026-02-19

### Added
- **Server**: Enable regsync atomic sync processing (#951)

### Changed
- **Dependencies**: Bump oasf-sdk v1.0.0 → v1.0.1 (#957)
- **Packaging**: Fix packages and maintainers (#950)
- **Packaging**: Update brew formula version (#949)
- **Server**: Validate sync deletion requests (#956)

### Fixed
- **Reconciler**: Create reconciler ClusterSPIFFEID (#961)
- **Reconciler**: Fix reconciler deployment SPIFFE socket path (#959)
- **Dirctl**: Make publish and unpublish message similar (#952)
- **CI/CD**: Update module extraction command in post-release workflow (#948)

## [v1.0.0-rc.4] - 2026-02-13

### Added
- **Helm**: Topology-aware StorageClass support for Zot config (#937)
- **Client**: Extended options for record signing/verification (#930)
- **Sign**: Switch to local trust chain verification (#921)
- **CI/CD**: Push record and validate record GitHub Actions (#935)

### Changed
- **Security**: Bump Go v1.25.7 and package versions (#945)
- **Dependencies**: Update go mods across modules (#943)
- **Helm**: Bump Bitnami PostgreSQL chart 18.2.3 → 18.2.6 (#927)
- **SDK**: Update Python cryptography dependency (#933)
- **Dir**: Remove unused OCI annotations (#923)
- **CI/CD**: Simplify image security scanning GitHub Action (#940)
- **CI/CD**: Add GH token env for gh cli, fix repository/owner params and PostgreSQL image version (#939)
- **CI/CD**: Fix token timing in demo-dir workflow and remove demo-dirctl (#928)

### Fixed
- **Sync/Zot**: Registry URL handling and validation (#944)
- **Dir**: Get latest tag without slash instead of release (#934)
- **GUI**: Improve verification details parsing and add verification result widget (#932)
- **CI/CD**: Handle command execution errors in import-records workflow (#938)

### E2E
- **E2E**: Add hardcoded expected CID for e2e test (#931)

## [v1.0.0-rc.3] - 2026-02-06

### Added
- **Runtime**: Runtime process discovery service with multi-runtime support (#808)
  - Event-based Docker container discovery with real-time monitoring
  - Containerd runtime support for container lifecycle tracking
  - Kubernetes workload discovery via CRD-based integration
  - gRPC API for querying discovered processes and workloads
  - Helm chart and installation scripts for deployment
  - CRD (CustomResourceDefinition) for DiscoveredWorkload resources
  - ETCD-based storage backend for workload state persistence
- **MCP**: Signature verification tool for validating signed records (#906)
- **GUI**: Record signature verification support in Flutter UI (#909)
- **Importer**: Rate limiting for LLM API calls to prevent quota exhaustion (#888)
- **Importer**: Enhanced dry-run functionality to save output records to file for debugging (#888)
- **Importer**: Max-steps parameter for model configuration control (#888)
- **CI/CD**: Scheduled MCP import workflow for automated registry population (#874)
  - Filtered MCP import via configurable input settings
  - Signing and rate limiting support during automated imports
  - Production authentication for scheduled imports
- **CI/CD**: Security scanning for runtime container images (#912)

### Changed
- **Importer**: Clear enricher session after each prompt to prevent context accumulation (#888)
- **Dependencies**: Bump OASF and oasf-sdk from 1.0.0-rc.1 to 1.0.0 (#908)

### Fixed
- **Runtime**: Enable OASF resolvers with annotations for proper name resolution (#910, #911)
- **GUI**: Restrict MCP write access to Agent Directory for security (#902)
- **CI/CD**: Fix workflow inputs for improved automation (#900)
- **E2E**: Add comprehensive tests for remote name resolution functionality (#895)
- **Docs**: Extend runtime discovery and runtime documentation (#903)

## [v1.0.0-rc.2] - 2026-02-02

### Fixed
- **Helm**: Fix Reconciler Zot connectivity by respecting explicit `registry_address` configuration. The `chart.oci.registryAddress` helper was incorrectly forcing the internal Zot service address when the Zot subchart configuration existed, ignoring the explicitly configured external `config.store.oci.registry_address`. This caused the Reconciler to attempt HTTPS connections to the internal HTTP-only Zot service, resulting in TLS handshake failures and indexer task failures. The fix ensures the Reconciler uses the same external Zot registry configuration as the apiserver.

## [v1.0.0-rc.1] - 2026-01-30

### Key Highlights

This release candidate marks a major milestone with production-ready authentication, authorization, 
database scalability, and async operations support:

**Authentication & Authorization**
- Multi-provider authentication via Envoy External Authorization (GitHub OAuth2 + PAT support)
- Role-Based Access Control (RBAC) with Casbin policy engine
- Dynamic authorization policies with user/org/role-based permissions
- CLI authentication flows (`dirctl auth login/logout/status`)

**Database & Scalability**
- PostgreSQL as default database (replaces SQLite for production)
- Bitnami PostgreSQL Helm subchart integration
- Reconciler service for async operations (regsync + search indexer)
- Cross-registry sync support (GHCR, Docker Hub, Zot)

**Observability & Operations**
- Domain ownership verification and re-verification service
- Enhanced GUI with Flutter implementation and Google Analytics
- Improved MCP tools and workflows
- OASF 1.0.0-rc.1 compatibility

### Compatibility Matrix

| Component              | Version       | Compatible With             |
| ---------------------- | ------------- | --------------------------- |
| **dir-apiserver**      | v1.0.0-rc.1   | oasf v1.0.0-rc.1            |
| **dirctl**             | v1.0.0-rc.1   | dir-apiserver >= v0.6.0     |
| **dir-go**             | v1.0.0-rc.1   | dir-apiserver >= v0.6.0     |
| **dir-py**             | v1.0.0-rc.1   | dir-apiserver >= v0.6.0     |
| **dir-js**             | v1.0.0-rc.1   | dir-apiserver >= v0.6.0     |
| **envoy-authz**        | v1.0.0-rc.1   | dir-apiserver v1.0.0-rc.1   |
| **dir-reconciler**     | v1.0.0-rc.1   | dir-apiserver v1.0.0-rc.1   |
| **helm-charts/dir**    | v1.0.0-rc.1   | dir-apiserver v1.0.0-rc.1   |
| **helm-charts/dirctl** | v1.0.0-rc.1   | dirctl v1.0.0-rc.1          |

### Added
- **Auth**: Envoy External Authorization with GitHub OAuth2 and PAT support (#807)
- **Auth**: Casbin-based RBAC with role/user/org policy engine (#845)
- **Auth**: Dynamic authorization policies with wildcard method matching (#834)
- **Auth**: CLI authentication commands (`dirctl auth login/logout/status`) (#807)
- **Database**: PostgreSQL support with Bitnami subchart integration (#849, #876)
- **Reconciler**: Async operations service with task-based architecture (#835)
- **Reconciler**: Regsync task for cross-registry synchronization (GHCR, Docker Hub) (#835)
- **Reconciler**: Search indexer task for database-backed search (#875)
- **Verification**: Domain ownership verification system (#803)
- **Verification**: Re-verification service and verification storage (#826)
- **CLI**: `dirctl pull by name` for pulling records by name (#842)
- **CLI**: `dirctl validate` command for record validation (#793)
- **CLI**: `--sign` flag for import command (#858)
- **GUI**: Initial Flutter UI implementation with MCP integration (#804)
- **GUI**: Google Analytics via Measurement Protocol (#850)
- **GUI**: Runtime configuration for GA4 analytics (#883)
- **MCP**: GitHub authentication setup documentation with PAT recommendations (#853)
- **SDK**: JavaScript SDK npm trusted publishers (#800)
- **Dependencies**: OASF 1.0.0-rc.1 support (#884)
- **Testing**: HTTP validation for record names (e2e) (#818)

### Changed
- **Database**: Default database type changed from SQLite to PostgreSQL (#876)
- **PostgreSQL**: Helm subchart enabled by default (Bitnami 18.2.3) (#876)
- **Auth**: Server-side signature verification (moved from client) (#809)
- **Storage**: Abstract OCI registry interface for multi-backend support (#801)
- **Validation**: Server-side validation configuration (#785)
- **Sync**: Worker authentication with remote directory nodes (#848)
- **CLI**: UI/UX improvements for Agent Directory GUI (#837)
- **Release**: Decouple SDK releases from main CI/CD (#800)
- **Refactor**: Remove DNS name verification (#833)
- **Dependencies**: Bump zot to latest version (#879)
- **Dependencies**: Update go-tuf/v2 to v2.4.0 (#838)
- **Dependencies**: Update OASF SDK to v0.0.16 (#847)
- **Dependencies**: Bump lodash to v4.1.23 in SDK JavaScript (#869)
- **Dependencies**: Bump github.com/theupdateframework/go-tuf/v2 to v2.4.1 (#868)
- **Dependencies**: Bump github.com/sigstore/cosign/v3 to v3.0.4 (#817)
- **Security**: Update Go packages to fix vulnerabilities (#839, #821)

### Fixed
- **Reconciler**: Docker warning with regsync version (#885)
- **Authz**: Federation e2e authorization config (#854)
- **GUI**: mcp-server.exe extension handling on Windows (#866)
- **GUI**: Runtime GA4 analytics configuration (#883)
- **GUI**: Test coverage and flaky tests (#843)
- **Importer**: Mandatory enrichment and MCP fixes (#860)
- **SDK**: Python version resolution for SDK tests (#865)
- **SDK**: Python package updates (#824)
- **SDK**: JavaScript SDK example and CI validation (#794)
- **CLI**: Unit tests with OASF server update (#827)
- **CI**: Post-release tag filtering and robust Windows build (#864)
- **CI**: Release upload paths and signature verification (#862)
- **CI**: Robust macOS signing and release upload (#861, #859, #855)
- **CI**: mcp-server permissions on macOS (#859)
- **CI**: Write permissions for macOS app re-signing (#855)
- **CI**: Skip full runs on non-code changes with paths-ignore (#806)

### Removed
- **Refactor**: DNS name verification (replaced with domain ownership verification) (#833)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.6.0...v1.0.0-rc.1)

## [v0.6.0] - 2025-12-19

### Key Highlights

This release consolidates improvements from v0.5.1 through v0.5.7, focusing on operational
reliability, integration enhancements, and cross-registry support, including:

**Tooling & Integration**
- Enhanced local search implementation with wildcard support
- Configurable server-side OASF validation with auto-deployment support
- Extended MCP tools for record enrichment and import/export workflows
- Domain-based enrichment capabilities for importer service
- Support across different OCI Registry storage backends

**Observability & Operations**
- Enhanced SPIRE support for reliability and multi-SPIRE deployments
- Prometheus metrics with ServiceMonitor and gRPC interceptors

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.6.0  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.6.0  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.6.0  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.6.0  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.6.0  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.6.0  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.6.0  | dirctl >= v0.5.0            |

### Added
- **SPIRE**: SPIFFE CSI driver support for reliable identity injection (#724)
- **SPIRE**: Automatic writable home directory when `readOnlyRootFilesystem` is enabled (#724)
- **SPIRE**: ClusterSPIFFEID className field for proper workload registration (#774)
- **Helm**: External Secrets Operator integration for credential management (#691)
- **Helm**: DNS name templates for SPIRE ClusterSPIFFEID (#681)
- **Helm**: SQLite PVC configuration support (#713)
- **Helm**: OASF configuration for API validation (#769)
- **Helm**: Recreate deployment strategy to prevent PVC lock conflicts (#720)
- **Observability**: Prometheus metrics with ServiceMonitor and gRPC interceptors (#757)
- **Security**: Container security scan workflow with automated version detection (#746)
- **SDK**: Additional gRPC service methods in Python and JavaScript SDKs (#709)
- **MCP**: Import/export tools and prompts for workflow automation (#705)
- **MCP**: OASF schema exploration tools for enricher workflow (#680)
- **Importer**: Domain-based record enrichment (#696)
- **Importer**: Deduplication checker prioritization (#743)
- **Validation**: Server-side OASF API validation (#711)
- **CI/CD**: Feature branch build workflows for images and charts (#739)

### Changed
- **Search**: Refactored local search implementation (#747)
- **Search**: Removed search subcommands for simplified CLI (#759)
- **Importer**: Migration to oasf-sdk/translator (#624)
- **Configuration**: Updated OASF validation environment variables (#754)
- **Toolchain**: Disabled Go workspace mode (#732)
- **Dependencies**: Bump golang.org/x/crypto to v0.45.0 (#744)
- **Dependencies**: Bump js-yaml to v4.1.1 (#745)
- **Dependencies**: Update zot and fix CodeQL warnings (#761)
- **Dependencies**: Bump github.com/sigstore/cosign (#773)

### Fixed
- **SPIRE**: X.509-SVID retry logic for timing issues in short-lived workloads (#735, #741)
- **SPIRE**: "certificate contains no URI SAN" errors in CronJobs (#724)
- **Helm**: Add `/tmp` volume when rootfs is read-only (#718)
- **CI**: Prevent disk space issues in runners (#749)
- **CI**: Avoid PR label duplication (#755)
- **CI**: Fix unit test execution (#733)
- **CI**: Fix reusable build workflow component tag handling (#742)
- **CI**: Add SPIRE task cleanup with sudo (#734)
- **CI**: Helm linting integration (#780)
- **Brew**: Formula updater process after public release (#686)

### Removed
- **Cleanup**: Outdated components and unused code (#783)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.0...v0.6.0)

## [v0.5.7] - 2025-12-12

### Key Highlights

This patch release fixes a critical SPIRE integration bug and adds OASF configuration support:
- **Critical Fix**: Added mandatory `className` field to ClusterSPIFFEID resources to ensure proper SPIRE workload registration
- **New Feature**: OASF configuration support in Helm chart for API validation
- **Dependencies**: Updated cosign and zot dependencies

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.7  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.7  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.7  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.7  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.7  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.7  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.7  | dirctl >= v0.5.0            |

### Added
- **Helm**: OASF configuration support for API validation settings (#769)
- **Helm**: OASF server deployment option with directory (#769)

### Changed
- **Dependencies**: Bump github.com/sigstore/cosign dependency (#773)
- **Dependencies**: Update zot dependency (#761)

### Fixed
- **Helm**: Add mandatory `className` field to ClusterSPIFFEID resources in both `apiserver` and `dirctl` charts (#774)
- **CI**: Pin CodeQL analyze action version to match init version (#774)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.6...v0.5.7)

---

## [v0.5.6] - 2025-12-05

### Key Highlights

This patch release adds observability improvements, refactors search functionality, and updates configuration validation.

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.6  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.6  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.6  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.6  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.6  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.6  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.6  | dirctl >= v0.5.0            |

### Added
- **Observability**: Prometheus metrics support with ServiceMonitor and gRPC interceptors (#757)
- **CLI**: Add `--format` flag to search command for output control (#747, #759)

### Changed
- **Refactor**: Improve local search implementation and testing (#747)
- **Configuration**: Update OASF API validation environment variables (#754)

### Fixed
- **CI**: Avoid PR label duplication (#755)
- **CI**: Prevent disk space issues in CI runners (#749)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.5...v0.5.6)

---

## [v0.5.5] - 2025-12-01

### Key Highlights

This patch release refactors SPIFFE X.509-SVID retry logic into a shared package for better code organization and maintainability.

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.5  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.5  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.5  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.5  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.5  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.5  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.5  | dirctl >= v0.5.0            |

### Changed
- **Refactor**: Centralize X.509-SVID retry logic in `utils/spiffe` package (#741)

### Fixed
- **Code Quality**: Remove duplicate retry constants and improve code organization (#741)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.4...v0.5.5)

---

## [v0.5.4] - 2025-11-26

### Key Highlights

This patch release improves SPIFFE authentication reliability for short-lived workloads:
- Client-side retry logic with exponential backoff for X509-SVID fetching
- Handles SPIRE agent sync delays in CronJobs and ephemeral pods
- Prevents "certificate contains no URI SAN" authentication failures

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.4  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.4  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.4  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.4  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.4  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.4  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.4  | dirctl >= v0.5.0            |

### Fixed
- **Client**: X509-SVID retry logic with exponential backoff to handle SPIRE agent sync delays (#725)
- **Client**: "certificate contains no URI SAN" errors in CronJobs and short-lived workloads (#725)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.3...v0.5.4)

---

## [v0.5.3] - 2025-11-25

### Key Highlights

This patch release improves SPIFFE identity injection reliability and chart security:
- SPIFFE CSI driver support eliminates authentication race conditions
- Automatic writable home directory for security-hardened deployments
- Read-only SPIRE socket mounts for enhanced security

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.3  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.3  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.3  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.3  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.3  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.3  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.3  | dirctl >= v0.5.0            |

### Added
- **Helm**: SPIFFE CSI driver support with `spire.useCSIDriver` flag for both charts (#724)
- **Helm**: Automatic `home-dir` emptyDir when `readOnlyRootFilesystem` is enabled (#724)

### Changed
- **Helm**: Default to SPIFFE CSI driver for production reliability (#724)

### Fixed
- **Helm**: "certificate contains no URI SAN" authentication failures in CronJobs (#724)
- **Helm**: SPIRE socket mounts now use `readOnly: true` for security (#724)
- **Helm**: "read-only file system" warnings when creating config files (#724)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.2...v0.5.3)

---

## [v0.5.2] - 2025-11-23

### Key Highlights

This release focuses on storage improvements, SDK enhancements, MCP tooling, and operational stability, including:

**Storage & Deployment Improvements**
- SQLite PVC configuration support for persistent storage in Kubernetes deployments
- Recreate deployment strategy to prevent database lock conflicts during rolling updates
- Automatic `/tmp` emptyDir mount when `readOnlyRootFilesystem` is enabled for security hardening
- Fixes compatibility issue between SQLite temp files and read-only root filesystem
- Enhanced unit test coverage and stability

**SDK Enhancements**
- Added Events (listen) gRPC client to Python and JavaScript SDKs
- Added Publication gRPC client to Python and JavaScript SDKs
- Comprehensive test coverage for new SDK methods

**MCP Enhancements**
- Import/export tools for record management workflows
- Domain enrichment capabilities for importer

**CI/CD Improvements**
- Brew formula updater process improvements
- Better release automation and publication workflow

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.2  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.2  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.2  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.2  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.2  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.2  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.2  | dirctl >= v0.5.0            |

### Added
- **Storage**: PVC configuration support for SQLite (#713)
- **Helm**: Deployment strategy configuration to prevent PVC lock conflicts (#720)
- **SDK**: Events (listen) gRPC client for Python and JavaScript SDKs (#709)
- **SDK**: Publication gRPC client for Python and JavaScript SDKs (#709)
- **MCP**: Import/export tools and prompts for record workflows (#705)
- **Importer**: Domain enrichment capabilities (#696)

### Changed
- **CI**: Update brew formula version (#702)

### Fixed
- **Helm**: Add `/tmp` emptyDir mount when `readOnlyRootFilesystem` is enabled (#718)
- **CI**: Brew formula updater to work after release is public (#686)
- **Testing**: Fix unit tests for storage components (#713)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.1...v0.5.2)

---

## [v0.5.1] - 2025-11-17

### Key Highlights

This release focuses on operational improvements and deployment enhancements, including:

**Helm & Deployment Improvements**
- External Secrets Operator integration for secure credential management
- SPIRE ClusterSPIFFEID DNS name templates support for external access
- Improved TLS certificate SAN configuration for production deployments

**MCP Enhancements**
- OASF schema exploration tools for AI-assisted record enrichment
- Hierarchical domain and skill navigation capabilities

**Dependencies & Stability**
- OASF SDK upgrade to v0.0.11 with latest schema improvements
- SDK testing fixes for X.509 authentication mode

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.1  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.1  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.1  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.1  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.1  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.1  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.1  | dirctl >= v0.5.0            |

### Added
- **Helm**: External Secrets Operator integration for credential management (#691)
- **Helm**: DNS name templates support for SPIRE ClusterSPIFFEID (#681)
- **MCP**: OASF schema domain and skill exploration tools for enricher workflow (#680)
- **Importer**: OASF SDK translator for MCP Registry conversion with deduplication and debug diagnostics (#624)

### Changed
- **Dependencies**: Bump OASF SDK to v0.0.11 (#679)
- **CI**: Update upload-artifacts version (#682)
- **CI**: Update brew formula version (#684)
- **Docs**: Update readme versions (#685)

### Fixed
- **SDK**: Use X.509 auth mode for testing (#678)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.5.0...v0.5.1)

---

## [v0.5.0] - 2025-11-12

### Key Highlights

This release focuses on extending API functionalities, improving
operational reliability, strengthening security capabilities, and
adding MCP (Model Context Protocol) integrations support, including:

**MCP Integrations**
- MCP registry importer for automated OASF record ingestion
- MCP server implementation with OASF and Directory tools
- Added support for MCP server announce and discovery via DHT

**API & Client Improvements**
- Event listener RPC for real-time updates across services
- gRPC connection management and streaming enhancements
- Rate limiting at application layer for improved stability
- Health checks migrated from HTTP to gRPC

**Security & Reliability**
- Simplified TLS-based authentication support for SDKs
- Panic recovery middleware and structured logging for gRPC
- Critical resource leak fixes and improved context handling
- Enhanced security scanning with CodeQL workflows

**Developer Experience**
- MCP tooling for easy record management and API access
- LLM-based enrichment for OASF records
- Simplified SDK integration in secure environments
- Unified CLI output formats with --output flag and JSONL support

### Compatibility Matrix

| Component              | Version | Compatible With             |
| ---------------------- | ------- | --------------------------- |
| **dir-apiserver**      | v0.5.0  | oasf v0.3.x, v0.7.x, v0.8.x |
| **dirctl**             | v0.5.0  | dir-apiserver >= v0.5.0     |
| **dir-go**             | v0.5.0  | dir-apiserver >= v0.5.0     |
| **dir-py**             | v0.5.0  | dir-apiserver >= v0.5.0     |
| **dir-js**             | v0.5.0  | dir-apiserver >= v0.5.0     |
| **helm-charts/dir**    | v0.5.0  | dir-apiserver >= v0.5.0     |
| **helm-charts/dirctl** | v0.5.0  | dirctl >= v0.5.0            |

### Added
- **MCP**: Add tools for record management and API operations (#465, #574, #619, #611, #650, #660)
- **MCP**: Registry importer for automated record ingestion (#544, #568)
- **MCP**: LLM-based record enrichment for OASF records (#646)
- **API**: Event listener RPC exposure (#537)
- **API**: Structured gRPC request/response logging interceptor (#566)
- **API**: Panic recovery middleware for gRPC handlers (#573)
- **API**: Application-layer rate limiting for gRPC (#593)
- **API**: Readiness checks for apiserver services (#582)
- **API**: gRPC connection management (#647)
- **Security**: Container security scanning workflow (#547)
- **Security**: CodeQL security workflows (#584)
- **Security**: TLS token-based authentication for Go client/CLI (#606)
- **Helm**: Routing service deployment configuration (#599)
- **Helm**: Extra environment variables support in dir chart (#605)
- **Helm**: Zot configuration and authentication (#576)
- **CLI**: Unified output formats with --output flag and JSONL support (#587)
- **CLI**: MCP dirctl subcommand (#660)
- **Testing**: Unit test coverage for all Go modules (#555)
- **Testing**: E2E test coverage (#591)

### Changed
- **API**: Push/pull API refactoring and improvements (#585, #595)
- **Storage**: Store Capability Interfaces refactoring (#562)
- **SDK**: Migration to local generated proto stubs (#569, #588)
- **CLI**: Hub sign/verify commands restoration (#612)
- **Helm**: Ingress deployment fixes (#600, #601)
- **Security**: Security fixes and dependency updates (#602)
- **Health**: Health checks migrated from HTTP to gRPC (#597)
- **Dependencies**: Bump OASF SDK to v0.0.8 and v0.0.9 (#603, #640)
- **Dependencies**: Bump Zot to latest version (#578, #579)
- **Dependencies**: Set SPIRE version in taskfile (#583)
- **CI**: Update container tags for security scans (#558)
- **CI**: Tag for SDK/JS package releases (#617, #621)

### Fixed
- **Client**: Critical resource leaks and context handling issues (#577)
- **Client**: Push stream hanging with multiple errors (#644)
- **Security**: JWT auth test and authentication fixes (#545)
- **API**: Rate limit E2E tests (#598)
- **API**: Hub API updates (#595)
- **API**: MCP search limit handling (#623)
- **Storage**: OCI E2E concurrent issues and healthcheck service (#620)
- **SDK**: SPIFFE sign test (#592)
- **SDK**: Add proto stubs to repository (#588)
- **SDK**: JS package release prefix for RC tags (#621, #625)
- **CLI**: Sign and verify options cleanup (#673)
- **CLI**: API key methods improvements (#659)

### Removed
- **MCP**: Remove dedicated MCP artifacts (#663)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.4.0...v0.5.0)

---

## [v0.4.0] - 2025-10-15

### Key Highlights

This release delivers improvements to application layer via generic referrers,
security schema with JWT/X.509 support, network capabilities, operational stability, 
and developer experience, with a focus on:

**Security & Authentication**
- Added JWT/X.509 over TLS versus mTLS for flexible authentication
- Authenticated PeerID integration with libp2p transport
- Secure credential management for zot sync operations
- OCI 1.1 referrers specification migration for signature attachments

**Networking & Connectivity**
- GossipSub implementation for efficient label announcements
- Connection Manager implementation with removal of custom peer discovery
- Improved routing search with better peer address handling
- Locator-based record search capabilities across the network

**Generic Record Referrers**
- Support for storage and handling of generic record referrers
- Referrer object encoding across server and SDK components
- Application support via referrer (e.g., signatures, attestations)

**Developer Experience & Tooling**
- Streaming package for Golang gRPC client functionality
- Standardized CLI output formats and command improvements
- Reusable setup-dirctl GitHub Action for CI/CD workflows

**Quality & Stability Improvements**
- Comprehensive test suite enhancements including SPIRE tests
- E2E network test stability with environment warm-up phases
- Bug fixes for API key formatting, file permissions, and documentation

### Compatibility Matrix

| Component              | Version | Compatible With                              |
| ---------------------- | ------- | -------------------------------------------- |
| **dir-apiserver**      | v0.4.0  | oasf v0.3.x, v0.7.x                          |
| **dirctl**             | v0.4.0  | dir-apiserver >= v0.3.0, oasf v0.3.x, v0.7.x |
| **dir-go**             | v0.4.0  | dir-apiserver >= v0.3.0, oasf v0.3.x, v0.7.x |
| **dir-py**             | v0.4.0  | dir-apiserver >= v0.3.0, oasf v0.3.x, v0.7.x |
| **dir-js**             | v0.4.0  | dir-apiserver >= v0.3.0, oasf v0.3.x, v0.7.x |
| **helm-charts/dir**    | v0.4.0  | dir-apiserver >= v0.3.0                      |
| **helm-charts/dirctl** | v0.4.0  | dirctl >= v0.3.0                             |

### Added
- **Networking**: GossipSub for efficient label announcements (#472)
- **Networking**: AutoRelay, Hole Punching, and mDNS for better peer connectivity (#503)
- **Networking**: Connection Manager implementation (#495)
- **Security**: JWT authentication and TLS communication support (#492)
- **Security**: Authenticated PeerID from libp2p transport (#502)
- **Storage**: Generic record referrers support (#451, #480)
- **Storage**: Referrer encoding capabilities (#491, #499)
- **API**: Server validator functionality (#456)
- **SDK**: Streaming package for gRPC client (#527)
- **CI**: Zot dependency for server config (#444)
- **CI**: Reusable setup-dirctl GitHub Action (#441)
- **CI**: SPIRE tests action (#488)
- **CI**: Local tap for testing homebrew formulae (#437)

### Changed
- **Security**: Rename mTLS to x.509 for clarity (#508)
- **Storage**: Secure credential management for zot sync operations (#457)
- **API**: Unify extensions to modules architecture (#463)
- **CLI**: Standardize CLI output formats (#509)
- **CLI**: Update search command to use routing search command flags (#521)
- **Docs**: Update SDK source and release links (#434)
- **CI**: Improvements to pipeline and taskfile setup (#438, #442)
- **CI**: Bump Go, golangci-lint and libp2p (#534)
- **CI**: Bump OASF SDK to versions 0.0.6 and 0.0.7 (#481, #489)
- **CI**: Bump brew tap to v0.3.0 (#435)

### Fixed
- **Networking**: Empty peer addresses in routing search results (#513)
- **Networking**: Locator-based remote record search (#469)
- **Networking**: E2E network test flakiness with environment warm-up (#516)
- **Security**: Auth mode mTLS issues (#517)
- **Security**: Cosign signature attachment migration to OCI 1.1 referrers spec (#464)
- **Security**: Signature verification against expected payload (#493)
- **Storage**: Demo testdata and flaky test removal (#504)
- **SDK**: JavaScript package release issues (#432)
- **CLI**: API key list format (#494)
- **Docs**: Remove broken links from README (#458)
- **Docs**: Fix push and pull documentation (#436)
- **CI**: Support multiple federation artifacts via charts (#519)
- **CI**: Enable push to buf registry on merge (#484)
- **CI**: Bug report template to allow version input (#460)
- **CI**: File permissions for hub/api/v1alpha1/* (#518)

### Removed
- **Networking**: Custom peer discovery (replaced with Connection Manager) (#495)
- **CI**: Useless files in hub/ directory (#522)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.3.0...v0.4.0)

---

## [v0.3.0] - 2025-09-19

### Key Highlights

This release delivers foundational improvements to security schema,
storage services, network capabilities, and user/developer experience,
with a focus on:

**Zero-Trust Security Architecture**
- X.509-based SPIFFE/SPIRE identity framework with federation support
- Policy-based authorization framework with fine-grained access controls
- Secure mTLS communication across all services
- OCI-native PKI with client- and server-side verification capabilities

**Content Standardization**
- Unified Core v1 API with multi-version support for OASF objects
- Deterministic CID generation using canonical JSON marshaling
- Cross-language and service consistency with CIDv1 record addressing
- OCI-native object storage and relationship management

**Search & Discovery**
- Local search with wildcard and pattern matching support
- Network-wide record discovery with prefix-based search capabilities  
- DHT-based routing for distributed service announcement and discovery

**Data Synchronization**
- Full and partial index synchronization with CID selection
- Automated sync workflows for simple data migration and replication
- Post-sync verification checks and search capabilities across records

**Developer Experience**
- Native Client SDKs for Golang, JavaScript, TypeScript, and Python
- Standardized CLI and SDK tooling with consistent interfaces
- Decoupled signing workflows for easier usage and integration
- Kubernetes deployment with SPIRE and Federation support

### Compatibility Matrix

The following matrix shows compatibility between different component versions:

| Core Component    | Version | Compatible With                                |
| ----------------- | ------- | ---------------------------------------------- |
| **dir-apiserver** | v0.3.0  | oasf v0.3.x, oasf v0.7.x                       |
| **dirctl**        | v0.3.0  | dir-apiserver v0.3.0, oasf v0.3.x, oasf v0.7.x |
| **dir-go**        | v0.3.0  | dir-apiserver v0.3.0, oasf v0.3.x, oasf v0.7.x |
| **dir-py**        | v0.3.0  | dir-apiserver v0.3.0, oasf v0.3.x, oasf v0.7.x |
| **dir-js**        | v0.3.0  | dir-apiserver v0.3.0, oasf v0.3.x, oasf v0.7.x |

#### Helm Chart Compatibility

| Helm Chart                 | Version | Deploys Component    | Minimum Requirements |
| -------------------------- | ------- | -------------------- | -------------------- |
| **dir/helm-charts/dir**    | v0.3.0  | dir-apiserver v0.3.0 | Kubernetes 1.20+     |
| **dir/helm-charts/dirctl** | v0.3.0  | dirctl v0.3.0        | Kubernetes 1.20+     |

#### Compatibility Notes

- **Full OASF support** is available across all core components
- **dir-apiserver v0.3.0** introduces breaking changes to the API layer
- **dirctl v0.3.0** introduces breaking changes to the CLI usage
- **dir-go v0.3.0** introduces breaking changes to the SDK usage
- Older versions of **dir-apiserver** are **not compatible** with **dir-apiserver v0.3.0**
- Older versions of client components are **not compatible** with **dir-apiserver v0.3.0**
- Older versions of helm charts are **not compatible** with **dir-apiserver v0.3.0**
- Data must be manually migrated from older **dir-apiserver** versions to **dir-apiserver v0.3.0**

#### Migration Guide

Data from the OCI storage layer in the Directory can be migrated by repushing via new API endpoints.
For example:

```bash
repo=localhost:5000/dir
for tag in $(oras repo tags $repo); do
    digest=$(oras resolve $repo:$tag)
    oras blob fetch --output - $repo@$digest | dirctl push --stdin
done
```

### Added
- **API**: Implement Search API for network-wide record discovery using RecordQuery interface (#362)
- **API**: Add initial authorization framework (#330)
- **API**: Add distributed label-based announce/discovery via DHT (#285)
- **API**: Add wildcard search support with pattern matching (#355)
- **API**: Add max replicasets to keep in deployment (#207)
- **API**: Add sync API (#199)
- **CI**: Add Codecov workflow & docs (#380)
- **CI**: Introduce BSR (#212)
- **SDK**: Add SDK release process (#216)
- **SDK**: Add more gRPC services (#294)
- **SDK**: Add gRPC client code and example for JavaScript SDK (#248)
- **SDK**: Add sync support (#361)
- **SDK**: Add sign and verification (#337)
- **SDK**: Add testing solution for CI (#269)
- **SDK**: Standardize Python SDK tooling for Directory (#371)
- **SDK**: Add TypeScript/JavaScript DIR Client SDK (#407)
- **Security**: Implement server-side verification with zot (#286)
- **Security**: Use SPIFFE/SPIRE to enable security schema (#210)
- **Security**: Add spire federation support (#295)
- **Storage**: Add storage layer full-index record synchronisation (#227)
- **Storage**: Add post sync verification (#324)
- **Storage**: Enable search on synced records (#310)
- **Storage**: Add fallback to client-side verification (#373)
- **Storage**: Add policy-based publish (#333)
- **Storage**: Add custom type for error handling (#189)
- **Storage**: Add sign and verify gRPC service (#201)
- **Storage**: Add new hub https://hub.agntcy.org/directory (#202)
- **Storage**: Add cid-based synchronisation support (#401)
- **Storage**: Add rich manifest annotations (#236)

### Changed
- **API**: Switch to generic OASF objects across codebase (#381)
- **API**: Version upgrade of API services (#225)
- **API**: Update sync API and add credential RPC (#217)
- **API**: Refactor domain interfaces to align with OASF schema (#397)
- **API**: Rename v1alpha2 to v1 (#258)
- **CI**: Find better place for proto APIs (#384)
- **CI**: Reduce flaky jobs for SDK (#339)
- **CI**: Update codebase with proto namespace changes (#398)
- **CI**: Update CI task gen to ignore buf lock file changes (#275)
- **CI**: Update brew formula version (#372, #263, #257, #247)
- **CI**: Bump Go (#221)
- **CI**: Update Directory proto imports for SDKs (#421)
- **CI**: Bump OASF SDK version to v0.0.5 (#424)
- **Documentation**: Update usage documentation for record generation (#287)
- **Documentation**: Add and update README for refactored SDKs (#273)
- **Documentation**: Update README to reflect new usage documentation link and remove USAGE.md file (#332)
- **Documentation**: Update documentation setup (#394)
- **SDK**: Move and refactor Python SDK code (#229)
- **SDK**: Bump package versions for release (#274)
- **SDK**: Bump versions for release (#249)
- **SDK**: Support streams & update docs (#284)
- **SDK**: Update API code and add example code for Python SDK (#237)
- **Storage**: Migrate record signature to OCI native signature (#250)
- **Storage**: Store implementations and digest/CID calculation (#238)
- **Storage**: Standardize and cleanup store providers (#385)
- **Storage**: Improve logging to suppress misleading errors in database and routing layers (#289)
- **Storage**: Refactor E2E Test Suite & Utilities Enhancement (#268)
- **Storage**: Refactor e2e tests multiple OASF versions (#278)
- **Storage**: Refactor: remove semantic tags keep only CID tag (#265)
- **Storage**: Refactor: remove generated OASF objects (#356)
- **Storage**: Refactor: remove builder artifacts and build cmd usages (#329)
- **Storage**: Refactor: remove agent refs (#331)
- **Storage**: Refactor: remove redundant proto files (#219)
- **Storage**: Refactor: remove Legacy List API and Migrate to RecordQuery-Based System (#342)
- **Storage**: Refactor: remove Python code generation (#215)

### Fixed
- **API**: Resolve buf proto API namespacing issues (#393)
- **API**: Add sync testdata (#396)
- **API**: Update apiserver.env to use new config values (#406)
- **API**: Suppress command usage display on runtime errors (#290)
- **API**: Quick-fix for e2e CLI cmd state handling (#270)
- **API**: Fix/CI task gen (#271)
- **CI**: Allow dir-hub-maintainers release (#402)
- **SDK**: Fix Python SDK imports and tests (#403)
- **SDK**: Fix codeowners file (#404)
- **SDK**: Flaky SDK CICD tests (#422)
- **Storage**: Add separate maintainers for hub CLI directory (#375)
- **Storage**: Update agent directory default location (#226)
- **Storage**: Flaky e2e test and restructure test suites (#416)
- **Storage**: E2E sync test cleanup (#423)

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.13...v0.3.0)

---

## [v0.2.13] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.12...v0.2.13)

---

## [v0.2.12] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.11...v0.2.12)

---

## [v0.2.11] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.10...v0.2.11)

---

## [v0.2.10] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.9...v0.2.10)

---

## [v0.2.9] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.8...v0.2.9)

---

## [v0.2.8] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.7...v0.2.8)

---

## [v0.2.7] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.6...v0.2.7)

---

## [v0.2.6] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.5...v0.2.6)

---

## [v0.2.5] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.4...v0.2.5)

---

## [v0.2.4] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.3...v0.2.4)

---

## [v0.2.3] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.2...v0.2.3)

---

## [v0.2.2] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.1...v0.2.2)

---

## [v0.2.1] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.2.0...v0.2.1)

---

## [v0.2.0] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.6...v0.2.0)

---

## [v0.1.6] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.5...v0.1.6)

---

## [v0.1.5] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.4...v0.1.5)

---

## [v0.1.4] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.3...v0.1.4)

---

## [v0.1.3] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.2...v0.1.3)

---

## [v0.1.2] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.1...v0.1.2)

---

## [v0.1.1] - Previous Release

[Full Changelog](https://github.com/agntcy/dir/compare/v0.1.0...v0.1.1)

---

## [v0.1.0] - Initial Release

[Full Changelog](https://github.com/agntcy/dir/releases/tag/v0.1.0)

---

## Legend

- **Added** for new features
- **Changed** for changes in existing functionality
- **Deprecated** for soon-to-be removed features
- **Removed** for now removed features
- **Fixed** for any bug fixes
- **Security** for vulnerability fixes
