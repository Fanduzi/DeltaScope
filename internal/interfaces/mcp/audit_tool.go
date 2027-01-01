// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	apppolicy "github.com/Fanduzi/DeltaScope/internal/application/policy"
	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	ifaceconn "github.com/Fanduzi/DeltaScope/internal/interfaces/metadata"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// AuditContext describes how one MCP audit_sql result was produced.
type AuditContext struct {
	Mode           string         `json:"mode,omitempty"`
	Dialect        string         `json:"dialect,omitempty"`
	DialectSource  string         `json:"dialect_source,omitempty"`
	Schema         string         `json:"schema,omitempty"`
	SchemaSource   string         `json:"schema_source,omitempty"`
	MetadataSource MetadataSource `json:"metadata_source,omitempty"`
	Note           string         `json:"note,omitempty"`
	Unproven       []string       `json:"unproven,omitempty"`
}

// AuditSQLResult preserves the public DeltaScope result body and adds MCP context.
type AuditSQLResult struct {
	publicapi.Result
	Context AuditContext `json:"context"`
}

var prepareMetadataAudit = auditmeta.Prepare

func newAuditSQLTool(config Config) func(context.Context, *sdkmcp.CallToolRequest, AuditSQLParams) (*sdkmcp.CallToolResult, any, error) {
	return func(ctx context.Context, _ *sdkmcp.CallToolRequest, input AuditSQLParams) (*sdkmcp.CallToolResult, any, error) {
		// Shared target_version and preset/policy preflights: malformed values
		// and preset conflicts are input errors and must win over any connection
		// lookup or open.
		if err := spec.ValidateTargetVersion(input.TargetVersion); err != nil {
			return auditToolFailure(err)
		}
		if _, err := domainpolicy.ParsePreset(input.Preset); err != nil {
			return auditToolFailure(err)
		}
		if _, err := appaudit.ParseMigrationFormat(input.MigrationFormat); err != nil {
			return auditToolFailure(err)
		}
		if configPath := strings.TrimSpace(input.ConfigPath); configPath != "" {
			if _, err := apppolicy.LoadWithOptions(apppolicy.LoadOptions{
				Path:   configPath,
				Preset: strings.TrimSpace(input.Preset),
			}); err != nil {
				return auditToolFailure(fmt.Errorf("load policy: %w", err))
			}
		}
		connection, err := ResolveAuditConnection(input, ResolveConnectionOptions{
			ConnectionsPath: strings.TrimSpace(config.ConnectionsPath),
		})
		if err != nil {
			return auditToolFailure(err)
		}
		if connection.Enabled {
			return auditSQLWithMetadata(ctx, input, connection, config.MetadataConnectTimeout)
		}
		return auditSQLOffline(ctx, input)
	}
}

func resolvePublicDialect(raw string) (publicapi.Dialect, string) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "mysql":
		if strings.TrimSpace(raw) == "" {
			return publicapi.DialectMySQL, "default"
		}
		return publicapi.DialectMySQL, "request"
	case "tidb":
		return publicapi.DialectTiDB, "request"
	case "postgresql":
		return publicapi.DialectPostgreSQL, "request"
	case "clickhouse":
		return publicapi.DialectClickHouse, "request"
	default:
		return publicapi.Dialect(strings.ToLower(strings.TrimSpace(raw))), "request"
	}
}

func auditSQLOffline(ctx context.Context, input AuditSQLParams) (*sdkmcp.CallToolResult, any, error) {
	dialect, dialectSource := resolvePublicDialect(input.Dialect)
	result, err := publicapi.Audit(ctx, publicapi.Request{
		SQL:             input.SQL,
		Dialect:         dialect,
		ConfigPath:      strings.TrimSpace(input.ConfigPath),
		Preset:          strings.TrimSpace(input.Preset),
		TargetVersion:   input.TargetVersion,
		MigrationFormat: publicapi.MigrationFormat(input.MigrationFormat),
	})
	if err != nil {
		if len(result.Diagnostics) > 0 {
			return auditToolDiagnosticFailure(err, AuditSQLResult{
				Result: result,
				Context: AuditContext{
					Mode:           "offline",
					Dialect:        string(dialect),
					DialectSource:  dialectSource,
					MetadataSource: MetadataSourceNone,
					Note:           ifaceconn.ExistenceNotCheckedNote,
					Unproven:       ifaceconn.OfflineExistenceUnproven(),
				},
			}), nil, nil
		}
		return auditToolFailure(err)
	}
	toolResult, payload := successAuditResult(result, AuditContext{
		Mode:           "offline",
		Dialect:        string(dialect),
		DialectSource:  dialectSource,
		MetadataSource: MetadataSourceNone,
		Note:           ifaceconn.ExistenceNotCheckedNote,
		Unproven:       ifaceconn.OfflineExistenceUnproven(),
	})
	return toolResult, payload, nil
}

func auditSQLWithMetadata(ctx context.Context, input AuditSQLParams, connection ResolvedConnection, defaultConnectTimeout time.Duration) (*sdkmcp.CallToolResult, any, error) {
	explicitDialectValue := strings.TrimSpace(input.Dialect)
	if explicitDialectValue == "" {
		explicitDialectValue = strings.TrimSpace(connection.Dialect)
	}
	if err := validateSupportedAuditDialect(explicitDialectValue); err != nil {
		return auditToolFailure(err)
	}
	dialect, _ := resolvePublicDialect(explicitDialectValue)

	connectTimeout, set, err := ifaceconn.ParseConnectTimeout(ifaceconn.ConnectionInput{ConnectTimeout: connection.ConnectTimeout})
	if err != nil {
		return auditToolFailure(err)
	}
	if !set {
		connectTimeout = defaultConnectTimeout
	}

	schemaHint := metadataSchemaHint(connection)
	prepared, err := prepareMetadataAudit(ctx, auditmeta.Request{
		SQL:             input.SQL,
		MigrationFormat: appaudit.MigrationFormat(input.MigrationFormat),
		Connection: auditmeta.ConnectionConfig{
			Host:           connection.Host,
			Port:           connection.Port,
			Socket:         connection.Socket,
			User:           connection.User,
			Password:       connection.Password,
			Database:       connection.Database,
			ConnectTimeout: connectTimeout,
			TLSMode:        connection.TLSMode,
			CACert:         connection.CACert,
			Dialect: func() spec.Dialect {
				if explicitDialectValue != "" {
					return toDomainDialect(dialect)
				}
				return ""
			}(),
		},
		RequestedDialect:     toDomainDialect(dialect),
		ExplicitDialect:      explicitDialectValue != "",
		ExplicitSchema:       connection.Schema,
		ExplicitSchemaSource: metadataSchemaSource(connection),
		SchemaHint:           schemaHint,
	})
	if err != nil {
		var prepErr *auditmeta.Error
		if errors.As(err, &prepErr) && prepErr.Kind == auditmeta.ErrorSchemaHintRequired {
			toolResult, toolErr := toolError("connection_invalid", "schema is required; set "+schemaHint)
			return toolResult, nil, toolErr
		}
		return auditToolFailure(err)
	}
	defer prepared.Client.Close()

	result, err := publicapi.Audit(ctx, publicapi.Request{
		SQL:              input.SQL,
		Dialect:          publicapi.Dialect(prepared.Dialect),
		ConfigPath:       strings.TrimSpace(input.ConfigPath),
		Preset:           strings.TrimSpace(input.Preset),
		Schema:           prepared.Schema,
		MetadataProvider: newPublicMetadataProvider(prepared.Client),
		TargetVersion:    input.TargetVersion,
		MigrationFormat:  publicapi.MigrationFormat(input.MigrationFormat),
	})
	if err != nil {
		if len(result.Diagnostics) > 0 {
			return auditToolDiagnosticFailure(err, AuditSQLResult{
				Result: result,
				Context: AuditContext{
					Mode:           "metadata-aware",
					Dialect:        string(prepared.Dialect),
					DialectSource:  prepared.DialectSource,
					Schema:         prepared.Schema,
					SchemaSource:   prepared.SchemaSource,
					MetadataSource: connection.Source,
				},
			}), nil, nil
		}
		return auditToolFailure(err)
	}
	toolResult, payload := successAuditResult(result, AuditContext{
		Mode:           "metadata-aware",
		Dialect:        string(prepared.Dialect),
		DialectSource:  prepared.DialectSource,
		Schema:         prepared.Schema,
		SchemaSource:   prepared.SchemaSource,
		MetadataSource: connection.Source,
	})
	return toolResult, payload, nil
}

func successAuditResult(result publicapi.Result, context AuditContext) (*sdkmcp.CallToolResult, AuditSQLResult) {
	return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{
				&sdkmcp.TextContent{Text: renderAuditSQLText(result, context)},
			},
		}, AuditSQLResult{
			Result:  result,
			Context: context,
		}
}

func renderAuditSQLText(result publicapi.Result, runContext AuditContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Audit verdict: %s\n", result.Verdict)
	fmt.Fprintf(&b, "Statements: %d\n", result.Summary.Statements)
	fmt.Fprintf(&b, "Blockers: %d\n", result.Summary.Blockers)
	fmt.Fprintf(&b, "Warnings: %d\n", result.Summary.Warnings)
	fmt.Fprintf(&b, "Notices: %d\n", result.Summary.Notices)
	if result.Summary.Suppressed > 0 {
		fmt.Fprintf(&b, "Suppressed: %d\n", result.Summary.Suppressed)
	}
	rejected := collectAuditSQLRejectedSuppressions(result)
	if len(rejected) > 0 {
		fmt.Fprintf(&b, "Rejected inline suppressions: %d\n", len(rejected))
	}
	if runContext.Note != "" {
		fmt.Fprintf(&b, "%s\n", runContext.Note)
	}

	findings := collectAuditSQLFindings(result)
	if len(findings) == 0 && len(rejected) == 0 {
		return b.String()
	}

	if len(findings) > 0 {
		b.WriteByte('\n')
		for _, finding := range findings {
			fmt.Fprintf(&b, "[%s] %s: %s\n", finding.Level, finding.RuleID, finding.Message)
			if suggestion := findingSuggestionText(finding); suggestion != "" {
				fmt.Fprintf(&b, "  Suggestion: %s\n", suggestion)
			}
		}
	}
	if len(rejected) > 0 {
		b.WriteByte('\n')
		for _, item := range rejected {
			if item.RuleID != "" {
				fmt.Fprintf(&b, "[rejected:%s] %s: %s\n", item.Status, item.RuleID, item.Message)
			} else {
				fmt.Fprintf(&b, "[rejected:%s] %s\n", item.Status, item.Message)
			}
		}
	}
	return b.String()
}

func collectAuditSQLRejectedSuppressions(result publicapi.Result) []publicapi.RejectedSuppression {
	var rejected []publicapi.RejectedSuppression
	for _, statement := range result.Statements {
		rejected = append(rejected, statement.RejectedSuppressions...)
	}
	rejected = append(rejected, result.RejectedSuppressions...)
	return rejected
}

func collectAuditSQLFindings(result publicapi.Result) []publicapi.Finding {
	findings := make([]publicapi.Finding, 0)
	for _, statement := range result.Statements {
		findings = append(findings, statement.Findings...)
	}
	findings = append(findings, result.GlobalFindings...)
	return findings
}

func findingSuggestionText(finding publicapi.Finding) string {
	if suggestion := strings.TrimSpace(finding.Suggestion); suggestion != "" {
		return suggestion
	}
	if finding.Explanation != nil {
		return strings.TrimSpace(finding.Explanation.Suggestion)
	}
	return ""
}

func toDomainDialect(dialect publicapi.Dialect) spec.Dialect {
	switch dialect {
	case publicapi.DialectTiDB:
		return spec.DialectTiDB
	case publicapi.DialectClickHouse:
		return spec.DialectClickHouse
	case publicapi.DialectMySQL, "":
		return spec.DialectMySQL
	default:
		return spec.Dialect(dialect)
	}
}

var schemaHintRef = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func metadataSchemaHint(connection ResolvedConnection) string {
	if connection.Source == MetadataSourceConnectionRef {
		if schemaHintRef.MatchString(connection.RefName) {
			return "connections." + connection.RefName + ".schema"
		}
		return "schema in the named connection"
	}
	return "connection.schema"
}

func metadataSchemaSource(connection ResolvedConnection) string {
	if connection.Source == MetadataSourceConnectionRef {
		return "config"
	}
	return "request"
}

func validateSupportedAuditDialect(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "mysql", "tidb", "postgresql", "clickhouse":
		return nil
	default:
		return appaudit.ErrUnknownDialect
	}
}

type publicMetadataProvider struct {
	client auditmeta.Client
}

func newPublicMetadataProvider(client auditmeta.Client) publicapi.MetadataProvider {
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

func (p publicMetadataProvider) LoadInstanceFacts(ctx context.Context, dialect publicapi.Dialect, schema string) (*publicapi.InstanceFacts, error) {
	return p.client.LoadInstanceFacts(ctx, toDomainDialect(dialect), schema)
}

func (p publicMetadataProvider) LoadTableSnapshot(ctx context.Context, dialect publicapi.Dialect, schema string, table string) (*publicapi.TableSnapshot, error) {
	return p.client.LoadTableSnapshot(ctx, toDomainDialect(dialect), schema, table)
}

func (p publicMetadataProvider) ResolveTableForIndex(ctx context.Context, dialect publicapi.Dialect, schema string, index string) (string, error) {
	resolver, ok := p.client.(internalIndexOwnerResolver)
	if !ok {
		return "", nil
	}
	return resolver.ResolveTableForIndex(ctx, toDomainDialect(dialect), schema, index)
}

// LoadInboundForeignKeys forwards the optional standalone DROP INDEX
// parent-side directory seam; a client without it leaves the directory unread
// rather than proving it empty (issue #88 F04).
func (p publicMetadataProvider) LoadInboundForeignKeys(ctx context.Context, dialect publicapi.Dialect, schema, table string) ([]spec.InboundForeignKey, error) {
	loader, ok := p.client.(interface {
		LoadInboundForeignKeys(context.Context, spec.Dialect, string, string) ([]spec.InboundForeignKey, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadInboundForeignKeys(ctx, toDomainDialect(dialect), schema, table)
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

func (p publicMetadataProvider) LoadPlacementPolicies(ctx context.Context, dialect publicapi.Dialect) (map[string]*publicapi.PlacementPolicyFact, error) {
	loader, ok := p.client.(interface {
		LoadPlacementPolicies(context.Context, spec.Dialect) (map[string]*spec.PlacementPolicyFact, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadPlacementPolicies(ctx, toDomainDialect(dialect))
}

func (p publicMetadataProvider) LoadMySQLResourceGroupFacts(ctx context.Context, dialect publicapi.Dialect) (*publicapi.InstanceFacts, error) {
	loader, ok := p.client.(interface {
		LoadMySQLResourceGroupFacts(context.Context, spec.Dialect) (*spec.InstanceFacts, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadMySQLResourceGroupFacts(ctx, toDomainDialect(dialect))
}

func (p publicMetadataProvider) LoadMySQLServerDropPrivilege(ctx context.Context, dialect publicapi.Dialect) (*publicapi.MySQLServerDropPrivilegeObservation, error) {
	loader, ok := p.client.(appaudit.MySQLServerDropPrivilegeLoader)
	if !ok {
		return nil, nil
	}
	return loader.LoadMySQLServerDropPrivilege(ctx, toDomainDialect(dialect))
}

var (
	_ publicapi.MySQLServerDropPrivilegeProvider = publicMetadataProvider{}
	_ publicapi.PlanEstimateProvider             = publicMetadataProvider{}
	_ publicapi.PlacementPolicyProvider          = publicMetadataProvider{}
	_ publicapi.MySQLResourceGroupFactsProvider  = publicMetadataProvider{}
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
