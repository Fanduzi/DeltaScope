//go:build e2e && tls

// Package main verifies MCP TLS connection handling, CA validation, and bounded
// TLS error classification end-to-end over real stdio JSON-RPC.
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTLSMCPHandshakeFailureClassificationsOverStdio(t *testing.T) {
	ctx := context.Background()
	binPath := tlsBuildMCPBinary(t)

	dir := t.TempDir()
	trustedCAPEM, trustedCACert, trustedCAKey := tlsGenerateCA(t, "mcp-e2e-trusted-ca")
	_, untrustedCACert, untrustedCAKey := tlsGenerateCA(t, "mcp-e2e-untrusted-ca")

	trustedCAPath := filepath.Join(dir, "trusted-ca.pem")
	if err := os.WriteFile(trustedCAPath, trustedCAPEM, 0o600); err != nil {
		t.Fatalf("write trusted CA: %v", err)
	}
	invalidPEMPath := filepath.Join(dir, "invalid-ca.pem")
	if err := os.WriteFile(invalidPEMPath, []byte("not-a-valid-pem-certificate-secret-token"), 0o600); err != nil {
		t.Fatalf("write invalid PEM: %v", err)
	}
	missingCAPath := filepath.Join(dir, "missing-secret-ca.pem")

	untrustedCert := tlsGenerateServerCert(t, untrustedCACert, untrustedCAKey, "untrusted-loopback", []string{"localhost"}, []net.IP{net.ParseIP("127.0.0.1")})
	wrongHostCert := tlsGenerateServerCert(t, trustedCACert, trustedCAKey, "wrong-host.example.com", []string{"wrong-host.example.com"}, nil)

	pgRefusePort := startPGSSLProbeServer(t, "refuse", tls.Certificate{})
	pgUntrustedPort := startPGSSLProbeServer(t, "tls", untrustedCert)
	pgMismatchPort := startPGSSLProbeServer(t, "tls", wrongHostCert)
	pgBadHandshakePort := startPGSSLProbeServer(t, "bad_handshake", tls.Certificate{})
	chUntrustedPort := startDirectTLSProbeServer(t, untrustedCert)
	chMismatchPort := startDirectTLSProbeServer(t, wrongHostCert)

	connectionsPath := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(connectionsPath, []byte(fmt.Sprintf(`
connections:
  pg_untrusted_ref:
    host: 127.0.0.1
    port: %d
    user: audit_user
    password: secret-ref-password
    database: app
    schema: app
    dialect: postgresql
    tls_mode: enabled
    tls_ca_file: %s
  invalid_pem_ref:
    host: 127.0.0.1
    port: %d
    user: audit_user
    password: secret-ref-password
    dialect: mysql
    tls_mode: enabled
    tls_ca_file: %s
`, pgUntrustedPort, trustedCAPath, pgUntrustedPort, invalidPEMPath)), 0o600); err != nil {
		t.Fatalf("write connections.yaml: %v", err)
	}

	session := tlsConnectMCPSession(t, ctx, binPath, []string{"-connections-path", connectionsPath}, nil)

	for _, tc := range []struct {
		name        string
		args        map[string]any
		wantCode    string
		wantMessage string
	}{
		{
			name: "pg_tls_not_offered",
			args: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            pgRefusePort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"schema":          "app",
					"dialect":         "postgresql",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS server did not offer TLS",
		},
		{
			name: "pg_tls_unknown_ca",
			args: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            pgUntrustedPort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"schema":          "app",
					"dialect":         "postgresql",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS unknown certificate authority",
		},
		{
			name: "pg_tls_unknown_ca_via_connection_ref",
			args: map[string]any{
				"sql":            "DELETE FROM app.users WHERE id = 1",
				"connection_ref": "pg_untrusted_ref",
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS unknown certificate authority",
		},
		{
			name: "pg_tls_hostname_mismatch",
			args: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            pgMismatchPort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"schema":          "app",
					"dialect":         "postgresql",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS hostname mismatch",
		},
		{
			name: "pg_tls_handshake_failed",
			args: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            pgBadHandshakePort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"schema":          "app",
					"dialect":         "postgresql",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS handshake failed",
		},
		{
			name: "clickhouse_tls_unknown_ca",
			args: map[string]any{
				"sql":     "ALTER TABLE events ADD COLUMN tag String",
				"dialect": "clickhouse",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            chUntrustedPort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"dialect":         "clickhouse",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS unknown certificate authority",
		},
		{
			name: "clickhouse_tls_hostname_mismatch",
			args: map[string]any{
				"sql":     "ALTER TABLE events ADD COLUMN tag String",
				"dialect": "clickhouse",
				"connection": map[string]any{
					"host":            "127.0.0.1",
					"port":            chMismatchPort,
					"user":            "audit_user",
					"password":        "secret-inline-password",
					"database":        "app",
					"dialect":         "clickhouse",
					"connect_timeout": "3s",
					"tls_mode":        "enabled",
					"tls_ca_file":     trustedCAPath,
				},
			},
			wantCode:    "connection_failed",
			wantMessage: "TLS hostname mismatch",
		},
		{
			name: "invalid_tls_mode_fail_closed",
			args: map[string]any{
				"sql": "SELECT 1",
				"connection": map[string]any{
					"host":     "127.0.0.1",
					"user":     "audit_user",
					"password": "secret-inline-password",
					"tls_mode": "skip-verify",
				},
			},
			wantCode:    "connection_invalid",
			wantMessage: "invalid connection tls_mode: must be disabled or enabled",
		},
		{
			name: "missing_ca_file_fail_closed",
			args: map[string]any{
				"sql": "SELECT 1",
				"connection": map[string]any{
					"host":        "127.0.0.1",
					"user":        "audit_user",
					"password":    "secret-inline-password",
					"tls_mode":    "enabled",
					"tls_ca_file": missingCAPath,
				},
			},
			wantCode:    "connection_invalid",
			wantMessage: "connection tls_ca_file cannot be read",
		},
		{
			name: "invalid_pem_via_connection_ref_fail_closed",
			args: map[string]any{
				"sql":            "SELECT 1",
				"connection_ref": "invalid_pem_ref",
			},
			wantCode:    "connection_invalid",
			wantMessage: "connection tls_ca_file is not a valid PEM certificate",
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
				Name:      "audit_sql",
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("call audit_sql: %v", err)
			}
			tlsAssertToolError(t, result, tc.wantCode, tc.wantMessage)
			tlsAssertNoLeaks(t, result, dir, trustedCAPath, invalidPEMPath, missingCAPath, "secret-inline-password", "secret-ref-password", "audit_user", "wrong-host.example.com")
		})
	}
}

func TestTLSMCPDockerAuditMySQLAndPostgreSQL(t *testing.T) {
	ctx := context.Background()
	binPath := tlsBuildMCPBinary(t)
	env := resolveOrStartDockerTLSFixtures(t)

	connectionsDir := t.TempDir()
	connectionsPath := filepath.Join(connectionsDir, "connections.yaml")
	if err := os.WriteFile(connectionsPath, []byte(fmt.Sprintf(`
connections:
  mysql_tls:
    host: localhost
    port: %d
    user: root
    password_env: MCP_TLS_E2E_PASSWORD
    schema: app
    dialect: mysql
    tls_mode: enabled
    tls_ca_file: %s
  pg_tls:
    host: localhost
    port: %d
    user: root
    password_env: MCP_TLS_E2E_PASSWORD
    database: app
    schema: app
    dialect: postgresql
    tls_mode: enabled
    tls_ca_file: %s
`, env.mysqlPort, env.trustedCAFile, env.pgPort, env.trustedCAFile)), 0o600); err != nil {
		t.Fatalf("write connections.yaml: %v", err)
	}

	session := tlsConnectMCPSession(t, ctx, binPath, []string{"-connections-path", connectionsPath}, []string{"MCP_TLS_E2E_PASSWORD=root"})

	t.Run("mysql_trusted_direct", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "mysql",
				"connection": map[string]any{
					"host":        "localhost",
					"port":        env.mysqlPort,
					"user":        "root",
					"password":    "root",
					"schema":      "app",
					"dialect":     "mysql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("expected metadata-aware MySQL TLS audit success, got %#v", result)
		}
		body := tlsRequireStructuredMap(t, result)
		ctxVal := body["context"].(map[string]any)
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "mysql" || ctxVal["schema"] != "app" || ctxVal["metadata_source"] != "direct" {
			t.Fatalf("unexpected context: %#v", ctxVal)
		}
	})

	t.Run("mysql_trusted_connection_ref", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":            "DELETE FROM app.users WHERE id = 1",
				"connection_ref": "mysql_tls",
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("expected MySQL TLS connection_ref success, got %#v", result)
		}
		body := tlsRequireStructuredMap(t, result)
		ctxVal := body["context"].(map[string]any)
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "mysql" || ctxVal["metadata_source"] != "connection_ref" {
			t.Fatalf("unexpected context: %#v", ctxVal)
		}
	})

	t.Run("mysql_untrusted_ca", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "mysql",
				"connection": map[string]any{
					"host":        "localhost",
					"port":        env.mysqlUntrustedPort,
					"user":        "root",
					"password":    "root",
					"schema":      "app",
					"dialect":     "mysql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		tlsAssertToolError(t, result, "connection_failed", "TLS unknown certificate authority")
		tlsAssertNoLeaks(t, result, env.trustedCAFile, "root", strconv.Itoa(env.mysqlUntrustedPort))
	})

	t.Run("mysql_hostname_mismatch", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "mysql",
				"connection": map[string]any{
					"host":        "127.0.0.1",
					"port":        env.mysqlPort,
					"user":        "root",
					"password":    "root",
					"schema":      "app",
					"dialect":     "mysql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		tlsAssertToolError(t, result, "connection_failed", "TLS hostname mismatch")
		tlsAssertNoLeaks(t, result, env.trustedCAFile, "root", "127.0.0.1", strconv.Itoa(env.mysqlPort))
	})

	t.Run("postgresql_trusted_direct", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":        "localhost",
					"port":        env.pgPort,
					"user":        "root",
					"password":    "root",
					"database":    "app",
					"schema":      "app",
					"dialect":     "postgresql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("expected metadata-aware PostgreSQL TLS audit success, got %#v", result)
		}
		body := tlsRequireStructuredMap(t, result)
		ctxVal := body["context"].(map[string]any)
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "postgresql" || ctxVal["schema"] != "app" || ctxVal["metadata_source"] != "direct" {
			t.Fatalf("unexpected context: %#v", ctxVal)
		}
	})

	t.Run("postgresql_trusted_connection_ref", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":            "DELETE FROM app.users WHERE id = 1",
				"connection_ref": "pg_tls",
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		if result == nil || result.IsError {
			t.Fatalf("expected PostgreSQL TLS connection_ref success, got %#v", result)
		}
		body := tlsRequireStructuredMap(t, result)
		ctxVal := body["context"].(map[string]any)
		if ctxVal["mode"] != "metadata-aware" || ctxVal["dialect"] != "postgresql" || ctxVal["metadata_source"] != "connection_ref" {
			t.Fatalf("unexpected context: %#v", ctxVal)
		}
	})

	t.Run("postgresql_untrusted_ca", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":        "localhost",
					"port":        env.pgUntrustedPort,
					"user":        "root",
					"password":    "root",
					"database":    "app",
					"schema":      "app",
					"dialect":     "postgresql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		tlsAssertToolError(t, result, "connection_failed", "TLS unknown certificate authority")
		tlsAssertNoLeaks(t, result, env.trustedCAFile, "root", strconv.Itoa(env.pgUntrustedPort))
	})

	t.Run("postgresql_hostname_mismatch", func(t *testing.T) {
		result, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
			Name: "audit_sql",
			Arguments: map[string]any{
				"sql":     "DELETE FROM app.users WHERE id = 1",
				"dialect": "postgresql",
				"connection": map[string]any{
					"host":        "127.0.0.1",
					"port":        env.pgPort,
					"user":        "root",
					"password":    "root",
					"database":    "app",
					"schema":      "app",
					"dialect":     "postgresql",
					"tls_mode":    "enabled",
					"tls_ca_file": env.trustedCAFile,
				},
			},
		})
		if err != nil {
			t.Fatalf("call audit_sql: %v", err)
		}
		tlsAssertToolError(t, result, "connection_failed", "TLS hostname mismatch")
		tlsAssertNoLeaks(t, result, env.trustedCAFile, "root", "127.0.0.1", strconv.Itoa(env.pgPort))
	})
}

type tlsDockerEnv struct {
	trustedCAFile      string
	mysqlPort          int
	mysqlUntrustedPort int
	pgPort             int
	pgUntrustedPort    int
}

func resolveOrStartDockerTLSFixtures(t *testing.T) tlsDockerEnv {
	t.Helper()

	if caFile := strings.TrimSpace(os.Getenv("MCP_TLS_E2E_CA_FILE")); caFile != "" {
		return tlsDockerEnv{
			trustedCAFile:      caFile,
			mysqlPort:          tlsMustEnvPort(t, "MCP_TLS_E2E_MYSQL_PORT"),
			mysqlUntrustedPort: tlsMustEnvPort(t, "MCP_TLS_E2E_MYSQL_UNTRUSTED_PORT"),
			pgPort:             tlsMustEnvPort(t, "MCP_TLS_E2E_PG_PORT"),
			pgUntrustedPort:    tlsMustEnvPort(t, "MCP_TLS_E2E_PG_UNTRUSTED_PORT"),
		}
	}

	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Fatalf("Docker daemon is required for TestTLSMCPDockerAuditMySQLAndPostgreSQL: %v", err)
	}

	moduleRoot := tlsFindModuleRoot(t)
	composeFile := filepath.Join(moduleRoot, "docker", "tls-e2e", "docker-compose.yaml")
	generateCertsScript := filepath.Join(moduleRoot, "docker", "tls-e2e", "generate-certs.sh")

	workspace := t.TempDir()
	certsDir := filepath.Join(workspace, "certs")
	runtimeConfig := filepath.Join(workspace, "runtime-config.yaml")
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatalf("mkdir certs dir: %v", err)
	}

	genCmd := exec.Command("bash", generateCertsScript, certsDir, runtimeConfig)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate TLS certs: %v\n%s", err, string(out))
	}

	projectName := fmt.Sprintf("mcp-tls-e2e-%d-%d", os.Getpid(), time.Now().UnixNano())
	overrideFile := filepath.Join(workspace, "override.yaml")
	overrideYAML := fmt.Sprintf(`services:
  mysql-tls:
    container_name: %s-mysql-tls
    ports:
      - "3306"
  postgresql-tls:
    container_name: %s-postgresql-tls
    ports:
      - "5432"
  mysql-tls-untrusted:
    container_name: %s-mysql-tls-untrusted
    ports:
      - "3306"
  postgresql-tls-untrusted:
    container_name: %s-postgresql-tls-untrusted
    ports:
      - "5432"
`, projectName, projectName, projectName, projectName)
	if err := os.WriteFile(overrideFile, []byte(overrideYAML), 0o600); err != nil {
		t.Fatalf("write compose override: %v", err)
	}

	composeEnv := append(os.Environ(),
		"TLS_CERTS_DIR="+certsDir,
		"TLS_RUNTIME_CONFIG="+runtimeConfig,
	)
	runCompose := func(args ...string) (string, error) {
		fullArgs := append([]string{"compose", "-p", projectName, "-f", composeFile, "-f", overrideFile}, args...)
		cmd := exec.Command("docker", fullArgs...)
		cmd.Env = composeEnv
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	t.Cleanup(func() {
		_, _ = runCompose("down", "-v", "--remove-orphans")
	})

	if out, err := runCompose("up", "-d", "mysql-tls", "postgresql-tls", "mysql-tls-untrusted", "postgresql-tls-untrusted"); err != nil {
		t.Fatalf("docker compose up: %v\n%s", err, out)
	}

	for _, svc := range []string{"mysql-tls", "postgresql-tls", "mysql-tls-untrusted", "postgresql-tls-untrusted"} {
		tlsWaitForComposeServiceHealthy(t, projectName, composeFile, overrideFile, composeEnv, svc)
	}

	resolvePort := func(service string, containerPort int) int {
		out, err := runCompose("port", service, strconv.Itoa(containerPort))
		if err != nil {
			t.Fatalf("compose port %s %d: %v\n%s", service, containerPort, err, out)
		}
		line := strings.TrimSpace(strings.Split(strings.TrimSpace(out), "\n")[0])
		_, portStr, err := net.SplitHostPort(line)
		if err != nil {
			t.Fatalf("parse port output %q for %s: %v", line, service, err)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil {
			t.Fatalf("parse numeric port %q for %s: %v", portStr, service, err)
		}
		return port
	}

	return tlsDockerEnv{
		trustedCAFile:      filepath.Join(certsDir, "trusted", "trusted-ca-cert.pem"),
		mysqlPort:          resolvePort("mysql-tls", 3306),
		mysqlUntrustedPort: resolvePort("mysql-tls-untrusted", 3306),
		pgPort:             resolvePort("postgresql-tls", 5432),
		pgUntrustedPort:    resolvePort("postgresql-tls-untrusted", 5432),
	}
}

func tlsWaitForComposeServiceHealthy(t *testing.T, projectName, composeFile, overrideFile string, env []string, service string) {
	t.Helper()

	deadline := time.Now().Add(2 * time.Minute)
	var lastStatus string
	for time.Now().Before(deadline) {
		psCmd := exec.Command("docker", "compose", "-p", projectName, "-f", composeFile, "-f", overrideFile, "ps", "-q", service)
		psCmd.Env = env
		idBytes, err := psCmd.Output()
		containerID := strings.TrimSpace(string(idBytes))
		if err == nil && containerID != "" {
			inspectCmd := exec.Command("docker", "inspect", "--format", "{{.State.Health.Status}}", containerID)
			statusBytes, err := inspectCmd.Output()
			if err == nil {
				lastStatus = strings.TrimSpace(string(statusBytes))
				if lastStatus == "healthy" {
					return
				}
			}
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("service %s did not become healthy in time (last status: %q)", service, lastStatus)
}

func tlsMustEnvPort(t *testing.T, key string) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(key))
	port, err := strconv.Atoi(raw)
	if err != nil || port <= 0 {
		t.Fatalf("invalid %s=%q", key, raw)
	}
	return port
}

func tlsBuildMCPBinary(t *testing.T) string {
	t.Helper()

	moduleRoot := tlsFindModuleRoot(t)
	binaryPath := filepath.Join(t.TempDir(), "deltascope-mcp")
	buildCmd := exec.Command("go", "build", "-tags", "postgresql", "-o", binaryPath, "./cmd/deltascope-mcp")
	buildCmd.Dir = moduleRoot
	buildCmd.Env = append(os.Environ(), "CGO_ENABLED=1")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build deltascope-mcp binary: %v\n%s", err, string(out))
	}
	return binaryPath
}

func tlsConnectMCPSession(t *testing.T, ctx context.Context, binPath string, args []string, extraEnv []string) *sdkmcp.ClientSession {
	t.Helper()

	cmd := exec.Command(binPath, args...)
	cmd.Env = append(os.Environ(), extraEnv...)
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "tls-e2e-client", Version: "v0.0.1"}, nil)
	session, err := client.Connect(ctx, &sdkmcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect stdio mcp server: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func tlsFindModuleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate module root")
		}
		dir = parent
	}
}

func startPGSSLProbeServer(t *testing.T, mode string, cert tls.Certificate) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen pg probe: %v", err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				buf := make([]byte, 8)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				switch mode {
				case "refuse":
					_, _ = c.Write([]byte{'N'})
				case "bad_handshake":
					_, _ = c.Write([]byte{'S'})
					_, _ = c.Write([]byte("NOT-A-VALID-TLS-RECORD\r\n"))
				case "tls":
					_, _ = c.Write([]byte{'S'})
					tlsConn := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}})
					_ = tlsConn.Handshake()
					_ = tlsConn.Close()
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func startDirectTLSProbeServer(t *testing.T, cert tls.Certificate) int {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("listen direct tls probe: %v", err)
	}
	var wg sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				if tlsConn, ok := c.(*tls.Conn); ok {
					_ = tlsConn.Handshake()
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

func tlsGenerateCA(t *testing.T, cn string) ([]byte, *x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), cert, key
}

func tlsGenerateServerCert(t *testing.T, caCert *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, dnsNames []string, ipAddrs []net.IP) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     dnsNames,
		IPAddresses:  ipAddrs,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create server cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal server key: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("load server keypair: %v", err)
	}
	return pair
}

func tlsRequireStructuredMap(t *testing.T, result *sdkmcp.CallToolResult) map[string]any {
	t.Helper()
	body, ok := result.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("expected structured map, got %T", result.StructuredContent)
	}
	return body
}

func tlsAssertToolError(t *testing.T, result *sdkmcp.CallToolResult, wantCode, wantMessage string) {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error (%s / %s), got %#v", wantCode, wantMessage, result)
	}
	body := tlsRequireStructuredMap(t, result)
	if body["code"] != wantCode {
		t.Fatalf("error code = %#v, want %q (body=%#v)", body["code"], wantCode, body)
	}
	if body["message"] != wantMessage {
		t.Fatalf("error message = %#v, want %q", body["message"], wantMessage)
	}
	if len(result.Content) == 0 {
		t.Fatal("expected non-empty text content")
	}
	text, ok := result.Content[0].(*sdkmcp.TextContent)
	if !ok || text.Text != wantMessage {
		t.Fatalf("text content = %#v, want %q", result.Content[0], wantMessage)
	}
}

func tlsAssertNoLeaks(t *testing.T, result *sdkmcp.CallToolResult, secrets ...string) {
	t.Helper()
	rawJSON, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("marshal structured content: %v", err)
	}
	var text string
	if len(result.Content) > 0 {
		if tc, ok := result.Content[0].(*sdkmcp.TextContent); ok {
			text = tc.Text
		}
	}
	combined := string(rawJSON) + "\n" + text
	baseline := append([]string{"-----BEGIN", "-----END", "no such file", "permission denied", "driver:", "dsn:"}, secrets...)
	for _, token := range baseline {
		if token == "" {
			continue
		}
		if strings.Contains(strings.ToLower(combined), strings.ToLower(token)) {
			t.Fatalf("MCP response leaked sensitive detail %q: %s", token, combined)
		}
	}
}
