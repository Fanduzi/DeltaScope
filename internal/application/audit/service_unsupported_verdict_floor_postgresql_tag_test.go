//go:build postgresql

// Package audit verifies the application audit service behavior.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditDMLCTECoverage(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		sql       string
		modifying bool
	}{
		{"WITH changed AS (UPDATE app.tasks SET archived=true RETURNING id) UPDATE app.jobs j SET archived=true FROM changed r WHERE j.id=r.id", true},
		{"WITH ids AS (SELECT id FROM app.jobs WHERE old) DELETE FROM app.jobs USING ids WHERE app.jobs.id = ids.id", false},
	} {
		result, err := AuditSQL(context.Background(), Request{SQL: tt.sql, Dialect: spec.DialectPostgreSQL})
		want := report.CoverageComplete
		if tt.modifying {
			want = report.CoverageIncomplete
			if !errors.Is(err, ErrUnsupportedStatement) || len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "dml.with_modifying_cte" {
				t.Fatalf("expected unsupported modifying CTE, got %+v, %v", result.Unsupported, err)
			}
		} else if err != nil || result.Verdict != report.VerdictPass {
			t.Fatalf("read-only CTE: verdict %s, error %v", result.Verdict, err)
		}
		if len(result.Statements) != 1 || result.Statements[0].Coverage.Status != want || result.Coverage.Status != want {
			t.Errorf("%s: expected statement and aggregate coverage %s, got %+v", tt.sql, want, result)
		}
	}
}

func TestAuditUnsupportedStatementFloorsPassVerdictToReview(t *testing.T) {
	t.Parallel()

	result, err := AuditSQL(context.Background(), Request{
		SQL:     "SELECT 1",
		Dialect: spec.DialectPostgreSQL,
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported statement sentinel, got %v", err)
	}
	if result.Verdict != report.VerdictReview {
		t.Fatalf("expected unsupported completeness floor to review, got %q", result.Verdict)
	}
	if len(result.Statements) != 1 || result.Summary.Statements != 1 {
		t.Fatalf("expected the unsupported statement retained as one result, got statements=%#v summary=%+v", result.Statements, result.Summary)
	}
	if result.Statements[0].Coverage.Status != report.CoverageIncomplete {
		t.Fatalf("expected unsupported statement coverage incomplete, got %#v", result.Statements[0].Coverage)
	}
	if result.Coverage.Status != report.CoverageIncomplete {
		t.Fatalf("expected aggregate coverage incomplete, got %#v", result.Coverage)
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "select" {
		t.Fatalf("expected one select unsupported detail, got %#v", result.Unsupported)
	}
	if len(result.Diagnostics) != 1 {
		t.Fatalf("expected one unsupported diagnostic, got %#v", result.Diagnostics)
	}
	diagnostic := result.Diagnostics[0]
	if diagnostic.Classification != DiagnosticUnsupportedStatement || diagnostic.Audited {
		t.Fatalf("expected unaudited unsupported_statement diagnostic, got %#v", diagnostic)
	}
	payload, marshalErr := json.Marshal(diagnostic)
	if marshalErr != nil {
		t.Fatalf("marshal diagnostic: %v", marshalErr)
	}
	combined := diagnostic.Reason + diagnostic.ActionHint + diagnostic.Dialect + err.Error() + string(payload)
	if strings.Contains(combined, "SELECT 1") || strings.Contains(strings.ToLower(combined), "select 1") {
		t.Fatalf("unsupported diagnostic leaked SQL text: %s", payload)
	}
}

func TestAuditUnsupportedStatementPreservesSupportedSiblingsAndFloorsPass(t *testing.T) {
	t.Parallel()

	result, err := AuditSQL(context.Background(), Request{
		SQL:     "CREATE SCHEMA staging; SELECT 1;",
		Dialect: spec.DialectPostgreSQL,
		ConfigPath: writeIsolatedPolicy(t, map[string]policy.RulePolicy{
			"ddl.pg.create_schema.notice": {Enabled: true, Level: "notice"},
		}),
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported statement sentinel, got %v", err)
	}
	if result.Verdict != report.VerdictReview {
		t.Fatalf("expected mixed unsupported completeness floor to review, got %q", result.Verdict)
	}
	if result.Summary.Blockers != 0 || result.Summary.Warnings != 0 {
		t.Fatalf("expected notice-only audited findings so the floor is pass-to-review, got summary=%+v", result.Summary)
	}
	if result.Summary.Notices == 0 {
		t.Fatalf("expected preserved CREATE SCHEMA notice, got summary=%+v statements=%#v", result.Summary, result.Statements)
	}
	if len(result.Statements) != 2 || result.Summary.Statements != 2 {
		t.Fatalf("expected audited statement plus retained unsupported statement, got statements=%#v summary=%+v", result.Statements, result.Summary)
	}
	if result.Statements[0].Kind != spec.KindDDL.String() {
		t.Fatalf("expected supported statement kind ddl, got %#v", result.Statements[0])
	}
	if result.Statements[0].Index != 0 || result.Statements[0].Coverage.Status != report.CoverageComplete {
		t.Fatalf("expected audited statement to keep source order index 0 and complete coverage, got %#v", result.Statements[0])
	}
	if result.Statements[1].Index != 1 || result.Statements[1].Coverage.Status != report.CoverageIncomplete {
		t.Fatalf("expected unsupported statement retained at index 1 with incomplete coverage, got %#v", result.Statements[1])
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "select" || result.Unsupported[0].Index != 1 {
		t.Fatalf("expected trailing select unsupported detail, got %#v", result.Unsupported)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Classification != DiagnosticUnsupportedStatement || result.Diagnostics[0].Audited {
		t.Fatalf("expected one unaudited unsupported diagnostic, got %#v", result.Diagnostics)
	}
}

func TestAuditUnsupportedStatementKeepsReviewVerdict(t *testing.T) {
	t.Parallel()

	result, err := AuditSQL(context.Background(), Request{
		SQL:     "DROP SCHEMA staging CASCADE; SELECT 1;",
		Dialect: spec.DialectPostgreSQL,
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported statement sentinel, got %v", err)
	}
	if result.Verdict != report.VerdictReview {
		t.Fatalf("expected existing review verdict to remain unchanged, got %q", result.Verdict)
	}
	if result.Summary.Warnings == 0 {
		t.Fatalf("expected warning-level sibling findings to remain, got summary=%+v", result.Summary)
	}
	if len(result.Statements) != 2 || result.Summary.Statements != 2 {
		t.Fatalf("expected audited statement plus retained unsupported statement, got statements=%#v summary=%+v", result.Statements, result.Summary)
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "select" {
		t.Fatalf("expected one select unsupported detail, got %#v", result.Unsupported)
	}
}

func TestAuditUnsupportedStatementKeepsRejectVerdict(t *testing.T) {
	t.Parallel()

	result, err := AuditSQL(context.Background(), Request{
		SQL:     "DELETE FROM users; SELECT 1;",
		Dialect: spec.DialectPostgreSQL,
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported statement sentinel, got %v", err)
	}
	if result.Verdict != report.VerdictReject {
		t.Fatalf("expected existing reject verdict to remain unchanged, got %q", result.Verdict)
	}
	if result.Summary.Blockers == 0 {
		t.Fatalf("expected blocker-level sibling findings to remain, got summary=%+v", result.Summary)
	}
	if len(result.Statements) != 2 || result.Summary.Statements != 2 {
		t.Fatalf("expected audited statement plus retained unsupported statement, got statements=%#v summary=%+v", result.Statements, result.Summary)
	}
	if result.Statements[0].Impact == nil {
		t.Fatalf("expected audited DELETE impact to be preserved, got %#v", result.Statements[0])
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "select" {
		t.Fatalf("expected one select unsupported detail, got %#v", result.Unsupported)
	}
}

func TestAuditUnsupportedStatementMetadataAwareRouteMatchesOfflineFloor(t *testing.T) {
	t.Parallel()

	result, err := AuditSQL(context.Background(), Request{
		SQL:              "SELECT 1",
		Dialect:          spec.DialectPostgreSQL,
		Schema:           "public",
		MetadataProvider: &fakeMetadataProvider{instance: &spec.InstanceFacts{}},
	})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected unsupported statement sentinel, got %v", err)
	}
	if result.Verdict != report.VerdictReview {
		t.Fatalf("expected metadata-aware unsupported completeness floor to review, got %q", result.Verdict)
	}
	if len(result.Statements) != 1 || result.Summary.Statements != 1 {
		t.Fatalf("expected the unsupported statement retained as one result, got statements=%#v summary=%+v", result.Statements, result.Summary)
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "select" {
		t.Fatalf("expected one select unsupported detail, got %#v", result.Unsupported)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Classification != DiagnosticUnsupportedStatement || result.Diagnostics[0].Audited {
		t.Fatalf("expected one unaudited unsupported diagnostic, got %#v", result.Diagnostics)
	}
}
