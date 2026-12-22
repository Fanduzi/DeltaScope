package deltascope_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

func TestPublicAuditMigrationFormatContract(t *testing.T) {
	t.Parallel()

	gooseSQL := "-- prelude comment\n" +
		"-- +goose Up\n" +
		"-- +goose StatementBegin\n" +
		"CREATE TABLE accounts (\n" +
		"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',\n" +
		"  PRIMARY KEY (id)\n" +
		") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='accounts';\n" +
		"-- +goose StatementEnd\n" +
		"DELETE FROM accounts;\n" +
		"-- +goose Down\n" +
		"DROP TABLE accounts;\n"

	for _, format := range []deltascope.MigrationFormat{"", deltascope.MigrationFormatAuto, deltascope.MigrationFormatGoose} {
		res, err := deltascope.Audit(context.Background(), deltascope.Request{
			SQL:             gooseSQL,
			Dialect:         deltascope.DialectMySQL,
			Preset:          "safety",
			MigrationFormat: format,
		})
		if err != nil {
			t.Fatalf("Audit(format=%q): %v", format, err)
		}
		if res.Summary.Statements != 2 || res.Summary.Blockers != 1 {
			t.Fatalf("format=%q summary=%+v, want 2 statements and 1 blocker", format, res.Summary)
		}
		if len(res.Statements[1].Findings) != 1 || res.Statements[1].Findings[0].Location == nil || res.Statements[1].Findings[0].Location.Line != 9 {
			t.Fatalf("format=%q expected DELETE finding at line 9, got %+v", format, res.Statements[1].Findings)
		}
	}

	noneRes, err := deltascope.Audit(context.Background(), deltascope.Request{
		SQL:             gooseSQL,
		Dialect:         deltascope.DialectMySQL,
		Preset:          "safety",
		MigrationFormat: deltascope.MigrationFormatNone,
	})
	if err != nil {
		t.Fatalf("Audit(none): %v", err)
	}
	if noneRes.Summary.Statements != 3 {
		t.Fatalf("expected 3 statements (including Down DROP TABLE) under MigrationFormatNone, got %d", noneRes.Summary.Statements)
	}

	_, err = deltascope.Audit(context.Background(), deltascope.Request{
		SQL:             "SELECT 1;",
		Dialect:         deltascope.DialectMySQL,
		MigrationFormat: deltascope.MigrationFormat("flyway"),
	})
	if !errors.Is(err, deltascope.ErrInvalidMigrationFormat) {
		t.Fatalf("expected ErrInvalidMigrationFormat, got %v", err)
	}

	const secret = "SDK_DIRECTIVE_SECRET_908"
	_, err = deltascope.Audit(context.Background(), deltascope.Request{
		SQL:             "-- migrate:up\nSELECT 1;\n-- migrate:dwon " + secret + "\nDROP TABLE accounts;\n",
		Dialect:         deltascope.DialectMySQL,
		MigrationFormat: deltascope.MigrationFormatDbmate,
	})
	if !errors.Is(err, deltascope.ErrMalformedMigrationDirective) {
		t.Fatalf("expected ErrMalformedMigrationDirective, got %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("SDK error leaked directive payload: %v", err)
	}
}
