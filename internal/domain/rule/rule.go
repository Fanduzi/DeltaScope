// Package rule defines domain findings and rule-engine types.
package rule

import (
	"errors"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// Level describes how severe a finding is.
type Level string

const (
	LevelBlocker Level = "blocker"
	LevelWarning Level = "warning"
	LevelNotice  Level = "notice"
)

// ExplanationMetadata describes how metadata availability affected a finding explanation.
type ExplanationMetadata struct {
	Status string `json:"status,omitempty"`
	Note   string `json:"note,omitempty"`
}

// FindingExplanation captures additive explanation data for one finding.
type FindingExplanation struct {
	Summary    string               `json:"summary,omitempty"`
	Why        string               `json:"why,omitempty"`
	Risk       string               `json:"risk,omitempty"`
	Suggestion string               `json:"suggestion,omitempty"`
	Metadata   *ExplanationMetadata `json:"metadata,omitempty"`
}

// Finding is the domain result produced by a rule.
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

// Location identifies a source span when available.
type Location struct {
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"`
}

// ChildLocation translates a position expressed in the parent's RawSQL
// coordinates into file space using the parent's own origin — routine
// body members and other nested authored text anchor through it (T28).
func ChildLocation(parent spec.Statement, line, column int) *Location {
	if line <= 0 && column <= 0 {
		return nil
	}
	loc := &Location{File: parent.File, Line: line + parent.Line - 1, Column: column}
	if line == 1 {
		loc.Column += parent.Column - 1
	}
	return loc
}

// SkipReason describes why a loaded rule did not apply to a statement.
type SkipReason string

const (
	// SkipReasonDialectMismatch indicates the rule targets a different dialect.
	SkipReasonDialectMismatch SkipReason = "dialect_mismatch"
)

// SkippedRule records one loaded rule that did not apply to a specific statement.
type SkippedRule struct {
	RuleID string     `json:"rule_id"`
	Reason SkipReason `json:"reason"`
}

// EvidenceGap records one enabled, applicable rule that could not verify a
// statement because required metadata facts were unavailable. Gaps are not
// findings: they never raise severity counters, but they lower coverage to
// unverified and hold a review floor on the verdict. RequiredFacts is a
// bounded, machine-readable list of fixed fact identifiers — never SQL text,
// credentials, provider errors, or arbitrary expressions.
type EvidenceGap struct {
	RuleID        string   `json:"rule_id"`
	ReasonCode    string   `json:"reason_code"`
	RequiredFacts []string `json:"required_facts,omitempty"`
}

// EvidenceReporter is an optional StatementRule extension: after AppliesTo
// confirms a rule is enabled and applicable, EvidenceGaps reports which
// declared metadata facts were missing. Rules that never need external facts
// do not implement it. Returning gaps does not suppress Evaluate; a rule may
// still emit findings for facts that are present.
type EvidenceReporter interface {
	EvidenceGaps(statement spec.Statement) []EvidenceGap
}

// StatementEvaluation holds the result of evaluating all statement rules against one statement.
type StatementEvaluation struct {
	Findings       []Finding     `json:"findings,omitempty"`
	EvidenceGaps   []EvidenceGap `json:"evidence_gaps,omitempty"`
	Skipped        []SkippedRule `json:"skipped,omitempty"`
	AppliedRuleIDs []string      `json:"-"` // all rules where AppliesTo() returned true
}

var (
	// ErrEmptyRuleID indicates a rule was registered without an ID.
	ErrEmptyRuleID = errors.New("rule ID must not be empty")
	// ErrDuplicateRuleID indicates a rule ID was registered more than once.
	ErrDuplicateRuleID = errors.New("duplicate rule ID")
	// ErrRuleIDMismatch indicates a rule emitted a finding with a conflicting rule ID.
	ErrRuleIDMismatch = errors.New("finding rule ID does not match registered rule ID")
)
