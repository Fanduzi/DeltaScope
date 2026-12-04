# Decision: Built-in policy presets and safe incremental config overrides

Date: 2026-12-05
Status: Accepted
Related milestone/version: DX CI foundation, DX-T2 (#153)
Related commits: DX-T2 changes on `milestone/dx-ci-foundation`
Related tests: `internal/domain/policy/presets_test.go`, `internal/infrastructure/config/viper/loader_test.go`, `internal/application/policy/load_test.go`, `internal/application/configlint/lint_test.go`, `internal/application/configstatus/status_test.go`, `internal/application/audit/preset_test.go`, `internal/application/audit/preset_postgresql_tag_test.go`, `pkg/deltascope/audit_preset_test.go`, `internal/interfaces/cli/preset_test.go`, `internal/interfaces/http/audit_preset_test.go`, `internal/interfaces/mcp/audit_preset_test.go`
Related docs: [Configuration reference](../reference/config.md), [CLI reference](../reference/cli.md), [HTTP API reference](../reference/http-api.md), [v0.360.0 config UX record](2026-06-20-v0.360.0-config-rule-explain-ux.md)

## Context

DeltaScope's Default Policy (`policy.Default()`) enables opinionated house-style, naming, comment, and blanket DDL ban checks alongside high-signal production safety checks. Teams adopting DeltaScope in CI often want safety-only or balanced baselines without maintaining hundreds of hand-edited rule blocks.

At the same time, YAML `rules:` entries use whole-rule replacement: omitting `enabled` or `params` zeroes them out and can silently turn a rule OFF. The [v0.360.0 config UX decision](2026-06-20-v0.360.0-config-rule-explain-ux.md) documented that footgun and added lint warnings and copy polish, while noting that introducing merge semantics would require a dedicated decision record.

## Decision

1. **Built-in policy presets (`internal/domain/policy`)**:
   - Define `Preset` with three values: `safety`, `standard`, and `strict`.
   - `strict` and empty (`""`) return `policy.Default()` verbatim so callers that omit a preset see zero behavior change.
   - `standard` starts from `Default()` and disables opinionated comments/audit-column requirements, explicit MySQL table defaults, opinionated PK/column type/default style checks, structured naming `*.prefix`/`*.suffix`/`*.contains`/`*.pattern` rules (keeping `*.keyword.forbid` and `*.name.max_length` enabled), and blanket DDL bans (`foreign_key`, `partition`, `create_like`, `create_as`, `view.create/drop`, `alter.change_column/modify_column/rename_index`).
   - `safety` starts from `standard` and additionally disables soft advisory limits (including both `ddl.index.columns.max_count` and `ddl.alter.add_index.columns.max_count`), alter-merge guidance, pure `*.notice` lifecycle rules, and non-destructive DML restrictions (`insert.rows.max_count`, `limit`, `order_by`, `subquery`, `insert.select`, `insert.on_duplicate`), while keeping `dml.replace.forbid` (destructive delete-and-insert / FK cascade risk), the 6 `*.notice` rules that emit blockers for proven refusals and/or Audit Evidence Gaps (`ddl.mysql.server.{create,alter,drop}.notice`, `ddl.alter.keys_toggle.notice`, `ddl.constraint.check.{not_enforced,ignored}.notice`), and all high-signal data-loss, lock/rewrite, security-definer, existence, validity, compatibility, keyword, and redundant-index checks enabled.
   - Disabled rules keep their default `Level` and `Params` intact so re-enabling them later requires only `enabled: true`.

2. **Safe incremental YAML schema (`preset:` + `overrides:`) and strict `yaml/v3` decoding**:
   - Extend policy YAML files to accept optional top-level `preset:` and `overrides:` alongside existing `rules:`.
   - Decode YAML in the shared policy load path (`internal/infrastructure/config/viper/loader.go`) using `go.yaml.in/yaml/v3` with `dec.KnownFields(true)` (treating empty/comment-only `io.EOF` documents as empty configs) rather than Viper's case-folding / null-and-empty-map-dropping unmarshaler. Expose `LoadPolicyBytesWithPreset` / `application/policy.LoadBytesWithOptions` so `configstatus` reads a config file once.
   - `overrides:` performs field-level merge onto the resolved preset baseline (or catalog defaults for opt-in catalog-only rules such as `dml.impact.*`): only explicitly present `enabled`, `level`, and individual `params` keys overwrite the base rule policy; omitted fields keep their baseline values.
   - Legacy `rules:` retains exact whole-rule replacement semantics without breaking existing configs or tests, while failing closed on unrecognized non-empty `level` values.
   - Loading fails closed on unknown top-level keys (including empty maps such as `presets: {}`), uppercase keys (no case-folding), unknown keys inside `rules:`/`overrides:` entries (including `severity: null`), invalid preset names (`ErrInvalidPreset`), conflicting caller vs file presets (`ErrPresetConflict`), any rule ID appearing in both `rules:` and `overrides:` (including empty `rules: {id: {}}` entries), and inside `overrides:` unknown rule IDs, invalid or empty `level` values (`level` must be `blocker`, `warning`, or `notice`), unknown param keys, and param type mismatches.

3. **Relationship to v0.360.0 (`2026-06-20-v0.360.0-config-rule-explain-ux.md`)**:
   - This decision complements rather than breaks the v0.360.0 UX contract. `rules:` replacement semantics, `config lint` replacement-hazard copy, and `config status` JSON fields remain intact.
   - `config lint` accepts optional `--preset` (`configlint.Request.Preset`), enforces `ErrInvalidPreset` and `ErrPresetConflict`, evaluates replacement-hazard warnings for `rules:` against the resolved preset baseline (caller `Request.Preset` when the file omits `preset:`, file `preset:`, or `strict`), appends `--preset <preset>` to its `config status` handoff when `--preset` is supplied, and emits zero replacement warnings for `overrides:`.
   - `config status` accepts optional `Preset`, reads the config file once and loads effective policy through `application/policy.LoadWithOptions` / `LoadBytesWithOptions`, and explains `overrides:` as incremental field-level merge distinct from `rules:` whole-policy replacement.

4. **Shared audit and transport surfaces**:
   - Forward optional `Preset` through `internal/application/audit.Request`, `pkg/deltascope.Request`, CLI (`audit`, `config init`, `config lint`, `config show-default`, `config status`), HTTP (`POST /v1/audit`, `GET /v1/capabilities`), and MCP (`audit_sql`, `get_capabilities`).
   - Keep `--preset` off `query-access` so Query Access flag isolation remains intact.
   - Run CLI and MCP preset/config preflights (`policy.ParsePreset` plus `application/policy.LoadWithOptions` when a config file is supplied) next to `spec.ValidateTargetVersion` BEFORE resolving or opening any live metadata database connection so invalid or conflicting presets are never masked by connection errors.
   - Preserve the HTTP client vs server error boundary: invalid client `preset` and `ErrPresetConflict` return HTTP `400` `bad_request` without leaking server paths, whereas a broken server policy YAML file (including an invalid `preset:` inside the server's own config file when the client omitted or supplied a valid `preset`) returns HTTP `500` `config_invalid` (`"invalid policy configuration"`).
   - `deltascope config init --preset <name>` emits a compact starter YAML with `preset:` and commented `overrides:` examples; `config init` without `--preset` retains the legacy full template.

## Rationale

- Keeping empty/`strict` identical to `policy.Default()` guarantees zero surprise for existing pipelines while letting new and migrating teams adopt `safety` or `standard` in one flag or one YAML line.
- Separating incremental `overrides:` from legacy `rules:` eliminates the partial-override footgun for new configs without silently changing the meaning of existing `rules:` files.
- Treating caller vs file preset disagreement as an explicit conflict error (`ErrPresetConflict`) prevents silent policy drift between CLI/HTTP/MCP callers and committed YAML files.

## Public Contract

- Go SDK (`pkg/deltascope`): `Request.Preset string`, `ErrInvalidPreset`, `ErrPresetConflict`.
- YAML config: optional top-level `preset: safety|standard|strict` and `overrides:` map; strict `yaml/v3` `KnownFields(true)` decoding rejects unknown keys, uppercase keys, `rules:`/`overrides:` overlap, and invalid override rule IDs, levels (including `""`), and params.
- CLI: `--preset` on `audit`, `config init`, `config lint`, `config show-default`, and `config status`; invalid or conflicting presets exit `2` (`exitUser`) and run before opening any metadata DB connection on `audit`.
- HTTP: optional `preset` on `POST /v1/audit` (advertised in `GET /v1/capabilities` `top_level_inputs`); invalid client presets or conflicts with server config return HTTP `400` `bad_request`, while invalid server config files (including an invalid server-file `preset:`) return HTTP `500` `config_invalid`, with bounded messages that never leak server config paths.
- MCP: optional `preset` on `audit_sql` (advertised in `get_capabilities` `top_level_inputs`); invalid or conflicting presets fail preflight before opening metadata connections and return structured `bad_request` tool errors.
- No `severity` field is introduced anywhere; `level` remains the public priority field.

## Deferred / Out Of Scope

- Changing Default Policy away from `strict` (`policy.Default()`).
- Removing or altering legacy `rules:` whole-policy replacement semantics.
- User-defined named presets or multi-file config inheritance.
- Exposing `--preset` on `query-access`.

## Verification Evidence

- Domain preset tests (`internal/domain/policy/presets_test.go`) assert every disabled/kept rule ID exists in `Default()` without duplicates, `strict`/empty equals `Default()`, `safety ⊆ standard ⊆ strict`, the 6 blocker/evidence-gap `*.notice` rules (`ddl.mysql.server.{create,alter,drop}.notice`, `ddl.alter.keys_toggle.notice`, `ddl.constraint.check.{not_enforced,ignored}.notice`) and `dml.replace.forbid` stay enabled in `safety`, all other pure `*.notice` lifecycle rules and `ddl.alter.add_index.columns.max_count` are disabled in `safety`, and all safety/existence/validity/compatibility/keyword/redundant-index guards remain enabled.
- Shared loader, `apppolicy`, `configlint`, `configstatus`, and `audit` tests cover preset precedence, `ErrInvalidPreset`, `ErrPresetConflict`, strict `yaml/v3` `KnownFields(true)` rejection of uppercase keys, `presets: {}`, `severity: null`, and empty-map `rules:`/`overrides:` overlap, single-read bytes loading, fail-closed `overrides:` validation (misspelled `level: warnng`, empty `level: ""`, unknown rule IDs, unknown params, invalid param types), `config lint --preset`, field-level `overrides:` merge (including catalog-only `dml.impact.rows.max_count`), and legacy `rules:` replacement.
- Audit, SDK, CLI, HTTP, and MCP tests (including PostgreSQL-tagged tests) verify real-world MySQL and PostgreSQL `CREATE TABLE`, `DELETE FROM users`, non-concurrent PG `CREATE INDEX`, `config init --preset` strict-lint round-trip, `config lint --preset`, `config show-default --preset`, `config status --preset`, HTTP `400 bad_request` (client invalid/conflicting preset) vs `500 config_invalid` (invalid server-file `preset:`), CLI/MCP pre-connection preset and conflict preflights, and Query Access flag isolation.
- Executed verification gates (all passed):
  - `make test`: PASS (all packages OK).
  - `make pg-unit-test-gates`: PASS (`CGO_ENABLED=1 go test -tags postgresql -count=1` across all 7 PG-tagged packages OK).
  - `make sql-corpus-gates`: PASS (`internal/application/audit` corpus tests OK).
  - `make ddl-inventory-gate`: PASS (`TestDDLInventoryContract` OK).
  - `make ddl-coverage-catalog-test`: PASS (`TestDDLCoverageCatalog` with `-tags postgresql` OK).
  - `make docs-example-gates`: PASS (`docs-examples: PASS`).
  - `LINT_CACHE=$(mktemp -d) && trap 'rm -rf "$LINT_CACHE"' EXIT && GOLANGCI_LINT_CACHE="$LINT_CACHE" golangci-lint run && CGO_ENABLED=1 GOLANGCI_LINT_CACHE="$LINT_CACHE" golangci-lint run --build-tags=postgresql`: PASS (`0 issues.` on both passes).
  - `test -z "$(git diff --name-only -z -- '*.go' | xargs -0 gofmt -l)"`, untracked `*.go` `gofmt -l`, and `git diff --check`: PASS (no formatting or whitespace issues).

## Consequences

- Future new rules added to `Default()` are enabled in `strict` automatically; if a new rule is purely stylistic or ends in `.notice`, review whether `standardDisabledRuleIDs`, `safetyExtraDisabledRuleIDs`, or `safetyKeptNoticeRuleIDs` should include it (`.notice` rules outside `safetyKeptNoticeRuleIDs` are disabled in `safety` automatically).
- Shared policy loading, `config lint`, and `config status` all stay in lockstep on strict `go.yaml.in/yaml/v3` `KnownFields(true)` decoding, preset conflict detection, `rules`/`overrides` overlap rejection, and fail-closed `overrides:` validation.

## Links

- Issue: [#153](https://github.com/Fanduzi/DeltaScope/issues/153)
- Prior UX decision: [2026-06-20-v0.360.0-config-rule-explain-ux.md](2026-06-20-v0.360.0-config-rule-explain-ux.md)
- Tests: `internal/domain/policy/presets_test.go`, `internal/application/audit/preset_test.go`, `internal/interfaces/cli/preset_test.go`, `internal/interfaces/http/audit_preset_test.go`, `internal/interfaces/mcp/audit_preset_test.go`
- Docs: [config.md](../reference/config.md), [cli.md](../reference/cli.md), [http-api.md](../reference/http-api.md)
