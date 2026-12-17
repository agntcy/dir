// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/api/exportfmt"
	"github.com/agntcy/dir/utils/logging"
)

const (
	// DefaultSkillCLIPath is the default binary name resolved via PATH.
	DefaultSkillCLIPath = "skill-scanner"

	agentSkillsModuleName = "core/language_model/agentskills"
)

var skillLogger = logging.Logger("utils/scanner/skill")

// SkillConfig holds configuration for the Skill runner.
type SkillConfig struct {
	// CLIPath is the path to the skill-scanner binary. Defaults to DefaultSkillCLIPath.
	CLIPath string

	// ProcessTimeout bounds each skill-scanner process. Zero means no bound
	// beyond the context passed to Run.
	ProcessTimeout time.Duration

	// DisableURLFetch turns off fetching the skills AI Catalog entries point
	// to by url and the skill the agentskills module's artifact links to,
	// leaving only the skills the record carries.
	DisableURLFetch bool

	// AllowPrivateEndpoints and AllowInsecureTransport apply the MCP endpoint
	// policy to skill URLs: private addresses and plain http are refused
	// unless the operator allows them.
	AllowPrivateEndpoints  bool
	AllowInsecureTransport bool
}

// skillEntryTypes are the AI Catalog entry types that carry or point to a
// skill.
var skillEntryTypes = []string{catalogTypeSkillMD, catalogTypeSkillGzip, catalogTypeAISkill, catalogTypeSkillMarkdown}

// SkillRunner invokes skill-scanner to scan agent skill directories: the
// agentskills module's artifact and the skill entries of AI Catalog modules.
// Each skill is extracted to a temporary directory and scanned with
// `skill-scanner scan`.
type SkillRunner struct {
	cfg   SkillConfig
	fetch documentFetcher
}

// NewSkillRunner creates a SkillRunner. If cfg.CLIPath is empty, DefaultSkillCLIPath is used.
func NewSkillRunner(cfg SkillConfig) *SkillRunner {
	if cfg.CLIPath == "" {
		cfg.CLIPath = DefaultSkillCLIPath
	}

	return &SkillRunner{cfg: cfg, fetch: newDocumentFetcher(cfg.AllowPrivateEndpoints, cfg.AllowInsecureTransport)}
}

// Name returns the runner name.
func (r *SkillRunner) Name() string { return "skill" }

// Run scans every skill in the record: the agentskills module's bundle, each
// inline skill entry of an AI Catalog module, and each skill an entry points
// to by url. A module skill its artifact only links to is fetched first. Each
// skill is extracted to a temporary directory and scanned with
// `skill-scanner scan`.
//
// A fetched SKILL.md is only the skill's instructions, not the files it
// bundles, so its entry also gets a skipped invocation saying so, and the scan
// reads as partial. A skill that cannot be fetched is a skipped invocation for
// its module or entry.
func (r *SkillRunner) Run(ctx context.Context, record *corev1.Record) (*ScanResult, []*ScanResult, error) {
	var unusable []*ScanResult

	if !r.cfg.DisableURLFetch {
		record, unusable = embedLinkedArtifact(ctx, r.fetch, record, agentSkillsModuleName, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport)
	}

	artifacts := locateSkillArtifacts(record)

	if !r.cfg.DisableURLFetch {
		fetched, skipped := r.fetchSkillReferences(ctx, recordCatalogReferences(record, skillEntryTypes...))
		artifacts = append(artifacts, fetched...)
		unusable = append(unusable, skipped...)
	}

	if len(artifacts) == 0 {
		if len(unusable) > 0 {
			return merge(unusable), unusable, nil
		}

		return oneInvocation("", &ScanResult{
			Skipped:       true,
			SkippedReason: "no agentskills module found",
			FailureReason: FailureArtifactMissing,
		})
	}

	targets := make([]string, len(artifacts))
	for i, artifact := range artifacts {
		targets[i] = artifact.target
	}

	result, invocations, err := scanTargets(ctx, targets, func(i int) (*ScanResult, error) {
		return r.scanArtifact(ctx, artifacts[i].raw)
	})
	if err != nil {
		return nil, nil, err
	}

	for _, artifact := range artifacts {
		if artifact.uncovered != "" {
			invocations = append(invocations, &ScanResult{
				Target:        artifact.target,
				Skipped:       true,
				SkippedReason: artifact.uncovered,
				FailureReason: FailureArtifactMissing,
			})
		}
	}

	invocations = append(invocations, unusable...)
	if len(invocations) == len(targets) {
		return result, invocations, nil
	}

	return merge(invocations), invocations, nil
}

// scanArtifact runs skill-scanner against one skill: SKILL.md content, or a
// gzip bundle.
func (r *SkillRunner) scanArtifact(ctx context.Context, raw []byte) (*ScanResult, error) {
	tmpDir, err := os.MkdirTemp("", "skill-scan-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	defer os.RemoveAll(tmpDir)

	if err := exportfmt.ExtractSkillBundleArchive(raw, tmpDir); err != nil {
		return nil, fmt.Errorf("extract skill content: %w", err)
	}

	rawOutput, err := runSkillScanner(ctx, r.cfg.ProcessTimeout, r.cfg.CLIPath, tmpDir)
	if err != nil {
		return nil, fmt.Errorf("skill-scanner: %w", err)
	}

	result, err := parseSkillOutput(rawOutput)
	if err != nil {
		return nil, err
	}

	result.Version = getVersion(r.cfg.CLIPath, "--version")
	// static, bytecode, and pipeline run by default; behavioral and trigger are
	// explicitly enabled via --use-behavioral and --use-trigger.
	result.Analyzers = []string{"behavioral", "bytecode", "pipeline", "static", "trigger"}
	result.setInvocation(scanInvocation{}.
		arg(r.cfg.CLIPath).
		arg("scan").
		vary(tmpDir).
		args("--use-behavioral", "--use-trigger", "--detailed", "--format", "json"))

	return result, nil
}

// skillArtifact is one skill to scan and the target it was read from.
type skillArtifact struct {
	target string
	raw    []byte
	// uncovered says what part of the skill the scan cannot see, or is empty.
	uncovered string
}

// locateSkillArtifacts returns the agentskills module's artifact, followed by
// the content of each inline skill entry of an AI Catalog module.
func locateSkillArtifacts(record *corev1.Record) []skillArtifact {
	var artifacts []skillArtifact

	if raw, target := locateSkillArtifact(record); raw != nil {
		artifacts = append(artifacts, skillArtifact{target: target, raw: raw})
	}

	for _, entry := range recordCatalogEntries(record, skillEntryTypes...) {
		if raw := entrySkillContent(entry); raw != nil {
			artifacts = append(artifacts, skillArtifact{target: entry.target, raw: raw})
		}
	}

	return artifacts
}

// entrySkillContent returns the skill a catalog entry embeds. Inline data is
// JSON, so a markdown skill is a string holding SKILL.md, and a gzip bundle is
// a string holding the base64-encoded archive. Any other shape has no content
// to scan.
func entrySkillContent(entry catalogEntry) []byte {
	content := entry.data.GetStringValue()
	if content == "" {
		return nil
	}

	if entry.entryType != catalogTypeSkillGzip {
		return []byte(content)
	}

	raw, err := base64.StdEncoding.DecodeString(content)
	if err != nil {
		skillLogger.Warn("failed to base64-decode skill catalog entry", "target", entry.target, "error", err)

		return nil
	}

	return raw
}

// skillArtifactBytes finds the agentskills module in the record and returns the
// raw artifact bytes (base64-decoded from modules[*].artifact.data).
// Returns nil if the module is absent or the artifact is unreadable.
func skillArtifactBytes(record *corev1.Record) []byte {
	raw, _ := locateSkillArtifact(record)

	return raw
}

// locateSkillArtifact returns the first agentskills artifact and the target
// of its module. The target is the record when no artifact is scanned.
func locateSkillArtifact(record *corev1.Record) ([]byte, string) {
	if record == nil {
		return nil, ""
	}

	data := record.GetData()
	if data == nil {
		return nil, ""
	}

	modules := data.GetFields()["modules"].GetListValue().GetValues()
	for i, modVal := range modules {
		mod := modVal.GetStructValue()
		if mod == nil {
			continue
		}

		if mod.GetFields()["name"].GetStringValue() != agentSkillsModuleName {
			continue
		}

		encoded := mod.GetFields()["artifact"].GetStructValue().GetFields()["data"].GetStringValue()
		if encoded == "" {
			return nil, ""
		}

		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			skillLogger.Warn("failed to base64-decode skill artifact", "error", err)

			return nil, ""
		}

		return raw, fmt.Sprintf("/modules/%d", i)
	}

	return nil, ""
}

func runSkillScanner(ctx context.Context, timeout time.Duration, cliPath, scanDir string) ([]byte, error) {
	ctx, cancel := processContext(ctx, timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, cliPath, "scan", scanDir,
		"--use-behavioral",
		"--use-trigger",
		"--detailed",
		"--format", "json",
	)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = buildSkillScannerEnv()

	if err := cmd.Run(); err != nil {
		skillLogger.Warn("skill-scanner stderr", "output", strings.TrimSpace(stderr.String()))

		return nil, fmt.Errorf("skill-scanner exited with error: %w", processError(ctx, err))
	}

	return stdout.Bytes(), nil
}

// buildSkillScannerEnv returns the parent env with SKILL_SCANNER_LLM_* vars derived
// from the AZURE_* equivalents so CI config does not need to duplicate them.
func buildSkillScannerEnv() []string {
	env := os.Environ()
	env = appendEnvIfMissing(env, "SKILL_SCANNER_LLM_API_KEY", os.Getenv("AZURE_OPENAI_API_KEY"))
	env = appendEnvIfMissing(env, "SKILL_SCANNER_LLM_BASE_URL", os.Getenv("AZURE_OPENAI_BASE_URL"))
	env = appendEnvIfMissing(env, "SKILL_SCANNER_LLM_MODEL", "azure/"+os.Getenv("AZURE_OPENAI_DEPLOYMENT"))
	env = appendEnvIfMissing(env, "SKILL_SCANNER_LLM_API_VERSION", os.Getenv("AZURE_OPENAI_API_VERSION"))
	env = appendEnvIfMissing(env, "SKILL_SCANNER_LLM_PROVIDER", "openai-compatible")

	return env
}

// --- output parsing ---

type skillScanResult struct {
	IsSafe   bool           `json:"is_safe"`
	Findings []skillFinding `json:"findings"`
}

type skillFinding struct {
	Severity    string `json:"severity"`
	Category    string `json:"category"`
	RuleID      string `json:"rule_id"`
	Description string `json:"description"`
	Remediation string `json:"remediation"`
}

func parseSkillOutput(raw []byte) (*ScanResult, error) {
	raw = trimToSkillJSON(raw)

	// skill-scanner scan outputs a single object; scan-all outputs an array.
	// Normalise to a slice so we can handle both.
	results, err := parseSkillJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("parse skill-scanner output: %w", err)
	}

	if len(results) == 0 {
		return &ScanResult{Safe: true}, nil
	}

	var findings []Finding

	for _, r := range results {
		for _, f := range r.Findings {
			findings = append(findings, Finding{
				Severity: mapScannerSeverity(f.Severity),
				Message:  fmt.Sprintf("[%s] %s: %s", f.RuleID, f.Category, f.Description),
			})
		}
	}

	allSafe := true

	for _, r := range results {
		if !r.IsSafe {
			allSafe = false

			break
		}
	}

	return &ScanResult{Safe: allSafe, Findings: findings}, nil
}

// trimToSkillJSON strips leading non-JSON bytes by finding the first '{' or '['.
// Unlike the MCP trimToJSON (which only looks for '['), skill-scanner emits a
// top-level object so we must also accept '{'.
func trimToSkillJSON(raw []byte) []byte {
	for i, b := range raw {
		if b == '{' || b == '[' {
			return raw[i:]
		}
	}

	return raw
}

// parseSkillJSON decodes either a single skillScanResult object or an array of them.
func parseSkillJSON(raw []byte) ([]skillScanResult, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, nil
	}

	if raw[0] == '[' {
		var results []skillScanResult
		if err := json.Unmarshal(raw, &results); err != nil {
			return nil, fmt.Errorf("unmarshal skill-scanner array output: %w", err)
		}

		return results, nil
	}

	var result skillScanResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("unmarshal skill-scanner object output: %w", err)
	}

	return []skillScanResult{result}, nil
}
