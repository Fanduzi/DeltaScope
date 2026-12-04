// Package catalog verifies rule catalog metadata coverage.
package catalog

import (
	"reflect"
	"strings"
	"testing"

	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
)

func TestT18ViewLifecycleCatalogScopes(t *testing.T) {
	for _, tc := range []struct {
		id            string
		dialects      []string
		metadataAware bool
	}{
		{"ddl.view.target.valid", []string{"mysql", "tidb"}, true},
		{"ddl.view.source.valid", []string{"mysql", "tidb"}, true},
		{"ddl.view.security.definer.warn", []string{"mysql", "tidb"}, true},
		{"ddl.view.algorithm.warn", []string{"mysql"}, false},
		{"ddl.view.check_option.valid", []string{"mysql"}, true},
		{"ddl.view.options.ignored.warn", []string{"tidb"}, false},
	} {
		entry, ok := Lookup(tc.id)
		if !ok || !reflect.DeepEqual(entry.Dialects, tc.dialects) || entry.MetadataAware != tc.metadataAware {
			t.Errorf("%s: entry=%#v present=%v", tc.id, entry, ok)
		}
		if tc.metadataAware && (entry.MetadataNotes == nil || !reflect.DeepEqual(entry.MetadataNotes.Kinds, []MetadataKind{MetadataKindTargetTable})) {
			t.Errorf("%s: metadata notes=%#v", tc.id, entry.MetadataNotes)
		}
	}
}

func TestSummaryForRule(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{
		"ddl.column.comment.require":                            "Require DDL column comment",
		"ddl.table.drop.forbid":                                 "Forbid DDL table drop",
		"ddl.pg.alter.add_column.non_null_default.rewrite.warn": "Warn on DDL pg alter add column non null default rewrite",
		"ddl.table.engine.allowlist":                            "Restrict DDL table engine allowlist",
	} {
		if got := summaryForRule(id); got != want {
			t.Errorf("summaryForRule(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestInlineCommentDialectScope(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"ddl.table.comment.require", "ddl.column.comment.require"} {
		entry, ok := Lookup(id)
		if !ok || !reflect.DeepEqual(entry.Dialects, []string{"mysql", "tidb"}) {
			t.Errorf("%s dialects = %v", id, entry.Dialects)
		}
	}
}

func TestAllCoversEveryDefaultRule(t *testing.T) {
	t.Parallel()
	defaults := domainpolicy.Default()
	items := All()

	if len(items) < len(defaults.Rules) {
		t.Fatalf("expected catalog to cover %d default rules, got %d", len(defaults.Rules), len(items))
	}
	seen := make(map[string]bool, len(items))
	for _, entry := range items {
		if entry.RuleID == "" || entry.Summary == "" || entry.Description == "" {
			t.Fatalf("expected non-empty core metadata, got %#v", entry)
		}
		if entry.TriggerExample == "" || entry.ValidExample == "" || entry.ConfigExample == "" || entry.RemediationHint == "" {
			t.Fatalf("expected examples and remediation for %s", entry.RuleID)
		}
		seen[entry.RuleID] = true
	}
	for ruleID := range defaults.Rules {
		if !seen[ruleID] {
			t.Fatalf("expected catalog to include default rule %q", ruleID)
		}
	}
}

func TestLookupReturnsKnownRuleMetadata(t *testing.T) {
	t.Parallel()
	entry, ok := Lookup("dml.where.require")
	if !ok {
		t.Fatalf("expected dml.where.require to exist")
	}
	if entry.DefaultLevel == "" || len(entry.StatementKinds) == 0 {
		t.Fatalf("expected default level and kinds, got %#v", entry)
	}
	if entry.Why == "" || entry.Risk == "" || entry.Suggestion == "" {
		t.Fatalf("expected explanation-oriented metadata, got %#v", entry)
	}
	if len(entry.ConfigHints) == 0 {
		t.Fatalf("expected config hints, got %#v", entry)
	}
	if entry.MetadataAware {
		t.Fatalf("expected dml.where.require to stay offline-safe")
	}
}

func TestLookupMarksMetadataAwareRules(t *testing.T) {
	t.Parallel()
	for _, ruleID := range []string{"ddl.table.exists.create.forbid", "dml.table.exists.require"} {
		entry, ok := Lookup(ruleID)
		if !ok {
			t.Fatalf("expected metadata-aware rule %q to exist", ruleID)
		}
		if !entry.MetadataAware {
			t.Fatalf("expected %s to be metadata-aware", ruleID)
		}
		if entry.MetadataNotes == nil {
			t.Fatalf("expected %s to expose metadata notes", ruleID)
		}
		if entry.MetadataNotes.Required == "" || entry.MetadataNotes.Missing == "" {
			t.Fatalf("expected metadata notes to explain required and missing states, got %#v", entry.MetadataNotes)
		}
	}

	entry, ok := Lookup("ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory")
	if !ok || !entry.MetadataAware {
		t.Fatalf("expected unknown-prior-state nullability advisory to be metadata-aware, got %#v", entry)
	}
	if len(entry.Dialects) != 2 || entry.Dialects[0] != "mysql" || entry.Dialects[1] != "tidb" {
		t.Fatalf("expected advisory dialects [mysql tidb], got %#v", entry.Dialects)
	}
}

// T06-A15: the row-size rule's metadata dependency is the instance-fact
// object (optional defaults for undeclared charset/row_format), never a
// target-table snapshot — and its notes must describe an optional source,
// not a connectivity requirement.
func TestLookupMarksRowSizeInstanceDependency(t *testing.T) {
	t.Parallel()
	entry, ok := Lookup("ddl.table.row_size.max_bytes.require")
	if !ok {
		t.Fatal("expected ddl.table.row_size.max_bytes.require to exist")
	}
	if !entry.MetadataAware {
		t.Fatal("expected row-size rule to stay metadata-aware")
	}
	if entry.MetadataNotes == nil || len(entry.MetadataNotes.Kinds) != 1 ||
		entry.MetadataNotes.Kinds[0] != MetadataKindInstance {
		t.Fatalf("expected row-size metadata kinds [instance], got %#v", entry.MetadataNotes)
	}
	if entry.MetadataNotes.Required == "" || entry.MetadataNotes.Missing == "" {
		t.Fatalf("expected both notes, got %#v", entry.MetadataNotes)
	}
	// The notes must never suggest the rule requires a live connection:
	// declared-complete statements evaluate identically offline.
	for _, note := range []string{entry.MetadataNotes.Required, entry.MetadataNotes.Missing} {
		if containsAny(note, "must connect", "requires live", "requires metadata") {
			t.Fatalf("note must not imply mandatory connectivity: %q", note)
		}
	}
}

func containsAny(text string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func TestSearchMatchesRuleIDAndSummaryText(t *testing.T) {
	t.Parallel()
	results := Search("where")
	if len(results) == 0 {
		t.Fatalf("expected search results")
	}
	found := false
	for _, entry := range results {
		if entry.RuleID == "dml.where.require" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected dml.where.require in search results: %#v", results)
	}
}

func TestAllIncludesExplanationMetadataForShippedRules(t *testing.T) {
	t.Parallel()
	for _, entry := range All() {
		if entry.Why == "" || entry.Risk == "" || entry.Suggestion == "" {
			t.Fatalf("expected explanation metadata for %s, got %#v", entry.RuleID, entry)
		}
		if len(entry.ConfigHints) == 0 {
			t.Fatalf("expected config hints for %s, got %#v", entry.RuleID, entry)
		}
	}
}

func TestLookupReturnsIndependentCopies(t *testing.T) {
	t.Parallel()
	entry, ok := Lookup("dml.where.require")
	if !ok {
		t.Fatalf("expected dml.where.require to exist")
	}
	entry.StatementKinds[0] = "mutated"
	entry.ConfigHints[0] = "mutated"
	entry.DefaultParams["required"] = false

	again, ok := Lookup("dml.where.require")
	if !ok {
		t.Fatalf("expected dml.where.require to exist on second lookup")
	}
	if again.StatementKinds[0] == "mutated" {
		t.Fatalf("expected statement kinds to be defensive copies, got %#v", again.StatementKinds)
	}
	if again.ConfigHints[0] == "mutated" {
		t.Fatalf("expected config hints to be defensive copies, got %#v", again.ConfigHints)
	}
	if value, ok := again.DefaultParams["required"]; ok && value == false {
		t.Fatalf("expected default params to be defensive copies, got %#v", again.DefaultParams)
	}
}

func TestSearchReturnsIndependentCopies(t *testing.T) {
	t.Parallel()
	results := Search("where")
	if len(results) == 0 {
		t.Fatal("expected search results")
	}
	results[0].StatementKinds[0] = "mutated"
	results[0].ConfigHints[0] = "mutated"

	again := Search("where")
	if len(again) == 0 {
		t.Fatal("expected search results on second search")
	}
	if again[0].StatementKinds[0] == "mutated" {
		t.Fatalf("expected search statement kinds to be defensive copies, got %#v", again[0].StatementKinds)
	}
	if again[0].ConfigHints[0] == "mutated" {
		t.Fatalf("expected search config hints to be defensive copies, got %#v", again[0].ConfigHints)
	}
}

func TestLookupDeepCopiesSliceDefaultParams(t *testing.T) {
	t.Parallel()
	entry, ok := Lookup("ddl.table.charset.allowlist")
	if !ok {
		t.Fatalf("expected ddl.table.charset.allowlist to exist")
	}
	values, ok := entry.DefaultParams["values"].([]string)
	if !ok || len(values) == 0 {
		t.Fatalf("expected values slice param, got %#v", entry.DefaultParams["values"])
	}
	values[0] = "mutated"

	again, ok := Lookup("ddl.table.charset.allowlist")
	if !ok {
		t.Fatalf("expected ddl.table.charset.allowlist to exist on second lookup")
	}
	againValues, ok := again.DefaultParams["values"].([]string)
	if !ok || len(againValues) == 0 {
		t.Fatalf("expected values slice param on second lookup, got %#v", again.DefaultParams["values"])
	}
	if againValues[0] == "mutated" {
		t.Fatalf("expected slice params to be defensive copies, got %#v", againValues)
	}
}

func TestFormatYAMLScalarQuotesStringLists(t *testing.T) {
	t.Parallel()
	got := FormatYAMLScalar([]string{"utf8mb4", "needs:quote", "two words"})
	want := `["utf8mb4", "needs:quote", "two words"]`
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestLookupReturnsDefaultDisabledImpactRules(t *testing.T) {
	t.Parallel()
	defaults := domainpolicy.Default()
	for _, tc := range []struct {
		ruleID string
		level  string
	}{
		{ruleID: "dml.impact.estimate", level: "notice"},
		{ruleID: "dml.impact.rows.max_count", level: "warning"},
		{ruleID: "dml.impact.ratio.max_percent", level: "warning"},
	} {
		if _, ok := defaults.Rules[tc.ruleID]; ok {
			t.Fatalf("Default Policy must not include %q", tc.ruleID)
		}
		entry, ok := Lookup(tc.ruleID)
		if !ok {
			t.Fatalf("expected catalog to include %q", tc.ruleID)
		}
		if entry.DefaultEnabled {
			t.Fatalf("expected %s to be default-disabled", tc.ruleID)
		}
		if string(entry.DefaultLevel) != tc.level {
			t.Fatalf("expected %s default level %s, got %s", tc.ruleID, tc.level, entry.DefaultLevel)
		}
		if entry.ConfigKey != tc.ruleID {
			t.Fatalf("expected config key %s, got %s", tc.ruleID, entry.ConfigKey)
		}
	}
}

func TestSearchFindsDefaultDisabledImpactRules(t *testing.T) {
	t.Parallel()
	results := Search("dml.impact")
	found := map[string]bool{}
	for _, entry := range results {
		if entry.DefaultEnabled {
			t.Fatalf("expected search hit %s to stay default-disabled", entry.RuleID)
		}
		found[entry.RuleID] = true
	}
	for _, ruleID := range []string{
		"dml.impact.estimate",
		"dml.impact.rows.max_count",
		"dml.impact.ratio.max_percent",
	} {
		if !found[ruleID] {
			t.Fatalf("expected Search(dml.impact) to include %q", ruleID)
		}
	}
}

func TestCatalogIncludesShippedRulesOutsideDefaultPolicy(t *testing.T) {
	t.Parallel()
	defaults := domainpolicy.Default()
	items := All()
	if len(items) <= len(defaults.Rules) {
		t.Fatalf("catalog generation must not equal Default Policy keys only: catalog=%d policy=%d", len(items), len(defaults.Rules))
	}
}
