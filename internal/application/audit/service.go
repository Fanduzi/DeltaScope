// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"context"
	"errors"
	"fmt"
	"strings"

	application "github.com/Fanduzi/DeltaScope/internal/application"
	apppolicy "github.com/Fanduzi/DeltaScope/internal/application/policy"
	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	ddlrules "github.com/Fanduzi/DeltaScope/internal/domain/rule/ddl"
	dmlrules "github.com/Fanduzi/DeltaScope/internal/domain/rule/dml"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

var (
	// ErrEmptySQL indicates the request did not include auditable SQL text.
	ErrEmptySQL = errors.New("audit SQL must not be empty")
	// ErrUnknownDialect indicates the request did not specify a supported dialect.
	ErrUnknownDialect = errors.New("audit dialect must be mysql, tidb, postgresql, or clickhouse")
	// ErrUnsupportedStatement indicates at least one parsed statement is recognized but unsupported.
	ErrUnsupportedStatement = errors.New("audit includes unsupported statements")
	// ErrInvalidTargetVersion indicates target_version did not match [v]MAJOR.MINOR.PATCH.
	ErrInvalidTargetVersion = spec.ErrInvalidTargetVersion
	// ErrTargetVersionMismatch indicates the caller-supplied target_version
	// contradicts the observed live-server version and cannot be honored.
	ErrTargetVersionMismatch = errors.New("audit target_version does not match the observed server version")
	// ErrDialectProductMismatch indicates the requested audit dialect conflicts
	// with the product independently derived from the observed server banner
	// (for example dialect=tidb against a MySQL banner). It is an input error:
	// the caller-declared product can never override observed identity.
	ErrDialectProductMismatch = errors.New("audit dialect does not match the observed server product")
	// ErrInvalidPrivilegeMode rejects an unregistered privilege_audit_mode —
	// the mode token is a closed vocabulary, never a free-form string
	// (T26-SERVER-DROP-EXECUTION-01).
	ErrInvalidPrivilegeMode = errors.New("audit privilege_audit_mode must be observed_account_new_session")
	// ErrInvalidPreset indicates an unsupported built-in policy preset name.
	ErrInvalidPreset = domainpolicy.ErrInvalidPreset
	// ErrPresetConflict indicates a requested preset conflicts with the config file preset.
	ErrPresetConflict = domainpolicy.ErrPresetConflict
)

// Request describes one application-level audit invocation.
type Request struct {
	SQL              string
	Files            []SourceFile // Parsed individually and evaluated as one ordered batch when non-empty.
	Dialect          spec.Dialect
	ConfigPath       string
	Preset           string
	Schema           string
	MetadataProvider MetadataProvider
	Metadata         *MetadataRequest
	// TargetVersion optionally pins the audited server version as strict
	// [v]MAJOR.MINOR.PATCH. Empty means no version was supplied — never
	// defaulted. Online it acts only as a constraint checked against the
	// observed identity; offline it is the version fact itself.
	TargetVersion string
	// DeploymentEvidence is the caller-sourced, target-bound fact bundle
	// for premises no SQL channel observes (T24/#103: host VCPU count,
	// priority capability, feature support). See
	// spec.DeploymentEvidence for the binding contract.
	DeploymentEvidence *spec.DeploymentEvidence
	// TargetIdentity is the caller-declared, non-secret identity a
	// Target-bound DeploymentEvidence bundle matches against when the
	// provider observed no @@server_uuid (T24/#103 R6).
	TargetIdentity string
	// PrivilegeAuditMode selects the conditional privilege-evidence
	// audit mode for premises no default channel observes
	// (T26-SERVER-DROP-EXECUTION-01). The only registered value is
	// spec.PrivilegeAuditModeObservedAccountNewSession; empty keeps
	// the default path where server.drop_privilege stays owed.
	PrivilegeAuditMode spec.PrivilegeAuditMode
	// MigrationFormat selects how Goose or dbmate migration directives are
	// projected before SQL parsing (auto, none, goose, or dbmate). Empty
	// defaults to MigrationFormatAuto.
	MigrationFormat MigrationFormat
}

const defaultOrderedStatementLimit = 1024

type auditLimits struct {
	orderedStatements int
}

// Service coordinates the full audit use case.
type Service struct{}

// NewService returns a ready-to-use audit service.
func NewService() Service {
	return Service{}
}

// AuditSQL is the convenience application entrypoint used by outer adapters.
func AuditSQL(ctx context.Context, request Request) (report.Result, error) {
	return NewService().Audit(ctx, request)
}

// Audit executes the full SQL audit flow.
func (s Service) Audit(ctx context.Context, request Request) (report.Result, error) {
	return auditWithLimits(ctx, request, auditLimits{orderedStatements: defaultOrderedStatementLimit})
}

func auditWithLimits(ctx context.Context, request Request, limits auditLimits) (report.Result, error) {
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}
	sql := application.NormalizeSQLInput(request.SQL)
	if len(request.Files) > 0 {
		if err := ValidateSourceFiles(request.Files); err != nil {
			return report.Result{}, err
		}
	} else if strings.TrimSpace(sql) == "" {
		return report.Result{}, ErrEmptySQL
	}
	if request.Dialect != spec.DialectMySQL && request.Dialect != spec.DialectTiDB && request.Dialect != spec.DialectPostgreSQL && request.Dialect != spec.DialectClickHouse {
		return report.Result{}, ErrUnknownDialect
	}
	migrationFormat, err := normalizeMigrationFormat(request.MigrationFormat)
	if err != nil {
		return report.Result{}, err
	}
	// The effective privilege mode follows the same precedence as the
	// metadata request: the top-level field wins, and the legacy
	// Metadata bag supplies the value only when the top level is
	// empty. Validate the EFFECTIVE value so an invalid legacy fallback
	// cannot slip past the closed vocabulary into enrichments — the
	// check stays ahead of policy loading, parsing, and any provider
	// read (issue #105 T26-SERVER-DROP-EXECUTION-01 R1-B).
	privilegeMode := request.PrivilegeAuditMode
	if privilegeMode == "" && request.Metadata != nil {
		privilegeMode = request.Metadata.PrivilegeAuditMode
	}
	switch privilegeMode {
	case "", spec.PrivilegeAuditModeObservedAccountNewSession:
	default:
		return report.Result{}, ErrInvalidPrivilegeMode
	}
	targetVersion, err := parseAuditTargetVersion(request.Dialect, request.TargetVersion)
	if err != nil {
		return report.Result{}, err
	}

	policyCfg, err := apppolicy.LoadForAudit(ctx, apppolicy.LoadOptions{
		Path:   request.ConfigPath,
		Preset: request.Preset,
	})
	if err != nil {
		return report.Result{}, fmt.Errorf("load policy: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}

	var parsed ParsedSQL
	var parseErr error
	if len(request.Files) > 0 {
		parsed, parseErr = parseSQLFilesWithFormat(ctx, request.Files, request.Dialect, migrationFormat)
		if parseErr != nil && len(parsed.failures) == 0 {
			return report.Result{}, parseErr
		}
	} else {
		parsed, parseErr = parseSQLWithFormat(ctx, sql, request.Dialect, migrationFormat)
	}
	if parseErr != nil && len(parsed.failures) == 0 {
		if errors.Is(parseErr, ErrMalformedMigrationDirective) || errors.Is(parseErr, ErrInvalidMigrationFormat) {
			return report.Result{}, parseErr
		}
		if request.Dialect == spec.DialectMySQL || request.Dialect == spec.DialectTiDB {
			if token, ok := possiblePostgreSQLMismatch(sql); ok {
				result := report.Aggregate(nil, []rule.Finding{buildPossiblePostgreSQLMismatchFinding(string(request.Dialect), token)})
				result.Verdict = report.VerdictReview
				result.Coverage = report.Coverage{Status: report.CoverageIncomplete}
				return result, parseErr
			}
		}
		var pgCap *PostgreSQLCapabilityBoundaryError
		if errors.As(parseErr, &pgCap) {
			return report.Result{}, parseErr
		}
		return report.Result{
			Coverage:    report.Coverage{Status: report.CoverageIncomplete},
			Diagnostics: []spec.Diagnostic{newParserErrorDiagnosticWithGuidance(request.Dialect, sql)},
		}, errParserUnsupported
	}
	targetFiles := request.Files
	hasBaseline := hasBaselineFiles(request.Files)
	if hasBaseline {
		targetFiles = filterTargetFiles(request.Files)
		if countTargetStatements(parsed) == 0 {
			parsed = filterTargetParsed(parsed)
			if len(parsed.failures) > 0 {
				return unparseableBatchResult(request.Dialect, parsed, policyCfg.InlineSuppression, targetFiles), errParserUnsupported
			}
		}
	} else if len(parsed.Statements) == 0 && len(parsed.failures) > 0 {
		return unparseableBatchResult(request.Dialect, parsed, policyCfg.InlineSuppression, targetFiles), errParserUnsupported
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}

	statements, err := Extract(ctx, parsed)
	if err != nil {
		return report.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}

	statements, err = enrichStatementsWithMetadataLimits(ctx, request.Dialect, metadataRequestFor(request, targetVersion), statements, parsed.failures, limits)
	if err != nil {
		return report.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}
	if hasBaseline {
		targetFiles, parsed, statements = filterTargetBatch(request.Files, parsed, statements)
	}
	if planner, ok := planEstimatorFor(request).(PlanEstimator); ok {
		statements = attachImpactEstimatesWithPlanner(ctx, planner, statements)
	} else {
		statements = attachImpactEstimates(ctx, statements)
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}

	registry, err := buildRegistry(policyCfg)
	if err != nil {
		return report.Result{}, err
	}

	result, err := evaluateStatementsWithSuppressions(ctx, registry, statements, buildInlineSuppressionPlan(parsed, policyCfg.InlineSuppression))
	if err != nil {
		return report.Result{}, err
	}
	result.Version = resolvedVersionIdentity(statements)
	if request.Dialect == spec.DialectMySQL || request.Dialect == spec.DialectTiDB {
		for _, failure := range parsed.failures {
			if token, ok := possiblePostgreSQLMismatch(failure.RawSQL); ok {
				result = addGlobalFinding(result, parserMismatchFinding(request.Dialect, token, failure))
			}
		}
	}
	if request.Dialect == spec.DialectMySQL {
		for index, statement := range statements {
			if err := ctx.Err(); err != nil {
				return report.Result{}, err
			}
			if statement.ResourceLimit != nil {
				continue
			}
			if statementHasMySQLUnsupportedReturning(statement) {
				finding := buildMySQLReturningUnsupportedFinding(string(request.Dialect))
				if statement.File != "" {
					finding.StatementIndex, finding.StatementKind = index, statement.Kind.String()
					finding.Location = &rule.Location{File: statement.File, Line: statement.Line, Column: statement.Column}
				}
				result = addGlobalFinding(result, finding)
				break
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return report.Result{}, err
	}
	if len(parsed.failures) > 0 {
		result.Diagnostics = append(result.Diagnostics, parserFailureDiagnostics(parsed.failures, request.Dialect)...)
		result.Coverage = report.Coverage{Status: report.CoverageIncomplete}
		if result.Verdict == report.VerdictPass {
			result.Verdict = report.VerdictReview
		}
		if len(result.Unsupported) > 0 {
			result.Diagnostics = append(result.Diagnostics, unsupportedStatementDiagnostics(request.Dialect, result.Unsupported)...)
		}
		return withFileSummaries(result, targetFiles), errParserUnsupported
	}
	if len(result.Unsupported) > 0 {
		result.Diagnostics = append(result.Diagnostics, unsupportedStatementDiagnostics(request.Dialect, result.Unsupported)...)
		if result.Verdict == report.VerdictPass {
			result.Verdict = report.VerdictReview
		}
		return withFileSummaries(result, targetFiles), fmt.Errorf("%w: %d item(s)", ErrUnsupportedStatement, len(result.Unsupported))
	}
	return withFileSummaries(result, targetFiles), nil
}

func unparseableBatchResult(dialect spec.Dialect, parsed ParsedSQL, inlineCfg domainpolicy.InlineSuppressionPolicy, files []SourceFile) report.Result {
	result := report.Result{Coverage: report.Coverage{Status: report.CoverageIncomplete}}
	if dialect == spec.DialectMySQL || dialect == spec.DialectTiDB {
		for _, failure := range parsed.failures {
			if token, ok := possiblePostgreSQLMismatch(failure.RawSQL); ok {
				result = addGlobalFinding(result, parserMismatchFinding(dialect, token, failure))
				result.Verdict = report.VerdictReview
			}
		}
	}
	result.Coverage = report.Coverage{Status: report.CoverageIncomplete}
	result.Diagnostics = parserFailureDiagnostics(parsed.failures, dialect)
	if orphaned := resolveOrphanedSuppressions(parsed.orphanedChunks, inlineCfg); len(orphaned) > 0 {
		result.RejectedSuppressions = orphaned
	}
	return withFileSummaries(result, files)
}

func hasBaselineFiles(files []SourceFile) bool {
	for i := range files {
		if files[i].BaselineOnly {
			return true
		}
	}
	return false
}

func filterTargetFiles(files []SourceFile) []SourceFile {
	if len(files) == 0 {
		return nil
	}
	targets := make([]SourceFile, 0, len(files))
	for _, file := range files {
		if !file.BaselineOnly {
			targets = append(targets, file)
		}
	}
	return targets
}

func countTargetStatements(parsed ParsedSQL) int {
	count := 0
	for i := range parsed.Statements {
		if !parsed.Statements[i].baselineOnly {
			count++
		}
	}
	return count
}

func countTargetFailures(parsed ParsedSQL) int {
	count := 0
	for i := range parsed.failures {
		if !parsed.failures[i].baselineOnly {
			count++
		}
	}
	return count
}

func filterTargetParsed(parsed ParsedSQL) ParsedSQL {
	filtered := ParsedSQL{
		Dialect:        parsed.Dialect,
		Statements:     make([]ParsedStatement, 0, countTargetStatements(parsed)),
		orphanedChunks: parsed.orphanedChunks,
	}
	prefixMap := make([]int, len(parsed.Statements)+1)
	targetCount := 0
	for i, stmt := range parsed.Statements {
		prefixMap[i] = targetCount
		if !stmt.baselineOnly {
			filtered.Statements = append(filtered.Statements, stmt)
			targetCount++
		}
	}
	prefixMap[len(parsed.Statements)] = targetCount
	for _, failure := range parsed.failures {
		if failure.baselineOnly {
			continue
		}
		if failure.NextStatement > 0 {
			idx := failure.NextStatement - 1
			if idx > len(parsed.Statements) {
				idx = len(parsed.Statements)
			}
			failure.NextStatement = prefixMap[idx] + 1
		}
		filtered.failures = append(filtered.failures, failure)
	}
	return filtered
}

func filterTargetBatch(files []SourceFile, parsed ParsedSQL, statements []spec.Statement) ([]SourceFile, ParsedSQL, []spec.Statement) {
	targetFiles := filterTargetFiles(files)
	targetParsed := filterTargetParsed(parsed)
	targetStatements := make([]spec.Statement, 0, len(targetParsed.Statements))
	for i := range statements {
		if i < len(parsed.Statements) && parsed.Statements[i].baselineOnly {
			continue
		}
		targetStatements = append(targetStatements, statements[i])
	}
	return targetFiles, targetParsed, targetStatements
}

func parserMismatchFinding(dialect spec.Dialect, token string, failure parseFailure) rule.Finding {
	finding := buildPossiblePostgreSQLMismatchFinding(string(dialect), token)
	if failure.File != "" {
		finding.Location = &rule.Location{File: failure.File, Line: failure.Line, Column: failure.Column}
	}
	return finding
}

// unsupportedStatementDiagnostics emits one bounded diagnostic per
// unsupported evidence entry — the frozen contract's diagnostics count
// mirrors the unsupported-entry count exactly.
func unsupportedStatementDiagnostics(dialect spec.Dialect, unsupported []spec.UnsupportedDetail) []spec.Diagnostic {
	diagnostics := make([]spec.Diagnostic, 0, len(unsupported))
	for _, item := range unsupported {
		diagnostic := newUnsupportedStatementDiagnostic(dialect)
		diagnostic.File, diagnostic.Line, diagnostic.Column = item.File, item.Line, item.Column
		diagnostics = append(diagnostics, diagnostic)
	}
	return diagnostics
}

func parserFailureDiagnostics(failures []parseFailure, dialect spec.Dialect) []spec.Diagnostic {
	diagnostics := make([]spec.Diagnostic, 0, len(failures))
	for _, failure := range failures {
		diagnostic := newParserErrorDiagnosticWithGuidance(dialect, failure.RawSQL)
		diagnostic.File = failure.File
		diagnostic.Line = failure.Line
		diagnostic.Column = failure.Column
		diagnostics = append(diagnostics, diagnostic)
	}
	return diagnostics
}

// parseAuditTargetVersion validates the optional target_version and stamps it
// with the dialect-implied product. Syntactically valid versions outside the
// validated series are returned with ValidatedRange=false rather than an
// error — malformed strings are the only input error here.
func parseAuditTargetVersion(dialect spec.Dialect, raw string) (*spec.VersionIdentity, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parsed, err := spec.ParseTargetVersion(raw)
	if err != nil {
		return nil, err
	}
	identity := parsed.WithTargetSource(spec.VersionProductForDialect(dialect))
	return &identity, nil
}

// resolvedVersionIdentity returns the shared version fact attached during
// enrichment — identical across statements, so the first populated one wins.
func resolvedVersionIdentity(statements []spec.Statement) *spec.VersionIdentity {
	for i := range statements {
		if statements[i].Metadata != nil && statements[i].Metadata.Version != nil {
			return statements[i].Metadata.Version
		}
	}
	return nil
}

func metadataRequestFor(request Request, targetVersion *spec.VersionIdentity) *MetadataRequest {
	legacy := request.Metadata
	schema := strings.TrimSpace(request.Schema)
	provider := request.MetadataProvider
	evidence := request.DeploymentEvidence
	targetIdentity := strings.TrimSpace(request.TargetIdentity)
	privilegeMode := request.PrivilegeAuditMode

	if legacy != nil {
		if schema == "" {
			schema = strings.TrimSpace(legacy.Schema)
		}
		if provider == nil {
			provider = legacy.Provider
		}
		if evidence == nil {
			evidence = legacy.DeploymentEvidence
		}
		if targetIdentity == "" {
			targetIdentity = strings.TrimSpace(legacy.TargetIdentity)
		}
		if privilegeMode == "" {
			privilegeMode = legacy.PrivilegeAuditMode
		}
	}
	if schema == "" && provider == nil && targetVersion == nil && evidence == nil && targetIdentity == "" && privilegeMode == "" {
		return nil
	}
	return &MetadataRequest{
		Schema:             schema,
		Provider:           provider,
		TargetVersion:      targetVersion,
		DeploymentEvidence: evidence,
		TargetIdentity:     targetIdentity,
		PrivilegeAuditMode: privilegeMode,
	}
}

func planEstimatorFor(request Request) any {
	if request.MetadataProvider != nil {
		return request.MetadataProvider
	}
	if request.Metadata != nil {
		return request.Metadata.Provider
	}
	return nil
}

func buildRegistry(cfg domainpolicy.Policy) (*rule.Registry, error) {
	registry := rule.NewRegistry()
	if err := ddlrules.Register(registry, cfg); err != nil {
		return nil, fmt.Errorf("register ddl rules: %w", err)
	}
	if err := dmlrules.Register(registry, cfg); err != nil {
		return nil, fmt.Errorf("register dml rules: %w", err)
	}
	return registry, nil
}

func addGlobalFinding(result report.Result, finding rule.Finding) report.Result {
	findings := make([]rule.Finding, 0, len(result.GlobalFindings)+1)
	findings = append(findings, result.GlobalFindings...)
	findings = append(findings, finding)
	reaggregated := report.Aggregate(result.Statements, findings)
	reaggregated.Unsupported = append([]spec.UnsupportedDetail(nil), result.Unsupported...)
	reaggregated.RejectedSuppressions = append([]report.RejectedSuppression(nil), result.RejectedSuppressions...)
	reaggregated.RuleSummary = result.RuleSummary
	reaggregated.Version = result.Version
	return reaggregated
}
