package deltascope

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type presetPublicMetadataProvider struct{}

func (presetPublicMetadataProvider) LoadInstanceFacts(_ context.Context, _ Dialect, _ string) (*InstanceFacts, error) {
	return &InstanceFacts{
		Version:                  "8.0.36",
		DefaultCharset:           "utf8mb4",
		InnoDBDefaultRowFormat:   "DYNAMIC",
		InnoDBPageSizeBytes:      16384,
		InnoDBPageSizeKnown:      true,
		InnoDBLargePrefixEnabled: true,
		InnoDBLargePrefixKnown:   true,
	}, nil
}

func (presetPublicMetadataProvider) LoadTableSnapshot(_ context.Context, _ Dialect, schema, table string) (*TableSnapshot, error) {
	return &TableSnapshot{
		Schema: schema,
		Table:  &Table{Name: table},
		Exists: false,
	}, nil
}

func TestPublicAuditPresetAndErrorSentinels(t *testing.T) {
	t.Parallel()

	sql := `
CREATE TABLE users (
	id INT NOT NULL AUTO_INCREMENT PRIMARY KEY,
	email VARCHAR(255) NOT NULL,
	bio TEXT
);`

	res, err := Audit(t.Context(), Request{
		SQL:              sql,
		Dialect:          DialectMySQL,
		Preset:           "safety",
		Schema:           "app",
		MetadataProvider: presetPublicMetadataProvider{},
	})
	if err != nil {
		t.Fatalf("Audit safety preset: %v", err)
	}
	if res.Verdict != VerdictPass {
		t.Fatalf("expected VerdictPass under safety preset, got %q (findings=%+v gaps=%+v)",
			res.Verdict, res.Statements[0].Findings, res.Statements[0].EvidenceGaps)
	}

	delRes, err := Audit(t.Context(), Request{
		SQL:     "DELETE FROM users;",
		Dialect: DialectMySQL,
		Preset:  "safety",
	})
	if err != nil {
		t.Fatalf("Audit safety DELETE: %v", err)
	}
	if delRes.Verdict != VerdictReject {
		t.Fatalf("expected VerdictReject for DELETE without WHERE, got %q", delRes.Verdict)
	}

	if _, err := Audit(t.Context(), Request{
		SQL:     "DELETE FROM users;",
		Dialect: DialectMySQL,
		Preset:  "bogus",
	}); !errors.Is(err, ErrInvalidPreset) {
		t.Fatalf("expected ErrInvalidPreset, got %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "deltascope.yaml")
	if err := os.WriteFile(cfgPath, []byte("preset: safety\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Audit(t.Context(), Request{
		SQL:        "DELETE FROM users;",
		Dialect:    DialectMySQL,
		ConfigPath: cfgPath,
		Preset:     "strict",
	}); !errors.Is(err, ErrPresetConflict) {
		t.Fatalf("expected ErrPresetConflict, got %v", err)
	}
}
