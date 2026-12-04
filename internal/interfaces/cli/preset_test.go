// Package cli verifies built-in policy presets across CLI commands.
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

func TestAuditPresetFlagAndConflictExitCodes(t *testing.T) {
	realWorldSQL := "CREATE TABLE users (id INT NOT NULL AUTO_INCREMENT PRIMARY KEY, email VARCHAR(255) NOT NULL, bio TEXT);"

	t.Run("audit with --preset safety emits zero findings on real-world CREATE TABLE", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", realWorldSQL, "--dialect", "mysql", "--preset", "safety", "--format", "json",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
		}
		var payload struct {
			Verdict string `json:"verdict"`
			Summary struct {
				Blockers int `json:"blockers"`
				Warnings int `json:"warnings"`
				Notices  int `json:"notices"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		if payload.Summary.Blockers != 0 || payload.Summary.Warnings != 0 || payload.Summary.Notices != 0 {
			t.Fatalf("expected 0 findings under safety preset, got %+v", payload.Summary)
		}
	})

	t.Run("audit with --preset safety passes UPDATE with LIMIT", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", "UPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;", "--dialect", "mysql", "--preset", "safety", "--format", "json",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
			t.Fatalf("unmarshal json: %v", err)
		}
		if payload["verdict"] != "pass" {
			t.Fatalf("expected verdict pass, got %#v", payload["verdict"])
		}
	})

	t.Run("audit with --preset safety still rejects DELETE without WHERE", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", "DELETE FROM users;", "--dialect", "mysql", "--preset", "safety", "--format", "json",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitAudit {
			t.Fatalf("expected exit %d, got %d stderr=%q", exitAudit, code, stderr.String())
		}
	})

	t.Run("audit rejects invalid preset with exit 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", "DELETE FROM users;", "--preset", "bogus",
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser {
			t.Fatalf("expected exit %d, got %d stderr=%q", exitUser, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "unsupported preset") {
			t.Fatalf("expected unsupported preset error, got %q", stderr.String())
		}
	})

	t.Run("audit rejects conflicting preset with exit 2", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "preset: standard\n")
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{
			"audit", "--sql", "DELETE FROM users;", "--preset", "safety", "--config", cfgPath,
		}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser {
			t.Fatalf("expected exit %d, got %d stderr=%q", exitUser, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "preset conflict") {
			t.Fatalf("expected preset conflict error, got %q", stderr.String())
		}
	})

	t.Run("audit preflights invalid and conflicting presets before opening metadata connection", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "preset: safety\n")
		cases := []struct {
			name    string
			args    []string
			wantSub string
		}{
			{
				name: "invalid preset wins over unreachable host",
				args: []string{
					"audit", "--sql", "DELETE FROM users;", "--preset", "bogus",
					"--host", "127.0.0.1", "--port", "1", "--user", "root", "--schema", "app",
				},
				wantSub: "unsupported preset",
			},
			{
				name: "conflicting preset wins over unreachable host",
				args: []string{
					"audit", "--sql", "DELETE FROM users;", "--preset", "standard", "--config", cfgPath,
					"--host", "127.0.0.1", "--port", "1", "--user", "root", "--schema", "app",
				},
				wantSub: "preset conflict",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				code := Execute(context.Background(), tc.args, strings.NewReader(""), &stdout, &stderr)
				if code != exitUser {
					t.Fatalf("expected exit %d before connection open, got %d stderr=%q", exitUser, code, stderr.String())
				}
				if !strings.Contains(stderr.String(), tc.wantSub) {
					t.Fatalf("expected %q in stderr, got %q", tc.wantSub, stderr.String())
				}
				if strings.Contains(stderr.String(), "connection") || strings.Contains(stderr.String(), "refused") {
					t.Fatalf("metadata connection must not be attempted before preset preflight, got %q", stderr.String())
				}
			})
		}
	})
}

func TestConfigInitAndShowDefaultWithPreset(t *testing.T) {
	for _, preset := range []string{"safety", "standard", "strict"} {
		t.Run("config init --preset "+preset+" lints clean", func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Execute(context.Background(), []string{"config", "init", "--preset", preset}, strings.NewReader(""), &stdout, &stderr)
			if code != exitOK {
				t.Fatalf("config init --preset %s failed: code=%d stderr=%q", preset, code, stderr.String())
			}
			body := stdout.String()
			if !strings.Contains(body, "preset: "+preset) {
				t.Fatalf("expected starter config to contain preset: %s, got:\n%s", preset, body)
			}
			if !strings.Contains(body, "# overrides:") {
				t.Fatalf("expected starter config to show commented overrides example, got:\n%s", body)
			}
			if strings.Contains(body, "\nrules:\n") {
				t.Fatalf("expected compact starter config without full rules dump, got:\n%s", body)
			}

			path := filepath.Join(t.TempDir(), "starter.yaml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write starter: %v", err)
			}
			lintCode, lintOut, lintErr := runConfigLint(t, "config", "lint", "--file", path, "--strict")
			if lintCode != exitOK || strings.TrimSpace(lintOut) != "Config OK" {
				t.Fatalf("starter config failed strict lint: code=%d stdout=%q stderr=%q", lintCode, lintOut, lintErr)
			}

			// Uncommenting the overrides example must also pass strict lint.
			uncommented := strings.ReplaceAll(body, "# overrides:", "overrides:")
			uncommented = strings.ReplaceAll(uncommented, "#   ", "  ")
			if err := os.WriteFile(path, []byte(uncommented), 0o600); err != nil {
				t.Fatalf("write uncommented starter: %v", err)
			}
			lintCode, lintOut, lintErr = runConfigLint(t, "config", "lint", "--file", path, "--strict")
			if lintCode != exitOK || strings.TrimSpace(lintOut) != "Config OK" {
				t.Fatalf("uncommented starter config failed strict lint: code=%d stdout=%q stderr=%q\nbody:\n%s", lintCode, lintOut, lintErr, uncommented)
			}
		})
	}

	t.Run("config init without preset keeps full rules template", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"config", "init"}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("config init failed: code=%d stderr=%q", code, stderr.String())
		}
		if !strings.HasPrefix(stdout.String(), "rules:\n") {
			t.Fatalf("expected legacy full template starting with rules:, got prefix %q", stdout.String()[:min(len(stdout.String()), 40)])
		}
	})

	t.Run("config show-default --preset safety reflects disabled style rules and lints clean", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"config", "show-default", "--preset", "safety"}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("config show-default --preset safety failed: code=%d stderr=%q", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "  ddl.table.comment.require:\n    enabled: false\n") {
			t.Fatalf("expected ddl.table.comment.require enabled: false in safety show-default")
		}
		if !strings.Contains(out, "  dml.where.require:\n    enabled: true\n") {
			t.Fatalf("expected dml.where.require enabled: true in safety show-default")
		}
		path := filepath.Join(t.TempDir(), "show-default-safety.yaml")
		if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
			t.Fatalf("write show-default: %v", err)
		}
		lintCode, lintOut, lintErr := runConfigLint(t, "config", "lint", "--file", path, "--strict")
		if lintCode != exitOK || strings.TrimSpace(lintOut) != "Config OK" {
			t.Fatalf("show-default --preset safety failed strict lint: code=%d stdout=%q stderr=%q", lintCode, lintOut, lintErr)
		}
	})

	t.Run("invalid preset exits 2 for config init and config show-default", func(t *testing.T) {
		for _, args := range [][]string{
			{"config", "init", "--preset", "bogus"},
			{"config", "show-default", "--preset", "bogus"},
		} {
			var stdout, stderr bytes.Buffer
			code := Execute(context.Background(), args, strings.NewReader(""), &stdout, &stderr)
			if code != exitUser {
				t.Fatalf("%v: expected exit %d, got %d stderr=%q", args, exitUser, code, stderr.String())
			}
		}
	})
}

func TestConfigStatusWithPresetAndOverrides(t *testing.T) {
	t.Run("config status with --preset safety reports OFF for comment rule", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"config", "status", "ddl.table.comment.require", "--preset", "safety"}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d stderr=%q", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "  OFF\n") || !strings.Contains(stdout.String(), `preset "safety"`) {
			t.Fatalf("unexpected config status output:\n%s", stdout.String())
		}
	})

	t.Run("config status with overrides reports ON and incremental merge message", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "preset: safety\noverrides:\n  dml.where.require:\n    level: warning\n")
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"config", "status", "dml.where.require", "--config", cfgPath}, strings.NewReader(""), &stdout, &stderr)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d stderr=%q", code, stderr.String())
		}
		out := stdout.String()
		if !strings.Contains(out, "  ON\n") || !strings.Contains(out, "warning") || !strings.Contains(out, "overrides specified fields") {
			t.Fatalf("unexpected config status output:\n%s", out)
		}
	})

	t.Run("config status rejects preset conflict with exit 2", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "preset: safety\n")
		var stdout, stderr bytes.Buffer
		code := Execute(context.Background(), []string{"config", "status", "dml.where.require", "--config", cfgPath, "--preset", "standard"}, strings.NewReader(""), &stdout, &stderr)
		if code != exitUser {
			t.Fatalf("expected exit %d, got %d stderr=%q", exitUser, code, stderr.String())
		}
	})
}

func TestConfigLintWithPresetFlag(t *testing.T) {
	t.Run("config lint --preset safety evaluates rules baseline when file omits preset", func(t *testing.T) {
		cfgPath := writeLintConfig(t, `
rules:
  ddl.table.comment.require:
    level: warning
    params:
      required: true
  dml.where.require:
    level: warning
    params:
      required: true
`)
		code, stdout, stderr := runConfigLint(t, "config", "lint", "--file", cfgPath, "--preset", "safety")
		if code != exitOK {
			t.Fatalf("expected exit 0 for advisory warning, got %d stderr=%q stdout=%q", code, stderr, stdout)
		}
		if strings.Contains(stdout, "ddl.table.comment.require") {
			t.Fatalf("expected safety baseline to suppress enabled warning for ddl.table.comment.require, got:\n%s", stdout)
		}
		if !strings.Contains(stdout, "dml.where.require is OFF") {
			t.Fatalf("expected dml.where.require warning under safety baseline, got:\n%s", stdout)
		}
		wantHandoff := "deltascope config status dml.where.require --config " + cfgPath + " --preset safety"
		if !strings.Contains(stdout, wantHandoff) {
			t.Fatalf("expected handoff %q, got:\n%s", wantHandoff, stdout)
		}
	})

	t.Run("config lint --preset rejects conflicting file preset with exit 2", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "preset: safety\n")
		code, _, stderr := runConfigLint(t, "config", "lint", "--file", cfgPath, "--preset", "standard")
		if code != exitUser {
			t.Fatalf("expected exit %d for preset conflict, got %d stderr=%q", exitUser, code, stderr)
		}
		if !strings.Contains(stderr, "preset conflict") {
			t.Fatalf("expected preset conflict error, got %q", stderr)
		}
	})

	t.Run("config lint --preset rejects invalid preset with exit 2", func(t *testing.T) {
		cfgPath := writeLintConfig(t, "overrides:\n  dml.where.require:\n    level: warning\n")
		code, _, stderr := runConfigLint(t, "config", "lint", "--file", cfgPath, "--preset", "bogus")
		if code != exitUser {
			t.Fatalf("expected exit %d for invalid preset, got %d stderr=%q", exitUser, code, stderr)
		}
		if !strings.Contains(stderr, "unsupported preset") {
			t.Fatalf("expected unsupported preset error, got %q", stderr)
		}
	})
}

func TestQueryAccessDoesNotExposePresetFlag(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Execute(context.Background(), []string{"query-access", "analyze", "--help"}, strings.NewReader(""), &stdout, &stderr)
	if code != exitOK {
		t.Fatalf("query-access help failed: code=%d stderr=%q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "--preset") {
		t.Fatalf("query-access analyze --help must not advertise audit-only --preset flag:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Execute(context.Background(), []string{"query-access", "analyze", "--sql", "SELECT 1", "--preset", "safety"}, strings.NewReader(""), &stdout, &stderr)
	if code == exitOK {
		t.Fatalf("expected query-access analyze --preset to fail, got exit 0")
	}
}
