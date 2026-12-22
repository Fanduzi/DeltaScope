package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIAuditMigrationFormatFlagAndExitContracts(t *testing.T) {
	t.Parallel()

	t.Run("goose file audit preserves exact 1-based line numbers across JSON and GitHub Actions while masking Down", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		migPath := filepath.Join(dir, "0001_init.sql")
		sql := "-- prelude header\n" +
			"-- +goose Up\n" +
			"-- +goose StatementBegin\n" +
			"CREATE TABLE accounts (\n" +
			"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id',\n" +
			"  PRIMARY KEY (id)\n" +
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='accounts';\n" +
			"-- +goose StatementEnd\n" +
			"\n" +
			"DELETE FROM accounts;\n" +
			"-- +goose Down\n" +
			"DROP TABLE accounts;\n"
		if err := os.WriteFile(migPath, []byte(sql), 0o600); err != nil {
			t.Fatalf("write migration: %v", err)
		}

		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit",
			"--file", migPath,
			"--order", "ordered",
			"--dialect", "mysql",
			"--preset", "safety",
			"--migration-format", "goose",
			"--format", "json",
			"--fail-on", "none",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("exit = %d, want 0 (stderr=%s)", code, stderr.String())
		}

		var payload struct {
			Verdict string `json:"verdict"`
			Summary struct {
				Statements int `json:"statements"`
				Blockers   int `json:"blockers"`
			} `json:"summary"`
			Statements []struct {
				Line     int `json:"line"`
				Findings []struct {
					RuleID   string `json:"rule_id"`
					Location struct {
						File string `json:"file"`
						Line int    `json:"line"`
					} `json:"location"`
				} `json:"findings"`
			} `json:"statements"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			t.Fatalf("decode JSON: %v (stdout=%s)", err, stdout.String())
		}
		if payload.Summary.Statements != 2 || payload.Summary.Blockers != 1 {
			t.Fatalf("unexpected summary: %+v", payload.Summary)
		}
		if payload.Statements[0].Line != 4 || payload.Statements[1].Line != 10 {
			t.Fatalf("statement lines = [%d, %d], want [4, 10]", payload.Statements[0].Line, payload.Statements[1].Line)
		}
		if payload.Statements[1].Findings[0].Location.Line != 10 {
			t.Fatalf("finding line = %d, want 10", payload.Statements[1].Findings[0].Location.Line)
		}

		// GitHub Actions annotation carries exact line=10
		var ghaOut, ghaErr bytes.Buffer
		ghaCode := Execute(context.Background(), []string{
			"audit",
			"--file", migPath,
			"--dialect", "mysql",
			"--preset", "safety",
			"--format", "github-actions",
			"--fail-on", "none",
		}, strings.NewReader(""), &ghaOut, &ghaErr)
		if ghaCode != 0 {
			t.Fatalf("github-actions exit = %d, stderr=%s", ghaCode, ghaErr.String())
		}
		if !strings.Contains(ghaOut.String(), "line=10") {
			t.Fatalf("expected line=10 in github-actions annotation, got %q", ghaOut.String())
		}

		// --migration-format none audits Down's DROP TABLE as well (3 statements)
		var noneOut, noneErr bytes.Buffer
		noneCode := Execute(context.Background(), []string{
			"audit",
			"--file", migPath,
			"--dialect", "mysql",
			"--preset", "safety",
			"--migration-format", "none",
			"--format", "json",
			"--fail-on", "none",
		}, strings.NewReader(""), &noneOut, &noneErr)
		if noneCode != 0 {
			t.Fatalf("none exit = %d, stderr=%s", noneCode, noneErr.String())
		}
		if err := json.Unmarshal(noneOut.Bytes(), &payload); err != nil {
			t.Fatalf("decode none JSON: %v", err)
		}
		if payload.Summary.Statements != 3 {
			t.Fatalf("Statements under --migration-format none = %d, want 3", payload.Summary.Statements)
		}
	})

	t.Run("invalid --migration-format exits 2 before reading stdin or opening connection", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit",
			"--migration-format", "flyway",
			"--host", "127.0.0.1",
			"--port", "1",
			"--user", "root",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser {
			t.Fatalf("exit = %d, want %d (stderr=%s)", code, exitUser, stderr.String())
		}
		if !strings.Contains(stderr.String(), "migration_format") {
			t.Fatalf("unexpected stderr: %q", stderr.String())
		}
	})

	t.Run("malformed directive exits 2 without leaking secret payload", func(t *testing.T) {
		t.Parallel()
		const secret = "CLI_DIRECTIVE_SECRET_774"
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit",
			"--sql", "-- +goose Up\nSELECT 1;\n-- +goose Dwon " + secret + "\nDROP TABLE users;\n",
			"--dialect", "mysql",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser {
			t.Fatalf("exit = %d, want %d (stderr=%s)", code, exitUser, stderr.String())
		}
		if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
			t.Fatalf("CLI output leaked directive payload")
		}
	})

	t.Run("query-access analyze rejects --migration-format as audit-only flag", func(t *testing.T) {
		t.Parallel()
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"query-access", "analyze",
			"--sql", "SELECT 1",
			"--migration-format", "goose",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitQueryAccessUsageError {
			t.Fatalf("query-access exit = %d, want %d", code, exitQueryAccessUsageError)
		}
	})
}
