package audit

import (
	"errors"
	"slices"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestAuditFilesOrderedBudgetSpansFileBoundaries(t *testing.T) {
	result, err := auditWithLimits(t.Context(), Request{Dialect: spec.DialectMySQL, Files: []SourceFile{
		{Path: "first.sql", SQL: "SELECT 1; SELECT 2;"},
		{Path: "second.sql", SQL: "\n\tDELETE FROM users;"},
	}}, auditLimits{orderedStatements: 2})
	if !errors.Is(err, ErrUnsupportedStatement) || len(result.Files) != 2 || len(result.Unsupported) != 1 || len(result.Diagnostics) != 1 {
		t.Fatalf("shared statement budget: err=%v result=%+v", err, result)
	}
	item := result.Unsupported[0]
	if item.Feature != spec.AuditResourceLimitFeature || item.Index != 2 || item.File != "second.sql" || item.Line != 2 || item.Column != 2 ||
		result.Files[0].Coverage.Status != report.CoverageComplete || result.Files[1].Coverage.Status != report.CoverageIncomplete || result.Summary.Blockers != 0 {
		t.Fatalf("incorrect ordered budget evidence: %+v", result)
	}
}

func TestAuditFilesOrderedParseFailureUsesBatchPosition(t *testing.T) {
	result, err := AuditSQL(t.Context(), Request{Dialect: spec.DialectMySQL, Files: []SourceFile{
		{Path: "a.sql", SQL: "CREATE TABLE users (id BIGINT PRIMARY KEY, name VARCHAR(20));\n\nALTER TABLE users MODIFY COLUMN name VARCHAR(15);"},
		{Path: "b.sql", SQL: "/* unclosed comment"},
		{Path: "c.sql", SQL: "ALTER TABLE users MODIFY COLUMN name VARCHAR(10);"},
	}})
	if !errors.Is(err, errParserUnsupported) || len(result.Statements) != 3 || !result.Files[1].ParseError {
		t.Fatalf("batch recovery: err=%v result=%+v", err, result)
	}
	finding := slices.ContainsFunc(result.Statements[1].Findings, func(f rule.Finding) bool {
		return f.Level == rule.LevelBlocker && f.Metadata["source_length"] == 20 && f.Metadata["target_length"] == 15
	})
	gap := slices.ContainsFunc(result.Statements[2].EvidenceGaps, func(g rule.EvidenceGap) bool {
		return g.ReasonCode == "unknown_table_state"
	})
	if !finding || !gap {
		t.Fatalf("parse failure affected the wrong part of the batch: %+v", result.Statements)
	}
}

func TestAuditFilesOrderedAllParseErrorsWithPGMismatchStayIncomplete(t *testing.T) {
	result, err := AuditSQL(t.Context(), Request{Dialect: spec.DialectMySQL, Files: []SourceFile{
		{Path: "001_pg.sql", SQL: "CREATE INDEX CONCURRENTLY idx_u ON users (id);"},
		{Path: "002_bad.sql", SQL: "SELECT 'unclosed"},
	}})
	if !errors.Is(err, errParserUnsupported) {
		t.Fatalf("expected errParserUnsupported, got %v", err)
	}
	if result.Coverage.Status != report.CoverageIncomplete || result.Verdict != report.VerdictReview {
		t.Fatalf("expected top-level coverage=incomplete and verdict=review, got coverage=%+v verdict=%q", result.Coverage, result.Verdict)
	}
	if len(result.Files) != 2 || !result.Files[0].ParseError || !result.Files[1].ParseError ||
		result.Files[0].Coverage.Status != report.CoverageIncomplete || result.Files[1].Coverage.Status != report.CoverageIncomplete {
		t.Fatalf("expected both file summaries marked parse_error+incomplete, got %+v", result.Files)
	}
}

func TestWithFileSummariesIgnoresUnattributedEntries(t *testing.T) {
	in := report.Result{
		Statements:  []report.StatementResult{{Index: 0, Kind: "ddl", File: "unknown.sql"}},
		Unsupported: []spec.UnsupportedDetail{{Feature: "x", File: "unknown.sql"}},
		Diagnostics: []spec.Diagnostic{{Classification: spec.DiagnosticParserError, File: "unknown.sql"}},
	}
	out := withFileSummaries(in, []SourceFile{{Path: "known.sql", SQL: "SELECT 1;"}})
	if len(out.Files) != 1 || out.Files[0].Path != "known.sql" {
		t.Fatalf("unexpected file summary: %+v", out.Files)
	}
}
