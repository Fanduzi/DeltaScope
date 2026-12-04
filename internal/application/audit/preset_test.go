package audit

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type presetMetadataProvider struct{}

func (presetMetadataProvider) LoadInstanceFacts(_ context.Context, _ spec.Dialect, _ string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{
		Version:                  "8.0.36",
		DefaultCharset:           "utf8mb4",
		InnoDBDefaultRowFormat:   "DYNAMIC",
		InnoDBPageSizeBytes:      16384,
		InnoDBPageSizeKnown:      true,
		InnoDBLargePrefixEnabled: true,
		InnoDBLargePrefixKnown:   true,
	}, nil
}

func (presetMetadataProvider) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	return &spec.TableSnapshot{
		Schema: schema,
		Table:  &spec.Table{Name: table},
		Exists: false,
	}, nil
}

func TestAuditPresetsRealWorldMySQLAndOverrides(t *testing.T) {
	t.Parallel()

	realWorldCreateTable := `
CREATE TABLE users (
	id INT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	email VARCHAR(255) NOT NULL,
	bio TEXT,
	created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
	KEY email_lookup (email)
);`

	// Under strict (default), house-style/naming/comment/bigint rules reject.
	strictRes, err := AuditSQL(t.Context(), Request{
		SQL:              realWorldCreateTable,
		Dialect:          spec.DialectMySQL,
		Schema:           "app",
		MetadataProvider: presetMetadataProvider{},
	})
	if err != nil {
		t.Fatalf("strict audit: %v", err)
	}
	if strictRes.Verdict != report.VerdictReject || strictRes.Summary.Blockers == 0 {
		t.Fatalf("expected strict default policy to reject opinionated CREATE TABLE checks, got verdict=%q summary=%+v",
			strictRes.Verdict, strictRes.Summary)
	}

	// Under both standard and safety:
	// - with metadata facts (table absent + MySQL 8.0 instance facts), Verdict is pass with 0 findings and 0 evidence gaps;
	// - offline, 0 policy findings are emitted (only offline existence/instance evidence gaps remain).
	for _, preset := range []string{"standard", "safety"} {
		res, err := AuditSQL(t.Context(), Request{
			SQL:              realWorldCreateTable,
			Dialect:          spec.DialectMySQL,
			Preset:           preset,
			Schema:           "app",
			MetadataProvider: presetMetadataProvider{},
		})
		if err != nil {
			t.Fatalf("preset %q metadata create table audit: %v", preset, err)
		}
		if res.Verdict != report.VerdictPass {
			t.Fatalf("preset %q: expected pass for real-world MySQL CREATE TABLE, got %q (findings=%+v gaps=%+v)",
				preset, res.Verdict, res.Statements[0].Findings, res.Statements[0].EvidenceGaps)
		}

		offlineRes, err := AuditSQL(t.Context(), Request{
			SQL:     realWorldCreateTable,
			Dialect: spec.DialectMySQL,
			Preset:  preset,
		})
		if err != nil {
			t.Fatalf("preset %q offline create table audit: %v", preset, err)
		}
		if offlineRes.Summary.Blockers != 0 || offlineRes.Summary.Warnings != 0 || offlineRes.Summary.Notices != 0 {
			t.Fatalf("preset %q: expected 0 findings on offline real-world MySQL CREATE TABLE, got summary=%+v findings=%+v",
				preset, offlineRes.Summary, offlineRes.Statements[0].Findings)
		}

		// High-signal DML safety check stays reject under every preset.
		delRes, err := AuditSQL(t.Context(), Request{
			SQL:     "DELETE FROM users;",
			Dialect: spec.DialectMySQL,
			Preset:  preset,
		})
		if err != nil {
			t.Fatalf("preset %q delete audit: %v", preset, err)
		}
		if delRes.Verdict != report.VerdictReject {
			t.Fatalf("preset %q: expected reject for DELETE without WHERE, got %q", preset, delRes.Verdict)
		}
	}

	// Safety preset disables dml.limit.forbid (passes), while standard keeps it enabled (review).
	limitSQL := "UPDATE users SET email = 'x@example.com' WHERE id = 1 LIMIT 1;"
	stdLimitRes, err := AuditSQL(t.Context(), Request{SQL: limitSQL, Dialect: spec.DialectMySQL, Preset: "standard"})
	if err != nil {
		t.Fatalf("standard limit audit: %v", err)
	}
	if stdLimitRes.Verdict != report.VerdictReview {
		t.Fatalf("expected standard preset to review UPDATE ... LIMIT, got %q", stdLimitRes.Verdict)
	}
	safeLimitRes, err := AuditSQL(t.Context(), Request{SQL: limitSQL, Dialect: spec.DialectMySQL, Preset: "safety"})
	if err != nil {
		t.Fatalf("safety limit audit: %v", err)
	}
	if safeLimitRes.Verdict != report.VerdictPass {
		t.Fatalf("expected safety preset to pass UPDATE ... LIMIT, got %q", safeLimitRes.Verdict)
	}

	// Incremental overrides: downgrade dml.where.require to warning without losing enabled=true or params.
	cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
	cfgBody := "preset: safety\noverrides:\n  dml.where.require:\n    level: warning\n"
	if err := os.WriteFile(cfgPath, []byte(cfgBody), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	res, err := AuditSQL(t.Context(), Request{
		SQL:        "DELETE FROM users;",
		Dialect:    spec.DialectMySQL,
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("override audit: %v", err)
	}
	if res.Verdict != report.VerdictReview {
		t.Fatalf("expected review after level: warning incremental override, got %q (findings=%+v)",
			res.Verdict, res.Statements[0].Findings)
	}
}

func TestAuditPresetErrors(t *testing.T) {
	t.Parallel()

	_, err := AuditSQL(t.Context(), Request{
		SQL:     "DELETE FROM users;",
		Dialect: spec.DialectMySQL,
		Preset:  "relaxed",
	})
	if !errors.Is(err, ErrInvalidPreset) {
		t.Fatalf("expected ErrInvalidPreset, got %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
	if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	_, err = AuditSQL(t.Context(), Request{
		SQL:        "DELETE FROM users;",
		Dialect:    spec.DialectMySQL,
		ConfigPath: cfgPath,
		Preset:     "standard",
	})
	if !errors.Is(err, ErrPresetConflict) {
		t.Fatalf("expected ErrPresetConflict, got %v", err)
	}

	// Invalid override levels (including explicit empty "") and unknown override rule IDs
	// must fail closed rather than silently weakening a blocker into Verdict: pass.
	invalidConfigs := map[string]string{
		"misspelled override level": "overrides:\n  dml.where.require:\n    level: warnng\n",
		"empty override level":      "overrides:\n  dml.where.require:\n    level: \"\"\n",
		"unknown override rule ID":  "overrides:\n  dml.wher.require:\n    level: warning\n",
	}
	for name, body := range invalidConfigs {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "invalid-override.yaml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			_, err := AuditSQL(t.Context(), Request{
				SQL:        "DELETE FROM users;",
				Dialect:    spec.DialectMySQL,
				ConfigPath: path,
			})
			if err == nil {
				t.Fatalf("%s: expected AuditSQL to fail closed, got nil error", name)
			}
		})
	}
}
