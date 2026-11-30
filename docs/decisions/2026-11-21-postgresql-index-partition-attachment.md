# PostgreSQL 17 index partition attachment

Status Accepted

`ddl.pg.alter_index.attach_partition.valid` checks qualified parent and child names for one ALTER INDEX ATTACH PARTITION. PostgreSQL checks the parent first, then the child. A parent must be a partitioned index. A child can be an ordinary or partitioned index. The audit is silent for an already observed attachment to the same parent. It reports an occupied slot for the child's table, attachment to another parent, or a child table outside the parent's direct partition set. A detach-pending edge requires visibility evidence.

Twenty-two PostgreSQL 17.7 paired controls cover the source and attachment checks, including the guarded spelling rejected with `42601`. For indexes without expressions or predicates, compare key and INCLUDE slots by their exact owning column names. The definitions must agree on access method, uniqueness, null treatment, key count, operator families and key collations. A constraint-backed parent also needs a constraint on the child index. The native controls include a matching index whose table has different attribute numbers. Findings carry authored identities and reason codes.

## Round 2: scalar null tests

For a PostgreSQL 17.7 B-tree partitioned index and ordinary child index, compare a single `integer_column IS NULL` or `integer_column IS NOT NULL` key expression or predicate. When both kinds of trees are present, do not prove a match. The query recognizes the complete scalar `NullTest(Var)` catalog node, checks that its slot identifies a live `int4` column, and compares the test kind and exact column name after attribute mapping. It returns only `match`, `mismatch`, or no definition proof. The `ALTER INDEX` AST already supplies the two qualified identities; no expression, predicate, parameter, or directory OID is added to the AST, snapshot, or public output.

`CompareIndexInfo` compares relcache trees after remapping Vars. Relcache simplifies expression trees and canonicalizes predicates before comparison. Scalar null tests of plain Vars survive this processing. Most nodes do not have that guarantee: `a + (1 + 1)` can attach to `a + 2`, while `2 + a` cannot, and the stored predicate `1 = 1` can attach to an index without a predicate. For the ordinary B-tree slice, unsupported nodes (including a stored predicate on just one side) therefore leave a gap unless a separate comparison proves a mismatch. A recognized null test and an absent predicate do prove a mismatch. Other minor versions do not decode the 17.7 node layout. No predicate implication, constant folding, expression execution, broader access methods, partitioned child definition checks, or changes to attachment prerequisites are introduced.

The isolated native controls returned `00000` for matching mapped null tests and `42P17` for other columns or opposite null tests. T39 binds both verdicts, the folded and commuted expression gaps, the folded predicate counterexample, and the absence of private tree contents in audit output. Native accepted the combined null-test pair (`00000`); audit leaves it unverified. Native rejected the INCLUDE slot mismatch despite a foldable predicate (`42P17`); audit preserves that independent blocker. See [relcache normalization](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/utils/cache/relcache.c) and [attribute mapping](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/rewrite/rewriteManip.c).

- [PostgreSQL 17 ALTER INDEX](https://www.postgresql.org/docs/17/sql-alterindex.html)
- [PostgreSQL 17.7 attachment prerequisites](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/commands/tablecmds.c#L19863)
- [PostgreSQL 17.7 index definition comparison](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/catalog/index.c#L2511)

T39 passed 79 cases and 1,339 assertions at preview base `d4cf7b6c`. The original 23 selectors plus 10 Round 2 controls bind the PostgreSQL 17 ATTACH PARTITION cell.

- [T39 native and audit controls](../../testdata/ddl-golden/T39.json)
