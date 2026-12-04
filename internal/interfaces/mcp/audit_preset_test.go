package mcpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestAuditSQLPresetAndConflict(t *testing.T) {
	t.Parallel()

	t.Run("safety preset passes UPDATE with LIMIT and suppresses style findings on CREATE TABLE", func(t *testing.T) {
		result := callAuditSQL(t, map[string]any{
			"sql":     "UPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;",
			"dialect": "mysql",
			"preset":  "safety",
		})
		body := requireAuditStructuredMap(t, result)
		if body["verdict"] != "pass" {
			t.Fatalf("expected pass under safety preset, got %#v", body["verdict"])
		}

		ddlResult := callAuditSQL(t, map[string]any{
			"sql":     "CREATE TABLE users (id INT NOT NULL AUTO_INCREMENT PRIMARY KEY, email VARCHAR(255) NOT NULL, bio TEXT);",
			"dialect": "mysql",
			"preset":  "safety",
		})
		ddlBody := requireAuditStructuredMap(t, ddlResult)
		summary, _ := ddlBody["summary"].(map[string]any)
		if summary["blockers"] != float64(0) || summary["warnings"] != float64(0) || summary["notices"] != float64(0) {
			t.Fatalf("expected 0 findings under safety preset, got summary=%#v", summary)
		}
	})

	t.Run("safety preset still rejects DELETE without WHERE", func(t *testing.T) {
		result := callAuditSQL(t, map[string]any{
			"sql":     "DELETE FROM users;",
			"dialect": "mysql",
			"preset":  "safety",
		})
		body := requireAuditStructuredMap(t, result)
		if body["verdict"] != "reject" {
			t.Fatalf("expected reject under safety preset, got %#v", body["verdict"])
		}
	})

	t.Run("invalid preset returns bad_request tool error", func(t *testing.T) {
		session := newRuleToolSession(t)
		res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":    "DELETE FROM users;",
				"preset": "bogus",
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected tool error for invalid preset")
		}
		errBody := requireToolErrorBody(t, res)
		if errBody["code"] != "bad_request" {
			t.Fatalf("expected bad_request, got %#v", errBody)
		}
		if !strings.Contains(errBody["message"].(string), "unsupported preset") {
			t.Fatalf("unexpected message: %#v", errBody["message"])
		}
	})

	t.Run("conflicting preset returns bad_request tool error", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
		if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		session := newRuleToolSession(t)
		res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":         "DELETE FROM users;",
				"config_path": cfgPath,
				"preset":      "standard",
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if !res.IsError {
			t.Fatal("expected tool error for preset conflict")
		}
		errBody := requireToolErrorBody(t, res)
		if errBody["code"] != "bad_request" {
			t.Fatalf("expected bad_request, got %#v", errBody)
		}
		if !strings.Contains(errBody["message"].(string), "preset conflict") {
			t.Fatalf("unexpected message: %#v", errBody["message"])
		}
	})

	t.Run("config_path with preset and overrides applies incrementally", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
		if err := os.WriteFile(cfgPath, []byte("preset: safety\noverrides:\n  dml.where.require:\n    level: warning\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		result := callAuditSQL(t, map[string]any{
			"sql":         "DELETE FROM users;",
			"dialect":     "mysql",
			"config_path": cfgPath,
		})
		body := requireAuditStructuredMap(t, result)
		if body["verdict"] != "review" {
			t.Fatalf("expected review after incremental override, got %#v", body["verdict"])
		}
	})
}

func TestAuditSQLPresetPreflightPrecedesConnection(t *testing.T) {
	dir := t.TempDir()
	connectionsPath := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(connectionsPath, []byte(`
connections:
  prod_readonly:
    host: 127.0.0.1
    port: 1
    user: audit_bot
    schema: app
    dialect: mysql
    password: secret
`), 0o600); err != nil {
		t.Fatalf("write connections: %v", err)
	}
	cfgPath := filepath.Join(dir, "deltascope.yaml")
	if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	previous := prepareMetadataAudit
	prepareCalled := false
	prepareMetadataAudit = func(_ context.Context, _ auditmeta.Request) (*auditmeta.PreparedAudit, error) {
		prepareCalled = true
		return nil, errors.New("prepare must not run before preset preflight")
	}
	t.Cleanup(func() { prepareMetadataAudit = previous })

	session, err := connectClientSession(context.Background(), NewServer(Config{
		Version:         "test-version",
		ConnectionsPath: connectionsPath,
	}))
	if err != nil {
		t.Fatalf("connect session: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })

	cases := []struct {
		name    string
		args    map[string]any
		wantSub string
	}{
		{
			name: "invalid preset precedes connection open",
			args: map[string]any{
				"sql":            "DELETE FROM users;",
				"dialect":        "mysql",
				"preset":         "bogus",
				"connection_ref": "prod_readonly",
			},
			wantSub: "unsupported preset",
		},
		{
			name: "conflicting preset precedes connection open",
			args: map[string]any{
				"sql":            "DELETE FROM users;",
				"dialect":        "mysql",
				"config_path":    cfgPath,
				"preset":         "standard",
				"connection_ref": "prod_readonly",
			},
			wantSub: "preset conflict",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prepareCalled = false
			res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
				Name:      "audit_sql",
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("call audit_sql: %v", err)
			}
			if !res.IsError {
				t.Fatal("expected tool error before metadata connection")
			}
			errBody := requireToolErrorBody(t, res)
			if errBody["code"] != "bad_request" {
				t.Fatalf("expected bad_request before connection, got %#v", errBody)
			}
			if !strings.Contains(errBody["message"].(string), tc.wantSub) {
				t.Fatalf("expected message containing %q, got %#v", tc.wantSub, errBody["message"])
			}
			if prepareCalled {
				t.Fatal("metadata prepare must not run before preset preflight")
			}
		})
	}
}
