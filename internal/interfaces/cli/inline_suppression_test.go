// Package cli verifies inline SQL suppression across CLI audit formats, exit codes, and config commands.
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

func TestCLIInlineSuppressionFormatsExitCodesAndConfigCommands(t *testing.T) {
	warningCfg := writeLintConfig(t, `
preset: standard
`)
	allowBlockerCfg := writeLintConfig(t, `
preset: safety
inline_suppression:
  enabled: true
  allow_blocker: true
`)

	warningSQL := "-- deltascope:ignore dml.limit.forbid reason=\"bounded batch update\"\nUPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;\n"
	blockerSQL := "-- deltascope:ignore dml.where.require reason=\"controlled cleanup\"\nDELETE FROM users;\n"

	t.Run("suppressed warning exits 0 under --fail-on warning and surfaces across json/markdown/sarif/github-summary", func(t *testing.T) {
		sqlPath := filepath.Join(t.TempDir(), "migration.sql")
		if err := os.WriteFile(sqlPath, []byte(warningSQL), 0o600); err != nil {
			t.Fatalf("write sql: %v", err)
		}

		// JSON
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "json", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("json exit = %d, want 0; stderr=%q stdout=%q", code, errBuf.String(), out.String())
		}
		var payload struct {
			Verdict         string `json:"verdict"`
			FailOnTriggered bool   `json:"fail_on_triggered"`
			Summary         struct {
				Warnings   int `json:"warnings"`
				Suppressed int `json:"suppressed"`
			} `json:"summary"`
			Statements []struct {
				SuppressedFindings []struct {
					RuleID string `json:"rule_id"`
					Reason string `json:"reason"`
				} `json:"suppressed_findings"`
			} `json:"statements"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode json: %v\n%s", err, out.String())
		}
		if payload.Verdict != "pass" || payload.FailOnTriggered || payload.Summary.Warnings != 0 || payload.Summary.Suppressed != 1 {
			t.Fatalf("unexpected CLI JSON payload: %+v", payload)
		}
		if len(payload.Statements[0].SuppressedFindings) != 1 || payload.Statements[0].SuppressedFindings[0].Reason != "bounded batch update" {
			t.Fatalf("unexpected CLI suppressed_findings: %+v", payload.Statements[0].SuppressedFindings)
		}

		// Markdown
		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "markdown", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("markdown exit = %d, want 0; stderr=%q", code, errBuf.String())
		}
		for _, want := range []string{"- Suppressed: 1", "### Suppressed Findings", "[suppressed warning] `dml.limit.forbid`", "(reason: bounded batch update)"} {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("markdown missing %q:\n%s", want, out.String())
			}
		}

		// SARIF
		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "sarif", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("sarif exit = %d, want 0; stderr=%q", code, errBuf.String())
		}
		if !strings.Contains(out.String(), `"kind":"inSource"`) || !strings.Contains(out.String(), `"justification":"bounded batch update"`) {
			t.Fatalf("sarif missing inSource suppression:\n%s", out.String())
		}

		// GitHub Summary
		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "github-summary", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("github-summary exit = %d, want 0; stderr=%q", code, errBuf.String())
		}
		if !strings.Contains(out.String(), "| Suppressed | 1 |") || !strings.Contains(out.String(), "## Suppressed Findings") {
			t.Fatalf("github-summary missing suppressed info:\n%s", out.String())
		}

		// GitHub Actions & GitLab Code Quality emit no active issues for suppressed findings.
		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "github-actions", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK || strings.TrimSpace(out.String()) != "" {
			t.Fatalf("github-actions should emit no annotations for suppressed finding: code=%d out=%q", code, out.String())
		}

		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--file", sqlPath, "--config", warningCfg, "--format", "gitlab-codequality", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK || strings.TrimSpace(out.String()) != "[]" {
			t.Fatalf("gitlab-codequality should emit [] for suppressed finding: code=%d out=%q", code, out.String())
		}
	})

	t.Run("default policy keeps exit 1 for refused blocker and allow_blocker exits 0", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", blockerSQL, "--preset", "safety", "--format", "json", "--fail-on", "blocker",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitAudit {
			t.Fatalf("default blocker suppression exit = %d, want %d; out=%s stderr=%s", code, exitAudit, out.String(), errBuf.String())
		}
		if !strings.Contains(out.String(), `"blocker_disallowed"`) {
			t.Fatalf("expected blocker_disallowed in JSON output:\n%s", out.String())
		}

		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"audit", "--sql", blockerSQL, "--config", allowBlockerCfg, "--format", "json", "--fail-on", "blocker",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("allow_blocker exit = %d, want 0; out=%s stderr=%s", code, out.String(), errBuf.String())
		}
	})

	t.Run("config lint --strict and config status accept inline_suppression cleanly", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), []string{
			"config", "lint", "--file", allowBlockerCfg, "--strict",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK || strings.TrimSpace(out.String()) != "Config OK" {
			t.Fatalf("config lint --strict failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}

		out.Reset()
		errBuf.Reset()
		code = Execute(context.Background(), []string{
			"config", "status", "dml.where.require", "--config", allowBlockerCfg,
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("config status failed: code=%d out=%q err=%q", code, out.String(), errBuf.String())
		}
	})

	t.Run("config init and config show-default expose inline_suppression defaults and lint clean", func(t *testing.T) {
		var initOut, showOut, starterOut, errBuf bytes.Buffer
		if code := Execute(context.Background(), []string{"config", "init"}, strings.NewReader(""), &initOut, &errBuf); code != exitOK {
			t.Fatalf("config init exit=%d err=%q", code, errBuf.String())
		}
		errBuf.Reset()
		if code := Execute(context.Background(), []string{"config", "show-default"}, strings.NewReader(""), &showOut, &errBuf); code != exitOK {
			t.Fatalf("config show-default exit=%d err=%q", code, errBuf.String())
		}
		if initOut.String() != showOut.String() {
			t.Fatal("config show-default must stay byte-identical to config init")
		}
		for _, want := range []string{"inline_suppression:\n", "  enabled: true\n", "  allow_blocker: false\n"} {
			if !strings.Contains(initOut.String(), want) {
				t.Fatalf("config init missing %q", want)
			}
		}

		errBuf.Reset()
		if code := Execute(context.Background(), []string{"config", "init", "--preset", "standard"}, strings.NewReader(""), &starterOut, &errBuf); code != exitOK {
			t.Fatalf("config init --preset standard exit=%d err=%q", code, errBuf.String())
		}
		if !strings.Contains(starterOut.String(), "inline_suppression:\n  enabled: true\n  allow_blocker: false\n") {
			t.Fatalf("preset starter missing inline_suppression block:\n%s", starterOut.String())
		}
	})

	t.Run("rejected directives alone never change Verdict, fail_on_triggered, or exit code", func(t *testing.T) {
		sql := "-- deltascope:ignore ddl.no.such.rule reason=\"bad rule\"\n-- deltascope:ignore * reason=\"bad syntax\"\nUPDATE users SET email = 'a@b.com' WHERE id = 1;\n-- deltascope:ignore ddl.table.comment.require reason=\"dangling orphan\"\n"
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", sql, "--preset", "safety", "--format", "json", "--fail-on", "notice",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitOK {
			t.Fatalf("expected exit 0 when only rejected suppressions exist, got %d; out=%s err=%s", code, out.String(), errBuf.String())
		}
		var payload struct {
			Verdict              string `json:"verdict"`
			FailOnTriggered      bool   `json:"fail_on_triggered"`
			RejectedSuppressions []struct {
				Status string `json:"status"`
			} `json:"rejected_suppressions"`
			Statements []struct {
				RejectedSuppressions []struct {
					Status string `json:"status"`
				} `json:"rejected_suppressions"`
			} `json:"statements"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode json: %v\n%s", err, out.String())
		}
		if payload.Verdict != "pass" || payload.FailOnTriggered {
			t.Fatalf("rejected directives must not change verdict/fail_on_triggered: %+v", payload)
		}
		if len(payload.Statements) != 1 || len(payload.Statements[0].RejectedSuppressions) != 2 || len(payload.RejectedSuppressions) != 1 {
			t.Fatalf("expected explicit rejected suppressions in payload: %+v", payload)
		}
	})

	t.Run("suppressing warning leaves unrelated EvidenceGap tripping --fail-on warning", func(t *testing.T) {
		sql := "-- deltascope:ignore dml.limit.forbid reason=\"bounded\"\nUPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;\nALTER TABLE users DROP COLUMN legacy_col;\n"
		var out, errBuf bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", sql, "--preset", "standard", "--format", "json", "--fail-on", "warning",
		}, strings.NewReader(""), &out, &errBuf)
		if code != exitAudit {
			t.Fatalf("expected exit %d due to remaining EvidenceGap under --fail-on warning, got %d; out=%s err=%s", exitAudit, code, out.String(), errBuf.String())
		}
		var payload struct {
			Verdict         string `json:"verdict"`
			FailOnTriggered bool   `json:"fail_on_triggered"`
			Summary         struct {
				Warnings   int `json:"warnings"`
				Suppressed int `json:"suppressed"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("decode json: %v\n%s", err, out.String())
		}
		if payload.Verdict != "review" || !payload.FailOnTriggered || payload.Summary.Warnings != 0 || payload.Summary.Suppressed != 1 {
			t.Fatalf("unexpected verdict/summary with suppressed warning + evidence gap: %+v", payload)
		}
	})
}
