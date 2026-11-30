# PostgreSQL 17 RANGE partition constraint keys

## Decision

Use the existing PostgreSQL CREATE TABLE key rule for qualified persistent bare RANGE roots with explicitly declared column names and table-level PRIMARY KEY or UNIQUE. A distinct `create_partitioned_table` operation keeps the shape separate from ordinary table policies. Catalog enrichment reuses the exact destination witness and observed PostgreSQL 17 gate; a matched IF NOT EXISTS skips the checks. A constraint key must contain every partition column. INCLUDE is not a key, and comparison uses exact parser-normalized names without comparing order. A covered key still leaves the partition definition unverified.

## Evidence and boundaries

PostgreSQL 17.7 (server_version_num 170007) refuses the INCLUDE-only PRIMARY KEY and UNIQUE NULLS NOT DISTINCT forms with `0A000`. Covering the names in the key permits reordered primary keys and UNIQUE NULLS NOT DISTINCT. The latter is not intrinsically unsupported on partitioned tables. T36 also includes native expression refusal as an explicit DeltaScope boundary, an occupied-target guard and an offline evidence gap. LIST/HASH, expression/opclass/collation keys, inherited/inline or non-bare declarations, partition trees, data-dependent uniqueness and permissions are not proved. Revisit with exact AST or catalog facts for each shape.

- [T36 controls](../../testdata/ddl-golden/T36.json)
- [Corpus fixture](../../testdata/sql-corpus/postgresql/ddl/findings/create_partitioned_key_include_only.expected.yaml)
- [PostgreSQL 17.7 indexcmds.c](https://github.com/postgres/postgres/blob/REL_17_7/src/backend/commands/indexcmds.c#L951-L1091)
- [PostgreSQL 17 declarative partitioning limitations](https://www.postgresql.org/docs/17/ddl-partitioning.html#DDL-PARTITIONING-DECLARATIVE-LIMITATIONS)
