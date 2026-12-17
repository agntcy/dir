// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package scanner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	corev1 "github.com/agntcy/dir/api/core/v1"
	"github.com/agntcy/dir/utils/logging"
	"google.golang.org/protobuf/types/known/structpb"
)

const (
	// DefaultA2ACLIPath is the default binary name resolved via PATH.
	DefaultA2ACLIPath = "a2a-scanner"

	a2aModuleName = "integration/a2a"
)

var a2aLogger = logging.Logger("utils/scanner/a2a")

// A2AConfig holds configuration for the A2A runner.
type A2AConfig struct {
	// CLIPath is the path to the a2a-scanner binary. Defaults to DefaultA2ACLIPath.
	CLIPath string

	// ProcessTimeout bounds each a2a-scanner process. Zero means no bound
	// beyond the context passed to Run.
	ProcessTimeout time.Duration

	// DisableURLFetch turns off fetching the AgentCards AI Catalog entries
	// point to by url and the card the a2a module's artifact links to,
	// leaving only the cards the record carries.
	DisableURLFetch bool

	// AllowPrivateEndpoints and AllowInsecureTransport apply the MCP endpoint
	// policy to card URLs: private addresses and plain http are refused unless
	// the operator allows them.
	AllowPrivateEndpoints  bool
	AllowInsecureTransport bool
}

// A2ARunner invokes a2a-scanner to scan Agent-to-Agent (A2A) protocol
// AgentCards: the a2a module's artifact and the A2A entries of AI Catalog
// modules. Each card is written to a temporary file and scanned with
// `a2a-scanner scan-card`.
type A2ARunner struct {
	cfg   A2AConfig
	fetch documentFetcher
}

// NewA2ARunner creates an A2ARunner. If cfg.CLIPath is empty, DefaultA2ACLIPath is used.
func NewA2ARunner(cfg A2AConfig) *A2ARunner {
	if cfg.CLIPath == "" {
		cfg.CLIPath = DefaultA2ACLIPath
	}

	return &A2ARunner{cfg: cfg, fetch: newDocumentFetcher(cfg.AllowPrivateEndpoints, cfg.AllowInsecureTransport)}
}

// Name returns the runner name.
func (r *A2ARunner) Name() string { return "a2a" }

// Run scans every A2A AgentCard in the record: the a2a module's card, each
// inline A2A entry of an AI Catalog module, and each card an entry points to by
// url. A module card its artifact only links to is fetched first. Each card is
// written to a temporary file and scanned with `a2a-scanner scan-card`. A card
// that cannot be fetched is a skipped invocation for its module or entry.
func (r *A2ARunner) Run(ctx context.Context, record *corev1.Record) (*ScanResult, []*ScanResult, error) {
	var unusable []*ScanResult

	if !r.cfg.DisableURLFetch {
		record, unusable = embedLinkedArtifact(ctx, r.fetch, record, a2aModuleName, r.cfg.AllowPrivateEndpoints, r.cfg.AllowInsecureTransport)
	}

	cards := locateA2ACards(record)

	if !r.cfg.DisableURLFetch {
		fetched, skipped := r.fetchCardReferences(ctx, recordCatalogReferences(record, catalogTypeA2ACard))
		cards = append(cards, fetched...)
		unusable = append(unusable, skipped...)
	}

	if len(cards) == 0 {
		if len(unusable) > 0 {
			return merge(unusable), unusable, nil
		}

		return oneInvocation("", &ScanResult{
			Skipped:       true,
			SkippedReason: "no A2A agent card found",
			FailureReason: FailureArtifactMissing,
		})
	}

	targets := make([]string, len(cards))
	for i, card := range cards {
		targets[i] = card.target
	}

	result, invocations, err := scanTargets(ctx, targets, func(i int) (*ScanResult, error) {
		return r.scanCard(ctx, cards[i].card)
	})
	if err != nil || len(unusable) == 0 {
		return result, invocations, err
	}

	invocations = append(invocations, unusable...)

	return merge(invocations), invocations, nil
}

// scanCard runs a2a-scanner against one AgentCard.
func (r *A2ARunner) scanCard(ctx context.Context, card map[string]any) (*ScanResult, error) {
	cardJSON, err := json.Marshal(card)
	if err != nil {
		return nil, fmt.Errorf("marshal A2A agent card: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "a2a-scan-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	defer os.RemoveAll(tmpDir)

	cardPath := filepath.Join(tmpDir, "agent-card.json")
	if err := os.WriteFile(cardPath, cardJSON, 0o600); err != nil { //nolint:mnd
		return nil, fmt.Errorf("write agent card: %w", err)
	}

	outputPath := filepath.Join(tmpDir, "scan-result.json")

	if err := runA2AScanner(ctx, r.cfg.ProcessTimeout, r.cfg.CLIPath, cardPath, outputPath); err != nil {
		return nil, fmt.Errorf("a2a-scanner: %w", err)
	}

	rawOutput, err := os.ReadFile(outputPath)
	if err != nil {
		return nil, fmt.Errorf("read a2a-scanner output: %w", err)
	}

	result, err := parseA2AOutput(rawOutput)
	if err != nil {
		return nil, err
	}

	result.Version = getVersion(r.cfg.CLIPath, "--version")
	// heuristic, spec, and yara are zero-dependency analyzers (no third-party
	// credentials or live endpoint required) so they are always run. llm requires
	// third-party credentials and endpoint requires a reachable A2A server; both are
	// opt-in only and wiring them up is left as follow-up work (mirroring the mcp
	// runner's llm/api analyzers and the separate RemoteRunner for live endpoints).
	result.Analyzers = []string{"heuristic", "spec", "yara"}
	result.setInvocation(scanInvocation{}.
		arg(r.cfg.CLIPath).
		arg("scan-card").
		vary(cardPath).
		args("--analyzers", "heuristic,spec,yara", "--output").
		vary(outputPath))

	return result, nil
}

// extractA2ACard decodes the record and returns the A2A AgentCard the a2a
// module's artifact embeds. Only a record without such an artifact is read
// the older way, from a module's card_data field. Per the OASF a2a_data schema
// (https://schema.oasf.outshift.com/1.0.0/objects/a2a_data) the module's data
// object holds card_data directly, so the lookup is data.card_data — not a
// nested data.a2a_data.card_data. The string is the module target, or the
// record when no card was found. The bool return indicates whether a card
// was found.
func extractA2ACard(record *corev1.Record) (map[string]any, string, bool) {
	modules := recordModules(record)

	if index, artifact := moduleArtifact(modules, a2aModuleName); artifact != nil {
		card, _ := artifactDocument(index, artifact)
		if card == nil {
			return nil, "", false
		}

		return card.AsMap(), fmt.Sprintf("/modules/%d", index), true
	}

	for i, mod := range modules {
		if card := getNestedStructValue(mod.GetData(), "card_data"); card != nil {
			return card.AsMap(), fmt.Sprintf("/modules/%d", i), true
		}
	}

	return nil, "", false
}

// a2aCard is one AgentCard to scan and the target it was read from.
type a2aCard struct {
	target string
	card   map[string]any
}

// locateA2ACards returns the a2a module's card, followed by the card of each
// inline A2A entry of an AI Catalog module.
func locateA2ACards(record *corev1.Record) []a2aCard {
	var cards []a2aCard

	if card, target, ok := extractA2ACard(record); ok {
		cards = append(cards, a2aCard{target: target, card: card})
	}

	for _, entry := range recordCatalogEntries(record, catalogTypeA2ACard) {
		if card := entryA2ACard(entry.data); card != nil {
			cards = append(cards, a2aCard{target: entry.target, card: card})
		}
	}

	return cards
}

// entryA2ACard returns the AgentCard an A2A catalog entry embeds. The entry
// data is the card itself, or a2a module data holding it under card_data, which
// is the shape Directory projects a record into.
func entryA2ACard(data *structpb.Value) map[string]any {
	document := data.GetStructValue()
	if document == nil {
		return nil
	}

	if card := getNestedStructValue(document, "card_data"); card != nil {
		return card.AsMap()
	}

	return document.AsMap()
}

// getNestedStructValue traverses nested protobuf Structs by the given keys
// and returns the struct value at the final key, or nil if any step is
// missing or not itself a struct.
func getNestedStructValue(s *structpb.Struct, keys ...string) *structpb.Struct {
	cur := s

	for _, k := range keys {
		if cur == nil {
			return nil
		}

		v := cur.GetFields()[k]
		if v == nil {
			return nil
		}

		cur = v.GetStructValue()
	}

	return cur
}

func runA2AScanner(ctx context.Context, timeout time.Duration, cliPath, cardPath, outputPath string) error {
	ctx, cancel := processContext(ctx, timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, cliPath, "scan-card", cardPath,
		"--analyzers", "heuristic,spec,yara",
		"--output", outputPath,
	)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = buildA2AScannerEnv()

	if err := cmd.Run(); err != nil {
		a2aLogger.Warn("a2a-scanner stderr", "output", strings.TrimSpace(stderr.String()))

		return fmt.Errorf("a2a-scanner exited with error: %w", processError(ctx, err))
	}

	return nil
}

// buildA2AScannerEnv returns the parent env with A2A_SCANNER_LLM_* vars derived
// from the AZURE_* equivalents so CI config does not need to duplicate them.
// These are only consumed if the llm analyzer is enabled in the future; they
// are harmless no-ops while llm stays out of the default analyzer set.
func buildA2AScannerEnv() []string {
	env := os.Environ()
	env = appendEnvIfMissing(env, "A2A_SCANNER_LLM_API_KEY", os.Getenv("AZURE_OPENAI_API_KEY"))
	env = appendEnvIfMissing(env, "A2A_SCANNER_LLM_BASE_URL", os.Getenv("AZURE_OPENAI_BASE_URL"))
	env = appendEnvIfMissing(env, "A2A_SCANNER_LLM_MODEL", "azure/"+os.Getenv("AZURE_OPENAI_DEPLOYMENT"))
	env = appendEnvIfMissing(env, "A2A_SCANNER_LLM_API_VERSION", os.Getenv("AZURE_OPENAI_API_VERSION"))
	env = appendEnvIfMissing(env, "A2A_SCANNER_LLM_PROVIDER", "openai-compatible")

	return env
}

// --- output parsing ---

// a2aScanResult represents the JSON result of `a2a-scanner scan-card --output`.
//
// The field names are verified against cisco-ai-a2a-scanner v1.0.0
// (a2ascanner.core.models.ScanResult.to_dict /
// a2ascanner.core.analyzers.base.SecurityFinding.to_dict): the result object
// carries a findings[] array plus a total_findings count, and — unlike
// skill-scanner and mcp-scanner — does NOT emit an is_safe flag. Safety is
// therefore derived from the finding count. Each finding exposes
// severity/threat_name/scanner_category/description/summary (there is no
// rule_id/category/remediation triple).
type a2aScanResult struct {
	Findings      []a2aFinding `json:"findings"`
	TotalFindings int          `json:"total_findings"`
}

type a2aFinding struct {
	Severity        string `json:"severity"`
	ThreatName      string `json:"threat_name"`
	ScannerCategory string `json:"scanner_category"`
	Description     string `json:"description"`
	Summary         string `json:"summary"`
}

func parseA2AOutput(raw []byte) (*ScanResult, error) {
	raw = bytes.TrimSpace(trimToA2AJSON(raw))

	if len(raw) == 0 {
		return &ScanResult{Safe: true}, nil
	}

	var result a2aScanResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("parse a2a-scanner output: %w", err)
	}

	var findings []Finding

	for _, f := range result.Findings {
		desc := f.Description
		if desc == "" {
			desc = f.Summary
		}

		findings = append(findings, Finding{
			Severity: mapScannerSeverity(f.Severity),
			Message:  fmt.Sprintf("[%s] %s: %s", f.ThreatName, f.ScannerCategory, desc),
		})
	}

	// a2a-scanner emits no is_safe flag; a card is safe when the scan produced
	// zero findings, mirroring the scanner's own "no threats detected" summary,
	// which keys on total_findings.
	safe := result.TotalFindings == 0 && len(findings) == 0

	return &ScanResult{Safe: safe, Findings: findings}, nil
}

// trimToA2AJSON strips leading non-JSON bytes by finding the first '{' or '['.
func trimToA2AJSON(raw []byte) []byte {
	if idx := bytes.IndexAny(raw, "{["); idx > 0 {
		return raw[idx:]
	}

	return raw
}
