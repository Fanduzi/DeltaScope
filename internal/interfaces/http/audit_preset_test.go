package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandlerAuditPresetSuccessAndErrors(t *testing.T) {
	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	t.Run("safety preset passes UPDATE with LIMIT and suppresses style findings on CREATE TABLE", func(t *testing.T) {
		body := `{"sql":"UPDATE users SET email = 'a@b.com' WHERE id = 1 LIMIT 1;","dialect":"mysql","preset":"safety"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if payload["verdict"] != "pass" {
			t.Fatalf("expected verdict pass, got %#v", payload["verdict"])
		}

		ddlBody := `{"sql":"CREATE TABLE users (id INT NOT NULL AUTO_INCREMENT PRIMARY KEY, email VARCHAR(255) NOT NULL, bio TEXT);","dialect":"mysql","preset":"safety"}`
		ddlReq := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(ddlBody))
		ddlReq.Header.Set("Content-Type", "application/json")
		ddlRec := httptest.NewRecorder()
		handler.ServeHTTP(ddlRec, ddlReq)
		if ddlRec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", ddlRec.Code, ddlRec.Body.String())
		}
		var ddlPayload struct {
			Summary struct {
				Blockers int `json:"blockers"`
				Warnings int `json:"warnings"`
				Notices  int `json:"notices"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(ddlRec.Body.Bytes(), &ddlPayload); err != nil {
			t.Fatalf("decode ddl response: %v", err)
		}
		if ddlPayload.Summary.Blockers != 0 || ddlPayload.Summary.Warnings != 0 || ddlPayload.Summary.Notices != 0 {
			t.Fatalf("expected 0 findings under safety preset, got %+v", ddlPayload.Summary)
		}
	})

	t.Run("invalid preset returns 400 bad_request", func(t *testing.T) {
		body := `{"sql":"DELETE FROM users;","dialect":"mysql","preset":"bogus"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if env.Error.Code != "bad_request" {
			t.Fatalf("expected bad_request, got %q", env.Error.Code)
		}
		if !strings.Contains(env.Error.Message, "unsupported preset") {
			t.Fatalf("unexpected error message: %q", env.Error.Message)
		}
	})

	t.Run("conflicting preset returns 400 bad_request without leaking config path", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "server-secret-policy.yaml")
		if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		configuredHandler, err := NewHandler(cfgPath, "test-build")
		if err != nil {
			t.Fatalf("NewHandler with config: %v", err)
		}
		body := `{"sql":"DELETE FROM users;","dialect":"mysql","preset":"standard"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		configuredHandler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "server-secret-policy.yaml") {
			t.Fatalf("HTTP error response leaked server config path: %s", rec.Body.String())
		}
		var env errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		if env.Error.Code != "bad_request" {
			t.Fatalf("expected bad_request, got %q", env.Error.Code)
		}
	})

	t.Run("invalid preset inside server config file returns 500 config_invalid", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "server-secret-policy.yaml")
		if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
			t.Fatalf("write initial valid config: %v", err)
		}
		configuredHandler, err := NewHandler(cfgPath, "test-build")
		if err != nil {
			t.Fatalf("NewHandler with initial config: %v", err)
		}
		// Simulate operator editing the server's config file to an invalid preset after startup.
		if err := os.WriteFile(cfgPath, []byte("preset: broken_server_preset\n"), 0o600); err != nil {
			t.Fatalf("write broken server config: %v", err)
		}

		for name, body := range map[string]string{
			"client omits preset":       `{"sql":"DELETE FROM users;","dialect":"mysql"}`,
			"client sends valid preset": `{"sql":"DELETE FROM users;","dialect":"mysql","preset":"safety"}`,
		} {
			t.Run(name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				configuredHandler.ServeHTTP(rec, req)

				if rec.Code != http.StatusInternalServerError {
					t.Fatalf("expected 500 config_invalid, got %d: %s", rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "server-secret-policy.yaml") || strings.Contains(rec.Body.String(), "broken_server_preset") {
					t.Fatalf("HTTP error response leaked server config detail: %s", rec.Body.String())
				}
				var env errorEnvelope
				if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
					t.Fatalf("decode error: %v", err)
				}
				if env.Error.Code != "config_invalid" {
					t.Fatalf("expected config_invalid, got %q", env.Error.Code)
				}
				if env.Error.Message != "invalid policy configuration" {
					t.Fatalf("unexpected error message: %q", env.Error.Message)
				}
			})
		}

		// When the client itself sends an invalid preset, request preflight still returns 400 bad_request.
		badClientReq := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(`{"sql":"DELETE FROM users;","dialect":"mysql","preset":"bogus"}`))
		badClientReq.Header.Set("Content-Type", "application/json")
		badClientRec := httptest.NewRecorder()
		configuredHandler.ServeHTTP(badClientRec, badClientReq)
		if badClientRec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid client preset, got %d: %s", badClientRec.Code, badClientRec.Body.String())
		}
	})

	t.Run("capabilities advertises preset top-level input", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/capabilities", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode capabilities: %v", err)
		}
		inputs, _ := payload["top_level_inputs"].([]any)
		found := false
		for _, v := range inputs {
			if v == "preset" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected preset in HTTP capabilities top_level_inputs, got %#v", inputs)
		}
	})
}
