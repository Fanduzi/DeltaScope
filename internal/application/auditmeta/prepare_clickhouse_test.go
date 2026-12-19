// Package auditmeta verifies ClickHouse metadata preparation, schema inference, and target normalization.
package auditmeta

import (
	"context"
	"errors"
	"testing"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func TestPrepareClickHouseExplicitDialectAndCatalogBinding(t *testing.T) {
	t.Parallel()

	client := &fakeClient{detectDialect: spec.DialectClickHouse}
	var gotCfg ConnectionConfig
	prepared, err := Prepare(context.Background(), Request{
		SQL: "ALTER TABLE events ADD COLUMN payload String",
		Connection: ConnectionConfig{
			Host:     "127.0.0.1",
			Port:     9000,
			User:     "deltascope",
			Database: "analytics",
			Dialect:  spec.DialectClickHouse,
		},
		RequestedDialect: spec.DialectClickHouse,
		ExplicitDialect:  true,
		OpenClient: func(config ConnectionConfig) (Client, error) {
			gotCfg = config
			return client, nil
		},
	})
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	t.Cleanup(func() { _ = prepared.Client.Close() })

	if gotCfg.Dialect != spec.DialectClickHouse || gotCfg.Database != "analytics" {
		t.Fatalf("unexpected open config: %+v", gotCfg)
	}
	if prepared.Dialect != spec.DialectClickHouse || prepared.Schema != "analytics" || prepared.SchemaSource != "database" {
		t.Fatalf("unexpected prepared audit: %+v", prepared)
	}
}

type caseSensitiveFakeClient struct {
	*fakeClient
	exactSchemas map[string][]string
	seenTables   []string
}

func (c *caseSensitiveFakeClient) FindSchemasForTable(_ context.Context, table string) ([]string, error) {
	c.seenTables = append(c.seenTables, table)
	return c.exactSchemas[table], nil
}

func TestPrepareClickHouseInfersCaseSensitiveSchema(t *testing.T) {
	t.Parallel()

	client := &caseSensitiveFakeClient{
		fakeClient: &fakeClient{detectDialect: spec.DialectClickHouse},
		exactSchemas: map[string][]string{
			"Events": {"analytics"},
		},
	}
	prepared, err := Prepare(context.Background(), Request{
		SQL: "OPTIMIZE TABLE Events FINAL",
		Connection: ConnectionConfig{
			Host:    "127.0.0.1",
			Port:    9000,
			User:    "deltascope",
			Dialect: spec.DialectClickHouse,
		},
		RequestedDialect: spec.DialectClickHouse,
		ExplicitDialect:  true,
		OpenClient: func(ConnectionConfig) (Client, error) {
			return client, nil
		},
	})
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	t.Cleanup(func() { _ = prepared.Client.Close() })

	if prepared.Schema != "analytics" || prepared.SchemaSource != "inferred" {
		t.Fatalf("expected inferred analytics schema, got schema=%q source=%q", prepared.Schema, prepared.SchemaSource)
	}
	if len(client.seenTables) != 1 || client.seenTables[0] != "Events" {
		t.Fatalf("expected exact case-sensitive table lookup \"Events\", got %#v", client.seenTables)
	}
}

func TestPrepareClickHouseDatabaseSchemaConflictRejected(t *testing.T) {
	t.Parallel()

	_, err := Prepare(context.Background(), Request{
		SQL: "ALTER TABLE events ADD COLUMN payload String",
		Connection: ConnectionConfig{
			Host:     "127.0.0.1",
			Port:     9000,
			User:     "deltascope",
			Database: "analytics",
			Dialect:  spec.DialectClickHouse,
		},
		RequestedDialect: spec.DialectClickHouse,
		ExplicitDialect:  true,
		ExplicitSchema:   "other_db",
		OpenClient: func(ConnectionConfig) (Client, error) {
			t.Fatal("openClient should not be called on catalog conflict")
			return nil, nil
		},
	})
	var typedErr *Error
	if !errors.As(err, &typedErr) || typedErr.Kind != ErrorMySQLDatabaseSchemaConflict {
		t.Fatalf("expected catalog conflict error, got %v", err)
	}
}

func TestPrepareWithoutDialectNeverOpensClickHouse(t *testing.T) {
	t.Parallel()

	calls := 0
	_, err := Prepare(context.Background(), Request{
		SQL:        "ALTER TABLE events ADD COLUMN payload String",
		Connection: ConnectionConfig{Host: "127.0.0.1", Port: 9000, User: "deltascope"},
		OpenClient: func(config ConnectionConfig) (Client, error) {
			calls++
			if config.Dialect == spec.DialectClickHouse {
				t.Fatal("ClickHouse requires explicit dialect selection")
			}
			return nil, errors.New("protocol mismatch")
		},
	})
	if err == nil || calls != 2 {
		t.Fatalf("expected failed MySQL and PostgreSQL attempts, got calls=%d err=%v", calls, err)
	}
}

func TestClickHouseSelectCTEHasNoMutationTarget(t *testing.T) {
	t.Parallel()

	client := &caseSensitiveFakeClient{fakeClient: &fakeClient{}}
	schema, source, err := resolveSchema(context.Background(), client,
		"WITH src AS (SELECT id FROM analytics.events) SELECT id FROM src", spec.DialectClickHouse, "", "", "", nil)
	if err != nil || schema != "" || source != "none" || len(client.seenTables) != 0 {
		t.Fatalf("schema=%q source=%q lookups=%v err=%v", schema, source, client.seenTables, err)
	}
}

func TestPrepareClickHouseDropIfExistsDoesNotRequireSchemaInference(t *testing.T) {
	t.Parallel()

	client := &fakeClient{
		detectDialect:  spec.DialectClickHouse,
		schemasByTable: map[string][]string{},
	}
	prepared, err := Prepare(context.Background(), Request{
		SQL: "DROP TABLE IF EXISTS ephemeral_events",
		Connection: ConnectionConfig{
			Host:    "127.0.0.1",
			Port:    9000,
			User:    "deltascope",
			Dialect: spec.DialectClickHouse,
		},
		RequestedDialect: spec.DialectClickHouse,
		ExplicitDialect:  true,
		OpenClient: func(ConnectionConfig) (Client, error) {
			return client, nil
		},
	})
	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	t.Cleanup(func() { _ = prepared.Client.Close() })

	if prepared.Schema != "" || prepared.SchemaSource != "none" {
		t.Fatalf("expected empty schema with none source for DROP IF EXISTS, got schema=%q source=%q", prepared.Schema, prepared.SchemaSource)
	}
}

func TestClickHouseRenameInfersOnlySourceTables(t *testing.T) {
	targets, err := collectTargetTables(context.Background(), "RENAME TABLE a TO b, c TO d", spec.DialectClickHouse)
	if err != nil || len(targets) != 2 || targets[0].Name != "a" || targets[1].Name != "c" || !targets[0].RequiresExisting || !targets[1].RequiresExisting {
		t.Fatalf("targets=%+v err=%v", targets, err)
	}
}
