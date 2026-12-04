package configlint

import (
	"fmt"
	"sort"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
)

// deriveWarnings returns deterministic rule-level replacement warnings for the
// mentioned `rules:` entries in raw compared against the resolved preset
// baseline (caller Request.Preset when the file omits `preset:`, file `preset:`,
// or `strict`). `overrides:` uses safe field-level merge and emits zero
// replacement warnings. Warnings are ordered by rule_id ascending, then by
// field: enabled, level, params.<key> alphabetical. It never mutates raw or the
// base policy.
//
// Unknown rules are skipped defensively; validateRaw already rejects them with
// an error before this runs.
func deriveWarnings(raw rawConfigFile, base policy.Policy) []Warning {
	var warnings []Warning
	for _, ruleID := range mapStringKeys(raw.Rules) {
		def, ok := shippedRulePolicy(base, ruleID)
		if !ok {
			continue
		}
		warnings = append(warnings, deriveRuleWarnings(ruleID, def, raw.Rules[ruleID])...)
	}
	return warnings
}

// deriveRuleWarnings emits the four v0.320.0 replacement-hazard cases for one
// mentioned rule, already in canonical field order: enabled, level, params.
func deriveRuleWarnings(ruleID string, def policy.RulePolicy, raw rawRuleConfig) []Warning {
	var warnings []Warning

	// Case 1: default enabled is true but the override omits enabled, so the
	// replaced policy zeroes it to false and the rule goes OFF.
	if raw.Enabled == nil && def.Enabled {
		warnings = append(warnings, Warning{
			RuleID: ruleID,
			Field:  "enabled",
			Message: fmt.Sprintf(
				`%s is OFF because "enabled" is omitted.
This config replaces the whole rule policy; it does not merge with defaults.`,
				ruleID,
			),
		})
	}

	// Case 2: the default level is non-empty but the override omits it (or sets
	// it to empty), so the replaced policy zeroes it to empty.
	levelSet := raw.Level != nil && *raw.Level != ""
	if !levelSet && def.Level != "" {
		warnings = append(warnings, Warning{
			RuleID: ruleID,
			Field:  "level",
			Message: fmt.Sprintf(
				`%s has no effective level because "level" is omitted.
This config replaces the whole rule policy; it does not merge with defaults.`,
				ruleID,
			),
		})
	}

	// Cases 3 and 4 only apply when the default rule ships params.
	if len(def.Params) > 0 {
		if raw.Params == nil {
			// Case 3: the whole params map is omitted, so the replaced policy
			// drops every default param.
			warnings = append(warnings, Warning{
				RuleID: ruleID,
				Field:  "params",
				Message: fmt.Sprintf(
					`%s removes default params because "params" is omitted.
This config replaces the whole rule policy; it does not merge with defaults.`,
					ruleID,
				),
			})
		} else {
			// Case 4: a present-but-incomplete params map drops each omitted
			// default param, reported one per key in alphabetical order.
			for _, key := range mapStringKeys(def.Params) {
				if _, present := raw.Params[key]; present {
					continue
				}
				warnings = append(warnings, Warning{
					RuleID: ruleID,
					Field:  "params." + key,
					Message: fmt.Sprintf(
						`%s removes default "params.%s" because that key is omitted.
This config replaces the whole rule policy; it does not merge with defaults.`,
						ruleID, key,
					),
				})
			}
		}
	}

	return warnings
}

// mapStringKeys returns the keys of a string-keyed map in sorted order so all
// warning output is deterministic regardless of map iteration order.
func mapStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
