# SARIF Output Module

Renders audit results as one SARIF 2.1.0 run. File-backed findings, suppressions, and parser diagnostics use per-item artifact URIs and file-local positions.

## Files

| File | Responsibility |
|------|----------------|
| `render.go` | Converts active findings, inline suppressed findings (`suppressions: [{kind: "inSource", justification}]` pointing at the 1-based authorizing directive line `SuppressedFinding.Line`, with registered `tool.driver.rules` descriptors), and located parser-error diagnostics (`spec.DiagnosticParserError`) into SARIF 2.1.0 JSON |
| `render_test.go` | Verifies SARIF schema, finding levels, diagnostic locations, rule metadata, and no-leak behavior |
| `inline_suppression_test.go` | Verifies SARIF 2.1.0 `inSource` suppression entries, catalog-backed rule descriptor registration, and omission when absent |

## Exports

- `Render(report.Result, Options) ([]byte, error)`
- `Options` — optional source artifact `Path` and SARIF `tool.driver.version` (`Version`)

## Dependencies

- Upstream: CLI audit format dispatch
- Downstream: `internal/domain/report`, `internal/domain/rule`, `internal/domain/rule/catalog`, `internal/domain/spec`

## Update Rule

- If members/interfaces/dependencies change, update this file in the same change.
