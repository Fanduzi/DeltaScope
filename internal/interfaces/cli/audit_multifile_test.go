package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type multiFileJSON struct {
	report.Result
	Context         auditRunContext `json:"context"`
	FailOnTriggered bool            `json:"fail_on_triggered"`
}

func writeAuditSource(t *testing.T, dir, name, sql string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runMultiFileAudit(t *testing.T, wantExit int, args ...string) string {
	t.Helper()
	var stdout, stderr strings.Builder
	code := Execute(t.Context(), append([]string{"audit"}, args...), strings.NewReader("SELECT 1;"), &stdout, &stderr)
	if code != wantExit {
		t.Fatalf("exit = %d, want %d\nstderr: %s\nstdout: %s", code, wantExit, stderr.String(), stdout.String())
	}
	return stdout.String()
}

func readMultiFileJSON(t *testing.T, wantExit int, args ...string) multiFileJSON {
	t.Helper()
	return decodeAuditOutput[multiFileJSON](t, runMultiFileAudit(t, wantExit, append(args, "--format", "json")...))
}

func decodeAuditOutput[T any](t *testing.T, text string) T {
	t.Helper()
	var result T
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	return result
}

func TestMultiFileAuditInputResolution(t *testing.T) {
	t.Chdir(t.TempDir())
	const sql = "SELECT 1;"
	first := writeAuditSource(t, "migrations", "z, last.sql", sql)
	second := writeAuditSource(t, ".", "another file.sql", sql)
	upper := writeAuditSource(t, "migrations", "a.SQL", sql)
	nested := writeAuditSource(t, "migrations", "nested/a.sql", sql)
	deep := writeAuditSource(t, "extras", "2026/01/a.sql", sql)
	flat := writeAuditSource(t, "extras", "z.sql", sql)
	other := writeAuditSource(t, "more", "plain.txt", sql)
	writeAuditSource(t, "migrations", "non-sql.txt", sql)
	writeAuditSource(t, "migrations", "dir.sql/readme.txt", sql)
	if err := os.Symlink(filepath.Base(upper), "migrations/link.sql"); err != nil {
		t.Fatal(err)
	}

	result := readMultiFileJSON(t, exitOK,
		"--glob", "extras/**/*.sql", "--dir", "migrations", "--file", "./"+first,
		"--glob", "more/*", "--file", second, "--file", "migrations/nested/../"+filepath.Base(first),
		"--glob", "migrations/**/**/a.sql")
	want := []string{first, second, upper, nested, deep, flat, other}
	if result.Context.Order != "independent" || result.Context.FileCount != len(want) || len(result.Files) != len(want) || len(result.Statements) != len(want) {
		t.Fatalf("file count/order or statement count: %+v", result)
	}
	for i, path := range want {
		if result.Files[i].Path != path || result.Statements[i].File != path || result.Statements[i].Index != i {
			t.Fatalf("file %d wants %q, got %+v and %+v", i, path, result.Files[i], result.Statements[i])
		}
	}
	for _, flags := range [][]string{
		{"--dir", "migrations/nested"}, {"--glob", "extras/*.sql"}, {"--file", first, "--order", "independent"}, {"--file", first, "--file", first},
	} {
		result := readMultiFileJSON(t, exitOK, flags...)
		if len(result.Files) != 1 || result.Context.FileCount != 1 || result.Statements[0].File == "" {
			t.Fatalf("%v did not select multi-file output: %+v", flags, result)
		}
	}
}

func TestMultiFileAuditRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	valid := writeAuditSource(t, dir, "valid.sql", "SELECT 1;")
	blank := writeAuditSource(t, dir, "blank.sql", "\xef\xbb\xbf\n \t")
	empty := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown order", []string{"--file", valid, "--order", "chain"}, "invalid --order"},
		{"order with stdin", []string{"--order", "independent"}, "--order requires --file, --dir, or --glob"},
		{"order with inline", []string{"--sql", "SELECT 1;", "--order", "ordered"}, "--order requires --file, --dir, or --glob"},
		{"inline and file", []string{"--sql", "", "--file", valid}, "either --sql or --file"},
		{"inline and directory", []string{"--sql", "SELECT 1;", "--dir", dir}, "--sql cannot be combined"},
		{"inline and glob", []string{"--sql", "SELECT 1;", "--glob", valid}, "--sql cannot be combined"},
		{"missing file", []string{"--file", valid + "-missing"}, "-missing"},
		{"missing directory", []string{"--dir", dir + "-missing"}, "-missing"},
		{"directory as file", []string{"--file", dir}, "read SQL file"},
		{"file as directory", []string{"--dir", valid}, "expected a directory"},
		{"empty directory", []string{"--file", valid, "--dir", empty}, "matched no SQL files"},
		{"glob of directory", []string{"--glob", empty}, "matched no regular files"},
		{"empty glob", []string{"--file", valid, "--glob", filepath.Join(dir, "*.DDL")}, "matched no regular files"},
		{"malformed glob", []string{"--glob", filepath.Join(dir, "**", "[")}, "syntax error in pattern"},
		{"blank in batch", []string{"--file", valid, "--file", blank}, blank},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, stderr strings.Builder
			code := Execute(t.Context(), append([]string{"audit"}, tc.args...), strings.NewReader("SELECT 1;"), &out, &stderr)
			if code != exitUser || out.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, stdout %q, stderr %q, want %q", code, out.String(), stderr.String(), tc.want)
			}
		})
	}
	for _, flag := range []string{"--dir", "--glob", "--order"} {
		var out, stderr strings.Builder
		code := Execute(t.Context(), []string{"query-access", "analyze", "--sql", "SELECT 1;", flag, valid}, strings.NewReader(""), &out, &stderr)
		if code != exitInternal || out.Len() != 0 || !strings.Contains(stderr.String(), "unknown flag: "+flag) {
			t.Fatalf("Query Access accepted %s: exit=%d stdout=%q stderr=%q", flag, code, out.String(), stderr.String())
		}
	}
}

func TestMultiFileAuditMigrationState(t *testing.T) {
	dir := t.TempDir()
	writeAuditSource(t, dir, "001_create.sql", "CREATE TABLE users (id BIGINT PRIMARY KEY, name VARCHAR(10));")
	writeAuditSource(t, dir, "002_widen.sql", "ALTER TABLE users MODIFY COLUMN name VARCHAR(20);")
	narrow := writeAuditSource(t, dir, "003_narrow.sql", "ALTER TABLE users MODIFY COLUMN name VARCHAR(15);")
	for _, order := range []string{"independent", "ordered"} {
		t.Run(order, func(t *testing.T) {
			result := readMultiFileJSON(t, exitOK, "--dir", dir, "--order", order, "--fail-on", "none")
			if len(result.Statements) != 3 || result.Context.Order != order {
				t.Fatalf("unexpected result: %+v", result)
			}
			for _, statement := range result.Statements[1:] {
				gap := slices.ContainsFunc(statement.EvidenceGaps, func(gap rule.EvidenceGap) bool { return gap.ReasonCode == "unknown_table_state" })
				if gap != (order == "independent") {
					t.Fatalf("%s unknown_table_state = %v: %+v", statement.File, gap, statement.EvidenceGaps)
				}
			}
			found := slices.ContainsFunc(result.Statements[2].Findings, func(f rule.Finding) bool {
				return f.Level == rule.LevelBlocker && f.Metadata["source_length"] == float64(20) && f.Metadata["target_length"] == float64(15) &&
					f.StatementIndex == 2 && f.Location != nil && *f.Location == (rule.Location{File: narrow, Line: 1, Column: 1})
			})
			if found != (order == "ordered") {
				t.Fatalf("narrowing blocker found = %v: %+v", found, result.Statements[2].Findings)
			}
		})
	}
}

func TestMultiFileAuditKeepsDelimiterBOMAndSuppressionsLocal(t *testing.T) {
	dir := t.TempDir()
	first := writeAuditSource(t, dir, "001.sql", "\xef\xbb\xbfDELIMITER //\nCREATE PROCEDURE p() BEGIN\n  DELETE FROM users;\nEND//\n")
	second := writeAuditSource(t, dir, "002.sql", "\xef\xbb\xbf-- deltascope:ignore dml.limit.forbid reason=\"bounded batch\"\nUPDATE users SET id = 2 WHERE id = 1 LIMIT 1;\nSELECT 1;\n")
	orphan := writeAuditSource(t, dir, "003.sql", "\n-- deltascope:ignore dml.limit.forbid reason=\"no statement\"\n")
	last := writeAuditSource(t, dir, "004.sql", "-- deltascope:ignore not.a.rule reason=\"bad rule\"\nSELECT 1;\n")
	result := readMultiFileJSON(t, exitOK, "--dir", dir, "--order", "ordered", "--preset", "standard", "--fail-on", "none")
	if len(result.Statements) != 4 || len(result.Files) != 4 || result.Files[2].Summary.Statements != 0 || result.Summary.Suppressed != 1 {
		t.Fatalf("unexpected file boundary or suppression counts: %+v", result)
	}
	if !slices.ContainsFunc(result.Statements[0].Findings, func(f rule.Finding) bool {
		return f.Location != nil && *f.Location == (rule.Location{File: first, Line: 3, Column: 3})
	}) {
		t.Fatalf("routine member lost its source: %+v", result.Statements[0].Findings)
	}
	suppressed := result.Statements[1].SuppressedFindings
	if len(suppressed) != 1 || suppressed[0].File != second || suppressed[0].Line != 1 || result.Statements[2].Line != 3 {
		t.Fatalf("suppression or second statement lost its source: %+v", result.Statements[1:3])
	}
	rejected := result.RejectedSuppressions
	attached := result.Statements[3].RejectedSuppressions
	if len(rejected) != 1 || rejected[0].File != orphan || rejected[0].Line != 2 || rejected[0].Status != "orphaned" ||
		len(attached) != 1 || attached[0].File != last || attached[0].Line != 1 || attached[0].Status != "unknown_rule" {
		t.Fatalf("incorrect rejection locations: orphaned=%+v attached=%+v", rejected, attached)
	}
	for _, format := range []string{"markdown", "github-summary", "sarif"} {
		out := runMultiFileAudit(t, exitOK, "--dir", dir, "--order", "ordered", "--preset", "standard", "--fail-on", "none", "--format", format)
		if format == "sarif" {
			assertSARIFLocations(t, out, map[auditSourcePosition]bool{{Path: second, Line: 1}: true})
		} else if !strings.Contains(out, second+":1") {
			t.Fatalf("%s omitted suppression source:\n%s", format, out)
		}
		if format == "markdown" && (!strings.Contains(out, orphan+":2") || !strings.Contains(out, "| Suppressed |")) {
			t.Fatalf("Markdown omitted the orphan or suppression count:\n%s", out)
		}
	}
}

func TestMultiFileAuditRenderers(t *testing.T) {
	dir := t.TempDir()
	bad := writeAuditSource(t, dir, "bad.sql", "\n  SELECT 'unfinished expression private text")
	first := writeAuditSource(t, dir, "first, migration.sql", "\n\n  DELETE FROM users;")
	second := writeAuditSource(t, dir, "second.sql", "\n\n  DELETE FROM users;")
	args := []string{"--file", bad, "--file", first, "--file", second}
	for _, order := range []string{"independent", "ordered"} {
		t.Run(order, func(t *testing.T) {
			result := readMultiFileJSON(t, exitUser, append(args, "--order", order)...)
			if len(result.Files) != 3 || !result.Files[0].ParseError || result.Files[0].Verdict != report.VerdictReview ||
				result.Coverage.Status != report.CoverageIncomplete || result.Verdict != report.VerdictReject || !result.FailOnTriggered ||
				len(result.Diagnostics) != 1 || len(result.Statements) != 2 || result.Summary.Blockers != 2 {
				t.Fatalf("incorrect combined result: %+v", result)
			}
			if d := result.Diagnostics[0]; d.File != bad || d.Line != 2 || d.Column != 3 || d.Classification != spec.DiagnosticParserError {
				t.Fatalf("parser diagnostic location = %+v", d)
			}
			for i, path := range []string{first, second} {
				stmt := result.Statements[i]
				want := rule.Location{File: path, Line: 3, Column: 3}
				if !slices.ContainsFunc(stmt.Findings, func(f rule.Finding) bool {
					return f.RuleID == "dml.where.require" && f.StatementIndex == i && f.Location != nil && *f.Location == want
				}) {
					t.Fatalf("missing blocker at %+v: %+v", want, stmt)
				}
			}
		})
	}
	for _, tc := range []struct {
		format string
		extra  []string
		want   []string
	}{
		{"markdown", nil, []string{"- Input Order: `independent`", "- Files: 3", "## Files", "- File: `" + first + "`", bad, "line: 2", second + ":3:3"}},
		{"markdown", []string{"--quiet"}, []string{bad + ":2: [diagnostic]", first + ":3: [blocker]", second + ":3: [blocker]"}},
		{"github-summary", nil, []string{"| Files | 3 |", "## Files", bad + ":2:3", first + ":3:3", second + ":3:3"}},
		{"github-actions", nil, []string{"file=" + bad + ",line=2,col=3", "file=" + strings.ReplaceAll(first, ",", "%2C") + ",line=3,col=3", "file=" + second + ",line=3,col=3"}},
	} {
		t.Run(tc.format+strings.Join(tc.extra, ""), func(t *testing.T) {
			out := runMultiFileAudit(t, exitUser, append(slices.Concat(args, tc.extra), "--format", tc.format)...)
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
			if tc.format == "github-summary" && strings.Contains(out, "DELETE FROM users") || strings.Contains(out, "private text") {
				t.Fatalf("raw SQL leaked in %s:\n%s", tc.format, out)
			}
		})
	}
	expected := map[auditSourcePosition]bool{{Path: bad, Line: 2, Column: 3}: true, {Path: first, Line: 3, Column: 3}: true, {Path: second, Line: 3, Column: 3}: true}
	assertSARIFLocations(t, runMultiFileAudit(t, exitUser, append(args, "--format", "sarif")...), expected)
	assertGitLabLocations(t, runMultiFileAudit(t, exitUser, append(args, "--format", "gitlab-codequality")...), map[string]int{bad: 2, first: 3, second: 3})
}

type auditSourcePosition struct {
	Path   string
	Line   int
	Column int
}

func assertSARIFLocations(t *testing.T, out string, want map[auditSourcePosition]bool) {
	t.Helper()
	doc := decodeAuditOutput[struct {
		Version string
		Runs    []struct {
			Tool struct {
				Driver struct{ Rules []struct{ ID string } }
			}
			Results []struct {
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct{ URI string }
						Region           struct{ StartLine, StartColumn int }
					}
				}
			}
		}
	}](t, out)
	if len(doc.Runs) != 1 || doc.Version != "2.1.0" {
		t.Fatalf("invalid SARIF document: %s", out)
	}
	seenRules := make(map[string]bool)
	for _, rule := range doc.Runs[0].Tool.Driver.Rules {
		if seenRules[rule.ID] {
			t.Fatalf("duplicate SARIF rule %s: %s", rule.ID, out)
		}
		seenRules[rule.ID] = true
	}
	seen := make(map[auditSourcePosition]bool)
	for _, result := range doc.Runs[0].Results {
		for _, loc := range result.Locations {
			uri, err := url.Parse(loc.PhysicalLocation.ArtifactLocation.URI)
			if err != nil {
				t.Fatal(err)
			}
			region := loc.PhysicalLocation.Region
			seen[auditSourcePosition{Path: uri.Path, Line: region.StartLine, Column: region.StartColumn}] = true
		}
	}
	for location := range want {
		if !seen[location] {
			t.Fatalf("missing SARIF location %+v: %s", location, out)
		}
	}
}

func assertGitLabLocations(t *testing.T, out string, want map[string]int) {
	t.Helper()
	issues := decodeAuditOutput[[]struct {
		Fingerprint string
		Location    struct {
			Path  string
			Lines struct{ Begin int }
		}
	}](t, out)
	seenPaths, seenFingerprints := make(map[string]bool), make(map[string]bool)
	for _, item := range issues {
		loc := item.Location
		if loc.Lines.Begin != want[loc.Path] || seenFingerprints[item.Fingerprint] || len(item.Fingerprint) != 64 {
			t.Fatalf("incorrect GitLab location or fingerprint: %+v\n%s", item, out)
		}
		seenPaths[loc.Path], seenFingerprints[item.Fingerprint] = true, true
	}
	if len(seenPaths) != len(want) {
		t.Fatalf("incomplete GitLab locations: %s", out)
	}
}

func TestMultiFileAuditFileTableBoundsAndEscaping(t *testing.T) {
	dir := t.TempDir()
	for i := range 21 {
		writeAuditSource(t, dir, fmt.Sprintf("%02d|x\ny.sql", i), "SELECT 'raw SQL marker';")
	}
	out := runMultiFileAudit(t, exitOK, "--dir", dir, "--format", "github-summary")
	for _, want := range []string{"| Files | 21 |", `00\|x\ny.sql`, "Showing 20 of 21 files."} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q: %s", want, out)
		}
	}
	if strings.Contains(out, "raw SQL marker") || strings.Contains(out, "20\\|x") {
		t.Fatalf("out-of-scope content in bounded summary: %s", out)
	}
}

func TestMultiFileAuditSharesMetadataClient(t *testing.T) {
	dir := t.TempDir()
	first := writeAuditSource(t, dir, "001.sql", "DELETE FROM users WHERE id = 1")
	second := writeAuditSource(t, dir, "002.sql", "\xef\xbb\xbfDELETE FROM logs WHERE id = 1")
	bad := writeAuditSource(t, dir, "000.sql", "SELECT 'unclosed before schema inference")
	previous := newMetadataClient
	t.Cleanup(func() { newMetadataClient = previous })
	for _, order := range []string{"independent", "ordered"} {
		t.Run(order, func(t *testing.T) {
			var opens int
			client := &fakeMetadataClient{detectDialect: spec.DialectMySQL, schemasByTable: map[string][]string{"users": {"app"}, "logs": {"app"}}}
			newMetadataClient = func(auditConnectionOptions) (metadataClient, error) { opens++; return client, nil }
			result := readMultiFileJSON(t, exitOK, "--host", "localhost", "--file", first, "--file", second, "--order", order, "--fail-on", "none")
			if opens != 1 || !client.closed || result.Context.Schema != "app" || result.Context.SchemaSource != "inferred" ||
				len(result.Statements) != 2 || len(client.tableSnapshotCalls) != 2 || !slices.Equal(client.findSchemaCalls, []string{"users", "logs"}) {
				t.Fatalf("unexpected metadata calls: opens=%d client=%+v context=%+v", opens, client, result.Context)
			}

			opens, client.closed = 0, false
			result = readMultiFileJSON(t, exitUser, "--host", "localhost", "--file", bad, "--file", first, "--file", second, "--order", order)
			if opens != 1 || !client.closed || len(result.Statements) != 2 || len(result.Diagnostics) != 1 || result.Context.Schema != "app" {
				t.Fatalf("metadata recovery did not retain valid siblings: opens=%d result=%+v", opens, result)
			}

			// Unclosed block comment in file 1 + closing block comment in file 2 must not
			// swallow file 2's target table during schema inference.
			unclosed := writeAuditSource(t, dir, "000_comment.sql", "SELECT 1; /* unclosed")
			closed := writeAuditSource(t, dir, "001_comment_close.sql", "DELETE FROM users WHERE id = 1; /* footer */")
			opens, client.closed, client.findSchemaCalls = 0, false, nil
			result = readMultiFileJSON(t, exitUser, "--host", "localhost", "--file", unclosed, "--file", closed, "--order", order)
			if opens != 1 || !client.closed || result.Context.Schema != "app" || result.Context.SchemaSource != "inferred" || !slices.Equal(client.findSchemaCalls, []string{"users"}) {
				t.Fatalf("cross-file block comment swallowed schema target: opens=%d calls=%v context=%+v", opens, client.findSchemaCalls, result.Context)
			}
		})
	}
}

type failingFileMetadataClient struct{ fakeMetadataClient }

func (*failingFileMetadataClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return nil, errors.New("metadata read failed")
}

func TestMultiFileAuditExitPrecedence(t *testing.T) {
	dir := t.TempDir()
	bad := writeAuditSource(t, dir, "bad.sql", "SELECT 'unclosed")
	unsupported := writeAuditSource(t, dir, "unsupported.sql", "ANALYZE TABLE users;")
	ordinary := writeAuditSource(t, dir, "valid.sql", "DELETE FROM users;")
	result := readMultiFileJSON(t, exitAudit, "--file", ordinary, "--file", unsupported, "--fail-on", "none")
	if len(result.Unsupported) == 0 || result.Unsupported[0].Index != 1 || result.Unsupported[0].File != unsupported || result.Unsupported[0].Line != 1 ||
		len(result.Diagnostics) == 0 || result.Diagnostics[0].File != unsupported || result.Diagnostics[0].Line != 1 || result.FailOnTriggered {
		t.Fatalf("unsupported attribution or Fail Threshold mismatch: %+v", result)
	}
	for _, tc := range []struct{ flag, value, want string }{
		{"--format", "github-actions", "::notice file=" + unsupported + ",line=1,col=1,title=Unsupported Statement 2"},
		{"--format", "markdown", unsupported + ":1:1"},
		{"--quiet", "true", unsupported + ":1: [unsupported]"},
	} {
		out := runMultiFileAudit(t, exitAudit, "--file", ordinary, "--file", unsupported, "--fail-on", "none", tc.flag+"="+tc.value)
		if !strings.Contains(out, tc.want) {
			t.Fatalf("missing unsupported file attribution %q: %s", tc.want, out)
		}
	}
	previous := newMetadataClient
	t.Cleanup(func() { newMetadataClient = previous })
	newMetadataClient = func(auditConnectionOptions) (metadataClient, error) {
		return &failingFileMetadataClient{fakeMetadataClient{detectDialect: spec.DialectMySQL}}, nil
	}
	clean := writeAuditSource(t, dir, "clean.sql", "SELECT 1;")
	for _, firstFile := range []string{bad, clean} {
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"audit", "--file", firstFile, "--file", ordinary, "--host", "localhost", "--schema", "app", "--format", "json"}, strings.NewReader(""), &stdout, &stderr)
		if code != exitInternal {
			t.Fatalf("exit = %d, want %d; stdout=%q stderr=%q", code, exitInternal, stdout.String(), stderr.String())
		}
		if strings.TrimSpace(stdout.String()) != "" {
			t.Fatalf("exit 3 must not emit deceptive partial report to stdout: %q", stdout.String())
		}
		if strings.TrimSpace(stderr.String()) == "" {
			t.Fatal("expected runtime error on stderr")
		}
	}
}

func TestMultiFileAuditMergeAlterGlobPrefixEscapingAndRedaction(t *testing.T) {
	t.Run("merge alter global rule spans files only in ordered mode", func(t *testing.T) {
		dir := t.TempDir()
		f1 := writeAuditSource(t, dir, "001_alter.sql", "ALTER TABLE users ADD COLUMN a INT;")
		f2 := writeAuditSource(t, dir, "002_alter.sql", "ALTER TABLE users ADD COLUMN b INT;")

		ordered := readMultiFileJSON(t, exitAudit, "--file", f1, "--file", f2, "--order", "ordered", "--fail-on", "warning")
		found := false
		for _, gf := range ordered.GlobalFindings {
			if gf.RuleID == "ddl.alter.merge.mysql.require" && gf.StatementIndex == 1 && gf.Location != nil && gf.Location.File == f2 && gf.Location.Line == 1 {
				found = true
			}
		}
		if !found {
			t.Fatalf("ordered mode missing cross-file merge-alter finding attributed to %s: %+v", f2, ordered.GlobalFindings)
		}

		independent := readMultiFileJSON(t, exitOK, "--file", f1, "--file", f2, "--order", "independent", "--fail-on", "blocker")
		for _, gf := range independent.GlobalFindings {
			if gf.RuleID == "ddl.alter.merge.mysql.require" {
				t.Fatalf("independent mode must not merge ALTER across files: %+v", independent.GlobalFindings)
			}
		}
	})

	t.Run("empty --file in multi-file mode fails closed with clear message", func(t *testing.T) {
		valid := writeAuditSource(t, t.TempDir(), "ok.sql", "SELECT 1;")
		var stdout, stderr bytes.Buffer
		code := Execute(t.Context(), []string{"audit", "--file", "", "--file", valid}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser || !strings.Contains(stderr.String(), "--file requires a file path") {
			t.Fatalf("empty --file in multi-file mode: code=%d stderr=%q", code, stderr.String())
		}
	})

	t.Run("leading and trailing recursive glob patterns plus legacy prefix flags", func(t *testing.T) {
		dir := t.TempDir()
		writeAuditSource(t, dir, filepath.Join("nested", "a.sql"), "SELECT 1;")
		writeAuditSource(t, dir, "b.sql", "SELECT 2;")
		t.Chdir(dir)

		for _, pattern := range []string{"**/*.sql", "nested/**"} {
			var stdout, stderr bytes.Buffer
			code := Execute(t.Context(), []string{"--format", "json", "audit", "--glob", pattern}, strings.NewReader(""), &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("glob %q failed: code=%d stderr=%q", pattern, code, stderr.String())
			}
		}
	})

	t.Run("sensitive SQL stays redacted and colon path escapes in github-actions", func(t *testing.T) {
		dir := t.TempDir()
		f1 := writeAuditSource(t, dir, "01:bad.sql", "DELETE FROM users;")
		f2 := writeAuditSource(t, dir, "02_server.sql", "CREATE SERVER s1 FOREIGN DATA WRAPPER mysql OPTIONS (HOST '127.0.0.1', PASSWORD 'SUPER_SECRET_PW');")
		out := runMultiFileAudit(t, exitAudit, "--file", f1, "--file", f2, "--format", "github-actions")
		if !strings.Contains(out, "01%3Abad.sql") {
			t.Fatalf("expected escaped colon in github-actions file parameter: %s", out)
		}
		jsonOut := runMultiFileAudit(t, exitAudit, "--file", f1, "--file", f2, "--format", "json")
		if strings.Contains(jsonOut, "SUPER_SECRET_PW") {
			t.Fatalf("sensitive SQL password leaked in multi-file JSON output: %s", jsonOut)
		}
	})
}

func TestSingleFileAuditRetainsLegacyRendering(t *testing.T) {
	const sql = "\nDELETE FROM users;\n"
	path := writeAuditSource(t, t.TempDir(), "a, b.sql", sql)
	legacyContext := &auditRunContext{
		Mode: "offline", Dialect: "mysql", DialectSource: "default", Note: existenceNotCheckedNote, Unproven: offlineExistenceUnproven(),
	}
	for _, format := range []string{"json", "markdown", "github-summary", "sarif", "github-actions", "gitlab-codequality", "quiet"} {
		t.Run(format, func(t *testing.T) {
			legacy, err := appaudit.AuditSQL(t.Context(), appaudit.Request{SQL: sql, Dialect: spec.DialectMySQL})
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"--file", path, "--fail-on", "none"}
			quiet := format == "quiet"
			if quiet {
				args = append(args, "--quiet")
			} else {
				args = append(args, "--format", format)
			}
			want, err := renderResult(format, quiet, legacy, legacyContext, path, false, "none")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasSuffix(want, []byte("\n")) {
				want = append(want, '\n')
			}
			if got := runMultiFileAudit(t, exitOK, args...); got != string(want) {
				t.Fatalf("single-input bytes changed:\ngot %q\nwant %q", got, want)
			}
		})
	}
}
