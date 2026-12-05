// Package spec defines normalized statement specifications for rule evaluation.
package spec

// Kind identifies the normalized statement family.
type Kind string

const (
	KindUnknown Kind = "unknown"
	KindDDL     Kind = "ddl"
	KindDML     Kind = "dml"
)

// String returns the string form of the statement kind.
func (k Kind) String() string {
	return string(k)
}

// Dialect identifies the SQL dialect the statement belongs to.
type Dialect string

const (
	DialectUnknown    Dialect = "unknown"
	DialectMySQL      Dialect = "mysql"
	DialectTiDB       Dialect = "tidb"
	DialectPostgreSQL Dialect = "postgresql"
)

// String returns the string form of the dialect.
func (d Dialect) String() string {
	return string(d)
}

// StatementExtractor converts one parser-owned statement into the parser-neutral domain model.
type StatementExtractor interface {
	Extract(dialect Dialect, rawSQL string) (Statement, error)
}

// Statement is the normalized domain input for rule evaluation.
type Statement struct {
	Kind             Kind                `json:"kind"`
	Dialect          Dialect             `json:"dialect"`
	RawSQL           string              `json:"raw_sql"`
	NormalizedSQL    string              `json:"normalized_sql,omitempty"`
	Warnings         []string            `json:"warnings,omitempty"`
	File             string              `json:"file,omitempty"`
	Line             int                 `json:"line,omitempty"`
	Column           int                 `json:"column,omitempty"`
	Metadata         *Metadata           `json:"metadata,omitempty"`
	DDL              *DDL                `json:"ddl,omitempty"`
	DML              *DML                `json:"dml,omitempty"`
	Unsupported      *UnsupportedDetail  `json:"unsupported,omitempty"`
	ResourceLimit    *AuditResourceLimit `json:"-"`
	PGSessionControl *PGSessionControl   `json:"-"`
}

// PGSessionControl classifies a recognized PostgreSQL transaction-control or
// session-parameter statement (BEGIN/COMMIT/ROLLBACK/SAVEPOINT/SET/RESET) so
// ordered prospective-state and constraint-metadata passes know whether prior
// table/column facts stay valid without emitting any public JSON fields.
type PGSessionControl struct {
	PreservesProspectiveState bool
	ContaminatesSearchPath    bool
}

type AuditResourceLimit struct {
	Limit    int
	Consumed int
}

// SensitiveSQL reports whether the statement's authored SQL text carries
// a family whose literal payloads must never surface in serialized
// output — currently the SERVER connection options and the SRS
// DEFINITION/DESCRIPTION free-text attributes (T26/#105).
func (s Statement) SensitiveSQL() bool {
	return s.DDL != nil && (s.DDL.Server != nil || s.DDL.SpatialReference != nil)
}

// PublicSQL returns the statement text safe for every serialized output
// field — verbatim for ordinary statements, the declaration's
// fixed-shape redacted rendering for sensitive families. Internal
// semantic state (RawSQL, the typed declaration) is untouched; only the
// public representation changes.
func (s Statement) PublicSQL() string {
	if s.DDL != nil {
		if s.DDL.Server != nil {
			return s.DDL.Server.PublicSQL()
		}
		if s.DDL.SpatialReference != nil {
			return s.DDL.SpatialReference.PublicSQL()
		}
	}
	return s.RawSQL
}

// PublicNormalizedSQL is the PublicSQL contract applied to the
// normalized field: sensitive families render the same fixed shape so
// neither field can carry a payload the other suppresses.
func (s Statement) PublicNormalizedSQL() string {
	if s.SensitiveSQL() {
		return s.PublicSQL()
	}
	return s.NormalizedSQL
}

const (
	AuditResourceLimitFeature = "audit.resource_limit"
	AuditResourceLimitReason  = "ordered-state statement budget exhausted"
)

// UnsupportedDetail captures one parser-recognized but unsupported statement or feature.
type UnsupportedDetail struct {
	Index    int            `json:"index,omitempty"`
	File     string         `json:"file,omitempty"`
	Line     int            `json:"line,omitempty"`
	Column   int            `json:"column,omitempty"`
	Feature  string         `json:"feature"`
	SQL      string         `json:"sql,omitempty"`
	Reason   string         `json:"reason"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

const (
	// DiagnosticParserError classifies a statement the dialect parser could not parse.
	DiagnosticParserError = "parser_error"

	// UnsupportedVendorBoundaryReason describes a statement or aspect the shared
	// parser accepts but the selected dialect does not support as a product
	// feature. Bounded fixed text; never carries raw SQL or parser internals.
	UnsupportedVendorBoundaryReason = "parsed by the shared parser but outside the supported statement surface for this dialect"
	// UnsupportedUnauditedReason describes a statement or aspect that parses
	// but has no audited semantics yet. Bounded fixed text.
	UnsupportedUnauditedReason = "parsed by the shared parser but not covered by audited semantics"
)

// Diagnostic carries safe, structured evidence about unaudited or unsupported outcomes.
type Diagnostic struct {
	Classification string `json:"classification"`
	Reason         string `json:"reason"`
	ActionHint     string `json:"action_hint"`
	Audited        bool   `json:"audited"`
	Dialect        string `json:"dialect,omitempty"`
	GuidanceCode   string `json:"guidance_code,omitempty"`
	EvidenceRef    string `json:"evidence_ref,omitempty"`
	File           string `json:"file,omitempty"`
	Line           int    `json:"line,omitempty"`
	Column         int    `json:"column,omitempty"`
}
