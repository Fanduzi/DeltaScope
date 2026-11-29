# MySQL and TiDB standalone index dependencies

Status Accepted

## Decision

Enable `ddl.drop_index.foreign_key.warn` for a standalone `DROP INDEX` whose ordered pre-state proves that the named secondary member is the sole eligible index supporting a foreign key. Use the same dependency classification as ordered state. Emit the warning without foreign key names or catalog member details. The warning is based on positive evidence, and an unknown dependency remains outside the positive finding. Earlier audit steps can establish a referenced-side dependency when the referencing table has been loaded.

A parent-only catalog read now also answers the referenced-side binding. The bind reads the visible inbound foreign keys of the drop target — each catalog-visible child constraint with its ordered referenced columns — and warns only when the target member is eligible for the binding question, covers those columns leftmost, and no other member or primary object covers them (`information_schema.KEY_COLUMN_USAGE` filtered by `referenced_table_schema`/`referenced_table_name`). The read is scoped to the standalone `DROP INDEX` bind: the table snapshot stays child-side, so the inbound set is never fabricated into a snapshot, and TRUNCATE's 1701 premise is unchanged. A provable binding also keeps the ordered pre-state instead of publishing a dropped member, matching the native refusal. The directory is a pre-batch read, so a child table the batch already loaded is skipped: the ordered state owns that child's constraints and answers from its current shape, while a same-batch foreign-key drop or table rename can never be undone by a stale catalog edge. Children the batch never touched still answer from the directory. T09 pins that contrast natively on all four anchors: `ALTER TABLE c DROP FOREIGN KEY fk_c;` followed by `DROP INDEX ref_key ON p;` succeeds on the server and removes both objects, and the audit stays `pass / complete` with no dependency warning. Catalog visibility is the boundary: an unreadable row, an unmodeled member, or an ineligible kind keeps the dependency outside the positive finding, and a failed read propagates rather than degrading into a silent pass. Privilege-limited visibility can hide a child constraint, so the warning is positive evidence, never a claim that no other inbound edge exists.

Honor TiDB `DROP INDEX IF EXISTS` in the standalone existence rule. A missing index is an accepted no-op on native TiDB 8.5.0. The positive dependency warning can still apply when a guarded DROP names an existing required index. Preserve the existing MySQL and ALTER TABLE rule contracts.

## Verification

T09 compares native refusal of a sole supporting index, successful drop with an alternate index, and missing or guarded targets. Standalone CREATE INDEX uses the existing target-column, duplicate-name and configured prefix-length checks. Index options and broader inbound directory proofs require separate evidence.

The four parent-only controls (MySQL 5.7.44, 8.0.46, 8.4.10, TiDB 8.5.0) drop a unique parent key that a visible child constraint references and refuse natively with `1553`. Before this change all four audited `pass / complete` with no finding; they now report `review` with one warning. Offline corpus pairs cover the same sole and alternate shapes without Docker.

- [T09 index lifecycle controls](../../testdata/ddl-golden/T09.json)
- [MySQL foreign key requirements](https://dev.mysql.com/doc/refman/8.4/en/create-table-foreign-keys.html)
- [TiDB DROP INDEX](https://docs.pingcap.com/tidb/v8.5/sql-statement-drop-index/)

## Inventory cells

### CREATE INDEX

T09 verifies exact prefix creation and duplicate name refusal at all three MySQL anchors.

### CREATE UNIQUE INDEX

The standalone unique-index control creates the authored five-character prefix and retains the stored member.

### key parts

T09 compares an absent explicit column with a successful single-column key.

### prefix lengths

The configured existing length rule detects an excessive prefix. A full declared column width produces a NULL `SUB_PART` in the catalog. A shorter prefix retains its numeric `SUB_PART`.

### DROP INDEX name ON table

T09 compares sole local support, alternate support and parent-only reads on MySQL and TiDB. The parent-only directory is read at bind time; T09 asserts the sole case warns on all four anchors and the alternate coverer stays silent. TiDB's standalone guarded missing case succeeds without an index existence blocker.

The isolated T09 preview passed 157 cases and 4,440 assertions. 41 case references bind six authored cells.
