# Application Policy Module

Application wrapper for loading effective audit policy.

## Files

| File | Responsibility |
|------|---------------|
| load.go | Loads effective policy and carries a preflight-loaded policy to the audit in its request context |
| load_test.go | Verifies default, YAML, preset, and preset-conflict loading |

## Exports

- `LoadOptions`
- `Load(path string)`
- `LoadWithOptions(opts LoadOptions)`
- `WithLoadedPolicy(ctx, opts, policy)`
- `LoadForAudit(ctx, opts)` reuses a preflight policy when the path and preset match
- `LoadBytesWithOptions(content []byte, preset string)`
- `ErrInvalidPreset`
- `ErrPresetConflict`

## Dependencies
- Upstream: audit use cases and transport preflights
- Downstream: `internal/domain/policy`, `internal/infrastructure/config/viper`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
