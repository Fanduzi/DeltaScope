// Package policy verifies built-in policy preset definitions and invariants.
package policy

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParsePreset(t *testing.T) {
	t.Parallel()

	cases := []struct {
		raw     string
		want    Preset
		wantErr bool
	}{
		{raw: "", want: ""},
		{raw: "   \t\n ", want: ""},
		{raw: "safety", want: PresetSafety},
		{raw: "  SAFETY ", want: PresetSafety},
		{raw: "standard", want: PresetStandard},
		{raw: "Standard", want: PresetStandard},
		{raw: "strict", want: PresetStrict},
		{raw: "STRICT", want: PresetStrict},
		{raw: "relaxed", wantErr: true},
		{raw: "default", wantErr: true},
	}

	for _, tc := range cases {
		got, err := ParsePreset(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParsePreset(%q): expected error, got %q", tc.raw, got)
			}
			if !errors.Is(err, ErrInvalidPreset) {
				t.Fatalf("ParsePreset(%q): expected ErrInvalidPreset, got %v", tc.raw, err)
			}
			if !strings.Contains(err.Error(), "use safety, standard, or strict") {
				t.Fatalf("ParsePreset(%q): unexpected message %q", tc.raw, err.Error())
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParsePreset(%q): unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("ParsePreset(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestForPresetStrictAndEmptyMatchDefault(t *testing.T) {
	t.Parallel()

	def := Default()
	for _, preset := range []Preset{"", PresetStrict} {
		got, err := ForPreset(preset)
		if err != nil {
			t.Fatalf("ForPreset(%q): %v", preset, err)
		}
		if !reflect.DeepEqual(got, def) {
			t.Fatalf("ForPreset(%q) diverged from Default()", preset)
		}
	}
}

func TestForPresetInvalidReturnsErrInvalidPreset(t *testing.T) {
	t.Parallel()

	_, err := ForPreset(Preset("unknown"))
	if !errors.Is(err, ErrInvalidPreset) {
		t.Fatalf("expected ErrInvalidPreset, got %v", err)
	}
}

func TestPresetDisabledIDsExistInDefaultWithoutDuplicates(t *testing.T) {
	t.Parallel()

	def := Default()
	seen := make(map[string]string, len(standardDisabledRuleIDs)+len(safetyExtraDisabledRuleIDs))

	for _, id := range standardDisabledRuleIDs {
		if _, ok := def.Rules[id]; !ok {
			t.Errorf("standardDisabledRuleIDs contains phantom rule ID %q not present in Default()", id)
		}
		if prev, dup := seen[id]; dup {
			t.Errorf("rule ID %q duplicated in %s and standardDisabledRuleIDs", id, prev)
		}
		seen[id] = "standardDisabledRuleIDs"
	}

	for _, id := range safetyExtraDisabledRuleIDs {
		if _, ok := def.Rules[id]; !ok {
			t.Errorf("safetyExtraDisabledRuleIDs contains phantom rule ID %q not present in Default()", id)
		}
		if prev, dup := seen[id]; dup {
			t.Errorf("rule ID %q duplicated in %s and safetyExtraDisabledRuleIDs", id, prev)
		}
		seen[id] = "safetyExtraDisabledRuleIDs"
	}

	for id := range safetyKeptNoticeRuleIDs {
		if _, ok := def.Rules[id]; !ok {
			t.Errorf("safetyKeptNoticeRuleIDs contains phantom rule ID %q not present in Default()", id)
		}
		if !strings.HasSuffix(id, ".notice") {
			t.Errorf("safetyKeptNoticeRuleIDs contains non-.notice rule ID %q", id)
		}
		if prev, dup := seen[id]; dup {
			t.Errorf("rule ID %q appears in both %s and safetyKeptNoticeRuleIDs", id, prev)
		}
	}
}

func TestPresetRuleSetInvariants(t *testing.T) {
	t.Parallel()

	def := Default()
	standard, err := ForPreset(PresetStandard)
	if err != nil {
		t.Fatalf("ForPreset(standard): %v", err)
	}
	safety, err := ForPreset(PresetSafety)
	if err != nil {
		t.Fatalf("ForPreset(safety): %v", err)
	}

	// All presets carry the exact same rule keys and preserve default Level/Params.
	if len(standard.Rules) != len(def.Rules) || len(safety.Rules) != len(def.Rules) {
		t.Fatalf("preset rule counts differ from Default(): default=%d standard=%d safety=%d",
			len(def.Rules), len(standard.Rules), len(safety.Rules))
	}
	for id, defRule := range def.Rules {
		stdRule := standard.Rules[id]
		safeRule := safety.Rules[id]
		if stdRule.Level != defRule.Level || !reflect.DeepEqual(stdRule.Params, defRule.Params) {
			t.Fatalf("standard mutated Level/Params for %s", id)
		}
		if safeRule.Level != defRule.Level || !reflect.DeepEqual(safeRule.Params, defRule.Params) {
			t.Fatalf("safety mutated Level/Params for %s", id)
		}
		// Safety is strictly a subset of enabled rules in standard, which is a subset of strict.
		if safeRule.Enabled && !stdRule.Enabled {
			t.Fatalf("safety enables %s while standard disables it", id)
		}
		if stdRule.Enabled && !defRule.Enabled {
			t.Fatalf("standard enables %s while strict disables it", id)
		}
	}

	// Standard disables all structured prefix/suffix/contains/pattern rules while keeping keyword and max_length ON.
	for id, ruleCfg := range standard.Rules {
		for _, suffix := range []string{".prefix.require", ".suffix.require", ".contains.require", ".pattern.require"} {
			if strings.HasSuffix(id, suffix) && ruleCfg.Enabled {
				t.Errorf("standard must disable structured naming rule %s", id)
			}
		}
		if strings.HasSuffix(id, ".keyword.forbid") && !ruleCfg.Enabled {
			t.Errorf("standard must keep keyword rule %s enabled", id)
		}
		if strings.HasSuffix(id, ".name.max_length") && !ruleCfg.Enabled {
			t.Errorf("standard must keep name max_length rule %s enabled", id)
		}
	}

	// Safety disables pure *.notice lifecycle rules while keeping the 6 blocker/evidence-gap
	// *.notice rules enabled.
	for id, ruleCfg := range safety.Rules {
		if !strings.HasSuffix(id, ".notice") {
			continue
		}
		if _, kept := safetyKeptNoticeRuleIDs[id]; kept {
			if !ruleCfg.Enabled {
				t.Errorf("safety must keep blocker/evidence-gap *.notice rule %s enabled", id)
			}
			continue
		}
		if ruleCfg.Enabled {
			t.Errorf("safety must disable pure *.notice rule %s", id)
		}
	}

	mustStayOnInSafety := []string{
		"dml.where.require",
		"dml.join.on.require",
		"dml.replace.forbid",
		"dml.table.denylist.forbid",
		"dml.table.exists.require",
		"ddl.table.drop.forbid",
		"ddl.table.truncate.forbid",
		"ddl.table.primary_key.require",
		"ddl.table.primary_key.not_null.require",
		"ddl.table.denylist.forbid",
		"ddl.alter.drop_partition.forbid",
		"ddl.alter.truncate_partition.forbid",
		"ddl.drop_index.foreign_key.warn",
		"ddl.routine.security.definer.warn",
		"ddl.view.security.definer.warn",
		"ddl.event.enabled_execution.warn",
		"ddl.pg.create_index.concurrently.require",
		"ddl.pg.alter.add_column.non_null_default.rewrite.warn",
		"ddl.pg.alter.set_data_type.rewrite.warn",
		"ddl.table.truncate.cascade.warn",
		"ddl.index.duplicate.forbid",
		"ddl.index.redundant_left_prefix.forbid",
		"ddl.index.redundant_unique_overlap.forbid",
		"ddl.index.key_length.max_bytes.require",
		"ddl.table.row_size.max_bytes.require",
		"ddl.table.name.keyword.forbid",
		"ddl.column.name.keyword.forbid",
		"ddl.index.name.keyword.forbid",
		"ddl.table.name.max_length",
		"ddl.column.name.max_length",
		"ddl.table.exists.create.forbid",
		"ddl.table.exists.alter.require",
		"ddl.alter.online_ddl.applicability",
		"ddl.alter.modify_column.compatibility.require",
		"ddl.alter.change_column.compatibility.require",
		"ddl.alter.modify_column.explicit_nullability_change.forbid",
		"ddl.alter.set_default.explicit_default_change.forbid",
		"ddl.alter.drop_default.explicit_default_change.forbid",
		"ddl.alter.set_not_null.explicit_nullability_change.forbid",
		"ddl.alter.drop_not_null.explicit_nullability_change.forbid",
		"ddl.pg.create_table.columns.valid",
		"ddl.mysql.server.create.notice",
		"ddl.mysql.server.alter.notice",
		"ddl.mysql.server.drop.notice",
		"ddl.alter.keys_toggle.notice",
		"ddl.constraint.check.not_enforced.notice",
		"ddl.constraint.check.ignored.notice",
	}
	for _, id := range mustStayOnInSafety {
		if !safety.Rules[id].Enabled {
			t.Errorf("safety must keep %s enabled", id)
		}
		if !standard.Rules[id].Enabled {
			t.Errorf("standard must keep %s enabled", id)
		}
	}

	// Verify all *.valid, *.compatibility.require, *.exists.require, *.exists.forbid, *.applicability stay ON in safety.
	for id, ruleCfg := range safety.Rules {
		for _, suffix := range []string{".valid", ".compatibility.require", ".exists.require", ".exists.forbid", ".applicability"} {
			if strings.HasSuffix(id, suffix) && def.Rules[id].Enabled && !ruleCfg.Enabled {
				t.Errorf("safety must keep %s enabled", id)
			}
		}
	}

	// Verify representative standard-only rules are ON in standard and OFF in safety.
	for _, id := range []string{
		"ddl.index.total.max_count",
		"ddl.index.columns.max_count",
		"ddl.alter.add_index.columns.max_count",
		"ddl.table.primary_key.columns.max_count",
		"ddl.column.varchar.max_length",
		"ddl.table.columns.min_count",
		"ddl.alter.merge.mysql.require",
		"dml.insert.rows.max_count",
		"dml.limit.forbid",
		"dml.order_by.forbid",
		"dml.subquery.forbid",
		"dml.insert.select.forbid",
		"dml.insert.on_duplicate.forbid",
		"ddl.create_index.notice",
		"ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory",
	} {
		if !standard.Rules[id].Enabled {
			t.Errorf("standard should keep %s enabled", id)
		}
		if safety.Rules[id].Enabled {
			t.Errorf("safety should disable %s", id)
		}
	}

	// Syntactic MySQL/TiDB MODIFY/CHANGE blanket bans on restated DEFAULT/NULL clauses are
	// disabled in standard and safety (compatibility.require and metadata-aware
	// modify_column.explicit_nullability_change.forbid enforce real transitions) while kept in strict.
	for _, id := range []string{
		"ddl.alter.modify_column.explicit_default_change.forbid",
		"ddl.alter.change_column.explicit_default_change.forbid",
		"ddl.alter.change_column.explicit_nullability_change.forbid",
	} {
		if standard.Rules[id].Enabled {
			t.Errorf("standard should disable syntactic blanket rule %s", id)
		}
		if safety.Rules[id].Enabled {
			t.Errorf("safety should disable syntactic blanket rule %s", id)
		}
		if !def.Rules[id].Enabled {
			t.Errorf("strict/default should keep %s enabled", id)
		}
	}

	// Column charset/collation allowlist and pair-coherence checks match table-level charset policy
	// (disabled in standard and safety, kept in strict with modern MySQL 8 collations included).
	for _, id := range []string{
		"ddl.column.charset.allowlist",
		"ddl.column.collation.allowlist",
		"ddl.column.charset_collation.match.require",
	} {
		if standard.Rules[id].Enabled {
			t.Errorf("standard should disable %s", id)
		}
		if safety.Rules[id].Enabled {
			t.Errorf("safety should disable %s", id)
		}
		if !def.Rules[id].Enabled {
			t.Errorf("strict/default should keep %s enabled", id)
		}
	}
	collations, ok := def.Rules["ddl.column.collation.allowlist"].Params["values"].([]string)
	if !ok {
		t.Fatalf("expected string slice values on ddl.column.collation.allowlist, got %T", def.Rules["ddl.column.collation.allowlist"].Params["values"])
	}
	wantCollations := map[string]bool{
		"utf8mb4_unicode_ci": false,
		"utf8mb4_0900_ai_ci": false,
		"utf8mb4_0900_bin":   false,
	}
	for _, v := range collations {
		if _, tracked := wantCollations[v]; tracked {
			wantCollations[v] = true
		}
	}
	for col, found := range wantCollations {
		if !found {
			t.Errorf("default ddl.column.collation.allowlist must include MySQL 8 standard collation %q", col)
		}
	}
}
