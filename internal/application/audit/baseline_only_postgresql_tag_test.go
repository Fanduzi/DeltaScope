//go:build postgresql

package audit

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestPostgreSQLBaselineOnlyReplaysProspectiveStateWithoutHistoricalNoise(t *testing.T) {
	t.Run("prospective chain resolves columns while silencing baseline findings", func(t *testing.T) {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectPostgreSQL,
			Files: []SourceFile{
				{
					Path:         "migrations/0001_init.sql",
					BaselineOnly: true,
					SQL: "-- +goose Up\n" +
						"CREATE TABLE accounts (\n" +
						"  id BIGINT PRIMARY KEY,\n" +
						"  email TEXT NOT NULL,\n" +
						"  handle TEXT NOT NULL\n" +
						");\n" +
						"DELETE FROM accounts;\n" +
						"ALTER TABLE accounts ADD CONSTRAINT chk_handle CHECK (handle <> '') NOT VALID;\n" +
						"-- +goose Down\n" +
						"DROP TABLE accounts;\n",
				},
				{
					Path:         "migrations/0002_drop_email.sql",
					BaselineOnly: true,
					SQL: "-- +goose Up\n" +
						"ALTER TABLE accounts DROP COLUMN email;\n" +
						"-- +goose Down\n" +
						"ALTER TABLE accounts ADD COLUMN email TEXT;\n",
				},
				{
					Path:         "migrations/0003_index_handle.sql",
					BaselineOnly: false,
					SQL: "-- +goose Up\n" +
						"CREATE INDEX CONCURRENTLY idx_accounts_handle ON accounts (handle);\n" +
						"-- +goose Down\n" +
						"DROP INDEX CONCURRENTLY IF EXISTS idx_accounts_handle;\n",
				},
			},
		})
		if err != nil {
			t.Fatalf("AuditSQL returned unexpected error: %v", err)
		}
		if len(result.Files) != 1 || result.Files[0].Path != "migrations/0003_index_handle.sql" {
			t.Fatalf("expected only target file summary, got %+v", result.Files)
		}
		if len(result.Statements) != 1 || result.Statements[0].Index != 0 {
			t.Fatalf("expected 1 target statement at index 0, got %+v", result.Statements)
		}
		if len(result.GlobalFindings) != 0 {
			t.Fatalf("expected zero historical global findings from baseline NOT VALID constraint, got %+v", result.GlobalFindings)
		}
		for _, gap := range result.Statements[0].EvidenceGaps {
			if gap.ReasonCode == "unknown_table_state" {
				t.Fatalf("expected baseline prospective state to resolve accounts(handle), got gap %+v", gap)
			}
		}
		for _, f := range result.Statements[0].Findings {
			if f.Location != nil && f.Location.File != "migrations/0003_index_handle.sql" {
				t.Fatalf("baseline finding leaked into target: %+v", f)
			}
		}
	})

	t.Run("target indexing column dropped in earlier baseline triggers blocker", func(t *testing.T) {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectPostgreSQL,
			Files: []SourceFile{
				{
					Path:         "0001_init.sql",
					BaselineOnly: true,
					SQL:          "CREATE TABLE accounts (id BIGINT PRIMARY KEY, email TEXT NOT NULL, handle TEXT NOT NULL);\n",
				},
				{
					Path:         "0002_drop_email.sql",
					BaselineOnly: true,
					SQL:          "ALTER TABLE accounts DROP COLUMN email;\n",
				},
				{
					Path:         "0003_bad_index.sql",
					BaselineOnly: false,
					SQL:          "CREATE INDEX CONCURRENTLY idx_accounts_email ON accounts (email);\n",
				},
			},
		})
		if err != nil {
			t.Fatalf("AuditSQL returned unexpected error: %v", err)
		}
		if result.Verdict != report.VerdictReject {
			t.Fatalf("expected reject verdict for indexing column dropped in baseline, got %s (%+v)", result.Verdict, result.Statements)
		}
		foundMissingCol := false
		for _, f := range result.Statements[0].Findings {
			if f.RuleID == "ddl.create_index.columns.exists.require" {
				foundMissingCol = true
			}
		}
		if !foundMissingCol {
			t.Fatalf("expected ddl.create_index.columns.exists.require blocker, got %+v", result.Statements[0].Findings)
		}
	})

	t.Run("baseline parse failure contaminates pgProspectiveState without failing target or fabricating absence", func(t *testing.T) {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectPostgreSQL,
			Files: []SourceFile{
				{
					Path:         "0001_broken_base.sql",
					BaselineOnly: true,
					SQL: "CREATE TABLE accounts (id BIGINT PRIMARY KEY, handle TEXT NOT NULL);\n" +
						"ALTER TABLE accounts THIS IS INVALID PG SYNTAX;\n",
				},
				{
					Path:         "0002_target.sql",
					BaselineOnly: false,
					SQL:          "CREATE INDEX CONCURRENTLY idx_accounts_maybe_added ON accounts (maybe_added_by_broken_alter);\n",
				},
			},
		})
		if err != nil {
			t.Fatalf("expected clean target to succeed after baseline parse failure, got: %v", err)
		}
		if len(result.Diagnostics) != 0 {
			t.Fatalf("expected zero diagnostics for baseline parse error, got %+v", result.Diagnostics)
		}
		if len(result.Statements) != 1 {
			t.Fatalf("expected 1 target statement, got %+v", result.Statements)
		}
		for _, f := range result.Statements[0].Findings {
			if f.RuleID == "ddl.create_index.columns.exists.require" {
				t.Fatalf("contaminated baseline must withhold stale column set rather than fabricating missing-column blocker: %+v", f)
			}
		}
	})
}
