// Package httpapi exposes the HTTP adapter for DeltaScope.
package httpapi

import (
	"context"
	"errors"
	"fmt"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/application/online"
	apppolicy "github.com/Fanduzi/DeltaScope/internal/application/policy"
	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/runtimeconfig"
	ifaceconn "github.com/Fanduzi/DeltaScope/internal/interfaces/metadata"
	"github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

var prepareHTTPMetadataAudit = auditmeta.Prepare

type auditRunContext struct {
	Mode           string   `json:"mode,omitempty"`
	Dialect        string   `json:"dialect,omitempty"`
	DialectSource  string   `json:"dialect_source,omitempty"`
	Schema         string   `json:"schema,omitempty"`
	SchemaSource   string   `json:"schema_source,omitempty"`
	MetadataSource string   `json:"metadata_source,omitempty"`
	Note           string   `json:"note,omitempty"`
	Unproven       []string `json:"unproven,omitempty"`
}

type auditResponse struct {
	deltascope.Result
	Context *auditRunContext `json:"context,omitempty"`
}

func executeAuditRequest(
	ctx context.Context,
	request auditRequest,
	configPath string,
	auditFn func(context.Context, deltascope.Request) (deltascope.Result, error),
	metadataDefault MetadataConfig,
	registry *runtimeconfig.Registry,
	principalID string,
) (auditResponse, error) {
	// Shared target_version and preset syntax preflights: malformed values are
	// bad requests and must win over any connection lookup or open.
	if err := spec.ValidateTargetVersion(request.TargetVersion); err != nil {
		return auditResponse{}, err
	}
	if _, err := domainpolicy.ParsePreset(request.Preset); err != nil {
		return auditResponse{}, err
	}
	if _, err := appaudit.ParseMigrationFormat(string(request.MigrationFormat)); err != nil {
		return auditResponse{}, err
	}
	if request.ConnectionID == "" {
		return executeOfflineAudit(ctx, request, configPath, auditFn)
	}
	return executeRegistryAwareAudit(ctx, request, configPath, auditFn, registry, principalID, metadataDefault)
}

func executeOfflineAudit(
	ctx context.Context,
	request auditRequest,
	configPath string,
	auditFn func(context.Context, deltascope.Request) (deltascope.Result, error),
) (auditResponse, error) {
	dialect, dialectSource := resolveHTTPAuditDialect(string(request.Dialect))
	schema, schemaSource := resolveRequestSchema(request)
	runContext := &auditRunContext{
		Mode:           "offline",
		Dialect:        string(dialect),
		DialectSource:  dialectSource,
		Schema:         schema,
		SchemaSource:   schemaSource,
		MetadataSource: "none",
		Note:           ifaceconn.ExistenceNotCheckedNote,
		Unproven:       ifaceconn.OfflineExistenceUnproven(),
	}
	result, err := auditFn(ctx, deltascope.Request{
		SQL:             request.SQL,
		Dialect:         dialect,
		ConfigPath:      configPath,
		Preset:          request.Preset,
		Schema:          schema,
		TargetVersion:   request.TargetVersion,
		MigrationFormat: request.MigrationFormat,
	})
	if err != nil {
		if len(result.Diagnostics) > 0 {
			return auditResponse{Result: result, Context: runContext}, err
		}
		return auditResponse{}, err
	}
	return auditResponse{
		Result:  result,
		Context: runContext,
	}, nil
}

func executeRegistryAwareAudit(
	ctx context.Context,
	request auditRequest,
	configPath string,
	auditFn func(context.Context, deltascope.Request) (deltascope.Result, error),
	registry *runtimeconfig.Registry,
	principalID string,
	metadataDefault MetadataConfig,
) (auditResponse, error) {
	if registry == nil {
		return auditResponse{}, online.ErrConnectionNotFound
	}

	conn, ok := registry.LookupConnection(request.ConnectionID)
	if !ok {
		return auditResponse{}, online.ErrConnectionNotFound
	}

	if err := registry.Authorize(principalID, request.ConnectionID, "audit"); err != nil {
		return auditResponse{}, mapRegistryAuthorizeError(err)
	}

	policyOptions := apppolicy.LoadOptions{Preset: request.Preset}
	auditCtx := ctx
	if strings.TrimSpace(configPath) != "" {
		policyOptions.Path = configPath
		policyCfg, err := apppolicy.LoadWithOptions(policyOptions)
		if err != nil {
			return auditResponse{}, fmt.Errorf("load policy: %w", err)
		}
		auditCtx = apppolicy.WithLoadedPolicy(ctx, policyOptions, policyCfg)
	}

	connDialect := spec.Dialect(strings.ToLower(strings.TrimSpace(conn.Dialect)))
	requestedDialect := connDialect
	if dialect, source := resolveHTTPAuditDialect(string(request.Dialect)); source == "request" {
		switch dialect {
		case deltascope.DialectMySQL, deltascope.DialectTiDB, deltascope.DialectPostgreSQL, deltascope.DialectClickHouse:
			requestedDialect = toMetadataDialect(dialect)
		default:
			return auditResponse{}, appaudit.ErrUnknownDialect
		}
	}

	connectTimeout, _, _ := runtimeconfig.ParseConnectTimeout(conn.ConnectTimeout)
	if connectTimeout == 0 {
		connectTimeout = metadataDefault.ConnectTimeout
	}

	schema := strings.TrimSpace(conn.Schema)
	if strings.TrimSpace(request.Schema) != "" {
		schema = strings.TrimSpace(request.Schema)
	}

	prepared, err := prepareHTTPMetadataAudit(ctx, auditmeta.Request{
		SQL:             request.SQL,
		MigrationFormat: appaudit.MigrationFormat(request.MigrationFormat),
		Connection: auditmeta.ConnectionConfig{
			Host:           strings.TrimSpace(conn.Host),
			Port:           conn.Port,
			Socket:         strings.TrimSpace(conn.Socket),
			User:           strings.TrimSpace(conn.User),
			Password:       conn.ResolvedPassword(),
			Database:       strings.TrimSpace(conn.Database),
			ConnectTimeout: connectTimeout,
			Dialect:        connDialect,
			TLSMode:        strings.ToLower(strings.TrimSpace(conn.TLSMode)),
			CACert:         conn.ResolvedCACert(),
		},
		RequestedDialect:     requestedDialect,
		ExplicitDialect:      true,
		ExplicitSchema:       schema,
		ExplicitSchemaSource: "registry",
		SchemaHint:           "schema",
	})
	if err != nil {
		return auditResponse{}, err
	}
	defer prepared.Client.Close()

	result, err := auditFn(auditCtx, deltascope.Request{
		SQL:              request.SQL,
		Dialect:          deltascope.Dialect(prepared.Dialect),
		ConfigPath:       policyOptions.Path,
		Preset:           request.Preset,
		Schema:           prepared.Schema,
		MetadataProvider: newPublicMetadataProvider(prepared.Client),
		TargetVersion:    request.TargetVersion,
		MigrationFormat:  request.MigrationFormat,
	})
	runContext := &auditRunContext{
		Mode:           "metadata-aware",
		Dialect:        string(prepared.Dialect),
		DialectSource:  prepared.DialectSource,
		Schema:         prepared.Schema,
		SchemaSource:   prepared.SchemaSource,
		MetadataSource: "registry",
	}
	if err != nil {
		if len(result.Diagnostics) > 0 {
			return auditResponse{Result: result, Context: runContext}, err
		}
		return auditResponse{}, err
	}
	return auditResponse{
		Result:  result,
		Context: runContext,
	}, nil
}

func mapRegistryAuthorizeError(err error) error {
	if errors.Is(err, runtimeconfig.ErrConnectionNotFound) {
		return online.ErrConnectionNotFound
	}
	if errors.Is(err, runtimeconfig.ErrPurposeNotAllowed) {
		return online.ErrPurposeNotAllowed
	}
	if errors.Is(err, runtimeconfig.ErrPrincipalNotAllowed) {
		return online.ErrPrincipalNotAllowed
	}
	return err
}

func resolveHTTPAuditDialect(raw string) (deltascope.Dialect, string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "mysql":
		if strings.TrimSpace(raw) == "" {
			return deltascope.DialectMySQL, "default"
		}
		return deltascope.DialectMySQL, "request"
	case "tidb":
		return deltascope.DialectTiDB, "request"
	case "postgresql":
		return deltascope.DialectPostgreSQL, "request"
	case "clickhouse":
		return deltascope.DialectClickHouse, "request"
	default:
		return deltascope.Dialect(strings.ToLower(strings.TrimSpace(raw))), "request"
	}
}

func resolveRequestSchema(request auditRequest) (string, string) {
	if strings.TrimSpace(request.Schema) != "" {
		return strings.TrimSpace(request.Schema), "request"
	}
	return "", ""
}

func toMetadataDialect(dialect deltascope.Dialect) spec.Dialect {
	switch dialect {
	case deltascope.DialectTiDB:
		return spec.DialectTiDB
	case deltascope.DialectClickHouse:
		return spec.DialectClickHouse
	case deltascope.DialectMySQL, "":
		return spec.DialectMySQL
	default:
		return spec.Dialect(dialect)
	}
}

type publicMetadataProvider struct {
	client auditmeta.Client
}

func newPublicMetadataProvider(client auditmeta.Client) deltascope.MetadataProvider {
	provider := publicMetadataProvider{client: client}
	if reader, ok := client.(appaudit.MySQLSRSDependencyReader); ok {
		return struct {
			publicMetadataProvider
			appaudit.MySQLSRSDependencyReader
		}{provider, reader}
	}
	return provider
}

type internalIndexOwnerResolver interface {
	ResolveTableForIndex(ctx context.Context, dialect spec.Dialect, schema string, index string) (string, error)
}

func (p publicMetadataProvider) LoadInstanceFacts(ctx context.Context, dialect deltascope.Dialect, schema string) (*deltascope.InstanceFacts, error) {
	return p.client.LoadInstanceFacts(ctx, toMetadataDialect(dialect), schema)
}

func (p publicMetadataProvider) LoadTableSnapshot(ctx context.Context, dialect deltascope.Dialect, schema string, table string) (*deltascope.TableSnapshot, error) {
	return p.client.LoadTableSnapshot(ctx, toMetadataDialect(dialect), schema, table)
}

func (p publicMetadataProvider) ResolveTableForIndex(ctx context.Context, dialect deltascope.Dialect, schema string, index string) (string, error) {
	resolver, ok := p.client.(internalIndexOwnerResolver)
	if !ok {
		return "", nil
	}
	return resolver.ResolveTableForIndex(ctx, toMetadataDialect(dialect), schema, index)
}

// LoadInboundForeignKeys forwards the standalone DROP INDEX parent-side
// directory seam; absent support keeps the directory unread (issue #88 F04).
func (p publicMetadataProvider) LoadInboundForeignKeys(ctx context.Context, dialect deltascope.Dialect, schema, table string) ([]spec.InboundForeignKey, error) {
	loader, ok := p.client.(interface {
		LoadInboundForeignKeys(context.Context, spec.Dialect, string, string) ([]spec.InboundForeignKey, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadInboundForeignKeys(ctx, toMetadataDialect(dialect), schema, table)
}

func (p publicMetadataProvider) LoadPlanEstimate(ctx context.Context, statement spec.Statement) (*spec.ImpactEstimate, error) {
	provider, ok := p.client.(interface {
		LoadPlanEstimate(context.Context, spec.Statement) (*spec.ImpactEstimate, error)
	})
	if !ok {
		return nil, nil
	}
	return provider.LoadPlanEstimate(ctx, statement)
}

func (p publicMetadataProvider) LoadPlacementPolicies(ctx context.Context, dialect deltascope.Dialect) (map[string]*deltascope.PlacementPolicyFact, error) {
	loader, ok := p.client.(interface {
		LoadPlacementPolicies(context.Context, spec.Dialect) (map[string]*spec.PlacementPolicyFact, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadPlacementPolicies(ctx, toMetadataDialect(dialect))
}

func (p publicMetadataProvider) LoadMySQLResourceGroupFacts(ctx context.Context, dialect deltascope.Dialect) (*deltascope.InstanceFacts, error) {
	loader, ok := p.client.(interface {
		LoadMySQLResourceGroupFacts(context.Context, spec.Dialect) (*spec.InstanceFacts, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadMySQLResourceGroupFacts(ctx, toMetadataDialect(dialect))
}

func (p publicMetadataProvider) LoadMySQLServerDropPrivilege(ctx context.Context, dialect deltascope.Dialect) (*deltascope.MySQLServerDropPrivilegeObservation, error) {
	loader, ok := p.client.(appaudit.MySQLServerDropPrivilegeLoader)
	if !ok {
		return nil, nil
	}
	return loader.LoadMySQLServerDropPrivilege(ctx, toMetadataDialect(dialect))
}

var (
	_ deltascope.MySQLServerDropPrivilegeProvider = publicMetadataProvider{}
	_ deltascope.PlanEstimateProvider             = publicMetadataProvider{}
	_ deltascope.PlacementPolicyProvider          = publicMetadataProvider{}
	_ deltascope.MySQLResourceGroupFactsProvider  = publicMetadataProvider{}
)

func (p publicMetadataProvider) ResolveObject(ctx context.Context, dialect spec.Dialect, request spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	type objectResolver interface {
		ResolveObject(context.Context, spec.Dialect, spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	}
	resolver, ok := p.client.(objectResolver)
	if !ok {
		return &spec.ObjectSnapshot{
			Schema: request.Schema,
			Type:   request.Type,
			Name:   request.Name,
			Status: spec.MetadataStatusUnavailable,
		}, nil
	}
	return resolver.ResolveObject(ctx, dialect, request)
}
