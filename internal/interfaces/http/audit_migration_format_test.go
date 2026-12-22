package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerAuditMigrationFormatSuccessAndErrors(t *testing.T) {
	t.Parallel()

	handler, err := NewHandler("", "test-build")
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	gooseSQL := "-- header\n-- +goose Up\n-- +goose StatementBegin\nCREATE TABLE items (id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT 'id', PRIMARY KEY (id)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COMMENT='items';\n-- +goose StatementEnd\nDELETE FROM items;\n-- +goose Down\nDROP TABLE items;\n"

	t.Run("auto and goose mask Down section while preserving 1-based line numbers", func(t *testing.T) {
		t.Parallel()
		reqPayload, _ := json.Marshal(map[string]any{
			"sql":              gooseSQL,
			"dialect":          "mysql",
			"preset":           "safety",
			"migration_format": "goose",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewReader(reqPayload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Summary struct {
				Statements int `json:"statements"`
				Blockers   int `json:"blockers"`
			} `json:"summary"`
			Statements []struct {
				Findings []struct {
					RuleID   string `json:"rule_id"`
					Location struct {
						Line int `json:"line"`
					} `json:"location"`
				} `json:"findings"`
			} `json:"statements"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Summary.Statements != 2 || resp.Summary.Blockers != 1 {
			t.Fatalf("unexpected summary: %+v", resp.Summary)
		}
		if resp.Statements[1].Findings[0].Location.Line != 6 {
			t.Fatalf("finding line = %d, want 6", resp.Statements[1].Findings[0].Location.Line)
		}
	})

	t.Run("migration_format none disables masking", func(t *testing.T) {
		t.Parallel()
		reqPayload, _ := json.Marshal(map[string]any{
			"sql":              gooseSQL,
			"dialect":          "mysql",
			"preset":           "safety",
			"migration_format": "none",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewReader(reqPayload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Summary struct {
				Statements int `json:"statements"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Summary.Statements != 3 {
			t.Fatalf("Statements = %d, want 3 under migration_format=none", resp.Summary.Statements)
		}
	})

	t.Run("invalid migration_format returns 400 bad_request ahead of connection lookup", func(t *testing.T) {
		t.Parallel()
		reqPayload := `{"sql":"SELECT 1;","dialect":"mysql","migration_format":"flyway","connection_id":"missing"}`
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewBufferString(reqPayload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
		}
		var env errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Error.Code != "bad_request" || !strings.Contains(env.Error.Message, "unsupported migration_format") {
			t.Fatalf("unexpected error envelope: %+v", env)
		}
	})

	t.Run("malformed directive returns 400 bad_request without echoing SQL payload", func(t *testing.T) {
		t.Parallel()
		const secret = "HTTP_DIRECTIVE_SECRET_621"
		reqPayload, _ := json.Marshal(map[string]any{
			"sql":     "-- +goose Up\nSELECT 1;\n-- +goose Dwon " + secret + "\nDROP TABLE items;\n",
			"dialect": "mysql",
		})
		req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewReader(reqPayload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("HTTP error leaked secret payload: %s", rec.Body.String())
		}
		var env errorEnvelope
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Error.Code != "bad_request" || !strings.HasPrefix(env.Error.Message, "malformed migration directive") {
			t.Fatalf("unexpected error envelope: %+v", env)
		}
	})

	t.Run("capabilities advertises migration_format in top_level_inputs", func(t *testing.T) {
		t.Parallel()
		req := httptest.NewRequest(http.MethodGet, "/v1/capabilities", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
		var payload map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode: %v", err)
		}
		inputs, _ := payload["top_level_inputs"].([]any)
		found := false
		for _, v := range inputs {
			if v == "migration_format" {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected migration_format in top_level_inputs, got %#v", inputs)
		}
	})
}
