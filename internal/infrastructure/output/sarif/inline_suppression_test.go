// Package sarif verifies SARIF 2.1.0 suppression rendering.
package sarif

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestRenderInlineSuppressedFindingsSARIF210(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index: 0,
		Kind:  "ddl",
		Findings: []rule.Finding{{
			RuleID:   "dml.where.require",
			Level:    rule.LevelBlocker,
			Message:  "WHERE clause required",
			Location: &rule.Location{Line: 5, Column: 1},
		}},
		SuppressedFindings: []report.SuppressedFinding{{
			RuleID:  "ddl.table.comment.require",
			Level:   rule.LevelWarning,
			Message: "table users is missing a comment",
			Reason:  "legacy schema table",
			Line:    2,
		}},
	}}, nil)

	raw, err := Render(result, Options{Path: "migrations/001.sql"})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal SARIF: %v", err)
	}

	// Verify both active and suppressed rule descriptors are registered in tool.driver.rules.
	driver := nested(driverPath, doc).(map[string]any)
	rules := driver["rules"].([]any)
	ruleIDs := make(map[string]map[string]any, len(rules))
	for _, item := range rules {
		r := item.(map[string]any)
		ruleIDs[r["id"].(string)] = r
	}
	if _, ok := ruleIDs["dml.where.require"]; !ok {
		t.Fatalf("expected active rule descriptor registered, got %v", ruleIDs)
	}
	suppRule, ok := ruleIDs["ddl.table.comment.require"]
	if !ok {
		t.Fatalf("expected suppressed rule descriptor registered, got %v", ruleIDs)
	}
	if suppRule["help"] == nil {
		t.Fatalf("expected catalog help text on registered suppressed rule descriptor, got %#v", suppRule)
	}

	// Verify results include both active (without suppressions) and suppressed (with inSource suppression).
	results := nested(resultsPath, doc).([]any)
	if len(results) != 2 {
		t.Fatalf("expected 2 SARIF results (1 active + 1 suppressed), got %d: %s", len(results), raw)
	}

	active := results[0].(map[string]any)
	if active["ruleId"] != "dml.where.require" {
		t.Fatalf("unexpected active result: %#v", active)
	}
	if _, hasSupp := active["suppressions"]; hasSupp {
		t.Fatalf("active SARIF result must not include suppressions: %#v", active)
	}

	suppressed := results[1].(map[string]any)
	if suppressed["ruleId"] != "ddl.table.comment.require" || suppressed["level"] != "warning" {
		t.Fatalf("unexpected suppressed SARIF result: %#v", suppressed)
	}
	supps, ok := suppressed["suppressions"].([]any)
	if !ok || len(supps) != 1 {
		t.Fatalf("expected 1 SARIF suppression entry, got %#v", suppressed["suppressions"])
	}
	entry := supps[0].(map[string]any)
	if entry["kind"] != "inSource" || entry["justification"] != "legacy schema table" {
		t.Fatalf("unexpected SARIF suppression payload: %#v", entry)
	}
	locs := suppressed["locations"].([]any)
	phys := locs[0].(map[string]any)["physicalLocation"].(map[string]any)
	if phys["artifactLocation"].(map[string]any)["uri"] != "migrations/001.sql" {
		t.Fatalf("unexpected artifactLocation: %#v", phys)
	}
	if phys["region"].(map[string]any)["startLine"] != float64(2) {
		t.Fatalf("unexpected startLine: %#v", phys["region"])
	}
}

func TestRenderOmitsSuppressionsKeyWhenNoneSuppressed(t *testing.T) {
	t.Parallel()

	result := report.Aggregate([]report.StatementResult{{
		Index: 0,
		Kind:  "dml",
		Findings: []rule.Finding{{
			RuleID:  "dml.where.require",
			Level:   rule.LevelBlocker,
			Message: "WHERE clause required",
		}},
	}}, nil)

	raw, err := Render(result, Options{})
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(string(raw), `"suppressions"`) {
		t.Fatalf("SARIF without suppressions must not emit suppressions key: %s", raw)
	}
}
