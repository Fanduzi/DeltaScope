# Application Config Status Module

Derives the effective status of one shipped rule under the built-in default policy and an
optional YAML config file. This is the core data layer for the future
`deltascope config status <rule-id>` CLI command.

## Files

| File | Responsibility |
|------|---------------|
| `status.go` | `Inspect` derives ON/OFF, Loaded, effective level, default vs current snapshots, config effect (distinguishing incremental `overrides:` from whole-rule `rules:` replacement), preset resolution, strict `inline_suppression:` raw YAML acceptance, and FK-forbid suppression for one rule via rulepresence |
| `status_test.go` | Verifies default-only, preset-only, incremental `overrides:`, replacement-danger, conflict/validation, shared-helper validation, cloning, JSON, default-disabled catalog-only rules, and FK-forbid suppression |

## Exports

- `Request` — `{ RuleID, ConfigPath, Preset }`
- `Result` — `{ RuleID, Status, Default, Current, ConfigEffect, Suppression, RuleDetailsCommand }`
- `RuleStatus` — `{ Enabled, Level, State, Loaded }`
- `RulePolicySnapshot` — `{ Enabled, Level, Params }`
- `ConfigEffect` — `{ HasConfig, HasOverride, ChangedFields, Messages }`
- `Suppression` — `{ Reason, By }` for enabled Default Policy rules that are not Loaded
- `Inspect(ctx, Request) (Result, error)`

## What it does

- Reads the built-in default policy (`policy.Default`) and the rule catalog
  (`catalog.Lookup`). Catalog-only opt-in rules are inspectable as default-disabled
  even when Default Policy does not include them.
- Loads the effective policy via the shared `apppolicy.LoadWithOptions` (when no config path is
  supplied) or `apppolicy.LoadBytesWithOptions` (reading the YAML config file once when a config
  path is supplied), and uses its output **verbatim** as the "current" snapshot.
- Compares default versus current `enabled`, `level`, and params, producing deterministic
  `ChangedFields` (`enabled`, `level`, then `params.<key>` alphabetically) and messages.
- Validates the config with the same semantics as `deltascope config lint` (unknown rule,
  invalid level, unknown param, param type mismatch) so malformed configs error instead of
  producing partial status.
- Clones all params maps through `policy.CloneParams` before returning; it never mutates the default or effective policy.
- Reports `status.loaded` separately from `status.enabled`. Under the shipped baseline the three
  `ddl.constraint.foreign_key.name.*` rules stay enabled and are not Loaded; `suppression.reason`
  is `fk_forbid`. Catalog-only `dml.impact.*` rules are inspectable as default-disabled without
  a suppression.

## What it does not do

- It does not run an audit.
- It does not parse SQL.
- It does not connect to a database.
- It does not add a `severity` field; the public priority field is `level`.
- It does not modify shared policy loading or audit behavior.

## Config semantics: incremental `overrides:` vs whole-rule `rules:`

The "current" snapshot matches what the audit path actually applies. Entries under `overrides:`
perform safe field-level merge onto the resolved preset baseline (preserving omitted fields), while
mentioning a rule under legacy `rules:` replaces its entire `RulePolicy` so omitted fields become
zero values (`enabled` -> `false`, `level` -> `""`, `params` -> empty). `Inspect` surfaces both
distinctions faithfully rather than hiding whole-rule replacement hazards. See
`docs/decisions/2026-06-14-v0.310.0-rule-config-status.md` and
`docs/decisions/2026-12-05-dx-t2-policy-presets-and-overrides.md`.

## Dependencies

- Upstream: `internal/interfaces/cli`
- Downstream: `internal/application/policy`, `internal/application/rulepresence`, `internal/domain/policy`, `internal/domain/rule`,
  `internal/domain/rule/catalog`

## Update Rule

- If members, interfaces, or dependencies change, update this file in the same change.
- Overlap, param type, and param clone helpers come from `internal/domain/policy`, shared
  with `configlint` and the viper loader; change shared validation semantics there.
