package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestParseMigrationFormatClosedVocabulary(t *testing.T) {
	t.Parallel()

	valid := map[string]MigrationFormat{
		"":       MigrationFormatAuto,
		"auto":   MigrationFormatAuto,
		"none":   MigrationFormatNone,
		"goose":  MigrationFormatGoose,
		"dbmate": MigrationFormatDbmate,
	}
	for raw, want := range valid {
		got, err := ParseMigrationFormat(raw)
		if err != nil {
			t.Fatalf("ParseMigrationFormat(%q) unexpected error: %v", raw, err)
		}
		if got != want {
			t.Fatalf("ParseMigrationFormat(%q) = %q, want %q", raw, got, want)
		}
	}

	for _, bad := range []string{"AUTO", "Goose", "flyway", "liquibase", " auto ", "goose "} {
		if _, err := ParseMigrationFormat(bad); !errors.Is(err, ErrInvalidMigrationFormat) {
			t.Fatalf("ParseMigrationFormat(%q) err = %v, want ErrInvalidMigrationFormat", bad, err)
		}
		_, err := AuditSQL(context.Background(), Request{
			SQL:             "SELECT 1;",
			Dialect:         spec.DialectMySQL,
			MigrationFormat: MigrationFormat(bad),
			ConfigPath:      "/nonexistent/should-not-be-loaded.yaml",
		})
		if !errors.Is(err, ErrInvalidMigrationFormat) {
			t.Fatalf("AuditSQL(MigrationFormat=%q) err = %v, want up-front ErrInvalidMigrationFormat", bad, err)
		}
	}
}

func TestAuditPlainSQLZeroCopyFastPath(t *testing.T) {
	t.Parallel()

	cases := []struct {
		dialect spec.Dialect
		sql     string
	}{
		{
			dialect: spec.DialectMySQL,
			sql:     "-- file header comment\n-- migrate: legacy account rows to normalized table\nCREATE TABLE accounts (\n  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',\n  PRIMARY KEY (id)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='accounts';\n",
		},
		{
			dialect: spec.DialectTiDB,
			sql:     "-- regular comment\nALTER TABLE accounts ADD COLUMN status VARCHAR(32) NOT NULL DEFAULT 'active' COMMENT 'status';\n",
		},
		{
			dialect: spec.DialectClickHouse,
			sql:     "-- clickhouse plain migration\nCREATE TABLE events (id UInt64, ts DateTime) ENGINE = MergeTree ORDER BY id;\n",
		},
	}

	for _, tc := range cases {
		t.Run(string(tc.dialect), func(t *testing.T) {
			t.Parallel()
			autoRes, autoErr := AuditSQL(context.Background(), Request{
				Files:           []SourceFile{{Path: "001_plain.sql", SQL: tc.sql}},
				Dialect:         tc.dialect,
				Preset:          "safety",
				MigrationFormat: MigrationFormatAuto,
			})
			noneRes, noneErr := AuditSQL(context.Background(), Request{
				Files:           []SourceFile{{Path: "001_plain.sql", SQL: tc.sql}},
				Dialect:         tc.dialect,
				Preset:          "safety",
				MigrationFormat: MigrationFormatNone,
			})
			if (autoErr != nil) != (noneErr != nil) {
				t.Fatalf("error mismatch: auto=%v none=%v", autoErr, noneErr)
			}
			autoJSON, err := json.Marshal(autoRes)
			if err != nil {
				t.Fatalf("marshal autoRes: %v", err)
			}
			noneJSON, err := json.Marshal(noneRes)
			if err != nil {
				t.Fatalf("marshal noneRes: %v", err)
			}
			if !bytes.Equal(autoJSON, noneJSON) {
				t.Fatalf("plain SQL output differed between auto and none:\nauto=%s\nnone=%s", autoJSON, noneJSON)
			}
		})
	}
}

func TestAuditGooseFramingLineFidelityAndDownMaskingAcrossMySQLTiDBClickHouse(t *testing.T) {
	t.Parallel()

	t.Run("mysql and tidb preserve exact 1-based lines across prelude, StatementBegin, CRLF, and Down", func(t *testing.T) {
		t.Parallel()
		// Physical lines:
		//  1: BOM + header line comment
		//  2: /* multi-line prelude comment
		//  3:    still prelude */
		//  4: -- +goose NO TRANSACTION
		//  5: -- +goose Up
		//  6: (blank)
		//  7: -- +goose StatementBegin
		//  8: CREATE TABLE audit_items (
		//  9:   id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',
		// 10:   PRIMARY KEY (id)
		// 11: ) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='items'
		// 12: -- +goose StatementEnd
		// 13:
		// 14: DELETE FROM audit_items;
		// 15: -- +goose Down
		// 16: -- +goose StatementBegin
		// 17: DROP TABLE audit_items;
		// 18: -- +goose StatementEnd
		rawLF := "\uFEFF-- Copyright 2026 Example\n" +
			"/* multi-line prelude comment\n" +
			"   still prelude */\n" +
			"-- +goose NO TRANSACTION\n" +
			"-- +goose Up\n" +
			"\n" +
			"-- +goose StatementBegin\n" +
			"CREATE TABLE audit_items (\n" +
			"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',\n" +
			"  PRIMARY KEY (id)\n" +
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='items'\n" +
			"-- +goose StatementEnd\n" +
			"\n" +
			"DELETE FROM audit_items;\n" +
			"-- +goose Down\n" +
			"-- +goose StatementBegin\n" +
			"DROP TABLE audit_items;\n" +
			"-- +goose StatementEnd\n"

		for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB} {
			for _, crlf := range []bool{false, true} {
				sql := rawLF
				name := string(dialect) + "_LF"
				if crlf {
					sql = strings.ReplaceAll(rawLF, "\n", "\r\n")
					name = string(dialect) + "_CRLF"
				}
				t.Run(name, func(t *testing.T) {
					t.Parallel()
					res, err := AuditSQL(context.Background(), Request{
						Files:   []SourceFile{{Path: "migrations/0001_init.sql", SQL: sql}},
						Dialect: dialect,
						Preset:  "safety",
					})
					if err != nil {
						t.Fatalf("AuditSQL: %v", err)
					}
					if len(res.Statements) != 2 {
						t.Fatalf("Statements = %d, want 2 (got %+v)", len(res.Statements), res.Statements)
					}
					if res.Statements[0].Line != 8 || res.Statements[0].Column != 1 {
						t.Fatalf("stmt[0] location = %d:%d, want 8:1 (prelude must not pull line to 1)", res.Statements[0].Line, res.Statements[0].Column)
					}
					if res.Statements[1].Line != 14 || res.Statements[1].Column != 1 {
						t.Fatalf("stmt[1] location = %d:%d, want 14:1", res.Statements[1].Line, res.Statements[1].Column)
					}
					// Down's DROP TABLE must never fire; only line 14 DELETE without WHERE fires dml.where.require.
					if res.Summary.Blockers != 1 {
						t.Fatalf("Summary.Blockers = %d, want 1 (statements=%+v)", res.Summary.Blockers, res.Statements)
					}
					if len(res.Statements[1].Findings) != 1 || res.Statements[1].Findings[0].RuleID != "dml.where.require" {
						t.Fatalf("expected dml.where.require on stmt[1], got %+v", res.Statements[1].Findings)
					}
					loc := res.Statements[1].Findings[0].Location
					if loc == nil || loc.File != "migrations/0001_init.sql" || loc.Line != 14 {
						t.Fatalf("finding location = %+v, want migrations/0001_init.sql:14", loc)
					}
				})
			}
		}
	})

	t.Run("clickhouse preserves exact 1-based lines across Goose directives and masks Down DROP TABLE", func(t *testing.T) {
		t.Parallel()
		// Line 1: prelude comment
		// Line 2: -- +goose Up
		// Line 3: -- +goose StatementBegin
		// Line 4: CREATE TABLE metrics (id UInt64) ENGINE = MergeTree ORDER BY id;
		// Line 5: -- +goose StatementEnd
		// Line 6: ALTER TABLE metrics DELETE WHERE 1 = 1;
		// Line 7: -- +goose Down
		// Line 8: DROP TABLE metrics;
		sql := "-- prelude header\n" +
			"-- +goose Up\n" +
			"-- +goose StatementBegin\n" +
			"CREATE TABLE metrics (id UInt64) ENGINE = MergeTree ORDER BY id;\n" +
			"-- +goose StatementEnd\n" +
			"ALTER TABLE metrics DELETE WHERE 1 = 1;\n" +
			"-- +goose Down\n" +
			"DROP TABLE metrics;\n"

		res, err := AuditSQL(context.Background(), Request{
			Files:   []SourceFile{{Path: "ch/001_metrics.sql", SQL: sql}},
			Dialect: spec.DialectClickHouse,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL(clickhouse): %v", err)
		}
		if len(res.Statements) != 2 {
			t.Fatalf("Statements = %d, want 2", len(res.Statements))
		}
		if res.Statements[0].Line != 4 || res.Statements[1].Line != 6 {
			t.Fatalf("statement lines = [%d, %d], want [4, 6]", res.Statements[0].Line, res.Statements[1].Line)
		}
		for _, st := range res.Statements {
			if strings.Contains(strings.ToUpper(st.RawSQL), "DROP TABLE") {
				t.Fatalf("Down section DROP TABLE leaked into audited statement: %+v", st)
			}
		}
	})
}

func TestAuditGooseCompoundRoutinesAndTriggersWithoutDelimiter(t *testing.T) {
	t.Parallel()

	// Line 1: -- +goose Up
	// Line 2: -- +goose StatementBegin
	// Line 3: CREATE TRIGGER trg_orders_audit AFTER INSERT ON orders
	// Line 4: FOR EACH ROW
	// Line 5: BEGIN
	// Line 6:   INSERT INTO order_logs (order_id) VALUES (NEW.id);
	// Line 7:   DELETE FROM stale_cache;
	// Line 8: END
	// Line 9: -- +goose StatementEnd
	// Line 10: UPDATE orders SET status = 'ok' WHERE id = 1;
	// Line 11: -- +goose Down
	// Line 12: DROP TRIGGER trg_orders_audit;
	sql := "-- +goose Up\n" +
		"-- +goose StatementBegin\n" +
		"CREATE TRIGGER trg_orders_audit AFTER INSERT ON orders\n" +
		"FOR EACH ROW\n" +
		"BEGIN\n" +
		"  INSERT INTO order_logs (order_id) VALUES (NEW.id);\n" +
		"  DELETE FROM stale_cache;\n" +
		"END\n" +
		"-- +goose StatementEnd\n" +
		"UPDATE orders SET status = 'ok' WHERE id = 1;\n" +
		"-- +goose Down\n" +
		"DROP TRIGGER trg_orders_audit;\n"

	res, err := AuditSQL(context.Background(), Request{
		Files:         []SourceFile{{Path: "002_trigger.sql", SQL: sql}},
		Dialect:       spec.DialectMySQL,
		Preset:        "safety",
		TargetVersion: "8.0.40",
	})
	if err != nil {
		t.Fatalf("AuditSQL: %v", err)
	}
	if len(res.Statements) != 2 {
		t.Fatalf("Statements = %d, want 2 (%+v)", len(res.Statements), res.Statements)
	}
	if res.Statements[0].Line != 3 || res.Statements[1].Line != 10 {
		t.Fatalf("statement lines = [%d, %d], want [3, 10]", res.Statements[0].Line, res.Statements[1].Line)
	}
	foundTriggerBodyBlocker := false
	for _, f := range res.Statements[0].Findings {
		if f.RuleID == "dml.where.require" && f.Level == rule.LevelBlocker {
			foundTriggerBodyBlocker = true
			if f.Location == nil || f.Location.Line != 7 {
				t.Fatalf("trigger body finding location = %+v, want line 7", f.Location)
			}
		}
	}
	if !foundTriggerBodyBlocker {
		t.Fatalf("expected dml.where.require blocker inside trigger body at line 7, got %+v", res.Statements[0].Findings)
	}
}

func TestAuditGooseAndDbmateInlineSuppressionIntegration(t *testing.T) {
	t.Parallel()

	cfgPath := writeInlineConfig(t, `
preset: standard
overrides:
  ddl.table.comment.require:
    enabled: true
`)

	t.Run("directive before StatementBegin, inside StatementBegin, masked in Prelude/Down, and orphaned at end of Up", func(t *testing.T) {
		t.Parallel()
		// Line 1: -- deltascope:ignore ddl.no.such.prelude.rule reason="in prelude - must be masked"
		// Line 2: -- +goose Up
		// Line 3: -- deltascope:ignore ddl.table.comment.require reason="before StatementBegin"
		// Line 4: -- +goose StatementBegin
		// Line 5: CREATE TABLE t_before (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));
		// Line 6: -- +goose StatementEnd
		// Line 7: -- +goose StatementBegin
		// Line 8: -- deltascope:ignore ddl.table.comment.require reason="inside StatementBegin"
		// Line 9: CREATE TABLE t_inside (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));
		// Line 10: -- +goose StatementEnd
		// Line 11: -- deltascope:ignore ddl.table.comment.require reason="orphaned at end of Up"
		// Line 12: -- +goose Down
		// Line 13: -- deltascope:ignore ddl.table.drop.forbid reason="in Down - must be masked"
		// Line 14: DROP TABLE t_inside;
		// Line 15: DROP TABLE t_before;
		sql := "-- deltascope:ignore ddl.no.such.prelude.rule reason=\"in prelude - must be masked\"\n" +
			"-- +goose Up\n" +
			"-- deltascope:ignore ddl.table.comment.require reason=\"before StatementBegin\"\n" +
			"-- +goose StatementBegin\n" +
			"CREATE TABLE t_before (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));\n" +
			"-- +goose StatementEnd\n" +
			"-- +goose StatementBegin\n" +
			"-- deltascope:ignore ddl.table.comment.require reason=\"inside StatementBegin\"\n" +
			"CREATE TABLE t_inside (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT, PRIMARY KEY (id));\n" +
			"-- +goose StatementEnd\n" +
			"-- deltascope:ignore ddl.table.comment.require reason=\"orphaned at end of Up\"\n" +
			"-- +goose Down\n" +
			"-- deltascope:ignore ddl.table.drop.forbid reason=\"in Down - must be masked\"\n" +
			"DROP TABLE t_inside;\n" +
			"DROP TABLE t_before;\n"

		res, err := AuditSQL(context.Background(), Request{
			Files:      []SourceFile{{Path: "003_suppressions.sql", SQL: sql}},
			Dialect:    spec.DialectMySQL,
			ConfigPath: cfgPath,
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.Statements) != 2 {
			t.Fatalf("Statements = %d, want 2", len(res.Statements))
		}
		if res.Summary.Suppressed != 2 {
			t.Fatalf("Summary.Suppressed = %d, want 2 (statements=%+v)", res.Summary.Suppressed, res.Statements)
		}
		if len(res.Statements[0].SuppressedFindings) != 1 || res.Statements[0].SuppressedFindings[0].Line != 3 {
			t.Fatalf("stmt[0] SuppressedFindings = %+v, want line 3", res.Statements[0].SuppressedFindings)
		}
		if len(res.Statements[1].SuppressedFindings) != 1 || res.Statements[1].SuppressedFindings[0].Line != 8 {
			t.Fatalf("stmt[1] SuppressedFindings = %+v, want line 8", res.Statements[1].SuppressedFindings)
		}
		// Only line 11 (orphaned at end of Up) should appear in top-level RejectedSuppressions;
		// line 1 (Prelude) and line 13 (Down) must be completely masked.
		if len(res.RejectedSuppressions) != 1 {
			t.Fatalf("RejectedSuppressions = %+v, want exactly 1 orphaned directive at line 11", res.RejectedSuppressions)
		}
		rej := res.RejectedSuppressions[0]
		if rej.Status != "orphaned" || rej.Line != 11 || rej.File != "003_suppressions.sql" {
			t.Fatalf("unexpected orphaned rejection: %+v", rej)
		}
	})
}

func TestAuditMigrationDirectiveLexicalImmunity(t *testing.T) {
	t.Parallel()

	t.Run("mysql directives inside string literals, block comments, and backticks are ignored", func(t *testing.T) {
		t.Parallel()
		// Note: backtick identifier ends with a literal backslash (`col\`) on MySQL;
		// verify scanBacktick closes properly on MySQL rather than escaping the closing backtick.
		sql := "-- +goose Up\n" +
			"/* block comment\n" +
			"-- +goose Down\n" +
			"-- migrate:down\n" +
			"*/\n" +
			"CREATE TABLE `notes\\` (\n" +
			"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'line1\\'\n" +
			"-- +goose Down\n" +
			"line3',\n" +
			"  PRIMARY KEY (id)\n" +
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='notes';\n" +
			"DELETE FROM `notes\\`;\n" +
			"-- +goose Down\n" +
			"DROP TABLE `notes\\`;\n"

		res, err := AuditSQL(context.Background(), Request{
			Files:   []SourceFile{{Path: "004_lexical.sql", SQL: sql}},
			Dialect: spec.DialectMySQL,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL: %v", err)
		}
		if len(res.Statements) != 2 {
			t.Fatalf("Statements = %d, want 2", len(res.Statements))
		}
		if res.Statements[1].Line != 12 {
			t.Fatalf("DELETE line = %d, want 12", res.Statements[1].Line)
		}
		if res.Summary.Blockers != 1 {
			t.Fatalf("expected DELETE on line 12 to be audited as blocker, got summary=%+v", res.Summary)
		}
	})

	t.Run("clickhouse directives inside multi-line string literals, block comments, and escaped backticks are ignored", func(t *testing.T) {
		t.Parallel()
		// Direct projection check for escaped backtick spanning lines:
		proj, err := projectMigrationSource("-- migrate:up\nSELECT `col\\`\n-- migrate:down\nend` FROM t;\n-- migrate:down\nDROP TABLE t;\n", spec.DialectClickHouse, MigrationFormatAuto)
		if err != nil {
			t.Fatalf("projectMigrationSource(clickhouse backtick): %v", err)
		}
		if !strings.Contains(proj.SQL, "end` FROM t;") || strings.Contains(proj.SQL, "DROP TABLE t;") {
			t.Fatalf("unexpected ClickHouse backtick projection: %q", proj.SQL)
		}

		// Full AuditSQL check across ClickHouse multi-line string literal + block comment:
		sql := "-- migrate:up\n" +
			"/*\n" +
			"-- migrate:down\n" +
			"*/\n" +
			"CREATE TABLE events (id UInt64, note String DEFAULT 'line1\\'\n" +
			"-- migrate:down\n" +
			"line3') ENGINE = MergeTree ORDER BY id;\n" +
			"ALTER TABLE events DELETE WHERE id = 1;\n" +
			"-- migrate:down\n" +
			"DROP TABLE events;\n"

		res, err := AuditSQL(context.Background(), Request{
			Files:   []SourceFile{{Path: "005_ch_lexical.sql", SQL: sql}},
			Dialect: spec.DialectClickHouse,
			Preset:  "safety",
		})
		if err != nil {
			t.Fatalf("AuditSQL(clickhouse): %v", err)
		}
		if len(res.Statements) != 2 || res.Statements[1].Line != 8 {
			t.Fatalf("expected 2 statements with second at line 8, got %+v", res.Statements)
		}
	})
}

func TestAuditValidNoOpUpMigrationsVsBlankInputs(t *testing.T) {
	t.Parallel()

	t.Run("truly blank inputs still fail closed with ErrEmptySQL", func(t *testing.T) {
		t.Parallel()
		for _, raw := range []string{"", "   \n\t\r\n  ", "\uFEFF   \n"} {
			if _, err := AuditSQL(context.Background(), Request{SQL: raw, Dialect: spec.DialectMySQL}); !errors.Is(err, ErrEmptySQL) {
				t.Fatalf("AuditSQL(%q) err = %v, want ErrEmptySQL", raw, err)
			}
			if _, err := AuditSQL(context.Background(), Request{
				Files:   []SourceFile{{Path: "empty.sql", SQL: raw}},
				Dialect: spec.DialectMySQL,
			}); !errors.Is(err, ErrEmptySQL) {
				t.Fatalf("AuditSQL(Files=%q) err = %v, want ErrEmptySQL", raw, err)
			}
		}
	})

	t.Run("valid no-op Goose and dbmate Up sections pass with 0 statements across MySQL, TiDB, and ClickHouse", func(t *testing.T) {
		t.Parallel()
		gooseNoOp := "-- +goose NO TRANSACTION\n-- +goose Up\n-- intentional placeholder\n/* closed block */\n-- +goose Down\nDROP TABLE legacy_users;\n"
		dbmateNoOp := "-- migrate:up transaction:false\n\n-- migrate:down\nDROP TABLE legacy_users;\n"

		for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectTiDB, spec.DialectClickHouse} {
			for name, sql := range map[string]string{"goose": gooseNoOp, "dbmate": dbmateNoOp} {
				t.Run(string(dialect)+"_"+name, func(t *testing.T) {
					t.Parallel()
					singleRes, err := AuditSQL(context.Background(), Request{
						SQL:     sql,
						Dialect: dialect,
						Preset:  "safety",
					})
					if err != nil {
						t.Fatalf("single AuditSQL: %v", err)
					}
					if singleRes.Verdict != report.VerdictPass || singleRes.Coverage.Status != report.CoverageComplete || singleRes.Summary.Statements != 0 {
						t.Fatalf("unexpected single no-op result: %+v", singleRes)
					}

					multiRes, err := AuditSQL(context.Background(), Request{
						Files:   []SourceFile{{Path: "002_noop.sql", SQL: sql}},
						Dialect: dialect,
						Preset:  "safety",
					})
					if err != nil {
						t.Fatalf("multi AuditSQL: %v", err)
					}
					if multiRes.Verdict != report.VerdictPass || multiRes.Coverage.Status != report.CoverageComplete || len(multiRes.Files) != 1 || multiRes.Files[0].Verdict != report.VerdictPass {
						t.Fatalf("unexpected multi no-op result: %+v", multiRes)
					}
				})
			}
		}
	})

	t.Run("no-op Up with orphaned inline suppression still reports RejectedSuppressions", func(t *testing.T) {
		t.Parallel()
		sql := "-- +goose Up\n-- deltascope:ignore ddl.table.comment.require reason=\"orphaned in noop\"\n-- +goose Down\nDROP TABLE t;\n"
		for _, dialect := range []spec.Dialect{spec.DialectMySQL, spec.DialectClickHouse} {
			res, err := AuditSQL(context.Background(), Request{
				Files:   []SourceFile{{Path: "noop_orphan.sql", SQL: sql}},
				Dialect: dialect,
			})
			if err != nil {
				t.Fatalf("AuditSQL(%s): %v", dialect, err)
			}
			if res.Summary.Statements != 0 {
				t.Fatalf("Statements = %d, want 0", res.Summary.Statements)
			}
			if len(res.RejectedSuppressions) != 1 || res.RejectedSuppressions[0].Status != "orphaned" || res.RejectedSuppressions[0].Line != 2 {
				t.Fatalf("RejectedSuppressions = %+v, want orphaned at line 2", res.RejectedSuppressions)
			}
		}
	})

	t.Run("unclosed block comment inside Up still reaches parser_error without leaking marker", func(t *testing.T) {
		t.Parallel()
		const marker = "UNCLOSED_UP_SECRET_MARKER_881"
		sql := "-- +goose Up\n/* " + marker + "\n-- +goose Down\nDROP TABLE users;\n"
		res, err := AuditSQL(context.Background(), Request{
			SQL:     sql,
			Dialect: spec.DialectMySQL,
		})
		if err == nil {
			t.Fatalf("expected parser error on unclosed block comment, got res=%+v", res)
		}
		if len(res.Diagnostics) == 0 || res.Diagnostics[0].Classification != spec.DiagnosticParserError {
			t.Fatalf("expected parser_error diagnostic, got %+v", res.Diagnostics)
		}
		raw, _ := json.Marshal(res)
		if strings.Contains(string(raw), marker) || strings.Contains(err.Error(), marker) {
			t.Fatalf("unclosed comment marker leaked in output or error")
		}
	})
}

func TestAuditGooseEnvsubStrictNoEnvLeak(t *testing.T) {
	const envKey = "DELTASCOPE_ENVSUB_SECRET_TEST"
	const envSecret = "ULTRA_SECRET_ENV_VALUE_7391"
	t.Setenv(envKey, envSecret)

	sql := "-- +goose ENVSUB ON\n" +
		"-- +goose Up\n" +
		"-- comment referencing $" + envKey + " and ${" + envKey + "}\n" +
		"INSERT INTO config_kv (k, v) VALUES ('key', '${" + envKey + ":-fallback}');\n" +
		"-- +goose ENVSUB OFF\n" +
		"-- +goose Down\n" +
		"DELETE FROM config_kv;\n"

	res, err := AuditSQL(context.Background(), Request{
		Files:   []SourceFile{{Path: "006_envsub.sql", SQL: sql}},
		Dialect: spec.DialectMySQL,
		Preset:  "safety",
	})
	if err != nil {
		t.Fatalf("AuditSQL: %v", err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), envSecret) {
		t.Fatalf("ENVSUB leaked live process environment variable into audit result: %s", encoded)
	}
	if len(res.Statements) != 1 || res.Statements[0].Line != 3 {
		t.Fatalf("expected 1 statement anchored at Up leading comment line 3, got %+v", res.Statements)
	}
}

func TestAuditDbmateOrderedChainAndFormatNoneOptOut(t *testing.T) {
	t.Parallel()

	files := []SourceFile{
		{
			Path: "db/migrations/20260101000001_create_users.sql",
			SQL: "-- migrate:up\n" +
				"CREATE TABLE users (\n" +
				"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',\n" +
				"  email VARCHAR(128) NOT NULL DEFAULT '' COMMENT 'email',\n" +
				"  PRIMARY KEY (id)\n" +
				") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='users';\n" +
				"-- migrate:down\n" +
				"DROP TABLE users;\n",
		},
		{
			Path: "db/migrations/20260101000002_noop.sql",
			SQL:  "-- migrate:up transaction:false\n-- no-op placeholder\n-- migrate:down transaction:false\n",
		},
		{
			Path: "db/migrations/20260101000003_shrink_email.sql",
			SQL: "-- migrate:up\n\n" +
				"ALTER TABLE users MODIFY COLUMN email VARCHAR(32) NOT NULL DEFAULT '' COMMENT 'shrunk';\n" +
				"-- migrate:down\n" +
				"ALTER TABLE users MODIFY COLUMN email VARCHAR(128) NOT NULL DEFAULT '';\n",
		},
	}

	res, err := AuditSQL(context.Background(), Request{
		Files:           files,
		Dialect:         spec.DialectMySQL,
		Preset:          "safety",
		TargetVersion:   "8.0.40",
		MigrationFormat: MigrationFormatDbmate,
	})
	if err != nil {
		t.Fatalf("AuditSQL(dbmate ordered): %v", err)
	}
	if len(res.Statements) != 2 {
		t.Fatalf("Statements = %d, want 2", len(res.Statements))
	}
	if res.Statements[0].Line != 2 || res.Statements[1].Line != 3 {
		t.Fatalf("statement lines = [%d, %d], want [2, 3]", res.Statements[0].Line, res.Statements[1].Line)
	}
	// Prospective Schema State from file 1 proves VARCHAR(128) -> VARCHAR(32) shrink in file 3!
	foundShrink := false
	for _, f := range res.Statements[1].Findings {
		if f.RuleID == "ddl.alter.modify_column.compatibility.require" {
			foundShrink = true
			if f.Location == nil || f.Location.File != files[2].Path || f.Location.Line != 3 {
				t.Fatalf("shrink finding location = %+v, want %s:3", f.Location, files[2].Path)
			}
		}
	}
	if !foundShrink {
		t.Fatalf("expected prospective VARCHAR shrink finding on file 3, got %+v", res.Statements[1].Findings)
	}

	// MigrationFormatNone opts out of directive masking and audits the Down DROP TABLE as well.
	noneRes, err := AuditSQL(context.Background(), Request{
		SQL:             files[0].SQL,
		Dialect:         spec.DialectMySQL,
		Preset:          "safety",
		MigrationFormat: MigrationFormatNone,
	})
	if err != nil {
		t.Fatalf("AuditSQL(none): %v", err)
	}
	if len(noneRes.Statements) != 2 {
		t.Fatalf("expected both Up and Down statements under MigrationFormatNone, got %d", len(noneRes.Statements))
	}
}

func TestAuditMalformedMigrationDirectivesFailClosedWithoutLeakingPayloads(t *testing.T) {
	t.Parallel()

	const secret = "DIRECTIVE_SECRET_PAYLOAD_5520"
	cases := []struct {
		name   string
		format MigrationFormat
		sql    string
	}{
		{
			name:   "misspelled goose Dwon",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- +goose Dwon " + secret + "\nDROP TABLE users;\n",
		},
		{
			name:   "bare +goose directive",
			format: MigrationFormatAuto,
			sql:    "-- +goose\nSELECT 1;\n",
		},
		{
			name:   "duplicate +goose Up",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- +goose Up\nSELECT 2;\n",
		},
		{
			name:   "+goose Down before +goose Up",
			format: MigrationFormatAuto,
			sql:    "-- +goose Down\nDROP TABLE users;\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "duplicate +goose Down",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- +goose Down\nDROP TABLE a;\n-- +goose Down\nDROP TABLE b;\n",
		},
		{
			name:   "+goose StatementBegin before +goose Up",
			format: MigrationFormatAuto,
			sql:    "-- +goose StatementBegin\nSELECT 1;\n-- +goose StatementEnd\n-- +goose Up\nSELECT 2;\n",
		},
		{
			name:   "+goose StatementEnd before +goose Up",
			format: MigrationFormatAuto,
			sql:    "-- +goose StatementEnd\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "nested +goose StatementBegin",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\n-- +goose StatementBegin\n-- +goose StatementBegin\nSELECT 1;\n-- +goose StatementEnd\n-- +goose StatementEnd\n",
		},
		{
			name:   "unmatched +goose StatementEnd",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- +goose StatementEnd\n",
		},
		{
			name:   "unclosed +goose StatementBegin before +goose Down",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\n-- +goose StatementBegin\nSELECT 1;\n-- +goose Down\nDROP TABLE t;\n",
		},
		{
			name:   "unclosed +goose StatementBegin at EOF",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\n-- +goose StatementBegin\nSELECT '" + secret + "';\n",
		},
		{
			name:   "unclosed string inside StatementBegin swallows StatementEnd",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\n-- +goose StatementBegin\nSELECT '" + secret + "\n-- +goose StatementEnd\n",
		},
		{
			name:   "unclosed +goose StatementBegin inside Down",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- +goose Down\n-- +goose StatementBegin\nDROP TABLE t;\n",
		},
		{
			name:   "executable SQL before +goose Up",
			format: MigrationFormatAuto,
			sql:    "CREATE TABLE " + secret + " (id INT);\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "executable SQL after closing block comment on same prelude line",
			format: MigrationFormatAuto,
			sql:    "/* header\n   end */ CREATE TABLE " + secret + " (id INT);\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "MySQL executable comment before +goose Up",
			format: MigrationFormatAuto,
			sql:    "/*!50700 CREATE TABLE " + secret + " (id INT) */;\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "TiDB feature comment before +goose Up",
			format: MigrationFormatAuto,
			sql:    "/*T![ttl] TTL = `created_at` + INTERVAL 1 DAY */\n-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "explicit goose format without +goose Up",
			format: MigrationFormatGoose,
			sql:    "CREATE TABLE " + secret + " (id INT);\n",
		},
		{
			name:   "mixed goose and dbmate directives under auto",
			format: MigrationFormatAuto,
			sql:    "-- +goose Up\nSELECT 1;\n-- migrate:down\nDROP TABLE t;\n",
		},
		{
			name:   "dbmate directive under explicit goose format",
			format: MigrationFormatGoose,
			sql:    "-- migrate:up\nSELECT 1;\n",
		},
		{
			name:   "goose directive under explicit dbmate format",
			format: MigrationFormatDbmate,
			sql:    "-- +goose Up\nSELECT 1;\n",
		},
		{
			name:   "explicit dbmate format without migrate:up",
			format: MigrationFormatDbmate,
			sql:    "CREATE TABLE " + secret + " (id INT);\n",
		},
		{
			name:   "misspelled migrate:dwon",
			format: MigrationFormatAuto,
			sql:    "-- migrate:up\nSELECT 1;\n-- migrate:dwon " + secret + "\nDROP TABLE t;\n",
		},
		{
			name:   "bare migrate: directive",
			format: MigrationFormatAuto,
			sql:    "-- migrate:\nSELECT 1;\n",
		},
		{
			name:   "unsupported dbmate option",
			format: MigrationFormatAuto,
			sql:    "-- migrate:up transaction:" + secret + "\nSELECT 1;\n",
		},
		{
			name:   "duplicate migrate:up",
			format: MigrationFormatAuto,
			sql:    "-- migrate:up\nSELECT 1;\n-- migrate:up\nSELECT 2;\n",
		},
		{
			name:   "migrate:down before migrate:up",
			format: MigrationFormatAuto,
			sql:    "-- migrate:down\nDROP TABLE t;\n-- migrate:up\nSELECT 1;\n",
		},
		{
			name:   "executable SQL before migrate:up",
			format: MigrationFormatAuto,
			sql:    "DROP TABLE " + secret + ";\n-- migrate:up\nSELECT 1;\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, errSingle := AuditSQL(context.Background(), Request{
				SQL:             tc.sql,
				Dialect:         spec.DialectMySQL,
				MigrationFormat: tc.format,
			})
			if !errors.Is(errSingle, ErrMalformedMigrationDirective) {
				t.Fatalf("single AuditSQL err = %v, want ErrMalformedMigrationDirective", errSingle)
			}
			if strings.Contains(errSingle.Error(), secret) {
				t.Fatalf("single error leaked payload %q: %v", secret, errSingle)
			}

			_, errMulti := AuditSQL(context.Background(), Request{
				Files:           []SourceFile{{Path: "bad_migration.sql", SQL: tc.sql}},
				Dialect:         spec.DialectMySQL,
				MigrationFormat: tc.format,
			})
			if !errors.Is(errMulti, ErrMalformedMigrationDirective) {
				t.Fatalf("multi AuditSQL err = %v, want ErrMalformedMigrationDirective", errMulti)
			}
			if !strings.Contains(errMulti.Error(), "bad_migration.sql") {
				t.Fatalf("multi error should attribute file path, got %v", errMulti)
			}
			if strings.Contains(errMulti.Error(), secret) {
				t.Fatalf("multi error leaked payload %q: %v", secret, errMulti)
			}
		})
	}
}
