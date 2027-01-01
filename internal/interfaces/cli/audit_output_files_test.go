// Package cli verifies multi-format --output-file behavior for deltascope audit.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
)

var allAuditFormats = []string{
	"markdown",
	"json",
	"github-actions",
	"github-summary",
	"sarif",
	"gitlab-codequality",
}

func runAuditWithCapture(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Execute(t.Context(), append([]string{"audit"}, args...), strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestAuditOutputFileSingleAndMultiFormatByteEquality(t *testing.T) {
	dir := t.TempDir()
	sqlFile := writeAuditSource(t, dir, "001_changes.sql",
		"CREATE TABLE users (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY, name VARCHAR(32) NOT NULL);\n"+
			"DELETE FROM users;\n")

	t.Run("single output file matches direct format output byte-for-byte", func(t *testing.T) {
		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "report,v1=final.sarif")

		code, stdout, stderr := runAuditWithCapture(t,
			"--dialect", "mysql",
			"--file", sqlFile,
			"--format", "markdown",
			"--output-file", "sarif="+sarifPath,
		)
		if code != exitAudit || stderr != "" {
			t.Fatalf("exit=%d stderr=%q, want exit=%d with empty stderr", code, stderr, exitAudit)
		}

		directMDCode, directMD, directMDSterr := runAuditWithCapture(t,
			"--dialect", "mysql", "--file", sqlFile, "--format", "markdown",
		)
		if directMDCode != exitAudit || directMDSterr != "" {
			t.Fatalf("direct markdown exit=%d stderr=%q", directMDCode, directMDSterr)
		}
		if stdout != directMD {
			t.Fatalf("stdout mismatch with direct --format markdown")
		}

		directSARIFCode, directSARIF, directSARIFSterr := runAuditWithCapture(t,
			"--dialect", "mysql", "--file", sqlFile, "--format", "sarif",
		)
		if directSARIFCode != exitAudit || directSARIFSterr != "" {
			t.Fatalf("direct sarif exit=%d stderr=%q", directSARIFCode, directSARIFSterr)
		}

		gotSARIF, err := os.ReadFile(sarifPath)
		if err != nil {
			t.Fatalf("read sarif output file: %v", err)
		}
		if !bytes.Equal(gotSARIF, []byte(directSARIF)) {
			t.Fatalf("sarif output-file differs from direct --format sarif:\ngot:\n%s\nwant:\n%s", string(gotSARIF), directSARIF)
		}

		assertSARIFDriverVersion(t, gotSARIF, resolvedVersion())
		assertNoTempOutputFiles(t, outDir)
	})

	t.Run("all six formats emitted in one run match direct format invocations byte-for-byte", func(t *testing.T) {
		outDir := t.TempDir()
		paths := make(map[string]string, len(allAuditFormats))
		args := []string{
			"--dialect", "mysql",
			"--file", sqlFile,
			"--format", "json",
			"--fail-on", "none",
			"--include-skipped-rules",
		}
		for _, format := range allAuditFormats {
			targetPath := filepath.Join(outDir, "out "+format+".txt")
			paths[format] = targetPath
			args = append(args, "--output-file", format+"="+targetPath)
		}
		// Pre-populate one target to verify atomic overwrite replaces existing files cleanly.
		if err := os.WriteFile(paths["sarif"], []byte("stale-content"), 0o600); err != nil {
			t.Fatal(err)
		}

		code, stdout, stderr := runAuditWithCapture(t, args...)
		if code != exitOK || stderr != "" {
			t.Fatalf("exit=%d stderr=%q, want exit=%d with empty stderr", code, stderr, exitOK)
		}

		for _, format := range allAuditFormats {
			directCode, directOut, directErr := runAuditWithCapture(t,
				"--dialect", "mysql",
				"--file", sqlFile,
				"--format", format,
				"--fail-on", "none",
				"--include-skipped-rules",
			)
			if directCode != exitOK || directErr != "" {
				t.Fatalf("direct %s failed: exit=%d stderr=%q", format, directCode, directErr)
			}
			gotBytes, err := os.ReadFile(paths[format])
			if err != nil {
				t.Fatalf("read %s output file: %v", format, err)
			}
			if !bytes.Equal(gotBytes, []byte(directOut)) {
				t.Fatalf("format %s mismatch:\ngot:\n%s\nwant:\n%s", format, string(gotBytes), directOut)
			}
			if format == "json" && stdout != directOut {
				t.Fatalf("stdout json differed from direct --format json")
			}
		}

		// Regression guard: json rendered on stdout first must not strip statement explanations
		// needed by markdown rendered afterward.
		mdBytes, err := os.ReadFile(paths["markdown"])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(mdBytes), "### Explanation") {
			t.Fatalf("expected markdown output file to retain statement explanations, got:\n%s", string(mdBytes))
		}
		assertNoTempOutputFiles(t, outDir)
	})

	t.Run("sarif output-file uses injected Version in tool.driver.version", func(t *testing.T) {
		prevVersion := Version
		Version = "v1.3.0"
		t.Cleanup(func() { Version = prevVersion })

		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "versioned.sarif")
		code, stdout, stderr := runAuditWithCapture(t,
			"--dialect", "mysql",
			"--file", sqlFile,
			"--format", "sarif",
			"--fail-on", "none",
			"--output-file", "sarif="+sarifPath,
		)
		if code != exitOK || stderr != "" {
			t.Fatalf("exit=%d stderr=%q", code, stderr)
		}
		gotSARIF, err := os.ReadFile(sarifPath)
		if err != nil {
			t.Fatal(err)
		}
		if stdout != string(gotSARIF) {
			t.Fatalf("stdout and output-file sarif differed")
		}
		assertSARIFDriverVersion(t, gotSARIF, "v1.3.0")
	})
}

func TestAuditOutputFileNotAffectedByQuiet(t *testing.T) {
	dir := t.TempDir()
	sqlFile := writeAuditSource(t, dir, "quiet.sql", "DELETE FROM users;\n")
	outDir := t.TempDir()

	mdPath := filepath.Join(outDir, "report.md")
	jsonPath := filepath.Join(outDir, "report.json")
	sarifPath := filepath.Join(outDir, "report.sarif")
	summaryPath := filepath.Join(outDir, "summary.md")

	code, stdout, stderr := runAuditWithCapture(t,
		"--quiet",
		"--dialect", "mysql",
		"--file", sqlFile,
		"--format", "markdown",
		"--output-file", "markdown="+mdPath,
		"--output-file", "json="+jsonPath,
		"--output-file", "sarif="+sarifPath,
		"--output-file", "github-summary="+summaryPath,
	)
	if code != exitAudit || stderr != "" {
		t.Fatalf("exit=%d stderr=%q, want exit=%d", code, stderr, exitAudit)
	}

	// Main stdout remains quiet.
	_, directQuiet, _ := runAuditWithCapture(t, "--quiet", "--dialect", "mysql", "--file", sqlFile, "--format", "markdown")
	if stdout != directQuiet {
		t.Fatalf("quiet stdout mismatch:\ngot:\n%s\nwant:\n%s", stdout, directQuiet)
	}
	if strings.Contains(stdout, "# DeltaScope Audit Result") {
		t.Fatalf("expected quiet stdout, got full markdown:\n%s", stdout)
	}

	// Every --output-file renders full non-quiet output matching direct --format calls.
	for format, targetPath := range map[string]string{
		"markdown":       mdPath,
		"json":           jsonPath,
		"sarif":          sarifPath,
		"github-summary": summaryPath,
	} {
		directCode, directOut, directErr := runAuditWithCapture(t, "--dialect", "mysql", "--file", sqlFile, "--format", format)
		if directCode != exitAudit || directErr != "" {
			t.Fatalf("direct %s failed: exit=%d stderr=%q", format, directCode, directErr)
		}
		got, err := os.ReadFile(targetPath)
		if err != nil {
			t.Fatalf("read %s: %v", targetPath, err)
		}
		if !bytes.Equal(got, []byte(directOut)) {
			t.Fatalf("--quiet affected --output-file %s:\ngot:\n%s\nwant:\n%s", format, string(got), directOut)
		}
	}
}

func TestAuditOutputFileMultiFileOrderedAndIndependent(t *testing.T) {
	dir := t.TempDir()
	writeAuditSource(t, dir, "0001_init.sql",
		"CREATE TABLE users (\n"+
			"  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT 'id',\n"+
			"  name VARCHAR(30) NOT NULL COMMENT 'name'\n"+
			") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='users';\n")
	writeAuditSource(t, dir, "0002_shrink.sql",
		"ALTER TABLE users MODIFY COLUMN name VARCHAR(15) NOT NULL COMMENT 'shrunk';\n")

	for _, tc := range []struct {
		order    string
		wantExit int
	}{
		{order: "ordered", wantExit: exitAudit},
		{order: "independent", wantExit: exitOK},
	} {
		t.Run(tc.order, func(t *testing.T) {
			outDir := t.TempDir()
			targets := map[string]string{
				"markdown":           filepath.Join(outDir, "report.md"),
				"github-actions":     filepath.Join(outDir, "annotations.txt"),
				"github-summary":     filepath.Join(outDir, "summary.md"),
				"sarif":              filepath.Join(outDir, "report.sarif"),
				"gitlab-codequality": filepath.Join(outDir, "codequality.json"),
			}

			args := []string{
				"--dialect", "mysql",
				"--dir", dir,
				"--sort", "numeric",
				"--order", tc.order,
				"--format", "json",
				"--fail-on", "blocker",
			}
			for _, format := range []string{"markdown", "github-actions", "github-summary", "sarif", "gitlab-codequality"} {
				args = append(args, "--output-file", format+"="+targets[format])
			}

			code, stdout, stderr := runAuditWithCapture(t, args...)
			if code != tc.wantExit || stderr != "" {
				t.Fatalf("order=%s exit=%d want=%d stderr=%q", tc.order, code, tc.wantExit, stderr)
			}

			directJSONCode, directJSON, _ := runAuditWithCapture(t,
				"--dialect", "mysql", "--dir", dir, "--sort", "numeric", "--order", tc.order, "--format", "json", "--fail-on", "blocker",
			)
			if directJSONCode != tc.wantExit || stdout != directJSON {
				t.Fatalf("order=%s stdout json mismatch", tc.order)
			}

			for format, path := range targets {
				directCode, directOut, directErr := runAuditWithCapture(t,
					"--dialect", "mysql", "--dir", dir, "--sort", "numeric", "--order", tc.order, "--format", format, "--fail-on", "blocker",
				)
				if directCode != tc.wantExit || directErr != "" {
					t.Fatalf("order=%s direct %s failed: exit=%d stderr=%q", tc.order, format, directCode, directErr)
				}
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("read %s: %v", path, err)
				}
				if !bytes.Equal(got, []byte(directOut)) {
					t.Fatalf("order=%s format=%s mismatch:\ngot:\n%s\nwant:\n%s", tc.order, format, string(got), directOut)
				}
			}
		})
	}
}

func TestAuditOutputFileGitDiffZeroChangedWritesAllFormats(t *testing.T) {
	repo := initTestGitRepo(t)
	writeAuditSource(t, filepath.Join(repo, "migrations"), "0001_init.sql",
		"CREATE TABLE t (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY) ENGINE=InnoDB;")
	writeAuditSource(t, repo, "README.md", "# v1\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "initial")

	writeAuditSource(t, repo, "README.md", "# v2\n")
	gitExec(t, repo, "add", ".")
	gitExec(t, repo, "commit", "-m", "docs only")

	t.Chdir(repo)

	for _, order := range []string{"independent", "ordered"} {
		t.Run(order, func(t *testing.T) {
			outDir := t.TempDir()
			targets := make(map[string]string, len(allAuditFormats))
			args := []string{
				"--quiet",
				"--order", order,
				"--git-diff", "HEAD~1..HEAD",
				"--format", "markdown",
			}
			for _, format := range allAuditFormats {
				p := filepath.Join(outDir, format+".out")
				targets[format] = p
				args = append(args, "--output-file", format+"="+p)
			}

			code, stdout, stderr := runAuditWithCapture(t, args...)
			if code != exitOK || stderr != "" {
				t.Fatalf("order=%s exit=%d stderr=%q", order, code, stderr)
			}
			if strings.TrimSpace(stdout) != "pass" {
				t.Fatalf("expected quiet pass on stdout, got %q", stdout)
			}

			// Validate SARIF empty schema and driver.version.
			sarifBytes, err := os.ReadFile(targets["sarif"])
			if err != nil {
				t.Fatalf("read sarif: %v", err)
			}
			var sarifDoc struct {
				Version string `json:"version"`
				Runs    []struct {
					Tool struct {
						Driver struct {
							Version string `json:"version"`
						} `json:"driver"`
					} `json:"tool"`
					Results []any `json:"results"`
				} `json:"runs"`
			}
			if err := json.Unmarshal(sarifBytes, &sarifDoc); err != nil {
				t.Fatalf("unmarshal zeroChanged sarif: %v\n%s", err, string(sarifBytes))
			}
			if sarifDoc.Version != "2.1.0" || len(sarifDoc.Runs) != 1 || sarifDoc.Runs[0].Results == nil || len(sarifDoc.Runs[0].Results) != 0 {
				t.Fatalf("unexpected zeroChanged sarif payload: %s", string(sarifBytes))
			}
			if sarifDoc.Runs[0].Tool.Driver.Version != resolvedVersion() {
				t.Fatalf("zeroChanged sarif driver.version = %q, want %q", sarifDoc.Runs[0].Tool.Driver.Version, resolvedVersion())
			}

			// Validate github-summary and github-actions and json.
			summaryBytes, err := os.ReadFile(targets["github-summary"])
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(summaryBytes), "Verdict: PASS") || !strings.Contains(string(summaryBytes), "No findings.") {
				t.Fatalf("unexpected zeroChanged github-summary:\n%s", string(summaryBytes))
			}
			gaBytes, err := os.ReadFile(targets["github-actions"])
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(string(gaBytes)) != "" {
				t.Fatalf("expected empty zeroChanged github-actions, got %q", string(gaBytes))
			}
			jsonBytes, err := os.ReadFile(targets["json"])
			if err != nil {
				t.Fatal(err)
			}
			parsed := decodeAuditOutput[multiFileJSON](t, string(jsonBytes))
			if parsed.Verdict != report.VerdictPass || parsed.Summary.Statements != 0 || parsed.Context.FileCount != 0 || parsed.Context.Order != order {
				t.Fatalf("unexpected zeroChanged json: %+v", parsed)
			}

			// Verify byte-for-byte equality with direct --format invocations for every format.
			for _, format := range allAuditFormats {
				directCode, directOut, directErr := runAuditWithCapture(t,
					"--order", order, "--git-diff", "HEAD~1..HEAD", "--format", format,
				)
				if directCode != exitOK || directErr != "" {
					t.Fatalf("direct %s failed: exit=%d stderr=%q", format, directCode, directErr)
				}
				got, err := os.ReadFile(targets[format])
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got, []byte(directOut)) {
					t.Fatalf("zeroChanged %s/%s mismatch:\ngot:\n%q\nwant:\n%q", order, format, string(got), directOut)
				}
			}
		})
	}
}

func TestAuditOutputFileNoResultErrorsWriteNoFiles(t *testing.T) {
	t.Run("exit 2 input and config errors do not create or overwrite output files", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			args []string
		}{
			{name: "empty inline sql", args: []string{"--sql", "   "}},
			{name: "missing sql file", args: []string{"--file", filepath.Join(t.TempDir(), "missing.sql")}},
			{name: "unknown dialect", args: []string{"--sql", "SELECT 1;", "--dialect", "oracle"}},
			{name: "missing config", args: []string{"--sql", "SELECT 1;", "--config", filepath.Join(t.TempDir(), "missing.yaml")}},
			{name: "invalid target version", args: []string{"--sql", "SELECT 1;", "--target-version", "not-a-semver"}},
			{name: "invalid preset", args: []string{"--sql", "SELECT 1;", "--preset", "unknown"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				outDir := t.TempDir()
				newFile := filepath.Join(outDir, "out.sarif")
				existingFile := filepath.Join(outDir, "existing.json")
				if err := os.WriteFile(existingFile, []byte("keep-me"), 0o600); err != nil {
					t.Fatal(err)
				}

				args := append(append([]string(nil), tc.args...),
					"--output-file", "sarif="+newFile,
					"--output-file", "json="+existingFile,
				)
				code, stdout, stderr := runAuditWithCapture(t, args...)
				if code != exitUser || stdout != "" || stderr == "" {
					t.Fatalf("exit=%d stdout=%q stderr=%q, want exit=%d with empty stdout", code, stdout, stderr, exitUser)
				}
				if _, err := os.Stat(newFile); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("expected %s not to be created on exit 2, stat err=%v", newFile, err)
				}
				gotExisting, err := os.ReadFile(existingFile)
				if err != nil || string(gotExisting) != "keep-me" {
					t.Fatalf("expected pre-existing file untouched, got %q err=%v", string(gotExisting), err)
				}
				assertNoTempOutputFiles(t, outDir)
			})
		}
	})

	t.Run("exit 2 unknown dialect on zero-changed git-diff writes no files", func(t *testing.T) {
		repo := initTestGitRepo(t)
		writeAuditSource(t, repo, "README.md", "# v1\n")
		gitExec(t, repo, "add", ".")
		gitExec(t, repo, "commit", "-m", "v1")
		writeAuditSource(t, repo, "README.md", "# v2\n")
		gitExec(t, repo, "add", ".")
		gitExec(t, repo, "commit", "-m", "v2")
		t.Chdir(repo)

		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "out.sarif")
		code, stdout, _ := runAuditWithCapture(t,
			"--dialect", "oracle",
			"--git-diff", "HEAD~1..HEAD",
			"--output-file", "sarif="+sarifPath,
		)
		if code != exitUser || stdout != "" {
			t.Fatalf("expected exit 2 with empty stdout, got exit=%d stdout=%q", code, stdout)
		}
		if _, err := os.Stat(sarifPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected no sarif file on unknown dialect, stat err=%v", err)
		}
	})

	t.Run("exit 3 metadata connection failure writes no files", func(t *testing.T) {
		prev := newMetadataClient
		newMetadataClient = func(auditConnectionOptions) (metadataClient, error) {
			return nil, errors.New("dial tcp 127.0.0.1:3306: connect: connection refused")
		}
		t.Cleanup(func() { newMetadataClient = prev })

		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "out.sarif")
		summaryPath := filepath.Join(outDir, "summary.md")
		code, stdout, stderr := runAuditWithCapture(t,
			"--sql", "DELETE FROM users;",
			"--host", "127.0.0.1",
			"--user", "root",
			"--output-file", "sarif="+sarifPath,
			"--output-file", "github-summary="+summaryPath,
		)
		if code != exitInternal || stdout != "" || stderr == "" {
			t.Fatalf("expected exit 3 on connection failure, got exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		for _, path := range []string{sarifPath, summaryPath} {
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("expected %s not to be created on exit 3, stat err=%v", path, err)
			}
		}
		assertNoTempOutputFiles(t, outDir)
	})

	t.Run("exit 3 cancelled context writes no files", func(t *testing.T) {
		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "cancelled.sarif")
		sqlPath := writeAuditSource(t, outDir, "001.sql", "DELETE FROM users;")

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var stdout, stderr strings.Builder
		code := Execute(ctx, []string{
			"audit",
			"--file", sqlPath,
			"--output-file", "sarif=" + sarifPath,
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitInternal || stdout.Len() != 0 {
			t.Fatalf("expected exit 3 with empty stdout on cancelled context, got exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
		if _, err := os.Stat(sarifPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s not to be created on cancellation, stat err=%v", sarifPath, err)
		}
	})

	t.Run("renderable parser error writes output files and exits 2", func(t *testing.T) {
		outDir := t.TempDir()
		sarifPath := filepath.Join(outDir, "parse-error.sarif")
		code, stdout, stderr := runAuditWithCapture(t,
			"--dialect", "mysql",
			"--sql", "SELECT FROM ;",
			"--format", "json",
			"--output-file", "sarif="+sarifPath,
		)
		if code != exitUser || stdout == "" || stderr == "" {
			t.Fatalf("expected exit 2 with rendered output and stderr, got exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		gotSARIF, err := os.ReadFile(sarifPath)
		if err != nil {
			t.Fatalf("expected sarif file for renderable parser error: %v", err)
		}
		if !strings.Contains(string(gotSARIF), `"parser_error"`) {
			t.Fatalf("expected parser_error diagnostic in sarif file, got:\n%s", string(gotSARIF))
		}
	})
}

func TestAuditOutputFilePreflightRejectsInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	existingFile := writeAuditSource(t, dir, "existing.sql", "SELECT 1;")
	realSubDir := filepath.Join(dir, "real")
	if err := os.MkdirAll(realSubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkDir := filepath.Join(dir, "link")
	if err := os.Symlink(realSubDir, symlinkDir); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "missing equals separator",
			args: []string{"--output-file", "sarif"},
			want: "expected <format>=<path>",
		},
		{
			name: "empty spec",
			args: []string{"--output-file", ""},
			want: "expected <format>=<path>",
		},
		{
			name: "missing format before equals",
			args: []string{"--output-file", "=" + filepath.Join(dir, "out.json")},
			want: "invalid --output-file format",
		},
		{
			name: "unknown format",
			args: []string{"--output-file", "xml=" + filepath.Join(dir, "out.xml")},
			want: "invalid --output-file format",
		},
		{
			name: "uppercase format rejected",
			args: []string{"--output-file", "JSON=" + filepath.Join(dir, "out.json")},
			want: "invalid --output-file format",
		},
		{
			name: "padded format rejected",
			args: []string{"--output-file", " sarif=" + filepath.Join(dir, "out.sarif")},
			want: "invalid --output-file format",
		},
		{
			name: "duplicate format",
			args: []string{
				"--output-file", "json=" + filepath.Join(dir, "a.json"),
				"--output-file", "json=" + filepath.Join(dir, "b.json"),
			},
			want: "duplicate --output-file format",
		},
		{
			name: "empty path",
			args: []string{"--output-file", "json="},
			want: "must not be empty",
		},
		{
			name: "whitespace-only path",
			args: []string{"--output-file", "json=   \t "},
			want: "must not be empty",
		},
		{
			name: "path containing NUL byte",
			args: []string{"--output-file", "json=" + filepath.Join(dir, "bad\x00.json")},
			want: "NUL byte",
		},
		{
			name: "duplicate path via dot segment",
			args: []string{
				"--output-file", "json=" + filepath.Join(dir, "same.out"),
				"--output-file", "sarif=" + dir + "/./same.out",
			},
			want: "duplicate --output-file path",
		},
		{
			name: "duplicate path via parent dotdot segment",
			args: []string{
				"--output-file", "json=" + filepath.Join(dir, "same.out"),
				"--output-file", "sarif=" + filepath.Join(realSubDir, "..", "same.out"),
			},
			want: "duplicate --output-file path",
		},
		{
			name: "duplicate path via symlinked parent directory",
			args: []string{
				"--output-file", "json=" + filepath.Join(realSubDir, "same.out"),
				"--output-file", "sarif=" + filepath.Join(symlinkDir, "same.out"),
			},
			want: "duplicate --output-file path",
		},
		{
			name: "nonexistent parent directory",
			args: []string{"--output-file", "sarif=" + filepath.Join(dir, "does-not-exist", "out.sarif")},
			want: "parent directory does not exist",
		},
		{
			name: "parent path is a regular file",
			args: []string{"--output-file", "sarif=" + filepath.Join(existingFile, "out.sarif")},
			want: "parent path is not a directory",
		},
		{
			name: "target path is an existing directory",
			args: []string{"--output-file", "sarif=" + realSubDir},
			want: "target path is a directory",
		},
		{
			name: "target path has trailing slash",
			args: []string{"--output-file", "sarif=" + filepath.Join(dir, "newdir") + "/"},
			want: "not a directory",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"--sql", "SELECT 1;"}, tc.args...)
			code, stdout, stderr := runAuditWithCapture(t, args...)
			if code != exitUser || stdout != "" || !strings.Contains(stderr, tc.want) {
				t.Fatalf("exit=%d stdout=%q stderr=%q, want exit=%d containing %q", code, stdout, stderr, exitUser, tc.want)
			}
		})
	}

	t.Run("preflight runs before reading SQL files or opening metadata connections", func(t *testing.T) {
		prev := newMetadataClient
		newMetadataClient = func(auditConnectionOptions) (metadataClient, error) {
			t.Fatal("metadata client must not be opened when --output-file preflight fails")
			return nil, nil
		}
		t.Cleanup(func() { newMetadataClient = prev })

		code, stdout, stderr := runAuditWithCapture(t,
			"--file", filepath.Join(dir, "never-read-missing.sql"),
			"--host", "127.0.0.1",
			"--user", "root",
			"--output-file", "missing-equals",
		)
		if code != exitUser || stdout != "" || !strings.Contains(stderr, "invalid --output-file") {
			t.Fatalf("expected --output-file preflight error before SQL/connection, got exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
	})

	t.Run("query-access rejects audit-only --output-file flag", func(t *testing.T) {
		var stdout, stderr strings.Builder
		code := Execute(t.Context(),
			[]string{"query-access", "analyze", "--sql", "SELECT 1;", "--output-file", "json=" + filepath.Join(dir, "qa.json")},
			strings.NewReader(""),
			&stdout,
			&stderr,
		)
		if code != exitInternal || stdout.Len() != 0 || !strings.Contains(stderr.String(), "unknown flag: --output-file") {
			t.Fatalf("query-access accepted --output-file: exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
		}
	})
}

func TestAuditOutputFileAtomicWriteFailureCleansUpTempFiles(t *testing.T) {
	t.Run("write failure in read-only directory exits 3 without leaving temp files", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses directory write permissions")
		}
		roDir := filepath.Join(t.TempDir(), "readonly")
		if err := os.MkdirAll(roDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0o700) })

		targetPath := filepath.Join(roDir, "out.sarif")
		code, stdout, stderr := runAuditWithCapture(t,
			"--sql", "DELETE FROM users;",
			"--format", "json",
			"--output-file", "sarif="+targetPath,
		)
		if code != exitInternal || stdout != "" || !strings.Contains(stderr, "write --output-file sarif") {
			t.Fatalf("expected exit 3 with empty stdout on write failure, got exit=%d stdout=%q stderr=%q", code, stdout, stderr)
		}
		assertNoTempOutputFiles(t, roDir)
	})

	t.Run("rename failure onto directory removes temporary file", func(t *testing.T) {
		parent := t.TempDir()
		targetDir := filepath.Join(parent, "became-dir")
		if err := os.MkdirAll(targetDir, 0o700); err != nil {
			t.Fatal(err)
		}

		err := writeFileAtomically(targetDir, []byte("payload"))
		if err == nil {
			t.Fatal("expected writeFileAtomically to fail when target is a directory")
		}
		assertNoTempOutputFiles(t, parent)
	})
}

func assertSARIFDriverVersion(t *testing.T, raw []byte, wantVersion string) {
	t.Helper()
	var doc struct {
		Runs []struct {
			Tool struct {
				Driver struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"driver"`
			} `json:"tool"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal sarif: %v\n%s", err, string(raw))
	}
	if len(doc.Runs) != 1 {
		t.Fatalf("expected 1 SARIF run, got %d", len(doc.Runs))
	}
	if doc.Runs[0].Tool.Driver.Name != "DeltaScope" {
		t.Fatalf("tool.driver.name = %q, want DeltaScope", doc.Runs[0].Tool.Driver.Name)
	}
	if doc.Runs[0].Tool.Driver.Version != wantVersion {
		t.Fatalf("tool.driver.version = %q, want %q", doc.Runs[0].Tool.Driver.Version, wantVersion)
	}
}

func assertNoTempOutputFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir %s: %v", dir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".deltascope-output-") {
			t.Fatalf("leftover temporary output file in %s: %s", dir, entry.Name())
		}
	}
}
