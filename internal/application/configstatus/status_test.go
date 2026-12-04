// Package configstatus verifies rule config status derivation.
package configstatus

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "deltascope.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

// hasMessage reports whether any message line contains the given substring.
func hasMessage(res Result, substr string) bool {
	for _, m := range res.ConfigEffect.Messages {
		if strings.Contains(m, substr) {
			return true
		}
	}
	return false
}

func TestInspect_DefaultOnlyRule(t *testing.T) {
	res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if res.RuleID != "dml.where.require" {
		t.Fatalf("rule id = %q", res.RuleID)
	}
	if !res.Status.Enabled || res.Status.State != "on" || !res.Status.Loaded {
		t.Fatalf("expected status ON and Loaded, got enabled=%v state=%q loaded=%v", res.Status.Enabled, res.Status.State, res.Status.Loaded)
	}
	if res.Suppression != nil {
		t.Fatalf("did not expect suppression on a Loaded rule, got %+v", res.Suppression)
	}
	if res.Status.Level != rule.LevelBlocker {
		t.Fatalf("expected level blocker, got %q", res.Status.Level)
	}

	if !res.Default.Enabled || res.Default.Level != rule.LevelBlocker {
		t.Fatalf("unexpected default snapshot: %+v", res.Default)
	}
	if !res.Current.Enabled || res.Current.Level != rule.LevelBlocker {
		t.Fatalf("unexpected current snapshot: %+v", res.Current)
	}

	if res.ConfigEffect.HasConfig {
		t.Fatalf("expected has_config=false")
	}
	if res.ConfigEffect.HasOverride {
		t.Fatalf("expected has_override=false")
	}
	if len(res.ConfigEffect.ChangedFields) != 0 {
		t.Fatalf("expected no changed fields, got %v", res.ConfigEffect.ChangedFields)
	}
	if len(res.ConfigEffect.Messages) != 1 || !strings.Contains(res.ConfigEffect.Messages[0], "No config supplied") {
		t.Fatalf("expected one no-config-supplied message, got %v", res.ConfigEffect.Messages)
	}

	const want = "deltascope rules explain dml.where.require"
	if res.RuleDetailsCommand != want {
		t.Fatalf("rule details command = %q, want %q", res.RuleDetailsCommand, want)
	}
}

func TestInspect_ConfigPathWithoutMatchingRule(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.name.max_length:
    enabled: true
    level: blocker
    params:
      limit: 64
`)

	res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if !res.ConfigEffect.HasConfig {
		t.Fatalf("expected has_config=true")
	}
	if res.ConfigEffect.HasOverride {
		t.Fatalf("expected has_override=false")
	}
	if len(res.ConfigEffect.ChangedFields) != 0 {
		t.Fatalf("expected no changed fields, got %v", res.ConfigEffect.ChangedFields)
	}
	if !hasMessage(res, "No override found") || !hasMessage(res, "default") {
		t.Fatalf("expected no-override message, got %v", res.ConfigEffect.Messages)
	}
	if res.Status.State != "on" || res.Status.Level != rule.LevelBlocker {
		t.Fatalf("expected default ON blocker, got state=%q level=%q", res.Status.State, res.Status.Level)
	}
}

// TestInspect_PartialLevelOverrideReplacesEntireRulePolicy documents the verbatim
// replacement semantics: writing only `level` mentions the rule, so the loader zeroes
// the omitted `enabled` (to false) and `params` (to empty). The rule ends up OFF even
// though the user only intended to change the level.
func TestInspect_PartialLevelOverrideReplacesEntireRulePolicy(t *testing.T) {
	path := writeConfig(t, `
rules:
  dml.where.require:
    level: warning
`)

	res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if res.Status.Enabled || res.Status.State != "off" {
		t.Fatalf("expected status OFF because enabled is zeroed, got enabled=%v state=%q", res.Status.Enabled, res.Status.State)
	}
	if res.Status.Level != rule.LevelWarning {
		t.Fatalf("expected effective level warning, got %q", res.Status.Level)
	}
	if len(res.Current.Params) != 0 {
		t.Fatalf("expected current params emptied by replacement, got %#v", res.Current.Params)
	}

	if !res.ConfigEffect.HasOverride {
		t.Fatalf("expected has_override=true (rule is mentioned)")
	}
	wantFields := []string{"enabled", "level", "params.required"}
	if len(res.ConfigEffect.ChangedFields) != len(wantFields) {
		t.Fatalf("expected changed_fields=%v, got %v", wantFields, res.ConfigEffect.ChangedFields)
	}
	for i, want := range wantFields {
		if res.ConfigEffect.ChangedFields[i] != want {
			t.Fatalf("changed_fields[%d] = %q, want %q", i, res.ConfigEffect.ChangedFields[i], want)
		}
	}

	if len(res.ConfigEffect.Messages) == 0 || res.ConfigEffect.Messages[0] != "Your config mentions this rule, so it replaces the default rule policy." {
		t.Fatalf("expected framing message first, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "`enabled` is omitted, so the effective value is false.") {
		t.Fatalf("expected omitted-enabled warning, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "`level` changes from blocker to warning.") {
		t.Fatalf("expected level change message, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "`params.required` is removed.") {
		t.Fatalf("expected params.required removed message, got %v", res.ConfigEffect.Messages)
	}

	// Defaults must remain untouched.
	if !res.Default.Enabled || res.Default.Level != rule.LevelBlocker {
		t.Fatalf("default snapshot changed unexpectedly: %+v", res.Default)
	}
}

// TestInspect_ExplicitDisableWithFullSpec shows the intended way to disable a rule:
// specify every field so the replacement leaves level and params intact.
func TestInspect_ExplicitDisableWithFullSpec(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.audit_columns.require:
    enabled: false
    level: warning
    params:
      required: true
`)

	res, err := Inspect(t.Context(), Request{RuleID: "ddl.table.audit_columns.require", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if res.Status.Enabled || res.Status.State != "off" {
		t.Fatalf("expected status OFF, got enabled=%v state=%q", res.Status.Enabled, res.Status.State)
	}
	if res.Status.Level != rule.LevelWarning {
		t.Fatalf("expected effective level warning, got %q", res.Status.Level)
	}
	if len(res.ConfigEffect.ChangedFields) != 1 || res.ConfigEffect.ChangedFields[0] != "enabled" {
		t.Fatalf("expected changed_fields=[enabled], got %v", res.ConfigEffect.ChangedFields)
	}
	if !hasMessage(res, "`enabled` is set to false") || !hasMessage(res, "disables this rule") {
		t.Fatalf("expected explicit-disable message, got %v", res.ConfigEffect.Messages)
	}
	if !res.Default.Enabled {
		t.Fatalf("default enabled should stay true")
	}
}

// TestInspect_PartialParamOverrideReplacesEntireRulePolicy mirrors the level case for
// params: writing only `params` zeroes `enabled` (to false) and `level` (to empty).
func TestInspect_PartialParamOverrideReplacesEntireRulePolicy(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.name.max_length:
    params:
      limit: 48
`)

	res, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if res.Status.Enabled || res.Status.State != "off" {
		t.Fatalf("expected status OFF because enabled is zeroed, got enabled=%v state=%q", res.Status.Enabled, res.Status.State)
	}
	if res.Status.Level != "" {
		t.Fatalf("expected effective level emptied by replacement, got %q", res.Status.Level)
	}
	if cur, _ := res.Current.Params["limit"].(int); cur != 48 {
		t.Fatalf("expected current limit 48, got %#v", res.Current.Params["limit"])
	}

	wantFields := []string{"enabled", "level", "params.limit"}
	if len(res.ConfigEffect.ChangedFields) != len(wantFields) {
		t.Fatalf("expected changed_fields=%v, got %v", wantFields, res.ConfigEffect.ChangedFields)
	}
	for i, want := range wantFields {
		if res.ConfigEffect.ChangedFields[i] != want {
			t.Fatalf("changed_fields[%d] = %q, want %q", i, res.ConfigEffect.ChangedFields[i], want)
		}
	}
	if !hasMessage(res, "`enabled` is omitted, so the effective value is false.") {
		t.Fatalf("expected omitted-enabled warning, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "`level` is omitted, so the effective level is empty.") {
		t.Fatalf("expected omitted-level warning, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "`params.limit` changes from 64 to 48.") {
		t.Fatalf("expected param change message, got %v", res.ConfigEffect.Messages)
	}
}

func TestInspect_MultipleOverridesDeterministic(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.name.max_length:
    enabled: false
    level: notice
    params:
      limit: 48
`)

	first, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	wantFields := []string{"enabled", "level", "params.limit"}
	if len(first.ConfigEffect.ChangedFields) != len(wantFields) {
		t.Fatalf("expected %d changed fields, got %v", len(wantFields), first.ConfigEffect.ChangedFields)
	}
	for i, want := range wantFields {
		if first.ConfigEffect.ChangedFields[i] != want {
			t.Fatalf("changed_fields[%d] = %q, want %q", i, first.ConfigEffect.ChangedFields[i], want)
		}
	}

	// Message order must mirror changed_fields order, framed by the replacement notice.
	if len(first.ConfigEffect.Messages) != len(wantFields)+1 {
		t.Fatalf("expected framing + %d field messages, got %v", len(wantFields), first.ConfigEffect.Messages)
	}
	if first.ConfigEffect.Messages[0] != "Your config mentions this rule, so it replaces the default rule policy." {
		t.Fatalf("unexpected framing message: %q", first.ConfigEffect.Messages[0])
	}
	wantSubstrings := []string{
		"`enabled` is set to false",
		"`level` changes from blocker to notice",
		"`params.limit` changes from 64 to 48",
	}
	for i, want := range wantSubstrings {
		if !strings.Contains(first.ConfigEffect.Messages[i+1], want) {
			t.Fatalf("messages[%d] = %q, want substring %q", i+1, first.ConfigEffect.Messages[i+1], want)
		}
	}

	for range 3 {
		again, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
		if err != nil {
			t.Fatalf("repeat call errored: %v", err)
		}
		if !equalResult(first, again) {
			t.Fatalf("repeat call produced a different result")
		}
	}
}

// TestInspect_MentionedRuleThatMatchesDefault confirms that mentioning a rule still
// counts as an override (its policy is replaced), even when the values happen to match.
func TestInspect_MentionedRuleThatMatchesDefault(t *testing.T) {
	path := writeConfig(t, `
rules:
  dml.where.require:
    enabled: true
    level: blocker
    params:
      required: true
`)

	res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if !res.ConfigEffect.HasConfig || !res.ConfigEffect.HasOverride {
		t.Fatalf("expected has_config=true and has_override=true for a mentioned rule")
	}
	if len(res.ConfigEffect.ChangedFields) != 0 {
		t.Fatalf("expected no changed fields when values match, got %v", res.ConfigEffect.ChangedFields)
	}
	if !hasMessage(res, "replaces the default rule policy") {
		t.Fatalf("expected replacement framing, got %v", res.ConfigEffect.Messages)
	}
	if !hasMessage(res, "match the default policy") {
		t.Fatalf("expected match-default note, got %v", res.ConfigEffect.Messages)
	}
	if res.Status.State != "on" || res.Status.Level != rule.LevelBlocker {
		t.Fatalf("expected ON blocker, got state=%q level=%q", res.Status.State, res.Status.Level)
	}
}

func TestInspect_UnknownRule(t *testing.T) {
	_, err := Inspect(t.Context(), Request{RuleID: "not.real.rule"})
	if err == nil {
		t.Fatalf("expected error for unknown rule")
	}
	if !strings.Contains(err.Error(), "not.real.rule") {
		t.Fatalf("expected error to name rule id, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not-found error, got %q", err.Error())
	}
}

func TestInspect_EmptyRuleID(t *testing.T) {
	_, err := Inspect(t.Context(), Request{RuleID: ""})
	if err == nil {
		t.Fatalf("expected error for empty rule id")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "empty") {
		t.Fatalf("expected empty-id error, got %q", err.Error())
	}
}

func TestInspect_InvalidConfigPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.yaml")
	_, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: missing})
	if err == nil {
		t.Fatalf("expected error for missing config file")
	}
}

func TestInspect_InvalidConfig(t *testing.T) {
	t.Run("unknown rule in config", func(t *testing.T) {
		path := writeConfig(t, `
rules:
  totally.unknown.rule:
    enabled: true
`)
		_, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
		if err == nil {
			t.Fatalf("expected error for config with unknown rule")
		}
	})

	t.Run("invalid level", func(t *testing.T) {
		path := writeConfig(t, `
rules:
  dml.where.require:
    level: bogus
`)
		_, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
		if err == nil {
			t.Fatalf("expected error for invalid level")
		}
	})

	t.Run("invalid param type", func(t *testing.T) {
		path := writeConfig(t, `
rules:
  ddl.table.name.max_length:
    params:
      limit: not-a-number
`)
		_, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
		if err == nil {
			t.Fatalf("expected error for invalid param type")
		}
	})

	t.Run("unknown param", func(t *testing.T) {
		path := writeConfig(t, `
rules:
  dml.where.require:
    params:
      mystery: true
`)
		_, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
		if err == nil {
			t.Fatalf("expected error for unknown param")
		}
	})
}

func TestInspect_DefaultDisabledImpactRule(t *testing.T) {
	res, err := Inspect(t.Context(), Request{RuleID: "dml.impact.rows.max_count"})
	if err != nil {
		t.Fatalf("expected cataloged opt-in rule to be inspectable, got %v", err)
	}
	if res.Status.Enabled || res.Status.State != "off" || res.Status.Loaded {
		t.Fatalf("expected default-disabled impact rule, got enabled=%v state=%q loaded=%v", res.Status.Enabled, res.Status.State, res.Status.Loaded)
	}
	if res.Default.Enabled || res.Current.Enabled {
		t.Fatalf("expected default and current snapshots to stay disabled, got default=%+v current=%+v", res.Default, res.Current)
	}
	if res.Suppression != nil {
		t.Fatalf("catalog-only opt-in rules are not Loaded because they are disabled, not suppressed, got %+v", res.Suppression)
	}
}

func TestInspect_DefaultPolicyFKNamingIsSuppressedNotMissing(t *testing.T) {
	for _, ruleID := range []string{
		"ddl.constraint.foreign_key.name.prefix.require",
		"ddl.constraint.foreign_key.name.suffix.require",
		"ddl.constraint.foreign_key.name.contains.require",
	} {
		res, err := Inspect(t.Context(), Request{RuleID: ruleID})
		if err != nil {
			t.Fatalf("%s: expected cataloged Default Policy rule, got %v", ruleID, err)
		}
		if !res.Status.Enabled || res.Status.State != "on" {
			t.Fatalf("%s: expected Default Policy ON, got enabled=%v state=%q", ruleID, res.Status.Enabled, res.Status.State)
		}
		if res.Status.Loaded {
			t.Fatalf("%s: FK naming must not be Loaded while fk_forbid applies", ruleID)
		}
		if res.Suppression == nil {
			t.Fatalf("%s: expected fk_forbid suppression, not a missing rule", ruleID)
		}
		if res.Suppression.Reason != policy.ForeignKeyNamingSuppressionReason {
			t.Fatalf("%s: suppression.reason = %q, want %q", ruleID, res.Suppression.Reason, policy.ForeignKeyNamingSuppressionReason)
		}
		if res.Suppression.By != "ddl.table.foreign_key.forbid" {
			t.Fatalf("%s: suppression.by = %q", ruleID, res.Suppression.By)
		}
	}
}

func TestInspect_FKNamingLoadsWhenForbidDisabled(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.foreign_key.forbid:
    enabled: false
    level: blocker
    params:
      forbid: true
`)
	res, err := Inspect(t.Context(), Request{
		RuleID:     "ddl.constraint.foreign_key.name.prefix.require",
		ConfigPath: path,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !res.Status.Enabled || !res.Status.Loaded {
		t.Fatalf("expected naming rule to Load when forbid is disabled, got enabled=%v loaded=%v", res.Status.Enabled, res.Status.Loaded)
	}
	if res.Suppression != nil {
		t.Fatalf("did not expect suppression when forbid is disabled, got %+v", res.Suppression)
	}
}

func TestInspect_ClonesParams(t *testing.T) {
	path := writeConfig(t, `
rules:
  ddl.table.name.max_length:
    enabled: true
    level: blocker
    params:
      limit: 48
`)

	first, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Mutate the returned params maps. Subsequent calls must be unaffected.
	first.Current.Params["limit"] = 9999
	first.Default.Params["limit"] = 9999
	delete(first.Current.Params, "limit")
	delete(first.Default.Params, "limit")

	second, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length", ConfigPath: path})
	if err != nil {
		t.Fatalf("expected no error on repeat call, got %v", err)
	}
	if def, _ := second.Default.Params["limit"].(int); def != 64 {
		t.Fatalf("default params leaked mutation: limit = %#v", second.Default.Params["limit"])
	}
	if cur, _ := second.Current.Params["limit"].(int); cur != 48 {
		t.Fatalf("current params leaked mutation: limit = %#v", second.Current.Params["limit"])
	}

	// policy.Default() must also remain unaffected by the mutation above.
	res, err := Inspect(t.Context(), Request{RuleID: "ddl.table.name.max_length"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if def, _ := res.Default.Params["limit"].(int); def != 64 {
		t.Fatalf("policy.Default() leaked mutation: limit = %#v", res.Default.Params["limit"])
	}
}

func TestInspect_JSONHasNoSeverity(t *testing.T) {
	res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	data, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	if strings.Contains(string(data), "severity") {
		t.Fatalf("result JSON must not include severity: %s", data)
	}

	// Spot-check the wrapper fields round-trip and use level, not severity.
	var round Result
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if round.RuleID != "dml.where.require" {
		t.Fatalf("round-trip rule id = %q", round.RuleID)
	}
	if round.Status.Level != rule.LevelBlocker {
		t.Fatalf("round-trip level = %q", round.Status.Level)
	}
}

func TestInspect_PresetWithoutConfigFile(t *testing.T) {
	res, err := Inspect(t.Context(), Request{
		RuleID: "ddl.table.comment.require",
		Preset: "safety",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if res.Status.Enabled || res.Status.State != "off" || res.Status.Loaded {
		t.Fatalf("expected OFF under safety preset, got %+v", res.Status)
	}
	if !res.Default.Enabled || res.Current.Enabled {
		t.Fatalf("expected Default.Enabled=true and Current.Enabled=false, got default=%+v current=%+v", res.Default, res.Current)
	}
	if res.ConfigEffect.HasConfig || res.ConfigEffect.HasOverride {
		t.Fatalf("expected has_config=false and has_override=false, got %+v", res.ConfigEffect)
	}
	if !hasMessage(res, `preset "safety"`) {
		t.Fatalf("expected preset message, got %v", res.ConfigEffect.Messages)
	}
}

func TestInspect_IncrementalOverridesPreserveOmittedFields(t *testing.T) {
	path := writeConfig(t, `
preset: safety
overrides:
  dml.where.require:
    level: warning
  ddl.table.comment.require:
    enabled: true
  dml.impact.rows.max_count:
    enabled: true
`)

	t.Run("level-only override keeps rule ON and preserves params", func(t *testing.T) {
		res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if !res.Status.Enabled || res.Status.State != "on" || !res.Status.Loaded {
			t.Fatalf("expected ON and Loaded, got %+v", res.Status)
		}
		if res.Status.Level != rule.LevelWarning {
			t.Fatalf("expected warning level, got %q", res.Status.Level)
		}
		if res.Current.Params["required"] != true {
			t.Fatalf("expected default param required=true preserved, got %#v", res.Current.Params)
		}
		if !res.ConfigEffect.HasConfig || !res.ConfigEffect.HasOverride {
			t.Fatalf("expected HasConfig and HasOverride true, got %+v", res.ConfigEffect)
		}
		if len(res.ConfigEffect.ChangedFields) != 1 || res.ConfigEffect.ChangedFields[0] != "level" {
			t.Fatalf("expected changed_fields=[level], got %v", res.ConfigEffect.ChangedFields)
		}
		if !hasMessage(res, "overrides specified fields") || !hasMessage(res, `preset "safety"`) {
			t.Fatalf("expected incremental-override framing, got %v", res.ConfigEffect.Messages)
		}
		if hasMessage(res, "replaces the default rule policy") {
			t.Fatalf("override message must stay distinct from whole-rule replacement: %v", res.ConfigEffect.Messages)
		}
	})

	t.Run("enabling preset-disabled rule reports enabled change against preset baseline", func(t *testing.T) {
		res, err := Inspect(t.Context(), Request{RuleID: "ddl.table.comment.require", ConfigPath: path})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if !res.Status.Enabled || res.Status.State != "on" {
			t.Fatalf("expected ON, got %+v", res.Status)
		}
		if len(res.ConfigEffect.ChangedFields) != 1 || res.ConfigEffect.ChangedFields[0] != "enabled" {
			t.Fatalf("expected changed_fields=[enabled], got %v", res.ConfigEffect.ChangedFields)
		}
	})

	t.Run("enabling catalog-only rule inherits catalog level and params", func(t *testing.T) {
		res, err := Inspect(t.Context(), Request{RuleID: "dml.impact.rows.max_count", ConfigPath: path})
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if !res.Status.Enabled || res.Status.Level != rule.LevelWarning || res.Current.Params["value"] != 1000 {
			t.Fatalf("unexpected catalog-only rule status: status=%+v current=%+v", res.Status, res.Current)
		}
		if len(res.ConfigEffect.ChangedFields) != 1 || res.ConfigEffect.ChangedFields[0] != "enabled" {
			t.Fatalf("expected changed_fields=[enabled], got %v", res.ConfigEffect.ChangedFields)
		}
	})
}

func TestInspect_PresetErrorsAndConflict(t *testing.T) {
	if _, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", Preset: "bogus"}); !errors.Is(err, policy.ErrInvalidPreset) {
		t.Fatalf("expected ErrInvalidPreset, got %v", err)
	}

	path := writeConfig(t, "preset: safety\n")
	if _, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: path, Preset: "standard"}); !errors.Is(err, policy.ErrPresetConflict) {
		t.Fatalf("expected ErrPresetConflict, got %v", err)
	}

	invalidOverrides := map[string]struct {
		body    string
		wantSub string
	}{
		"misspelled level in overrides": {
			body:    "overrides:\n  dml.where.require:\n    level: warnng\n",
			wantSub: "invalid level",
		},
		"empty level in overrides": {
			body:    "overrides:\n  dml.where.require:\n    level: \"\"\n",
			wantSub: "invalid level",
		},
		"unknown rule ID in overrides": {
			body:    "overrides:\n  dml.wher.require:\n    level: warning\n",
			wantSub: "unknown rule",
		},
	}
	for name, tc := range invalidOverrides {
		t.Run(name, func(t *testing.T) {
			cfgPath := writeConfig(t, tc.body)
			_, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: cfgPath})
			if err == nil || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("%s: expected error containing %q, got %v", name, tc.wantSub, err)
			}
		})
	}

	t.Run("inline_suppression accepted cleanly and unknown nested key rejected", func(t *testing.T) {
		validPath := writeConfig(t, "preset: safety\ninline_suppression:\n  enabled: false\n  allow_blocker: false\n")
		res, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: validPath})
		if err != nil {
			t.Fatalf("Inspect with valid inline_suppression: %v", err)
		}
		if !res.Status.Enabled {
			t.Fatalf("expected dml.where.require enabled under safety preset, got %+v", res.Status)
		}

		badPath := writeConfig(t, "inline_suppression:\n  unknown_key: true\n")
		if _, err := Inspect(t.Context(), Request{RuleID: "dml.where.require", ConfigPath: badPath}); err == nil {
			t.Fatal("expected error for unknown key under inline_suppression")
		}
	})
}

// equalResult compares two results for the determinism check.
func equalResult(a, b Result) bool {
	if a.RuleID != b.RuleID || a.Status != b.Status {
		return false
	}
	if !sameSnapshot(a.Default, b.Default) || !sameSnapshot(a.Current, b.Current) {
		return false
	}
	if a.ConfigEffect.HasConfig != b.ConfigEffect.HasConfig ||
		a.ConfigEffect.HasOverride != b.ConfigEffect.HasOverride {
		return false
	}
	if len(a.ConfigEffect.ChangedFields) != len(b.ConfigEffect.ChangedFields) {
		return false
	}
	for i := range a.ConfigEffect.ChangedFields {
		if a.ConfigEffect.ChangedFields[i] != b.ConfigEffect.ChangedFields[i] {
			return false
		}
	}
	if len(a.ConfigEffect.Messages) != len(b.ConfigEffect.Messages) {
		return false
	}
	for i := range a.ConfigEffect.Messages {
		if a.ConfigEffect.Messages[i] != b.ConfigEffect.Messages[i] {
			return false
		}
	}
	if !sameSuppression(a.Suppression, b.Suppression) {
		return false
	}
	return a.RuleDetailsCommand == b.RuleDetailsCommand
}

func sameSuppression(a, b *Suppression) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Reason == b.Reason && a.By == b.By
}

func sameSnapshot(a, b RulePolicySnapshot) bool {
	if a.Enabled != b.Enabled || a.Level != b.Level {
		return false
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	for k, av := range a.Params {
		bv, ok := b.Params[k]
		if !ok || !equalParamValue(av, bv) {
			return false
		}
	}
	return true
}
