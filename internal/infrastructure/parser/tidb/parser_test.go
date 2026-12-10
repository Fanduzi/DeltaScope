// Package tidbparser verifies TiDB-backed parser adapter behavior.
package tidbparser

import (
	"context"
	"testing"
)

func TestParserParsesMultiStatementSQL(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "create table t1 (id bigint); update t1 set id = 2 where id = 1;")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result.Statements) != 2 {
		t.Fatalf("expected 2 statements, got %d", len(result.Statements))
	}
	if result.Statements[0].Text() == "" || result.Statements[1].Text() == "" {
		t.Fatalf("expected parsed statement text to be populated")
	}
}

func TestParserReturnsErrorForInvalidSQL(t *testing.T) {
	t.Parallel()
	parser := New()

	_, err := parser.Parse(context.Background(), "create table")
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
}

func TestParserRejectsUnclosedQuotedDDL(t *testing.T) {
	t.Parallel()
	for _, sql := range []string{
		"ALTER TABLE `", "ALTER TABLE t ADD `", "CREATE RESOURCE GROUP `",
		"DROP TABLESPACE `", "DROP TRIGGER `", "DROP FUNCTION `", "DROP EVENT `",
		"DROP FUNCTION `foo", "DROP TRIGGER `foo", "DROP EVENT `foo", "DROP TABLESPACE `foo",
		"DROP TABLESPACE ts ENGINE='innodb", "DROP TABLESPACE ts ENGINE='innodb\\'",
		"DROP SERVER `foo``", "CREATE SPATIAL REFERENCE SYSTEM 123 NAME 'open",
	} {
		t.Run(sql, func(t *testing.T) {
			result, err := New().Parse(context.Background(), sql)
			if err == nil || len(result.Statements) != 0 {
				t.Fatalf("expected parser error and no statements, got %+v, %v", result, err)
			}
		})
	}
}

func TestQuotedTokenDecodersRejectUnclosedInput(t *testing.T) {
	for _, raw := range []string{"`", "`foo", "`foo``"} {
		tok := sqlTok{kind: tokQIdent, end: len(raw)}
		if name, ok := mysqlTablespaceName(raw, tok); ok || name != "" || tok.identText(raw) != "" {
			t.Errorf("accepted unclosed identifier %q", raw)
		}
	}
	for _, raw := range []string{"'", "'innodb", "'innodb''"} {
		toks := []sqlTok{{kind: tokStr, end: len(raw)}}
		if value, _, ok := mysqlTablespaceOptionValue(raw, toks, 0); ok || value != "" {
			t.Errorf("accepted unclosed option %q", raw)
		}
	}
}

func TestWrapStatementsReturnsExtractorBackedResults(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "create table t1 (id bigint); update t1 set id = 2 where id = 1;")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	wrapped := WrapStatements(result.Statements, result.Warnings)
	if len(wrapped) != 2 {
		t.Fatalf("expected 2 wrapped statements, got %d", len(wrapped))
	}
	if wrapped[0].RawSQL == "" || wrapped[1].RawSQL == "" {
		t.Fatalf("expected raw SQL to be preserved")
	}
	if wrapped[0].Extractor == nil || wrapped[1].Extractor == nil {
		t.Fatalf("expected wrapped statements to carry extractors")
	}
}
