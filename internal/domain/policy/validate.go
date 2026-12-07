package policy

import (
	"fmt"
	"reflect"
	"sort"
)

// CheckRuleOverrideOverlap rejects rule IDs present in both `rules` and
// `overrides`. It accepts either config shape so lint, status, and the loader
// share one error path.
func CheckRuleOverrideOverlap[R, O any](rules map[string]R, overrides map[string]O) error {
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

// ValidateRuleParams checks raw config params against a rule's default params.
func ValidateRuleParams(ruleID string, rawParams, defaultParams map[string]any) error {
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
		if !ParamTypeMatches(rawValue, defaultValue) {
			return fmt.Errorf("invalid type for %s.%s: got %T, want %T", ruleID, key, rawValue, defaultValue)
		}
	}
	return nil
}

// ParamTypeMatches accepts YAML scalar/sequence drift for a shipped param type.
func ParamTypeMatches(rawValue any, defaultValue any) bool {
	switch defaultValue.(type) {
	case []string:
		items, ok := rawValue.([]any)
		if !ok {
			_, ok := rawValue.([]string)
			return ok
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

// CloneParams returns a copy whose nested slices cannot alias the source.
func CloneParams(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for key, value := range in {
		switch typed := value.(type) {
		case []string:
			out[key] = append([]string(nil), typed...)
		case []any:
			out[key] = append([]any(nil), typed...)
		default:
			out[key] = value
		}
	}
	return out
}
