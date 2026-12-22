package auditmeta

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type recordingSchemaClient struct {
	dialect       spec.Dialect
	lookedUpNames []string
	schemasByName map[string][]string
}

func (c *recordingSchemaClient) LoadInstanceFacts(context.Context, spec.Dialect, string) (*spec.InstanceFacts, error) {
	return &spec.InstanceFacts{}, nil
}

func (c *recordingSchemaClient) LoadTableSnapshot(context.Context, spec.Dialect, string, string) (*spec.TableSnapshot, error) {
	return nil, nil
}

func (c *recordingSchemaClient) DetectDialect(context.Context) (spec.Dialect, error) {
	return c.dialect, nil
}

func (c *recordingSchemaClient) FindSchemasForTable(_ context.Context, table string) ([]string, error) {
	c.lookedUpNames = append(c.lookedUpNames, table)
	return c.schemasByName[table], nil
}

func (c *recordingSchemaClient) Close() error { return nil }

func TestPrepareForwardsAndValidatesMigrationFormat(t *testing.T) {
	t.Parallel()

	t.Run("invalid MigrationFormat fails closed before opening client", func(t *testing.T) {
		t.Parallel()
		openCalls := 0
		_, err := Prepare(context.Background(), Request{
			SQL:             "SELECT 1;",
			MigrationFormat: appaudit.MigrationFormat("flyway"),
			OpenClient: func(ConnectionConfig) (Client, error) {
				openCalls++
				return &recordingSchemaClient{dialect: spec.DialectMySQL}, nil
			},
		})
		if !errors.Is(err, appaudit.ErrInvalidMigrationFormat) {
			t.Fatalf("Prepare err = %v, want ErrInvalidMigrationFormat", err)
		}
		if openCalls != 0 {
			t.Fatalf("openCalls = %d, want 0", openCalls)
		}
	})

	gooseSQL := "-- +goose Up\n" +
		"ALTER TABLE orders ADD COLUMN status VARCHAR(16) NOT NULL DEFAULT 'new';\n" +
		"-- +goose Down\n" +
		"DROP TABLE rollback_only_table;\n"

	t.Run("auto and goose formats ignore Down tables during schema inference", func(t *testing.T) {
		t.Parallel()
		for _, format := range []appaudit.MigrationFormat{"", appaudit.MigrationFormatAuto, appaudit.MigrationFormatGoose} {
			client := &recordingSchemaClient{
				dialect: spec.DialectMySQL,
				schemasByName: map[string][]string{
					"orders":              {"app_db"},
					"rollback_only_table": {"other_db"},
				},
			}
			prepared, err := Prepare(context.Background(), Request{
				SQL:             gooseSQL,
				MigrationFormat: format,
				OpenClient: func(ConnectionConfig) (Client, error) {
					return client, nil
				},
			})
			if err != nil {
				t.Fatalf("Prepare(format=%q): %v", format, err)
			}
			if prepared.Schema != "app_db" {
				t.Fatalf("Schema = %q, want app_db", prepared.Schema)
			}
			if !slices.Equal(client.lookedUpNames, []string{"orders"}) {
				t.Fatalf("lookedUpNames = %v, want [orders]", client.lookedUpNames)
			}
		}
	})

	t.Run("MigrationFormatNone inspects Down tables without masking directives", func(t *testing.T) {
		t.Parallel()
		client := &recordingSchemaClient{
			dialect: spec.DialectMySQL,
			schemasByName: map[string][]string{
				"orders":              {"app_db"},
				"rollback_only_table": {"app_db"},
			},
		}
		prepared, err := Prepare(context.Background(), Request{
			SQL:             gooseSQL,
			MigrationFormat: appaudit.MigrationFormatNone,
			OpenClient: func(ConnectionConfig) (Client, error) {
				return client, nil
			},
		})
		if err != nil {
			t.Fatalf("Prepare(none): %v", err)
		}
		if prepared.Schema != "app_db" {
			t.Fatalf("Schema = %q, want app_db", prepared.Schema)
		}
		if !slices.Equal(client.lookedUpNames, []string{"orders", "rollback_only_table"}) {
			t.Fatalf("lookedUpNames = %v, want [orders rollback_only_table]", client.lookedUpNames)
		}
	})

	t.Run("malformed directive during multi-file schema inference fails closed without leaking SQL", func(t *testing.T) {
		t.Parallel()
		const secret = "AUDITMETA_DIRECTIVE_SECRET_412"
		client := &recordingSchemaClient{dialect: spec.DialectMySQL}
		_, err := Prepare(context.Background(), Request{
			SchemaFiles: []appaudit.SourceFile{
				{Path: "001_bad.sql", SQL: "-- +goose Up\nSELECT 1;\n-- +goose Dwon " + secret + "\nDROP TABLE t;\n"},
			},
			OpenClient: func(ConnectionConfig) (Client, error) {
				return client, nil
			},
		})
		if !errors.Is(err, appaudit.ErrMalformedMigrationDirective) {
			t.Fatalf("Prepare err = %v, want ErrMalformedMigrationDirective", err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked directive payload: %v", err)
		}
	})
}
