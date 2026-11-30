// Copyright AGNTCY Contributors (https://github.com/agntcy)
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"fmt"
	"strconv"
	"strings"

	searchv1 "github.com/agntcy/dir/api/search/v1"
	"github.com/agntcy/dir/server/types"
	"github.com/agntcy/dir/utils/logging"
)

var logger = logging.Logger("database/utils")

// choose returns with when negate is false and without when negate is true.
// Lets each QueryToFilters case pick include-vs-exclude in one line without
// adding a branch to a switch already carrying gocognit/cyclop/gocyclo nolints.
func choose[T any](negate bool, with, without func(...T) types.FilterOption) func(...T) types.FilterOption {
	if negate {
		return without
	}

	return with
}

// ParseComparisonOperator parses a value that may have an operator prefix (>=, >, <=, <, =).
// Returns the operator and the actual value. If no operator prefix, returns empty operator.
func ParseComparisonOperator(value string) (string, string) {
	// Check for two-character operators first
	if op, found := strings.CutPrefix(value, ">="); found {
		return ">=", op
	}

	if op, found := strings.CutPrefix(value, "<="); found {
		return "<=", op
	}

	if op, found := strings.CutPrefix(value, ">"); found {
		return ">", op
	}

	if op, found := strings.CutPrefix(value, "<"); found {
		return "<", op
	}

	if op, found := strings.CutPrefix(value, "="); found {
		return "=", op
	}

	// No operator prefix
	return "", value
}

// BuildComparisonConditions builds SQL conditions for values with comparison operators.
// Only values with operator prefixes (>=, >, <=, <, =) are processed as comparisons (AND logic).
// Values without operators are processed as wildcards (OR logic).
// If both are present, they are combined with OR.
func BuildComparisonConditions(column string, values []string) (string, []any) {
	if len(values) == 0 {
		return "", nil
	}

	var comparisonConditions []string

	var comparisonArgs []any

	var wildcardValues []string

	// Separate comparison operators from regular values.
	for _, value := range values {
		op, actualValue := ParseComparisonOperator(value)
		if op != "" {
			comparisonConditions = append(comparisonConditions, fmt.Sprintf("%s %s ?", column, op))
			comparisonArgs = append(comparisonArgs, actualValue)
		} else {
			wildcardValues = append(wildcardValues, value)
		}
	}

	var allConditions []string

	var allArgs []any

	// Comparison conditions are AND'd together (e.g., >= 1.0 AND < 2.0).
	if len(comparisonConditions) > 0 {
		allConditions = append(allConditions, "("+strings.Join(comparisonConditions, " AND ")+")")
		allArgs = append(allArgs, comparisonArgs...)
	}

	// Wildcard conditions are OR'd together
	if len(wildcardValues) > 0 {
		wildcardCondition, wildcardArgs := BuildWildcardCondition(column, wildcardValues)
		if wildcardCondition != "" {
			allConditions = append(allConditions, "("+wildcardCondition+")")
			allArgs = append(allArgs, wildcardArgs...)
		}
	}

	if len(allConditions) == 0 {
		return "", nil
	}

	// If we have both comparison and wildcard, OR them together
	return strings.Join(allConditions, " OR "), allArgs
}

// QueryToFilters translates search queries into database filter options.
//
// One self-contained case per query type reads better than the indirection
// needed to satisfy the complexity linters, hence the suppressions.
func QueryToFilters(queries []*searchv1.RecordQuery) ([]types.FilterOption, error) { //nolint:gocognit,cyclop,gocyclo,maintidx
	var options []types.FilterOption

	for _, query := range queries {
		switch query.GetType() {
		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_UNSPECIFIED:
			logger.Warn("Unspecified query type, skipping", "query", query)

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_NAME:
			options = append(options, choose(query.GetNegate(), types.WithNames, types.WithoutNames)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_VERSION:
			options = append(options, choose(query.GetNegate(), types.WithVersions, types.WithoutVersions)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SKILL_ID:
			u64, err := strconv.ParseUint(query.GetValue(), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("failed to parse skill ID %q: %w", query.GetValue(), err)
			}

			options = append(options, choose(query.GetNegate(), types.WithSkillIDs, types.WithoutSkillIDs)(u64))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SKILL_NAME:
			options = append(options, choose(query.GetNegate(), types.WithSkillNames, types.WithoutSkillNames)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_LOCATOR:
			l := strings.SplitN(query.GetValue(), ":", 2) //nolint:mnd

			locatorTypesFn := choose(query.GetNegate(), types.WithLocatorTypes, types.WithoutLocatorTypes)
			locatorURLsFn := choose(query.GetNegate(), types.WithLocatorURLs, types.WithoutLocatorURLs)

			// If the type starts with a wildcard, treat it as a URL pattern
			// Example: "*marketing-strategy"
			if len(l) == 1 && strings.HasPrefix(l[0], "*") {
				options = append(options, locatorURLsFn(l[0]))

				break
			}

			if len(l) == 1 && strings.TrimSpace(l[0]) != "" {
				options = append(options, locatorTypesFn(l[0]))

				break
			}

			// If the prefix is //, check if the part before : is a wildcard
			// If it's a wildcard (like "*"), treat the whole thing as a URL pattern
			// If it's not a wildcard (like "docker-image"), treat as type:url format
			// Example: "*://ghcr.io/agntcy/marketing-strategy" -> pure URL pattern
			if len(l) == 2 && strings.HasPrefix(l[1], "//") && strings.HasPrefix(l[0], "*") {
				options = append(options, locatorURLsFn(query.GetValue()))

				break
			}

			if len(l) == 2 { //nolint:mnd
				if strings.TrimSpace(l[0]) != "" {
					options = append(options, locatorTypesFn(l[0]))
				}

				if strings.TrimSpace(l[1]) != "" {
					options = append(options, locatorURLsFn(l[1]))
				}
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_MODULE_NAME:
			if strings.TrimSpace(query.GetValue()) != "" {
				options = append(options, choose(query.GetNegate(), types.WithModuleNames, types.WithoutModuleNames)(query.GetValue()))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_DOMAIN_ID:
			u64, err := strconv.ParseUint(query.GetValue(), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("failed to parse domain ID %q: %w", query.GetValue(), err)
			}

			options = append(options, choose(query.GetNegate(), types.WithDomainIDs, types.WithoutDomainIDs)(u64))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_DOMAIN_NAME:
			options = append(options, choose(query.GetNegate(), types.WithDomainNames, types.WithoutDomainNames)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_CREATED_AT:
			options = append(options, choose(query.GetNegate(), types.WithCreatedAts, types.WithoutCreatedAts)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_AUTHOR:
			options = append(options, choose(query.GetNegate(), types.WithAuthors, types.WithoutAuthors)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SCHEMA_VERSION:
			options = append(options, choose(query.GetNegate(), types.WithSchemaVersions, types.WithoutSchemaVersions)(query.GetValue()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_MODULE_ID:
			u64, err := strconv.ParseUint(query.GetValue(), 10, 64)
			if err != nil {
				return nil, fmt.Errorf("failed to parse module ID %q: %w", query.GetValue(), err)
			}

			options = append(options, choose(query.GetNegate(), types.WithModuleIDs, types.WithoutModuleIDs)(u64))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_ARTIFACT_DIGEST:
			// Digest is an exact content address. Wildcards are not applied;
			// the value is matched with equality against modules.artifact_digest.
			if digest := strings.TrimSpace(query.GetValue()); digest != "" {
				options = append(options, choose(query.GetNegate(), types.WithArtifactDigests, types.WithoutArtifactDigests)(digest))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_VERIFIED:
			options = append(options, types.WithVerified(strings.EqualFold(query.GetValue(), "true") != query.GetNegate()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_TRUSTED:
			options = append(options, types.WithTrusted(strings.EqualFold(query.GetValue(), "true") != query.GetNegate()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_ANNOTATION:
			// Each query becomes one key/value pair matched on a single annotation,
			// so repeated queries don't cross-match one query's key with another's value.
			// No colon, or an empty value, matches any value for the key.
			key, value, hasValue := strings.Cut(query.GetValue(), ":")
			if hasValue && key == "" {
				logger.Warn("Annotation query has empty key, skipping", "value", query.GetValue())

				break
			}

			patternsFn := choose(query.GetNegate(), types.WithAnnotationPatterns, types.WithoutAnnotationPatterns)
			options = append(options, patternsFn(types.Annotation{Key: key, Value: value}))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SCAN_SEVERITY:
			if query.GetValue() != "" {
				options = append(options, choose(query.GetNegate(), types.WithScanSeverities, types.WithoutScanSeverities)(strings.ToUpper(query.GetValue())))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SCAN_STATUS:
			// Stored lowercase-hyphen; matching is case-insensitive anyway, so
			// this only normalises what reaches a log line.
			if strings.TrimSpace(query.GetValue()) != "" {
				options = append(options, choose(query.GetNegate(), types.WithScanStatuses, types.WithoutScanStatuses)(strings.ToLower(query.GetValue())))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SCAN_FAILURE_REASON:
			if strings.TrimSpace(query.GetValue()) != "" {
				options = append(options, choose(query.GetNegate(), types.WithScanFailureReasons, types.WithoutScanFailureReasons)(strings.ToLower(query.GetValue())))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_SCAN_SAFE:
			options = append(options, types.WithScanSafe(strings.EqualFold(query.GetValue(), "true") != query.GetNegate()))

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_IDENTITY, searchv1.RecordQueryType_RECORD_QUERY_TYPE_OWNER:
			if query.GetNegate() {
				return nil, fmt.Errorf("%s does not support negation", query.GetType())
			}

			if strings.TrimSpace(query.GetValue()) != "" {
				withSubjects := types.WithIdentities
				if query.GetType() == searchv1.RecordQueryType_RECORD_QUERY_TYPE_OWNER {
					withSubjects = types.WithOwners
				}

				options = append(options, withSubjects(query.GetValue()))
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_IDENTITY_VERIFIED, searchv1.RecordQueryType_RECORD_QUERY_TYPE_OWNER_VERIFIED:
			if query.GetNegate() || !strings.EqualFold(query.GetValue(), "true") {
				return nil, fmt.Errorf("%s only supports the value \"true\"", query.GetType())
			}

			if query.GetType() == searchv1.RecordQueryType_RECORD_QUERY_TYPE_IDENTITY_VERIFIED {
				options = append(options, types.WithIdentityVerified())
			} else {
				options = append(options, types.WithOwnerVerified())
			}

		case searchv1.RecordQueryType_RECORD_QUERY_TYPE_DESCRIPTION:
			if strings.TrimSpace(query.GetValue()) != "" {
				options = append(options, choose(query.GetNegate(), types.WithDescriptions, types.WithoutDescriptions)(query.GetValue()))
			}

		default:
			logger.Warn("Unknown query type", "type", query.GetType())
		}
	}

	return options, nil
}
