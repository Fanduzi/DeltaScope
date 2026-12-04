# GitLab Code Quality Output Module

Renders audit results as one GitLab Code Quality JSON array. File-backed findings and parser diagnostics use their own paths and file-local lines. Their SHA-256 fingerprints include the file path and local position.

## Files

| File | Responsibility |
|------|----------------|
| `render.go` | Converts findings and located parser-error diagnostics (`spec.DiagnosticParserError`) into deterministic GitLab Code Quality issues |
| `render_test.go` | Verifies finding mapping, fingerprints, locations, no-leak behavior, and parser-error issues |

## Exports

- `Render(report.Result, Options) ([]byte, error)`
- `Options` — optional source path; defaults to `deltascope.sql`

## Dependencies

- Upstream: CLI audit format dispatch
- Downstream: `internal/domain/report`, `internal/domain/rule`, `internal/domain/spec`

## Update Rule

- If members/interfaces/dependencies change, update this file in the same change.
