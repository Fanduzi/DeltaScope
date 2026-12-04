// Package policy defines audit policy configuration in domain terms.
package policy

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestRulePolicyParams(t *testing.T) {
	t.Parallel()
	p := RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params: map[string]any{
			"threshold": 64,
			"enabled":   true,
			"labels":    []string{"a", "b"},
		},
	}

	if got := p.Params["threshold"]; got != 64 {
		t.Fatalf("expected threshold to be 64, got %v", got)
	}
	if got := p.Params["enabled"]; got != true {
		t.Fatalf("expected enabled to be true, got %v", got)
	}
}

func TestDefaultMetadataExistenceRulesStayEnabled(t *testing.T) {
	t.Parallel()
	p := Default()

	for _, ruleID := range []string{
		"ddl.table.exists.create.forbid",
		"ddl.table.exists.alter.require",
		"ddl.alter.add_column.exists.forbid",
		"ddl.alter.drop_column.exists.require",
		"ddl.alter.modify_column.exists.require",
		"ddl.alter.change_column.exists.require",
		"ddl.alter.change_column.target.exists.forbid",
		"ddl.alter.rename_column.exists.require",
		"ddl.alter.rename_column.target.exists.forbid",
		"ddl.alter.add_index.exists.forbid",
		"ddl.alter.drop_index.exists.require",
		"ddl.alter.rename_index.exists.require",
		"ddl.alter.drop_primary_key.exists.require",
		"dml.table.exists.require",
	} {
		ruleCfg, ok := p.Rules[ruleID]
		if !ok {
			t.Fatalf("missing default rule config for %s", ruleID)
		}
		if _, hasLegacyRequired := ruleCfg.Params["required"]; hasLegacyRequired {
			t.Fatalf("expected %s to avoid legacy required param, got %#v", ruleID, ruleCfg.Params)
		}
		if !ruleCfg.Enabled {
			t.Fatalf("expected %s to stay enabled in the default policy", ruleID)
		}
	}
}

func TestDefaultRenameColumnVersionRuleStaysRequired(t *testing.T) {
	t.Parallel()
	ruleCfg, ok := Default().Rules["ddl.alter.rename_column.version.require"]
	if !ok {
		t.Fatal("missing default rename column version rule")
	}
	if !ruleCfg.Enabled || ruleCfg.Level != "blocker" || ruleCfg.Params["required"] != true {
		t.Fatalf("version rule = enabled %v level %s params %#v", ruleCfg.Enabled, ruleCfg.Level, ruleCfg.Params)
	}
}

func TestDefaultPolicyDoesNotEnableImpactRules(t *testing.T) {
	t.Parallel()
	p := Default()
	for _, ruleID := range []string{
		"dml.impact.estimate",
		"dml.impact.rows.max_count",
		"dml.impact.ratio.max_percent",
	} {
		if ruleCfg, ok := p.Rules[ruleID]; ok && ruleCfg.Enabled {
			t.Fatalf("Default Policy must not enable %s, got %#v", ruleID, ruleCfg)
		}
		if _, ok := p.Rules[ruleID]; ok {
			t.Fatalf("Default Policy must not include %s", ruleID)
		}
	}
}

func TestDefaultAndPresetsInlineSuppressionPolicy(t *testing.T) {
	t.Parallel()
	want := InlineSuppressionPolicy{Enabled: true, AllowBlocker: false}

	if got := Default().InlineSuppression; got != want {
		t.Fatalf("Default().InlineSuppression = %+v, want %+v", got, want)
	}
	for _, preset := range []Preset{"", PresetSafety, PresetStandard, PresetStrict} {
		cfg, err := ForPreset(preset)
		if err != nil {
			t.Fatalf("ForPreset(%q): %v", preset, err)
		}
		if cfg.InlineSuppression != want {
			t.Fatalf("ForPreset(%q).InlineSuppression = %+v, want %+v", preset, cfg.InlineSuppression, want)
		}
	}
}
