// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/protobuf/types/known/structpb"
)

// DefaultMCPCLIPath is the default binary name resolved via PATH.
const DefaultMCPCLIPath = "mcp-scanner"

var mcpLogger = logging.Logger("utils/scanner/mcp")

// MCPConfig holds configuration for the MCP runner.
type MCPConfig struct {
	// CLIPath is the path to the mcp-scanner binary. Defaults to DefaultMCPCLIPath.
	CLIPath string

	// DisableEndpointScan turns off the live-endpoint phase, leaving only the
	// source-code scan. The zero value keeps the phase on. It is worth turning
	// off where the reconciler must not make outbound connections at all: the
	// phase dials third-party servers named in publisher-controlled record
	// data, and costs one mcp-scanner invocation per (endpoint, subcommand).
	DisableEndpointScan bool

	// AllowPrivateEndpoints permits endpoints on loopback, link-local,
	// private, and other reserved ranges. The zero value rejects them, so the
	// safe posture is the default one. Self-hosted deployments where the
	// directory and the MCP servers share a private network need this on.
	AllowPrivateEndpoints bool

	// AllowInsecureTransport permits plain http endpoints. It is separate from
	// AllowPrivateEndpoints on purpose: an operator who needs to reach a
	// private-range endpoint should not thereby also opt into cleartext scans
	// of arbitrary public hosts.
	AllowInsecureTransport bool

	// MaxEndpointsPerRecord bounds how many endpoints a single record can make
	// the reconciler dial. Zero or negative means
	// DefaultMaxEndpointsPerRecord. Validating where a scan may connect does
	// not bound how many connections one record can cause, and the list is
	// publisher-controlled.
	MaxEndpointsPerRecord int
}

// MCPRunner invokes mcp-scanner against an MCP server in two phases: it clones
// and scans the source repository, then scans any live endpoints the record
// declares, and merges the findings. An integration/ai_catalog module contributes
// the same two inputs from each MCP Server Card it carries: repository for the
// source phase, remotes for the endpoint phase. A card the catalog only links
// is fetched before those fields can be read.
//
// The two phases fail differently on purpose. The source scan fails hard when
// the scanner cannot run, because that is a scan we cannot vouch for, though
// an LLM that is simply not configured is a skip rather than a fault. The
// endpoint phase is skip-with-warning, because endpoints are third-party
// servers that may be down, moved, or behind auth, and one unreachable
// endpoint must not fail an otherwise-clean source scan.
type MCPRunner struct {
	cfg MCPConfig
}

// NewMCPRunner creates an MCPRunner. If cfg.CLIPath is empty, DefaultMCPCLIPath is used.
func NewMCPRunner(cfg MCPConfig) *MCPRunner {
	if cfg.CLIPath == "" {
		cfg.CLIPath = DefaultMCPCLIPath
	}

	return &MCPRunner{cfg: cfg}
}

// Name returns the runner name.
func (r *MCPRunner) Name() string { return "mcp" }

// Run scans the record's MCP server in two phases and merges the results:
// the source repository is cloned and scanned, then any live endpoints the
// record declares are scanned. Either phase may skip without the other doing
// so, and a record with only one of the two still produces a usable result.
//
// Server cards inside an AI Catalog module are additional sources of
// repositories and endpoints. DisableEndpointScan still suppresses every live
// MCP connection, including ones named by a catalog; it does not suppress
// fetching a linked card, because the source phase needs the repository URL
// that card carries.
func (r *MCPRunner) Run(ctx context.Context, record *corev1.Record) (*ScanResult, error) {
	fromCatalog := r.catalogTargets(ctx, record)

	sourceResult, err := r.runSourceScan(ctx, record, fromCatalog.sources)
	if err != nil {
		// Hard failure: the scanner could not run, so we cannot vouch for the
		// record. Returning the error discards any endpoint findings, which is
		// the intended trade - a partial scan reported as a whole one is worse
		// than no scan.
		return nil, err
	}

	results := []*ScanResult{sourceResult}
	results = append(results, fromCatalog.problems...)

	if !r.cfg.DisableEndpointScan {
		results = append(results, r.runEndpointScan(ctx, record, fromCatalog.endpoints...))
	}

	merged := merge(results)
	merged.Notices = append(merged.Notices, fromCatalog.notices...)

	return merged, nil
}

// maxTargets is the per-record cap shared by endpoint dials, source clones,
// and catalog document fetches. Zero config means the default.
func (r *MCPRunner) maxTargets() int {
	if r.cfg.MaxEndpointsPerRecord <= 0 {
		return DefaultMaxEndpointsPerRecord
	}

	return r.cfg.MaxEndpointsPerRecord
}

// runSourceScan clones each source repository and runs the source-code
// analyzers over it. extra are repositories named by MCP Server Cards; the
// record's own source_code locator is always first so it keeps its place
// under the cap.
func (r *MCPRunner) runSourceScan(ctx context.Context, record *corev1.Record, extra []sourceTarget) (*ScanResult, error) {
	var targets []sourceTarget

	if repoURL, subfolder := extractSourceInfo(record); repoURL != "" {
		targets = append(targets, sourceTarget{repoURL: repoURL, subfolder: subfolder})
	}

	targets = dedupeSources(append(targets, extra...))
	if len(targets) == 0 {
		return &ScanResult{
			Skipped:       true,
			SkippedReason: "no source-code locator found",
			FailureReason: FailureSourceNotDeclared,
		}, nil
	}

	// behavioral runs an LLM alignment pass and exits non-zero without
	// credentials for it, whatever --analyzers asks for, and it is the only
	// subcommand that takes a source tree. Skipping keeps a deployment with no
	// LLM configured from failing every record that declares source code.
	if !llmConfigured() {
		return &ScanResult{
			Skipped:       true,
			SkippedReason: "no LLM configured for the behavioral analyzer",
			FailureReason: FailureLLMNotConfigured,
		}, nil
	}

	maxSources := r.maxTargets()

	var notices []string

	if len(targets) > maxSources {
		mcpLogger.Warn("record declares more MCP source repositories than the per-record cap, truncating",
			"declared", len(targets), "cap", maxSources)

		notices = append(notices, fmt.Sprintf("record declares %d source repositories, scanned the first %d",
			len(targets), maxSources))

		targets = targets[:maxSources]
	}

	results := make([]*ScanResult, 0, len(targets))

	for _, target := range targets {
		result, err := r.scanOneSource(ctx, target)
		if err != nil {
			return nil, err
		}

		results = append(results, result)
	}

	merged := merge(results)
	merged.Notices = append(merged.Notices, notices...)

	return merged, nil
}

// scanOneSource clones one repository and runs the behavioral analyzer on it.
// A remote target is a repository URL taken from a published Server Card, so
// it is rejected unless it is an allowed HTTP URL whose name does not resolve
// to a reserved address. The record's own source_code locator is not remote:
// published records already use that field, including locators that are local
// paths in tests.
func (r *MCPRunner) scanOneSource(ctx context.Context, target sourceTarget) (*ScanResult, error) {
	if target.remote {
		if err := catalogURLAllowed(target.repoURL, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport); err != nil {
			mcpLogger.Warn("rejected MCP repository URL, skipping", "url", redactURL(target.repoURL), "error", err)

			return &ScanResult{
				Skipped:       true,
				SkippedReason: fmt.Sprintf("repository %s: %s", redactURL(target.repoURL), err),
				FailureReason: FailureSourceUnreachable,
			}, nil
		}

		if err := r.rejectPrivateResolution(ctx, target.repoURL); err != nil {
			mcpLogger.Warn("rejected MCP repository host, skipping", "url", redactURL(target.repoURL), "error", err)

			reason := FailureSourceUnreachable
			if ClassifyError(ctx, err) == FailureScannerTimeout {
				reason = FailureScannerTimeout
			}

			return &ScanResult{
				Skipped:       true,
				SkippedReason: fmt.Sprintf("repository %s: %s", redactURL(target.repoURL), err),
				FailureReason: reason,
			}, nil
		}
	}

	tmpDir, err := os.MkdirTemp("", "mcp-scan-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	defer os.RemoveAll(tmpDir)

	if err := gitClone(ctx, target.repoURL, tmpDir); err != nil {
		mcpLogger.Warn("repository not cloneable, skipping scan", "url", redactURL(target.repoURL), "error", err)

		// Not classified more finely: git hides private, deleted, renamed and
		// rate-limited alike behind exit 128. Consumers use the
		// consecutive-failure count to judge whether it is durable.
		reason := FailureSourceUnreachable
		if timeout := ClassifyError(ctx, err); timeout == FailureScannerTimeout {
			reason = FailureScannerTimeout
		}

		return &ScanResult{
			Skipped:       true,
			SkippedReason: fmt.Sprintf("git clone failed: %s: %s", redactURL(target.repoURL), err),
			FailureReason: reason,
		}, nil
	}

	scanDir := tmpDir
	if target.subfolder != "" {
		// The subfolder is publisher-controlled record data. Rooting the inner
		// join at "/" collapses any leading .. so it cannot walk out of the clone.
		scanDir = filepath.Join(tmpDir, filepath.Join("/", target.subfolder))
	}

	absDir, err := filepath.Abs(scanDir)
	if err != nil {
		return nil, fmt.Errorf("resolve absolute path: %w", err)
	}

	rawOutput, err := runMCPScanner(ctx, r.cfg.CLIPath, absDir)
	if err != nil {
		return nil, fmt.Errorf("mcp-scanner: %w", err)
	}

	result, err := parseMCPOutput(rawOutput)
	if err != nil {
		return nil, err
	}

	// The subcommand selects its own analyzer, so behavioral is the only one
	// this phase runs.
	result.Analyzers = []string{"behavioral"}

	return result, nil
}

// extractSourceInfo decodes the record and extracts the source-code repository URL
// and optional subfolder.
func extractSourceInfo(record *corev1.Record) (string, string) {
	if record == nil {
		return "", ""
	}

	decoded, err := record.Decode()
	if err != nil {
		return "", ""
	}

	if !decoded.HasV1() {
		return "", ""
	}

	v1 := decoded.GetV1()

	return extractSourceCodeURL(v1.GetLocators()), extractSubfolder(v1.GetModules())
}

func extractSourceCodeURL(locators []*typesv1.Locator) string {
	for _, loc := range locators {
		if loc.GetType() == "source_code" && len(loc.GetUrls()) > 0 {
			return loc.GetUrls()[0]
		}
	}

	return ""
}

// extractSubfolder walks modules[*].data.repository.subfolder. A module's
// data is itself the OASF mcp_data object, so repository sits directly under it.
func extractSubfolder(modules []*typesv1.Module) string {
	for _, mod := range modules {
		sf := getNestedString(mod.GetData(), "repository", "subfolder")
		if sf != "" {
			return sf
		}
	}

	return ""
}

// getNestedString traverses nested protobuf Structs by the given keys
// and returns the final value as a string, or "" if any step is missing.
func getNestedString(s *structpb.Struct, keys ...string) string {
	if s == nil || len(keys) == 0 {
		return ""
	}

	for i, k := range keys {
		v := s.GetFields()[k]
		if v == nil {
			return ""
		}

		if i == len(keys)-1 {
			return v.GetStringValue()
		}

		s = v.GetStructValue()
		if s == nil {
			return ""
		}
	}

	return ""
}

func gitClone(ctx context.Context, repoURL, dest string) error {
	cmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", repoURL, dest)
	cmd.Stderr = nil

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git clone: %w", err)
	}

	return nil
}

// mcpSourceArgs builds the argv for the source-code scan.
//
// --output has to follow the subcommand. The behavioral subparser redeclares
// it, and the subparser's default overwrites whatever a leading one set, so a
// conventionally-placed flag leaves the results on stdout - where the
// scanner's own logs and LiteLLM's banners already are.
func mcpSourceArgs(scanDir, outputPath string) []string {
	return []string{
		"behavioral", scanDir,
		"--output", outputPath,
	}
}

func runMCPScanner(ctx context.Context, cliPath, scanDir string) ([]byte, error) {
	outDir, err := os.MkdirTemp("", "mcp-scan-out-*")
	if err != nil {
		return nil, fmt.Errorf("create mcp-scanner output dir: %w", err)
	}

	defer os.RemoveAll(outDir)

	outPath := filepath.Join(outDir, "scan-result.json")

	var stderr bytes.Buffer

	//nolint:gosec // G204: cliPath is operator config, and the argv is fixed - both paths are ours, under temp dirs.
	cmd := exec.CommandContext(ctx, cliPath, mcpSourceArgs(scanDir, outPath)...)
	cmd.Stderr = &stderr
	cmd.Env = buildMCPScannerEnv()

	if err := cmd.Run(); err != nil {
		mcpLogger.Warn("mcp-scanner stderr", "output", strings.TrimSpace(stderr.String()))

		return nil, fmt.Errorf("mcp-scanner exited with error: %w", err)
	}

	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read mcp-scanner output: %w", err)
	}

	return out, nil
}

// buildMCPScannerEnv returns the parent env with MCP_SCANNER_LLM_* vars derived from
// the AZURE_* equivalents so CI config does not need to duplicate them.
func buildMCPScannerEnv() []string {
	env := os.Environ()
	env = appendEnvIfMissing(env, "MCP_SCANNER_LLM_API_KEY", os.Getenv("AZURE_OPENAI_API_KEY"))
	env = appendEnvIfMissing(env, "MCP_SCANNER_LLM_BASE_URL", os.Getenv("AZURE_OPENAI_BASE_URL"))
	env = appendEnvIfMissing(env, "MCP_SCANNER_LLM_MODEL", azureLLMModel())
	env = appendEnvIfMissing(env, "MCP_SCANNER_LLM_API_VERSION", os.Getenv("AZURE_OPENAI_API_VERSION"))

	return env
}

// azureLLMModel names the configured Azure deployment in the azure/<deployment>
// form the scanner resolves, or "" when there is no deployment to name. A bare
// "azure/" is not a model the scanner can resolve.
func azureLLMModel() string {
	deployment := os.Getenv("AZURE_OPENAI_DEPLOYMENT")
	if deployment == "" {
		return ""
	}

	return "azure/" + deployment
}

// llmConfigured reports whether an LLM is configured for the scanner, either
// directly or through the AZURE_OPENAI_* vars buildMCPScannerEnv maps from.
func llmConfigured() bool {
	direct := os.Getenv("MCP_SCANNER_LLM_API_KEY") != "" &&
		os.Getenv("MCP_SCANNER_LLM_MODEL") != ""

	azure := os.Getenv("AZURE_OPENAI_API_KEY") != "" &&
		os.Getenv("AZURE_OPENAI_BASE_URL") != "" &&
		os.Getenv("AZURE_OPENAI_DEPLOYMENT") != ""

	return direct || azure
}

func appendEnvIfMissing(env []string, key, fallback string) []string {
	if os.Getenv(key) != "" || fallback == "" {
		return env
	}

	return append(env, key+"="+fallback)
}

// --- output parsing ---

// mcpScannerResult represents a single result from `mcp-scanner --raw`.
// Findings stays raw because its shape varies; see analyzerFindings.
type mcpScannerResult struct {
	ToolName   string          `json:"tool_name"`
	ServerName string          `json:"server_name"`
	Status     string          `json:"status"`
	IsSafe     bool            `json:"is_safe"`
	Findings   json.RawMessage `json:"findings"`
}

// mcpAnalyzerResult represents the output of a single analyzer within mcp-scanner.
type mcpAnalyzerResult struct {
	Severity      string   `json:"severity"`
	ThreatSummary string   `json:"threat_summary"`
	ThreatNames   []string `json:"threat_names"`
	TotalFindings int      `json:"total_findings"`
}

// mcpListedFinding is one entry of the array form of findings.
type mcpListedFinding struct {
	Severity string `json:"severity"`
	Summary  string `json:"summary"`
	Analyzer string `json:"analyzer"`
}

// mcpFinding is the shape-independent view of one analyzer's verdict.
type mcpFinding struct {
	analyzer string
	severity string
	summary  string
	names    []string
}

// analyzerFindings normalizes the two shapes mcp-scanner uses for findings:
// most subcommands return an object keyed by analyzer name, while
// `instructions` returns an array of entries that name their own analyzer.
func (r mcpScannerResult) analyzerFindings() ([]mcpFinding, error) {
	if len(r.Findings) == 0 {
		return nil, nil
	}

	var byAnalyzer map[string]mcpAnalyzerResult
	if err := json.Unmarshal(r.Findings, &byAnalyzer); err == nil {
		findings := make([]mcpFinding, 0, len(byAnalyzer))
		for name, a := range byAnalyzer {
			findings = append(findings, mcpFinding{
				analyzer: name,
				severity: a.Severity,
				summary:  a.ThreatSummary,
				names:    a.ThreatNames,
			})
		}

		// Map iteration is randomized, so without this two scans of identical
		// output produce reports that differ only in finding order.
		slices.SortFunc(findings, func(a, b mcpFinding) int {
			return strings.Compare(a.analyzer, b.analyzer)
		})

		return findings, nil
	}

	var listed []mcpListedFinding
	if err := json.Unmarshal(r.Findings, &listed); err != nil {
		return nil, fmt.Errorf("parse mcp-scanner findings: %w", err)
	}

	findings := make([]mcpFinding, 0, len(listed))
	for _, f := range listed {
		findings = append(findings, mcpFinding{
			analyzer: f.Analyzer,
			severity: f.Severity,
			summary:  f.Summary,
		})
	}

	return findings, nil
}

// subject names what a result is about. `instructions` results describe a
// server rather than a tool and so carry no tool_name.
func (r mcpScannerResult) subject() string {
	if r.ToolName != "" {
		return r.ToolName
	}

	return r.ServerName
}

func parseMCPOutput(raw []byte) (*ScanResult, error) {
	results, err := decodeMCPResults(raw)
	if err != nil {
		return nil, fmt.Errorf("parse mcp-scanner output: %w", err)
	}

	if len(results) == 0 {
		return &ScanResult{Safe: true}, nil
	}

	var findings []Finding

	for _, r := range results {
		if r.IsSafe {
			continue
		}

		analyzerFindings, err := r.analyzerFindings()
		if err != nil {
			return nil, err
		}

		for _, af := range analyzerFindings {
			msg := fmt.Sprintf("[%s] %s: %s", af.analyzer, r.subject(), af.summary)

			if len(af.names) > 0 {
				msg += " (" + strings.Join(af.names, ", ") + ")"
			}

			findings = append(findings, Finding{Severity: mapScannerSeverity(af.severity), Message: msg})
		}
	}

	return &ScanResult{Safe: len(findings) == 0, Findings: findings}, nil
}

// decodeMCPResults extracts the results array from output that may carry log
// lines either side of it: the live-server subcommands ignore --output, and an
// ANSI colour escape (\x1b[1;31m) contains a '[' of its own. A non-empty array
// wins outright so a bracket in a log line cannot pass an empty result off as
// a clean scan.
func decodeMCPResults(raw []byte) ([]mcpScannerResult, error) {
	var (
		empty      []mcpScannerResult
		foundEmpty bool
	)

	for off := 0; off < len(raw); {
		idx := bytes.IndexByte(raw[off:], '[')
		if idx < 0 {
			break
		}

		start := off + idx
		off = start + 1

		var results []mcpScannerResult

		// Decoder, not Unmarshal: log lines may trail the array too.
		if err := json.NewDecoder(bytes.NewReader(raw[start:])).Decode(&results); err != nil {
			continue
		}

		if len(results) > 0 {
			return results, nil
		}

		if !foundEmpty {
			empty, foundEmpty = results, true
		}
	}

	if foundEmpty {
		return empty, nil
	}

	return nil, errors.New("no JSON results array found in output")
}
