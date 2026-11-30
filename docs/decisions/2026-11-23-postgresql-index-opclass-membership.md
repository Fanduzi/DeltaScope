# PostgreSQL 17 CREATE INDEX operator-class membership

## Original membership decision

Round 2 adds the default blocker `ddl.pg.create_index.opclass.valid` for one non-concurrent CREATE INDEX key on a plain user column, with an explicit schema-qualified operator class without parameters. An exact live PostgreSQL 17 read binds a qualified persistent ordinary non-partition table and column, installed index access method, and observed operator-class namespace. Reject only when that exact method/namespace/name tuple is absent. Guarded creation is included: PostgreSQL resolves the class before it skips an existing index name. Identity, version, missing or stale catalog facts leave an evidence gap, not a rejection. Catalog tuples and lookup identities do not enter public output; the finding adds only a reason and the authored table/schema, with no new serialized fields.

## Evidence and boundary

PostgreSQL 17.7 resolves `pg_catalog.text_pattern_ops` for B-tree and Hash, refuses GIN with `42704`, and keeps quoted name case. An invalid class still fails under `IF NOT EXISTS` with an existing index. Membership alone cannot prove key type or parameters: an integer key with this existing class is refused natively (`42804`) independently of membership. Unqualified/default classes, options, multi-key and expression indexes, partition and materialized view eligibility, compatibility/coercion, ownership, namespace permission and execution remain outside the original membership slice. Revisit those only with exact type, method/parameter, session or execution facts appropriate to each dimension.

## Extra-clause evidence boundary

For a parameterless qualified single-column operator class, a predicate, INCLUDE, WITH, TABLESPACE, collation, non-default ordering, uniqueness or NULLS modifier prevents applying the plain-shape proof. Retain only a private presence flag, skip the lookup, and report `index.opclass_shape` as an evidence gap. Do not validate the clauses or alter the existing key-parameter path. Isolated PostgreSQL 17.7 rejected an unknown predicate column (`42703`) and an invalid fillfactor (`22023`) where the previous audit incorrectly reported complete coverage. A missing operator-class schema remains an `index.opclass_catalog` gap: PostgreSQL rejects it (`3F000`), but an observed namespace is a prerequisite of this rule. T39 `pg-index-opclass-shape-predicate`, `pg-index-opclass-shape-storage-options` and `pg-index-opclass-shape-tablespace` check these boundaries. The tablespace fixture proves native `42704` while audit reports the shape gap. The controls verify that the rule output omits the private lookup fields.

## Bounded input-type follow-up

For the same qualified single-column shape, keep membership distinct from the type premise. ResolveOpClass checks opcintype (not opckeytype) using IsBinaryCoercible. For two defined non-array base types, equal OIDs or a direct source-to-input pg_cast row with castmethod=b and castcontext=i prove compatibility. A function cast or the absence of that path for this bounded pair proves a mismatch (42804). Domains, arrays, polymorphic/pseudo-types and other types outside this slice remain index.opclass_input_type gaps. PostgreSQL 17.7 accepts text identity and varchar-to-text, rejects integer-to-text and smallint-to-int4, rejects incompatible input even under an existing-name IF NOT EXISTS, and accepts the domain and polymorphic controls. Revisit broader inputs only with the native base-type/polymorphic rules; parameters, expressions, default classes, privileges and execution were unchanged in that slice. The evidence reports only schema/table and reason, not type or cast catalog data.

## Bounded key-parameter follow-up

The existing rule retains parameter presence, the authored index name and IF NOT EXISTS only for a qualified non-concurrent plain single-key shape. One PostgreSQL 17 snapshot establishes class membership, bounded type compatibility, exact relation occupancy in the source table's namespace, and the presence of the slot-5 support function for the observed built-in B-tree or BRIN handler. pg_amproc must match the class's opcfamily and opcintype on both sides. No callback is executed. The rule refuses authored parameters only when the index name is proved vacant and the callback absent. An occupied IF NOT EXISTS skips parameter validation (duplicate-name notice SQLSTATE 42P07), but not membership or input checks. An occupied unguarded name or an automatic name yields a destination gap. A callback or unobserved handler slot leaves parameter names, values and validation semantics as a gap; key parameters are not index-level WITH storage options. PostgreSQL 17.7 native controls observe 22023 for missing support, 42704 for missing class, and 42804 for input mismatch; verify these, quoted destination identity and bound metadata privacy in T39. Revisit other methods with a pinned handler/slot mapping and callback schemas only with exact method/extension version evidence. No catalog identifiers, callback details or parameter values are added to public output.

- [PostgreSQL 17 operator classes](https://www.postgresql.org/docs/17/indexes-opclass.html)
- [PostgreSQL 17.7 ResolveOpClass](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/commands/indexcmds.c)
- [PostgreSQL 17.7 IsBinaryCoercible](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/parser/parse_coerce.c)
- [PostgreSQL 17 pg_cast](https://www.postgresql.org/docs/17/catalog-pg-cast.html)
- [PostgreSQL 17.7 indexam.c](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/access/index/indexam.c)
- [PostgreSQL 17.7 index.c](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/catalog/index.c)
- [PostgreSQL 17.7 relcache.c](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/utils/cache/relcache.c)
- [PostgreSQL 17 pg_amproc](https://www.postgresql.org/docs/17/catalog-pg-amproc.html)
- [T39 native and CLI controls](../../testdata/ddl-golden/T39.json)
- [Wrong method corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/index_opclass_wrong_method.expected.yaml)
- [Input type mismatch corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/index_opclass_input_type.expected.yaml)
- [No key-parameter support corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/index_opclass_no_parameters.expected.yaml)
