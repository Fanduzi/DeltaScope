# DeltaScope v1.2.0 Release Notes

Release date: 2026-12-24

DeltaScope v1.2.0 adds native line-preserving single-file Goose and dbmate migration directive framing across all four dialects and public surfaces, mixed-width numeric migration sorting, and baseline-aware `--git-diff` incremental pull-request auditing on the CLI and GitHub Action. Offline audits need no database connection and never execute submitted SQL.

## Line-preserving Goose and dbmate migration framing

- Audits now frame single-file Goose (`-- +goose Up`/`Down`, `StatementBegin`..`StatementEnd`, `ENVSUB ON`/`OFF`) and dbmate (`-- migrate:up`/`down`) migration directives across MySQL, TiDB, PostgreSQL, and ClickHouse by masking non-`Up` lines and directive comments with spaces in place while preserving newline bytes.
- Statement and finding locations keep their exact 1-based physical file line numbers across CLI (`markdown`, `json`, `github-actions`, `github-summary`, `sarif`, `gitlab-codequality`), Go SDK (`pkg/deltascope.Request.MigrationFormat`), HTTP (`POST /v1/audit` `migration_format`), and MCP (`audit_sql` `migration_format`), eliminating external `Up`-extraction wrapper scripts.
- `auto` (default) activates framing only on top-level directive comment lines outside SQL string literals, quoted identifiers, dollar-quoted blocks, and block comments, masking pre-`Up` prelude lines and rejecting malformed directives such as unclosed `StatementBegin` or unbalanced `ENVSUB ON` fail-closed (`ErrMalformedMigrationDirective`). Pass `none` to audit raw file text without directive framing, or `goose` / `dbmate` to pin a specific tool grammar.

## Numeric migration sorting and `--git-diff` incremental PR audits

- `--sort lexical|numeric` (`lexical` default) orders discovered SQL files within the same parent directory by leading decimal prefix (`^([0-9]+)[_.]`) when set to `numeric`, keeping mixed-width migration chains such as `0001_`..`0053_` followed by `00054_`..`00061_` in chronological schema evolution order.
- `--git-diff <range>` on `deltascope audit` and `git-diff` on `Fanduzi/DeltaScope@v1.2.0` filter candidate SQL files against `git diff --name-only --diff-filter=ACMR` without shell invocation, rejecting leading-dash ranges fail-closed. When zero `.sql` files changed in the revision range, the audit reports `verdict=pass` with zero statements and exits `0`.
- Combining `--order ordered --git-diff <range>` replays unchanged predecessor migrations as `BaselineOnly` schema context (`Prospective Schema State` on MySQL, TiDB, and PostgreSQL) while suppressing baseline findings, global findings, inline suppression records, evidence gaps, `unsupported` entries, `files` entries, and `summary` counts so pull requests report only the migrations changed in `<range>`.

[Migration directives and incremental Git diff audit decision](../decisions/2026-12-21-v1-2-0-migration-directives-and-git-diff-audit.md)
