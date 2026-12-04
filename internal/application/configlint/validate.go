package configlint

import (
	"fmt"
	"reflect"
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
	if err := checkRuleOverrideOverlap(raw.Rules, raw.Overrides); err != nil {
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

func checkRuleOverrideOverlap(rules, overrides map[string]rawRuleConfig) error {
	if len(rules) == 0 || len(overrides) == 0 {
		return nil
	}
	var overlap []string
	for ruleID := range overrides {
		if _, exists := rules[ruleID]; exists {
			overlap = append(overlap, ruleID)
		}
	}
	if len(overlap) == 0 {
		return nil
	}
	sort.Strings(overlap)
	return fmt.Errorf("rule %q cannot appear in both \"rules\" and \"overrides\"", overlap[0])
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
		if err := validateRuleParams(ruleID, rawRule.Params, defaultRule.Params); err != nil {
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

func validateRuleParams(ruleID string, rawParams map[string]any, defaultParams map[string]any) error {
	keys := make([]string, 0, len(rawParams))
	for key := range rawParams {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		rawValue := rawParams[key]
		defaultValue, ok := defaultParams[key]
		if !ok {
			return fmt.Errorf("unknown param %q for rule %q", key, ruleID)
		}
		if !paramTypeMatches(rawValue, defaultValue) {
			return fmt.Errorf("invalid type for %s.%s: got %T, want %T", ruleID, key, rawValue, defaultValue)
		}
	}
	return nil
}

// paramTypeMatches mirrors the CLI lint param type check exactly.
func paramTypeMatches(rawValue any, defaultValue any) bool {
	switch defaultValue.(type) {
	case []string:
		items, ok := rawValue.([]any)
		if !ok {
			if typed, ok := rawValue.([]string); ok {
				return len(typed) >= 0
			}
			return false
		}
		for _, item := range items {
			if _, ok := item.(string); !ok {
				return false
			}
		}
		return true
	case int:
		switch rawValue.(type) {
		case int, int64, uint64:
			return true
		default:
			return false
		}
	case bool:
		_, ok := rawValue.(bool)
		return ok
	case string:
		_, ok := rawValue.(string)
		return ok
	default:
		return reflect.TypeOf(rawValue) == reflect.TypeOf(defaultValue)
	}
}
