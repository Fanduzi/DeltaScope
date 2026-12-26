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

func TestAuditPresetsModifyColumnDefaultAndNullabilityTransitions(t *testing.T) {
	t.Parallel()

	// ControlHub-style ordered migration: MODIFY COLUMN restates identical NOT NULL DEFAULT ''
	// only to change collation (utf8mb4_bin -> utf8mb4_0900_bin).
	sameDefaultSQL := `
CREATE TABLE query_execution_claims (
	target_resource_id BIGINT UNSIGNED NOT NULL,
	client_execution_id VARCHAR(64) NOT NULL,
	database_name VARCHAR(128) NOT NULL DEFAULT '',
	schema_name VARCHAR(128) NOT NULL DEFAULT '',
	PRIMARY KEY (target_resource_id, client_execution_id)
) ENGINE=InnoDB;
ALTER TABLE query_execution_claims
	MODIFY client_execution_id VARCHAR(64) NOT NULL COLLATE utf8mb4_0900_bin,
	MODIFY database_name VARCHAR(128) NOT NULL DEFAULT '' COLLATE utf8mb4_0900_bin,
	MODIFY schema_name VARCHAR(128) NOT NULL DEFAULT '' COLLATE utf8mb4_0900_bin;`

	for _, preset := range []string{"standard", "safety"} {
		res, err := AuditSQL(t.Context(), Request{
			SQL:           sameDefaultSQL,
			Dialect:       spec.DialectMySQL,
			TargetVersion: "8.0.40",
			Preset:        preset,
		})
		if err != nil {
			t.Fatalf("preset %q same-default ordered audit failed: %v", preset, err)
		}
		if len(res.Statements) != 2 {
			t.Fatalf("preset %q statements = %d, want 2", preset, len(res.Statements))
		}
		got := res.Statements[1].Findings
		if preset == "safety" {
			if len(got) != 0 {
				t.Fatalf("preset %q restated MODIFY COLUMN expected 0 findings, got %+v", preset, got)
			}
			continue
		}
		// Standard keeps lifecycle *.notice checks enabled, but must emit zero blockers/warnings,
		// zero explicit_default_change.forbid, and zero unknown_prior_state.advisory.
		for _, f := range got {
			if f.RuleID != "ddl.alter.modify_column.notice" {
				t.Fatalf("preset %q restated MODIFY COLUMN unexpected finding %+v", preset, f)
			}
		}
	}

	// strict/Default() preserves the syntactic explicit_default_change.forbid contract.
	strictRes, err := AuditSQL(t.Context(), Request{
		SQL:           sameDefaultSQL,
		Dialect:       spec.DialectMySQL,
		TargetVersion: "8.0.40",
		Preset:        "strict",
	})
	if err != nil {
		t.Fatalf("strict same-default audit failed: %v", err)
	}
	var sawStrictExplicitDefault bool
	for _, f := range strictRes.Statements[1].Findings {
		if f.RuleID == "ddl.alter.modify_column.explicit_default_change.forbid" {
			sawStrictExplicitDefault = true
		}
	}
	if !sawStrictExplicitDefault {
		t.Fatalf("strict preset must still fire ddl.alter.modify_column.explicit_default_change.forbid, got %+v", strictRes.Statements[1].Findings)
	}

	// Real default change and real nullability change remain blockers in safety via compatibility.require
	// and metadata-aware modify_column.explicit_nullability_change.forbid.
	realChangeSQL := `
CREATE TABLE webhooks (
	id BIGINT UNSIGNED NOT NULL PRIMARY KEY,
	payload_format VARCHAR(32) NOT NULL DEFAULT 'legacy',
	actor_user_id BIGINT UNSIGNED NOT NULL
) ENGINE=InnoDB;
ALTER TABLE webhooks
	MODIFY payload_format VARCHAR(32) NOT NULL DEFAULT 'controlhub',
	MODIFY actor_user_id BIGINT UNSIGNED NULL;`

	realRes, err := AuditSQL(t.Context(), Request{
		SQL:           realChangeSQL,
		Dialect:       spec.DialectMySQL,
		TargetVersion: "8.0.40",
		Preset:        "safety",
	})
	if err != nil {
		t.Fatalf("safety real-change audit failed: %v", err)
	}
	var sawCompatDefault, sawNullability bool
	for _, f := range realRes.Statements[1].Findings {
		if f.RuleID == "ddl.alter.modify_column.compatibility.require" && f.Level == "blocker" &&
			(f.Metadata["source_default"] != nil || f.Metadata["target_default"] != nil) {
			sawCompatDefault = true
		}
		if f.RuleID == "ddl.alter.modify_column.explicit_nullability_change.forbid" && f.Level == "blocker" {
			sawNullability = true
		}
	}
	if !sawCompatDefault || !sawNullability {
		t.Fatalf("safety must still block real default and nullability transitions, got compatDefault=%v nullability=%v findings=%+v",
			sawCompatDefault, sawNullability, realRes.Statements[1].Findings)
	}

	// Offline single-statement MODIFY without prior state: safety emits 0 notices/blockers
	// (evidence gaps remain honest), while standard still emits the unknown_prior_state notice.
	offlineModifySQL := "ALTER TABLE query_execution_claims MODIFY schema_name VARCHAR(128) NOT NULL DEFAULT '' COLLATE utf8mb4_0900_bin;"
	safeOffline, err := AuditSQL(t.Context(), Request{
		SQL:           offlineModifySQL,
		Dialect:       spec.DialectMySQL,
		TargetVersion: "8.0.40",
		Preset:        "safety",
	})
	if err != nil {
		t.Fatalf("safety offline modify failed: %v", err)
	}
	if len(safeOffline.Statements[0].Findings) != 0 {
		t.Fatalf("safety offline restated MODIFY expected 0 findings, got %+v", safeOffline.Statements[0].Findings)
	}
	stdOffline, err := AuditSQL(t.Context(), Request{
		SQL:           offlineModifySQL,
		Dialect:       spec.DialectMySQL,
		TargetVersion: "8.0.40",
		Preset:        "standard",
	})
	if err != nil {
		t.Fatalf("standard offline modify failed: %v", err)
	}
	var sawAdvisory bool
	for _, f := range stdOffline.Statements[0].Findings {
		if f.RuleID == "ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory" {
			sawAdvisory = true
		}
	}
	if !sawAdvisory {
		t.Fatalf("standard offline MODIFY must still emit unknown_prior_state advisory, got %+v", stdOffline.Statements[0].Findings)
	}
}
