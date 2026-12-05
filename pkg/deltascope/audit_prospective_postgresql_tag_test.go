//go:build postgresql

package deltascope

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type pgProspectiveSDKProvider struct {
	snapshots     map[string]*TableSnapshot
	snapshotCalls []string
}

func (*pgProspectiveSDKProvider) LoadInstanceFacts(context.Context, Dialect, string) (*InstanceFacts, error) {
	return &InstanceFacts{Version: "PostgreSQL 17.7"}, nil
}

func (p *pgProspectiveSDKProvider) LoadTableSnapshot(_ context.Context, _ Dialect, schema, table string) (*TableSnapshot, error) {
	p.snapshotCalls = append(p.snapshotCalls, schema+"."+table)
	if snap, ok := p.snapshots[schema+"."+table]; ok {
		return snap, nil
	}
	return &TableSnapshot{
		Schema: schema,
		Exists: false,
		Table:  &Table{Schema: schema, Name: table},
	}, nil
}

func findSDKStatementFinding(result Result, idx int, ruleID string) (Finding, bool) {
	for _, f := range result.Statements[idx].Findings {
		if f.RuleID == ruleID {
			return f, true
		}
	}
	return Finding{}, false
}

func assertNoPGProspectiveSDKJSONLeak(t *testing.T, result Result) string {
	t.Helper()
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal result: %v", err)
	}
	rawJSON := string(encoded)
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
			t.Fatalf("SDK Result JSON leaked internal marker %q:\n%s", token, rawJSON)
		}
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode SDK JSON: %v", err)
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
					t.Fatalf("SDK Result JSON contains internal key %q:\n%s", k, rawJSON)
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
	return rawJSON
}

func TestAuditPGProspectiveLifecycleAndColumns(t *testing.T) {
	t.Parallel()

	const batchSQL = `
CREATE TABLE orders (id BIGINT, "Email" TEXT, "Code" TEXT);
ALTER TABLE orders ADD COLUMN note TEXT;
ALTER TABLE orders RENAME COLUMN "Email" TO mail;
ALTER TABLE orders DROP COLUMN note;
CREATE INDEX idx_orders_mail ON orders (mail);
CREATE INDEX idx_orders_code_ok ON orders ("Code");
CREATE INDEX idx_orders_code_case ON orders (code);
CREATE INDEX idx_orders_missing ON orders (missing_col);
ALTER TABLE orders ADD CONSTRAINT orders_pkey PRIMARY KEY (id);
INSERT INTO orders (id, mail, "Code") VALUES (1, 'a@example.com', 'A1');
DROP TABLE orders;
INSERT INTO orders (id, mail, "Code") VALUES (2, 'b@example.com', 'A2');
`

	for _, mode := range []string{"offline", "online_mock_provider"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			req := Request{
				SQL:     batchSQL,
				Dialect: DialectPostgreSQL,
			}
			var provider *pgProspectiveSDKProvider
			if mode == "online_mock_provider" {
				req.Schema = "public"
				provider = &pgProspectiveSDKProvider{
					snapshots: map[string]*TableSnapshot{
						"public.orders": {
							Schema: "public",
							Exists: false,
							Table:  &Table{Schema: "public", Name: "orders"},
						},
					},
				}
				req.MetadataProvider = provider
			}

			result, err := Audit(context.Background(), req)
			if err != nil {
				t.Fatalf("audit: %v", err)
			}
			assertNoPGProspectiveSDKJSONLeak(t, result)
			if provider != nil && !slices.Contains(provider.snapshotCalls, "public.orders") {
				t.Fatalf("expected public.orders snapshot lookup, got %v", provider.snapshotCalls)
			}

			if len(result.Statements) != 12 {
				t.Fatalf("statements = %d, want 12", len(result.Statements))
			}
			for i, stmt := range result.Statements {
				for _, gap := range stmt.EvidenceGaps {
					if gap.ReasonCode == "unknown_table_state" {
						t.Fatalf("statement %d emitted unknown_table_state gap on PostgreSQL: %+v", i, gap)
					}
				}
			}
			for _, idx := range []int{1, 2, 3, 8} {
				for _, gap := range result.Statements[idx].EvidenceGaps {
					if gap.ReasonCode == "unproven_column_identity" || gap.ReasonCode == "unproven_column_target" {
						t.Fatalf("prospectively resolved ALTER statement %d emitted %s gap: %+v", idx, gap.ReasonCode, gap)
					}
				}
			}

			if f, ok := findSDKStatementFinding(result, 0, "ddl.table.exists.create.forbid"); ok {
				t.Fatalf("CREATE TABLE orders reported false create.forbid: %+v", f)
			}
			for _, idx := range []int{1, 2, 3, 8} {
				if f, ok := findSDKStatementFinding(result, idx, "ddl.table.exists.alter.require"); ok {
					t.Fatalf("statement %d reported false table_does_not_exist blocker: %+v", idx, f)
				}
			}
			if f, ok := findSDKStatementFinding(result, 1, "ddl.alter.add_column.exists.forbid"); ok {
				t.Fatalf("ADD COLUMN note reported false duplicate blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 2, "ddl.alter.rename_column.exists.require"); ok {
				t.Fatalf("RENAME COLUMN reported false missing-source blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 2, "ddl.alter.rename_column.target.exists.forbid"); ok {
				t.Fatalf("RENAME COLUMN reported false occupied-target blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 3, "ddl.alter.drop_column.exists.require"); ok {
				t.Fatalf("DROP COLUMN note reported false missing-column blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 4, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid CREATE INDEX on mail reported false blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 5, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid case-exact CREATE INDEX on \"Code\" reported false blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 6, "ddl.create_index.columns.exists.require"); !ok ||
				f.Level != LevelBlocker || f.StatementIndex != 6 ||
				f.Metadata["column"] != "code" || f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("case-mismatched CREATE INDEX on code mismatch: %+v (all=%+v)", f, result.Statements[6].Findings)
			}
			if f, ok := findSDKStatementFinding(result, 7, "ddl.create_index.columns.exists.require"); !ok ||
				f.Level != LevelBlocker || f.StatementIndex != 7 ||
				f.Metadata["column"] != "missing_col" || f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("missing_col CREATE INDEX mismatch: %+v (all=%+v)", f, result.Statements[7].Findings)
			}
			if f, ok := findSDKStatementFinding(result, 8, "ddl.table.primary_key.bigint.require"); ok {
				t.Fatalf("ADD PRIMARY KEY (id) reported false BIGINT PK blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 9, "dml.table.exists.require"); ok {
				t.Fatalf("pre-DROP INSERT reported false missing-table blocker: %+v", f)
			}
			if f, ok := findSDKStatementFinding(result, 11, "dml.table.exists.require"); !ok ||
				f.Level != LevelBlocker || f.StatementIndex != 11 ||
				f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("post-DROP INSERT dml.table.exists.require mismatch: %+v (all=%+v)", f, result.Statements[11].Findings)
			}
		})
	}

	t.Run("online_drop_then_recreate_preexisting", func(t *testing.T) {
		t.Parallel()
		newSeededProvider := func() *pgProspectiveSDKProvider {
			return &pgProspectiveSDKProvider{
				snapshots: map[string]*TableSnapshot{
					"public.legacy_orders": {
						Schema: "public",
						Exists: true,
						Table:  &Table{Schema: "public", Name: "legacy_orders"},
					},
				},
			}
		}

		// Positive pre-batch control: standalone CREATE TABLE must fire
		// ddl.table.exists.create.forbid against the seeded existing table.
		ctrlProvider := newSeededProvider()
		ctrlResult, err := Audit(context.Background(), Request{
			SQL:              "CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			Dialect:          DialectPostgreSQL,
			Schema:           "public",
			MetadataProvider: ctrlProvider,
		})
		if err != nil {
			t.Fatalf("control audit: %v", err)
		}
		assertNoPGProspectiveSDKJSONLeak(t, ctrlResult)
		if !slices.Contains(ctrlProvider.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("control expected public.legacy_orders snapshot lookup, got %v", ctrlProvider.snapshotCalls)
		}
		if len(ctrlResult.Statements) != 1 {
			t.Fatalf("control statements = %d, want 1", len(ctrlResult.Statements))
		}
		if f, ok := findSDKStatementFinding(ctrlResult, 0, "ddl.table.exists.create.forbid"); !ok ||
			f.Level != LevelBlocker || f.StatementIndex != 0 {
			t.Fatalf("standalone CREATE TABLE control missing ddl.table.exists.create.forbid blocker: %+v", ctrlResult.Statements[0].Findings)
		}

		// Recreate batch: DROP -> CREATE suppresses ddl.table.exists.create.forbid.
		recreateProvider := newSeededProvider()
		result, err := Audit(context.Background(), Request{
			SQL:              "DROP TABLE legacy_orders; CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			Dialect:          DialectPostgreSQL,
			Schema:           "public",
			MetadataProvider: recreateProvider,
		})
		if err != nil {
			t.Fatalf("audit: %v", err)
		}
		assertNoPGProspectiveSDKJSONLeak(t, result)
		if !slices.Contains(recreateProvider.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("recreate expected public.legacy_orders snapshot lookup, got %v", recreateProvider.snapshotCalls)
		}
		if len(result.Statements) != 2 {
			t.Fatalf("statements = %d, want 2", len(result.Statements))
		}
		if f, ok := findSDKStatementFinding(result, 1, "ddl.table.exists.create.forbid"); ok {
			t.Fatalf("DROP -> CREATE reported false create.forbid: %+v", f)
		}
	})

	t.Run("bounded_positive_gap_control", func(t *testing.T) {
		t.Parallel()
		provider := &pgProspectiveSDKProvider{
			snapshots: map[string]*TableSnapshot{
				"public.t": {
					Schema: "public",
					Exists: false,
					Table:  &Table{Schema: "public", Name: "t"},
				},
			},
		}
		result, err := Audit(context.Background(), Request{
			SQL:              "CREATE TABLE public.t (id INT); ALTER TABLE IF EXISTS public.t ADD COLUMN x INT;",
			Dialect:          DialectPostgreSQL,
			Schema:           "public",
			MetadataProvider: provider,
		})
		if err != nil {
			t.Fatalf("gap control audit: %v", err)
		}
		rawJSON := assertNoPGProspectiveSDKJSONLeak(t, result)
		if len(result.Statements) != 2 {
			t.Fatalf("statements = %d, want 2", len(result.Statements))
		}
		hasRelGap, hasColGap := false, false
		for _, gap := range result.Statements[1].EvidenceGaps {
			switch gap.ReasonCode {
			case "unproven_alter_table_relation":
				hasRelGap = true
			case "unproven_column_identity":
				hasColGap = true
			case "unknown_table_state":
				t.Fatalf("unexpected unknown_table_state gap on PostgreSQL: %+v", gap)
			}
		}
		if !hasRelGap || !hasColGap {
			t.Fatalf("ALTER TABLE IF EXISTS positive gap control must emit unproven_alter_table_relation and unproven_column_identity gaps, got %+v", result.Statements[1].EvidenceGaps)
		}
		if !strings.Contains(rawJSON, `"evidence_gaps"`) || !strings.Contains(rawJSON, `"unproven_alter_table_relation"`) || !strings.Contains(rawJSON, `"unproven_column_identity"`) {
			t.Fatalf("SDK Result JSON did not serialize expected evidence_gaps:\n%s", rawJSON)
		}
	})
}
