//go:build postgresql

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
)

type pgProspectiveHTTPClient struct {
	*metadataAuditTestClient
	snapshots     map[string]*spec.TableSnapshot
	snapshotCalls []string
	planCalls     int
}

func (c *pgProspectiveHTTPClient) LoadTableSnapshot(_ context.Context, _ spec.Dialect, schema, table string) (*spec.TableSnapshot, error) {
	c.tableCalls = append(c.tableCalls, table)
	c.snapshotCalls = append(c.snapshotCalls, schema+"."+table)
	if snap, ok := c.snapshots[schema+"."+table]; ok {
		return snap, nil
	}
	return &spec.TableSnapshot{
		Schema: schema,
		Exists: false,
		Table:  &spec.Table{Schema: schema, Name: table},
	}, nil
}

func (c *pgProspectiveHTTPClient) LoadPlanEstimate(context.Context, spec.Statement) (*spec.ImpactEstimate, error) {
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

func newPGProspectiveHTTPRegistry(t *testing.T, connID string) *runtimeconfig.Registry {
	t.Helper()
	t.Setenv("TEST_PG_PROSPECTIVE_DB_PASSWORD", "secret")

	cfg := runtimeconfig.Config{
		HTTP: runtimeconfig.HTTPConfig{
			Auth: runtimeconfig.AuthConfig{Enabled: false},
		},
		Metadata: runtimeconfig.MetadataConfig{
			Connections: []runtimeconfig.ConnectionConfig{
				{
					ID:          connID,
					Dialect:     "postgresql",
					Host:        "127.0.0.1",
					Port:        5432,
					User:        "auditor",
					PasswordEnv: "TEST_PG_PROSPECTIVE_DB_PASSWORD",
					Database:    "app",
					Schema:      "public",
					Purposes:    []string{"audit"},
				},
			},
		},
	}
	reg, err := runtimeconfig.ValidateAndBuildRegistry(cfg)
	if err != nil {
		t.Fatalf("build postgresql test registry: %v", err)
	}
	return reg
}

type pgProspectiveHTTPFinding struct {
	RuleID         string         `json:"rule_id"`
	Level          string         `json:"level"`
	StatementIndex int            `json:"statement_index"`
	Metadata       map[string]any `json:"metadata"`
}

type pgProspectiveHTTPResponse struct {
	Verdict string `json:"verdict"`
	Context *struct {
		Mode           string `json:"mode"`
		Dialect        string `json:"dialect"`
		Schema         string `json:"schema"`
		MetadataSource string `json:"metadata_source"`
	} `json:"context"`
	Statements []struct {
		Findings     []pgProspectiveHTTPFinding `json:"findings"`
		EvidenceGaps []struct {
			ReasonCode    string   `json:"reason_code"`
			RequiredFacts []string `json:"required_facts"`
		} `json:"evidence_gaps"`
		Impact *struct {
			Source string `json:"source"`
		} `json:"impact"`
	} `json:"statements"`
}

func findHTTPStatementFinding(body pgProspectiveHTTPResponse, idx int, ruleID string) (pgProspectiveHTTPFinding, bool) {
	for _, f := range body.Statements[idx].Findings {
		if f.RuleID == ruleID {
			return f, true
		}
	}
	return pgProspectiveHTTPFinding{}, false
}

func assertNoPGProspectiveHTTPJSONLeak(t *testing.T, rawJSON string) {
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
			t.Fatalf("HTTP JSON leaked internal marker %q:\n%s", token, rawJSON)
		}
	}
	var decoded any
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil {
		t.Fatalf("decode HTTP JSON: %v", err)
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
					t.Fatalf("HTTP JSON contains internal key %q:\n%s", k, rawJSON)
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

func postPGProspectiveHTTP(t *testing.T, h http.Handler, payload map[string]string) (pgProspectiveHTTPResponse, string) {
	t.Helper()
	rawReq, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/audit", bytes.NewReader(rawReq))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	rawResp := rec.Body.String()
	assertNoPGProspectiveHTTPJSONLeak(t, rawResp)

	var body pgProspectiveHTTPResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v\n%s", err, rawResp)
	}
	return body, rawResp
}

func TestHandlerPGProspectiveLifecycleAndColumns(t *testing.T) {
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

	for _, mode := range []string{"offline", "online_registry_metadata_aware"} {
		t.Run(mode, func(t *testing.T) {
			var (
				opts   []HandlerOption
				client *pgProspectiveHTTPClient
			)
			payload := map[string]string{
				"sql":     batchSQL,
				"dialect": "postgresql",
			}
			if mode == "online_registry_metadata_aware" {
				reg := newPGProspectiveHTTPRegistry(t, "pg-prospective")
				client = &pgProspectiveHTTPClient{
					metadataAuditTestClient: &metadataAuditTestClient{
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
				previous := prepareHTTPMetadataAudit
				t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
				prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
					if request.Connection.Dialect != spec.DialectPostgreSQL {
						t.Fatalf("unexpected dialect in prepareHTTPMetadataAudit: %#v", request.Connection.Dialect)
					}
					if request.ExplicitSchema != "public" {
						t.Fatalf("unexpected schema in prepareHTTPMetadataAudit: %q", request.ExplicitSchema)
					}
					return &auditmeta.PreparedAudit{
						Client:        client,
						Dialect:       spec.DialectPostgreSQL,
						Schema:        request.ExplicitSchema,
						DialectSource: "registry",
						SchemaSource:  request.ExplicitSchemaSource,
					}, nil
				}
				payload["connection_id"] = "pg-prospective"
				payload["schema"] = "public"
				opts = append(opts, WithRegistry(reg))
			}

			h, err := NewHandler("", "test", opts...)
			if err != nil {
				t.Fatal(err)
			}
			body, rawResp := postPGProspectiveHTTP(t, h, payload)

			if mode == "online_registry_metadata_aware" {
				if body.Context == nil || body.Context.Mode != "metadata-aware" || body.Context.Schema != "public" || body.Context.MetadataSource != "registry" {
					t.Fatalf("expected metadata-aware registry context on schema public, got %+v", body.Context)
				}
				if !client.closed {
					t.Fatal("expected metadata client to be closed")
				}
				if !slices.Contains(client.snapshotCalls, "public.orders") {
					t.Fatalf("expected public.orders snapshot lookup, got %v", client.snapshotCalls)
				}
				if client.planCalls != 0 {
					t.Fatalf("expected zero planner calls, got %d", client.planCalls)
				}
			} else if body.Context == nil || body.Context.Mode != "offline" {
				t.Fatalf("expected offline context, got %+v", body.Context)
			}

			if len(body.Statements) != 12 {
				t.Fatalf("statements = %d, want 12; body=%s", len(body.Statements), rawResp)
			}
			for i, stmt := range body.Statements {
				for _, gap := range stmt.EvidenceGaps {
					if gap.ReasonCode == "unknown_table_state" {
						t.Fatalf("statement %d emitted unknown_table_state gap on PostgreSQL: %+v", i, gap)
					}
				}
			}
			for _, idx := range []int{1, 2, 3, 8} {
				for _, gap := range body.Statements[idx].EvidenceGaps {
					if gap.ReasonCode == "unproven_column_identity" || gap.ReasonCode == "unproven_column_target" {
						t.Fatalf("prospectively resolved ALTER statement %d emitted %s gap: %+v", idx, gap.ReasonCode, gap)
					}
				}
			}

			if f, ok := findHTTPStatementFinding(body, 0, "ddl.table.exists.create.forbid"); ok {
				t.Fatalf("CREATE TABLE orders reported false create.forbid: %+v", f)
			}
			for _, idx := range []int{1, 2, 3, 8} {
				if f, ok := findHTTPStatementFinding(body, idx, "ddl.table.exists.alter.require"); ok {
					t.Fatalf("statement %d reported false table_does_not_exist blocker: %+v", idx, f)
				}
			}
			if f, ok := findHTTPStatementFinding(body, 1, "ddl.alter.add_column.exists.forbid"); ok {
				t.Fatalf("ADD COLUMN note reported false duplicate blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 2, "ddl.alter.rename_column.exists.require"); ok {
				t.Fatalf("RENAME COLUMN reported false missing-source blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 2, "ddl.alter.rename_column.target.exists.forbid"); ok {
				t.Fatalf("RENAME COLUMN reported false occupied-target blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 3, "ddl.alter.drop_column.exists.require"); ok {
				t.Fatalf("DROP COLUMN note reported false missing-column blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 4, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid CREATE INDEX on mail reported false blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 5, "ddl.create_index.columns.exists.require"); ok {
				t.Fatalf("valid case-exact CREATE INDEX on \"Code\" reported false blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 6, "ddl.create_index.columns.exists.require"); !ok ||
				f.Level != "blocker" || f.StatementIndex != 6 || f.Metadata["column"] != "code" || f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("case-mismatched CREATE INDEX on code mismatch: %+v (all=%+v)", f, body.Statements[6].Findings)
			}
			if f, ok := findHTTPStatementFinding(body, 7, "ddl.create_index.columns.exists.require"); !ok ||
				f.Level != "blocker" || f.StatementIndex != 7 || f.Metadata["column"] != "missing_col" || f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("missing_col CREATE INDEX mismatch: %+v (all=%+v)", f, body.Statements[7].Findings)
			}
			if f, ok := findHTTPStatementFinding(body, 8, "ddl.table.primary_key.bigint.require"); ok {
				t.Fatalf("ADD PRIMARY KEY (id) reported false BIGINT PK blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 9, "dml.table.exists.require"); ok {
				t.Fatalf("pre-DROP INSERT reported false missing-table blocker: %+v", f)
			}
			if f, ok := findHTTPStatementFinding(body, 11, "dml.table.exists.require"); !ok ||
				f.Level != "blocker" || f.StatementIndex != 11 || f.Metadata["table"] != "orders" || f.Metadata["exists"] != false {
				t.Fatalf("post-DROP INSERT dml.table.exists.require mismatch: %+v (all=%+v)", f, body.Statements[11].Findings)
			}
		})
	}

	t.Run("online_drop_then_recreate_preexisting", func(t *testing.T) {
		reg := newPGProspectiveHTTPRegistry(t, "pg-recreate")
		var activeClient *pgProspectiveHTTPClient
		newSeededClient := func() *pgProspectiveHTTPClient {
			return &pgProspectiveHTTPClient{
				metadataAuditTestClient: &metadataAuditTestClient{
					version:       "PostgreSQL 17.7",
					detectDialect: spec.DialectPostgreSQL,
				},
				snapshots: map[string]*spec.TableSnapshot{
					"public.legacy_orders": {
						Schema: "public",
						Exists: true,
						Table:  &spec.Table{Schema: "public", Name: "legacy_orders"},
					},
				},
			}
		}

		previous := prepareHTTPMetadataAudit
		t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
		prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			activeClient = newSeededClient()
			return &auditmeta.PreparedAudit{
				Client:        activeClient,
				Dialect:       spec.DialectPostgreSQL,
				Schema:        request.ExplicitSchema,
				DialectSource: "registry",
				SchemaSource:  request.ExplicitSchemaSource,
			}, nil
		}

		h, err := NewHandler("", "test", WithRegistry(reg))
		if err != nil {
			t.Fatal(err)
		}

		// Positive pre-batch control: standalone CREATE TABLE against the seeded
		// existing table must fire ddl.table.exists.create.forbid before testing DROP -> CREATE.
		ctrlBody, _ := postPGProspectiveHTTP(t, h, map[string]string{
			"sql":           "CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			"dialect":       "postgresql",
			"schema":        "public",
			"connection_id": "pg-recreate",
		})
		if ctrlBody.Context == nil || ctrlBody.Context.Mode != "metadata-aware" || ctrlBody.Context.Schema != "public" {
			t.Fatalf("control expected metadata-aware context on public, got %+v", ctrlBody.Context)
		}
		if activeClient == nil || !activeClient.closed || !slices.Contains(activeClient.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("control expected closed client with public.legacy_orders lookup, got %+v", activeClient)
		}
		if len(ctrlBody.Statements) != 1 {
			t.Fatalf("control statements = %d, want 1", len(ctrlBody.Statements))
		}
		if f, ok := findHTTPStatementFinding(ctrlBody, 0, "ddl.table.exists.create.forbid"); !ok || f.Level != "blocker" || f.StatementIndex != 0 {
			t.Fatalf("standalone CREATE TABLE control missing ddl.table.exists.create.forbid blocker: %+v", ctrlBody.Statements[0].Findings)
		}

		// Recreate batch: DROP -> CREATE suppresses ddl.table.exists.create.forbid.
		activeClient = nil
		body, _ := postPGProspectiveHTTP(t, h, map[string]string{
			"sql":           "DROP TABLE legacy_orders; CREATE TABLE legacy_orders (id BIGINT PRIMARY KEY);",
			"dialect":       "postgresql",
			"schema":        "public",
			"connection_id": "pg-recreate",
		})
		if body.Context == nil || body.Context.Mode != "metadata-aware" || body.Context.Schema != "public" {
			t.Fatalf("recreate expected metadata-aware context on public, got %+v", body.Context)
		}
		if activeClient == nil || !activeClient.closed || !slices.Contains(activeClient.snapshotCalls, "public.legacy_orders") {
			t.Fatalf("recreate expected closed client with public.legacy_orders lookup, got %+v", activeClient)
		}
		if len(body.Statements) != 2 {
			t.Fatalf("statements = %d, want 2", len(body.Statements))
		}
		if f, ok := findHTTPStatementFinding(body, 1, "ddl.table.exists.create.forbid"); ok {
			t.Fatalf("DROP -> CREATE reported false create.forbid: %+v", f)
		}
	})

	t.Run("bounded_positive_gap_control", func(t *testing.T) {
		reg := newPGProspectiveHTTPRegistry(t, "pg-gap-ctrl")
		client := &pgProspectiveHTTPClient{
			metadataAuditTestClient: &metadataAuditTestClient{
				version:       "PostgreSQL 17.7",
				detectDialect: spec.DialectPostgreSQL,
			},
			snapshots: map[string]*spec.TableSnapshot{
				"public.t": {
					Schema: "public",
					Exists: false,
					Table:  &spec.Table{Schema: "public", Name: "t"},
				},
			},
		}
		previous := prepareHTTPMetadataAudit
		t.Cleanup(func() { prepareHTTPMetadataAudit = previous })
		prepareHTTPMetadataAudit = func(_ context.Context, request auditmeta.Request) (*auditmeta.PreparedAudit, error) {
			return &auditmeta.PreparedAudit{
				Client:        client,
				Dialect:       spec.DialectPostgreSQL,
				Schema:        request.ExplicitSchema,
				DialectSource: "registry",
				SchemaSource:  request.ExplicitSchemaSource,
			}, nil
		}

		h, err := NewHandler("", "test", WithRegistry(reg))
		if err != nil {
			t.Fatal(err)
		}
		body, rawResp := postPGProspectiveHTTP(t, h, map[string]string{
			"sql":           "CREATE TABLE public.t (id INT); ALTER TABLE IF EXISTS public.t ADD COLUMN x INT;",
			"dialect":       "postgresql",
			"schema":        "public",
			"connection_id": "pg-gap-ctrl",
		})
		if body.Context == nil || body.Context.Mode != "metadata-aware" || body.Context.Schema != "public" || !client.closed {
			t.Fatalf("expected closed metadata-aware context on public, got ctx=%+v closed=%v", body.Context, client.closed)
		}
		if len(body.Statements) != 2 {
			t.Fatalf("statements = %d, want 2; body=%s", len(body.Statements), rawResp)
		}
		hasRelGap, hasColGap := false, false
		for _, gap := range body.Statements[1].EvidenceGaps {
			if gap.ReasonCode == "unproven_alter_table_relation" {
				hasRelGap = true
			}
			if gap.ReasonCode == "unproven_column_identity" {
				hasColGap = true
			}
			if gap.ReasonCode == "unknown_table_state" {
				t.Fatalf("unexpected unknown_table_state gap on PostgreSQL: %+v", gap)
			}
		}
		if !hasRelGap || !hasColGap {
			t.Fatalf("ALTER TABLE IF EXISTS positive gap control must serialize unproven_alter_table_relation and unproven_column_identity gaps, got %+v\nraw=%s", body.Statements[1].EvidenceGaps, rawResp)
		}
	})
}
