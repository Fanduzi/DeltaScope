package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}
	repo := t.TempDir()
	gitExec(t, repo, "init", "-b", "main")
	gitExec(t, repo, "config", "user.email", "deltascope-test@example.com")
	gitExec(t, repo, "config", "user.name", "DeltaScope Test")
	gitExec(t, repo, "config", "commit.gpgsign", "false")
	return repo
}

func gitExec(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestAuditSortLexicalAndNumeric(t *testing.T) {
	dir := t.TempDir()
	f1 := writeAuditSource(t, dir, "0001_init.sql",
		"CREATE TABLE users (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(20) NOT NULL) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;")
	f8 := writeAuditSource(t, dir, "0008_widen.sql",
		"ALTER TABLE users MODIFY COLUMN name VARCHAR(30) NOT NULL;")
	f9 := writeAuditSource(t, dir, "00009_shrink.sql",
		"ALTER TABLE users MODIFY COLUMN name VARCHAR(15) NOT NULL;")
	f10 := writeAuditSource(t, dir, "00010_index.sql",
		"CREATE INDEX idx_users_name ON users (name);")
	fHuge := writeAuditSource(t, dir, "99999999999999999999999_overflow.sql", "SELECT 1;")
	fSeed := writeAuditSource(t, dir, "seed.sql", "SELECT 1;")

	t.Run("default lexical order places 5-digit prefixes before 4-digit prefixes", func(t *testing.T) {
		res := readMultiFileJSON(t, exitOK, "--dir", dir, "--order", "ordered", "--fail-on", "none")
		gotPaths := make([]string, len(res.Files))
		for i, f := range res.Files {
			gotPaths[i] = f.Path
		}
		wantLexical := []string{f9, f10, f1, f8, fHuge, fSeed}
		if !slices.Equal(gotPaths, wantLexical) {
			t.Fatalf("lexical order mismatch:\ngot  %v\nwant %v", gotPaths, wantLexical)
		}
	})

	t.Run("numeric order sorts mixed-width prefixes chronologically and resolves prospective shrink", func(t *testing.T) {
		for _, selector := range [][]string{
			{"--dir", dir},
			{"--glob", filepath.Join(dir, "*.sql")},
		} {
			args := append(append([]string(nil), selector...), "--sort", "numeric", "--order", "ordered", "--fail-on", "blocker")
			res := readMultiFileJSON(t, exitAudit, args...)
			gotPaths := make([]string, len(res.Files))
			for i, f := range res.Files {
				gotPaths[i] = f.Path
			}
			wantNumeric := []string{f1, f8, f9, f10, fHuge, fSeed}
			if !slices.Equal(gotPaths, wantNumeric) {
				t.Fatalf("numeric order mismatch for %v:\ngot  %v\nwant %v", selector, gotPaths, wantNumeric)
			}
			foundShrink := slices.ContainsFunc(res.Statements[2].Findings, func(f rule.Finding) bool {
				return f.RuleID == "ddl.alter.modify_column.compatibility.require" &&
					f.Metadata["source_length"] == float64(30) &&
					f.Metadata["target_length"] == float64(15) &&
					f.Location != nil && f.Location.File == f9
			})
			if !foundShrink {
				t.Fatalf("expected prospective shrink blocker on 00009_shrink.sql, got %+v", res.Statements[2])
			}
		}
	})

	t.Run("explicit --file preserves caller order even with --sort numeric", func(t *testing.T) {
		res := readMultiFileJSON(t, exitOK, "--file", f10, "--file", f1, "--sort", "numeric", "--fail-on", "none")
		if len(res.Files) != 2 || res.Files[0].Path != f10 || res.Files[1].Path != f1 {
			t.Fatalf("explicit --file order was not preserved: %+v", res.Files)
		}
	})
}

func TestComparePathsNumericTotalOrderTransitivity(t *testing.T) {
	sample := []string{
		"migrations/seed.sql",
		"migrations/999999999999999999999999_overflow.sql",
		"migrations/00010_ten.sql",
		"migrations/00009_nine.sql",
		"migrations/0008_eight.sql",
		"migrations/0001_one_b.sql",
		"migrations/00001_one_a.sql",
		"migrations/1.up.sql",
		"alpha/002_second.sql",
		"alpha/10_tenth.sql",
	}
	sorted := append([]string(nil), sample...)
	sortPathsWithMode(sorted, auditSortNumeric)

	for i := 0; i < len(sorted); i++ {
		if comparePathsNumeric(sorted[i], sorted[i]) != 0 {
			t.Fatalf("irreflexive failure on %q", sorted[i])
		}
		for j := i + 1; j < len(sorted); j++ {
			if comparePathsNumeric(sorted[i], sorted[j]) >= 0 {
				t.Fatalf("order violation: %q should precede %q", sorted[i], sorted[j])
			}
			if comparePathsNumeric(sorted[j], sorted[i]) <= 0 {
				t.Fatalf("antisymmetry violation between %q and %q", sorted[i], sorted[j])
			}
		}
	}
}

func TestAuditGitDiffRealRepository(t *testing.T) {
	repo := initTestGitRepo(t)
	migDir := filepath.Join(repo, "migrations")

	// Commit 1 on main: baseline Goose migrations (including historical blocker + widen to 30),
	// a file to be deleted, a file to be renamed, and an unrelated SQL file outside migrations/.
	f1 := writeAuditSource(t, migDir, "0001_init.sql",
		"-- +goose Up\n"+
			"CREATE TABLE users (\n"+
			"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'pk',\n"+
			"  name VARCHAR(20) NOT NULL COMMENT 'name'\n"+
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='users';\n"+
			"DELETE FROM users;\n"+
			"ALTER TABLE users MODIFY COLUMN name VARCHAR(30) NOT NULL COMMENT 'widened';\n"+
			"-- +goose Down\n"+
			"DROP TABLE users;\n")
	writeAuditSource(t, migDir, "0008_to_delete.sql",
		"-- +goose Up\nSELECT 1;\n-- +goose Down\n")
	writeAuditSource(t, migDir, "0008_to_rename.sql",
		"-- +goose Up\nALTER TABLE users ADD COLUMN nick VARCHAR(32) NOT NULL COMMENT 'nick';\n-- +goose Down\n")
	writeAuditSource(t, filepath.Join(repo, "other"), "0001_other.sql",
		"CREATE TABLE audit_meta (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;")

	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "initial baseline migrations")

	// Feature branch PR commit: delete one SQL file, rename+modify another with spaces in name,
	// and add 00010_shrink.sql shrinking users.name from 30 -> 15 on physical line 4.
	gitExec(t, repo, "checkout", "-b", "feature")
	gitExec(t, repo, "rm", filepath.Join("migrations", "0008_to_delete.sql"))
	renamedRel := filepath.Join("migrations", "00009_renamed with space.sql")
	gitExec(t, repo, "mv", filepath.Join("migrations", "0008_to_rename.sql"), renamedRel)
	f9 := writeAuditSource(t, repo, renamedRel,
		"-- +goose Up\n"+
			"ALTER TABLE users ADD COLUMN nick VARCHAR(32) NOT NULL COMMENT 'nick';\n"+
			"-- +goose Down\n"+
			"ALTER TABLE users DROP COLUMN nick;\n")
	f10 := writeAuditSource(t, migDir, "00010_shrink.sql",
		"-- header comment\n"+
			"-- +goose Up\n"+
			"\n"+
			"ALTER TABLE users MODIFY COLUMN name VARCHAR(15) NOT NULL COMMENT 'shrunk';\n"+
			"-- +goose Down\n"+
			"DROP TABLE users;\n")

	gitExec(t, repo, "add", "-A")
	gitExec(t, repo, "commit", "-m", "feature migrations")

	t.Run("ordered git-diff with external --dir replays baseline without emitting baseline findings", func(t *testing.T) {
		res := readMultiFileJSON(t, exitAudit,
			"--dir", migDir,
			"--sort", "numeric",
			"--order", "ordered",
			"--git-diff", "main...feature",
			"--fail-on", "blocker",
		)
		if res.Context.Order != "ordered" || res.Context.FileCount != 2 || len(res.Files) != 2 {
			t.Fatalf("expected 2 changed target files, got context=%+v files=%+v", res.Context, res.Files)
		}
		if res.Files[0].Path != f9 || res.Files[1].Path != f10 {
			t.Fatalf("unexpected target file paths: %+v", res.Files)
		}
		if len(res.Statements) != 2 {
			t.Fatalf("expected 2 target statements, got %d", len(res.Statements))
		}
		for _, stmt := range res.Statements {
			if stmt.File == f1 {
				t.Fatalf("baseline statement leaked into report: %+v", stmt)
			}
			for _, finding := range stmt.Findings {
				if finding.RuleID == "dml.where.require" || finding.RuleID == "ddl.table.drop.forbid" {
					t.Fatalf("historical baseline or Down finding leaked: %+v", finding)
				}
			}
		}

		// Target statement 1 (in 00010_shrink.sql at physical line 4) must see source_length=30 from baseline 0001_init.sql.
		foundShrink := slices.ContainsFunc(res.Statements[1].Findings, func(f rule.Finding) bool {
			return f.RuleID == "ddl.alter.modify_column.compatibility.require" &&
				f.Metadata["source_length"] == float64(30) &&
				f.Metadata["target_length"] == float64(15) &&
				f.Location != nil && f.Location.File == f10 && f.Location.Line == 4
		})
		if !foundShrink {
			t.Fatalf("expected prospective shrink blocker at %s:4, got %+v", f10, res.Statements[1])
		}

		// Cross-file merge rule must still fire between the two changed PR files (f9 and f10),
		// never referencing baseline f1.
		for _, gf := range res.GlobalFindings {
			if gf.Location != nil && gf.Location.File == f1 {
				t.Fatalf("global finding referenced baseline file %s: %+v", f1, gf)
			}
		}
	})

	t.Run("independent git-diff audits only changed files without baseline state", func(t *testing.T) {
		res := readMultiFileJSON(t, exitOK,
			"--dir", migDir,
			"--sort", "numeric",
			"--order", "independent",
			"--git-diff", "HEAD~1..HEAD",
			"--fail-on", "blocker",
		)
		if res.Context.Order != "independent" || res.Context.FileCount != 2 || len(res.Files) != 2 {
			t.Fatalf("unexpected independent context/files: %+v %+v", res.Context, res.Files)
		}
		hasShrink := slices.ContainsFunc(res.Statements[1].Findings, func(f rule.Finding) bool {
			return f.RuleID == "ddl.alter.modify_column.compatibility.require"
		})
		if hasShrink {
			t.Fatalf("independent mode must not carry baseline state: %+v", res.Statements[1].Findings)
		}
	})

	t.Run("bare git-diff from worktree root discovers repo SQL files with relative paths", func(t *testing.T) {
		t.Chdir(repo)
		for _, order := range []string{"independent", "ordered"} {
			wantExit := exitOK
			if order == "ordered" {
				wantExit = exitAudit
			}
			res := readMultiFileJSON(t, wantExit,
				"--sort", "numeric",
				"--order", order,
				"--git-diff", "main...feature",
				"--fail-on", "blocker",
			)
			if len(res.Files) != 2 ||
				res.Files[0].Path != filepath.Join("migrations", "00009_renamed with space.sql") ||
				res.Files[1].Path != filepath.Join("migrations", "00010_shrink.sql") {
				t.Fatalf("bare git-diff (%s) unexpected relative file paths: %+v", order, res.Files)
			}
		}
	})

	t.Run("selector intersection with unchanged files produces clean 0-statement pass", func(t *testing.T) {
		res := readMultiFileJSON(t, exitOK,
			"--file", f1,
			"--git-diff", "main...feature",
		)
		if res.Verdict != report.VerdictPass || res.Coverage.Status != report.CoverageComplete ||
			res.Summary.Statements != 0 || len(res.Files) != 0 || res.Context.FileCount != 0 {
			t.Fatalf("expected 0-statement pass on empty intersection, got %+v", res)
		}

		resGlob := readMultiFileJSON(t, exitOK,
			"--glob", filepath.Join(repo, "other", "*.sql"),
			"--order", "ordered",
			"--git-diff", "main...feature",
		)
		if resGlob.Verdict != report.VerdictPass || resGlob.Summary.Statements != 0 {
			t.Fatalf("expected 0-statement pass on unchanged glob intersection, got %+v", resGlob)
		}
	})
}

func TestAuditGitDiffZeroChangedFilesExitsZeroAcrossAllFormats(t *testing.T) {
	repo := initTestGitRepo(t)
	writeAuditSource(t, filepath.Join(repo, "migrations"), "0001_init.sql",
		"CREATE TABLE t (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;")
	writeAuditSource(t, repo, "README.md", "# v1\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "init")

	// Commit 2 touches only non-SQL files.
	writeAuditSource(t, repo, "README.md", "# v2 docs update\n")
	writeAuditSource(t, filepath.Join(repo, "internal"), "app.go", "package internal\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "docs and go code only")

	t.Chdir(repo)

	for _, order := range []string{"independent", "ordered"} {
		for _, format := range []string{"json", "markdown", "github-actions", "github-summary", "sarif", "gitlab-codequality"} {
			t.Run(order+"/"+format, func(t *testing.T) {
				out := runMultiFileAudit(t, exitOK, "--order", order, "--git-diff", "HEAD~1..HEAD", "--format", format)
				switch format {
				case "json":
					parsed := decodeAuditOutput[multiFileJSON](t, out)
					if parsed.Verdict != report.VerdictPass || parsed.Coverage.Status != report.CoverageComplete ||
						parsed.Summary.Statements != 0 || parsed.FailOnTriggered || parsed.Context.Order != order || parsed.Context.FileCount != 0 {
						t.Fatalf("unexpected zero-file JSON payload: %+v", parsed)
					}
				case "markdown":
					if !strings.Contains(out, "Verdict: `pass`") || !strings.Contains(out, "- Files: 0") || !strings.Contains(out, "- Statements: 0") {
						t.Fatalf("unexpected zero-file Markdown output:\n%s", out)
					}
				case "github-actions":
					if strings.TrimSpace(out) != "" {
						t.Fatalf("expected empty github-actions annotations on zero changed SQL files, got %q", out)
					}
				case "github-summary":
					if !strings.Contains(out, "Verdict: PASS") || !strings.Contains(out, "No findings.") {
						t.Fatalf("unexpected github-summary output:\n%s", out)
					}
				case "sarif":
					var doc struct {
						Version string `json:"version"`
						Runs    []struct {
							Results []any `json:"results"`
						} `json:"runs"`
					}
					if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Version != "2.1.0" || len(doc.Runs) != 1 || len(doc.Runs[0].Results) != 0 {
						t.Fatalf("unexpected zero-file SARIF output: err=%v out=%s", err, out)
					}
				case "gitlab-codequality":
					if strings.TrimSpace(out) != "[]" {
						t.Fatalf("expected [] for gitlab-codequality, got %q", out)
					}
				}
			})
		}

		t.Run(order+"/quiet", func(t *testing.T) {
			out := runMultiFileAudit(t, exitOK, "--order", order, "--git-diff", "HEAD~1..HEAD", "--quiet")
			if strings.TrimSpace(out) != "pass" {
				t.Fatalf("expected quiet 'pass', got %q", out)
			}
		})
	}

	t.Run("preflight flag validation still fails closed with exit 2 when zero SQL files changed", func(t *testing.T) {
		for _, badArgs := range [][]string{
			{"--dialect", "oracle", "--git-diff", "HEAD~1..HEAD"},
			{"--target-version", "not-a-semver", "--git-diff", "HEAD~1..HEAD"},
			{"--preset", "nonexistent", "--git-diff", "HEAD~1..HEAD"},
			{"--migration-format", "flyway", "--git-diff", "HEAD~1..HEAD"},
		} {
			var out, stderr strings.Builder
			code := Execute(t.Context(), append([]string{"audit"}, badArgs...), strings.NewReader(""), &out, &stderr)
			if code != exitUser || out.Len() != 0 {
				t.Fatalf("args %v: expected exit 2 with empty stdout, got exit=%d stdout=%q stderr=%q",
					badArgs, code, out.String(), stderr.String())
			}
		}
	})
}

func TestAuditSortAndGitDiffRejectInvalidInputs(t *testing.T) {
	repo := initTestGitRepo(t)
	validSQL := writeAuditSource(t, repo, "0001_init.sql", "SELECT 1;")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "initial")

	outsideDir := t.TempDir()
	outsideFile := writeAuditSource(t, outsideDir, "outside.sql", "SELECT 1;")

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"invalid sort value", []string{"--dir", repo, "--sort", "natural"}, "invalid --sort"},
		{"sort with stdin", []string{"--sort", "numeric"}, "--sort requires --file, --dir, --glob, or --git-diff"},
		{"sort with inline sql", []string{"--sql", "SELECT 1;", "--sort", "numeric"}, "--sort requires --file, --dir, --glob, or --git-diff"},
		{"git-diff with inline sql", []string{"--sql", "SELECT 1;", "--git-diff", "HEAD"}, "--sql cannot be combined with --git-diff"},
		{"empty git-diff range", []string{"--dir", repo, "--git-diff", "   "}, "--git-diff requires a revision range"},
		{"dash-prefixed git-diff flag injection", []string{"--dir", repo, "--git-diff", "--output=/tmp/injected"}, "must not start with '-'"},
		{"short-dash git-diff flag injection", []string{"--dir", repo, "--git-diff", "-p"}, "must not start with '-'"},
		{"newline in git-diff range", []string{"--dir", repo, "--git-diff", "HEAD\n--stat"}, "contains control characters"},
		{"bad git revision range", []string{"--dir", repo, "--git-diff", "nonexistent_ref_secret_marker..HEAD"}, "invalid or unresolvable git revision range"},
		{"target outside git worktree", []string{"--dir", outsideDir, "--git-diff", "HEAD"}, "not inside a git worktree"},
		{"mixed worktree and outside file", []string{"--file", validSQL, "--file", outsideFile, "--git-diff", "HEAD"}, "same git worktree"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr strings.Builder
			code := Execute(t.Context(), append([]string{"audit"}, tc.args...), strings.NewReader("SELECT 1;"), &out, &stderr)
			if code != exitUser || out.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit=%d stdout=%q stderr=%q, want substring %q", code, out.String(), stderr.String(), tc.want)
			}
			if strings.Contains(stderr.String(), "nonexistent_ref_secret_marker") {
				t.Fatalf("raw git revision payload leaked into bounded error: %q", stderr.String())
			}
		})
	}

	t.Run("missing git executable maps to bounded exit 2 and cancellation maps to exit 3", func(t *testing.T) {
		prev := runGitCommand
		t.Cleanup(func() { runGitCommand = prev })

		runGitCommand = func(context.Context, string, ...string) ([]byte, error) {
			return nil, exec.ErrNotFound
		}
		var out, stderr strings.Builder
		code := Execute(t.Context(), []string{"audit", "--dir", repo, "--git-diff", "HEAD"}, strings.NewReader(""), &out, &stderr)
		if code != exitUser || !strings.Contains(stderr.String(), "git executable not found") {
			t.Fatalf("expected bounded git-not-found exit 2, got code=%d stderr=%q", code, stderr.String())
		}

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		runGitCommand = func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
			return nil, errors.New("killed")
		}
		out.Reset()
		stderr.Reset()
		code = Execute(ctx, []string{"audit", "--dir", repo, "--git-diff", "HEAD"}, strings.NewReader(""), &out, &stderr)
		if code != exitInternal {
			t.Fatalf("expected exit 3 on cancelled context, got code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("query-access rejects audit-only --sort and --git-diff flags", func(t *testing.T) {
		for _, flag := range []string{"--sort", "--git-diff"} {
			var out, stderr strings.Builder
			code := Execute(t.Context(), []string{"query-access", "analyze", "--sql", "SELECT 1;", flag, "numeric"}, strings.NewReader(""), &out, &stderr)
			if code != exitInternal || out.Len() != 0 || !strings.Contains(stderr.String(), "unknown flag: "+flag) {
				t.Fatalf("query-access accepted %s: exit=%d stdout=%q stderr=%q", flag, code, out.String(), stderr.String())
			}
		}
	})
}
