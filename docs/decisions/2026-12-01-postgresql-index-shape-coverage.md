# PostgreSQL index shape-only coverage classification

## Context

The `postgresql.create-index` inventory row carries nine subactions. Five of
them — `CREATE INDEX basic`, `UNIQUE`, `USING method`, `expression index` and
`partial WHERE` — were classified `audited`. An independent evidence review
found that their T39 cases (`create-index-create-index-basic`,
`create-index-unique`, `create-index-using-method`,
`create-index-expression-index`, `create-index-partial-where`) assert parsed
shape metadata (`index_kind`, `access_method`, `has_expression_keys`,
`has_predicate`) inside the generic naming and non-concurrent warnings. Those
assertions detect extraction regressions, but no feature-specific rule governs
target and key legality, unique partition-key premises, access-method/key-type
compatibility, expression legality or predicate validity, so `audited`
overstated the coverage.

At the same time, the bilingual rule and capability references kept a v0.49.0
sentence saying operator classes were out of scope, while the same documents
already listed the later bounded `ddl.pg.create_index.opclass.valid` rule. A
reader could not tell which statement applied.

## Decision

- Reclassify the five subactions and their PostgreSQL 17 applicability cells
  as `notice_only` in `testdata/ddl-inventory/inventory.yaml`; regenerate
  `matrix.json`. Evidence selectors and the T39 cases stay unchanged.
- Use `notice_only` in its declared sense: the shape parses, generic findings
  fire and shape metadata is asserted, but no feature-specific governance
  exists. This matches the existing `CONCURRENTLY` classification.
- Keep the open premises explicit: general target and key legality, existing
  duplicate data, write-time NULL behavior and unique partition-key
  eligibility; general method/type compatibility, including extension-defined
  methods; expression legality and function properties; predicate type,
  allowed references and equivalence.
- Mark the v0.49.0 operator-class sentence as release-scoped in both languages
  and in the rules, CLI and capability references, and state the current bounded
  rule: qualified membership, plain-index input compatibility and proven missing
  key-parameter support. Defaults, domains, arrays, polymorphic inputs, extension-defined
  methods and expression/predicate attachment remain open; NULLS NOT DISTINCT
  stays modeled without a dedicated rule.

## Public contract

No rule, default, parser, corpus, golden manifest or finding payload changes.
The inventory status and the reference wording change, and
`make ddl-inventory-gate` must keep the inventory and generated matrix in
agreement. The denominator stays 19 families / 63 rows / 255 authored
subactions / 203 normalized records / 379 version cells.

## Verification

T39 keeps its 199 required cases, and the five selectors remain bound to the
same shape-metadata assertions. The inventory gate regenerates `matrix.json`
without a diff. The fixed-source full suite and the merged-main gates run at the
shipping HEAD; the delivery receipts record the exact SHA, case and assertion
totals, and CI links.

## Links

- [T39 manifest](../../testdata/ddl-golden/T39.json)
- [Inventory row](../../testdata/ddl-inventory/inventory.yaml)
- [Ledger dimension review](../plans/2026-11-17-rule-backlog-ledger.md)
- [Operator-class membership decision](2026-11-23-postgresql-index-opclass-membership.md)
