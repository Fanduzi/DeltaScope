//go:build postgresql

package cli

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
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

type pgProspectiveCLIMetadataClient struct {
	*fakeMetadataClient
	snapshots map[string]*spec.TableSnapshot
}

func (c *pgProspectiveCLIMetadataClient) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	c.tableSnapshotCalls = append(c.tableSnapshotCalls, struct {
		Schema string
		Table  string
	}{Schema: schema, Table: table})
	if snap, ok := c.snapshots[schema+"."+table]; ok {
		return snap, nil
	}
	return &spec.TableSnapshot{
		Schema: schema,
		Exists: false,
		Table:  &spec.Table{Schema: schema, Name: table},
	}, nil
}

func (c *pgProspectiveCLIMetadataClient) LoadPlanEstimate(context.Context, spec.Statement) (*spec.ImpactEstimate, error) {
	c.planCalls++
	rows := int64(100000)
	ratio := 1.0
	return &spec.ImpactEstimate{
		EstimatedRows:  &rows,
		EstimatedRatio: &ratio,
		RiskLevel:      spec.ImpactRiskHigh,
		Confidence:     spec.ImpactConfidenceHigh,
		Source:         spec.ImpactSourcePlan,
		ReasonCodes:    []string{"planner_estimate"},
	}, nil
}

func assertNoPGProspectiveInternalMarkers(t *testing.T, rawJSON string) {
	t.Helper()
	for _, token := range []string{
		`"prospective"`,
		`"Prospective"`,
		"pg_prospective_columns_known",
		"PGProspectiveColumnsKnown",
		"pg_prospective_drop_dep_risk",
		"PGProspectiveDropDepRisk",
		"pg_target_stale",
		"PGTargetStale",
		"pg_table_temporary",
		"PGTableTemporary",
		"pg_drop_cascade",
		"PGDropCascade",
		"pg_partition_target",
		"PGPartitionTarget",
		"pg_target_catalog_qualified",
		"PGTargetCatalogQualified",
		"pg_foreign_key",
		"PGForeignKey",
		"pg_drop_schemas",
		"PGDropSchemas",
		"pg_drop_relations",
		"PGDropRelations",
	} {
		if strings.Contains(rawJSON, token) {
			t.Fatalf("public JSON leaked internal marker %q:\n%s", token, rawJSON)
		}
	}
	var decoded any
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil {
		t.Fatalf("decode raw JSON for marker check: %v", err)
	}
	forbiddenKeys := map[string]struct{}{
		"prospective":                  {},
		"pg_prospective_columns_known": {},
		"pgprospectivecolumnsknown":    {},
		"pg_prospective_drop_dep_risk": {},
		"pgprospectivedropdeprisk":     {},
		"pg_target_stale":              {},
		"pgtargetstale":                {},
		"pg_table_temporary":           {},
		"pgtabletemporary":             {},
		"pg_drop_cascade":              {},
		"pgdropcascade":                {},
		"pg_partition_target":          {},
		"pgpartitiontarget":            {},
		"pg_target_catalog_qualified":  {},
		"pgtargetcatalogqualified":     {},
		"pg_foreign_key":               {},
		"pgforeignkey":                 {},
		"pg_drop_schemas":              {},
		"pgdropschemas":                {},
		"pg_drop_relations":            {},
		"pgdroprelations":              {},
	}
	var walk func(any)
	walk = func(node any) {
		switch typed := node.(type) {
		case map[string]any:
			for k, v := range typed {
				if _, bad := forbiddenKeys[strings.ToLower(k)]; bad {
					t.Fatalf("public JSON contains internal key %q:\n%s", k, rawJSON)
				}
				walk(v)
			}
		case []any:
			for _, item := range typed {
				walk(item)
			}
		}
	}
	walk(decoded)
}

func assertNoUnknownTableStateGaps(t *testing.T, result multiFileJSON) {
	t.Helper()
	for i, stmt := range result.Statements {
		for _, gap := range stmt.EvidenceGaps {
			if gap.ReasonCode == "unknown_table_state" {
				t.Fatalf("statement %d (%s) emitted forbidden unknown_table_state gap on PostgreSQL: %+v", i, stmt.File, gap)
			}
		}
	}
}

func findMultiFileFinding(stmt report.StatementResult, ruleID string) (rule.Finding, bool) {
	for _, f := range stmt.Findings {
		if f.RuleID == ruleID {
			return f, true
		}
	}
	return rule.Finding{}, false
}

func TestMultiFileAuditPostgreSQLProspectiveMigrationChain(t *testing.T) {
	dir := t.TempDir()
	first := writeAuditSource(t, dir, "001_create_orders.sql", `CREATE TABLE orders (id BIGINT, "Email" TEXT);`)
	second := writeAuditSource(t, dir, "002_alter_and_index.sql", strings.Join([]string{
		`ALTER TABLE orders ADD COLUMN note TEXT;`,
		`ALTER TABLE orders RENAME COLUMN "Email" TO mail;`,
		`CREATE INDEX idx_orders_mail ON orders (mail);`,
		`  CREATE INDEX idx_orders_missing ON orders (missing_col);`,
		`ALTER TABLE orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id);`,
	}, "\n"))
	third := writeAuditSource(t, dir, "003_drop_and_write.sql", strings.Join([]string{
		`UPDATE orders SET note = 'updated' WHERE id = 1;`,
		`DROP TABLE orders;`,
		`  INSERT INTO orders (id, mail, note) VALUES (1, 'a@example.com', 'ok');`,
	}, "\n"))

	for _, order := range []string{"ordered", "independent"} {
		t.Run("offline_"+order, func(t *testing.T) {
			rawJSON := runMultiFileAudit(t, exitAudit, "--dir", dir, "--dialect", "postgresql", "--order", order, "--format", "json")
			assertNoPGProspectiveInternalMarkers(t, rawJSON)
			result := decodeAuditOutput[multiFileJSON](t, rawJSON)
			assertNoUnknownTableStateGaps(t, result)

			if len(result.Files) != 3 || len(result.Statements) != 9 || result.Context.Order != order ||
				result.Files[0].Path != first || result.Files[1].Path != second || result.Files[2].Path != third {
				t.Fatalf("unexpected report structure: %+v", result)
			}
			if order == "ordered" {
				for _, idx := range []int{1, 2, 5} {
					for _, gap := range result.Statements[idx].EvidenceGaps {
						if gap.ReasonCode == "unproven_column_identity" || gap.ReasonCode == "unproven_column_target" {
							t.Fatalf("ordered resolved ALTER statement %d emitted %s gap: %+v", idx, gap.ReasonCode, gap)
						}
					}
				}
			}

			// File 002 must never produce false missing-table or BIGINT-PK blockers.
			for idx := 1; idx <= 5; idx++ {
				if f, ok := findMultiFileFinding(result.Statements[idx], "ddl.table.exists.alter.require"); ok {
					t.Fatalf("%s statement %d reported false table_does_not_exist blocker: %+v", order, idx, f)
				}
			}
			if f, ok := findMultiFileFinding(result.Statements[1], "ddl.alter.add_column.exists.forbid"); ok {
				t.Fatalf("%s ADD COLUMN note reported false duplicate blocker: %+v", order, f)
			}
			if f, ok := findMultiFileFinding(result.Statements[2], "ddl.alter.rename_column.exists.require"); ok {
				t.Fatalf("%s RENAME COLUMN reported false missing-source blocker: %+v", order, f)
			}
			if f, ok := findMultiFileFinding(result.Statements[2], "ddl.alter.rename_column.target.exists.forbid"); ok {
				t.Fatalf("%s RENAME COLUMN reported false occupied-target blocker: %+v", order, f)
			}
			if f, ok := findMultiFileFinding(result.Statements[3], "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("%s valid CREATE INDEX on mail reported false blocker: %+v", order, f)
			}
			if f, ok := findMultiFileFinding(result.Statements[5], "ddl.table.primary_key.bigint.require"); ok {
				t.Fatalf("%s ADD PRIMARY KEY (id) reported false BIGINT PK blocker: %+v", order, f)
			}

			// File 002 invalid index on missing_col: caught only in ordered mode.
			idxFinding, hasIdxBlocker := findMultiFileFinding(result.Statements[4], "ddl.create_index.columns.exists.require")
			if hasIdxBlocker != (order == "ordered") {
				t.Fatalf("%s missing_col CREATE INDEX blocker = %v, want %v (findings=%+v)", order, hasIdxBlocker, order == "ordered", result.Statements[4].Findings)
			}
			if order == "ordered" {
				wantLoc := rule.Location{File: second, Line: 4, Column: 3}
				if idxFinding.Level != rule.LevelBlocker || idxFinding.StatementIndex != 4 ||
					idxFinding.Metadata["table"] != "orders" || idxFinding.Metadata["column"] != "missing_col" ||
					idxFinding.Metadata["exists"] != false || idxFinding.Location == nil || *idxFinding.Location != wantLoc {
					t.Fatalf("ordered missing_col finding location/level/metadata mismatch: %+v, want %+v", idxFinding, wantLoc)
				}
			}

			// File 003 pre-DROP UPDATE stays shape-estimated without false missing-table blocker.
			if f, ok := findMultiFileFinding(result.Statements[6], "dml.table.exists.require"); ok {
				t.Fatalf("%s pre-DROP UPDATE reported false missing-table blocker: %+v", order, f)
			}
			if result.Statements[6].Impact == nil || result.Statements[6].Impact.Source != spec.ImpactSourceShape {
				t.Fatalf("%s pre-DROP UPDATE expected shape impact, got %+v", order, result.Statements[6].Impact)
			}

			// File 003 post-DROP INSERT: caught in BOTH modes (in-file DROP -> INSERT).
			dmlFinding, hasDMLBlocker := findMultiFileFinding(result.Statements[8], "dml.table.exists.require")
			wantDMLLoc := rule.Location{File: third, Line: 3, Column: 3}
			if !hasDMLBlocker || dmlFinding.Level != rule.LevelBlocker || dmlFinding.StatementIndex != 8 ||
				dmlFinding.Metadata["table"] != "orders" || dmlFinding.Metadata["exists"] != false ||
				dmlFinding.Location == nil || *dmlFinding.Location != wantDMLLoc {
				t.Fatalf("%s post-DROP INSERT missing dml.table.exists.require at %+v: %+v", order, wantDMLLoc, result.Statements[8].Findings)
			}
		})
	}

	t.Run("online_ordered_absent_prebatch", func(t *testing.T) {
		previous := newMetadataClient
		t.Cleanup(func() { newMetadataClient = previous })
		client := &pgProspectiveCLIMetadataClient{
			fakeMetadataClient: &fakeMetadataClient{
				version:       "PostgreSQL 17.7",
				detectDialect: spec.DialectPostgreSQL,
			},
			snapshots: map[string]*spec.TableSnapshot{
				"public.orders": {
					Schema: "public",
					Exists: false,
					Table:  &spec.Table{Schema: "public", Name: "orders"},
				},
			},
		}
		newMetadataClient = func(auditConnectionOptions) (metadataClient, error) { return client, nil }

		rawJSON := runMultiFileAudit(t, exitAudit,
			"--dir", dir,
			"--dialect", "postgresql",
			"--order", "ordered",
			"--host", "localhost",
			"--database", "app",
			"--schema", "public",
			"--format", "json",
		)
		assertNoPGProspectiveInternalMarkers(t, rawJSON)
		result := decodeAuditOutput[multiFileJSON](t, rawJSON)
		assertNoUnknownTableStateGaps(t, result)

		if result.Context.Mode != "metadata-aware" || result.Context.Schema != "public" || !client.closed {
			t.Fatalf("unexpected metadata context or close state: ctx=%+v closed=%v", result.Context, client.closed)
		}
		if !slices.ContainsFunc(client.tableSnapshotCalls, func(call struct {
			Schema string
			Table  string
		}) bool {
			return call.Schema == "public" && call.Table == "orders"
		}) {
			t.Fatalf("expected public.orders snapshot lookup, got %+v", client.tableSnapshotCalls)
		}
		if client.planCalls != 0 {
			t.Fatalf("expected zero planner calls on prospective UPDATE/post-DROP statements, got %d", client.planCalls)
		}
		if result.Statements[6].Impact == nil || result.Statements[6].Impact.Source != spec.ImpactSourceShape {
			t.Fatalf("online prospective UPDATE expected impact.source=shape, got %+v", result.Statements[6].Impact)
		}
		if f, ok := findMultiFileFinding(result.Statements[6], "dml.table.exists.require"); ok {
			t.Fatalf("online prospective UPDATE reported false dml.table.exists.require blocker: %+v", f)
		}
		for _, idx := range []int{1, 2, 5} {
			for _, gap := range result.Statements[idx].EvidenceGaps {
				if gap.ReasonCode == "unproven_column_identity" || gap.ReasonCode == "unproven_column_target" {
					t.Fatalf("online ordered resolved ALTER statement %d emitted %s gap: %+v", idx, gap.ReasonCode, gap)
				}
			}
		}
		for idx := 1; idx <= 5; idx++ {
			if f, ok := findMultiFileFinding(result.Statements[idx], "ddl.table.exists.alter.require"); ok {
				t.Fatalf("online ordered statement %d reported false table_does_not_exist blocker: %+v", idx, f)
			}
		}
		if f, ok := findMultiFileFinding(result.Statements[3], "ddl.create_index.columns.exists.require"); ok {
			t.Fatalf("online ordered valid index on mail reported false blocker: %+v", f)
		}
		if f, ok := findMultiFileFinding(result.Statements[5], "ddl.table.primary_key.bigint.require"); ok {
			t.Fatalf("online ordered ADD PRIMARY KEY (id) reported false BIGINT PK blocker: %+v", f)
		}
		idxFinding, hasIdxBlocker := findMultiFileFinding(result.Statements[4], "ddl.create_index.columns.exists.require")
		wantIdxLoc := rule.Location{File: second, Line: 4, Column: 3}
		if !hasIdxBlocker || idxFinding.Level != rule.LevelBlocker || idxFinding.StatementIndex != 4 ||
			idxFinding.Metadata["table"] != "orders" || idxFinding.Metadata["column"] != "missing_col" ||
			idxFinding.Metadata["exists"] != false || idxFinding.Metadata["reason"] == "table_not_found" ||
			idxFinding.Location == nil || *idxFinding.Location != wantIdxLoc {
			t.Fatalf("online ordered missing_col finding mismatch: %+v", idxFinding)
		}
		dmlFinding, hasDMLBlocker := findMultiFileFinding(result.Statements[8], "dml.table.exists.require")
		wantDMLLoc := rule.Location{File: third, Line: 3, Column: 3}
		if !hasDMLBlocker || dmlFinding.Level != rule.LevelBlocker || dmlFinding.StatementIndex != 8 ||
			dmlFinding.Metadata["table"] != "orders" || dmlFinding.Metadata["exists"] != false ||
			dmlFinding.Location == nil || *dmlFinding.Location != wantDMLLoc {
			t.Fatalf("online ordered post-DROP INSERT finding mismatch: %+v", dmlFinding)
		}
	})

	t.Run("positive_evidence_gaps_control", func(t *testing.T) {
		gapDir := t.TempDir()
		writeAuditSource(t, gapDir, "001_guarded.sql", "ALTER TABLE IF EXISTS public.orders ADD COLUMN x INT;")
		rawJSON := runMultiFileAudit(t, exitOK, "--dir", gapDir, "--dialect", "postgresql", "--order", "ordered", "--format", "json")
		assertNoPGProspectiveInternalMarkers(t, rawJSON)
		result := decodeAuditOutput[multiFileJSON](t, rawJSON)
		assertNoUnknownTableStateGaps(t, result)
		if len(result.Statements) != 1 {
			t.Fatalf("statements = %d, want 1", len(result.Statements))
		}
		hasRelationGap := slices.ContainsFunc(result.Statements[0].EvidenceGaps, func(g rule.EvidenceGap) bool {
			return g.ReasonCode == "unproven_alter_table_relation"
		})
		hasColumnGap := slices.ContainsFunc(result.Statements[0].EvidenceGaps, func(g rule.EvidenceGap) bool {
			return g.ReasonCode == "unproven_column_identity"
		})
		if !hasRelationGap || !hasColumnGap {
			t.Fatalf("positive gap control expected unproven_alter_table_relation and unproven_column_identity, got %+v", result.Statements[0].EvidenceGaps)
		}
	})
}

func TestMultiFileAuditPostgreSQLProspectiveDuplicateCreateAndRename(t *testing.T) {
	t.Run("cross_file_duplicate_create_table", func(t *testing.T) {
		dir := t.TempDir()
		writeAuditSource(t, dir, "001_create.sql", "CREATE TABLE orders (id BIGINT PRIMARY KEY);")
		second := writeAuditSource(t, dir, "002_duplicate.sql", "\n  CREATE TABLE orders (id BIGINT PRIMARY KEY);")

		for _, order := range []string{"ordered", "independent"} {
			t.Run(order, func(t *testing.T) {
				wantExit := exitOK
				if order == "ordered" {
					wantExit = exitAudit
				}
				rawJSON := runMultiFileAudit(t, wantExit, "--dir", dir, "--dialect", "postgresql", "--order", order, "--format", "json")
				assertNoPGProspectiveInternalMarkers(t, rawJSON)
				result := decodeAuditOutput[multiFileJSON](t, rawJSON)
				assertNoUnknownTableStateGaps(t, result)

				if len(result.Statements) != 2 {
					t.Fatalf("statements = %d, want 2", len(result.Statements))
				}
				finding, found := findMultiFileFinding(result.Statements[1], "ddl.table.exists.create.forbid")
				if found != (order == "ordered") {
					t.Fatalf("%s duplicate CREATE TABLE finding = %v, want %v (findings=%+v)", order, found, order == "ordered", result.Statements[1].Findings)
				}
				if order == "ordered" {
					wantLoc := rule.Location{File: second, Line: 2, Column: 3}
					if finding.Level != rule.LevelBlocker || finding.StatementIndex != 1 || finding.Location == nil || *finding.Location != wantLoc {
						t.Fatalf("duplicate CREATE TABLE location/level mismatch: %+v, want %+v", finding, wantLoc)
					}
				}
			})
		}
	})

	t.Run("cross_file_rename_table_to_dml", func(t *testing.T) {
		dir := t.TempDir()
		writeAuditSource(t, dir, "001_create.sql", "CREATE TABLE orders_old (id BIGINT PRIMARY KEY);")
		writeAuditSource(t, dir, "002_rename.sql", "ALTER TABLE orders_old RENAME TO orders_new;")
		third := writeAuditSource(t, dir, "003_dml.sql", "INSERT INTO orders_new (id) VALUES (1);\n  INSERT INTO orders_old (id) VALUES (1);")

		for _, order := range []string{"ordered", "independent"} {
			t.Run(order, func(t *testing.T) {
				rawJSON := runMultiFileAudit(t, exitAudit, "--dir", dir, "--dialect", "postgresql", "--order", order, "--format", "json")
				assertNoPGProspectiveInternalMarkers(t, rawJSON)
				result := decodeAuditOutput[multiFileJSON](t, rawJSON)
				assertNoUnknownTableStateGaps(t, result)

				if len(result.Statements) != 4 {
					t.Fatalf("statements = %d, want 4", len(result.Statements))
				}
				if f, ok := findMultiFileFinding(result.Statements[2], "dml.table.exists.require"); ok {
					t.Fatalf("%s INSERT INTO orders_new reported false missing-table blocker: %+v", order, f)
				}
				oldFinding, hasOldBlocker := findMultiFileFinding(result.Statements[3], "dml.table.exists.require")
				if hasOldBlocker != (order == "ordered") {
					t.Fatalf("%s INSERT INTO orders_old blocker = %v, want %v (findings=%+v)", order, hasOldBlocker, order == "ordered", result.Statements[3].Findings)
				}
				if order == "ordered" {
					wantLoc := rule.Location{File: third, Line: 2, Column: 3}
					if oldFinding.Level != rule.LevelBlocker || oldFinding.StatementIndex != 3 || oldFinding.Location == nil || *oldFinding.Location != wantLoc {
						t.Fatalf("ordered post-rename INSERT location/level mismatch: %+v, want %+v", oldFinding, wantLoc)
					}
				}
			})
		}
	})
}
