// Package report defines audit results, summaries, and verdict aggregation.
package report

import (
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// Verdict describes the final audit outcome.
type Verdict string

const (
	VerdictPass   Verdict = "pass"
	VerdictReview Verdict = "review"
	VerdictReject Verdict = "reject"
)

// Explanation captures additive human- and machine-readable context for a result.
type Explanation struct {
	Summary string   `json:"summary,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// CoverageStatus classifies how completely an audit covered a statement or the
// aggregate result. Coverage is a capability fact: it is independent of whether
// policy rules produced findings.
type CoverageStatus string

const (
	// CoverageComplete means every parsed aspect of the statement/result had
	// audited semantics available.
	CoverageComplete CoverageStatus = "complete"
	// CoverageUnverified means coverage could not be verified because required
	// evidence (metadata, version) was missing. Reserved for issue #83.
	CoverageUnverified CoverageStatus = "unverified"
	// CoverageIncomplete means at least one parsed aspect was recognized but
	// not covered by audited semantics, or the input could not be fully parsed.
	CoverageIncomplete CoverageStatus = "incomplete"
)

// Coverage records the audit-completeness state for one result scope.
type Coverage struct {
	Status CoverageStatus `json:"status"`
}

// ImpactSource mirrors the shared DML impact source contract on report outputs.
type ImpactSource = spec.ImpactSource

// ImpactRisk mirrors the shared DML impact risk contract on report outputs.
type ImpactRisk = spec.ImpactRisk

// ImpactConfidence mirrors the shared DML impact confidence contract on report outputs.
type ImpactConfidence = spec.ImpactConfidence

const (
	ImpactSourceShape    = spec.ImpactSourceShape
	ImpactSourceMetadata = spec.ImpactSourceMetadata
	ImpactSourcePlan     = spec.ImpactSourcePlan

	ImpactRiskLow     = spec.ImpactRiskLow
	ImpactRiskMedium  = spec.ImpactRiskMedium
	ImpactRiskHigh    = spec.ImpactRiskHigh
	ImpactRiskUnknown = spec.ImpactRiskUnknown

	ImpactConfidenceLow    = spec.ImpactConfidenceLow
	ImpactConfidenceMedium = spec.ImpactConfidenceMedium
	ImpactConfidenceHigh   = spec.ImpactConfidenceHigh
)

// Impact captures the additive statement-level DML impact estimate exposed on results.
type Impact struct {
	EstimatedRows  *int64           `json:"estimated_rows,omitempty"`
	EstimatedRatio *float64         `json:"estimated_ratio,omitempty"`
	RiskLevel      ImpactRisk       `json:"risk_level,omitempty"`
	Confidence     ImpactConfidence `json:"confidence,omitempty"`
	Source         ImpactSource     `json:"source,omitempty"`
	ReasonCodes    []string         `json:"reason_codes,omitempty"`
	Notes          []string         `json:"notes,omitempty"`
}

// SuppressedFinding records one statement-level finding suppressed by a valid
// inline SQL comment directive (-- deltascope:ignore). Line is the 1-based
// source line number of the authorizing directive.
type SuppressedFinding struct {
	RuleID  string     `json:"rule_id"`
	Level   rule.Level `json:"level"`
	Message string     `json:"message"`
	Reason  string     `json:"reason"`
	File    string     `json:"file,omitempty"`
	Line    int        `json:"line,omitempty"`
}

// RejectedSuppression records one inline suppression directive that was not applied.
// Message always uses bounded fixed text and never echoes raw SQL or raw comments.
type RejectedSuppression struct {
	RuleID  string `json:"rule_id,omitempty"`
	Status  string `json:"status"`
	Message string `json:"message"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
}

// StatementResult stores findings for a single SQL statement.
type StatementResult struct {
	Index                int                   `json:"index"`
	Kind                 string                `json:"kind"`
	File                 string                `json:"file,omitempty"`
	Line                 int                   `json:"line,omitempty"`
	Column               int                   `json:"column,omitempty"`
	RawSQL               string                `json:"raw_sql,omitempty"`
	NormalizedSQL        string                `json:"normalized_sql,omitempty"`
	Findings             []rule.Finding        `json:"findings,omitempty"`
	SuppressedFindings   []SuppressedFinding   `json:"suppressed_findings,omitempty"`
	RejectedSuppressions []RejectedSuppression `json:"rejected_suppressions,omitempty"`
	EvidenceGaps         []rule.EvidenceGap    `json:"evidence_gaps,omitempty"`
	Impact               *Impact               `json:"impact,omitempty"`
	Coverage             Coverage              `json:"coverage"`
	Explanation          *Explanation          `json:"explanation,omitempty"`
}

// RuleSummary captures rule applicability statistics across the full audit.
type RuleSummary struct {
	Loaded         int                `json:"loaded"`
	Applicable     int                `json:"applicable"`
	Skipped        []rule.SkippedRule `json:"skipped,omitempty"`
	AppliedRuleIDs []string           `json:"-"`
}

// Summary captures high-level counts for the full audit result.
type Summary struct {
	Statements int `json:"statements"`
	Blockers   int `json:"blockers"`
	Warnings   int `json:"warnings"`
	Notices    int `json:"notices"`
	Suppressed int `json:"suppressed,omitempty"`
}

// FileSummary describes the audit outcome for one source file.
type FileSummary struct {
	Path       string   `json:"path"`
	Verdict    Verdict  `json:"verdict"`
	Coverage   Coverage `json:"coverage"`
	Summary    Summary  `json:"summary"`
	ParseError bool     `json:"parse_error,omitempty"`
}

// Result is the aggregated audit output.
type Result struct {
	Verdict              Verdict                  `json:"verdict"`
	Coverage             Coverage                 `json:"coverage"`
	Summary              Summary                  `json:"summary"`
	Files                []FileSummary            `json:"files,omitempty"`
	Statements           []StatementResult        `json:"statements,omitempty"`
	GlobalFindings       []rule.Finding           `json:"global_findings,omitempty"`
	Unsupported          []spec.UnsupportedDetail `json:"unsupported,omitempty"`
	RejectedSuppressions []RejectedSuppression    `json:"rejected_suppressions,omitempty"`
	Explanation          *Explanation             `json:"explanation,omitempty"`
	RuleSummary          *RuleSummary             `json:"rule_summary,omitempty"`
	Diagnostics          []spec.Diagnostic        `json:"diagnostics,omitempty"`
	// Version records the resolved product/version identity (canonical
	// MAJOR.MINOR.PATCH) when one was established by an explicit
	// target_version or a live observed banner. It stays nil when no
	// verified version fact exists; raw server banners never project here.
	Version *spec.VersionIdentity `json:"version,omitempty"`
}

// Aggregate builds a final Result from statement and global findings.
func Aggregate(statements []StatementResult, findings []rule.Finding) Result {
	result := Result{
		Coverage:       Coverage{Status: CoverageComplete},
		Statements:     append([]StatementResult(nil), statements...),
		GlobalFindings: findings,
		Summary: Summary{
			Statements: len(statements),
		},
	}

	for i := range result.Statements {
		switch result.Statements[i].Coverage.Status {
		case CoverageIncomplete:
			result.Coverage.Status = CoverageIncomplete
		case CoverageUnverified:
			if result.Coverage.Status != CoverageIncomplete {
				result.Coverage.Status = CoverageUnverified
			}
		}
	}

	allFindings := make([]rule.Finding, 0, len(findings))
	for i := range result.Statements {
		allFindings = append(allFindings, result.Statements[i].Findings...)
		result.Summary.Suppressed += len(result.Statements[i].SuppressedFindings)
		if result.Statements[i].Explanation == nil {
			result.Statements[i].Explanation = buildStatementExplanation(result.Statements[i])
		}
	}
	allFindings = append(allFindings, findings...)

	hasEvidenceGaps := false
	for i := range result.Statements {
		if len(result.Statements[i].EvidenceGaps) > 0 {
			hasEvidenceGaps = true
			break
		}
	}

	for _, finding := range allFindings {
		switch finding.Level {
		case rule.LevelBlocker:
			result.Summary.Blockers++
		case rule.LevelWarning:
			result.Summary.Warnings++
		case rule.LevelNotice:
			result.Summary.Notices++
		}
	}

	switch {
	case result.Summary.Blockers > 0:
		result.Verdict = VerdictReject
	case result.Summary.Warnings > 0 || hasEvidenceGaps:
		// Evidence gaps hold a review floor but never override a proven blocker.
		result.Verdict = VerdictReview
	default:
		result.Verdict = VerdictPass
	}

	result.Explanation = buildResultExplanation(result)
	return result
}

func buildStatementExplanation(statement StatementResult) *Explanation {
	if len(statement.Findings) == 0 {
		return nil
	}
	return &Explanation{
		Summary: fmt.Sprintf("Statement %d has %d finding(s)", statement.Index+1, len(statement.Findings)),
		Reasons: collectFindingMessages(statement.Findings),
	}
}

func buildResultExplanation(result Result) *Explanation {
	findings := make([]rule.Finding, 0, len(result.GlobalFindings))
	for _, statement := range result.Statements {
		findings = append(findings, statement.Findings...)
	}
	findings = append(findings, result.GlobalFindings...)
	if len(findings) == 0 {
		return nil
	}
	return &Explanation{
		Summary: fmt.Sprintf("Audit produced %d finding(s) across %d statement(s)", len(findings), result.Summary.Statements),
		Reasons: collectFindingMessages(findings),
	}
}

func collectFindingMessages(findings []rule.Finding) []string {
	if len(findings) == 0 {
		return nil
	}
	reasons := make([]string, 0, len(findings))
	for _, finding := range findings {
		message := strings.TrimSpace(finding.Message)
		if message == "" {
			continue
		}
		reasons = append(reasons, message)
	}
	if len(reasons) == 0 {
		return nil
	}
	return reasons
}
