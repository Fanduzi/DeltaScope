# PostgreSQL 17 CREATE INDEX operator-class membership

## Original membership decision

Round 2 adds the default blocker `ddl.pg.create_index.opclass.valid` for one non-concurrent CREATE INDEX key on a plain user column, with an explicit schema-qualified operator class without parameters. An exact live PostgreSQL 17 read binds a qualified persistent ordinary non-partition table and column, installed index access method, and observed operator-class namespace. Reject only when that exact method/namespace/name tuple is absent. Guarded creation is included: PostgreSQL resolves the class before it skips an existing index name. Identity, version, missing or stale catalog facts leave an evidence gap, not a rejection. Catalog tuples and lookup identities do not enter public output; the finding adds only a reason and the authored table/schema, with no new serialized fields.

## Evidence and boundary

PostgreSQL 17.7 resolves `pg_catalog.text_pattern_ops` for B-tree and Hash, refuses GIN with `42704`, and keeps quoted name case. An invalid class still fails under `IF NOT EXISTS` with an existing index. Membership alone cannot prove key type or parameters: an integer key with this existing class is refused natively (`42804`) independently of membership. Unqualified/default classes, options, multi-key and expression indexes, partition and materialized view eligibility, compatibility/coercion, ownership, namespace permission and execution remain outside the original membership slice. Revisit those only with exact type, method/parameter, session or execution facts appropriate to each dimension.

## Bounded input-type follow-up

For the same qualified single-column shape, keep membership distinct from the type premise. ResolveOpClass checks opcintype (not opckeytype) using IsBinaryCoercible. For two defined non-array base types, equal OIDs or a direct source-to-input pg_cast row with castmethod=b and castcontext=i prove compatibility. A function cast or the absence of that path for this bounded pair proves a mismatch (42804). Domains, arrays, polymorphic/pseudo-types and other types outside this slice remain index.opclass_input_type gaps. PostgreSQL 17.7 accepts text identity and varchar-to-text, rejects integer-to-text and smallint-to-int4, rejects incompatible input even under an existing-name IF NOT EXISTS, and accepts the domain and polymorphic controls. Revisit broader inputs only with the native base-type/polymorphic rules; parameters, expressions, default classes, privileges and execution are unchanged. The evidence reports only schema/table and reason, not type or cast catalog data.

- [PostgreSQL 17 operator classes](https://www.postgresql.org/docs/17/indexes-opclass.html)
- [PostgreSQL 17.7 ResolveOpClass](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/commands/indexcmds.c)
- [PostgreSQL 17.7 IsBinaryCoercible](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/parser/parse_coerce.c)
- [PostgreSQL 17 pg_cast](https://www.postgresql.org/docs/17/catalog-pg-cast.html)
- [T39 native and CLI controls](../../testdata/ddl-golden/T39.json)
- [Wrong method corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/index_opclass_wrong_method.expected.yaml)
- [Input type mismatch corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/index_opclass_input_type.expected.yaml)
