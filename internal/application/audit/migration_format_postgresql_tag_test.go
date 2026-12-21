//go:build postgresql

package audit

import (
	"context"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditPostgreSQLGooseDollarQuotingNestedCommentsAndLineFidelity(t *testing.T) {
	t.Parallel()

	// Physical lines:
	//  1: -- PostgreSQL migration header (Prelude: masked)
	//  2: -- +goose NO TRANSACTION (Prelude directive: masked)
	//  3: -- +goose Up (Directive: masked)
	//  4: -- +goose StatementBegin (Directive: masked)
	//  5: CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $fn$
	//  6: BEGIN
	//  7:   -- +goose Down
	//  8:   NEW.note := E'escaped\'\n-- +goose Down\nstill_in_string';
	// 11:   RETURN NEW;
	// 12: END;
	// 13: $fn$ LANGUAGE plpgsql;
	// 14: -- +goose StatementEnd
	// 15: /* outer comment
	// 16:    /* nested comment containing
	// 17: -- +goose Down
	// 18:    */
	// 19: */
	// 20:
	// 21: DELETE FROM sessions;
	// 22: -- +goose Down
	// 23: DROP FUNCTION IF EXISTS touch_updated_at();
	// 24: DROP TABLE sessions;
	sql := "-- PostgreSQL migration header\n" +
		"-- +goose NO TRANSACTION\n" +
		"-- +goose Up\n" +
		"-- +goose StatementBegin\n" +
		"CREATE OR REPLACE FUNCTION touch_updated_at() RETURNS trigger AS $fn$\n" +
		"BEGIN\n" +
		"  -- +goose Down\n" +
		"  NEW.note := E'escaped\\'\n" +
		"-- +goose Down\n" +
		"still_in_string';\n" +
		"  RETURN NEW;\n" +
		"END;\n" +
		"$fn$ LANGUAGE plpgsql;\n" +
		"-- +goose StatementEnd\n" +
		"/* outer comment\n" +
		"   /* nested comment containing\n" +
		"-- +goose Down\n" +
		"   */\n" +
		"*/\n" +
		"\n" +
		"DELETE FROM sessions;\n" +
		"-- +goose Down\n" +
		"DROP FUNCTION IF EXISTS touch_updated_at();\n" +
		"DROP TABLE sessions;\n"

	res, err := AuditSQL(context.Background(), Request{
		Files:   []SourceFile{{Path: "pg/0001_fn.sql", SQL: sql}},
		Dialect: spec.DialectPostgreSQL,
		Preset:  "safety",
	})
	if err != nil {
		t.Fatalf("AuditSQL(postgresql): %v", err)
	}
	if len(res.Statements) != 2 {
		t.Fatalf("Statements = %d, want 2 (got %+v)", len(res.Statements), res.Statements)
	}
	// Prelude lines 1-2 and directives 3-4 were masked, so stmt[0] starts at exact line 5.
	if res.Statements[0].Line != 5 {
		t.Fatalf("stmt[0] (CREATE FUNCTION) Line = %d, want 5", res.Statements[0].Line)
	}
	// Leading nested block comment inside Up attaches to stmt[1]'s chunk at line 15,
	// while proving nested /* /* -- +goose Down */ */ did not trigger Down masking before DELETE on line 21.
	if res.Statements[1].Line != 15 {
		t.Fatalf("stmt[1] chunk-start Line = %d, want 15", res.Statements[1].Line)
	}
	for _, st := range res.Statements {
		if strings.Contains(strings.ToUpper(st.RawSQL), "DROP TABLE") || strings.Contains(strings.ToUpper(st.RawSQL), "DROP FUNCTION") {
			t.Fatalf("Down rollback SQL leaked into audited PG statements: %+v", st)
		}
	}
	foundDeleteBlocker := false
	for _, f := range res.Statements[1].Findings {
		if f.RuleID == "dml.where.require" && f.Level == rule.LevelBlocker {
			foundDeleteBlocker = true
			if f.Location == nil || f.Location.File != "pg/0001_fn.sql" || f.Location.Line != 15 {
				t.Fatalf("DELETE finding location = %+v, want pg/0001_fn.sql:15", f.Location)
			}
		}
	}
	if !foundDeleteBlocker {
		t.Fatalf("expected dml.where.require blocker on stmt[1], got %+v", res.Statements[1].Findings)
	}
}

func TestAuditPostgreSQLGooseAndDbmateOrderedChainAndInlineSuppression(t *testing.T) {
	t.Parallel()

	cfgPath := writeInlineConfig(t, `
preset: standard
overrides:
  dml.limit.forbid:
    enabled: true
    level: warning
`)

	files := []SourceFile{
		{
			Path: "pg/001_create.sql",
			SQL: "-- +goose Up\n" +
				"CREATE TABLE accounts (\n" +
				"  id BIGINT PRIMARY KEY,\n" +
				"  email TEXT NOT NULL\n" +
				");\n" +
				"-- +goose Down\n" +
				"DROP TABLE accounts;\n",
		},
		{
			Path: "pg/002_noop.sql",
			SQL:  "-- +goose Up\n-- intentional empty step\n-- +goose Down\n",
		},
		{
			Path: "pg/003_add_col_and_index.sql",
			SQL: "-- migrate:up\n" +
				"ALTER TABLE accounts ADD COLUMN tenant_id BIGINT;\n" +
				"-- deltascope:ignore ddl.pg.create_index.concurrently.require reason=\"small bootstrap table\"\n" +
				"CREATE INDEX idx_accounts_tenant ON accounts (tenant_id);\n" +
				"-- migrate:down\n" +
				"DROP INDEX idx_accounts_tenant;\n" +
				"ALTER TABLE accounts DROP COLUMN tenant_id;\n",
		},
	}

	res, err := AuditSQL(context.Background(), Request{
		Files:      files,
		Dialect:    spec.DialectPostgreSQL,
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("AuditSQL(postgresql multi-file): %v", err)
	}
	if len(res.Statements) != 3 {
		t.Fatalf("Statements = %d, want 3 (got %+v)", len(res.Statements), res.Statements)
	}
	if res.Statements[0].File != "pg/001_create.sql" || res.Statements[0].Line != 2 {
		t.Fatalf("stmt[0] = %s:%d, want pg/001_create.sql:2", res.Statements[0].File, res.Statements[0].Line)
	}
	if res.Statements[1].File != "pg/003_add_col_and_index.sql" || res.Statements[1].Line != 2 {
		t.Fatalf("stmt[1] = %s:%d, want pg/003_add_col_and_index.sql:2", res.Statements[1].File, res.Statements[1].Line)
	}
	if res.Statements[2].File != "pg/003_add_col_and_index.sql" || res.Statements[2].Line != 3 {
		t.Fatalf("stmt[2] = %s:%d, want pg/003_add_col_and_index.sql:3", res.Statements[2].File, res.Statements[2].Line)
	}
	if len(res.Statements[2].SuppressedFindings) != 1 || res.Statements[2].SuppressedFindings[0].Line != 3 {
		t.Fatalf("stmt[2] SuppressedFindings = %+v, want line 3", res.Statements[2].SuppressedFindings)
	}
	// Prospective Schema State from file 1 + file 3 ADD COLUMN proves tenant_id exists on accounts,
	// so CREATE INDEX on accounts(tenant_id) emits zero unknown_table_state or missing_column findings!
	if len(res.Statements[2].EvidenceGaps) != 0 || len(res.Statements[2].Findings) != 0 {
		t.Fatalf("expected clean prospective index audit on stmt[2], findings=%+v gaps=%+v",
			res.Statements[2].Findings, res.Statements[2].EvidenceGaps)
	}
	if len(res.Files) != 3 || res.Files[1].Verdict != report.VerdictPass || res.Files[1].Summary.Statements != 0 {
		t.Fatalf("unexpected file summaries: %+v", res.Files)
	}
}
