//go:build postgresql

package audit

import (
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditPresetsRealWorldPostgreSQL(t *testing.T) {
	t.Parallel()

	realWorldPGCreateTable := `
CREATE TABLE users (
	id SERIAL PRIMARY KEY,
	email VARCHAR(255) NOT NULL,
	profile JSONB,
	created_at TIMESTAMPTZ DEFAULT now()
);`

	for _, preset := range []string{"standard", "safety"} {
		res, err := AuditSQL(t.Context(), Request{
			SQL:     realWorldPGCreateTable,
			Dialect: spec.DialectPostgreSQL,
			Preset:  preset,
		})
		if err != nil {
			t.Fatalf("preset %q PG CREATE TABLE audit: %v", preset, err)
		}
		if res.Verdict != report.VerdictPass {
			t.Fatalf("preset %q: expected pass for real-world PG CREATE TABLE, got %q (findings=%+v)",
				preset, res.Verdict, res.Statements[0].Findings)
		}

		// Non-concurrent PG CREATE INDEX must stay review under safety and standard.
		idxRes, err := AuditSQL(t.Context(), Request{
			SQL:     "CREATE INDEX idx_users_email ON users (email);",
			Dialect: spec.DialectPostgreSQL,
			Preset:  preset,
		})
		if err != nil {
			t.Fatalf("preset %q PG CREATE INDEX audit: %v", preset, err)
		}
		if idxRes.Verdict != report.VerdictReview {
			t.Fatalf("preset %q: expected review for non-concurrent PG CREATE INDEX, got %q (findings=%+v)",
				preset, idxRes.Verdict, idxRes.Statements[0].Findings)
		}
	}
}
