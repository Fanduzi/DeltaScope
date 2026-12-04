// Package ddl verifies Tier-1 DDL column rule behavior.
package ddl

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestTableColumnsMinCountRuleFindsEmptyTables(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newTableColumnsMinCountRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelBlocker,
		Params:  map[string]any{"limit": 1},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users"))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnCommentRequiredRuleFindsMissingComments(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnCommentRequiredRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params:  map[string]any{"required": true},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "name", Type: "varchar(32)"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnNameMaxLengthRuleFindsLongNames(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnNameMaxLengthRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelBlocker,
		Params:  map[string]any{"limit": 8},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "display_name", Type: "varchar(32)", Comment: "'name'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnVarcharMaxLengthRuleFindsOversizedColumns(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnVarcharMaxLengthRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelBlocker,
		Params:  map[string]any{"limit": 64},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "bio", Type: "varchar(255)", Length: 255, Comment: "'bio'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnDefaultRequiredRuleFindsMissingDefaults(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnDefaultRequiredRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params:  map[string]any{"required": true},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "score", Type: "int", NotNull: true, Comment: "'score'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnDefaultRequiredSerialTypes(t *testing.T) {
	t.Parallel()
	r := columnDefaultRequiredRule{required: true}
	for _, dialect := range []spec.Dialect{spec.DialectPostgreSQL, spec.DialectMySQL, spec.DialectTiDB} {
		for _, name := range []string{"smallserial", "serial2", "serial", "serial4", "bigserial", "serial8"} {
			for _, prefix := range []string{"", "pg_catalog.", "app."} {
				stmt := createTableWithColumns("users", spec.Column{Name: "id", Type: prefix + name})
				stmt.Dialect = dialect
				findings, err := r.Evaluate(context.Background(), stmt)
				allocated := dialect == spec.DialectPostgreSQL && prefix != "app."
				if err != nil || (len(findings) == 0) != allocated {
					t.Errorf("%s %s%s: got %d findings, allocated=%t, err=%v", dialect, prefix, name, len(findings), allocated, err)
				}
			}
		}
	}
}

func TestColumnDefaultRequiredAllocatedAndGeneratedExemptions(t *testing.T) {
	t.Parallel()
	r := columnDefaultRequiredRule{required: true, level: rule.LevelWarning}
	cases := []struct {
		name      string
		dialect   spec.Dialect
		column    spec.Column
		wantCount int
	}{
		{name: "mysql_auto_increment", dialect: spec.DialectMySQL, column: spec.Column{Name: "id", Type: "bigint", AutoIncrement: true}, wantCount: 0},
		{name: "tidb_auto_random", dialect: spec.DialectTiDB, column: spec.Column{Name: "id", Type: "bigint", AutoRandom: true}, wantCount: 0},
		{name: "pg_identity", dialect: spec.DialectPostgreSQL, column: spec.Column{Name: "id", Type: "bigint", IsIdentity: true}, wantCount: 0},
		{name: "mysql_generated_struct", dialect: spec.DialectMySQL, column: spec.Column{Name: "g", Type: "int", Generated: &spec.GeneratedColumn{Storage: "stored"}}, wantCount: 0},
		{name: "pg_generated_when", dialect: spec.DialectPostgreSQL, column: spec.Column{Name: "g", Type: "int", GeneratedWhen: "a"}, wantCount: 0},
		{name: "whitespace_generated_when_not_exempt", dialect: spec.DialectPostgreSQL, column: spec.Column{Name: "c", Type: "int", GeneratedWhen: "   "}, wantCount: 1},
		{name: "ordinary_column_requires_default", dialect: spec.DialectMySQL, column: spec.Column{Name: "name", Type: "varchar(64)"}, wantCount: 1},
	}
	for _, tc := range cases {
		stmt := createTableWithColumns("users", tc.column)
		stmt.Dialect = tc.dialect
		findings, err := r.Evaluate(context.Background(), stmt)
		if err != nil {
			t.Fatalf("%s: evaluate: %v", tc.name, err)
		}
		if len(findings) != tc.wantCount {
			t.Errorf("%s: got %d findings, want %d", tc.name, len(findings), tc.wantCount)
		}
	}
}

func TestColumnCommentRequiredRuleDialectScope(t *testing.T) {
	t.Parallel()
	r := columnCommentRequiredRule{required: true, level: rule.LevelWarning}
	for _, tc := range []struct {
		dialect   spec.Dialect
		wantApply bool
		wantCount int
	}{
		{dialect: spec.DialectMySQL, wantApply: true, wantCount: 1},
		{dialect: spec.DialectTiDB, wantApply: true, wantCount: 1},
		{dialect: spec.DialectPostgreSQL, wantApply: false, wantCount: 0},
	} {
		stmt := createTableWithColumns("users", spec.Column{Name: "email", Type: "varchar(64)"})
		stmt.Dialect = tc.dialect
		if got := r.AppliesTo(stmt); got != tc.wantApply {
			t.Errorf("%s: AppliesTo=%t, want %t", tc.dialect, got, tc.wantApply)
		}
		findings, err := r.Evaluate(context.Background(), stmt)
		if err != nil {
			t.Fatalf("%s: evaluate: %v", tc.dialect, err)
		}
		if len(findings) != tc.wantCount {
			t.Errorf("%s: got %d findings, want %d", tc.dialect, len(findings), tc.wantCount)
		}
	}
}

func TestColumnDefaultRequiredRuleIgnoresBlobTextLikeColumns(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnDefaultRequiredRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params:  map[string]any{"required": true},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "payload", Type: "json", Comment: "'payload'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected no findings, got %d", len(findings))
	}
}

func TestColumnNotNullRequiredRuleFindsNullableBusinessColumns(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnNotNullRequiredRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params: map[string]any{
			"required":        true,
			"allow_time_null": true,
		},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "status", Type: "varchar(16)", Length: 16, Comment: "'status'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnNotNullRequiredRuleAllowsTimeLikeNullableColumnsWhenConfigured(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnNotNullRequiredRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params: map[string]any{
			"required":        true,
			"allow_time_null": true,
		},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "deleted_at", Type: "datetime", Comment: "'deleted'"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("expected no findings, got %d", len(findings))
	}
}

func TestColumnFloatDoubleForbiddenRuleFindsFloatColumns(t *testing.T) {
	t.Parallel()
	ruleUnderTest, err := newColumnFloatDoubleForbiddenRule(policy.RulePolicy{
		Enabled: true,
		Level:   rule.LevelWarning,
		Params:  map[string]any{"forbid": true},
	})
	if err != nil {
		t.Fatalf("construct rule: %v", err)
	}

	findings, err := ruleUnderTest.Evaluate(context.Background(), createTableWithColumns("users", spec.Column{Name: "ratio", Type: "float", Comment: "'ratio'", NotNull: true, HasDefault: true, DefaultValue: "0"}))
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("expected 1 finding, got %d", len(findings))
	}
}

func TestColumnNameGovernanceRules(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		columns   []spec.Column
		rules     map[string]policy.RulePolicy
		wantIDs   []string
		wantCount int
	}{
		{
			name: "column prefix suffix and contains checks run independently",
			columns: []spec.Column{
				{Name: "user", Type: "bigint", Comment: "'user'"},
			},
			rules: map[string]policy.RulePolicy{
				"ddl.column.name.prefix.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"prefix": "col_"},
				},
				"ddl.column.name.suffix.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"suffix": "_id"},
				},
				"ddl.column.name.contains.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"contains": []string{"user", "account"}},
				},
			},
			wantIDs:   []string{"ddl.column.name.prefix.require", "ddl.column.name.suffix.require"},
			wantCount: 2,
		},
		{
			name: "inactive column naming constraints stay quiet",
			columns: []spec.Column{
				{Name: "user", Type: "bigint", Comment: "'user'"},
			},
			rules: map[string]policy.RulePolicy{
				"ddl.column.name.prefix.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"prefix": " "},
				},
				"ddl.column.name.suffix.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"suffix": ""},
				},
				"ddl.column.name.contains.require": {
					Enabled: true,
					Level:   rule.LevelWarning,
					Params:  map[string]any{"contains": []string{"", " "}},
				},
			},
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt := tt
			t.Parallel()
			findings := evaluateDDLFindings(t, policy.Policy{Rules: tt.rules}, createTableWithColumns("users", tt.columns...))

			if len(findings) != tt.wantCount {
				t.Fatalf("expected %d findings, got %d", tt.wantCount, len(findings))
			}
			for i, wantID := range tt.wantIDs {
				if findings[i].RuleID != wantID {
					t.Fatalf("expected finding %d to use rule %q, got %q", i, wantID, findings[i].RuleID)
				}
			}
		})
	}
}

func createTableWithColumns(name string, columns ...spec.Column) spec.Statement {
	return spec.Statement{
		Kind: spec.KindDDL,
		DDL: &spec.DDL{
			Table:   &spec.Table{Name: name, Comment: "'table'"},
			Columns: columns,
			PrimaryKey: &spec.Index{
				Name:    "primary",
				Columns: []string{"id"},
			},
		},
	}
}
