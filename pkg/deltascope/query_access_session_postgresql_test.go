//go:build postgresql

// Package deltascope verifies PostgreSQL session behavior without Docker.
package deltascope

import (
	"database/sql"
	"errors"
	"testing"

	online "github.com/Fanduzi/DeltaScope/internal/application/online"
)

func TestSession_PostgreSQLDefaultFailClosed(t *testing.T) {
	// Verify that AnalyzeQueryAccess with PostgreSQL dialect returns
	// indeterminate without constructing a trusted service or session.
	// This tests the default fail-closed path — no Docker needed.
	result, err := AnalyzeQueryAccess(t.Context(), QueryAccessRequest{
		SQL:           "SELECT count(*) FROM app.users",
		Dialect:       DialectPostgreSQL,
		Mode:          QueryAccessModeStrict,
		DefaultSchema: "app",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if result.Admission != QueryAccessIndeterminateAdmission {
		t.Errorf("expected indeterminate admission, got %s", result.Admission)
	}
	if result.ReadClassification != QueryAccessIndeterminate {
		t.Errorf("expected indeterminate classification, got %s", result.ReadClassification)
	}
}

func TestNewTrustedServiceFromConn_NilConn(t *testing.T) {
	svc, err := newTrustedServiceFromConn(nil)
	if err == nil {
		t.Fatal("expected error for nil conn")
	}
	if svc != nil {
		t.Fatal("expected nil service on error")
	}
}

func TestTrustedSDK_StubRejectsNilSession(t *testing.T) {
	_, err := AnalyzeOnlineQueryAccessWithSession(t.Context(), nil, QueryAccessRequest{
		SQL:     "SELECT count(*) FROM app.users",
		Dialect: DialectPostgreSQL,
		Mode:    QueryAccessModeStrict,
	})
	if err == nil {
		t.Fatal("expected error for nil session")
	}
}

func TestTrustedSDK_StubRejectsWrongDialect(t *testing.T) {
	_, err := AnalyzeOnlineQueryAccessWithSession(t.Context(), &OnlineQueryAccessSession{conn: &sql.Conn{}, target: online.TargetPG17}, QueryAccessRequest{
		SQL:     "SELECT id FROM users",
		Dialect: DialectMySQL,
		Mode:    QueryAccessModeStrict,
	})
	if !errors.Is(err, ErrOnlineQueryAccessDialectMismatch) {
		t.Fatalf("expected ErrOnlineQueryAccessDialectMismatch, got %v", err)
	}
}

func TestSession_PostgreSQLComparisonFailClosed(t *testing.T) {
	// Schema-qualified comparison also remains indeterminate in default path.
	result, err := AnalyzeQueryAccess(t.Context(), QueryAccessRequest{
		SQL:           "SELECT u.id FROM app.users u JOIN app.orders o ON u.id = o.user_id",
		Dialect:       DialectPostgreSQL,
		Mode:          QueryAccessModeStrict,
		DefaultSchema: "app",
	})
	if err != nil {
		t.Fatalf("analyze: %v", err)
	}
	if result.Admission != QueryAccessIndeterminateAdmission {
		t.Errorf("expected indeterminate admission, got %s", result.Admission)
	}
}
