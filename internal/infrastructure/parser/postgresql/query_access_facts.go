package postgresql

// QueryAccessFacts is the intermediate result from PostgreSQL query access extraction.
// The application layer converts this to the domain Result.
type QueryAccessFacts struct {
	ReadClassification            string
	Relations                     []RelationFacts
	ColumnReferences              []ColumnRefFacts
	Outputs                       []OutputFacts
	IncompleteOutputLineage       bool
	Unresolved                    []UnresolvedFacts
	ExactCountIntegerOneStatement bool
	// ReasonCodes are bounded machine identifiers for unproven effects.
	// Never SQL text, operator/function/cast names, OIDs, or literals.
	ReasonCodes []string
	// EffectCandidates are internal, untrusted effect facts for future catalog
	// identity resolution. They must not be copied into domain.Result or public JSON.
	EffectCandidates []EffectCandidate
}

// RelationFacts describes a relation reference extracted from the AST.
type RelationFacts struct {
	Schema string
	Name   string
	Alias  string
	Kind   string
}

// ColumnRefFacts describes a column reference with usage contexts.
type ColumnRefFacts struct {
	Schema  string
	Table   string
	Column  string
	Usages  []string
	QualRef string
}

// OutputFacts describes an output column with source lineage.
type OutputFacts struct {
	Name    string
	Sources []string
}

// UnresolvedFacts describes a reference that could not be resolved.
type UnresolvedFacts struct {
	Reference string
	Reason    string
}

// EffectCandidateKind is a bounded kind for internal effect candidates.
type EffectCandidateKind string

const (
	// EffectCandidateOperator is an A_Expr (comparison/arithmetic/etc.) effect.
	EffectCandidateOperator EffectCandidateKind = "operator"
	// EffectCandidateFunction is a FuncCall / table-function / function-like effect.
	// Aggregates use the same kind with IsAggregate=true.
	EffectCandidateFunction EffectCandidateKind = "function"
	// EffectCandidateCast is a TypeCast effect.
	EffectCandidateCast EffectCandidateKind = "cast"
)

// OperandKindHint is a structural operand/argument clue for later type resolution.
// It never carries literal values, SQL text, or OIDs.
type OperandKindHint string

const (
	OperandKindColumn     OperandKindHint = "column"
	OperandKindConst      OperandKindHint = "const"
	OperandKindIntegerOne OperandKindHint = "integer_one"
	OperandKindParam      OperandKindHint = "param"
	OperandKindStar       OperandKindHint = "star"
	OperandKindExpr       OperandKindHint = "expr"
	OperandKindSubquery   OperandKindHint = "subquery"
	OperandKindUnknown    OperandKindHint = "unknown"
)

// OperandColumnRef records the provenance of a resolved column operand.
// Only populated for base_table bindings; CTE/derived columns are omitted (fail-closed).
type OperandColumnRef struct {
	Schema string
	Table  string
	Column string
}

// EffectCandidate is an internal, untrusted effect fact for future catalog
// identity resolution. It is NOT a trust root and must never appear on
// domain.Result, reason codes, or SDK/CLI/HTTP JSON.
//
// NamePath / TargetTypePath are internal spelling facts for the resolver only;
// public outputs must continue to use only bounded unproven_* reason codes.
type EffectCandidate struct {
	Kind                 EffectCandidateKind
	Ordinal              int
	NamePath             []string
	ExplicitSchema       bool
	Arity                int
	OperandKinds         []OperandKindHint
	OperandColumnRefs    []OperandColumnRef
	IsAggregate          bool
	HasWindow            bool
	HasFilter            bool
	HasDistinct          bool `json:"-"`
	HasAggOrder          bool `json:"-"`
	HasWithinGroup       bool `json:"-"`
	HasFrame             bool `json:"-"`
	TargetTypePath       []string
	ParserClassification string
}
