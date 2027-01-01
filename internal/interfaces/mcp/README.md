# MCP Interface Module

Thin MCP adapter for exposing DeltaScope audit and rule-discovery capabilities to agent clients.

## Files

| File | Responsibility |
|------|---------------|
| `audit_tool.go` | Implements `audit_sql` on the shared DeltaScope path, including catalog-aware metadata audits with four-dialect TLS (`TLSMode`/`CACert`) and the `target_version`, `preset`, and `config_path` inputs (validated by shared preflights before any connection-ref resolution or metadata preparation), and passes full partial public results and context into bounded diagnostic tool errors |
| `audit_preset_test.go` | Verifies `audit_sql` `preset` support, incremental `overrides:` via `config_path`, pre-connection invalid/conflict preset preflights, and `bad_request` mapping for invalid or conflicting presets |
| `audit_migration_format_test.go` | Verifies `audit_sql` `migration_format` (`auto`, `none`, `goose`, `dbmate`) offline and online forwarding to `auditmeta.Prepare`, pre-connection `bad_request` tool errors for invalid formats and malformed directives without payload leakage, and `get_capabilities` `top_level_inputs` parity |
| `audit_inline_suppression_test.go` | Verifies `audit_sql` `structuredContent` and compact text (`Suppressed: N`, `Rejected inline suppressions: N`) for inline suppressions and clean omission when absent |
| `audit_tool_test.go` | Verifies `audit_sql` compact text, structured result without CLI-only `fail_on_triggered`, empty-SQL `bad_request`, offline `context.note` / `context.unproven` with `unknown_table_state` evidence gaps, the four-rule ordered first-path contract (`isError=false`, first-statement gap, derived-complete followers), and per-target denylist findings for multi-target DROP/RENAME via `config_path` |
| `audit_impact_postgresql_tag_test.go` | Verifies PostgreSQL offline primary-key equality impact in MCP structured output |
| `audit_prospective_postgresql_tag_test.go` | Verifies PostgreSQL minimal Prospective Schema State (table lifecycle, batch-created ordinary table columns, exact `statement_index`/metadata for case-sensitive index and post-DROP DML blockers, zero false BIGINT-PK blockers, recording planner spy `planCalls == 0` / `impact.source == "shape"` on prospective UPDATE/DELETE, positive pre-batch recreate control, zero `unknown_table_state`/`unproven_column_*` gaps on resolved statements, bounded `ALTER TABLE IF EXISTS` `evidence_gaps` serialization control, and full internal JSON + compact text marker non-leak) over offline and mock-provider MCP `audit_sql` (`-tags postgresql`) |
| `audit_dml_table_existence_test.go` | Verifies metadata-aware MySQL/TiDB INSERT/UPDATE/DELETE missing-target findings and stable MCP structured-result shape |
| `audit_t18_view_privacy_test.go` | Verifies MCP private-view dependency findings, unavailable-definition gaps and bounded provider errors without exposing catalog values in structured JSON, rendered text or logs |
| `audit_tool_postgresql_tag_test.go` | Verifies compact review-verdict text on the PostgreSQL-capable build |
| `server_metadata_postgresql_tag_test.go` | Verifies PostgreSQL metadata-aware MCP result behavior and separate database/schema propagation |
| `connection.go` | Resolves `connection_ref` and inline `connection` inputs through `connresolve.Resolve` (including `tls_mode`, `tls_ca_file` with regular-file + 1 MiB bounds, `connect_timeout`, and password resolution via `internal/interfaces/metadata`), while preserving separate database/catalog and schema values |
| `connection_test.go` | Verifies MCP connection normalization, TLS validation/CA bounds, and safety rules |
| `output_schema.go` | Publishes explicit success output schemas for official MCP tools |
| `rule_tools.go` | Builds structured payloads and compact `list_rules` text (supporting optional `query`, `dialect`, `level`, `kind`, `category`, `preset`, `limit`, and `offset` while keeping `{}` full-catalog compatible), `describe_rule`, and `get_capabilities` (including `query_access` unavailability, `preset`/`migration_format` top-level inputs, `connection.tls_mode`/`connection.tls_ca_file`, and `note`/`unproven` context fields) |
| `rule_tools_test.go` | Verifies compact `list_rules` rows, filtering/pagination and empty-input parity, the text-only surface, `describe_rule`, default-disabled `dml.impact.*` catalog rows, and `get_capabilities` including TLS inputs and Query Access unavailability |
| `run.go` | Implements process-level MCP stdio flag parsing, runtime-config/logging merge, and stdio server execution (`Run`, `RunWithOptions`) shared by `cmd/deltascope-mcp` and the `cmd/deltascope` multi-call entrypoint |
| `server.go` | Builds the MCP server and registers the official DeltaScope tools (including `list_rules` filter/pagination input schema) |
| `server_test.go` | Verifies MCP bootstrap, registration, metadata-aware context, and parser-error partial-result preservation |
| `server_unsupported_diagnostics_evidence_test.go` | Verifies MCP parser errors preserve review-floored partial results, audited siblings/findings, context, structured error signaling, locations, and no-leak boundaries |
| `server_unsupported_verdict_floor_postgresql_tag_test.go` | Verifies MCP PostgreSQL `SELECT 1` keeps tool-error signaling and serializes the review-floored unsupported result with the retained incomplete-coverage statement |
| `audit_column_format_postgresql_tag_test.go` | MCP structured STORAGE/COMPRESSION/type/default/case, unknown lz4 gap and shared system-target rejection without fake guarded no-op or private method metadata |
| `audit_column_tuning_postgresql_tag_test.go` | MCP audit_sql structured proof for D6 statistics/options/clamp and old DROP ID, guarded no-op and unknown/underflow proof without numeric/private metadata |
| `audit_column_generation_postgresql_tag_test.go` | Pins D5 target/options blockers, RESTART/CYCLE warnings and unknown-catalog gaps over real MCP audit_sql structured results |
| `audit_constraint_target_postgresql_tag_test.go` | Prepared-provider→SDK→MCP parity for target blockers, guarded no-op silence and unverified/review gaps without protocol errors |
| `audit_constraint_migration_postgresql_tag_test.go` | Shared PG primary-key build warning and USING INDEX silent arm reach structured MCP results unchanged |
| `audit_generation_postgresql_tag_test.go` | Pins shared PostgreSQL default-on identity-CYCLE warnings through structured MCP results; no transport-specific rules |
| `audit_routine_security_test.go` | Pins shared default routine-security warnings and CREATE-default provenance in complete and RETURN-incomplete structured tool results, retaining `isError` on incomplete audits |
| `audit_coverage_t03_test.go` | Verifies issue #82/T03 transport contract: MySQL `CREATE SEQUENCE` + supported `ALTER TABLE` returns `isError=true` with the partial result, retained incomplete coverage, and bounded unsupported evidence |
| `audit_t07_test.go` | Verifies the T07 advanced-column MCP contract under the isolated policy: MySQL 8.0 visibility passes, MySQL 5.7 rejects, TiDB returns the vendor boundary as `isError=true` with the partial result retained, and the dependency blocker reaches the structured body |
| `audit_evidence_gap_t04_test.go` | Verifies issue #83 T04-A transport contract: an evidence-gap-only audit returns `isError=false` with `unverified` coverage and per-statement `evidence_gaps`, while a mixed gap+unsupported batch keeps `isError=true` |
| `audit_ordered_drop_a3_test.go` | Verifies the T05-A3 MCP contract under the offline five-rule policy: the drop-recreate first path returns `isError=false`/review with only the leading CREATE's `unknown_table_state` gap while the DROP and rebuilt followers stay complete, and isolated DROP/`DROP TABLE IF EXISTS` calls return `isError=false` with exactly one `ddl.table.drop.exists.require` `unknown_table_state` gap requiring `target_table.existence` and zero findings |
| `audit_ordered_modify_a4_test.go` | Verifies the T05-A4 MCP contract under the offline four-rule policy: `VARCHAR(10) → 20 → 15` returns `isError=false`/`reject` with one `source_length=20`/`target_length=15` blocker; an isolated unknown MODIFY returns `isError=false`/`review` with existence and `missing_source_column` gaps and zero findings; an unknown dialect returns `isError=true` with `bad_request` |
| `audit_ordered_drop_column_a6_test.go` | Verifies the T05-A6 MCP contract under the offline six-rule policy: the first path returns `isError=false`/`review` with only the CREATE gap, and `ix_removed(obsolete)` returns `isError=false`/`reject` with one index-column blocker |
| `audit_resource_limit_a7_test.go` | Verifies the T05-A7 MCP contract: a 1025-statement TiDB `audit_sql` call returns `isError=true` with the `bad_request` diagnostic envelope, the retained `review`/`incomplete` result keeping the first 1024 statements complete and one `audit.resource_limit` entry with ordered_state metadata |
| `audit_version_t04b_test.go` | Verifies issue #83 T04-B transport contract: `target_version` projects the canonical `version` block under `isError=false`, malformed or mismatched input returns `isError=true` as a `bad_request`-shaped tool error, and missing/out-of-range versions produce bounded `evidence_gaps` |
| `server_ddl_lifecycle_mysql_test.go` | Verifies MCP lifecycle findings for MySQL/TiDB DDL, including `isError=true` tool errors for supported statements that still carry extracted-but-unaudited option aspects (sequence option lists, per-spec account `identified` auth); T20 promotes TiDB `CREATE PLACEMENT POLICY` out of that set — it now audits through the placement outcome (issue #99) |
| `tool_errors.go` | Selects stable MCP error codes and bounded no-leak client messages for audit, configuration, `connresolve.Error` validation, and `connresolve.Classify` TLS handshake failures |

## Exports

- `AuditSQLParams`
- `Config`
- `LoggingFlagSet`
- `RunOptions`
- `Run(args, stdout, stderr, version) int`
- `RunWithOptions(args, stdout, stderr, version, opts) int`
- `LoggerConfigFromRuntimeAndFlags(...)`
- `ParseMetadataConnectTimeout(runtime)`
- `NewServer(config)`
- `ResolveAuditConnection(params, options)`

## Notes

- The MCP layer stays thin and reuses shared DeltaScope audit, rule-catalog, metadata-preparation, and direct-connection helper logic.
- `audit_sql` `content[0].text` is a compact finding summary (verdict, counts, offline existence caveat when present, `[level] rule_id: message`, suggestion). `structuredContent` stays the full public result plus MCP `context`. Offline `context` includes `note` / `unproven`; metadata-aware `context` omits them. The text is not a second JSON copy and does not dump skipped rules or echo the audited SQL.
- `list_rules` returns compact catalog rows (`rule_id`, `level`, `dialect`, `kind`, `summary`) plus a text table, with optional filtering (`query`, `dialect`, `level`, `kind`, `category`, `preset`) and pagination (`limit`, `offset`, `total`, `has_more`); empty `{}` returns the full catalog for backward compatibility. `describe_rule` remains the full-body tool. `content[0].text` is the text-only surface and is not a second JSON copy of `structuredContent`.
- `query_access_surface_contract_test.go` is the MCP proof that Query Access remains absent from the tool list; no Query Access MCP tool is introduced. `get_capabilities` declares the gap as `query_access: { available: false, surfaces: ["cli", "http"] }`.
- The current scope supports stdio MCP bootstrap, offline audit for MySQL, TiDB, PostgreSQL, and ClickHouse, plus metadata-aware audit (with optional strict TLS via `tls_mode` / `tls_ca_file`) across all four dialects on PG-capable builds.
- Connection-backed PostgreSQL MCP audit requests follow the same shared metadata-preparation path as the other transports and should preserve explicit metadata-aware context rather than downgrading silently.
- `get_capabilities` is MCP-client-facing and summarizes transport, official tool names, Query Access unavailability on MCP (`query_access.available` is `false`; `query_access.surfaces` is the stable list `cli`, then `http`), audit modes, dialect support, top-level and connection inputs (including `connection.database`, `connection.connect_timeout`, `connection.tls_mode`, and `connection.tls_ca_file`), audit result fields, context fields (`mode`, `dialect`, `dialect_source`, `schema`, `schema_source`, `metadata_source`, `note`, `unproven`), metadata features, and the stable structured error codes the server advertises (`bad_request`, `connection_invalid`, `connection_failed`, `config_invalid`).
- Audit results also carry additive `unsupported` (`[]spec.UnsupportedDetail`) and `diagnostics` (`[]spec.Diagnostic`) arrays. Parser-error tool results retain valid audited statements/findings, the shared partial-result review floor, and normal MCP context inside `structuredContent`, add a bounded code/message, and remain errors so clients cannot treat a partial audit as success; empty arrays are omitted and are not listed in `result_fields`.
- `connect_timeout` is an accepted direct and named connection input (duration string like `5s`) and is advertised as `connection.connect_timeout`; empty/omitted/`0s` falls back to runtime config default, invalid/negative values return `connection_invalid`.
- In addition to the structured errors `get_capabilities` advertises, recovered tool panics return `internal_error`; this code is not part of the advertised `structured_errors` list.
- Audit errors use bounded messages in both `content[0].text` and `structuredContent.message`, keeping driver output, endpoints, credentials, and local file paths out of those fields.
- `tool_errors.go` maps `connresolve.Error` validation failures (including `connect_timeout`, `tls_mode`, and `tls_ca_file`) to bounded `connection_invalid` messages and maps `connresolve.Classify` TLS handshake failures to bounded `connection_failed` messages without echoing paths, errno, PEM content, endpoints, or credentials.

## Dependencies

- Upstream: `cmd/deltascope-mcp`, `cmd/deltascope` (multi-call dispatch)
- Downstream: shared audit/rule-catalog layers under `pkg/deltascope`, metadata helpers under `internal/interfaces/metadata`, `internal/application/connresolve`, and other `internal/...` adapter layers

## Update Rule

- If members/interfaces/dependencies change, update this file in same change.
