# Policy Config Loader Module (`viperconfig`)

Strict presence-preserving YAML policy loader for DeltaScope (`go.yaml.in/yaml/v3` with `KnownFields(true)`).

## Files

| File | Responsibility |
|------|---------------|
| loader.go | Loads built-in presets and applies optional YAML `preset:`, optional `inline_suppression:` (`enabled`, `allow_blocker` with pointer-backed default preservation), validated incremental `overrides:` (checking rule IDs against policy/catalog, valid non-empty levels, and param keys/types through shared `internal/domain/policy` helpers, falling back to catalog defaults for opt-in catalog-only rules), and legacy whole-rule `rules:` replacement with fail-closed `KnownFields(true)` decoding, conflict, and overlap checks |
| loader_test.go | Verifies default loading, preset precedence/conflicts, `inline_suppression:` partial subfields and strict unknown-key/type rejection, incremental `overrides:` merge and validation, legacy `rules:` replacement, strict case-sensitive/null/empty-map rejection, single-read bytes loading, and overlap checks |

## Exports

- `LoadPolicy(path string)`
- `LoadPolicyWithPreset(path string, preset string)`
- `LoadPolicyBytesWithPreset(content []byte, preset string)`

## Dependencies
- Upstream: `internal/application/policy`
- Downstream: `internal/domain/policy`, `internal/domain/rule`, `internal/domain/rule/catalog`, `go.yaml.in/yaml/v3`

## Shared validation

`CheckRuleOverrideOverlap`, `ValidateRuleParams`, `ParamTypeMatches`, and
`CloneParams` come from `internal/domain/policy` and are shared with `configlint`
and `configstatus`, so error text and accepted param types cannot drift.

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
