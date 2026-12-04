# Decision: Composite action output and PR comment contract

Date: 2026-12-05
Status: Accepted
Related milestone/version: DX CI Foundation, [DX-T3 (#154)](https://github.com/Fanduzi/DeltaScope/issues/154)
Related commits: DX-T3 on `milestone/dx-ci-foundation`
Related tests: `scripts/test_action_yml.py`
Related docs: Bilingual Quick Start, audit capability matrices, GitHub Actions workflow example

## Context

The composite action wrapped raw CLI output in each per-file result. Workflows
need structured results they can consume without copying SQL or diagnostics into
outputs. PR authors also need a summary that stays current across repeated runs.

## Decision

Replace the raw-output wrapper with a projection of CLI audit JSON. Reuse the CLI
renderers for annotations and the job summary when a file has a valid verdict.
The composite action supports opt-in PR comment upsert. The CLI workflow example
continues to use `contents: read` per the [CI/PR review UX decision](2026-06-18-v0.330.0-ci-pr-review-ux.md).

Summarize the audit contracts in both Quick Starts and retain their full detail
in the audit capability matrices. Both Quick Starts retain the `evidence_gaps`
fields `rule_id`, `reason_code`, and `required_facts`.

## Rationale

The projection gives workflows a stable schema and keeps CLI diagnostics in the
job log. Skipping renderers when no verdict is available prevents a rejected
invocation from producing a clean audit summary. The comment marker lets the
action update an existing summary, and continuing after a `PATCH` `403` prevents
another user's comment with the same marker from blocking the update.

## Public Contract

- `outputs.result` is an array of `{file, exit_code, verdict, coverage, summary,
  findings}`. Each finding has `{level, rule_id, message}`. The action excludes
  raw SQL and stderr. An unusable CLI report yields null `verdict`, `coverage`,
  and `summary`, plus an empty `findings` array. CLI stderr goes to the job log.
- Per-file CLI exits determine the audit step exit in order `3 > 2 > 1 > 0`.
  Partial reports with exit `2` or `3` keep their verdict and coverage when shown
  alongside the exit code. `annotations` accepts `true` or `false` after
  trimming and lowercasing.
- Workflows opt into commenting by providing comment write access on pull
  requests with a nonempty token. The action scans paginated comments for the
  leading `<!-- deltascope-sql-audit-comment -->` marker. It skips matching
  comments that return `403` on `PATCH`, then posts if none can be updated.
  A `POST` `403` produces a warning and exits successfully.
- The comment shows up to 50 files, with unsuccessful audits and non-pass
  verdicts first, and up to 15 blockers and warnings. It has a 60,000-character
  cap that preserves the marker and adds a truncation notice.

## Deferred / Out Of Scope

GitHub App auth and commenting from the CLI workflow example remain out of
scope. The CLI JSON and audit engine contracts remain in their existing owners.

## Verification Evidence

The action suite runs the embedded scripts with a fake CLI and loopback GitHub
API. It covers exit precedence, stderr isolation, nullable report fields,
comment size and Markdown escaping, paginated updates, and error handling for
`403`, `500`, and network failures. The docs-example and release-surface gates
check the example workflow and release pins.

## Consequences

Consumers of the legacy `output` field must migrate to the structured fields.
The capability matrices are the reference for the full audit contracts.

## Links

- Action and tests: [action.yml](../../action.yml), [test_action_yml.py](../../scripts/test_action_yml.py)
- Workflow example: [github-actions.yml](../examples/github-actions.yml)
- Audit contracts: [English](../reference/audit-capability-matrix.md), [简体中文](../reference/audit-capability-matrix.zh-CN.md)
