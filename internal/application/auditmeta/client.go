// Package auditmeta prepares metadata-aware audit requests for multiple adapters.
package auditmeta

import (
	"context"
	"database/sql"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	mysqlmeta "github.com/Fanduzi/DeltaScope/internal/infrastructure/metadata/mysql"
)

type mysqlClient struct {
	db       *sql.DB
	provider *mysqlmeta.Provider
}

// OpenClient opens a shared metadata client for the requested dialect.
func OpenClient(config ConnectionConfig) (Client, error) {
	return openMySQLClient(config)
}

// NewMySQLClient wraps an already-open *sql.DB in the production
// metadata-client composition — the same mysqlClient{db, NewProvider(db)}
// pairing openMySQLClientContext builds. Adapters and tests that own
// their pool lifecycle use it to reach the real wrapper chain.
func NewMySQLClient(db *sql.DB) Client {
	return mysqlClient{db: db, provider: mysqlmeta.NewProvider(db)}
}

func (c mysqlClient) LoadInstanceFacts(ctx context.Context, dialect spec.Dialect, schema string) (*spec.InstanceFacts, error) {
	return c.provider.LoadInstanceFacts(ctx, dialect, schema)
}

func (c mysqlClient) LoadTableSnapshot(ctx context.Context, dialect spec.Dialect, schema string, table string) (*spec.TableSnapshot, error) {
	return c.provider.LoadTableSnapshot(ctx, dialect, schema, table)
}

func (c mysqlClient) DetectDialect(ctx context.Context) (spec.Dialect, error) {
	return c.provider.DetectDialect(ctx)
}

func (c mysqlClient) FindSchemasForTable(ctx context.Context, table string) ([]string, error) {
	return c.provider.FindSchemasForTable(ctx, table)
}

// LoadInboundForeignKeys forwards the standalone DROP INDEX parent-side
// directory seam (issue #88 F04): the visible child constraints naming this
// table, each with its ordered referenced columns.
func (c mysqlClient) LoadInboundForeignKeys(ctx context.Context, dialect spec.Dialect, schema, table string) ([]spec.InboundForeignKey, error) {
	return c.provider.LoadInboundForeignKeys(ctx, dialect, schema, table)
}

func (c mysqlClient) ResolveObject(ctx context.Context, dialect spec.Dialect, request spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	return c.provider.ResolveObject(ctx, dialect, request)
}

func (c mysqlClient) LoadPlacementPolicies(ctx context.Context, dialect spec.Dialect) (map[string]*spec.PlacementPolicyFact, error) {
	return c.provider.LoadPlacementPolicies(ctx, dialect)
}

func (c mysqlClient) LoadMySQLResourceGroupFacts(ctx context.Context, dialect spec.Dialect) (*spec.InstanceFacts, error) {
	return c.provider.LoadMySQLResourceGroupFacts(ctx, dialect)
}

func (c mysqlClient) LoadMySQLServerDropPrivilege(ctx context.Context, dialect spec.Dialect) (*spec.MySQLServerDropPrivilegeObservation, error) {
	return c.provider.LoadMySQLServerDropPrivilege(ctx, dialect)
}

func (c mysqlClient) ResolveMySQLSRSDependencies(ctx context.Context, srid uint32, version *spec.VersionIdentity) (*spec.SRSDependencyFact, error) {
	return c.provider.ResolveMySQLSRSDependencies(ctx, srid, version)
}

func (c mysqlClient) Close() error {
	return c.db.Close()
}
