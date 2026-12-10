# Keep incomplete SQL, failed metadata probes, and HTTP panics at their owning boundaries

Date: 2026-12-11 · Status: Accepted · Milestone: v1.0.2 · [Issue #166](https://github.com/Fanduzi/DeltaScope/issues/166)

## Decision and rationale

- A MySQL-family supplement can claim only a complete token stream. If a quote or block comment has no terminator, discard the entire stream rather than trying to decode the last token or match a prefix. The base grammar remains responsible for diagnosing the original input. This extends the [unclosed-comment precedent](2026-12-08-v1-0-1-quality-hardening.md).
- Metadata preparation owns an opened client until it returns a prepared audit. A failed dialect probe closes the client before either returning or trying another protocol. Production and injected openers follow the same ownership path.
- Gin recovery cannot catch a panic on the audit worker's stack. Recover there, report the failure on the buffered result channel, and leave response writes to the request goroutine. Neither recovery path logs panic values or dumps headers; either may contain credentials or SQL.

## Public contract and consequences

Malformed quoted DDL returns a parser error, not facts based on a truncated name. HTTP audit returns `400` for parser diagnostics and `500 internal_error` for a recovered panic. Existing request deadline handling still applies.

Prometheus labels use registered route templates and standard HTTP methods; unknown paths share `unmatched` and unknown methods share `OTHER`. Dashboards cannot depend on distinct unmatched paths. Disabling metrics disables collection as well as the endpoint. Server read-header/read/write/idle timeouts are 10/30/60/120 seconds; they bound socket I/O independently of the handler deadline.

Interactive installer prompts use stderr. The selection function's stdout contains only the chosen binary names so command substitution cannot treat menu text as an archive member.

## Scope and evidence

No new SQL forms, audit rules, error-envelope fields, installer flags, or timeout settings. Regression coverage exercises [parser rejection and token decoding](../../internal/infrastructure/parser/tidb/parser_test.go), [client cleanup for explicit, configured, and automatic dialects](../../internal/application/auditmeta/prepare_test.go), [HTTP panic containment, metrics, and transport defaults](../../internal/interfaces/http/handler_test.go), and [installer selection through a pseudo-terminal](../../scripts/test_install.sh). The installer suite passed on macOS and Linux.
