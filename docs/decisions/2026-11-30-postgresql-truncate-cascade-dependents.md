# PostgreSQL TRUNCATE CASCADE dependent tables

Status Accepted

## Decision

Enable `ddl.table.truncate.cascade.warn` by default at warning level for a
PostgreSQL 17 `TRUNCATE ... CASCADE` whose catalog-proven closure empties at
least one dependent persistent relation beyond the authored and expanded
targets.

The rule reports only the count. The finding carries `dependents`, never a
dependent identity, and the message names no table. The closure read starts
from the bound targets, follows attached descendants unless the member is
`ONLY`, then follows foreign-key references recursively — the same set
PostgreSQL empties, regardless of the referential action. A closure count of
zero is a proven answer and stays silent. An unreadable closure — a missing
observed relation, a non-ordinary member, a temporary or shared relation —
produces the bounded gap `unproven_pg_truncate_cascade_dependents` requiring
`target_table.pg_truncate_cascade_dependents` instead of a silent pass.

`TRUNCATE ... RESTRICT` keeps its existing behavior: `ddl.table.truncate.inbound_fk`
remains the blocker for an outside reference. `DROP TABLE ... CASCADE`, the
target-existence rule, `ONLY` membership, sequence effects, locks and trigger
side effects are unchanged and outside this decision.

## Rationale

A PostgreSQL 17.7 probe issued `TRUNCATE app.parent RESTRICT` and
`TRUNCATE app.parent CASCADE` against one parent, one child and one
grandchild. RESTRICT refused with `0A000` (`cannot truncate a table referenced
in a foreign key constraint`). CASCADE emitted `truncate cascades to table
"child"` and `truncate cascades to table "grandchild"`, returned success, and
left all three targets empty while an unrelated table kept its row. Before this
change the audit reported `pass / complete` with no finding for the CASCADE
form, so a destructive multi-table effect was silent.

The count is the smallest fact that makes the effect visible. Dependent
identities stay private under the existing catalog-privacy contract, and a
proven count keeps the verdict change bounded to `review`.

## Verification

T38 binds four anchors to the native oracle. `pg-destructive-truncate-tree-recursive-cascade`
proves two dependents, `-tree-partition-leaf-cascade` and `-tree-partition-repeated-cascade`
prove one each, and `-reference-cascade` proves two; each now reports `review`
with one warning carrying that count, and native execution plus the structure
checks prove the expected tables were emptied. `pg-destructive-truncate-only-leaf-cascade`
is the proven-zero control and stays `pass`. The existing RESTRICT blocker
controls are unchanged.

## Boundaries

The count describes relation-level truncation reach only. It does not model
triggers fired by truncation, locks, partition maintenance beyond the recursive
membership above, `ON COMMIT` behavior, sequence state, permissions, foreign
data wrappers, or runtime work. A closure that cannot be read stays a gap; the
warning is positive evidence, never a claim that no other dependent exists.
