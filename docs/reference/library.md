# Go Library Reference

`pkg/deltascope` is the stable public Go API for embedding DeltaScope in tools, agents, and CI pipelines. It wraps the same audit engine used by the CLI and the HTTP service, so the same SQL, dialect, and config produce the same findings regardless of which surface you use.

## Import

```go
import "github.com/Fanduzi/DeltaScope/pkg/deltascope"
```

---

## Audit Function

```go
func Audit(ctx context.Context, request Request) (Result, error)
```

`Audit` is the single entry point for all audit operations. It parses, extracts, optionally enriches with metadata, and evaluates the SQL against the active policy, returning a structured `Result`.

---

## Request

```go
type Request struct {
    SQL                string
    Dialect            Dialect
    ConfigPath         string
    Preset             string
    Schema             string
    MetadataProvider   MetadataProvider
    TargetVersion      string
    DeploymentEvidence *DeploymentEvidence
    TargetIdentity     string
    PrivilegeAuditMode PrivilegeAuditMode
    MigrationFormat    MigrationFormat
}
```

| Field | Required | Description |
|-------|----------|-------------|
| `SQL` | Yes | One or more SQL statements to audit. |
| `Dialect` | No | `DialectMySQL`, `DialectTiDB`, `DialectPostgreSQL`, or `DialectClickHouse`. Defaults to `DialectMySQL` when the zero value (`""`) is provided. PostgreSQL requests require a PG-capable build. Starting with the `v0.17.0` public release line, the supported macOS and Linux main archives are PG-capable, so PostgreSQL offline API usage follows the same main product path as MySQL and TiDB. |
| `ConfigPath` | No | Path to a YAML policy config file. The selected preset supplies the baseline policy. |
| `Preset` | No | `safety`, `standard`, or `strict`. Empty uses the config file's preset when set, otherwise `strict` (Default Policy). |
| `Schema` | No | Default schema name used to resolve unqualified table references during metadata enrichment. |
| `MetadataProvider` | No | Supplies live instance facts and table snapshots. When `nil`, the audit runs in offline mode. |
| `TargetVersion` | No | Target Database Version in `[v]MAJOR.MINOR.PATCH` form. Supplies the offline version fact or constrains the observed version when a metadata provider is attached. |
| `DeploymentEvidence` | No | Caller-supplied MySQL resource-group facts with source, product, version, and target anchors. Facts apply only when those anchors bind to the audit target. |
| `TargetIdentity` | No | Non-secret target identity used to bind deployment evidence when the provider has no observed `@@server_uuid`. |
| `PrivilegeAuditMode` | No | `PrivilegeAuditModeObservedAccountNewSession` conditionally audits MySQL `DROP SERVER` against the provider's observed account and direct grant for a prospective new session. The zero value uses the default path, which leaves the privilege premise unresolved. |
| `MigrationFormat` | No | `MigrationFormatAuto` (default when empty), `MigrationFormatNone`, `MigrationFormatGoose`, or `MigrationFormatDbmate`. Projects single-file Goose (`-- +goose Up`/`Down`, `StatementBegin..StatementEnd`) or dbmate (`-- migrate:up`/`down`) migrations while preserving exact 1-based physical line numbers. |

---

## Result Types

### Result

```go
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
    Version              *VersionIdentity      `json:"version,omitempty"`
}
```

`Coverage.Status` is `complete`, `unverified` when enabled checks have unresolved Audit Evidence Gaps, or `incomplete` when statements or features fall outside audited semantics or fail to parse. `RejectedSuppressions` records rejected Inline Suppression directives at the result scope. `Version` carries the resolved Version Identity when available.

`Summary` describes only statements that reached normal rule evaluation. `Summary.Suppressed` counts findings removed by valid Inline Suppression directives. When another bounded statement fails parsing, `Audit` returns the partial `Result` with a non-nil error and retains the audited sibling statements. Verdict is floored to `review` in that case. Each `Diagnostic` may include optional 1-based `line` and `column` for a parser-failed statement. Diagnostics exclude raw SQL and parser internals.

### Summary

```go
type Summary struct {
    Statements int `json:"statements"`
    Blockers   int `json:"blockers"`
    Warnings   int `json:"warnings"`
    Notices    int `json:"notices"`
    Suppressed int `json:"suppressed,omitempty"`
}
```

### StatementResult

```go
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
```

| Field | Description |
|-------|-------------|
| `Index` | 0-based position of this statement in the input. |
| `Kind` | Normalized statement family, currently `ddl` or `dml`. |
| `RawSQL` | Original SQL text of this statement. |
| `NormalizedSQL` | Whitespace-normalized form of the SQL; may be empty. |
| `Findings` | Rule findings for this statement. May be omitted from JSON when empty. |
| `SuppressedFindings` | Findings removed by valid Inline Suppression directives, with the audited reason and source line when available. |
| `RejectedSuppressions` | Inline Suppression directives rejected for this statement, with status and message. |
| `EvidenceGaps` | Audit Evidence Gaps for enabled, applicable rules, with reason codes and required facts when available. |
| `Coverage` | Coverage status for this statement. |
| `Explanation` | Optional shared explanation for the statement-level result. The built-in audit flow populates it whenever the statement produces one or more findings. |
| `Impact` | Optional conservative DML impact estimate for `UPDATE` and `DELETE` statements. |

### DML Impact Estimation

When DeltaScope audits `UPDATE` or `DELETE`, it may add an `impact` object to each statement result. The object is conservative by design and reports `estimated_rows`, `estimated_ratio`, `risk_level`, `confidence`, `source`, `reason_codes`, and optional `notes`.

```json
{
  "raw_sql": "DELETE FROM users WHERE id = 42",
  "impact": {
    "estimated_rows": 1,
    "estimated_ratio": 0.0001,
    "risk_level": "low",
    "confidence": "high",
    "source": "metadata",
    "reason_codes": ["pk_equality"],
    "notes": ["refined with table statistics"]
  }
}
```

Offline mode uses SQL shape only. MySQL, TiDB, and PostgreSQL share the bounded single-table `id =` literal/parameter equality heuristic; PostgreSQL `$1` placeholders are supported. Non-equality, `OR`, range, and unrecognized-column predicates remain unknown, while a missing `WHERE` remains a full-table estimate. Metadata-aware mode may refine the estimate with read-only table statistics. For PostgreSQL, `UPDATE` and `DELETE` estimates may be further refined via a read-only `EXPLAIN` query against the PostgreSQL planner; its `source` remains `plan` and overrides the shape estimate. `INSERT` does not trigger planner estimation. DeltaScope does not execute the DML and does not run `EXPLAIN ANALYZE`. The payload itself is attached in the audit flow before rule evaluation.

### DML RETURNING Dialect Fact

DML statements carry an additive boolean JSON field `has_returning`. It is parser-derived and set only when the parsed statement has a real `RETURNING` clause (`INSERT`, `UPDATE`, or single-table `DELETE`). DeltaScope projects only the clause-presence boolean; it does not project returned column names, expressions, aliases, or parser subtrees. On the MySQL dialect, a parsed `RETURNING` emits the global `dialect.mysql.returning.unsupported.notice` finding; TiDB dialect accepts `RETURNING` and emits no dialect notice.

### Impact

```go
type Impact struct {
    EstimatedRows  *int64            `json:"estimated_rows,omitempty"`
    EstimatedRatio *float64          `json:"estimated_ratio,omitempty"`
    RiskLevel      ImpactRisk        `json:"risk_level,omitempty"`
    Confidence     ImpactConfidence  `json:"confidence,omitempty"`
    Source         ImpactSource      `json:"source,omitempty"`
    ReasonCodes    []string          `json:"reason_codes,omitempty"`
    Notes          []string          `json:"notes,omitempty"`
}
```

| Field | Description |
|-------|-------------|
| `EstimatedRows` | Conservative estimated affected-row count when DeltaScope can derive one. |
| `EstimatedRatio` | Conservative estimated affected-row ratio relative to the target table when DeltaScope can derive one. |
| `RiskLevel` | `ImpactRiskLow`, `ImpactRiskMedium`, `ImpactRiskHigh`, or `ImpactRiskUnknown`. |
| `Confidence` | `ImpactConfidenceLow`, `ImpactConfidenceMedium`, or `ImpactConfidenceHigh`. |
| `Source` | Estimate origin, typically SQL shape only or metadata-refined output. |
| `ReasonCodes` | Stable reason tokens that explain the estimate path, such as `pk_equality`. |
| `Notes` | Optional free-form notes that clarify refinements, caveats, or missing metadata. |

### Finding

```go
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
```

| Field | Description |
|-------|-------------|
| `RuleID` | Stable rule identifier, e.g. `dml.where.require`. |
| `Level` | `LevelBlocker`, `LevelWarning`, or `LevelNotice`. |
| `Message` | Human-readable description of the issue. |
| `StatementIndex` | 0-based index of the statement that produced this finding when that context is attached. |
| `StatementKind` | Kind of the statement that produced this finding when that context is attached. |
| `Location` | Source position in the original SQL text; `nil` when unavailable. |
| `Suggestion` | Recommended corrective action; empty string when not available. |
| `Metadata` | Additional key/value context specific to the rule; `nil` when not present. |
| `Explanation` | Optional structured explanation with `summary`, `why`, `risk`, `suggestion`, and metadata-availability notes. |

### Explanation

```go
type Explanation struct {
    Summary string   `json:"summary,omitempty"`
    Reasons []string `json:"reasons,omitempty"`
}
```

### FindingExplanation

```go
type FindingExplanation struct {
    Summary    string               `json:"summary,omitempty"`
    Why        string               `json:"why,omitempty"`
    Risk       string               `json:"risk,omitempty"`
    Suggestion string               `json:"suggestion,omitempty"`
    Metadata   *ExplanationMetadata `json:"metadata,omitempty"`
}
```

### ExplanationMetadata

```go
type ExplanationMetadata struct {
    Status string `json:"status,omitempty"`
    Note   string `json:"note,omitempty"`
}
```

### Location

```go
type Location struct {
    Line   int `json:"line,omitempty"`
    Column int `json:"column,omitempty"`
}
```

---

## Constants

### Dialect

```go
const (
    DialectMySQL      Dialect = "mysql"
    DialectTiDB       Dialect = "tidb"
    DialectPostgreSQL Dialect = "postgresql"
    DialectClickHouse Dialect = "clickhouse"
)
```

### MigrationFormat

```go
const (
    MigrationFormatAuto   MigrationFormat = "auto"
    MigrationFormatNone   MigrationFormat = "none"
    MigrationFormatGoose  MigrationFormat = "goose"
    MigrationFormatDbmate MigrationFormat = "dbmate"
)
```

### Verdict

```go
const (
    VerdictPass   Verdict = "pass"
    VerdictReview Verdict = "review"
    VerdictReject Verdict = "reject"
)
```

### ImpactSource

`ImpactSource`, `ImpactRisk`, and `ImpactConfidence` are aliases of the
shared impact types. Their constants assign directly to `ImpactEstimate`
fields returned by a custom `PlanEstimateProvider`.

```go
const (
    ImpactSourceShape    ImpactSource = "shape"
    ImpactSourceMetadata ImpactSource = "metadata"
    ImpactSourcePlan     ImpactSource = "plan"
)
```

### ImpactRisk

```go
const (
    ImpactRiskLow     ImpactRisk = "low"
    ImpactRiskMedium  ImpactRisk = "medium"
    ImpactRiskHigh    ImpactRisk = "high"
    ImpactRiskUnknown ImpactRisk = "unknown"
)
```

### ImpactConfidence

```go
const (
    ImpactConfidenceLow    ImpactConfidence = "low"
    ImpactConfidenceMedium ImpactConfidence = "medium"
    ImpactConfidenceHigh   ImpactConfidence = "high"
)
```

| Value | Meaning |
|-------|---------|
| `VerdictPass` | All statements passed with no blocker- or warning-level findings. Notice-only results also remain `pass`. A mixed result with any `parser_error` diagnostic is `review` instead of `pass`. |
| `VerdictReview` | One or more warnings were found and no blockers were found. Also the completeness floor when mixed input contains a parser-error diagnostic and aggregation would otherwise be `pass`. |
| `VerdictReject` | One or more blocker-level findings were found. |

### Level

```go
const (
    LevelBlocker Level = "blocker"
    LevelWarning Level = "warning"
    LevelNotice  Level = "notice"
)
```

---

## Usage Examples

### Basic Audit

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/Fanduzi/DeltaScope/pkg/deltascope"
)

func main() {
    result, err := deltascope.Audit(context.Background(), deltascope.Request{
        SQL:     "DELETE FROM users",
        Dialect: deltascope.DialectMySQL,
    })
    if err != nil {
        log.Fatal(err)
    }

    fmt.Println("Verdict:", result.Verdict)
    for _, stmt := range result.Statements {
        for _, f := range stmt.Findings {
            fmt.Printf("[%s] %s: %s\n", f.Level, f.RuleID, f.Message)
        }
    }
}
```

### With Custom Policy Config

```go
result, err := deltascope.Audit(ctx, deltascope.Request{
    SQL:        sql,
    Dialect:    deltascope.DialectMySQL,
    ConfigPath: "./deltascope.yaml",
})
if err != nil {
    log.Fatal(err)
}
```

### With Metadata Provider

```go
result, err := deltascope.Audit(ctx, deltascope.Request{
    SQL:              sql,
    Dialect:          deltascope.DialectMySQL,
    Schema:           "app",
    MetadataProvider: myProvider,
})
if err != nil {
    log.Fatal(err)
}
```

### With PostgreSQL Metadata Provider

```go
result, err := deltascope.Audit(ctx, deltascope.Request{
    SQL:              sql,
    Dialect:          deltascope.DialectPostgreSQL,
    Schema:           "public",
    MetadataProvider: myProvider,
})
if err != nil {
    log.Fatal(err)
}
```

> **Note:** PostgreSQL requests require a PG-capable build. Starting with the `v0.17.0` release line, the standard macOS and Linux archives include PostgreSQL support. When using the public Go library (`pkg/deltascope`), ensure your binary is built with the PostgreSQL metadata adapter dependency.

---

## MetadataProvider Interface

```go
type MetadataProvider interface {
    LoadInstanceFacts(ctx context.Context, dialect Dialect, schema string) (*InstanceFacts, error)
    LoadTableSnapshot(ctx context.Context, dialect Dialect, schema string, table string) (*TableSnapshot, error)
}
```

Implement `MetadataProvider` to supply live schema and instance facts from a database connection. Pass the implementation in `Request.MetadataProvider` to enable metadata-aware rules.

- `LoadInstanceFacts` is called once per audit request and returns server-level configuration values such as the default charset, InnoDB row format, and adaptive hash index setting (MySQL/TiDB). For PostgreSQL, instance facts are populated from `pg_catalog` and InnoDB-specific fields are not applicable.
- `LoadTableSnapshot` is called for each table referenced in the SQL and returns a normalized snapshot of the current table definition, including columns, indexes, and table options. For PostgreSQL, snapshots are built from `pg_catalog`, `pg_constraint`, and `pg_indexes`.

When `MetadataProvider` is `nil`, the audit runs offline using SQL-derived facts. Missing facts needed by enabled, applicable checks can produce Audit Evidence Gaps.

A provider can implement these optional interfaces to supply additional facts.

```go
type PlanEstimateProvider interface {
    LoadPlanEstimate(ctx context.Context, statement Statement) (*ImpactEstimate, error)
}

type PlacementPolicyProvider interface {
    LoadPlacementPolicies(ctx context.Context, dialect Dialect) (map[string]*PlacementPolicyFact, error)
}

type MySQLResourceGroupFactsProvider interface {
    LoadMySQLResourceGroupFacts(ctx context.Context, dialect Dialect) (*InstanceFacts, error)
}
```

- `PlanEstimateProvider` supplies planner-backed DML impact estimates.
- `PlacementPolicyProvider` supplies the TiDB placement-policy catalog.
- `MySQLResourceGroupFactsProvider` supplies MySQL resource-group facts observable on the provider connection, including configuration, grants, bound-group occupancy, and feature availability.

---

## Error Handling

`Audit` returns an error for input, configuration, or runtime failures. Parser errors and unsupported statements may also return a partial `Result`.

```go
result, err := deltascope.Audit(ctx, req)
if err != nil {
    // handle input/config errors — these are not audit findings
    log.Fatal("audit setup failed:", err)
}

// result.Verdict conveys the audit outcome
switch result.Verdict {
case deltascope.VerdictReject:
    os.Exit(1)
case deltascope.VerdictReview:
    // log warnings and proceed, or exit 1 depending on your policy
case deltascope.VerdictPass:
    // all clear
}
```

**Error conditions:**

| Condition | Cause |
|-----------|-------|
| Empty SQL | `Request.SQL` is an empty string |
| Unknown dialect | `Request.Dialect` is not `"mysql"`, `"tidb"`, `"postgresql"`, or `"clickhouse"` |
| Config load failure | `Request.ConfigPath` points to a file that cannot be read or contains invalid YAML |
| Invalid migration framing | `Request.MigrationFormat` is outside `auto`/`none`/`goose`/`dbmate`, or the input contains malformed migration directives |

These error conditions correspond to CLI exit code `2`. Runtime or internal failures correspond to exit code `3`.

Use `errors.Is` to identify the exported audit errors.

| Sentinel | Meaning |
|----------|---------|
| `ErrUnsupportedStatement` | The audit includes unsupported statements and returns a partial result. |
| `ErrInvalidPreset` | `Preset` is outside the built-in preset set. |
| `ErrPresetConflict` | `Preset` differs from the preset declared in the YAML policy config. |
| `ErrInvalidTargetVersion` | `TargetVersion` is outside the accepted `[v]MAJOR.MINOR.PATCH` syntax. |
| `ErrTargetVersionMismatch` | `TargetVersion` conflicts with the observed server version. |
| `ErrDialectProductMismatch` | The requested dialect conflicts with the observed server product. |
| `ErrInvalidPrivilegeMode` | `PrivilegeAuditMode` is outside the accepted mode set. |
| `ErrInvalidMigrationFormat` | `MigrationFormat` is outside `auto`, `none`, `goose`, or `dbmate`. |
| `ErrMalformedMigrationDirective` | The SQL input has unbalanced, out-of-order, unrecognized, mixed, or SQL-preceded migration directives. |

### Unsupported Statements and Partial Results

`Audit` can return a populated `Result` together with a non-nil error when the input contains statements DeltaScope cannot fully audit. The exported sentinel is:

```go
var ErrUnsupportedStatement = errors.New("deltascope audit includes unsupported statements")
```

When unsupported statements are present, `Audit` returns:

- a populated `Result` value (the return type is `Result`, not `*Result`) covering the statements it could audit, and
- a non-nil `error` that wraps `ErrUnsupportedStatement`.

Detect this case with `errors.Is` and still inspect the returned `Result`:

```go
result, err := deltascope.Audit(ctx, req)
if err != nil {
    if errors.Is(err, deltascope.ErrUnsupportedStatement) {
        // Partial result: result.Unsupported and result.Diagnostics describe
        // what was not audited; result.Statements still holds audited findings.
    } else {
        // Check result.Diagnostics for parser errors and any audited siblings.
        return err
    }
}
// use result as usual
```

`Result.Unsupported` carries an `UnsupportedDetail` for each reported unsupported statement or feature. `Result.Diagnostics` carries structured `Diagnostic` entries for parser errors and unsupported statements. A non-nil parser error still retains audited sibling statements in `Result.Statements`.

---

## Query Access

```go
func AnalyzeQueryAccess(ctx context.Context, req QueryAccessRequest) (*QueryAccessResult, error)
func NewOnlineQueryAccessSessionFromConn(ctx context.Context, conn *sql.Conn) (*OnlineQueryAccessSession, error)
func AnalyzeOnlineQueryAccessWithSession(ctx context.Context, session *OnlineQueryAccessSession, req QueryAccessRequest) (*QueryAccessResult, error)
```

`AnalyzeQueryAccess` statically analyzes query dependencies and access requirements with an optional caller-supplied schema resolver. For online analysis, `NewOnlineQueryAccessSessionFromConn` pings and identifies the server through a caller-owned pinned `*sql.Conn`. The opaque `OnlineQueryAccessSession` derives its Online Capability from that Observed Server Identity. The caller manages the connection's lifecycle.

Pass the session to `AnalyzeOnlineQueryAccessWithSession`. An empty `Dialect` uses the observed dialect. A supplied dialect must match it. Leave `AnalysisProfile` empty and `SchemaResolver` nil. [Query Access analysis](query-access-analysis.md)

| Sentinel | Meaning |
|----------|---------|
| `ErrOnlineQueryAccessSessionUnavailable` | The context, session, connection, or reliable server identity is unavailable. |
| `ErrOnlineQueryAccessDialectMismatch` | The request dialect differs from the observed dialect. |
| `ErrOnlineQueryAccessProfileNotAllowed` | The request supplies an analysis profile. |
| `ErrOnlineQueryAccessSchemaResolverNotAllowed` | The request supplies an external schema resolver. |
| `ErrOnlineQueryAccessCapabilityUnsupported` | The observed target has no supported capability linked into this build. |
| `ErrOnlineQueryAccessPostgreSQLVersionUnsupported` | The observed PostgreSQL version is outside the PostgreSQL 17 series. This also matches `ErrOnlineQueryAccessCapabilityUnsupported` via `errors.Is`. |

---

## Consistency Guarantee

The library, CLI, and HTTP service all run the same audit engine. Given the same `SQL`, `Dialect`, and `ConfigPath`:

- `deltascope.Audit(...)` (library)
- `deltascope audit --format json ...` (CLI)
- `POST /v1/audit` (HTTP)

produce the same audit findings and core `Result` fields. The library's `Result` type serializes to the same core JSON fields as the HTTP response body. The CLI `--format json` output adds `context`, `rule_summary`, and `fail_on_triggered` and omits the aggregate `explanation` fields at the result and statement scopes. Fail Threshold controls process exit independently of Verdict.
