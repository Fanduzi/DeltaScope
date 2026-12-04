//go:build postgresql

package cli

import (
	"slices"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

func TestMultiFileAuditPostgreSQL(t *testing.T) {
	dir := t.TempDir()
	first := writeAuditSource(t, dir, "001_add.sql", "\n  ALTER TABLE orders ADD CONSTRAINT chk_amount CHECK (amount >= 0) NOT VALID;")
	second := writeAuditSource(t, dir, "002_validate.sql", "\xef\xbb\xbf\n\n  ALTER TABLE orders VALIDATE CONSTRAINT chk_amount;\n  DELETE FROM orders;")
	for _, order := range []string{"independent", "ordered"} {
		t.Run(order, func(t *testing.T) {
			result := readMultiFileJSON(t, exitAudit, "--dir", dir, "--dialect", "postgresql", "--order", order)
			if len(result.Statements) != 3 || len(result.Files) != 2 || result.Context.Order != order ||
				result.Files[0].Path != first || result.Files[1].Path != second || result.Statements[0].Line != 2 || result.Statements[1].Line != 3 {
				t.Fatalf("unexpected report: %+v", result)
			}
			if !slices.ContainsFunc(result.Statements[2].Findings, func(f rule.Finding) bool {
				return f.RuleID == "dml.where.require" && f.StatementIndex == 2 && f.Location != nil && *f.Location == (rule.Location{File: second, Line: 4, Column: 3})
			}) {
				t.Fatalf("missing file-local blocker: %+v", result.Statements[2])
			}
			missingValidation := slices.ContainsFunc(result.GlobalFindings, func(f rule.Finding) bool {
				if f.RuleID != "ddl.pg.alter.not_valid_constraint.validate.require" {
					return false
				}
				if f.Location == nil || *f.Location != (rule.Location{File: first, Line: 2, Column: 3}) {
					t.Fatalf("incorrect NOT VALID finding location: %+v", f)
				}
				return true
			})
			if missingValidation != (order == "independent") {
				t.Fatalf("%s NOT VALID finding present = %v", order, missingValidation)
			}
		})
	}
}
