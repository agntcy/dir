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
	"time"

	typesv1 "buf.build/gen/go/agntcy/oasf/protocolbuffers/go/agntcy/oasf/types/v1"
	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// DefaultMCPCLIPath is the default binary name resolved via PATH.
	DefaultMCPCLIPath = "mcp-scanner"

	mcpModuleName = "integration/mcp"
)

var mcpLogger = logging.Logger("utils/scanner/mcp")

// MCPConfig holds configuration for the MCP runner.
type MCPConfig struct {
	// CLIPath is the path to the mcp-scanner binary. Defaults to DefaultMCPCLIPath.
	CLIPath string

	// ProcessTimeout bounds each process the runner starts: the git clone, the
	// source scan, and every endpoint subcommand. Zero means no bound beyond
	// the context passed to Run.
	ProcessTimeout time.Duration

	// DisableEndpointScan turns off the live-endpoint phase, leaving only the
	// source-code scan. The zero value keeps the phase on. It is worth turning
	// off where the reconciler must not make outbound connections at all: the
	// phase dials third-party servers named in publisher-controlled record
	// data, fetches the MCP server cards AI Catalog entries point to and the
	// server.json the MCP module's artifact links to, and costs one
	// mcp-scanner invocation per (endpoint, subcommand).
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
}

// MCPRunner invokes mcp-scanner against an MCP server in two phases: it clones
// and scans the source repository, then scans any live endpoints the record
// declares, and merges the findings.
//
// The two phases fail differently on purpose. The source scan fails hard when
// the scanner cannot run, because that is a scan we cannot vouch for, though
// an LLM that is simply not configured is a skip rather than a fault. The
// endpoint phase is skip-with-warning, because endpoints are third-party
// servers that may be down, moved, or behind auth, and one unreachable
// endpoint must not fail an otherwise-clean source scan.
type MCPRunner struct {
	cfg   MCPConfig
	fetch documentFetcher
}

// NewMCPRunner creates an MCPRunner. If cfg.CLIPath is empty, DefaultMCPCLIPath is used.
func NewMCPRunner(cfg MCPConfig) *MCPRunner {
	if cfg.CLIPath == "" {
		cfg.CLIPath = DefaultMCPCLIPath
	}

	return &MCPRunner{cfg: cfg, fetch: newDocumentFetcher(cfg.AllowPrivateEndpoints, cfg.AllowInsecureTransport)}
}

// Name returns the runner name.
func (r *MCPRunner) Name() string { return "mcp" }

// Run scans the record's MCP server in two phases and merges the results:
// the source repository is cloned and scanned, then any live endpoints the
// record declares are scanned. Either phase may skip without the other doing
// so, and a record with only one of the two still produces a usable result.
func (r *MCPRunner) Run(ctx context.Context, record *corev1.Record) (*ScanResult, []*ScanResult, error) {
	sourceResult, err := r.runSourceScan(ctx, record)
	if err != nil {
		// Hard failure: the scanner could not run, so we cannot vouch for the
		// record. Returning the error discards any endpoint findings, which is
		// the intended trade - a partial scan reported as a whole one is worse
		// than no scan.
		return nil, nil, err
	}

	if r.cfg.DisableEndpointScan {
		return sourceResult, []*ScanResult{sourceResult}, nil
	}

	endpointResult, endpointInvocations := r.runEndpointScan(ctx, record)
	invocations := append([]*ScanResult{sourceResult}, endpointInvocations...)

	return merge([]*ScanResult{sourceResult, endpointResult}), invocations, nil
}

// runSourceScan clones the record's source repository and runs the
// source-code analyzers over it.
func (r *MCPRunner) runSourceScan(ctx context.Context, record *corev1.Record) (*ScanResult, error) {
	// The source scan reads the record's first source-code locator, so its
	// target is the record. The empty string is that JSON pointer.
	repoURL, subfolder := extractSourceInfo(record)
	if repoURL == "" {
		return &ScanResult{
			ScanType:      ScanTypeBehavioral,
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
			ScanType:      ScanTypeBehavioral,
			Skipped:       true,
			SkippedReason: "no LLM configured for the behavioral analyzer",
			FailureReason: FailureLLMNotConfigured,
		}, nil
	}

	tmpDir, err := os.MkdirTemp("", "mcp-scan-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	defer os.RemoveAll(tmpDir)

	if err := gitClone(ctx, r.cfg.ProcessTimeout, repoURL, tmpDir); err != nil {
		mcpLogger.Warn("repository not cloneable, skipping scan", "url", repoURL, "error", err)

		// Not classified more finely: git hides private, deleted, renamed and
		// rate-limited alike behind exit 128. Consumers use the
		// consecutive-failure count to judge whether it is durable.
		reason := FailureSourceUnreachable
		if timeout := ClassifyError(ctx, err); timeout == FailureScannerTimeout {
			reason = FailureScannerTimeout
		}

		return &ScanResult{
			ScanType:      ScanTypeBehavioral,
			Skipped:       true,
			SkippedReason: fmt.Sprintf("git clone failed: %s: %s", repoURL, err),
			FailureReason: reason,
		}, nil
	}

	scanDir := tmpDir
	if subfolder != "" {
		// The subfolder is publisher-controlled record data. Rooting the inner
		// join at "/" collapses any leading .. so it cannot walk out of the clone.
		scanDir = filepath.Join(tmpDir, filepath.Join("/", subfolder))
	}

	absDir, err := filepath.Abs(scanDir)
	if err != nil {
		return nil, fmt.Errorf("resolve absolute path: %w", err)
	}

	rawOutput, outPath, err := runMCPScanner(ctx, r.cfg.ProcessTimeout, r.cfg.CLIPath, absDir)
	if err != nil {
		return nil, fmt.Errorf("mcp-scanner: %w", err)
	}

	result, err := parseMCPOutput(rawOutput)
	if err != nil {
		return nil, err
	}

	// The subcommand selects its own analyzer, so behavioral is the only one
	// this phase runs.
	result.ScanType = ScanTypeBehavioral
	result.Analyzers = []string{"behavioral"}
	result.setInvocation(scanInvocation{}.
		arg(r.cfg.CLIPath).
		arg("behavioral").
		vary(absDir).
		arg("--output").
		vary(outPath))

	return result, nil
}

// extractSourceInfo decodes the record and extracts the source-code repository URL
// and optional subfolder. The scan targets the record, so no locator pointer
// is returned.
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

// extractSubfolder returns the first repository.subfolder of a module's
// server, as mcpServer reads it. The source scan does not fetch a server.json
// an artifact only links to, so that one gives no subfolder here.
func extractSubfolder(modules []*typesv1.Module) string {
	for i, mod := range modules {
		sf := getNestedString(mcpServer(i, mod), "repository", "subfolder")
		if sf != "" {
			return sf
		}
	}

	return ""
}

// mcpServer returns what a module declares its MCP server in. For an MCP
// module with an artifact, that is the server.json the artifact embeds, or nil
// when it only links one. Any other module, such as an MCP module of an older
// record, declares it in its data, which is itself the OASF mcp_data object.
func mcpServer(moduleIndex int, mod *typesv1.Module) *structpb.Struct {
	if artifact := mod.GetArtifact(); mod.GetName() == mcpModuleName && hasPayload(artifact) {
		server, _ := artifactDocument(moduleIndex, artifact)

		return server
	}

	return mod.GetData()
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

func gitClone(ctx context.Context, timeout time.Duration, repoURL, dest string) error {
	ctx, cancel := processContext(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", repoURL, dest)
	cmd.Stderr = nil

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git clone: %w", processError(ctx, err))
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

func runMCPScanner(ctx context.Context, timeout time.Duration, cliPath, scanDir string) ([]byte, string, error) {
	ctx, cancel := processContext(ctx, timeout)
	defer cancel()

	outDir, err := os.MkdirTemp("", "mcp-scan-out-*")
	if err != nil {
		return nil, "", fmt.Errorf("create mcp-scanner output dir: %w", err)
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

		return nil, "", fmt.Errorf("mcp-scanner exited with error: %w", processError(ctx, err))
	}

	out, err := os.ReadFile(outPath)
	if err != nil {
		return nil, "", fmt.Errorf("read mcp-scanner output: %w", err)
	}

	return out, outPath, nil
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
