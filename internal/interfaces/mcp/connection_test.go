// Package mcpapi verifies MCP connection resolution and validation behavior.
package mcpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/application/connresolve"
)

func TestResolveAuditConnectionRejectsMutuallyExclusiveConnectionModes(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		ConnectionRef: "prod_readonly",
		Connection: &ConnectionInput{
			Host:     "127.0.0.1",
			User:     "root",
			Password: "secret",
		},
	}, ResolveConnectionOptions{})
	if err == nil {
		t.Fatal("expected mutually exclusive connection mode error")
	}
	if got := err.Error(); got != "connection_ref and connection are mutually exclusive" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestResolveAuditConnectionRejectsMultiplePasswordSources(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:        "127.0.0.1",
			User:        "root",
			Password:    "secret",
			PasswordEnv: "DB_PASSWORD",
		},
	}, ResolveConnectionOptions{})
	if err == nil {
		t.Fatal("expected multiple password source error")
	}
	if got := err.Error(); got != "connection password sources are mutually exclusive" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestResolveAuditConnectionRejectsSocketWithHostOrPort(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:   "127.0.0.1",
			Port:   3306,
			Socket: "/tmp/mysql.sock",
			User:   "root",
		},
	}, ResolveConnectionOptions{})
	if err == nil {
		t.Fatal("expected socket/tcp conflict error")
	}
	if got := err.Error(); got != "connection socket cannot be combined with host/port TCP options" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestResolveAuditConnectionRejectsEmptyDirectConnection(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{},
	}, ResolveConnectionOptions{})
	if err == nil {
		t.Fatal("expected empty connection error")
	}
	if got := err.Error(); got != "connection must include at least one non-password field" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestResolveAuditConnectionRejectsIncompleteDirectConnection(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{Schema: "app"},
	}, ResolveConnectionOptions{})
	if err == nil {
		t.Fatal("expected incomplete connection error")
	}
	if got := err.Error(); got != "connection must include host/user, socket/user, or connection_ref" {
		t.Fatalf("unexpected error: %q", got)
	}
}

func TestResolveAuditConnectionResolvesDirectPasswordEnv(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:        "127.0.0.1",
			Port:        3307,
			User:        "root",
			Database:    "analytics",
			Schema:      "app",
			Dialect:     "mysql",
			PasswordEnv: "DB_PASSWORD",
		},
	}, ResolveConnectionOptions{
		LookupEnv: func(key string) (string, bool) {
			if key == "DB_PASSWORD" {
				return "from-env", true
			}
			return "", false
		},
	})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}

	if resolved.Source != MetadataSourceDirect {
		t.Fatalf("expected direct source, got %q", resolved.Source)
	}
	if resolved.Password != "from-env" {
		t.Fatalf("expected resolved env password, got %q", resolved.Password)
	}
	if resolved.Host != "127.0.0.1" || resolved.Port != 3307 || resolved.User != "root" || resolved.Database != "analytics" || resolved.Schema != "app" || resolved.Dialect != "mysql" {
		t.Fatalf("unexpected resolved connection: %#v", resolved)
	}
}

func TestResolveAuditConnectionLoadsNamedConnectionFromConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(path, []byte(`
connections:
  prod_readonly:
    host: 10.0.0.12
    port: 3306
    user: audit_bot
    database: analytics
    schema: app
    dialect: mysql
    password_env: PROD_DB_PASSWORD
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		ConnectionRef: "prod_readonly",
	}, ResolveConnectionOptions{
		ConnectionsPath: path,
		LookupEnv: func(key string) (string, bool) {
			if key == "PROD_DB_PASSWORD" {
				return "secret-from-env", true
			}
			return "", false
		},
	})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}

	if resolved.Source != MetadataSourceConnectionRef {
		t.Fatalf("expected connection_ref source, got %q", resolved.Source)
	}
	if resolved.Password != "secret-from-env" {
		t.Fatalf("expected password from env, got %q", resolved.Password)
	}
	if resolved.Host != "10.0.0.12" || resolved.Port != 3306 || resolved.User != "audit_bot" || resolved.Database != "analytics" || resolved.Schema != "app" {
		t.Fatalf("unexpected resolved connection: %#v", resolved)
	}
}

func TestResolveAuditConnectionPreservesConnectTimeoutFromDirectInput(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:           "127.0.0.1",
			Port:           3307,
			User:           "root",
			ConnectTimeout: "5s",
		},
	}, ResolveConnectionOptions{})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}
	if resolved.ConnectTimeout != "5s" {
		t.Fatalf("expected ConnectTimeout=5s, got %q", resolved.ConnectTimeout)
	}
}

func TestResolveAuditConnectionPreservesConnectTimeoutFromConfig(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(path, []byte(`
connections:
  prod_timeout:
    host: 10.0.0.12
    port: 3306
    user: audit_bot
    connect_timeout: 3s
`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		ConnectionRef: "prod_timeout",
	}, ResolveConnectionOptions{
		ConnectionsPath: path,
	})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}
	if resolved.ConnectTimeout != "3s" {
		t.Fatalf("expected ConnectTimeout=3s from config, got %q", resolved.ConnectTimeout)
	}
}

func TestResolveAuditConnectionReturnsOfflineWhenNoConnectionProvided(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveAuditConnection(AuditSQLParams{SQL: "delete from users"}, ResolveConnectionOptions{})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}
	if resolved.Enabled {
		t.Fatalf("expected offline resolution, got %#v", resolved)
	}
	if resolved.Source != MetadataSourceNone {
		t.Fatalf("expected none source, got %q", resolved.Source)
	}
}

func TestResolveAuditConnectionDefaultsTLSModeDisabled(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host: "db.example.com",
			User: "audit",
		},
	}, ResolveConnectionOptions{})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}
	if resolved.TLSMode != "disabled" {
		t.Fatalf("TLSMode = %q, want disabled", resolved.TLSMode)
	}
	if resolved.CACert != nil {
		t.Fatalf("expected nil CACert when tls_ca_file unset")
	}
}

func TestResolveAuditConnectionResolvesDirectTLSAndCAFile(t *testing.T) {
	caPEM, leafCert := generateTestCAPEMAndLeaf(t, "db.example.com")
	home := t.TempDir()
	t.Setenv("HOME", home)
	caPath := filepath.Join(home, "certs", "ca.pem")
	if err := os.MkdirAll(filepath.Dir(caPath), 0o755); err != nil {
		t.Fatalf("mkdir certs: %v", err)
	}
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatalf("write ca pem: %v", err)
	}

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:      "db.example.com",
			Port:      5432,
			User:      "audit",
			Database:  "analytics",
			Schema:    "app",
			Dialect:   "postgresql",
			TLSMode:   "enabled",
			TLSCAFile: "~/certs/ca.pem",
		},
	}, ResolveConnectionOptions{})
	if err != nil {
		t.Fatalf("resolve direct TLS connection: %v", err)
	}
	if resolved.TLSMode != "enabled" {
		t.Fatalf("TLSMode = %q, want enabled", resolved.TLSMode)
	}
	if resolved.CACert == nil {
		t.Fatal("expected parsed CACert pool")
	}
	if _, err := leafCert.Verify(x509.VerifyOptions{DNSName: "db.example.com", Roots: resolved.CACert}); err != nil {
		t.Fatalf("parsed CACert failed to verify leaf cert: %v", err)
	}
}

func TestResolveAuditConnectionLoadsTLSFromConnectionsYAML(t *testing.T) {
	t.Parallel()

	caPEM, leafCert := generateTestCAPEMAndLeaf(t, "cloud.tidb.example")
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		t.Fatalf("write ca pem: %v", err)
	}
	configPath := filepath.Join(dir, "connections.yaml")
	if err := os.WriteFile(configPath, []byte(`
connections:
  cloud_tidb:
    host: cloud.tidb.example
    port: 4000
    user: audit_bot
    database: app
    schema: app
    dialect: tidb
    password_env: CLOUD_DB_PASSWORD
    tls_mode: enabled
    tls_ca_file: `+caPath+`
`), 0o600); err != nil {
		t.Fatalf("write connections.yaml: %v", err)
	}

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		ConnectionRef: "cloud_tidb",
	}, ResolveConnectionOptions{
		ConnectionsPath: configPath,
		LookupEnv: func(key string) (string, bool) {
			if key == "CLOUD_DB_PASSWORD" {
				return "cloud-secret", true
			}
			return "", false
		},
	})
	if err != nil {
		t.Fatalf("resolve named TLS connection: %v", err)
	}
	if resolved.Source != MetadataSourceConnectionRef || resolved.TLSMode != "enabled" || resolved.CACert == nil {
		t.Fatalf("unexpected resolved TLS connection: %#v", resolved)
	}
	if resolved.Password != "cloud-secret" || resolved.Dialect != "tidb" || resolved.Database != "app" || resolved.Schema != "app" {
		t.Fatalf("unexpected resolved fields: %#v", resolved)
	}
	if _, err := leafCert.Verify(x509.VerifyOptions{DNSName: "cloud.tidb.example", Roots: resolved.CACert}); err != nil {
		t.Fatalf("parsed CACert failed to verify leaf cert: %v", err)
	}
}

func TestResolveAuditConnectionPreservesDelayedDialectAndCatalogBinding(t *testing.T) {
	t.Parallel()

	resolved, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Host:     "db.example.com",
			User:     "audit",
			Database: "db1",
			Schema:   "db2",
			Dialect:  "postgresql",
			TLSMode:  "enabled",
		},
	}, ResolveConnectionOptions{})
	if err != nil {
		t.Fatalf("resolve connection: %v", err)
	}
	if resolved.Port != 0 {
		t.Fatalf("expected omitted port to stay 0 before auditmeta binding, got %d", resolved.Port)
	}
	if resolved.Database != "db1" || resolved.Schema != "db2" || resolved.Dialect != "postgresql" {
		t.Fatalf("delayed binding altered fields: %#v", resolved)
	}
}

func TestResolveAuditConnectionRejectsFailClosedTLSErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	badPEMPath := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(badPEMPath, []byte("not a valid pem"), 0o600); err != nil {
		t.Fatalf("write bad pem: %v", err)
	}
	missingCAPath := filepath.Join(dir, "missing-ca.pem")

	cases := []struct {
		name     string
		input    ConnectionInput
		wantCode string
	}{
		{
			name:     "invalid_tls_mode_skip_verify",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "skip-verify"},
			wantCode: connresolve.CodeTLSMode,
		},
		{
			name:     "invalid_tls_mode_require",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "require"},
			wantCode: connresolve.CodeTLSMode,
		},
		{
			name:     "invalid_tls_mode_uppercase",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "ENABLED"},
			wantCode: connresolve.CodeTLSMode,
		},
		{
			name:     "ca_file_with_default_disabled_tls",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSCAFile: badPEMPath},
			wantCode: connresolve.CodeTLSCARequiresEnabled,
		},
		{
			name:     "ca_file_with_explicit_disabled_tls",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "disabled", TLSCAFile: badPEMPath},
			wantCode: connresolve.CodeTLSCARequiresEnabled,
		},
		{
			name:     "missing_ca_file",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "enabled", TLSCAFile: missingCAPath},
			wantCode: connresolve.CodeTLSCARead,
		},
		{
			name:     "directory_as_ca_file",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "enabled", TLSCAFile: dir},
			wantCode: connresolve.CodeTLSCARead,
		},
		{
			name:     "invalid_pem_ca_file",
			input:    ConnectionInput{Host: "db.example.com", User: "audit", TLSMode: "enabled", TLSCAFile: badPEMPath},
			wantCode: connresolve.CodeTLSCAPEM,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ResolveAuditConnection(AuditSQLParams{Connection: &tc.input}, ResolveConnectionOptions{})
			var resolveErr *connresolve.Error
			if !errors.As(err, &resolveErr) || resolveErr.Code != tc.wantCode {
				t.Fatalf("expected connresolve.Error code %q, got %#v", tc.wantCode, err)
			}
		})
	}
}

func TestResolveAuditConnectionRejectsTLSWithSocket(t *testing.T) {
	t.Parallel()

	_, err := ResolveAuditConnection(AuditSQLParams{
		Connection: &ConnectionInput{
			Socket:  "/tmp/mysql.sock",
			User:    "root",
			TLSMode: "enabled",
		},
	}, ResolveConnectionOptions{})
	if !errors.Is(err, errConnectionTLSNoSocket) {
		t.Fatalf("expected errConnectionTLSNoSocket, got %#v", err)
	}
}

func TestResolveAuditConnectionRejectsOversizedAndNonRegularTLSCAFile(t *testing.T) {
	t.Parallel()

	t.Run("oversized_on_disk", func(t *testing.T) {
		t.Parallel()
		caPath := filepath.Join(t.TempDir(), "oversized-ca.pem")
		payload := bytes.Repeat([]byte("A"), int(maxTLSCAFileBytes)+1)
		if err := os.WriteFile(caPath, payload, 0o600); err != nil {
			t.Fatalf("write oversized file: %v", err)
		}
		_, err := ResolveAuditConnection(AuditSQLParams{
			Connection: &ConnectionInput{
				Host:      "db.example.com",
				User:      "audit",
				TLSMode:   "enabled",
				TLSCAFile: caPath,
			},
		}, ResolveConnectionOptions{})
		var resolveErr *connresolve.Error
		if !errors.As(err, &resolveErr) || resolveErr.Code != connresolve.CodeTLSCARead {
			t.Fatalf("expected CodeTLSCARead for oversized CA file, got %#v", err)
		}
	})

	t.Run("oversized_custom_reader", func(t *testing.T) {
		t.Parallel()
		_, err := ResolveAuditConnection(AuditSQLParams{
			Connection: &ConnectionInput{
				Host:      "db.example.com",
				User:      "audit",
				TLSMode:   "enabled",
				TLSCAFile: "/virtual/oversized.pem",
			},
		}, ResolveConnectionOptions{
			ReadFile: func(string) ([]byte, error) {
				return bytes.Repeat([]byte("A"), int(maxTLSCAFileBytes)+1), nil
			},
		})
		var resolveErr *connresolve.Error
		if !errors.As(err, &resolveErr) || resolveErr.Code != connresolve.CodeTLSCARead {
			t.Fatalf("expected CodeTLSCARead for oversized custom reader, got %#v", err)
		}
	})

	t.Run("fifo_non_regular_does_not_block", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("mkfifo not supported on Windows")
		}
		t.Parallel()
		fifoPath := filepath.Join(t.TempDir(), "ca.fifo")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatalf("mkfifo: %v", err)
		}
		_, err := ResolveAuditConnection(AuditSQLParams{
			Connection: &ConnectionInput{
				Host:      "db.example.com",
				User:      "audit",
				TLSMode:   "enabled",
				TLSCAFile: fifoPath,
			},
		}, ResolveConnectionOptions{})
		var resolveErr *connresolve.Error
		if !errors.As(err, &resolveErr) || resolveErr.Code != connresolve.CodeTLSCARead {
			t.Fatalf("expected CodeTLSCARead for FIFO CA path, got %#v", err)
		}
	})
}

func generateTestCAPEMAndLeaf(t *testing.T, dnsName string) ([]byte, *x509.Certificate) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-mcp-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: dnsName},
		DNSNames:     []string{dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatalf("parse leaf cert: %v", err)
	}
	return caPEM, leafCert
}
