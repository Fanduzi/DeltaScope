# Public Package Module

Stable public package surface for library consumers.

## Files

| File | Responsibility |
|------|---------------|
| audit_t18_view_first_test.go | Exercises public ALTER VIEW behavior, independent evidence, source bindings, parser controls and privacy |
| audit_t18r1_test.go | Exercises public T18-R1 corrections: absent-schema CREATE refusal, CHECK OPTION static applicability, valid controls, and nearest-outer correlated resolution |
| audit_t18r1tail_test.go | Exercises public T18-R1-tail corrections: TEMPTABLE state feeding a later CHECK OPTION refusal, disabled-policy state honesty, and controlled unknown-source evidence |
| audit_t18r1tail2_test.go | Exercises public T18-R1-tail2 corrections: mixed updatable components, nested source-view fields, unproven-updatable gaps, and the native global physical-table reuse boundary for CHECK OPTION |
| audit_t19_test.go | Verifies the T19 public snapshot contract: provider-owned `TTLConfig.Enabled` pointers are deep-copied so ordered/public state cannot alias or mutate provider facts |
| audit_t26_error_boundary_test.go | Verifies the T26 public error-boundary contract at the real `Audit` exit: a provider error carrying protected content reaches the caller bounded — the sentinel never appears in `err.Error()`, `errors.Is` still recognizes the original cause through `Unwrap`, authored SQL sentinels (server identity, OPTIONS USER/PASSWORD values, keywords) never echo, and the read still fails (issue #105 T26 provider round) |
| audit_t26_premise_test.go | Verifies the T26-SERVER-DROP-EXECUTION-01 public surface: `PrivilegeAuditMode` validation (`ErrInvalidPrivilegeMode` on off-vocabulary values), `Request.PrivilegeAuditMode` forwarding, the `MySQLServerDropPrivilegeProvider` hook invoked at most once per request only for MySQL + opted-in mode + an audited identifier-form DROP/CREATE/ALTER SERVER (a version-gated form never reaches it — T26-SERVER-CREATE-EXECUTION-01/-ALTER-EXECUTION-01), the bounded privilege-read error boundary (`errors.Is` preserved, protected account/grant text never echoed), and observation cloning verified by mutating the caller-owned slice after reading the copied result (issue #105 T26-SERVER-DROP-EXECUTION-01) |
| audit_t26_vertical_test.go | Verifies the T26-SERVER-DROP-EXECUTION-01 vertical chain at the SDK seam: a stub database/sql driver feeds the real `mysqlmeta.Provider` (built-in `LoadMySQLServerDropPrivilege` + `ResolveObject`) into the real `Audit` consumer — chain A (consumable proven drop → OrderedAbsent refusal → `guarded_absent` consumption; one loader pass and one resolver read asserted), chain B (relation boundary: the s1-vs-sé pair is genuinely unprovable under T26-SERVER-ORDERED-ABSENCE-01 S7 — unproven-related identities read `blocked_batch_effects` while the conservative scan still precedes any resolver read; resolver total asserted), chain D (`conditional_absent` publish on a clean zero-row catalog answer → `guarded_absent` consumption; both statements zero-gap and two-level `complete`, verdict `pass`, resolver total one) — each asserting exact outcomes, exact `RequiredFacts`, `conditional_audit` markers, statement-level plus aggregate `Coverage`, and the top-level `Verdict`; near-token grants (`SUPERSET`, `ALL PRIVILEGED`) stay owed with the loader pass asserted; the privacy check scans the emitted finding fields (message/explanation/metadata), not a serialized whole result; T26-SERVER-CREATE-EXECUTION-01 adds `TestT26VerticalCreatePlanF` — two byte-identical creates over a catalog-present fixture both refuse owed-empty with no marker and no OrderedPresent publish, with the three-layer read proof each asserted independently: zero privilege-loader queries, exactly one provider-facing resolver call counted at the `ResolveObject` forwarding seam (never inferred from the SQL count), and exactly one `mysql.servers` SQL read whose bound arg is the authored name verbatim (issue #105 T26-SERVER-DROP-EXECUTION-01 R1-E/R2, T26-SERVER-CREATE-EXECUTION-01) |
| audit_t26_alter_vertical_test.go | Verifies the T26-SERVER-ALTER-EXECUTION-01 vertical chain at the SDK seam through the same real `mysqlmeta.Provider` + stub-driver fixture: the audited A3 positive witness with independent layered counts L=1/R=1/S=1 (loader seam invocations on the wrapper, ResolveObject forwards, actual `mysql.servers` SQL — each measured at its own seam, never inferred), the Group 9 request/version/dialect boundaries (no-pin observed 5.7.44 and pinned-out-of-domain both L=0/R=1/S=1 with the `gate:"version"` boundary; TiDB providerless vendor boundary L/R/S=0 by construction; `ErrDialectProductMismatch` and `ErrTargetVersionMismatch` typed errors before any arm with audit-layer L/R/S=0), the two pre-SQL error sentinels (`resolverErr` at the forward seam L=1/R=1/S=0, `loaderErr` at enrich entry L=1/R=0/S=0 — `errors.Is` preserved, no arm or gap substitution), the ALTER→ALTER ordered-consume chain's single catalog read, and the literal boundary's forward-without-SQL count R=1/S=0 (issue #105 T26-SERVER-ALTER-EXECUTION-01 R2-F) |
| audit_ddl_lifecycle_mysql_test.go | Verifies the public `Audit` lifecycle rule coverage on both dialects; T20 drops the `create_placement_policy.options` unsupported pin under TiDB — the statement is now audited through the placement outcome (issue #99) |
| doc.go | Declares the public package placeholder |
| audit.go | Exposes `PGConstraintState` for public metadata providers. Submit the exact constraint name, native kind and validation state. For PostgreSQL 17 CHECK drops, supply `InheritanceKnown` with `Inherited` when observed, and `PartitionCheckHasChildrenKnown` with `PartitionCheckHasChildren` for the partition-parent ONLY check. For parent-only CHECK validation, supply `CheckValidationChildrenKnown` with `CheckValidationHasChildren` when observed. A false Known field leaves that premise unobserved. `TableSnapshot.PGConstraints` is copied with nil and observed-empty preserved and is excluded from JSON. Target rules use the observed server banner. The file also exposes the stable public audit API, optional metadata-provider hooks and public result/request types. For CREATE, ALTER and DROP SERVER, it exposes `PrivilegeAuditMode` and `PrivilegeAuditModeObservedAccountNewSession` on `Request`, `MySQLServerDropPrivilegeProvider.LoadMySQLServerDropPrivilege`, `MySQLServerDropPrivilegeObservation` and `ErrInvalidPrivilegeMode` (issue #105, T26-SERVER-DROP-EXECUTION-01, T26-SERVER-CREATE-EXECUTION-01 and T26-SERVER-ALTER-EXECUTION-01) |
| query_access.go | Exposes the stable public query access analysis API, schema resolver interface, and public result/request types |
| query_access_online_session.go | Exposes the opaque unified online query access session, identified-conn constructor that skips a second identity probe, bounded sentinel errors including the PostgreSQL PG17 version boundary, and MySQL/TiDB/PG17 routing through shared private proof cores |
| query_access_online_capability.go | Holds the single private capability-target routing definition for the unified online entry (MySQL/TiDB always linked; PG17 delegated to the build-tag leaf) |
| query_access_online_capability_postgresql.go | Reports PostgreSQL capability as linked when built with the postgresql tag (postgresql build tag) |
| query_access_online_capability_notag.go | Reports PostgreSQL capability as not linked when built without the postgresql tag; unified PG17 fails closed with the capability sentinel |
| query_access_session.go | Exposes the opaque PostgreSQL session wrapper for trusted query access plus the shared private PG17 proof core used by the unified entry (postgresql build tag) |
| query_access_session_mysql_tidb.go | Exposes the opaque MySQL/TiDB session boundary for same-connection metadata resolution plus the shared private MySQL/TiDB proof core used by the unified entry |
| query_access_session_stub.go | Provides PostgreSQL session stub when built without postgresql tag |
| query_access_session_integration_test.go | Deprecated PG17 session construction, validation, caller ownership, offline/default behavior, and same-connection compatibility against Docker |
| query_access_session_postgresql_recording_test.go | Recording driver shared by unified tagged tests, plus deprecated PG17 foreign-table and bounded-failure no-leak compatibility |
| query_access_session_mysql_tidb_live_e2e_test.go | Docker-backed unified MySQL 5.7/8.0/8.4 and TiDB 8.5 semantic matrix, plus per-target deprecated-session identity and result equivalence |
| query_access_online_session_test.go | Verifies the unified online session contract: signatures, opacity, ownership, validation priority, generic sentinels, direct MySQL/TiDB semantic and ordered recording matrices (including exact MySQL 8.4 SUM, unknown-function, rejected-write, and parse-failure classification/admission/requirements/reasons), and no-execution/no-leak evidence |
| query_access_online_session_postgresql_tag_test.go | Verifies PostgreSQL 17 routing through the unified entry: exact COUNT(1) admission, excluded-shape and foreign-table fail-closed behavior, ordered recording-driver no-execution/no-leak, ownership, validation, and bounded failures (postgresql build tag) |
| query_access_online_session_postgresql_notag_test.go | Verifies the no-tag build keeps the unified symbols, fails an observed PostgreSQL target closed, and preserves legacy PostgreSQL stubs |
| query_access_online_session_postgresql_integration_test.go | Real PG17 same-backend-session proof, COUNT(1)/excluded-shape/parse-failure/foreign-table evidence, and unified-versus-legacy equivalence for the unified online entry (postgresql + integration build tags) |
| version.go | Publishes `ReportedVersion()`, the `DefaultVersion` fallback, and the canonical ASCII logo |
| version_test.go | Verifies untagged, devel, and pseudo-version builds do not claim `DefaultVersion` as the sole version, and that tagged versions and the absent-build-info fallback stay intact |
| audit_column_format_postgresql_tag_test.go | SDK STORAGE/COMPRESSION type/default/case and unknown lz4 gap proof, with accurate shared system-target rejection and private method/catalog exclusion |
| audit_column_tuning_postgresql_tag_test.go | Public SDK proof for D6 statistics/options/clamp and existing-ID DROP target/guard/no-op/unverified protocol, including underflow gaps without private value/catalog leakage |
| audit_column_generation_postgresql_tag_test.go | Public SDK proof for D5 target/options blockers, RESTART/CYCLE warnings and unknown-catalog unverified/review protocol |
| audit_column_catalog_test.go | Pins public generation-directory alias construction, nil/known-empty and nested sequence-definition clone ownership, and JSON exclusion |
| audit_constraint_target_postgresql_tag_test.go | Public target blockers/no-ops, exact gaps/partial-parser sibling retention, finding privacy and owned nil/empty directory cloning |
| audit_constraint_migration_postgresql_tag_test.go | Public PG constraint warnings, mode-based silent controls, missing parser-support sibling retention and no unrelated reference/index payload leakage through new findings |
| audit_generation_postgresql_tag_test.go | Pins public PG cycling warnings, retained PG18 parser errors and no expression/numeric-option payload leakage through new generation findings |
| audit_routine_security_test.go | Pins default-on MySQL routine-security warning, retained `ErrUnsupportedStatement`/RETURN evidence and no account/comment/body sentinel leakage through newly emitted finding/explanation/metadata fields; authored SQL behavior is unchanged |
| audit_test.go | Verifies the public audit API with defaults, overrides, multi-statement and wholly-unparsable diagnostics, PostgreSQL routing, metadata-aware request plumbing, JSON that omits CLI-only `fail_on_triggered`, per-target denylist coverage for multi-target DROP/RENAME including quoted and qualified identifiers plus request-schema resolution for unqualified rename destinations, and `ErrUnsupportedStatement` tolerance on parsed-but-unaudited aspects such as SERIAL's implicit UNIQUE |
| audit_preset_test.go | Verifies `Request.Preset` (`safety`/`standard`/`strict`) and exported `ErrInvalidPreset`/`ErrPresetConflict` sentinels |
| audit_inline_suppression_test.go | Verifies public `SuppressedFinding`, `RejectedSuppression`, `Summary.Suppressed`, and `omitempty` omission on clean SQL |
| audit_dml_table_existence_test.go | Verifies the public MySQL/TiDB DML missing-target blocker, existing-table behavior, and offline non-claim |
| audit_ddl_lifecycle_mysql_test.go | Verifies MySQL/TiDB lifecycle findings, normalized notice identifiers, ALTER TABLE index-notice reuse/action metadata, extracted-but-unaudited option aspects (including per-spec `identified` account auth), collapsed target lists returning `ErrUnsupportedStatement` with retained findings, and no-leak behavior (including procedure-body findings on the retained partial result) |
| audit_unsupported_diagnostics_evidence_test.go | Verifies parser-error calls return a non-nil error together with review-floored partial results, preserved valid statements/findings, and located safe diagnostics |
| audit_unsupported_verdict_floor_postgresql_tag_test.go | Verifies public `Audit` floors PostgreSQL `SELECT 1` from pass to review while keeping `ErrUnsupportedStatement` and audited-only statements |
| audit_postgresql_tag_test.go | Verifies the public PostgreSQL offline primary-key equality impact contract |
| audit_prospective_postgresql_tag_test.go | Verifies PostgreSQL minimal Prospective Schema State (table lifecycle, batch-created ordinary table columns, exact `StatementIndex`/metadata for case-sensitive index and post-DROP DML blockers, zero false BIGINT-PK blockers, positive pre-batch recreate control, zero `unknown_table_state`/`unproven_column_*` gaps on resolved statements, bounded `ALTER TABLE IF EXISTS` `evidence_gaps` serialization control, and full internal JSON marker non-leak) through public `Audit` both offline and with a mock `MetadataProvider` (`-tags postgresql`) |
| audit_version_t04b_test.go | Verifies the issue #83 T04-B public contract: `Request.TargetVersion` acceptance/malformed/out-of-range behavior, `Result.Version` canonical projection, and the T04-B-R2 provider boundary — a provider failure stays an error while a successful read with an unknown bound-relevant fact stays `unverified`/`review` with a nil error |
| audit_ordered_drop_a3_test.go | Verifies the T05-A3 public contract under the isolated five-rule policy: the drop-recreate first path on a provider-confirmed-absent target returns pass with all five statements complete, zero findings and gaps, and exactly one `t` table read for both dialects; an isolated unknown DROP (plain and `IF EXISTS`) returns nil error with `unverified`/`review` and exactly one `ddl.table.drop.exists.require` `unknown_table_state` gap requiring `target_table.existence` |
| audit_ordered_modify_a4_test.go | Verifies the T05-A4 public contract under the isolated four-rule policy: a provider-confirmed-absent `VARCHAR(10) → 20 → 15` returns nil error, `complete`/`reject`, one compatibility blocker with `source_length=20` and `target_length=15`, and exactly one `t` read for both dialects; `10 → 20 → 30` returns `complete`/`pass`; the same sequences without a provider keep the leading CREATE `unknown_table_state` gap (`reject`/`unverified` when narrowed, `review`/`unverified` when widened); a provider sentinel survives `errors.Is` |
| audit_ordered_drop_column_a6_test.go | Verifies the T05-A6 public contract under the isolated six-rule policy: a provider-confirmed-absent first path returns nil error, `complete`/`pass`, and exactly one `t` read for both dialects; `ix_removed(obsolete)` returns nil error, `complete`/`reject`, and one index-column blocker with schema golden |
| audit_resource_limit_a7_test.go | Verifies the T05-A7 public contract: a 1025-statement MySQL request returns `ErrUnsupportedStatement` with a retained `review`/`incomplete` partial result whose first 1024 statements stay complete and whose blocked statement keeps index/kind/raw/normalized identity plus exactly one `audit.resource_limit` unsupported entry with the ordered_state metadata |
| audit_procedure_state_a8_test.go | Verifies the T05-A8 public SDK contract under the isolated four-rule policy at schema golden: a TiDB `CREATE PROCEDURE` batch returns `ErrUnsupportedStatement` with `review`/`incomplete` and one vendor boundary while a MySQL `DROP PROCEDURE` batch returns nil error with `review`/`unverified`, both keeping the four ddl identities, the exact first `unknown_table_state` gap, and complete followers |
| audit_create_table_pk_t06a1_test.go | Verifies the T06-A1 public SDK contract under the isolated one-rule policy: a no-PK CREATE TABLE returns nil error, `reject`/`complete`, and one `ddl.table.primary_key.require` blocker with exact message/suggestion/location/metadata for both dialects, while inline-PK and table-level-PK forms return `pass`/`complete` with zero findings and gaps |
| audit_create_table_pk_nullability_t06a2_test.go | Verifies the T06-A2 public SDK contract: a legal table-level PK CREATE returns nil error/`pass`/`complete` with zero findings under the isolated PK-not-null policy, while an explicit `NULL` member keeps one policy blocker with reject — not a parser or unsupported error |
| audit_default_null_state_t06a3_test.go | Verifies the T06-A3 public SDK contract: the three-statement `DEFAULT NULL` drop-state path returns `pass`/`complete` on both dialects, and the default-presence reject stays an ordinary policy finding rather than a parser or unsupported error |
| audit_provider_defaults_t06a4_test.go | Verifies the T06-A4 public SDK contract with the real `mysqlmeta.Provider` behind a controlled driver: a stored `'NULL'` literal sibling keeps DROP COLUMN + CREATE INDEX `review`/`unverified` with exactly one provider read, while a stored SQL NULL sibling keeps `pass`/`complete`; the recording driver stubs the T11 foreign-key join with an empty result |
| audit_provider_t07_test.go | Verifies T07 snapshot ownership at the SDK seam: `publicMetadataProvider` deep-copies `spec.Column` generated/default-expression pointer and slice facts — plus the T08-R1 `DefaultLiteral` identity — so two sequential and eight concurrent audits against one provider-owned snapshot can never alias or mutate it (issue #86 T07, extended for #87 T08-R1) |
| audit_t11r1_test.go | Verifies the T11-R1 public-SDK constraint contract at the `Audit` seam and its internal `AuditSQL` parity: a provider-proven empty `Constraints` collection survives the `publicMetadataProvider` clone as a proven empty set — never collapsing into the withheld form — so a name-keyed foreign-key drop answers the native missing-name refusal (while a genuinely unvouched space still reports its bounded gap), a proven member answers under an otherwise unvouched space including multi-target gap parity, and a provider `ConstraintsUnknown` from a CHECK census never re-lowers a proven-absent PK into ambiguity (issue #90 T11-R1) |
| audit_char_length_t06a5_test.go | Verifies the T06-A5 public SDK contract under the isolated `ddl.column.varchar.max_length` policy (limit=8, blocker): VARCHAR(8) returns nil error/`pass`/`complete` with zero findings, and VARCHAR(9) returns the pinned `reject` blocker as an ordinary result value, not an SDK error — the full 16-cell matrix lives in the shared audit layer and Golden |
| audit_table_collation_t06a7_test.go | Verifies the T06-A7 public SDK contract: a declared table COLLATE returns a normal audit result instead of `ErrUnsupportedStatement`, and a policy rejection stays a populated `Result` rather than an SDK error |
| audit_comment_t06a8_test.go | Verifies the T06-A8 public SDK contract: an explicitly empty column COMMENT is a policy finding, and a multibyte table comment is measured in code points |
| audit_columns_t06a9_test.go | Verifies the T06-A9 public SDK contract under the isolated `ddl.table.audit_columns.require` policy (blocker, `required=true`): the complete created/updated pair returns nil error/`pass`/`complete`, and a table missing both roles returns an ordinary two-blocker `reject` result — never an SDK error |
| audit_auto_increment_t06a10_test.go | Verifies the T06-A10 public SDK contract under the isolated AUTO_INCREMENT policies: the declared `id BIGINT AUTO_INCREMENT PRIMARY KEY` returns nil error/`pass`/`complete`, and `AUTO_INCREMENT=9` under `value=8` returns an ordinary one-blocker `reject` carrying the exact init-value finding identity — never an SDK error |
| audit_primary_key_type_t06a11_test.go | Verifies the T06-A11 public SDK contract under the isolated BIGINT/UNSIGNED policies: the `BIGINT UNSIGNED PRIMARY KEY` declaration returns nil error/`pass`/`complete`, and the signed-INT PK returns an ordinary one-blocker `reject` carrying the exact `must use bigint` finding identity — never an SDK error |
| audit_column_not_null_t06a12_test.go | Verifies the T06-A12 public SDK contract under the isolated NOT NULL policies: the `DATETIME NULL` declaration returns nil error/`pass`/`complete` under `allow_time_null=true`, and the mixed table returns an ordinary one-blocker `reject` whose finding binds `ordinary` only — never the exempted `time_c`/`payload` columns, never an SDK error |
| audit_type_forbid_t06a13_test.go | Verifies the T06-A13 public SDK contract under the isolated float-double policy: the mixed declaration returns an ordinary two-blocker `reject` bound to `c_float`/`c_double`, and the safe input returns nil error/`pass`/`complete` — never an SDK error |
| audit_table_option_t06a14_test.go | Verifies the T06-A14 public SDK contract under the isolated engine optional policy: `ENGINE=MyISAM` returns an ordinary one-blocker `reject` (`require_explicit=false` exempts omission only), and the option-less declaration returns nil error/`pass`/`complete` — never an SDK error |
| audit_row_size_t06a15_test.go | Verifies the T06-A15 public SDK contract under the isolated row-size policy with no provider: the declared over-limit input returns `reject`/`complete` with the full blocker identity, the missing-charset input returns `review`/`unverified` with the single `instance.default_charset` gap, and the missing-row-format input keeps its determined blocker beside the `instance.innodb_default_row_format` gap — all ordinary audit results, never SDK errors |
| audit_type_facts_t06a17_test.go | Verifies the T06-A17 transport contract at the public SDK seam: a declaration carrying case-bearing ENUM members and parameterized DECIMAL/FLOAT audits as one ordinary `ddl` statement with `pass`/`complete` and a nil error channel — the public result never exposed `Column.Type`, so fidelity is pinned at the parser/provider/state seams, not this boundary |
| query_access_test.go | Verifies the public query access API with dialect routing, mode handling, JSON structure parity, and context cancellation |
| query_access_probe_boundary_no_leak_test.go | No-leak regression for the MySQL/TiDB builtin-identity probe boundary: asserts injected markers, identity facts, candidates, session/context, manifest, raw SQL, and `severity` are absent from the SDK result and JSON mapping |

## Exports

- `Audit(ctx, request)`
- `Request` (includes optional `Preset` for built-in presets `safety`, `standard`, or `strict`)
- `ErrInvalidPreset`, `ErrPresetConflict`
- `MetadataProvider`
- `MySQLResourceGroupFactsProvider` (optional T24/#103 premise-bundle loader: read-only variables, effective grants, bound-group occupancy, feature probe)
- `DeploymentEvidence` (sourced, target-bound bundle for host-VCPU/priority-capability/feature premises no SQL channel observes; binds by Source+Product+Version, fills only unproven slots; `Target` is required (R9) — online requests bind only against the provider-observed `@@server_uuid`, a cleanly absent uuid refuses without erroring, and the declared `TargetIdentity` binds only for offline requests with no provider attached)
- `Request.TargetIdentity` (declared target identity a `Target`-bound evidence bundle matches only when no metadata provider is attached — an attached provider's observed `@@server_uuid` always outranks it)
- `Metadata`
- `InstanceFacts`
  aliases the shared instance facts, including observed server charset,
  server collation, and configurable utf8mb4 default collation; empty means
  unobserved and `DefaultCharset` is the request database charset. Private
  `PGCompressionLZ4Known`/`PGCompressionLZ4Supported` distinguish an observed
  build enum answer from the selected compression default or no observation.
- `TableSnapshot`
- `PGRelationState` carries exact schema-local relation evidence for custom providers.
  Use `TableSnapshot.Schema` with the observed `Name`, and an empty `Kind` only
  when the relation is proven absent across all catalog kinds. Leave the state
  zero when not observed. `TableSnapshot.PGRelation` is excluded from JSON.
  A true `Heap` records the observed built-in heap method for SET/RESET checks.

- `PGColumnCatalog`, `PGColumnState`, `PGIdentitySequenceState`, `SequenceDefinition`
  Bounded custom-provider column facts. `TableSnapshot.PGColumns` is private
  JSON evidence; user `Columns` nil is unobserved, non-nil empty means no user
  columns. `PGColumnState.ReplicaIdentityKeyKnown` marks a live key-slot
  observation. `ReplicaIdentityKey` then records membership. Both fields are
  excluded from JSON. `SystemColumns` separately carries real negative-attnum members with
  `System` true; missing system facts never establish absence or guarded no-op.
  `TypeStorage` is actual `pg_type.typstorage`, not the current column strategy.
  For the bounded SET DEFAULT check, set `BuiltinBool` only for an observed
  built-in `pg_catalog.bool` column and use `TypeWidth: 32` only for built-in
  `pg_catalog.int4`. Domains do not qualify. `BuiltinBool` is excluded from JSON.
  Exact names and `Ordinary` scope are required. Set `Typed` for tables created
  with `CREATE TABLE … OF`; D8 target rules leave those tables unverified. Sequence parameters are
  stable definition facts, never current/next issuance values. SDK and application
  adapters deep-copy both directories and nested pointers; expressions are not carried.
- `ViewSnapshot`, `ViewDefinition`, `ViewColumnBinding` for metadata-provider view facts
- `Table`
- `Column`
- `Index`
- `Constraint`
- `Result`
  Retains audited statement results when another bounded statement fails parsing; `Audit` still returns a non-nil error for the unaudited statement.
- `StatementResult`
- `SuppressedFinding`
  Records one statement-level finding suppressed inline (`-- deltascope:ignore`) with `RuleID`, `Level`, `Message`, validated `Reason`, and 1-based authorizing directive `Line`.
- `RejectedSuppression`
  Records one non-applied inline suppression directive (`invalid_syntax`, `unknown_rule`, `disabled`, `blocker_disallowed`, or `orphaned`) with bounded fixed `Message`, optional `RuleID`, and 1-based `Line`.
- `Coverage`
- `CoverageStatus`
  Public completeness states `CoverageComplete`, `CoverageUnverified`, and `CoverageIncomplete`; `Result.Coverage` and `StatementResult.Coverage` report them
- `Explanation`
- `Finding`
- `EvidenceGap`
- `FindingExplanation`
- `ExplanationMetadata`
- `Level`
  Public finding level type for `blocker`, `warning`, and `notice`
- `Summary`
- `Location`
- `Dialect`
  Includes `DialectPostgreSQL` for PostgreSQL request routing support
- `Verdict`
- `DefaultVersion`
- `ReportedVersion()`
- `Logo`
- `AnalyzeQueryAccess(ctx, request)`
  Performs query access analysis and returns read classification, admission, and permission requirements
- `QueryAccessRequest`
  Input for query access analysis with SQL, dialect, mode, optional analysis profile, default schema, and optional schema resolver
- `QueryAccessAnalysisProfile`
  Closed compatibility targets: empty, `mysql-5.7`, `mysql-8.0`, `mysql-8.4`, and `tidb-8.5`
- `ErrInvalidQueryAccessAnalysisProfile`
  Returned when a profile is outside the closed set
- `ErrQueryAccessAnalysisProfileDialectMismatch`
  Returned when a profile is selected for another dialect
- `QueryAccessResult`
  Output of query access analysis with structured JSON fields for dialect, mode, classification, admission, relations, columns, outputs, requirements, unresolved references, and warnings
- `QueryAccessMode`
  Controls which column references become requirements: `strict` or `projection_only`
- `QueryAccessReadClassification`
  Describes whether SQL is read-only: `read_only`, `not_read_only`, or `indeterminate`
- `QueryAccessAdmission`
  Describes whether SQL is eligible for authorization: `admissible`, `rejected`, or `indeterminate`
- `QueryAccessSchemaResolver`
  Optional interface for resolving relation metadata during analysis
- `QueryAccessRelationReference`
  Relation reference with `Unbound` field marking relations that must not produce physical requirements
- `QueryAccessColumnReference`
  Column reference with `Unbound` field indicating the column could not be resolved to a qualified schema.table.column
- `OnlineQueryAccessSession` (canonical)
  Opaque unified wrapper for a caller-owned `*sql.Conn`. Exposes no identity, product, profile, capability, connection state, exported field, or getter, and marshals as `{}`
- `NewOnlineQueryAccessSessionFromConn(ctx, conn)`
  Conn-only constructor: pings, identifies the server, and derives a private routing target. Never opens, pools, closes, or retries the connection. Nil context/connection, failed liveness, and untrustworthy identity map to `ErrOnlineQueryAccessSessionUnavailable`; a reachable PostgreSQL identity outside PG17 maps to `ErrOnlineQueryAccessPostgreSQLVersionUnsupported`; other recognized unsupported capabilities map to `ErrOnlineQueryAccessCapabilityUnsupported`. Official DeltaScope binaries are built with the postgresql tag and route PostgreSQL 17 through the same-connection trusted proof
- `NewOnlineQueryAccessSessionFromIdentifiedConn(conn, identity)`
  Reuses an already-observed Server Identity. Does not ping or query `VERSION` again. Transports that opened an `online.Session` should use this. Nil connection or identity maps to `ErrOnlineQueryAccessSessionUnavailable`; a PostgreSQL identity outside PG17 maps to `ErrOnlineQueryAccessPostgreSQLVersionUnsupported`; other recognized unsupported capabilities map to `ErrOnlineQueryAccessCapabilityUnsupported`
- `AnalyzeOnlineQueryAccessWithSession(ctx, session, req)` (canonical)
  Unified online analysis entry with a fixed validation priority (session/context; dialect mismatch; profile; resolver; linked capability; existing request validation). Empty request dialect uses observed identity; a non-empty dialect is a constraint that must match. Routes MySQL 5.7/8.0/8.4, TiDB 8.5, and PostgreSQL 17 (postgresql build tag) through their existing private proof cores; the no-tag source build keeps PostgreSQL fail-closed with the capability sentinel
- `ErrOnlineQueryAccessSessionUnavailable`
  Bounded sentinel: context/session unusable (nil input, failed liveness, failed identity)
- `ErrOnlineQueryAccessDialectMismatch`
  Bounded sentinel: non-empty request dialect did not match observed identity
- `ErrOnlineQueryAccessProfileNotAllowed`
  Bounded sentinel: caller analysis profile rejected; capability derives from observed identity
- `ErrOnlineQueryAccessSchemaResolverNotAllowed`
  Bounded sentinel: external schema resolver rejected; online proof uses the same-connection resolver
- `ErrOnlineQueryAccessPostgreSQLVersionUnsupported`
  Bounded sentinel: reachable PostgreSQL identity is outside the trusted PG17 version boundary; its message is `online PostgreSQL Query Access requires PostgreSQL 17` and it unwraps to `ErrOnlineQueryAccessCapabilityUnsupported`
- `ErrOnlineQueryAccessCapabilityUnsupported`
  Bounded sentinel: recognized but unsupported capability other than the PostgreSQL version-specific boundary, or PostgreSQL 17 in a no-postgresql-tag source build
- `PostgreSQLQueryAccessSession` (deprecated; use `OnlineQueryAccessSession`)
  Opaque wrapper for a caller-owned `*sql.Conn` for trusted PostgreSQL query access analysis (postgresql build tag only); the unified `OnlineQueryAccessSession` routes PG17 through the same private proof core
- `NewPostgreSQLQueryAccessSessionFromConn(ctx, conn)` (deprecated; use `NewOnlineQueryAccessSessionFromConn`)
  Creates an opaque session from a caller-owned `*sql.Conn` with context for liveness check; the session does not close the connection (postgresql build tag; stub returns `ErrPostgreSQLSessionNotAvailable` in non-postgresql builds)
- `AnalyzePostgreSQLQueryAccessWithSession(ctx, session, req)` (deprecated; use `AnalyzeOnlineQueryAccessWithSession`)
  Performs trusted PostgreSQL query access analysis using a caller-owned connection session; may return `read_only + admissible` when all effects are manifest-proven (postgresql build tag; stub returns `ErrPostgreSQLSessionNotAvailable` in non-postgresql builds)
- `MySQLTiDBQueryAccessSession` (deprecated; use `OnlineQueryAccessSession`)
  Opaque wrapper for a caller-owned MySQL/TiDB `*sql.Conn`; the connection remains caller-owned
- `NewMySQLTiDBQueryAccessSessionFromConn(ctx, conn)` (deprecated; use `NewOnlineQueryAccessSessionFromConn`)
  Creates an opaque MySQL/TiDB session after a liveness check
- `AnalyzeMySQLTiDBQueryAccessWithSession(ctx, session, req)` (deprecated; use `AnalyzeOnlineQueryAccessWithSession`)
  Resolves relation metadata through the session connection, rejects external schema resolvers, and remains the dialect-specific SDK boundary for the private MySQL/TiDB semantic capability. The production builtin semantic registry is enabled for `mysql-5.7`, `mysql-8.0`, `mysql-8.4`, and `tidb-8.5`. Each profile supports `COUNT(*)`, direct-column `COUNT`/`SUM`/`AVG`/`MIN`/`MAX`; the 8.x profiles additionally support `ROW_NUMBER`/`RANK`/`DENSE_RANK` with direct partition and order columns. Default `AnalyzeQueryAccess` remains offline and fail-closed; CLI and HTTP online mode route the same capability through `AnalyzeOnlineQueryAccessWithSession`.

## Migrating from the Dialect-Specific Session APIs

The six dialect-specific compatibility identifiers are deprecated. Use the
unified online entry instead:

| Deprecated | Replacement |
|---|---|
| `PostgreSQLQueryAccessSession` | `OnlineQueryAccessSession` |
| `MySQLTiDBQueryAccessSession` | `OnlineQueryAccessSession` |
| `NewPostgreSQLQueryAccessSessionFromConn` | `NewOnlineQueryAccessSessionFromConn` |
| `NewMySQLTiDBQueryAccessSessionFromConn` | `NewOnlineQueryAccessSessionFromConn` |
| `AnalyzePostgreSQLQueryAccessWithSession` | `AnalyzeOnlineQueryAccessWithSession` |
| `AnalyzeMySQLTiDBQueryAccessWithSession` | `AnalyzeOnlineQueryAccessWithSession` |

The unified session is constructed from the same caller-owned `*sql.Conn`;
construction pings and identifies the server, and the caller keeps full
connection lifecycle control. Leave `QueryAccessRequest.Dialect` empty so the
observed server identity selects the MySQL, TiDB, or PostgreSQL route; a
non-empty dialect is only an optional matching constraint. The unified entry
returns its own bounded `ErrOnlineQueryAccess...` sentinels, so migrate
`errors.Is` checks from the dialect-specific sentinels (for example
`ErrMySQLTiDBQueryAccessSessionUnavailable`) to the generic ones rather than
expecting one-to-one error aliases.

## Query Access Test Ownership

The unified online-session suite owns exhaustive semantic and detailed-probe evidence, including ordered recording-driver probes. Deprecated API tests retain only source, stub, exact-error, validation-order, caller-ownership, privacy, and one per-target equivalence contract. The committed ownership ledger in `docs/plans/2026-08-15-query-access-test-ownership-consolidation-implementation.md` names every authorized deletion and its focused green evidence.

## Notes

- Audit and Query Access treat exactly one leading UTF-8 BOM as an input encoding marker before parsing; marker-only input is rejected as empty, while BOM-free Query Access empty input remains unchanged. BOM characters later in SQL remain part of the input.
- `Request` now carries top-level `Schema` and `MetadataProvider` fields so CLI, HTTP, and library consumers can opt into metadata-aware audits without changing the offline call shape.
- Public `MetadataProvider` stays minimal; standalone PostgreSQL index-owner resolution remains an internal optional seam behind the application metadata enrichment layer.
- PostgreSQL `PRIMARY KEY` and `UNIQUE USING INDEX` checks use the existing optional object resolver for exact PG17 index observations.
- PostgreSQL bulk tablespace audits use the existing optional object resolver for precise PG17 endpoint and ordered role observations. Callers without those observations receive an evidence gap.
- `Result` and `StatementResult` expose an optional `Explanation` field for additive shared result context without changing verdict semantics. The built-in audit flow populates these aggregate fields whenever findings are present.
- `Result` now also exposes `Unsupported` (`[]spec.UnsupportedDetail`) and `Diagnostics` (`[]spec.Diagnostic`) arrays so library consumers can inspect structured partial-support and parser-error/unsupported-statement outcomes. A partial result with an unaudited parser-error diagnostic is floored from `pass` to `review`; existing `review`/`reject` verdicts and wholly unparseable behavior remain unchanged.
- `ErrUnsupportedStatement` is returned when unsupported statements are present, while still returning a populated `Result` for supported statements.
- Unsupported statements are retained as top-level `StatementResult` entries with `coverage.status=incomplete`, preserving index, raw/normalized SQL, and source locations; `Result.Coverage` reports `incomplete` whenever any statement is incomplete. Coverage is a capability fact and is unaffected by policy rule configuration; an incomplete result floors `pass` to `review` but never downgrades `reject`.
- `StatementResult.EvidenceGaps` (issue #83 T04-A) carries stable per-statement `EvidenceGap` records (`rule_id`, `reason_code`, bounded sorted `required_facts`) for enabled, applicable metadata-required rules whose declared facts were unavailable. Gaps are not findings: finding level counts stay unchanged, coverage lowers to `unverified`, and the verdict floors to `review` without overriding `reject`. Gap-only results return a nil error; results that also carry unsupported statements keep the existing `ErrUnsupportedStatement` contract.
- `Request.TargetVersion` (issue #83 T04-B) accepts an optional `[v]MAJOR.MINOR.PATCH` string. Offline it becomes the audit's version fact; online it is reconciled against the provider-observed identity — equal continues, a version inequality returns `ErrTargetVersionMismatch`, a request dialect whose product conflicts with the observed banner returns `ErrDialectProductMismatch`, and malformed input returns `ErrInvalidTargetVersion` — all typed input errors produced before any audit result exists. Observed product is derived from the provider banner itself (a `8.0.11-TiDB-v8.5.0` banner is `tidb/8.5.0`, never MySQL `8.0.11`) and is never injected from the caller dialect. `Result.Version` exposes the resolved canonical `spec.VersionIdentity` (`product`, `version`, `major`/`minor`/`patch` always serialized including zero, `source`, `validated_range`) and never the raw server banner.
- `Finding` now exposes an optional `Explanation` field so library consumers can read structured per-finding `why`, `risk`, `suggestion`, and metadata-status notes directly.
- `DefaultVersion` is `v0.520.0`, the fallback when Go build information is absent.
- `ReportedVersion()` prefers the Go module version (tag or pseudo-version) or VCS revision (`devel-<rev>` / `devel-<rev>-dirty`) so untagged, devel, and `go install @main` builds do not claim the last release tag as the sole version.
- Release ldflags still override CLI, server, and MCP `Version` to the release tag. Release surface gates keep `DefaultVersion` aligned with that tag as the absent-build-info fallback.

## Dependencies
- Upstream: external library consumers
- Downstream: `context`, `internal/application/audit`, `internal/application/queryaccess`, `internal/domain/queryaccess`, `internal/domain/report`, `internal/domain/rule`, `internal/domain/spec`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
