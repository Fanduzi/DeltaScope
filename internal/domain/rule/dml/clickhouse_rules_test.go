package dml_test

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	dmlrules "github.com/Fanduzi/DeltaScope/internal/domain/rule/dml"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	chparser "github.com/Fanduzi/DeltaScope/internal/infrastructure/parser/clickhouse"
)

func evalCHDML(t *testing.T, sql string) []rule.Finding {
	t.Helper()
	parsed, err := chparser.New().Parse(context.Background(), sql)
	if err != nil {
		t.Fatalf("parse %q: %v", sql, err)
	}
	stmt, err := parsed.Statements[0].Extractor.Extract(spec.DialectClickHouse, parsed.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract %q: %v", sql, err)
	}
	reg := rule.NewRegistry()
	if err := dmlrules.Register(reg, policy.Default()); err != nil {
		t.Fatalf("register dml: %v", err)
	}
	findings, err := reg.EvaluateStatement(context.Background(), stmt)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return findings
}

func TestClickHouseDMLAndQueryRules(t *testing.T) {
	cases := []struct {
		name     string
		sql      string
		wantRule string
	}{
		{"delete tautological where", "DELETE FROM events WHERE true", "dml.ch.delete.where.require"},
		{"insert without column list", "INSERT INTO events VALUES (1, 'ok')", "dml.ch.insert.columns.require"},
		{"select star", "SELECT * FROM events WHERE id = 1", "dml.ch.select.star.warn"},
		{"select final", "SELECT id FROM events FINAL WHERE id = 1", "dml.ch.select.final.warn"},
		{"select external table function", "SELECT id FROM url('https://example.com/data.csv', 'CSV')", "dml.ch.select.external_table_function.warn"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := evalCHDML(t, tc.sql)
			found := false
			for _, f := range findings {
				if f.RuleID == tc.wantRule {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("expected rule %s for %q, got %+v", tc.wantRule, tc.sql, findings)
			}
		})
	}

	// Clean query triggers zero findings.
	if findings := evalCHDML(t, "SELECT id FROM events WHERE id = 1"); len(findings) != 0 {
		t.Fatalf("expected clean SELECT to have 0 findings, got %+v", findings)
	}
}
