# Decision: Recognize database-provided values in default policy checks

Date: 2026-12-05
Status: Accepted
Related milestone/version: DX CI foundation, DX-T1 (#152)
Related commits: DX-T1 commit on `milestone/dx-ci-foundation`
Related tests: DDL rule tests, SQL corpus, DDL coverage census and T36 golden manifest
Related docs: [Rule reference](../reference/rules.md) and [DDL coverage](../reference/ddl-coverage.md)

## Context

The default policy requested explicit defaults for generated values and inline comments for PostgreSQL tables. It also rejected 64-bit serial keys and warned about literal defaults that PostgreSQL 11 and later can add without rewriting existing rows.

## Decision

- Exempt auto-increment, auto-random, identity, generated and PostgreSQL serial columns from the explicit-default check. An authored `DEFAULT NULL` satisfies the check. The BLOB/TEXT-like exemption includes JSON.
- Accept PostgreSQL `bigserial` and `serial8` as bigint keys, including `pg_catalog`-qualified spellings. Smaller serial keys still trigger the bigint rule.
- Apply inline table and column comment checks to MySQL and TiDB. PostgreSQL authors comments separately with `COMMENT ON`.
- Skip the PostgreSQL `ADD COLUMN … NOT NULL DEFAULT` rewrite advisory for a classified literal. Keep the advisory for other kinds, including `NULL` and missing classification.
- Render the action once in summaries such as `Require DDL column comment`. Keep the existing allowlist wording.

## Rationale

The normalized column facts distinguish database allocation, generation and literals. A function-call node alone cannot establish volatility. Both `now()` (stable) and volatile calls therefore remain subject to review.

## Public Contract

The Rule Catalog exposes the dialect scope of the inline comment checks. Loaded continues to describe registration for the configured policy. Discovery surfaces and finding explanations share the revised summaries. Rule IDs and policy keys remain stable.

## Deferred / Out Of Scope

Enforcing a PostgreSQL comment policy across statements would require tracking `COMMENT ON`. Resolving function volatility would require facts beyond the normalized default kind.

## Verification Evidence

The SQL corpus asserts findings and silence for allocated and ordinary columns, 32-bit and 64-bit serial keys, inline comments, and function versus literal defaults. The coverage catalog pins the resulting PostgreSQL classifications. The live T36 PostgreSQL 17 golden run passed all 231 cases and 6,379 assertions.

## Consequences

Clients should identify rules by ID. A function-default warning requests review of the expression and lock duration. It does not predict a physical rewrite.

## Links

- [Issue #152](https://github.com/Fanduzi/DeltaScope/issues/152)
- [PostgreSQL corpus controls](../../testdata/sql-corpus/postgresql/ddl/findings/) and [T36 manifest](../../testdata/ddl-golden/T36.json)
- [Catalog tests](../../internal/domain/rule/catalog/catalog_test.go) and [DDL rule tests](../../internal/domain/rule/ddl/)
