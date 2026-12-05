//go:build postgresql

package postgresql

import (
	"context"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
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

	if result.Statements[0].Kind != spec.KindDDL {
		t.Fatalf("expected first statement to be DDL, got %q", result.Statements[0].Kind)
	}
	if result.Statements[1].Kind != spec.KindDML {
		t.Fatalf("expected second statement to be DML, got %q", result.Statements[1].Kind)
	}
	if result.Statements[0].RawSQL != "create table t1 (id bigint);" {
		t.Fatalf("expected first statement SQL to be sliced, got %q", result.Statements[0].RawSQL)
	}
	if result.Statements[1].RawSQL != "update t1 set id = 2 where id = 1;" {
		t.Fatalf("expected second statement SQL to be sliced, got %q", result.Statements[1].RawSQL)
	}
}

func TestPGExtractorExtractNormalizesStatementSQL(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), " create table t1 (id bigint); ")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, " create table t1 (id bigint); ")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if statement.Kind != spec.KindDDL {
		t.Fatalf("expected kind %q, got %q", spec.KindDDL, statement.Kind)
	}
	if statement.Dialect != spec.DialectPostgreSQL {
		t.Fatalf("expected dialect %q, got %q", spec.DialectPostgreSQL, statement.Dialect)
	}
	if statement.RawSQL != " create table t1 (id bigint); " {
		t.Fatalf("expected raw SQL preserved, got %q", statement.RawSQL)
	}
	if statement.NormalizedSQL != "create table t1 (id bigint)" {
		t.Fatalf("expected normalized SQL without outer whitespace or trailing semicolon, got %q", statement.NormalizedSQL)
	}
}

func TestParserMarksUnsupportedPostgreSQLStatementsStructurally(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "select 1;")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract unsupported statement: %v", err)
	}
	if statement.Kind != spec.KindUnknown {
		t.Fatalf("expected unsupported statement kind unknown, got %q", statement.Kind)
	}
	if statement.Unsupported == nil {
		t.Fatal("expected unsupported detail to be populated")
	}
	if statement.Unsupported.Feature != "select" {
		t.Fatalf("expected unsupported feature select, got %#v", statement.Unsupported)
	}
	if statement.Unsupported.Reason == "" {
		t.Fatalf("expected unsupported reason, got %#v", statement.Unsupported)
	}
}

func TestParserSupportsApprovedPostgreSQLAlterTableWhitelist(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "alter table users rename column old_name to new_name;")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract supported alter table statement: %v", err)
	}
	if statement.Kind != spec.KindDDL {
		t.Fatalf("expected ddl statement kind, got %q", statement.Kind)
	}
	if statement.DDL == nil || statement.DDL.Operation != spec.DDLOperationAlterTable {
		t.Fatalf("expected alter table ddl payload, got %#v", statement.DDL)
	}
	if len(statement.DDL.Alter) != 1 {
		t.Fatalf("expected one alter action, got %#v", statement.DDL)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "rename_column" {
		t.Fatalf("expected rename_column action, got %#v", alter)
	}
	if alter.Column == nil || alter.Column.OldName != "old_name" || alter.Column.Definition == nil || alter.Column.Definition.Name != "new_name" {
		t.Fatalf("expected old/new column names, got %#v", alter.Column)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported alter table to omit unsupported detail, got %#v", statement.Unsupported)
	}
}

func TestParserPreservesDropConstraintActionForPostgreSQL(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "alter table public.users drop constraint users_pkey;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.DDL == nil || len(statement.DDL.Alter) != 1 {
		t.Fatalf("expected one alter action, got %#v", statement)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "drop_constraint" {
		t.Fatalf("expected drop_constraint action, got %#v", alter)
	}
	if alter.Name != "users_pkey" {
		t.Fatalf("expected preserved constraint name, got %#v", alter)
	}
}

func TestParserPreservesSetDataTypeActionForPostgreSQL(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "alter table users alter column status type bigint;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported alter column type, got unsupported %#v", statement.Unsupported)
	}
	if statement.DDL == nil || len(statement.DDL.Alter) != 1 {
		t.Fatalf("expected one alter action, got %#v", statement)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_data_type" {
		t.Fatalf("expected set_data_type action, got %#v", alter)
	}
	if alter.Column == nil || alter.Column.OldName != "status" || alter.Column.Definition == nil || alter.Column.Definition.Type == "" {
		t.Fatalf("expected preserved alter-column type payload, got %#v", alter.Column)
	}
}

func TestParserSetDataTypeBasicHasNoUsingOption(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users ALTER COLUMN name TYPE text")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_data_type" {
		t.Fatalf("action = %q, want set_data_type", alter.Action)
	}
	if alter.Options != nil {
		t.Fatalf("expected nil options for basic ALTER COLUMN TYPE, got %v", alter.Options)
	}
}

func TestParserSetDataTypeUsingAddsHasUsingOption(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users ALTER COLUMN name TYPE jsonb USING to_jsonb(name)")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_data_type" {
		t.Fatalf("action = %q, want set_data_type", alter.Action)
	}
	if alter.Options == nil || alter.Options["has_using"] != "true" {
		t.Fatalf("expected has_using=true in options, got %v", alter.Options)
	}
}

func TestParserSetLoggedNormalizesAction(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users SET LOGGED")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_logged" {
		t.Fatalf("action = %q, want set_logged", alter.Action)
	}
	if alter.Options["logged"] != "true" {
		t.Fatalf("expected logged=true, got %v", alter.Options)
	}
}

func TestParserSetUnloggedNormalizesAction(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users SET UNLOGGED")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_unlogged" {
		t.Fatalf("action = %q, want set_unlogged", alter.Action)
	}
	if alter.Options["logged"] != "false" {
		t.Fatalf("expected logged=false, got %v", alter.Options)
	}
}

func TestParserSetTablespaceNormalizesAction(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users SET TABLESPACE fastspace")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_tablespace" {
		t.Fatalf("action = %q, want set_tablespace", alter.Action)
	}
	if alter.Options["tablespace"] != "fastspace" {
		t.Fatalf("expected tablespace=fastspace, got %v", alter.Options)
	}
}

func TestParserSetAccessMethodNormalizesAction(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users SET ACCESS METHOD heap")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_access_method" {
		t.Fatalf("action = %q, want set_access_method", alter.Action)
	}
	if alter.Options["access_method"] != "heap" {
		t.Fatalf("expected access_method=heap, got %v", alter.Options)
	}
	if alter.Options["is_default"] != "false" {
		t.Fatalf("expected is_default=false, got %v", alter.Options)
	}
}

func TestParserSetAccessMethodDefaultNormalizesAction(t *testing.T) {
	t.Parallel()
	parser := New()
	result, err := parser.Parse(context.Background(), "ALTER TABLE users SET ACCESS METHOD DEFAULT")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported, got unsupported: %s", statement.Unsupported.Feature)
	}
	alter := statement.DDL.Alter[0]
	if alter.Action != "set_access_method" {
		t.Fatalf("action = %q, want set_access_method", alter.Action)
	}
	if alter.Options["access_method"] != "default" {
		t.Fatalf("expected access_method=default, got %v", alter.Options)
	}
	if alter.Options["is_default"] != "true" {
		t.Fatalf("expected is_default=true, got %v", alter.Options)
	}
}

func TestParserSupportsPostgreSQLCreateView(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "create view public.active_users as select id from public.users;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported create view, got unsupported %#v", statement.Unsupported)
	}
	if statement.DDL == nil {
		t.Fatalf("expected ddl payload, got %#v", statement)
	}
	if statement.DDL.Operation != spec.DDLOperationCreateView {
		t.Fatalf("expected create view operation, got %#v", statement.DDL)
	}
	if statement.DDL.Table == nil || statement.DDL.Table.Schema != "public" || statement.DDL.Table.Name != "active_users" {
		t.Fatalf("expected qualified view target, got %#v", statement.DDL.Table)
	}
	if !statement.DDL.HasSelect {
		t.Fatalf("expected create view to preserve select shape, got %#v", statement.DDL)
	}
}

func TestParserSupportsPostgreSQLCreateOrReplaceView(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "create or replace view public.active_users as select id from public.users;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Kind != spec.KindDDL {
		t.Fatalf("expected kind DDL, got %q", statement.Kind)
	}
	if statement.DDL == nil {
		t.Fatal("expected DDL metadata")
	}
	if statement.DDL.Operation != spec.DDLOperationCreateView {
		t.Fatalf("expected operation create_view, got %q", statement.DDL.Operation)
	}
	if statement.DDL.Options["replace"] != "true" {
		t.Fatalf("expected options[replace]=true, got %q", statement.DDL.Options["replace"])
	}
}

func TestParserSupportsPostgreSQLCreateTemporaryView(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "create temporary view public.active_users as select id from public.users;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Kind != spec.KindDDL {
		t.Fatalf("expected kind DDL, got %q", statement.Kind)
	}
	if statement.DDL == nil {
		t.Fatal("expected DDL metadata")
	}
	if statement.DDL.Operation != spec.DDLOperationCreateView {
		t.Fatalf("expected operation create_view, got %q", statement.DDL.Operation)
	}
	if statement.DDL.Options["temporary"] != "true" {
		t.Fatalf("expected options[temporary]=true, got %q", statement.DDL.Options["temporary"])
	}
}

func TestParserSupportsPostgreSQLDropView(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "drop view if exists public.active_users;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil {
		t.Fatalf("expected supported drop view, got unsupported %#v", statement.Unsupported)
	}
	if statement.DDL == nil {
		t.Fatalf("expected ddl payload, got %#v", statement)
	}
	if statement.DDL.Operation != spec.DDLOperationDropView {
		t.Fatalf("expected drop view operation, got %#v", statement.DDL)
	}
	if statement.DDL.Table == nil || statement.DDL.Table.Schema != "public" || statement.DDL.Table.Name != "active_users" {
		t.Fatalf("expected qualified view target, got %#v", statement.DDL.Table)
	}
	if statement.DDL.Options["if_exists"] != "true" {
		t.Fatalf("expected if_exists option, got %#v", statement.DDL.Options)
	}
}

func TestParserPostgreSQLMultiTargetDropView(t *testing.T) {
	t.Parallel()
	parser := New()

	result, err := parser.Parse(context.Background(), "drop view public.active_users, public.disabled_users;")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(result.Statements) != 1 {
		t.Fatalf("expected 1 statement, got %d", len(result.Statements))
	}

	statement, err := result.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, result.Statements[0].RawSQL)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if statement.Unsupported != nil || statement.DDL == nil || statement.DDL.Operation != spec.DDLOperationDropView {
		t.Fatalf("expected modeled DROP VIEW, got %#v", statement)
	}
	targets := statement.DDL.PGDropViewTargets
	if len(targets) != 2 || targets[0].Table != (spec.Table{Schema: "public", Name: "active_users"}) ||
		targets[1].Table != (spec.Table{Schema: "public", Name: "disabled_users"}) {
		t.Fatalf("expected both exact targets in authored order, got %#v", targets)
	}
}

func TestParserHandlesPGTransactionAndSessionStatements(t *testing.T) {
	t.Parallel()
	parser := New()

	cases := []struct {
		name               string
		sql                string
		wantUnsupported    string
		wantSessionControl bool
		wantPreserveState  bool
		wantContamSearch   bool
	}{
		{name: "begin", sql: "BEGIN;", wantSessionControl: true, wantPreserveState: true},
		{name: "start transaction", sql: "START TRANSACTION ISOLATION LEVEL READ COMMITTED;", wantSessionControl: true, wantPreserveState: true},
		{name: "commit", sql: "COMMIT;", wantSessionControl: true, wantPreserveState: true},
		{name: "savepoint", sql: "SAVEPOINT sp1;", wantSessionControl: true, wantPreserveState: true},
		{name: "release savepoint", sql: "RELEASE SAVEPOINT sp1;", wantSessionControl: true, wantPreserveState: true},
		{name: "rollback", sql: "ROLLBACK;", wantSessionControl: true, wantPreserveState: false},
		{name: "rollback to savepoint", sql: "ROLLBACK TO SAVEPOINT sp1;", wantSessionControl: true, wantPreserveState: false},
		{name: "set lock_timeout", sql: "SET lock_timeout = '2s';", wantSessionControl: true, wantPreserveState: true},
		{name: "set local statement_timeout", sql: "SET LOCAL statement_timeout = '5s';", wantSessionControl: true, wantPreserveState: true},
		{name: "set transaction", sql: "SET TRANSACTION READ WRITE;", wantSessionControl: true, wantPreserveState: true},
		{name: "reset lock_timeout", sql: "RESET lock_timeout;", wantSessionControl: true, wantPreserveState: true},
		{name: "set search_path", sql: "SET search_path TO app, public;", wantSessionControl: true, wantPreserveState: false, wantContamSearch: true},
		{name: "reset search_path", sql: "RESET search_path;", wantSessionControl: true, wantPreserveState: false, wantContamSearch: true},
		{name: "reset all", sql: "RESET ALL;", wantSessionControl: true, wantPreserveState: false, wantContamSearch: true},
		{name: "set role unsupported", sql: "SET ROLE admin;", wantUnsupported: "set_role"},
		{name: "set session authorization unsupported", sql: "SET SESSION AUTHORIZATION admin;", wantUnsupported: "set_session_authorization"},
		{name: "set session_replication_role unsupported", sql: "SET session_replication_role = 'replica';", wantUnsupported: "set_session_replication_role"},
		{name: "prepare transaction unsupported", sql: "PREPARE TRANSACTION 'tx1';", wantUnsupported: "transaction_prepared"},
		{name: "do block named feature", sql: "DO $$ BEGIN PERFORM 1; END $$;", wantUnsupported: "do_block"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parsed, err := parser.Parse(context.Background(), tc.sql)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.sql, err)
			}
			if len(parsed.Statements) != 1 {
				t.Fatalf("expected 1 statement, got %d", len(parsed.Statements))
			}
			stmt, err := parsed.Statements[0].Extractor.Extract(spec.DialectPostgreSQL, parsed.Statements[0].RawSQL)
			if err != nil {
				t.Fatalf("extract %q: %v", tc.sql, err)
			}
			if tc.wantUnsupported != "" {
				if stmt.Unsupported == nil || stmt.Unsupported.Feature != tc.wantUnsupported {
					t.Fatalf("expected unsupported feature %q, got %#v", tc.wantUnsupported, stmt.Unsupported)
				}
				return
			}
			if stmt.Unsupported != nil {
				t.Fatalf("expected exempt statement, got unsupported %#v", stmt.Unsupported)
			}
			if tc.wantSessionControl {
				if stmt.PGSessionControl == nil {
					t.Fatalf("expected PGSessionControl metadata, got nil")
				}
				if stmt.PGSessionControl.PreservesProspectiveState != tc.wantPreserveState {
					t.Fatalf("PreservesProspectiveState = %v, want %v", stmt.PGSessionControl.PreservesProspectiveState, tc.wantPreserveState)
				}
				if stmt.PGSessionControl.ContaminatesSearchPath != tc.wantContamSearch {
					t.Fatalf("ContaminatesSearchPath = %v, want %v", stmt.PGSessionControl.ContaminatesSearchPath, tc.wantContamSearch)
				}
			}
		})
	}
}
