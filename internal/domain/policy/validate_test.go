package policy

import (
	"reflect"
	"testing"
)

// rawRuleConfig is a second config shape proving the helper is shape-agnostic.
type rawRuleConfig struct{}

func TestCheckRuleOverrideOverlap(t *testing.T) {
	t.Parallel()
	rules := map[string]RulePolicy{"a": {}}
	overrides := map[string]rawRuleConfig{"a": {}, "b": {}}
	err := CheckRuleOverrideOverlap(rules, overrides)
	if err == nil || err.Error() != `rule "a" cannot appear in both "rules" and "overrides"` {
		t.Fatalf("unexpected overlap result: %v", err)
	}
	if err := CheckRuleOverrideOverlap(rules, map[string]rawRuleConfig{"b": {}}); err != nil {
		t.Fatalf("disjoint entries must pass: %v", err)
	}
	if err := CheckRuleOverrideOverlap(rules, map[string]rawRuleConfig{}); err != nil {
		t.Fatalf("empty overrides must pass: %v", err)
	}
}

func TestValidateRuleParams(t *testing.T) {
	t.Parallel()
	defaults := map[string]any{
		"features": []string{"a"},
		"count":    1,
		"enabled":  true,
		"name":     "x",
	}
	cases := []struct {
		name    string
		params  map[string]any
		wantErr string
	}{
		{"matching", map[string]any{"features": []any{"a", "b"}, "count": int64(2), "enabled": false, "name": "y"}, ""},
		{"typed-strings", map[string]any{"features": []string{"a"}}, ""},
		{"unknown", map[string]any{"nope": 1}, `unknown param "nope" for rule "r"`},
		{"wrong-type", map[string]any{"count": "1"}, "invalid type for r.count: got string, want int"},
		{"mixed-sequence", map[string]any{"features": []any{"a", 1}}, "invalid type for r.features: got []interface {}, want []string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateRuleParams("r", tc.params, defaults)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("got %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestParamTypeMatches(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		raw, def any
		want     bool
	}{
		{"string-sequence", []string{}, []string{"x"}, true},
		{"any-sequence", []any{"x"}, []string{"x"}, true},
		{"mixed-sequence", []any{"x", 1}, []string{"x"}, false},
		{"scalar-for-sequence", "x", []string{"x"}, false},
		{"wide-int", int64(1), 1, true},
		{"float-for-int", 1.5, 1, false},
		{"bool", true, true, true},
		{"string", "x", "y", true},
		{"nil-scalar", nil, nil, true},
		{"nil-for-sequence", nil, []string{}, false},
	}
	for _, tc := range cases {
		if got := ParamTypeMatches(tc.raw, tc.def); got != tc.want {
			t.Errorf("%s: ParamTypeMatches(%#v, %#v) = %v, want %v", tc.name, tc.raw, tc.def, got, tc.want)
		}
	}
}

func TestCloneParams(t *testing.T) {
	t.Parallel()
	if got := CloneParams(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil clone must be an empty non-nil map, got %#v", got)
	}
	src := map[string]any{"list": []string{"a"}, "any": []any{"b"}, "scalar": 1}
	out := CloneParams(src)
	out["list"].([]string)[0] = "mutated"
	out["any"].([]any)[0] = "mutated"
	if !reflect.DeepEqual(src["list"], []string{"a"}) || !reflect.DeepEqual(src["any"], []any{"b"}) {
		t.Fatalf("clone aliases source slices: %#v", src)
	}
}
