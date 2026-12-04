// Package viperconfig verifies YAML-backed policy loading behavior.
package viperconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestLoaderUsesBuiltInDefaultsWhenConfigPathIsEmpty(t *testing.T) {
	cfg, err := LoadPolicy("")
	if err != nil {
		t.Fatalf("expected no error loading defaults, got %v", err)
	}

	ruleCfg, ok := cfg.Rules["dml.where.require"]
	if !ok {
		t.Fatalf("expected default rule dml.where.require to exist")
	}
	if !ruleCfg.Enabled {
		t.Fatalf("expected dml.where.require to be enabled by default")
	}
	if ruleCfg.Level != rule.LevelBlocker {
		t.Fatalf("expected dml.where.require level %q, got %q", rule.LevelBlocker, ruleCfg.Level)
	}

	param, ok := ruleCfg.Params["required"].(bool)
	if !ok || !param {
		t.Fatalf("expected dml.where.require.required default param to be true, got %#v", ruleCfg.Params["required"])
	}
}

func TestLoaderAppliesYAMLOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "deltascope.yaml")
	content := []byte(`
rules:
  dml.where.require:
    enabled: false
    level: notice
    params:
      required: false
  ddl.table.name.max_length:
    enabled: true
    level: warning
    params:
      limit: 48
`)
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := LoadPolicy(path)
	if err != nil {
		t.Fatalf("expected no error loading config, got %v", err)
	}

	whereRule := cfg.Rules["dml.where.require"]
	if whereRule.Enabled {
		t.Fatalf("expected dml.where.require to be disabled by override")
	}
	if whereRule.Level != rule.LevelNotice {
		t.Fatalf("expected overridden level %q, got %q", rule.LevelNotice, whereRule.Level)
	}
	required, ok := whereRule.Params["required"].(bool)
	if !ok || required {
		t.Fatalf("expected overridden required=false, got %#v", whereRule.Params["required"])
	}

	nameRule := cfg.Rules["ddl.table.name.max_length"]
	if nameRule.Level != rule.LevelWarning {
		t.Fatalf("expected overridden level %q, got %q", rule.LevelWarning, nameRule.Level)
	}
	limit, ok := nameRule.Params["limit"].(int)
	if !ok || limit != 48 {
		t.Fatalf("expected limit=48, got %#v", nameRule.Params["limit"])
	}
}

func writeTestConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "deltascope.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadPolicyWithPresetWithoutFile(t *testing.T) {
	t.Parallel()

	cfg, err := LoadPolicyWithPreset("", "safety")
	if err != nil {
		t.Fatalf("LoadPolicyWithPreset safety: %v", err)
	}
	if cfg.Rules["ddl.table.comment.require"].Enabled {
		t.Fatal("expected ddl.table.comment.require disabled in safety preset")
	}
	if !cfg.Rules["dml.where.require"].Enabled {
		t.Fatal("expected dml.where.require enabled in safety preset")
	}

	_, err = LoadPolicyWithPreset("", "bogus")
	if !errors.Is(err, policy.ErrInvalidPreset) {
		t.Fatalf("expected ErrInvalidPreset, got %v", err)
	}
}

func TestLoadPolicyWithPresetPrecedenceAndConflict(t *testing.T) {
	t.Parallel()

	safetyFile := writeTestConfig(t, "preset: safety\n")
	noPresetFile := writeTestConfig(t, "overrides:\n  dml.where.require:\n    level: warning\n")

	t.Run("matching caller and file preset succeeds", func(t *testing.T) {
		cfg, err := LoadPolicyWithPreset(safetyFile, "SAFETY")
		if err != nil {
			t.Fatalf("expected matching preset to succeed, got %v", err)
		}
		if cfg.Rules["ddl.table.comment.require"].Enabled {
			t.Fatal("expected safety preset baseline")
		}
	})

	t.Run("conflicting caller and file preset fails with ErrPresetConflict", func(t *testing.T) {
		_, err := LoadPolicyWithPreset(safetyFile, "standard")
		if !errors.Is(err, policy.ErrPresetConflict) {
			t.Fatalf("expected ErrPresetConflict, got %v", err)
		}
		want := `requested preset "standard" conflicts with config file preset "safety"`
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	})

	t.Run("caller preset applies when file omits preset", func(t *testing.T) {
		cfg, err := LoadPolicyWithPreset(noPresetFile, "safety")
		if err != nil {
			t.Fatalf("expected caller preset to apply, got %v", err)
		}
		if cfg.Rules["ddl.table.comment.require"].Enabled {
			t.Fatal("expected safety preset to disable comment rule")
		}
		if !cfg.Rules["dml.where.require"].Enabled || cfg.Rules["dml.where.require"].Level != rule.LevelWarning {
			t.Fatalf("expected override applied onto safety preset, got %+v", cfg.Rules["dml.where.require"])
		}
	})

	t.Run("invalid file preset fails with ErrInvalidPreset", func(t *testing.T) {
		badFile := writeTestConfig(t, "preset: nonexistent\n")
		_, err := LoadPolicyWithPreset(badFile, "")
		if !errors.Is(err, policy.ErrInvalidPreset) {
			t.Fatalf("expected ErrInvalidPreset, got %v", err)
		}
	})
}

func TestLoadPolicyWithPresetIncrementalOverrides(t *testing.T) {
	t.Parallel()

	path := writeTestConfig(t, `
preset: safety
overrides:
  dml.where.require:
    level: warning
  ddl.table.drop.forbid:
    enabled: false
  ddl.table.comment.require:
    enabled: true
  ddl.table.name.pattern.require:
    enabled: true
    params:
      pattern: "^[a-z_]+$"
  dml.impact.rows.max_count:
    enabled: true
`)

	cfg, err := LoadPolicy(path)
	if err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}

	// Level-only override preserves enabled=true and params={required: true}.
	where := cfg.Rules["dml.where.require"]
	if !where.Enabled || where.Level != rule.LevelWarning || where.Params["required"] != true {
		t.Fatalf("unexpected dml.where.require after level-only override: %+v", where)
	}

	// Explicit enabled=false preserves level and params.
	drop := cfg.Rules["ddl.table.drop.forbid"]
	if drop.Enabled || drop.Level != rule.LevelBlocker || drop.Params["forbid"] != true {
		t.Fatalf("unexpected ddl.table.drop.forbid after enabled=false override: %+v", drop)
	}

	// Re-enabling a preset-disabled rule preserves its default level and params.
	comment := cfg.Rules["ddl.table.comment.require"]
	if !comment.Enabled || comment.Level != rule.LevelWarning || comment.Params["required"] != true {
		t.Fatalf("unexpected ddl.table.comment.require after enabled=true override: %+v", comment)
	}

	// Partial params override merges individual keys onto base params.
	pattern := cfg.Rules["ddl.table.name.pattern.require"]
	if !pattern.Enabled || pattern.Level != rule.LevelBlocker {
		t.Fatalf("unexpected pattern rule flags: %+v", pattern)
	}
	if pattern.Params["required"] != true || pattern.Params["pattern"] != "^[a-z_]+$" {
		t.Fatalf("expected partial params merge preserving required=true, got %#v", pattern.Params)
	}

	// Catalog-only default-disabled rule inherits catalog defaults when overridden.
	impact := cfg.Rules["dml.impact.rows.max_count"]
	if !impact.Enabled || impact.Level != rule.LevelWarning || impact.Params["value"] != 1000 {
		t.Fatalf("unexpected catalog-only impact rule after override: %+v", impact)
	}
}

func TestLoadPolicyPreservesLegacyRulesWholeReplacement(t *testing.T) {
	t.Parallel()

	path := writeTestConfig(t, `
preset: safety
rules:
  dml.where.require:
    level: warning
`)
	cfg, err := LoadPolicy(path)
	if err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	where := cfg.Rules["dml.where.require"]
	if where.Enabled {
		t.Fatal("legacy rules: partial block must keep whole-rule replacement (enabled=false)")
	}
	if where.Level != rule.LevelWarning {
		t.Fatalf("expected level warning, got %q", where.Level)
	}
	if len(where.Params) != 0 {
		t.Fatalf("legacy rules: partial block must zero omitted params, got %#v", where.Params)
	}
}

func TestLoadPolicyRejectsUnknownKeysAndRuleOverrideOverlap(t *testing.T) {
	t.Parallel()

	t.Run("unknown top-level key", func(t *testing.T) {
		path := writeTestConfig(t, "presets: safety\n")
		if _, err := LoadPolicy(path); err == nil {
			t.Fatal("expected error for unknown top-level YAML key")
		}
	})

	t.Run("unknown key inside override block", func(t *testing.T) {
		path := writeTestConfig(t, `
overrides:
  dml.where.require:
    severity: warning
`)
		if _, err := LoadPolicy(path); err == nil {
			t.Fatal("expected error for unknown key inside override block")
		}
	})

	t.Run("rule in both rules and overrides", func(t *testing.T) {
		path := writeTestConfig(t, `
rules:
  dml.where.require:
    enabled: true
    level: blocker
    params:
      required: true
overrides:
  dml.where.require:
    level: warning
`)
		_, err := LoadPolicy(path)
		if err == nil {
			t.Fatal("expected error for overlapping rules and overrides")
		}
		want := `rule "dml.where.require" cannot appear in both "rules" and "overrides"`
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	})

	t.Run("empty map in rules overlapping overrides is rejected", func(t *testing.T) {
		path := writeTestConfig(t, `
rules:
  dml.where.require: {}
overrides:
  dml.where.require:
    level: warning
`)
		_, err := LoadPolicy(path)
		if err == nil {
			t.Fatal("expected error when empty rules entry overlaps overrides")
		}
		want := `rule "dml.where.require" cannot appear in both "rules" and "overrides"`
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	})

	t.Run("unknown empty top-level map presets: {} is rejected", func(t *testing.T) {
		path := writeTestConfig(t, "presets: {}\n")
		if _, err := LoadPolicy(path); err == nil {
			t.Fatal("expected error for unknown empty map presets: {}")
		}
	})

	t.Run("severity: null inside rules and overrides is rejected", func(t *testing.T) {
		for name, body := range map[string]string{
			"rules":     "rules:\n  dml.where.require:\n    severity: null\n",
			"overrides": "overrides:\n  dml.where.require:\n    severity: null\n",
		} {
			t.Run(name, func(t *testing.T) {
				path := writeTestConfig(t, body)
				if _, err := LoadPolicy(path); err == nil {
					t.Fatalf("expected error for severity: null inside %s", name)
				}
			})
		}
	})

	t.Run("uppercase keys are rejected without case-folding", func(t *testing.T) {
		cases := map[string]string{
			"top-level PRESET":        "PRESET: safety\n",
			"override rule ID":        "overrides:\n  DML.WHERE.REQUIRE:\n    level: warning\n",
			"override param REQUIRED": "overrides:\n  dml.where.require:\n    params:\n      REQUIRED: false\n",
			"override field LEVEL":    "overrides:\n  dml.where.require:\n    LEVEL: warning\n",
		}
		for name, body := range cases {
			t.Run(name, func(t *testing.T) {
				path := writeTestConfig(t, body)
				if _, err := LoadPolicy(path); err == nil {
					t.Fatalf("%s: expected error for uppercase YAML key", name)
				}
			})
		}
	})
}

func TestLoadPolicyValidatesOverridesAndLevels(t *testing.T) {
	t.Parallel()

	t.Run("rejects misspelled override level", func(t *testing.T) {
		path := writeTestConfig(t, "overrides:\n  dml.where.require:\n    level: warnng\n")
		_, err := LoadPolicyWithPreset(path, "")
		if err == nil || !strings.Contains(err.Error(), "invalid level") {
			t.Fatalf("expected invalid level error, got %v", err)
		}
	})

	t.Run("rejects empty override level", func(t *testing.T) {
		path := writeTestConfig(t, "overrides:\n  dml.where.require:\n    level: \"\"\n")
		_, err := LoadPolicyWithPreset(path, "")
		if err == nil || !strings.Contains(err.Error(), "invalid level") {
			t.Fatalf("expected invalid level error for empty override level, got %v", err)
		}
	})

	t.Run("rejects unknown rule ID in overrides", func(t *testing.T) {
		path := writeTestConfig(t, "overrides:\n  dml.wher.require:\n    level: warning\n")
		_, err := LoadPolicyWithPreset(path, "")
		if err == nil || !strings.Contains(err.Error(), "unknown rule") {
			t.Fatalf("expected unknown rule error, got %v", err)
		}
	})

	t.Run("rejects invalid param type in overrides", func(t *testing.T) {
		path := writeTestConfig(t, "overrides:\n  ddl.table.name.max_length:\n    params:\n      limit: \"wide\"\n")
		_, err := LoadPolicyWithPreset(path, "")
		if err == nil || !strings.Contains(err.Error(), "invalid type") {
			t.Fatalf("expected invalid type error, got %v", err)
		}
	})

	t.Run("rejects misspelled non-empty level in rules", func(t *testing.T) {
		path := writeTestConfig(t, "rules:\n  dml.where.require:\n    enabled: true\n    level: warnng\n")
		_, err := LoadPolicyWithPreset(path, "")
		if err == nil || !strings.Contains(err.Error(), "invalid level") {
			t.Fatalf("expected invalid level error in rules, got %v", err)
		}
	})

	t.Run("comment-only and empty YAML load preset baseline cleanly via bytes helper", func(t *testing.T) {
		for _, raw := range []string{"", "   \n# just a comment\n"} {
			cfg, err := LoadPolicyBytesWithPreset([]byte(raw), "safety")
			if err != nil {
				t.Fatalf("LoadPolicyBytesWithPreset(%q): %v", raw, err)
			}
			if cfg.Rules["ddl.table.comment.require"].Enabled {
				t.Fatal("expected safety baseline for comment-only YAML")
			}
			if !cfg.Rules["dml.where.require"].Enabled {
				t.Fatal("expected dml.where.require enabled for comment-only YAML")
			}
		}
	})
}

func TestLoadPolicyInlineSuppression(t *testing.T) {
	t.Parallel()

	t.Run("defaults when omitted or empty map", func(t *testing.T) {
		for name, body := range map[string]string{
			"omitted":   "preset: safety\n",
			"empty map": "inline_suppression: {}\n",
		} {
			t.Run(name, func(t *testing.T) {
				cfg, err := LoadPolicyBytesWithPreset([]byte(body), "")
				if err != nil {
					t.Fatalf("LoadPolicyBytesWithPreset: %v", err)
				}
				want := policy.InlineSuppressionPolicy{Enabled: true, AllowBlocker: false}
				if cfg.InlineSuppression != want {
					t.Fatalf("InlineSuppression = %+v, want %+v", cfg.InlineSuppression, want)
				}
			})
		}
	})

	t.Run("omitting one subfield preserves the other default", func(t *testing.T) {
		disableOnly, err := LoadPolicyBytesWithPreset([]byte("inline_suppression:\n  enabled: false\n"), "")
		if err != nil {
			t.Fatalf("enabled=false: %v", err)
		}
		if disableOnly.InlineSuppression != (policy.InlineSuppressionPolicy{Enabled: false, AllowBlocker: false}) {
			t.Fatalf("unexpected enabled=false policy: %+v", disableOnly.InlineSuppression)
		}

		allowBlockerOnly, err := LoadPolicyBytesWithPreset([]byte("inline_suppression:\n  allow_blocker: true\n"), "")
		if err != nil {
			t.Fatalf("allow_blocker=true: %v", err)
		}
		if allowBlockerOnly.InlineSuppression != (policy.InlineSuppressionPolicy{Enabled: true, AllowBlocker: true}) {
			t.Fatalf("unexpected allow_blocker=true policy: %+v", allowBlockerOnly.InlineSuppression)
		}

		both, err := LoadPolicyBytesWithPreset([]byte("inline_suppression:\n  enabled: false\n  allow_blocker: true\n"), "")
		if err != nil {
			t.Fatalf("both fields: %v", err)
		}
		if both.InlineSuppression != (policy.InlineSuppressionPolicy{Enabled: false, AllowBlocker: true}) {
			t.Fatalf("unexpected both-fields policy: %+v", both.InlineSuppression)
		}
	})

	t.Run("rejects unknown nested keys, uppercase keys, and bad types", func(t *testing.T) {
		badConfigs := map[string]string{
			"unknown nested key":  "inline_suppression:\n  allow_blockers: true\n",
			"unknown null key":    "inline_suppression:\n  extra: null\n",
			"uppercase key":       "inline_suppression:\n  ENABLED: false\n",
			"uppercase top-level": "INLINE_SUPPRESSION:\n  enabled: false\n",
			"string for bool":     "inline_suppression:\n  enabled: \"false\"\n",
			"int for bool":        "inline_suppression:\n  allow_blocker: 1\n",
			"scalar block":        "inline_suppression: true\n",
		}
		for name, body := range badConfigs {
			t.Run(name, func(t *testing.T) {
				if _, err := LoadPolicyBytesWithPreset([]byte(body), ""); err == nil {
					t.Fatalf("%s: expected error for invalid inline_suppression config", name)
				}
			})
		}
	})
}
