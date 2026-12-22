package deltascope

import (
	"context"
	"errors"
	"fmt"
	"maps"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// Dialect identifies the SQL dialect for public callers.
type Dialect string

const (
	DialectMySQL      Dialect = "mysql"
	DialectTiDB       Dialect = "tidb"
	DialectPostgreSQL Dialect = "postgresql"
	DialectClickHouse Dialect = "clickhouse"
)

// MigrationFormat selects how Goose or dbmate migration directives are
// projected before SQL parsing (auto, none, goose, or dbmate).
type MigrationFormat string

const (
	MigrationFormatAuto   MigrationFormat = "auto"
	MigrationFormatNone   MigrationFormat = "none"
	MigrationFormatGoose  MigrationFormat = "goose"
	MigrationFormatDbmate MigrationFormat = "dbmate"
)

var ErrUnsupportedStatement = errors.New("deltascope audit includes unsupported statements")

var (
	// ErrInvalidTargetVersion rejects a target_version that is not strict
	// [v]MAJOR.MINOR.PATCH syntax.
	ErrInvalidTargetVersion = appaudit.ErrInvalidTargetVersion
	// ErrTargetVersionMismatch rejects a target_version that contradicts the
	// observed live-server version.
	ErrTargetVersionMismatch = appaudit.ErrTargetVersionMismatch
	// ErrDialectProductMismatch rejects a request whose dialect contradicts
	// the product independently derived from the observed server banner.
	ErrDialectProductMismatch = appaudit.ErrDialectProductMismatch
	// ErrInvalidPrivilegeMode rejects an unregistered privilege_audit_mode —
	// the mode token is a closed vocabulary, never a free-form string
	// (T26-SERVER-DROP-EXECUTION-01).
	ErrInvalidPrivilegeMode = appaudit.ErrInvalidPrivilegeMode
	// ErrInvalidPreset rejects an unsupported policy preset name.
	ErrInvalidPreset = appaudit.ErrInvalidPreset
	// ErrPresetConflict rejects a requested preset that disagrees with the
	// preset declared inside the YAML config file.
	ErrPresetConflict = appaudit.ErrPresetConflict
	// ErrInvalidMigrationFormat rejects a migration_format outside auto, none,
	// goose, or dbmate.
	ErrInvalidMigrationFormat = appaudit.ErrInvalidMigrationFormat
	// ErrMalformedMigrationDirective rejects unbalanced, out-of-order,
	// unrecognized, mixed, or SQL-preceded migration directives.
	ErrMalformedMigrationDirective = appaudit.ErrMalformedMigrationDirective
)

// PrivilegeAuditMode selects the conditional privilege-evidence audit
// mode for premises no default channel observes — currently only the
// approved observed-account conditional scope.
type PrivilegeAuditMode = spec.PrivilegeAuditMode

// PrivilegeAuditModeObservedAccountNewSession selects the approved
// conditional mode: this audit takes the provider connection's
// observed CURRENT_USER() account as the expected execution principal,
// with the expected execution context being a new session on the same
// target established after the observation; the result is conditioned
// on the relied-upon direct global grant still applying when that
// session loads privileges. It never claims the future executor was
// verified, that the pooled session holds effective SUPER, or that a
// new execution session was created (T26-SERVER-DROP-EXECUTION-01).
const PrivilegeAuditModeObservedAccountNewSession = spec.PrivilegeAuditModeObservedAccountNewSession

// MySQLServerDropPrivilegeObservation is the request-level immutable
// raw evidence a MySQLServerDropPrivilegeProvider returns — the
// observed account and the verbatim grant lines, internal evidence
// only.
type MySQLServerDropPrivilegeObservation = spec.MySQLServerDropPrivilegeObservation

// VersionIdentity mirrors the shared product/version fact projected on results.
type VersionIdentity = spec.VersionIdentity

// Verdict identifies the final public audit outcome.
type Verdict string

const (
	VerdictPass   Verdict = "pass"
	VerdictReview Verdict = "review"
	VerdictReject Verdict = "reject"
)

// Level identifies the public finding severity.
type Level string

const (
	LevelBlocker Level = "blocker"
	LevelWarning Level = "warning"
	LevelNotice  Level = "notice"
)

// Metadata mirrors the optional domain metadata facts exposed on statements.
type Metadata = spec.Metadata

// InstanceFacts mirror metadata-aware instance facts for public providers.
type InstanceFacts = spec.InstanceFacts

// TableSnapshot mirrors metadata-aware target table snapshots for public providers.
type TableSnapshot = spec.TableSnapshot

// ClickHouseInstanceFacts carries ClickHouse cluster and database catalog facts for public providers.
type ClickHouseInstanceFacts = spec.ClickHouseInstanceFacts

// ClickHouseTableSnapshot carries ClickHouse table, column, and active-part metadata for public providers.
type ClickHouseTableSnapshot = spec.ClickHouseTableSnapshot

// ClickHouseColumn carries ClickHouse column metadata for public providers.
type ClickHouseColumn = spec.ClickHouseColumn

// PGRelationState carries the schema-local relation observation for custom PostgreSQL providers.
// TableSnapshot.PGRelation stays out of serialized metadata.
type PGRelationState = spec.PGRelationState

// PGConstraintState carries bounded PostgreSQL catalog facts for public providers.
// TableSnapshot.PGConstraints remains excluded from serialized metadata.
type PGConstraintState = spec.PGConstraintState

// PGColumnCatalog and its members expose bounded PG17 catalog evidence to
// custom providers; TableSnapshot.PGColumns never enters serialized metadata.
type PGColumnCatalog = spec.PGColumnCatalog

// PGColumnState contains exact-name column/type/system facts, not expressions.
type PGColumnState = spec.PGColumnState

// PGIdentitySequenceState contains stable dependency-bound sequence parameters.
type PGIdentitySequenceState = spec.PGIdentitySequenceState

// SequenceDefinition carries stable parameters only, never issuance position.
type SequenceDefinition = spec.SequenceDefinition

// ViewSnapshot carries private view-definition facts for metadata providers.
type ViewSnapshot = spec.ViewSnapshot

// ViewDefinition carries a normalized, non-executed view query.
type ViewDefinition = spec.ViewDefinition

// ViewColumnBinding describes one statically identified view output column.
type ViewColumnBinding = spec.ViewColumnBinding

// InboundForeignKey is one catalog-visible child constraint other tables
// declare on a target table — the child identity plus that constraint's
// ordered referenced columns. It is the parent-side evidence a standalone
// `DROP INDEX` bind evaluates (issue #88 F04).
type InboundForeignKey = spec.InboundForeignKey

// Table mirrors the domain table shape used inside metadata snapshots.
type Table = spec.Table

// Column mirrors the domain column shape used inside metadata snapshots.
type Column = spec.Column

// Index mirrors the domain index shape used inside metadata snapshots.
type Index = spec.Index

// Constraint mirrors the domain constraint shape used inside metadata snapshots.
type Constraint = spec.Constraint

// Statement mirrors the normalized statement passed to optional PlanEstimateProvider hooks.
type Statement = spec.Statement

// ImpactEstimate mirrors the planner-backed DML impact estimate returned by PlanEstimateProvider.
type ImpactEstimate = spec.ImpactEstimate

// PlacementPolicyFact mirrors a catalog placement-policy entry for TiDB audits.
type PlacementPolicyFact = spec.PlacementPolicyFact

// UnsupportedDetail describes a parser-recognized statement or feature outside
// the audited semantic surface.
type UnsupportedDetail = spec.UnsupportedDetail

// Diagnostic records a structured parser-error or unsupported-statement notice.
type Diagnostic = spec.Diagnostic

// MetadataProvider supplies optional metadata-aware facts for one public audit request.
type MetadataProvider interface {
	LoadInstanceFacts(ctx context.Context, dialect Dialect, schema string) (*InstanceFacts, error)
	LoadTableSnapshot(ctx context.Context, dialect Dialect, schema string, table string) (*TableSnapshot, error)
}

// PlanEstimateProvider optionally supplies planner-backed DML impact estimates.
type PlanEstimateProvider interface {
	LoadPlanEstimate(ctx context.Context, statement Statement) (*ImpactEstimate, error)
}

// Request describes one public audit invocation.
type Request struct {
	SQL        string
	Dialect    Dialect
	ConfigPath string
	// Preset optionally selects a built-in policy preset (safety, standard, or
	// strict). Empty uses the config file's preset when set, otherwise strict
	// (Default Policy).
	Preset           string
	Schema           string
	MetadataProvider MetadataProvider
	// TargetVersion optionally pins the audited server version as strict
	// [v]MAJOR.MINOR.PATCH. Empty means no version was supplied — it is never
	// defaulted. With a MetadataProvider it is only a constraint checked
	// against the observed identity; a mismatch returns ErrTargetVersionMismatch.
	TargetVersion string
	// DeploymentEvidence is the caller-sourced, target-bound fact bundle
	// for MySQL resource-group premises no SQL channel observes (host
	// VCPU count, priority capability, feature support — T24/#103). See
	// DeploymentEvidence for the strict binding contract; a mismatched
	// or unsourced bundle is ignored, never applied.
	DeploymentEvidence *DeploymentEvidence
	// TargetIdentity is the caller-declared, non-secret identity a
	// Target-bound DeploymentEvidence bundle matches against when the
	// provider observed no @@server_uuid — a declarative guard against
	// cross-instance misapplication, not a credential (T24/#103 R6).
	TargetIdentity string
	// PrivilegeAuditMode selects the conditional privilege-evidence
	// audit mode (T26-SERVER-DROP-EXECUTION-01). The only registered
	// value is PrivilegeAuditModeObservedAccountNewSession — anything
	// else returns ErrInvalidPrivilegeMode. Empty keeps the default
	// path where server.drop_privilege stays owed on every audited
	// DROP SERVER.
	PrivilegeAuditMode PrivilegeAuditMode
	// MigrationFormat optionally selects migration-directive projection (auto,
	// none, goose, or dbmate). Empty defaults to MigrationFormatAuto.
	MigrationFormat MigrationFormat
}

// DeploymentEvidence re-exports the domain contract verbatim so library
// consumers can author the bundle without importing internal packages.
type DeploymentEvidence = spec.DeploymentEvidence

// Summary captures high-level public audit counts.
type Summary struct {
	Statements int `json:"statements"`
	Blockers   int `json:"blockers"`
	Warnings   int `json:"warnings"`
	Notices    int `json:"notices"`
	Suppressed int `json:"suppressed,omitempty"`
}

// CoverageStatus identifies the public audit-completeness state.
type CoverageStatus string

const (
	CoverageComplete   CoverageStatus = "complete"
	CoverageUnverified CoverageStatus = "unverified"
	CoverageIncomplete CoverageStatus = "incomplete"
)

// Coverage is the stable public coverage record for one result scope.
type Coverage struct {
	Status CoverageStatus `json:"status"`
}

// Location identifies a public source span when available.
type Location struct {
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`
}

// Explanation is the stable public result-level explanation shape.
type Explanation struct {
	Summary string   `json:"summary,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// ImpactSource identifies the public origin of a statement-level DML impact estimate.
type ImpactSource = spec.ImpactSource

// ImpactRisk identifies the public conservative risk bucket for a DML statement.
type ImpactRisk = spec.ImpactRisk

// ImpactConfidence identifies the public estimate-confidence bucket.
type ImpactConfidence = spec.ImpactConfidence

const (
	ImpactSourceShape    ImpactSource = "shape"
	ImpactSourceMetadata ImpactSource = "metadata"
	ImpactSourcePlan     ImpactSource = "plan"

	ImpactRiskLow     ImpactRisk = "low"
	ImpactRiskMedium  ImpactRisk = "medium"
	ImpactRiskHigh    ImpactRisk = "high"
	ImpactRiskUnknown ImpactRisk = "unknown"

	ImpactConfidenceLow    ImpactConfidence = "low"
	ImpactConfidenceMedium ImpactConfidence = "medium"
	ImpactConfidenceHigh   ImpactConfidence = "high"
)

// Impact is the stable public statement-level DML impact estimate shape.
type Impact struct {
	EstimatedRows  *int64           `json:"estimated_rows,omitempty"`
	EstimatedRatio *float64         `json:"estimated_ratio,omitempty"`
	RiskLevel      ImpactRisk       `json:"risk_level,omitempty"`
	Confidence     ImpactConfidence `json:"confidence,omitempty"`
	Source         ImpactSource     `json:"source,omitempty"`
	ReasonCodes    []string         `json:"reason_codes,omitempty"`
	Notes          []string         `json:"notes,omitempty"`
}

// ExplanationMetadata describes how metadata availability affected a public finding explanation.
type ExplanationMetadata struct {
	Status string `json:"status,omitempty"`
	Note   string `json:"note,omitempty"`
}

// FindingExplanation is the stable public per-finding explanation shape.
type FindingExplanation struct {
	Summary    string               `json:"summary,omitempty"`
	Why        string               `json:"why,omitempty"`
	Risk       string               `json:"risk,omitempty"`
	Suggestion string               `json:"suggestion,omitempty"`
	Metadata   *ExplanationMetadata `json:"metadata,omitempty"`
}

// EvidenceGap is the stable public evidence-gap shape: one enabled, applicable
// rule could not verify a statement because the listed metadata facts were
// unavailable. RequiredFacts is a bounded list of fixed fact identifiers.
type EvidenceGap struct {
	RuleID        string   `json:"rule_id"`
	ReasonCode    string   `json:"reason_code"`
	RequiredFacts []string `json:"required_facts,omitempty"`
}

// Finding is the stable public finding shape.
type Finding struct {
	RuleID         string              `json:"rule_id"`
	Level          Level               `json:"level"`
	Message        string              `json:"message"`
	StatementIndex int                 `json:"statement_index,omitempty"`
	StatementKind  string              `json:"statement_kind,omitempty"`
	Location       *Location           `json:"location,omitempty"`
	Suggestion     string              `json:"suggestion,omitempty"`
	Metadata       map[string]any      `json:"metadata,omitempty"`
	Explanation    *FindingExplanation `json:"explanation,omitempty"`
}

// SuppressedFinding records one statement-level finding suppressed by a valid
// inline SQL comment directive (-- deltascope:ignore). Line is the 1-based
// source line number of the authorizing directive.
type SuppressedFinding struct {
	RuleID  string `json:"rule_id"`
	Level   Level  `json:"level"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
	Line    int    `json:"line,omitempty"`
}

// RejectedSuppression records one inline suppression directive that was not applied.
type RejectedSuppression struct {
	RuleID  string `json:"rule_id,omitempty"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Line    int    `json:"line,omitempty"`
}

// StatementResult stores public findings for a single SQL statement.
type StatementResult struct {
	Index                int                   `json:"index"`
	Kind                 string                `json:"kind"`
	RawSQL               string                `json:"raw_sql,omitempty"`
	NormalizedSQL        string                `json:"normalized_sql,omitempty"`
	Findings             []Finding             `json:"findings,omitempty"`
	SuppressedFindings   []SuppressedFinding   `json:"suppressed_findings,omitempty"`
	RejectedSuppressions []RejectedSuppression `json:"rejected_suppressions,omitempty"`
	EvidenceGaps         []EvidenceGap         `json:"evidence_gaps,omitempty"`
	Impact               *Impact               `json:"impact,omitempty"`
	Coverage             Coverage              `json:"coverage"`
	Explanation          *Explanation          `json:"explanation,omitempty"`
}

// Result is the stable public audit output.
type Result struct {
	Verdict              Verdict               `json:"verdict"`
	Coverage             Coverage              `json:"coverage"`
	Summary              Summary               `json:"summary"`
	Statements           []StatementResult     `json:"statements,omitempty"`
	GlobalFindings       []Finding             `json:"global_findings,omitempty"`
	Unsupported          []UnsupportedDetail   `json:"unsupported,omitempty"`
	RejectedSuppressions []RejectedSuppression `json:"rejected_suppressions,omitempty"`
	Explanation          *Explanation          `json:"explanation,omitempty"`
	Diagnostics          []Diagnostic          `json:"diagnostics,omitempty"`
	// Version is the resolved canonical product/version identity when a
	// verified target or observed version fact exists; nil otherwise.
	Version *VersionIdentity `json:"version,omitempty"`
}

// Audit executes the stable public audit flow.
func Audit(ctx context.Context, request Request) (Result, error) {
	appRequest := appaudit.Request{
		SQL:        request.SQL,
		Dialect:    toDomainDialect(request.Dialect),
		ConfigPath: request.ConfigPath,
		Preset:     request.Preset,
		Schema:     request.Schema,
	}
	appRequest.DeploymentEvidence = request.DeploymentEvidence
	appRequest.TargetIdentity = request.TargetIdentity
	appRequest.PrivilegeAuditMode = request.PrivilegeAuditMode
	appRequest.MigrationFormat = appaudit.MigrationFormat(request.MigrationFormat)
	if request.MetadataProvider != nil {
		provider := publicMetadataProvider{provider: request.MetadataProvider}
		appRequest.MetadataProvider = provider
		// Ordered SRS binding needs a fresh dependency read; preserve that
		// optional capability only when the caller's provider supplies it.
		if reader, ok := request.MetadataProvider.(appaudit.MySQLSRSDependencyReader); ok {
			appRequest.MetadataProvider = struct {
				publicMetadataProvider
				appaudit.MySQLSRSDependencyReader
			}{provider, reader}
		}
	}

	appRequest.TargetVersion = request.TargetVersion

	result, err := appaudit.AuditSQL(ctx, appRequest)
	publicResult := fromDomainResult(result)
	if err != nil {
		if errors.Is(err, appaudit.ErrUnsupportedStatement) {
			return publicResult, fmt.Errorf("%w: %v", ErrUnsupportedStatement, err)
		}
		if len(publicResult.Diagnostics) > 0 {
			return publicResult, err
		}
		return Result{}, err
	}

	return publicResult, nil
}

func toDomainDialect(dialect Dialect) spec.Dialect {
	switch dialect {
	case DialectTiDB:
		return spec.DialectTiDB
	case DialectPostgreSQL:
		return spec.DialectPostgreSQL
	case DialectClickHouse:
		return spec.DialectClickHouse
	case DialectMySQL, "":
		return spec.DialectMySQL
	default:
		return spec.Dialect(dialect)
	}
}

func fromDomainResult(result report.Result) Result {
	public := Result{
		Verdict:              Verdict(result.Verdict),
		Coverage:             Coverage{Status: CoverageStatus(result.Coverage.Status)},
		Summary:              Summary(result.Summary),
		Statements:           make([]StatementResult, 0, len(result.Statements)),
		GlobalFindings:       make([]Finding, 0, len(result.GlobalFindings)),
		Unsupported:          append([]spec.UnsupportedDetail(nil), result.Unsupported...),
		RejectedSuppressions: fromDomainRejectedSuppressions(result.RejectedSuppressions),
		Explanation:          fromDomainExplanation(result.Explanation),
		Diagnostics:          append([]spec.Diagnostic(nil), result.Diagnostics...),
		Version:              cloneVersionIdentity(result.Version),
	}

	for _, stmt := range result.Statements {
		public.Statements = append(public.Statements, StatementResult{
			Index:                stmt.Index,
			Kind:                 stmt.Kind,
			RawSQL:               stmt.RawSQL,
			NormalizedSQL:        stmt.NormalizedSQL,
			Findings:             fromDomainFindings(stmt.Findings),
			SuppressedFindings:   fromDomainSuppressedFindings(stmt.SuppressedFindings),
			RejectedSuppressions: fromDomainRejectedSuppressions(stmt.RejectedSuppressions),
			EvidenceGaps:         fromDomainEvidenceGaps(stmt.EvidenceGaps),
			Impact:               fromDomainImpact(stmt.Impact),
			Coverage:             Coverage{Status: CoverageStatus(stmt.Coverage.Status)},
			Explanation:          fromDomainExplanation(stmt.Explanation),
		})
	}

	public.GlobalFindings = fromDomainFindings(result.GlobalFindings)
	return public
}

func fromDomainSuppressedFindings(suppressed []report.SuppressedFinding) []SuppressedFinding {
	if len(suppressed) == 0 {
		return nil
	}
	public := make([]SuppressedFinding, 0, len(suppressed))
	for _, item := range suppressed {
		public = append(public, SuppressedFinding{
			RuleID:  item.RuleID,
			Level:   Level(item.Level),
			Message: item.Message,
			Reason:  item.Reason,
			Line:    item.Line,
		})
	}
	return public
}

func fromDomainRejectedSuppressions(rejected []report.RejectedSuppression) []RejectedSuppression {
	if len(rejected) == 0 {
		return nil
	}
	public := make([]RejectedSuppression, 0, len(rejected))
	for _, item := range rejected {
		public = append(public, RejectedSuppression{
			RuleID:  item.RuleID,
			Status:  item.Status,
			Message: item.Message,
			Line:    item.Line,
		})
	}
	return public
}

func fromDomainFindings(findings []rule.Finding) []Finding {
	public := make([]Finding, 0, len(findings))
	for _, finding := range findings {
		item := Finding{
			RuleID:         finding.RuleID,
			Level:          Level(finding.Level),
			Message:        finding.Message,
			StatementIndex: finding.StatementIndex,
			StatementKind:  finding.StatementKind,
			Suggestion:     finding.Suggestion,
			Metadata:       cloneMetadataMap(finding.Metadata),
			Explanation:    fromDomainFindingExplanation(finding.Explanation),
		}
		if finding.Location != nil {
			item.Location = &Location{
				Line:   finding.Location.Line,
				Column: finding.Location.Column,
			}
		}
		public = append(public, item)
	}
	return public
}

func fromDomainEvidenceGaps(gaps []rule.EvidenceGap) []EvidenceGap {
	if len(gaps) == 0 {
		return nil
	}
	public := make([]EvidenceGap, 0, len(gaps))
	for _, gap := range gaps {
		public = append(public, EvidenceGap{
			RuleID:        gap.RuleID,
			ReasonCode:    gap.ReasonCode,
			RequiredFacts: append([]string(nil), gap.RequiredFacts...),
		})
	}
	return public
}

func fromDomainExplanation(explanation *report.Explanation) *Explanation {
	if explanation == nil {
		return nil
	}
	return &Explanation{
		Summary: explanation.Summary,
		Reasons: append([]string(nil), explanation.Reasons...),
	}
}

func fromDomainImpact(impact *report.Impact) *Impact {
	if impact == nil {
		return nil
	}
	return &Impact{
		EstimatedRows:  cloneInt64Ptr(impact.EstimatedRows),
		EstimatedRatio: cloneFloat64Ptr(impact.EstimatedRatio),
		RiskLevel:      impact.RiskLevel,
		Confidence:     impact.Confidence,
		Source:         impact.Source,
		ReasonCodes:    append([]string(nil), impact.ReasonCodes...),
		Notes:          append([]string(nil), impact.Notes...),
	}
}

func cloneMetadataMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneMetadataValue(value)
	}
	return out
}

func cloneMetadataValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMetadataMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = cloneMetadataValue(typed[i])
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(typed))
		for i := range typed {
			out[i] = cloneMetadataMap(typed[i])
		}
		return out
	case [][]string:
		out := make([][]string, len(typed))
		for i := range typed {
			out[i] = append([]string(nil), typed[i]...)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	case []int:
		return append([]int(nil), typed...)
	case []int64:
		return append([]int64(nil), typed...)
	case []float64:
		return append([]float64(nil), typed...)
	case []bool:
		return append([]bool(nil), typed...)
	default:
		return value
	}
}

func cloneInt64Ptr(value *int64) *int64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneFloat64Ptr(value *float64) *float64 {
	if value == nil {
		return nil
	}
	cloned := *value
	return &cloned
}

func cloneVersionIdentity(in *spec.VersionIdentity) *spec.VersionIdentity {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneInstanceFacts(in *spec.InstanceFacts) *spec.InstanceFacts {
	if in == nil {
		return nil
	}
	out := *in
	if in.MySQLResourceGroupBound != nil {
		out.MySQLResourceGroupBound = make(map[string]bool, len(in.MySQLResourceGroupBound))
		for key, bound := range in.MySQLResourceGroupBound {
			out.MySQLResourceGroupBound[key] = bound
		}
	}
	if in.ClickHouse != nil {
		ch := *in.ClickHouse
		ch.Clusters = maps.Clone(in.ClickHouse.Clusters)
		ch.Databases = maps.Clone(in.ClickHouse.Databases)
		out.ClickHouse = &ch
	}
	return &out
}

func cloneTableSnapshot(in *spec.TableSnapshot) *spec.TableSnapshot {
	if in == nil {
		return nil
	}
	out := *in
	out.View = spec.CloneViewSnapshot(in.View)
	out.PGColumns = in.PGColumns.Clone()
	if in.Table != nil {
		table := *in.Table
		out.Table = &table
	}
	if in.Columns != nil {
		out.Columns = make([]spec.Column, len(in.Columns))
		for i := range in.Columns {
			out.Columns[i] = cloneSpecColumn(in.Columns[i])
		}
	}
	if in.PrimaryKey != nil {
		out.PrimaryKey = cloneIndex(in.PrimaryKey)
	}
	out.Indexes = cloneIndexes(in.Indexes)
	out.Constraints = cloneConstraints(in.Constraints)
	if in.PGConstraints != nil {
		out.PGConstraints = make([]spec.PGConstraintState, len(in.PGConstraints))
		copy(out.PGConstraints, in.PGConstraints)
	}
	if len(in.Options) > 0 {
		out.Options = make(map[string]string, len(in.Options))
		for key, value := range in.Options {
			out.Options[key] = value
		}
	} else {
		out.Options = nil
	}
	if in.Partitioned != nil {
		partitioned := *in.Partitioned
		out.Partitioned = &partitioned
	}
	if in.PartitionType != nil {
		partitionType := *in.PartitionType
		out.PartitionType = &partitionType
	}
	if in.TTL != nil {
		ttl := *in.TTL
		if in.TTL.Enabled != nil {
			enabled := *in.TTL.Enabled
			ttl.Enabled = &enabled
		}
		out.TTL = &ttl
	}
	if in.PartitionNames != nil {
		out.PartitionNames = append([]string{}, in.PartitionNames...)
	}
	out.PartitionPlacements = maps.Clone(in.PartitionPlacements)
	if in.ClickHouse != nil {
		ch := *in.ClickHouse
		ch.Columns = maps.Clone(in.ClickHouse.Columns)
		out.ClickHouse = &ch
	}
	return &out
}

// cloneSpecColumn deep-copies one provider column so the request-owned
// snapshot never aliases provider-owned nested facts (identity/unextracted
// option collections and the T07 generated/default-expression records).
func cloneSpecColumn(in spec.Column) spec.Column {
	out := in
	if in.IdentityOptions != nil {
		out.IdentityOptions = make(map[string]any, len(in.IdentityOptions))
		for key, value := range in.IdentityOptions {
			out.IdentityOptions[key] = value
		}
	}
	out.UnextractedOptions = append([]string(nil), in.UnextractedOptions...)
	out.Generated = spec.CloneGeneratedColumn(in.Generated)
	out.DefaultExpression = spec.CloneExpressionFacts(in.DefaultExpression)
	out.DefaultLiteral = spec.CloneLiteralDefaultFacts(in.DefaultLiteral)
	return out
}

func cloneIndexes(in []spec.Index) []spec.Index {
	if in == nil {
		return nil
	}
	out := make([]spec.Index, len(in))
	for i := range in {
		out[i] = *cloneIndex(&in[i])
	}
	return out
}

func cloneIndex(in *spec.Index) *spec.Index {
	if in == nil {
		return nil
	}
	out := *in
	out.Columns = append([]string(nil), in.Columns...)
	out.Cardinality = cloneInt64Ptr(in.Cardinality)
	return &out
}

func cloneConstraints(in []spec.Constraint) []spec.Constraint {
	if in == nil {
		return nil
	}
	out := make([]spec.Constraint, len(in))
	for i := range in {
		out[i] = in[i]
		out[i].Columns = append([]string(nil), in[i].Columns...)
		out[i].ReferencedColumns = append([]string(nil), in[i].ReferencedColumns...)
	}
	return out
}

func fromDomainFindingExplanation(explanation *rule.FindingExplanation) *FindingExplanation {
	if explanation == nil {
		return nil
	}
	mapped := &FindingExplanation{
		Summary:    explanation.Summary,
		Why:        explanation.Why,
		Risk:       explanation.Risk,
		Suggestion: explanation.Suggestion,
	}
	if explanation.Metadata != nil {
		mapped.Metadata = &ExplanationMetadata{
			Status: explanation.Metadata.Status,
			Note:   explanation.Metadata.Note,
		}
	}
	return mapped
}

type publicMetadataProvider struct {
	provider MetadataProvider
}

type internalIndexOwnerResolver interface {
	ResolveTableForIndex(ctx context.Context, dialect Dialect, schema string, index string) (string, error)
}

func (p publicMetadataProvider) LoadInstanceFacts(ctx context.Context, dialect spec.Dialect, schema string) (*spec.InstanceFacts, error) {
	if p.provider == nil {
		return nil, nil
	}
	instanceFacts, err := p.provider.LoadInstanceFacts(ctx, Dialect(dialect), schema)
	if err != nil {
		return nil, err
	}
	return cloneInstanceFacts(instanceFacts), nil
}

func (p publicMetadataProvider) LoadTableSnapshot(ctx context.Context, dialect spec.Dialect, schema string, table string) (*spec.TableSnapshot, error) {
	if p.provider == nil {
		return nil, nil
	}
	snapshot, err := p.provider.LoadTableSnapshot(ctx, Dialect(dialect), schema, table)
	if err != nil {
		return nil, err
	}
	return cloneTableSnapshot(snapshot), nil
}

func (p publicMetadataProvider) ResolveTableForIndex(ctx context.Context, dialect spec.Dialect, schema string, index string) (string, error) {
	if p.provider == nil {
		return "", nil
	}
	resolver, ok := p.provider.(internalIndexOwnerResolver)
	if !ok {
		return "", nil
	}
	return resolver.ResolveTableForIndex(ctx, Dialect(dialect), schema, index)
}

// LoadInboundForeignKeys forwards the optional standalone DROP INDEX
// parent-side directory seam; a provider without it leaves the directory
// unread rather than proving it empty (issue #88 F04).
func (p publicMetadataProvider) LoadInboundForeignKeys(ctx context.Context, dialect spec.Dialect, schema, table string) ([]spec.InboundForeignKey, error) {
	if p.provider == nil {
		return nil, nil
	}
	loader, ok := p.provider.(interface {
		LoadInboundForeignKeys(context.Context, Dialect, string, string) ([]InboundForeignKey, error)
	})
	if !ok {
		return nil, nil
	}
	return loader.LoadInboundForeignKeys(ctx, Dialect(dialect), schema, table)
}

func (p publicMetadataProvider) LoadPlanEstimate(ctx context.Context, statement spec.Statement) (*spec.ImpactEstimate, error) {
	if p.provider == nil {
		return nil, nil
	}
	provider, ok := p.provider.(PlanEstimateProvider)
	if !ok {
		return nil, nil
	}
	estimate, err := provider.LoadPlanEstimate(ctx, statement)
	if err != nil {
		return nil, err
	}
	if estimate == nil {
		return nil, nil
	}
	cloned := *estimate
	cloned.EstimatedRows = cloneInt64Ptr(estimate.EstimatedRows)
	cloned.EstimatedRatio = cloneFloat64Ptr(estimate.EstimatedRatio)
	cloned.ReasonCodes = append([]string(nil), estimate.ReasonCodes...)
	cloned.Notes = append([]string(nil), estimate.Notes...)
	return &cloned, nil
}

// PlacementPolicyProvider optionally supplies the TiDB placement-policy
// catalog a metadata-aware audit binds against (issue #99 T20).
type PlacementPolicyProvider interface {
	LoadPlacementPolicies(ctx context.Context, dialect Dialect) (map[string]*PlacementPolicyFact, error)
}

func (p publicMetadataProvider) LoadPlacementPolicies(ctx context.Context, dialect spec.Dialect) (map[string]*spec.PlacementPolicyFact, error) {
	if p.provider == nil {
		return nil, nil
	}
	loader, ok := p.provider.(PlacementPolicyProvider)
	if !ok {
		return nil, nil
	}
	return loader.LoadPlacementPolicies(ctx, Dialect(dialect))
}

// MySQLResourceGroupFactsProvider optionally supplies the T24/#103
// ordinary-client premise bundle — read-only variables, effective
// grants, bound-group occupancy, and the feature-positive probe — for
// the audited connection's own identity (T24/#103).
type MySQLResourceGroupFactsProvider interface {
	LoadMySQLResourceGroupFacts(ctx context.Context, dialect Dialect) (*InstanceFacts, error)
}

func (p publicMetadataProvider) LoadMySQLResourceGroupFacts(ctx context.Context, dialect spec.Dialect) (*spec.InstanceFacts, error) {
	if p.provider == nil {
		return nil, nil
	}
	loader, ok := p.provider.(MySQLResourceGroupFactsProvider)
	if !ok {
		return nil, nil
	}
	loaded, err := loader.LoadMySQLResourceGroupFacts(ctx, Dialect(dialect))
	if err != nil {
		return nil, err
	}
	return cloneInstanceFacts(loaded), nil
}

// MySQLServerDropPrivilegeProvider optionally supplies the DROP SERVER
// privilege observation — the verbatim CURRENT_USER() account and the
// SHOW GRANTS FOR CURRENT_USER() lines read on one provider connection
// (T26-SERVER-DROP-EXECUTION-01). The application invokes it at most
// once per request, only under PrivilegeAuditModeObservedAccountNewSession
// and only while the batch names an audited identifier-form DROP
// SERVER. A nil return means the observation never ran; errors
// propagate — a failed read is never degraded into an unproven grant.
type MySQLServerDropPrivilegeProvider interface {
	LoadMySQLServerDropPrivilege(ctx context.Context, dialect Dialect) (*MySQLServerDropPrivilegeObservation, error)
}

func (p publicMetadataProvider) LoadMySQLServerDropPrivilege(ctx context.Context, dialect spec.Dialect) (*spec.MySQLServerDropPrivilegeObservation, error) {
	if p.provider == nil {
		return nil, nil
	}
	loader, ok := p.provider.(MySQLServerDropPrivilegeProvider)
	if !ok {
		return nil, nil
	}
	observation, err := loader.LoadMySQLServerDropPrivilege(ctx, Dialect(dialect))
	if err != nil {
		return nil, err
	}
	return cloneServerDropPrivilegeObservation(observation), nil
}

// cloneServerDropPrivilegeObservation keeps the caller-owned
// observation from aliasing into request-level evidence — the grant
// lines are the only mutable member.
func cloneServerDropPrivilegeObservation(in *spec.MySQLServerDropPrivilegeObservation) *spec.MySQLServerDropPrivilegeObservation {
	if in == nil {
		return nil
	}
	out := *in
	out.GrantLines = append([]string(nil), in.GrantLines...)
	return &out
}

func (p publicMetadataProvider) ResolveObject(ctx context.Context, dialect spec.Dialect, request spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error) {
	if p.provider == nil {
		return &spec.ObjectSnapshot{
			Schema: request.Schema,
			Type:   request.Type,
			Name:   request.Name,
			Status: spec.MetadataStatusUnavailable,
		}, nil
	}
	type objectResolver interface {
		ResolveObject(context.Context, spec.Dialect, spec.ObjectLookupRequest) (*spec.ObjectSnapshot, error)
	}
	resolver, ok := p.provider.(objectResolver)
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
