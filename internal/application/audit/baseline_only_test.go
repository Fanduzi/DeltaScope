package audit

import (
	"context"
	"errors"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestBaselineOnlyReplaysMySQLAndTiDBProspectiveStateWithoutBaselineFindings(t *testing.T) {
	for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
		t.Run(string(dialect), func(t *testing.T) {
			files := []SourceFile{
				{
					Path:         "migrations/0001_init.sql",
					BaselineOnly: true,
					SQL: "-- +goose Up\n" +
						"-- deltascope:ignore unknown.baseline.rule reason=\"must not reject on target\"\n" +
						"CREATE TABLE legacy_archive (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) DATA DIRECTORY='/tmp';\n" +
						"CREATE TABLE users (\n" +
						"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'pk',\n" +
						"  name VARCHAR(20) NOT NULL COMMENT 'name',\n" +
						"  email VARCHAR(64) NOT NULL COMMENT 'email'\n" +
						") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci COMMENT='users';\n" +
						"DELETE FROM users;\n" +
						"ALTER TABLE users MODIFY COLUMN name VARCHAR(30) NOT NULL COMMENT 'widened';\n" +
						"-- deltascope:ignore dml.where.require reason=\"orphaned in baseline\"\n" +
						"-- +goose Down\n" +
						"DROP TABLE users;\n",
				},
				{
					Path:         "migrations/0002_shrink_name.sql",
					BaselineOnly: false,
					SQL: "-- +goose Up\n" +
						"ALTER TABLE users MODIFY COLUMN name VARCHAR(15) NOT NULL COMMENT 'shrunk';\n" +
						"-- +goose Down\n" +
						"ALTER TABLE users MODIFY COLUMN name VARCHAR(30) NOT NULL COMMENT 'revert';\n",
				},
			}

			result, err := AuditSQL(context.Background(), Request{
				Files:   files,
				Dialect: dialect,
			})
			if err != nil {
				t.Fatalf("AuditSQL returned unexpected error: %v", err)
			}

			if len(result.Files) != 1 || result.Files[0].Path != "migrations/0002_shrink_name.sql" {
				t.Fatalf("unexpected files summary: %+v", result.Files)
			}
			if len(result.Statements) != 1 {
				t.Fatalf("expected 1 target statement, got %d", len(result.Statements))
			}
			if result.Statements[0].Index != 0 || result.Statements[0].File != "migrations/0002_shrink_name.sql" || result.Statements[0].Line != 2 {
				t.Fatalf("unexpected target statement attribution: %+v", result.Statements[0])
			}
			if len(result.Unsupported) != 0 {
				t.Fatalf("baseline unsupported statements leaked: %+v", result.Unsupported)
			}
			if len(result.RejectedSuppressions) != 0 || len(result.Statements[0].RejectedSuppressions) != 0 || result.Summary.Suppressed != 0 {
				t.Fatalf("baseline inline suppressions leaked: top=%+v stmt=%+v suppressed=%d",
					result.RejectedSuppressions, result.Statements[0].RejectedSuppressions, result.Summary.Suppressed)
			}
			for _, gf := range result.GlobalFindings {
				if gf.RuleID == "ddl.alter.merge.mysql.require" {
					t.Fatalf("cross-file global merge warning leaked from baseline: %+v", gf)
				}
			}

			foundShrink := false
			for _, f := range result.Statements[0].Findings {
				if findingFilePath(f) == "migrations/0001_init.sql" {
					t.Fatalf("baseline finding leaked into target statement: %+v", f)
				}
				if f.RuleID == "ddl.alter.modify_column.compatibility.require" {
					foundShrink = true
					if got := f.Metadata["source_length"]; got != 30 {
						t.Fatalf("expected prospective source_length=30 from baseline chain, got %v (metadata=%+v)", got, f.Metadata)
					}
					if got := f.Metadata["target_length"]; got != 15 {
						t.Fatalf("expected target_length=15, got %v", got)
					}
				}
			}
			if !foundShrink {
				t.Fatalf("expected compatibility shrink blocker from prospective baseline state, got findings=%+v gaps=%+v",
					result.Statements[0].Findings, result.Statements[0].EvidenceGaps)
			}
		})
	}
}

func TestBaselineOnlyPreservesTargetGlobalFindingsAndInlineSuppressionIndices(t *testing.T) {
	files := []SourceFile{
		{
			Path:         "0001_base.sql",
			BaselineOnly: true,
			SQL: "CREATE TABLE items (\n" +
				"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'pk',\n" +
				"  a VARCHAR(32) NOT NULL COMMENT 'a'\n" +
				") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='items';\n" +
				"INSERT INTO items (id, a) VALUES (1, 'seed');\n",
		},
		{
			Path:         "0002_target_a.sql",
			BaselineOnly: false,
			SQL: "ALTER TABLE items ADD COLUMN b VARCHAR(32) NOT NULL COMMENT 'b';\n" +
				"-- deltascope:ignore ddl.create_index.notice reason=\"reviewed in PR\"\n" +
				"CREATE INDEX idx_items_b ON items (b);\n",
		},
		{
			Path:         "0003_target_b.sql",
			BaselineOnly: false,
			SQL:          "ALTER TABLE items ADD COLUMN c VARCHAR(32) NOT NULL COMMENT 'c';\n",
		},
	}

	result, err := AuditSQL(context.Background(), Request{
		Files:   files,
		Dialect: spec.DialectMySQL,
	})
	if err != nil {
		t.Fatalf("AuditSQL returned unexpected error: %v", err)
	}
	if len(result.Files) != 2 || result.Files[0].Path != "0002_target_a.sql" || result.Files[1].Path != "0003_target_b.sql" {
		t.Fatalf("unexpected target file summaries: %+v", result.Files)
	}
	if len(result.Statements) != 3 {
		t.Fatalf("expected 3 target statements, got %d", len(result.Statements))
	}
	for wantIdx, stmt := range result.Statements {
		if stmt.Index != wantIdx {
			t.Fatalf("statement %d has Index=%d", wantIdx, stmt.Index)
		}
	}
	if len(result.Statements[1].SuppressedFindings) == 0 {
		t.Fatalf("expected inline suppression on target statement index 1 to bind after baseline filtering, got %+v", result.Statements[1])
	}

	foundTargetMerge := false
	for _, gf := range result.GlobalFindings {
		if gf.RuleID == "ddl.alter.merge.mysql.require" {
			foundTargetMerge = true
		}
	}
	if !foundTargetMerge {
		t.Fatalf("expected ddl.alter.merge.mysql.require across changed target files, got %+v", result.GlobalFindings)
	}
}

func TestBaselineOnlyParseFailureContaminatesProspectiveStateWithoutFailingCleanTarget(t *testing.T) {
	files := []SourceFile{
		{
			Path:         "0001_base_with_parse_err.sql",
			BaselineOnly: true,
			SQL: "CREATE TABLE orders (\n" +
				"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'pk',\n" +
				"  status VARCHAR(16) NOT NULL DEFAULT 'new' COMMENT 'status'\n" +
				") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='orders';\n" +
				"CREATE BROKEN SYNTAX IN BASELINE;\n",
		},
		{
			Path:         "0002_target.sql",
			BaselineOnly: false,
			SQL:          "CREATE INDEX idx_orders_status ON orders (status);\n",
		},
	}

	result, err := AuditSQL(context.Background(), Request{
		Files:   files,
		Dialect: spec.DialectMySQL,
	})
	if err != nil {
		t.Fatalf("expected clean target after baseline parse error to succeed without parser exit error, got: %v", err)
	}
	if len(result.Diagnostics) != 0 {
		t.Fatalf("expected zero baseline parser diagnostics on target report, got %+v", result.Diagnostics)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "0002_target.sql" || result.Files[0].ParseError {
		t.Fatalf("unexpected file summary: %+v", result.Files)
	}
	if result.Coverage.Status != report.CoverageUnverified || result.Verdict != report.VerdictReview {
		t.Fatalf("expected contaminated prospective state to yield review/unverified, got verdict=%s coverage=%s",
			result.Verdict, result.Coverage.Status)
	}
	if len(result.Statements) != 1 || len(result.Statements[0].EvidenceGaps) == 0 {
		t.Fatalf("expected unknown_table_state evidence gap on target statement after baseline parse failure, got %+v", result.Statements)
	}
	if result.Statements[0].EvidenceGaps[0].ReasonCode != "unknown_table_state" {
		t.Fatalf("expected unknown_table_state gap reason, got %+v", result.Statements[0].EvidenceGaps)
	}
}

func TestBaselineOnlyWhollyUnparseableAndNoOpTargets(t *testing.T) {
	t.Run("wholly unparseable target keeps standalone diagnostic parity", func(t *testing.T) {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectMySQL,
			Files: []SourceFile{
				{
					Path:         "0001_base.sql",
					BaselineOnly: true,
					SQL:          "CREATE TABLE t (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;\n",
				},
				{
					Path:         "0002_broken_target.sql",
					BaselineOnly: false,
					SQL:          "NOT VALID SQL AT ALL;\n",
				},
			},
		})
		if err == nil {
			t.Fatal("expected parser error for wholly unparseable target file")
		}
		if result.RuleSummary != nil {
			t.Fatalf("expected nil RuleSummary on wholly unparseable target, got %+v", result.RuleSummary)
		}
		if len(result.Diagnostics) != 1 || result.Diagnostics[0].File != "0002_broken_target.sql" {
			t.Fatalf("expected 1 diagnostic on 0002_broken_target.sql, got %+v", result.Diagnostics)
		}
		if len(result.Files) != 1 || result.Files[0].Path != "0002_broken_target.sql" || !result.Files[0].ParseError {
			t.Fatalf("unexpected target file summary: %+v", result.Files)
		}
	})

	t.Run("noop goose target after broken baseline passes cleanly", func(t *testing.T) {
		result, err := AuditSQL(context.Background(), Request{
			Dialect: spec.DialectMySQL,
			Files: []SourceFile{
				{
					Path:         "0001_broken_base.sql",
					BaselineOnly: true,
					SQL:          "BROKEN BASELINE SQL;\n",
				},
				{
					Path:         "0002_noop.sql",
					BaselineOnly: false,
					SQL:          "-- +goose Up\n-- intentional data-free migration\n-- +goose Down\n",
				},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error on noop target migration: %v", err)
		}
		if result.Verdict != report.VerdictPass || result.Coverage.Status != report.CoverageComplete || result.Summary.Statements != 0 {
			t.Fatalf("unexpected noop target result: %+v", result)
		}
		if len(result.Files) != 1 || result.Files[0].Path != "0002_noop.sql" {
			t.Fatalf("unexpected file summary: %+v", result.Files)
		}
	})
}

func TestBaselineOnlySharesOrderedAdmissionBudget(t *testing.T) {
	result, err := auditWithLimits(context.Background(), Request{
		Dialect:       spec.DialectMySQL,
		TargetVersion: "8.0.36",
		Files: []SourceFile{
			{
				Path:         "0001_base.sql",
				BaselineOnly: true,
				SQL: "CREATE TABLE t (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;\n" +
					"ALTER TABLE t ADD COLUMN c1 INT NOT NULL DEFAULT 0;\n",
			},
			{
				Path:         "0002_target.sql",
				BaselineOnly: false,
				SQL:          "ALTER TABLE t ADD COLUMN c2 INT NOT NULL DEFAULT 0;\n",
			},
		},
	}, auditLimits{orderedStatements: 2})
	if !errors.Is(err, ErrUnsupportedStatement) {
		t.Fatalf("expected ErrUnsupportedStatement on budget exhaustion, got %v", err)
	}
	if len(result.Statements) != 1 || result.Statements[0].Coverage.Status != report.CoverageIncomplete {
		t.Fatalf("expected 1 incomplete target statement, got %+v", result.Statements)
	}
	if len(result.Unsupported) != 1 || result.Unsupported[0].Feature != "audit.resource_limit" || result.Unsupported[0].Index != 0 {
		t.Fatalf("expected resource_limit unsupported entry at target index 0, got %+v", result.Unsupported)
	}
	if result.Version == nil || result.Version.Version != "8.0.36" {
		t.Fatalf("expected TargetVersion to survive resource-limited target filtering, got %+v", result.Version)
	}
}

func findingFilePath(f rule.Finding) string {
	if f.Location == nil {
		return ""
	}
	return f.Location.File
}
