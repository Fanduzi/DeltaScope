// Package httpapi verifies HTTP POST /v1/audit inline SQL suppression behavior.
package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestHandlerAuditInlineSuppression(t *testing.T) {
	t.Run("default server refuses blocker inline suppression and reports rejected_suppressions", func(t *testing.T) {
		handler, err := NewHandler("", "test-build")
		if err != nil {
			t.Fatalf("NewHandler: %v", err)
		}
		body := `{"sql":"-- deltascope:ignore dml.where.require reason=\"purge\"\nDELETE FROM users;\n-- deltascope:ignore ddl.table.comment.require reason=\"eof orphan\"\n","dialect":"mysql","preset":"safety"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Verdict string `json:"verdict"`
			Summary struct {
				Blockers   int `json:"blockers"`
				Suppressed int `json:"suppressed"`
			} `json:"summary"`
			Statements []struct {
				RejectedSuppressions []struct {
					RuleID string `json:"rule_id"`
					Status string `json:"status"`
				} `json:"rejected_suppressions"`
			} `json:"statements"`
			RejectedSuppressions []struct {
				RuleID string `json:"rule_id"`
				Status string `json:"status"`
			} `json:"rejected_suppressions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if payload.Verdict != "reject" || payload.Summary.Blockers != 1 || payload.Summary.Suppressed != 0 {
			t.Fatalf("unexpected HTTP response: %+v", payload)
		}
		if len(payload.Statements) != 1 || len(payload.Statements[0].RejectedSuppressions) != 1 || payload.Statements[0].RejectedSuppressions[0].Status != "blocker_disallowed" {
			t.Fatalf("expected blocker_disallowed on statement, got %+v", payload.Statements)
		}
		if len(payload.RejectedSuppressions) != 1 || payload.RejectedSuppressions[0].Status != "orphaned" {
			t.Fatalf("expected orphaned top-level rejection, got %+v", payload.RejectedSuppressions)
		}
	})

	t.Run("server policy with allow_blocker: true suppresses blocker and exposes suppressed_findings", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "policy.yaml")
		if err := os.WriteFile(cfgPath, []byte("preset: safety\ninline_suppression:\n  allow_blocker: true\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		handler, err := NewHandler(cfgPath, "test-build")
		if err != nil {
			t.Fatalf("NewHandler: %v", err)
		}
		body := `{"sql":"-- deltascope:ignore dml.where.require reason=\"approved purge\"\nDELETE FROM users;","dialect":"mysql"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Verdict string `json:"verdict"`
			Summary struct {
				Blockers   int `json:"blockers"`
				Suppressed int `json:"suppressed"`
			} `json:"summary"`
			Statements []struct {
				SuppressedFindings []struct {
					RuleID string `json:"rule_id"`
					Reason string `json:"reason"`
				} `json:"suppressed_findings"`
			} `json:"statements"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if payload.Verdict != "pass" || payload.Summary.Blockers != 0 || payload.Summary.Suppressed != 1 {
			t.Fatalf("unexpected HTTP response: %+v", payload)
		}
		if len(payload.Statements[0].SuppressedFindings) != 1 || payload.Statements[0].SuppressedFindings[0].Reason != "approved purge" {
			t.Fatalf("unexpected suppressed_findings: %+v", payload.Statements[0].SuppressedFindings)
		}
	})

	t.Run("invalid nested inline_suppression key in server config fails NewHandler", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "bad-policy.yaml")
		if err := os.WriteFile(cfgPath, []byte("inline_suppression:\n  bogus: true\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		if _, err := NewHandler(cfgPath, "test-build"); err == nil {
			t.Fatal("expected NewHandler to reject unknown nested key under inline_suppression")
		}
	})
}
