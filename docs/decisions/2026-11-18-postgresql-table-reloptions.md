# Decision: PostgreSQL heap table option declarations

Date: 2026-11-18
Status: Accepted
Milestone: F09 / `milestone/pg-alter-semantics` (D10)
Product baseline: `cb2e7c360944a8716a20a8c73c378bc25440ae24`

## Decision

Enable `ddl.pg.alter.reloptions.valid` as a PostgreSQL blocker with no
parameters. Use actual PG17, a fresh exact schema-qualified binding, and an
observed ordinary persistent non-typed heap table. A missing observation,
unqualified or three-part target, different table kind, or unproven execution
order leaves `unproven_table_reloptions`. A proven qualified missing table
under `IF EXISTS` has no option premise.

Preserve ordered exact AST members and argument presence, including duplicate
keys and namespaces. On a bound table, SET checks `fillfactor` with an AST
integer against 10–100 and rejects a missing value for that option. Validate
`autovacuum_enabled` for observed Boolean input forms, including a bare name,
AST integer 0/1 and bounded ASCII Boolean strings or simple parsed names.
A verified `1.0` Boolean input refuses. Other numeric or quoted forms not
established by the model stay unverified. Repeated recognized keys in local
SET refuse. TOAST, extension parameters and unknown SET keys remain gaps.
An unvalued RESET can include unknown or repeated names. RESET with a value
refuses on this scope independently of which key was named.

Only the two known parameter names may be emitted by the new rule. Opaque
keys, arbitrary values, type text, catalog fields and provider errors stay out
of finding metadata. Existing SET and RESET advice remains independent and
describes the requested configuration, including the absence of an immediate
fillfactor rewrite. This does not assess permissions, table data, effective
autovacuum behavior or arbitrary extension parameters.

## Partition roots

The original decision kept partition-root declarations at `unproven_table_reloptions`. The approved follow-up extends the existing rule to a single SET or RESET action on a fresh, exactly bound, schema-qualified persistent PostgreSQL 17 partition root. For a single unnamespaced `fillfactor` or `autovacuum_enabled` option, SET, including `ONLY`, reports `table_reloptions_partition_root_inapplicable`. The rule directs the operator to leaf partitions. Valued RESET reports `table_reloption_reset_has_value`. Both use the configured rule level. The finding may name the recognized option. The option value and private catalog facts stay out of finding metadata.

PostgreSQL 17.7 refuses these SET forms with `42809`, even for `fillfactor=5`. Valued RESET refuses with `42601`. Unvalued RESET and `SET (toast.autovacuum_enabled=false)` can succeed. Mixed namespaces can change error precedence. The single-action checks therefore retain an evidence gap for unvalued RESET, namespaced or unknown options, option lists, and unproven target scope. Ordinary heap checks and the existing SET/RESET advice remain in effect. Permissions, effects on child partitions, and runtime behavior require separate evidence.

[T37](../../testdata/ddl-golden/T37.json) compares each `pg-table-reloptions-partition-root` variant in its own audit request and native step, with catalog and row checks after both. The existing `pg-table-reloptions-scope` batch retains the gap after prior DDL has invalidated the relation catalog proof. The [corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/partition_root_reloptions.expected.yaml) exercises parser and rule integration. Only the PostgreSQL 17 inventory cell for SET/RESET storage parameters receives the new bindings.

## Partition-root delivery record

The partition-root follow-up was developed on `milestone/pg-partition-root-reloptions` and fast-forwarded from `588f8d3e2ed171d5a6e5ac25d24a015a927520cc` to `6ed821d1a7a467ae838e8cf429398ab6269fcc09` on `main`. The slice changes 14 files. `5eaaa053` implements the rule, and `6ed821d1` isolates the live audit requests in the final four-file test correction. [Complete slice](https://github.com/Fanduzi/DeltaScope/compare/588f8d3e2ed171d5a6e5ac25d24a015a927520cc...6ed821d1a7a467ae838e8cf429398ab6269fcc09) · [Final task diff](https://github.com/Fanduzi/DeltaScope/commit/6ed821d1a7a467ae838e8cf429398ab6269fcc09)

GitHub records five successful checks at the delivered SHA. [Go tests, PostgreSQL unit tests and lint](https://github.com/Fanduzi/DeltaScope/actions/runs/46882311129) · [CLI TLS E2E](https://github.com/Fanduzi/DeltaScope/actions/runs/46882311150) · [Cloudflare Pages](https://github.com/Fanduzi/DeltaScope/runs/143464483453)

The delivery report recorded 754 cases and 23,238 assertions passing in T37, and 50 tasks, 5,275 cases and 126,580 assertions passing in the full Golden run at `6ed821d1`. The original temporary artifacts are unavailable. These counts are historical delivery results. For fresh per-case evidence, check out `6ed821d1` in a clean worktree with the canonical Docker fixtures and run the following commands. Use an absolute artifact directory on persistent storage and keep the CLI and all per-task artifacts alongside the aggregate.

```sh
make ddl-golden TASK=all ARTIFACT_DIR="$artifact_dir"
python3 scripts/ddl_golden.py validate --artifact "$artifact_dir/all/artifact.json"
```

## Baseline evidence

At `cb2e7c36`, 38 native PG17.7 statements gave 23 successes and 15 exact
refusals. Eight additional native shapes were paired with 16 offline and live
CLI audits. Those audits retained SET advice and passed valued RESET with a
notice despite native `42601`. The AST retains name, namespace and argument
nodes, but the prior model kept only member counts. Native controls establish
that some decimal, rounded, scientific and alternate-base fillfactor forms
succeed, so treating them as invalid integers would overreject. The tests
independently compare heap and TOAST options, row/file state and a separate
sequence guard. Research artifacts include
`/tmp/ds-pg-d10-reloptions-cb2e7c36/evidence.json`,
`/tmp/ds-pg-d10-reloptions-cli-cb2e7c36/evidence.json` and
`/tmp/ds-pg-d10-reloptions-ast-expanded-cb2e7c36.log`.

## Frozen T37 additions

- `T37.cli.table-reloptions-offline`
- `T37.cli.table-reloptions-disabled`
- `T37.meta.pg-table-reloptions-fillfactor-controls`
- `T37.meta.pg-table-reloptions-fillfactor-range`
- `T37.meta.pg-table-reloptions-fillfactor-missing`
- `T37.meta.pg-table-reloptions-bool-controls`
- `T37.meta.pg-table-reloptions-bool-invalid`
- `T37.meta.pg-table-reloptions-duplicate-set`
- `T37.meta.pg-table-reloptions-reset-controls`
- `T37.meta.pg-table-reloptions-reset-valued`
- `T37.meta.pg-table-reloptions-opaque-values`
- `T37.meta.pg-table-reloptions-scope`
- `T37.meta.pg-table-reloptions-freshness`
- `T37.meta.pg-table-reloptions-guard-absent`

Old case IDs, SQL, findings and policy profiles stay in place. The two old
T37 offline SET cases use a profile that excludes the new blocker. The
new isolated offline case covers that blocker and its evidence gap. Canonical live
checks compare exact catalogs, file identity, payload and sequence position
before running independent native steps. Only the existing SET/RESET storage
parameters cell receives new evidence. Other F09 dimensions stay open.

## Evidence bindings

`1d088d18` retains the facts and `6efd1dce` provides the shared rule. The focused
candidate passed T37 203/203 with 4352 assertions. The added 14 cases include
12 owned live cases and 27 native controls, with 16 successes and 11 precise
refusals. All 189 original cases, profiles and their 3922 assertions remain.
Two earlier offline expectations had incorrectly assumed the fixed acceptance
profile enabled the new blocker. They were restored to their original values.
The new isolated profile proves the intended missing-fact behavior.

One early facts-only focused run reached the tool timeout. It left an owned
PostgreSQL container, which was removed with the project cleanup after verifying
it was the only owned residual and preserving all original container identities.
The retry passed 189/189 with 3922 assertions. Neither interrupted nor focused
evidence can replace the final fixed-SHA full run.

The original SET/RESET storage parameters anchor receives 15 additional
selectors. The matrix retains its original row and subaction classifications.

## Delivered verification

D10 shipped at `61cb93b1c69840281d75f5ee4f58e0ddf1f996b0` from
`cb2e7c360944a8716a20a8c73c378bc25440ae24` via fast-forward and normal push.
The fixed SHA passed 50 canonical tasks, 3535/3535 cases and 63391 assertions,
with zero failures or skips. T37 passed 203/203 with 4352 assertions and 27
native steps (16 successes and 11 precise refusals). The validator, independent
read-only review, candidate and merged-root gates, and owned cleanup passed.
The original workspace, protected worktrees and 16 unrelated container
identities remained intact. The final task changed seven paths and the
milestone changed 45.

- [Go, PostgreSQL and lint CI](https://github.com/Fanduzi/DeltaScope/actions/runs/44431053316)
- [CLI TLS E2E](https://github.com/Fanduzi/DeltaScope/actions/runs/44431053280)
- [Pages](https://github.com/Fanduzi/DeltaScope/runs/135248351056)

Final artifact: `/tmp/ddl-golden-pg-table-reloptions-final-61cb93b1/all/artifact.json`.
The bounded heap declarations are delivered. Other F09 dimensions stay open.

## Sources

- [PostgreSQL 17 ALTER TABLE](https://www.postgresql.org/docs/17/sql-altertable.html)
- [PostgreSQL 17 CREATE TABLE storage parameters](https://www.postgresql.org/docs/17/sql-createtable.html)
- [PostgreSQL 17.7 reloption validation](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/access/common/reloptions.c)
- [PostgreSQL 17.7 integer parsing](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/utils/misc/guc.c)
- [PostgreSQL 17.7 Boolean parsing](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/utils/adt/bool.c)
