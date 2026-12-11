// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

//nolint:wrapcheck
package pull

import (
	"errors"
	"fmt"

	corev1 "github.com/agntcy/dir/api/core/v1"
	securityv1 "github.com/agntcy/dir/api/security/v1"
	signv1 "github.com/agntcy/dir/api/sign/v1"
	storev1 "github.com/agntcy/dir/api/store/v1"
	"github.com/agntcy/dir/cli/cmd/search"
	"github.com/agntcy/dir/cli/presenter"
	ctxUtils "github.com/agntcy/dir/cli/util/context"
	"github.com/agntcy/dir/cli/util/reference"
	"github.com/agntcy/dir/client"
	"github.com/spf13/cobra"
)

var Command = &cobra.Command{
	Use:   "pull <cid-or-name[:version][@digest]>",
	Short: "Pull record from Directory server",
	Long: `This command pulls the record from Directory API. The data can be validated against its hash, as
the returned object is content-addressable.

You can pull by CID or by name. The command auto-detects whether the argument is a CID or a name:
- If it's a valid CID (e.g., bafyrei...), it pulls directly by CID
- Otherwise, it resolves the name to a CID and pulls it

When pulling by name without a version, the highest semantic version is used. A
release beats a prerelease; versions that semver cannot order fall back to the
most recently created record.

For hash-verified pulls, append @digest to verify the resolved record matches the expected CID:
- name@digest  - verify latest version matches the digest
- name:version@digest - verify specific version matches the digest

Usage examples:

1. Pull by CID:

	dirctl pull bafyreib...

2. Pull by name (highest version):

	dirctl pull cisco.com/marketing-agent
	dirctl pull https://cisco.com/marketing-agent

3. Pull by name with specific version:

	dirctl pull cisco.com/marketing-agent:v1.0.0
	dirctl pull https://cisco.com/marketing-agent:v2.1.0

4. Pull with hash verification:

	dirctl pull cisco.com/marketing-agent@bafyreib...
	dirctl pull cisco.com/marketing-agent:v1.0.0@bafyreib...

5. Pull with public key:

	dirctl pull <cid-or-name> --public-key

6. Pull with signature:

	dirctl pull <cid-or-name> --signature

7. Pull with security scan report:

	dirctl pull <cid-or-name> --scan-report

8. Output formats:

	# Get record as JSON
	dirctl pull <cid-or-name> --output json
	
	# Get record with public key as JSON
	dirctl pull <cid-or-name> --public-key --output json
	
	# Get raw record data for piping
	dirctl pull <cid-or-name> --output raw > record.json
`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var input string
		if len(args) > 0 {
			input = args[0]
		}

		hasFilters := len(search.BuildQueries(&opts.Filters)) > 0
		if err := validatePullInvocation(input != "", opts.OutputFile, opts.OutputDir, hasFilters); err != nil {
			return err
		}

		c, ok := ctxUtils.GetClientFromContext(cmd.Context())
		if !ok {
			return errors.New("failed to get client from context")
		}

		if opts.OutputDir != "" {
			return runBatchPull(cmd, c)
		}

		return runCommand(cmd, c, input)
	},
}

//nolint:cyclop,gocognit
func runCommand(cmd *cobra.Command, c *client.Client, input string) error {
	// Resolve the input to a CID
	recordCID, err := reference.ResolveToCID(cmd.Context(), c, input)
	if err != nil {
		return err
	}

	// Fetch record from store
	record, err := c.Pull(cmd.Context(), &corev1.RecordRef{
		Cid: recordCID,
	})
	if err != nil {
		return fmt.Errorf("failed to pull data: %w", err)
	}

	if !opts.PublicKey && !opts.Signature && !opts.ScanReport {
		// Handle different output formats
		return outputSingle(cmd, "Record data", record.GetData())
	}

	publicKeys := make([]*signv1.PublicKey, 0)

	if opts.PublicKey {
		publicKeyType := corev1.PublicKeyReferrerType

		responses, err := c.PullReferrer(cmd.Context(), &storev1.PullReferrerRequest{
			RecordRef: &corev1.RecordRef{
				Cid: recordCID,
			},
			ReferrerType: &publicKeyType,
		})
		if err != nil {
			return fmt.Errorf("failed to pull public key: %w", err)
		}

		for _, response := range responses {
			publicKey := &signv1.PublicKey{}
			if err := publicKey.UnmarshalReferrer(response.GetReferrer()); err != nil {
				return fmt.Errorf("failed to decode public key from referrer: %w", err)
			}

			if publicKey.GetKey() != "" {
				publicKeys = append(publicKeys, publicKey)
			}
		}
	}

	signatures := make([]*signv1.Signature, 0)

	if opts.Signature {
		signatureType := corev1.SignatureReferrerType

		responses, err := c.PullReferrer(cmd.Context(), &storev1.PullReferrerRequest{
			RecordRef: &corev1.RecordRef{
				Cid: recordCID,
			},
			ReferrerType: &signatureType,
		})
		if err != nil {
			return fmt.Errorf("failed to pull signature: %w", err)
		}

		for _, response := range responses {
			signature := &signv1.Signature{}
			if err := signature.UnmarshalReferrer(response.GetReferrer()); err != nil {
				return fmt.Errorf("failed to decode signature from referrer: %w", err)
			}

			if signature.GetSignature() != "" {
				signatures = append(signatures, signature)
			}
		}
	}

	scanReports := make([]*securityv1.ScanReport, 0)

	if opts.ScanReport {
		scanReportType := corev1.ScanReportReferrerType

		responses, err := c.PullReferrer(cmd.Context(), &storev1.PullReferrerRequest{
			RecordRef: &corev1.RecordRef{
				Cid: recordCID,
			},
			ReferrerType: &scanReportType,
		})
		if err != nil {
			return fmt.Errorf("failed to pull scan results: %w", err)
		}

		for _, response := range responses {
			report := &securityv1.ScanReport{}
			if err := report.UnmarshalReferrer(response.GetReferrer()); err != nil {
				return fmt.Errorf("failed to decode scan report from referrer: %w", err)
			}

			scanReports = append(scanReports, report)
		}
	}

	// Create structured data object
	structuredData := map[string]any{
		"record": map[string]any{
			"data": record.GetData(),
		},
	}

	// Add public keys if any
	if len(publicKeys) > 0 {
		publicKeyData := make([]map[string]any, len(publicKeys))
		for i, pk := range publicKeys {
			publicKeyData[i] = map[string]any{
				"key": pk.GetKey(),
			}
		}

		structuredData["publicKeys"] = publicKeyData
	}

	// Add signatures if any
	if len(signatures) > 0 {
		signatureData := make([]map[string]any, len(signatures))
		for i, sig := range signatures {
			signatureData[i] = map[string]any{
				"signature": sig.GetSignature(),
			}
		}

		structuredData["signatures"] = signatureData
	}

	// Add scan reports if any
	if len(scanReports) > 0 {
		scanData := make([]map[string]any, len(scanReports))
		for i, r := range scanReports {
			findings := make([]map[string]any, len(r.GetFindings()))
			for j, f := range r.GetFindings() {
				findings[j] = map[string]any{
					"rule_id":     f.GetRuleId(),
					"severity":    f.GetSeverity().String(),
					"message":     f.GetMessage(),
					"location":    f.GetLocation(),
					"category":    f.GetCategory(),
					"remediation": f.GetRemediation(),
				}
			}

			entries := make([]map[string]any, len(r.GetEntries()))
			for j, entry := range r.GetEntries() {
				entries[j] = map[string]any{
					"identifier":    entry.GetIdentifier(),
					"version":       entry.GetVersion(),
					"is_safe":       entry.GetIsSafe(),
					"max_severity":  entry.GetMaxSeverity().String(),
					"status":        entry.GetStatus().String(),
					"finding_count": entry.GetFindingCount(),
				}
			}

			scanData[i] = map[string]any{
				"scanner_type":    r.GetScannerType().String(),
				"scanner_version": r.GetScannerVersion(),
				"scanned_at":      r.GetScannedAt(),
				"is_safe":         r.GetIsSafe(),
				"max_severity":    r.GetMaxSeverity().String(),
				"findings":        findings,
				"analyzers":       r.GetAnalyzers(),
				"annotations":     r.GetAnnotations(),
				"entries":         entries,
			}
		}

		structuredData["scanReports"] = scanData
	}

	// Output the structured data
	return outputSingle(cmd, "Record data", structuredData)
}

// outputSingle writes a single record's value to --output-file (as JSON) when
// set, otherwise to stdout in the selected --output format.
func outputSingle(cmd *cobra.Command, message string, value any) error {
	if opts.OutputFile != "" {
		if err := presenter.WriteMessageToFile(opts.OutputFile, value); err != nil {
			return fmt.Errorf("failed to write %s: %w", opts.OutputFile, err)
		}

		presenter.PrintSmartf(cmd, "Pulled to: %s\n", opts.OutputFile)

		return nil
	}

	return presenter.PrintMessage(cmd, "record", message, value)
}
