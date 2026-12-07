package configlint

import (
	"fmt"
	"sort"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
)

// validateRaw mirrors the semantic validation performed by the CLI `config lint`
// command and by internal/application/configstatus: it rejects invalid presets,
// conflicting caller vs file presets, rule IDs duplicated across `rules` and
// `overrides`, unknown rules, invalid levels, unknown params, and param type
// mismatches so lint never silently accepts a malformed config. Known rules come
// from the Rule Catalog, which may include default-disabled shipped rules absent
// from Default Policy. Rule IDs are visited in sorted order for deterministic
// error reporting.
func validateRaw(raw rawConfigFile, requestedPreset policy.Preset) (policy.Preset, error) {
	filePreset, err := policy.ParsePreset(raw.Preset)
	if err != nil {
		return "", err
	}
	if requestedPreset != "" && filePreset != "" && requestedPreset != filePreset {
		return "", fmt.Errorf("%w: requested preset %q conflicts with config file preset %q", policy.ErrPresetConflict, requestedPreset, filePreset)
	}
	if err := policy.CheckRuleOverrideOverlap(raw.Rules, raw.Overrides); err != nil {
		return "", err
	}

	defaults := policy.Default()
	if err := validateRuleMap(defaults, raw.Rules, true); err != nil {
		return "", err
	}
	if err := validateRuleMap(defaults, raw.Overrides, false); err != nil {
		return "", err
	}

	effectivePreset := requestedPreset
	if effectivePreset == "" {
		effectivePreset = filePreset
	}
	return effectivePreset, nil
}

func validateRuleMap(defaults policy.Policy, entries map[string]rawRuleConfig, allowEmptyLevel bool) error {
	ruleIDs := make([]string, 0, len(entries))
	for ruleID := range entries {
		ruleIDs = append(ruleIDs, ruleID)
	}
	sort.Strings(ruleIDs)

	for _, ruleID := range ruleIDs {
		rawRule := entries[ruleID]
		defaultRule, ok := shippedRulePolicy(defaults, ruleID)
		if !ok {
			return fmt.Errorf("unknown rule %q", ruleID)
		}
		if rawRule.Level != nil && (!allowEmptyLevel || *rawRule.Level != "") {
			level := *rawRule.Level
			if level != string(rule.LevelBlocker) && level != string(rule.LevelWarning) && level != string(rule.LevelNotice) {
				return fmt.Errorf("invalid level %q for rule %q", level, ruleID)
			}
		}
		if err := policy.ValidateRuleParams(ruleID, rawRule.Params, defaultRule.Params); err != nil {
			return err
		}
	}
	return nil
}

func shippedRulePolicy(defaults policy.Policy, ruleID string) (policy.RulePolicy, bool) {
	if ruleCfg, ok := defaults.Rules[ruleID]; ok {
		return ruleCfg, true
	}
	entry, ok := catalog.Lookup(ruleID)
	if !ok {
		return policy.RulePolicy{}, false
	}
	return policy.RulePolicy{
		Enabled: entry.DefaultEnabled,
		Level:   entry.DefaultLevel,
		Params:  entry.DefaultParams,
	}, true
}
