//go:build postgresql

package cli

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestPostgreSQLAuditGitDiffNumericOrderedGooseChain(t *testing.T) {
	repo := initTestGitRepo(t)
	migDir := filepath.Join(repo, "migrations")

	// Commit 1 (main): mixed 4-digit and 5-digit PostgreSQL Goose migrations.
	// Under lexical sorting, 00009_func.sql would execute before 0001_init.sql and 0008_drop_email.sql,
	// setting allColumnDepRisk ahead of the column drop. Under --sort numeric, 1 -> 8 -> 9 replays in
	// true chronological order so PR migration 00010 sees email proven absent.
	writeAuditSource(t, migDir, "0001_init.sql",
		"-- +goose Up\n"+
			"CREATE TABLE accounts (\n"+
			"  id BIGINT PRIMARY KEY,\n"+
			"  email TEXT NOT NULL,\n"+
			"  handle TEXT NOT NULL\n"+
			");\n"+
			"DELETE FROM accounts;\n"+
			"-- +goose Down\n"+
			"DROP TABLE IF EXISTS accounts;\n")
	writeAuditSource(t, migDir, "0008_drop_email.sql",
		"-- +goose Up\n"+
			"ALTER TABLE accounts DROP COLUMN email;\n"+
			"-- +goose Down\n"+
			"ALTER TABLE accounts ADD COLUMN email TEXT;\n")
	writeAuditSource(t, migDir, "00009_func.sql",
		"-- +goose Up\n"+
			"-- +goose StatementBegin\n"+
			"CREATE OR REPLACE FUNCTION touch_account() RETURNS TRIGGER AS $$\n"+
			"BEGIN\n"+
			"  -- -- +goose Down inside dollar-quoted body must stay inert\n"+
			"  RETURN NEW;\n"+
			"END;\n"+
			"$$ LANGUAGE plpgsql;\n"+
			"-- +goose StatementEnd\n"+
			"-- +goose Down\n"+
			"DROP FUNCTION IF EXISTS touch_account();\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "baseline pg goose migrations")

	// Commit 2 (PR): 00010_index_removed_email.sql attempts to index the dropped email column on physical line 3.
	gitExec(t, repo, "checkout", "-b", "pr-branch")
	f10 := writeAuditSource(t, migDir, "00010_index_removed_email.sql",
		"-- +goose NO TRANSACTION\n"+
			"-- +goose Up\n"+
			"CREATE INDEX CONCURRENTLY idx_accounts_email ON accounts (email);\n"+
			"-- +goose Down\n"+
			"DROP INDEX CONCURRENTLY IF EXISTS idx_accounts_email;\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "pr migration indexing dropped email")

	res := readMultiFileJSON(t, exitAudit,
		"--dialect", "postgresql",
		"--dir", migDir,
		"--sort", "numeric",
		"--order", "ordered",
		"--git-diff", "main...pr-branch",
		"--fail-on", "blocker",
	)
	if res.Verdict != report.VerdictReject || res.Context.FileCount != 1 || len(res.Files) != 1 || res.Files[0].Path != f10 {
		t.Fatalf("unexpected PostgreSQL git-diff ordered result: %+v", res)
	}
	if len(res.Statements) != 1 || res.Statements[0].Line != 3 {
		t.Fatalf("expected 1 target statement at physical line 3, got %+v", res.Statements)
	}
	foundMissingCol := slices.ContainsFunc(res.Statements[0].Findings, func(f rule.Finding) bool {
		return f.RuleID == "ddl.create_index.columns.exists.require" &&
			f.Location != nil && f.Location.File == f10 && f.Location.Line == 3
	})
	if !foundMissingCol {
		t.Fatalf("expected ddl.create_index.columns.exists.require at %s:3, got %+v", f10, res.Statements[0].Findings)
	}
}
