# Application Policy Module

Application wrapper for loading effective audit policy.

## Files

| File | Responsibility |
|------|---------------|
| load.go | Delegates policy loading (with optional preset and config file) to infrastructure-backed config adapters and re-exports preset error sentinels |
| load_test.go | Verifies default, YAML, preset, and preset-conflict loading |

## Exports

- `LoadOptions`
- `Load(path string)`
- `LoadWithOptions(opts LoadOptions)`
- `LoadBytesWithOptions(content []byte, preset string)`
- `ErrInvalidPreset`
- `ErrPresetConflict`

## Dependencies
- Upstream: future CLI and application audit use cases
- Downstream: `internal/domain/policy`, `internal/infrastructure/config/viper`

## Update Rule
- If members/interfaces/dependencies change, update this file in same change.
