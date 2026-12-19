// Package spec defines normalized statement specifications for rule evaluation.
package spec

// DDL contains the structural metadata extracted from a DDL statement.
type DDL struct {
	PGLanguage                 *PGLanguageDeclaration      `json:"-"`
	PGGrant                    *PGGrantDeclaration         `json:"-"`
	PGPublicationChange        *PGPublicationChange        `json:"-"`
	PGSubscriptionChange       *PGSubscriptionChange       `json:"-"`
	PGTextSearchChange         *PGTextSearchChange         `json:"-"`
	PGForeignTableChange       *PGForeignTableChange       `json:"-"`
	PGWrapperChange            *PGWrapperChange            `json:"-"`
	PGSequenceChange           *PGSequenceChange           `json:"-"`
	PGPolicyChange             *PGPolicyChange             `json:"-"`
	PGBaseType                 *PGBaseTypeDeclaration      `json:"-"`
	PGRange                    *PGRangeDeclaration         `json:"-"`
	PGOperatorEstimatorOptions []PGOperatorEstimatorOption `json:"-"`
	PGOperatorChange           *PGOperatorChange           `json:"-"`
	PGTypeChange               *PGTypeChange               `json:"-"`
	PGComposite                *PGCompositeDeclaration     `json:"-"`
	PGAlterEnum                *PGAlterEnum                `json:"-"`
	PGCreateEnum               *PGCreateEnum               `json:"-"`
	PGCreateColumns            *PGCreateColumns            `json:"-"`
	PGCreateInheritance        *PGCreateInheritance        `json:"-"`
	PGCreateDefaultPartition   *PGCreateDefaultPartition   `json:"-"`
	PGCreateForeignKeys        *PGCreateForeignKeys        `json:"-"`
	PGCreateExpression         *PGCreateExpressionRefusal  `json:"-"`
	PGCreateKeys               *PGCreateKeys               `json:"-"`
	PGCreateStorage            *PGCreateStorage            `json:"-"`
	PGCreateTyped              *PGCreateTyped              `json:"-"`
	PGCreateCommit             *PGCreateCommit             `json:"-"`
	PGCreateLike               []PGCreateLikeSource        `json:"-"`
	PGCreateLikeUnbound        bool                        `json:"-"`
	PGOperatorFamilyChange     *PGOperatorFamilyChange     `json:"-"`
	PGIndexDestination         *PGIndexDestinationTarget   `json:"-"`
	PGIndexOpclass             *PGIndexOpclassTarget       `json:"-"`
	PGOperatorFamily           *PGOperatorFamilyTarget     `json:"-"`
	PGOperatorFamilyMember     *PGOperatorFamilyMember     `json:"-"`
	PGIndexAttachment          *PGIndexAttachment          `json:"-"`
	PGCollationChange          *PGCollationChangeTarget    `json:"-"`
	PGCollationRefresh         *PGColumnCollation          `json:"-"`
	PGCreateSchema             *PGCreateSchemaTarget       `json:"-"`
	PGDropSchemas              []string                    `json:"-"`
	PGDropRelations            []PGDestructiveTableTarget  `json:"-"`
	PGDropCascade              bool                        `json:"-"`
	PGDropViewTargets          []PGDestructiveTableTarget  `json:"-"`
	Operation                  DDLOperation                `json:"operation,omitempty"`
	Table                      *Table                      `json:"table,omitempty"`
	View                       *ViewDeclaration            `json:"-"`
	// PGViewOptions retains authored CREATE VIEW options in AST order.
	PGViewOptions               []PGViewOption      `json:"-"`
	PGCreateViewOutput          *PGCreateViewOutput `json:"-"`
	PGMaterializedViewExtension string              `json:"-"`
	// PGTableIfExists is the authored PostgreSQL ALTER TABLE relation guard.
	PGTableIfExists bool `json:"-"`
	// PGTableCatalogQualified records a three-part PostgreSQL relation identity.
	PGTableCatalogQualified bool `json:"-"`
	// PGTableTemporary records a PostgreSQL temporary table declaration (relpersistence == "t").
	PGTableTemporary bool `json:"-"`
	// PGTableOnly records an ALTER TABLE target whose traversal is disabled.
	PGTableOnly           bool                      `json:"-"`
	PGDestructiveTable    *PGDestructiveTable       `json:"-"`
	PGRefreshTarget       PGRefreshTarget           `json:"-"`
	PGDropViewTarget      *PGDestructiveTableTarget `json:"-"`
	PGViewNamespaceSource *PGViewNamespaceSource    `json:"-"`
	// Targets lists every table-level object identity the statement names, in
	// source order: each DROP TABLE/VIEW name, each TRUNCATE relation, each
	// RENAME TABLE source and destination pair-wise, and ALTER TABLE
	// RENAME TO destinations after the altered subject. Entries keep their
	// as-written qualifiers: an unqualified rename destination stays
	// unqualified here because it resolves to the current schema, not the
	// source table's schema, under MySQL/TiDB semantics. Table stays the
	// primary (first) target for single-target consumers; use TableTargets
	// to read the complete list.
	Targets     []Table      `json:"targets,omitempty"`
	Columns     []Column     `json:"columns,omitempty"`
	PrimaryKey  *Index       `json:"primary_key,omitempty"`
	Indexes     []Index      `json:"indexes,omitempty"`
	Constraints []Constraint `json:"constraints,omitempty"`
	// Alter also carries standalone DDL action payloads when no table object exists.
	Alter   []Alter           `json:"alter,omitempty"`
	Options map[string]string `json:"options,omitempty"`
	// UnextractedOptions names parsed table/statement options the extractor
	// recognized but did not model into Options. Presence marks an evidence
	// gap: the fact was parsed but is not auditable.
	UnextractedOptions []string `json:"unextracted_options,omitempty"`
	// TTL carries the authored TiDB TTL members on CREATE TABLE. It records
	// declarations only — never catalog or prospective configuration — and
	// keeps the clause source so a TiDB feature comment is not conflated with
	// bare MySQL-refused syntax.
	TTL []TTLDeclaration `json:"-"`
	// PlacementOptions carries the normalized member set of CREATE/ALTER
	// PLACEMENT POLICY (bounded key names plus parsed values); nil when the
	// statement declares none (issue #99 T20).
	PlacementOptions []PlacementOption `json:"-"`
	// PlacementBinding carries an authored PLACEMENT POLICY assignment at
	// statement level — the ALTER RANGE scope bind plus CREATE TABLE and
	// ALTER DATABASE option-form binds (issue #99 T20).
	PlacementBinding *PlacementBinding `json:"-"`
	// PlacementRange carries the authored ALTER RANGE scope name
	// (global/meta/...) on alter_range_placement statements (issue #99 T20).
	PlacementRange string `json:"placement_range,omitempty"`
	// SplitRegion carries the authored SPLIT statement — object, member,
	// bound, and REGIONS facts — on operation=split_region (issue #102
	// T23-R8). The literal value payloads never enter the model.
	SplitRegion *SplitRegionDecl `json:"-"`
	// CompactTable carries the authored COMPACT replica kind and member
	// names on operation=compact_table (issue #102 T23-R8).
	CompactTable *CompactTableDecl `json:"-"`
	// Routine carries the modeled stored-routine definition on
	// create_procedure/create_function (issue #106 T27): definitional
	// header plus the statically bounded body whose member statements
	// share the spec.Statement model.
	Routine *RoutineDeclaration `json:"-"`
	// Event carries the modeled event definition (schedule,
	// completion, enablement) on MySQL CREATE|ALTER|DROP EVENT (T30).
	Event *EventDeclaration `json:"-"`

	// Trigger carries the modeled trigger definition on
	// create_trigger/drop_trigger (issue #108 T29): timing, event, bound
	// target, optional ordering clause, OLD/NEW pseudo-column usage, and
	// the FOR EACH ROW body reusing the routine member model.
	Trigger *TriggerDeclaration `json:"-"`
	// ClickHouse carries parser-neutral ClickHouse DDL facts when Dialect == DialectClickHouse.
	ClickHouse *ClickHouseDDL `json:"clickhouse,omitempty"`
	// OmittedTargets counts parsed statement targets the normalized model
	// collapsed or ignored entirely: extra names in DROP USER/ROLE/SEQUENCE
	// lists, extra CREATE/ALTER USER specs, and the whole user list on
	// GRANT/REVOKE. A nonzero value is an evidence gap, not a wildcard.
	OmittedTargets int  `json:"omitted_targets,omitempty"`
	HasReferTable  bool `json:"has_refer_table,omitempty"`
	HasSelect      bool `json:"has_select,omitempty"`
	// ReferTable is the CREATE TABLE ... LIKE source identity exactly as
	// authored — schema qualifier preserved when written, empty when the
	// source resolves under the effective schema downstream. nil when the
	// statement is not a LIKE create.
	ReferTable *Table `json:"refer_table,omitempty"`
	// SelectSources names every base-table identity the CTAS select reads —
	// joins, subqueries, and set operands flattened in discovery order with
	// duplicates removed, CTE names excluded. Bounded evidence for the
	// source-existence premise; the select is never executed or result-
	// inferred. nil/empty means no readable base table (literal select).
	SelectSources []Table `json:"select_sources,omitempty"`
	HasPartition  bool    `json:"has_partition,omitempty"`
	// PartitionType is the CREATE TABLE partition method normalized
	// lowercase (`range`, `list`, `hash`, `key`, `linear hash`,
	// `linear key`, `range columns`, `list columns`); empty when the
	// statement declares no partitioning.
	PartitionType string `json:"partition_type,omitempty"`
	// PartitionNames carries the declared partition member names in
	// declaration order — explicit definition names, or the implicit
	// `p0..p(n-1)` set the engine assigns under `PARTITIONS n` on both
	// products. Empty when no members are declared.
	PartitionNames []string `json:"partition_names,omitempty"`
	// PartitionPrimaryNames is an internal capability projection (never
	// serialized): the primary member names a TiDB-ignored subpartition
	// axis concealed. Set only when a structured subpartition marker is
	// present; nil means no concealed names (T20-R4).
	PartitionPrimaryNames []string `json:"-"`
	// PartitionDefs carries the declared member definitions with their
	// boundary clauses — the fidelity layer PartitionNames alone cannot
	// keep (member identity + bound). nil when no explicit members are
	// declared (PARTITIONS n implicit, HASH/KEY bare, or the declaration
	// could not project a complete member space).
	PartitionDefs []PartitionDef `json:"partition_defs,omitempty"`
	// PartitionColumns carries the declared COLUMNS member names for
	// `RANGE COLUMNS`/`LIST COLUMNS`/`KEY` methods in authored order.
	PartitionColumns []string `json:"partition_columns,omitempty"`
	// PartitionCount carries the authored `PARTITIONS n` member count —
	// non-nil whenever the parser supplied a number (the parser normalizes
	// an absent clause to 1, so nil never survives on a partitioned DDL).
	// The raw value is preserved so the scheme-validity gate can judge
	// over-bound counts instead of the member-name projection silently
	// dropping them.
	PartitionCount *uint64 `json:"partition_count,omitempty"`
	// PartitionExpr carries the partitioning expression's structured
	// identity for the expr-keyed methods (RANGE/LIST/HASH with an
	// expression argument). nil for column-keyed methods and unparseable
	// or unmodeled expressions.
	PartitionExpr *ExpressionFacts `json:"-"`
	// Subpartitioned marks a declaration carrying a subpartitioning axis —
	// a method-level SUBPARTITION BY clause or per-member SUBPARTITION
	// definitions. The top-level member list is not the leaf member space
	// on such tables; name-keyed checks stay unproven.
	Subpartitioned bool `json:"subpartitioned,omitempty"`
	// TemporaryScope records a parsed temporary-table keyword on
	// CREATE/DROP TABLE. The scope changes object identity and lifetime, so a
	// non-empty value is a recognized-but-unaudited fact until temporary-table
	// semantics land (inventory owner T16).
	TemporaryScope TemporaryScope `json:"temporary_scope,omitempty"`
	// OnCommitDelete marks the transaction-scoped data attribute parsed on
	// GLOBAL TEMPORARY TABLE declarations.
	OnCommitDelete bool   `json:"on_commit_delete,omitempty"`
	ObjectName     string `json:"object_name,omitempty"`
	ObjectType     string `json:"object_type,omitempty"`
	// AlterDefaultSchema marks an ALTER DATABASE/SCHEMA written without a
	// target name (`ALTER DATABASE CHARACTER SET ...` — the AST's
	// AlterDefaultDatabase form): the statement binds the session's current
	// database, not a named object. ObjectName stays empty; the ordered
	// state binds the request's trusted schema downstream.
	AlterDefaultSchema bool `json:"alter_default_schema,omitempty"`
	// Sequence carries the authored TiDB sequence declaration on
	// CREATE/ALTER/DROP SEQUENCE — identity, guards, the ordered option
	// list, and every drop target. It is internal evidence (never
	// serialized); definition and runtime facts live elsewhere (T21/#100).
	Sequence *SequenceDeclaration `json:"-"`
	// ResourceGroup carries the authored TiDB RU resource-group
	// declaration on CREATE/ALTER/DROP RESOURCE GROUP — identity, guards,
	// and the ordered option list. It is internal evidence (never
	// serialized); catalog definitions and instance capability facts live
	// elsewhere, and MySQL CPU resource groups are a different object
	// family (T22/#101, T24).
	ResourceGroup *ResourceGroupDeclaration `json:"-"`
	// MySQLResourceGroup carries the authored MySQL CPU resource-group
	// declaration — TYPE/VCPU/THREAD_PRIORITY/ENABLE|DISABLE/FORCE — on
	// statements the parser adapter recognized as the MySQL grammar
	// family. It never shares storage with the TiDB RU declaration;
	// on the tidb dialect the whole family is a vendor boundary
	// (T24/#103).
	MySQLResourceGroup *MySQLResourceGroupDeclaration `json:"-"`
	// Tablespace carries the authored MySQL tablespace-family declaration
	// — CREATE/ALTER/DROP TABLESPACE, UNDO TABLESPACE, LOGFILE GROUP — on
	// statements the parser adapter recognized as the MySQL grammar
	// family. File payloads stay opaque (counts only); catalog and
	// occupancy facts live elsewhere (T25/#104).
	Tablespace *TablespaceDeclaration `json:"-"`
	// Server carries the authored MySQL SERVER-family declaration —
	// CREATE/ALTER/DROP SERVER — on statements the parser adapter
	// recognized as the MySQL grammar family. Connection-option values
	// stay opaque (keys/kinds/counts only); the statement's serialized
	// SQL fields render the declaration's fixed-shape redacted form
	// (T26/#105).
	Server *ServerDeclaration `json:"-"`
	// SpatialReference carries the authored MySQL spatial reference
	// system declaration — CREATE [OR REPLACE] [IF NOT EXISTS] and DROP
	// [IF EXISTS] — on statements the parser adapter recognized as the
	// MySQL grammar family. DEFINITION/DESCRIPTION payloads stay opaque
	// (presence/length only); the statement's serialized SQL fields
	// render the declaration's fixed-shape redacted form (T26/#105).
	SpatialReference *SpatialReferenceDeclaration `json:"-"`
	// AlterInstance carries the authored ALTER INSTANCE declaration —
	// RELOAD TLS (with the no_rollback_on_error variant member) and
	// ROTATE INNODB MASTER KEY — on statements the parser adapter
	// recognized as the audited MySQL family (T26-ALTER-INSTANCE-
	// PUBLICATION-01). The declaration keeps presence members only; it
	// never carries certificate, key, or keyring payload.
	AlterInstance *AlterInstanceDeclaration `json:"-"`
}

// TemporaryScope identifies the parsed temporary-table scope on CREATE and
// DROP TABLE statements.
type TemporaryScope string

const (
	// TemporaryScopeLocal marks the session-scoped local temporary form
	// (CREATE TEMPORARY TABLE / DROP TEMPORARY TABLE), supported by both
	// MySQL and TiDB.
	TemporaryScopeLocal TemporaryScope = "local"
	// TemporaryScopeGlobal marks the TiDB-only global temporary form whose
	// definition persists while data is transaction-scoped.
	TemporaryScopeGlobal TemporaryScope = "global"
)

// TableTargets returns every table-level object identity the statement names,
// in source order. Extractors that populate Targets report them all;
// otherwise the primary Table is the single target so consumers do not
// rediscover targets dropped during extraction.
func (d *DDL) TableTargets() []Table {
	if d == nil {
		return nil
	}
	if len(d.Targets) > 0 {
		return d.Targets
	}
	if d.Table != nil {
		return []Table{*d.Table}
	}
	return nil
}

// RenameSourceTables returns the existing tables from the ordered source/destination pairs.
func (d *DDL) RenameSourceTables() []Table {
	targets := d.TableTargets()
	sources := make([]Table, 0, (len(targets)+1)/2)
	for i := 0; i < len(targets); i += 2 {
		sources = append(sources, targets[i])
	}
	return sources
}

// RenameStatementForm reports whether the statement carries rename
// semantics in the flattened endpoint layout: a standalone RENAME TABLE
// or an ALTER TABLE whose first action renames the table. Consumers that
// bind or evaluate rename endpoints must share this one predicate — the
// targets list pairs (source, destination) in order under it.
func (d *DDL) RenameStatementForm() bool {
	if d == nil {
		return false
	}
	if d.Operation == DDLOperationRenameTable {
		return true
	}
	return d.Operation == DDLOperationAlterTable && len(d.Alter) > 0 && d.Alter[0].Action == "rename_table"
}

// DDLOperation identifies the normalized DDL operation represented by a statement.
type DDLOperation string

// Supported DDL operations.
const (
	DDLOperationUnknown       DDLOperation = "unknown"
	DDLOperationCreateTable   DDLOperation = "create_table"
	DDLOperationCreateView    DDLOperation = "create_view"
	DDLOperationAlterView     DDLOperation = "alter_view"
	DDLOperationAlterTable    DDLOperation = "alter_table"
	DDLOperationDropTable     DDLOperation = "drop_table"
	DDLOperationDropIndex     DDLOperation = "drop_index"
	DDLOperationCreateIndex   DDLOperation = "create_index"
	DDLOperationDropView      DDLOperation = "drop_view"
	DDLOperationTruncateTable DDLOperation = "truncate_table"
	// DDLOperationCreateDefaultPartition is the PostgreSQL `CREATE TABLE ...
	// PARTITION OF ... DEFAULT` statement. PostgreSQL-only; it never
	// enters the ordered-state CREATE TABLE path.
	DDLOperationCreateDefaultPartition DDLOperation = "create_default_partition"
	// DDLOperationCreatePartitionedTable records a bounded PostgreSQL partitioned root.
	DDLOperationCreatePartitionedTable DDLOperation = "create_partitioned_table"
	// DDLOperationSplitRegion is the standalone TiDB `SPLIT [REGION FOR]
	// [PARTITION] TABLE ... [INDEX ...] [PARTITION (...)] BETWEEN|BY`
	// statement. TiDB-only syntax; MySQL keeps a vendor boundary
	// (issue #102 T23-R8).
	DDLOperationSplitRegion DDLOperation = "split_region"
	// DDLOperationCompactTable is the standalone TiDB `ALTER TABLE t
	// COMPACT [PARTITION (names)] [TIFLASH REPLICA]` statement
	// (ast.CompactTableStmt). TiDB-only; MySQL keeps a vendor boundary.
	DDLOperationCompactTable DDLOperation = "compact_table"

	DDLOperationCreateSchema            DDLOperation = "create_schema"
	DDLOperationDropSchema              DDLOperation = "drop_schema"
	DDLOperationCreateSequence          DDLOperation = "create_sequence"
	DDLOperationAlterSequence           DDLOperation = "alter_sequence"
	DDLOperationDropSequence            DDLOperation = "drop_sequence"
	DDLOperationCreateMaterializedView  DDLOperation = "create_materialized_view"
	DDLOperationDropMaterializedView    DDLOperation = "drop_materialized_view"
	DDLOperationRefreshMaterializedView DDLOperation = "refresh_materialized_view"

	DDLOperationCreateType DDLOperation = "create_type"
	DDLOperationAlterType  DDLOperation = "alter_type"
	DDLOperationDropType   DDLOperation = "drop_type"

	DDLOperationCreateDomain DDLOperation = "create_domain"
	DDLOperationAlterDomain  DDLOperation = "alter_domain"
	DDLOperationDropDomain   DDLOperation = "drop_domain"

	DDLOperationCreateLanguage  DDLOperation = "create_language"
	DDLOperationCreateExtension DDLOperation = "create_extension"
	DDLOperationAlterExtension  DDLOperation = "alter_extension"
	DDLOperationDropExtension   DDLOperation = "drop_extension"

	DDLOperationGrantObject  DDLOperation = "grant_object"
	DDLOperationRevokeObject DDLOperation = "revoke_object"
	DDLOperationGrantTable   DDLOperation = "grant_table"
	DDLOperationRevokeTable  DDLOperation = "revoke_table"

	DDLOperationCreatePolicy DDLOperation = "create_policy"
	DDLOperationAlterPolicy  DDLOperation = "alter_policy"
	DDLOperationDropPolicy   DDLOperation = "drop_policy"

	DDLOperationCreateTrigger DDLOperation = "create_trigger"
	DDLOperationDropTrigger   DDLOperation = "drop_trigger"

	DDLOperationCreateEvent DDLOperation = "create_event"
	DDLOperationAlterEvent  DDLOperation = "alter_event"
	DDLOperationDropEvent   DDLOperation = "drop_event"

	DDLOperationCreateFunction  DDLOperation = "create_function"
	DDLOperationDropFunction    DDLOperation = "drop_function"
	DDLOperationAlterFunction   DDLOperation = "alter_function"
	DDLOperationCreateProcedure DDLOperation = "create_procedure"
	DDLOperationDropProcedure   DDLOperation = "drop_procedure"
	DDLOperationAlterProcedure  DDLOperation = "alter_procedure"

	DDLOperationAlterSchema DDLOperation = "alter_schema"

	// MySQL/TiDB extended DDL operations.
	DDLOperationRenameTable           DDLOperation = "rename_table"
	DDLOperationCreateUser            DDLOperation = "create_user"
	DDLOperationAlterUser             DDLOperation = "alter_user"
	DDLOperationDropUser              DDLOperation = "drop_user"
	DDLOperationCreateRole            DDLOperation = "create_role"
	DDLOperationDropRole              DDLOperation = "drop_role"
	DDLOperationGrant                 DDLOperation = "grant"
	DDLOperationRevoke                DDLOperation = "revoke"
	DDLOperationCreatePlacementPolicy DDLOperation = "create_placement_policy"
	DDLOperationAlterPlacementPolicy  DDLOperation = "alter_placement_policy"
	DDLOperationDropPlacementPolicy   DDLOperation = "drop_placement_policy"
	DDLOperationAlterRangePlacement   DDLOperation = "alter_range_placement"
	DDLOperationCreateResourceGroup   DDLOperation = "create_resource_group"
	DDLOperationAlterResourceGroup    DDLOperation = "alter_resource_group"
	DDLOperationDropResourceGroup     DDLOperation = "drop_resource_group"
	DDLOperationCreateTablespace      DDLOperation = "create_tablespace"
	DDLOperationAlterTablespace       DDLOperation = "alter_tablespace"
	DDLOperationDropTablespace        DDLOperation = "drop_tablespace"
	DDLOperationCreateLogfileGroup    DDLOperation = "create_logfile_group"
	DDLOperationAlterLogfileGroup     DDLOperation = "alter_logfile_group"
	DDLOperationDropLogfileGroup      DDLOperation = "drop_logfile_group"

	// MySQL SERVER family (T26/#105) — recognition-level operations; no
	// lifecycle semantics are claimed yet.
	DDLOperationCreateServer DDLOperation = "create_server"
	DDLOperationAlterServer  DDLOperation = "alter_server"
	DDLOperationDropServer   DDLOperation = "drop_server"
	// MySQL spatial reference system family (T26/#105) — recognition-level
	// operations; OR REPLACE and the IF-guards ride on the declaration.
	DDLOperationCreateSpatialReferenceSystem DDLOperation = "create_spatial_reference_system"
	DDLOperationDropSpatialReferenceSystem   DDLOperation = "drop_spatial_reference_system"
	// DDLOperationAlterInstance is the audited MySQL ALTER INSTANCE
	// family — RELOAD TLS (plus the no_rollback_on_error variant
	// member) and ROTATE INNODB MASTER KEY
	// (T26-ALTER-INSTANCE-PUBLICATION-01).
	DDLOperationAlterInstance DDLOperation = "alter_instance"

	DDLOperationAlterIndex            DDLOperation = "alter_index"
	DDLOperationAlterMaterializedView DDLOperation = "alter_materialized_view"

	DDLOperationCreatePublication DDLOperation = "create_publication"
	DDLOperationAlterPublication  DDLOperation = "alter_publication"
	DDLOperationDropPublication   DDLOperation = "drop_publication"

	DDLOperationCreateSubscription DDLOperation = "create_subscription"
	DDLOperationAlterSubscription  DDLOperation = "alter_subscription"
	DDLOperationDropSubscription   DDLOperation = "drop_subscription"

	DDLOperationCreateForeignTable DDLOperation = "create_foreign_table"
	DDLOperationAlterForeignTable  DDLOperation = "alter_foreign_table"
	DDLOperationDropForeignTable   DDLOperation = "drop_foreign_table"

	DDLOperationCreateForeignServer DDLOperation = "create_foreign_server"
	DDLOperationAlterForeignServer  DDLOperation = "alter_foreign_server"
	DDLOperationDropForeignServer   DDLOperation = "drop_foreign_server"

	DDLOperationCreateUserMapping DDLOperation = "create_user_mapping"
	DDLOperationAlterUserMapping  DDLOperation = "alter_user_mapping"
	DDLOperationDropUserMapping   DDLOperation = "drop_user_mapping"

	DDLOperationCreateForeignDataWrapper DDLOperation = "create_foreign_data_wrapper"
	DDLOperationAlterForeignDataWrapper  DDLOperation = "alter_foreign_data_wrapper"
	DDLOperationDropForeignDataWrapper   DDLOperation = "drop_foreign_data_wrapper"

	DDLOperationCommentOn     DDLOperation = "comment_on"
	DDLOperationSecurityLabel DDLOperation = "security_label"

	DDLOperationCreateEventTrigger DDLOperation = "create_event_trigger"
	DDLOperationAlterEventTrigger  DDLOperation = "alter_event_trigger"
	DDLOperationDropEventTrigger   DDLOperation = "drop_event_trigger"

	DDLOperationCreateRule DDLOperation = "create_rule"
	DDLOperationAlterRule  DDLOperation = "alter_rule"
	DDLOperationDropRule   DDLOperation = "drop_rule"

	DDLOperationCreateCollation DDLOperation = "create_collation"
	DDLOperationAlterCollation  DDLOperation = "alter_collation"
	DDLOperationDropCollation   DDLOperation = "drop_collation"

	DDLOperationCreateStatistics DDLOperation = "create_statistics"
	DDLOperationAlterStatistics  DDLOperation = "alter_statistics"
	DDLOperationDropStatistics   DDLOperation = "drop_statistics"

	DDLOperationCreateAggregate  DDLOperation = "create_aggregate"
	DDLOperationAlterAggregate   DDLOperation = "alter_aggregate"
	DDLOperationDropAggregate    DDLOperation = "drop_aggregate"
	DDLOperationCreateOperator   DDLOperation = "create_operator"
	DDLOperationAlterOperator    DDLOperation = "alter_operator"
	DDLOperationDropOperator     DDLOperation = "drop_operator"
	DDLOperationCreateConversion DDLOperation = "create_conversion"
	DDLOperationAlterConversion  DDLOperation = "alter_conversion"
	DDLOperationDropConversion   DDLOperation = "drop_conversion"

	DDLOperationCreateOperatorFamily DDLOperation = "create_operator_family"
	DDLOperationAlterOperatorFamily  DDLOperation = "alter_operator_family"
	DDLOperationDropOperatorFamily   DDLOperation = "drop_operator_family"
	DDLOperationCreateOperatorClass  DDLOperation = "create_operator_class"
	DDLOperationAlterOperatorClass   DDLOperation = "alter_operator_class"
	DDLOperationDropOperatorClass    DDLOperation = "drop_operator_class"

	DDLOperationCreateTextSearchConfiguration DDLOperation = "create_text_search_configuration"
	DDLOperationAlterTextSearchConfiguration  DDLOperation = "alter_text_search_configuration"
	DDLOperationDropTextSearchConfiguration   DDLOperation = "drop_text_search_configuration"
	DDLOperationCreateTextSearchDictionary    DDLOperation = "create_text_search_dictionary"
	DDLOperationAlterTextSearchDictionary     DDLOperation = "alter_text_search_dictionary"
	DDLOperationDropTextSearchDictionary      DDLOperation = "drop_text_search_dictionary"
	DDLOperationCreateTextSearchParser        DDLOperation = "create_text_search_parser"
	DDLOperationAlterTextSearchParser         DDLOperation = "alter_text_search_parser"
	DDLOperationDropTextSearchParser          DDLOperation = "drop_text_search_parser"
	DDLOperationCreateTextSearchTemplate      DDLOperation = "create_text_search_template"
	DDLOperationAlterTextSearchTemplate       DDLOperation = "alter_text_search_template"
	DDLOperationDropTextSearchTemplate        DDLOperation = "drop_text_search_template"

	DDLOperationCreateTransform    DDLOperation = "create_transform"
	DDLOperationCreateAccessMethod DDLOperation = "create_access_method"
	DDLOperationDropTransform      DDLOperation = "drop_transform"
	DDLOperationDropAccessMethod   DDLOperation = "drop_access_method"
	DDLOperationAlterLargeObject   DDLOperation = "alter_large_object"

	// ClickHouse DDL operations.
	DDLOperationCreateDatabase        DDLOperation = "create_database"
	DDLOperationDropDatabase          DDLOperation = "drop_database"
	DDLOperationOptimizeTable         DDLOperation = "optimize_table"
	DDLOperationCreateDictionary      DDLOperation = "create_dictionary"
	DDLOperationDropDictionary        DDLOperation = "drop_dictionary"
	DDLOperationCreateNamedCollection DDLOperation = "create_named_collection"
)

// Table describes a table-level object.
type Table struct {
	Schema  string `json:"schema,omitempty"`
	Name    string `json:"name"`
	Comment string `json:"comment,omitempty"`
}

// Column describes a table column.
type Column struct {
	Name          string `json:"name"`
	Type          string `json:"type,omitempty"`
	Length        int    `json:"length,omitempty"`
	Charset       string `json:"charset,omitempty"`
	Collation     string `json:"collation,omitempty"`
	Comment       string `json:"comment,omitempty"`
	Unsigned      bool   `json:"unsigned,omitempty"`
	NotNull       bool   `json:"not_null,omitempty"`
	AutoIncrement bool   `json:"auto_increment,omitempty"`
	// HasDefault and DefaultValue mean different facts by source: on the
	// input-AST path HasDefault marks an explicit DEFAULT clause and
	// literals keep their quoting; on the MySQL/TiDB metadata path
	// HasDefault marks a non-NULL COLUMN_DEFAULT and DefaultValue is the
	// stored representation verbatim. Neither may be read as recovering
	// the original declaration, and DefaultIsNull is only asserted by the
	// AST path — a NULL COLUMN_DEFAULT cannot distinguish an omitted
	// clause from an explicit DEFAULT NULL, so the metadata path never
	// sets it.
	HasDefault                bool           `json:"has_default,omitempty"`
	DefaultValue              string         `json:"default_value,omitempty"`
	DefaultKind               string         `json:"default_kind,omitempty"`
	DefaultIsNull             bool           `json:"default_is_null,omitempty"`
	DefaultIsCurrentTimestamp bool           `json:"default_is_current_timestamp,omitempty"`
	OnUpdateCurrentTimestamp  bool           `json:"on_update_current_timestamp,omitempty"`
	GeneratedWhen             string         `json:"generated_when,omitempty"`
	IsIdentity                bool           `json:"is_identity,omitempty"`
	IdentityOptions           map[string]any `json:"identity_options,omitempty"`
	// PGGeneration retains lossless authored facts for bounded declaration checks.
	PGGeneration *PGColumnGeneration `json:"-"`
	// AutoRandom marks a parsed TiDB AUTO_RANDOM column attribute. MySQL has
	// no such feature, so it is a vendor boundary there (owner T23).
	AutoRandom bool `json:"auto_random,omitempty"`
	// AutoRandomShardBits is the authored AUTO_RANDOM shard-bits argument —
	// nil means the clause carried no length, which upstream normalizes to
	// its 5-bit default rather than to a zero fact (owner T23).
	AutoRandomShardBits *int64 `json:"auto_random_shard_bits,omitempty"`
	// AutoRandomRangeBits is the authored AUTO_RANDOM range-bits argument —
	// nil means unwritten, normalized upstream to the 64-bit BIGINT width
	// (owner T23).
	AutoRandomRangeBits *int64 `json:"auto_random_range_bits,omitempty"`
	// UnextractedOptions names parsed column options the extractor recognized
	// but did not model; see DDL.UnextractedOptions.
	UnextractedOptions []string `json:"unextracted_options,omitempty"`
	// Generated is the internal generated-column fact: nil means no generated
	// attribute; non-nil carries the effective storage (omitted storage is
	// VIRTUAL) and structured expression facts. GeneratedWhen stays the
	// PostgreSQL-side fact and is unrelated.
	Generated *GeneratedColumn `json:"-"`
	// DefaultExpression is the internal expression-default fact: nil means no
	// expression default; a non-nil fact with Known=false is unknown, not an
	// empty reference list.
	DefaultExpression *ExpressionFacts `json:"-"`
	// Visibility is the effective column visibility fact: "visible",
	// "invisible", or empty when the fact is withheld/unresolved. CREATE
	// omission resolves to visible; it is never catalog-declaration presence.
	Visibility string `json:"-"`
	// VisibilityExplicit records that a VISIBLE|INVISIBLE attribute was
	// written. It is declaration presence only, never inferred from catalog
	// normalization.
	VisibilityExplicit bool `json:"-"`
	// DefaultParenthesized records that the default clause carried an
	// authored `DEFAULT (<expr>)` paren wrapper. Internal fact only: TiDB's
	// create-side parens grammar accepts only a bare call (a parenthesized
	// literal is a determined negative there while legal MySQL), and both
	// products require parens for non-literal ALTER SET DEFAULT — the flag
	// is never evidence about the stored value itself.
	DefaultParenthesized bool `json:"-"`
	// DefaultLiteral is the comparable literal identity for a
	// literal-class default: the decoded value bytes plus a literal kind.
	// nil means the identity is unproven or the default is not literal —
	// an empty declared string is a proven empty value, never the unknown
	// sentinel. Source-shaped DefaultValue stays the display field; it is
	// never read as identity (T08-R1). Every source writes this fact with
	// the same decode contract — declaration AST yields decoded values,
	// catalog COLUMN_DEFAULT bytes are already decoded value bytes.
	DefaultLiteral *LiteralDefaultFacts `json:"-"`
}

// LiteralDefaultFacts is the recorded literal identity of a literal-class
// column default. It carries no SQL text, quoting, or expression content —
// only the decoded value bytes and the literal kind. A recorded fact is not
// automatically a *comparable* pair: kind marks the value domain, and the
// comparison additionally requires a proven shared encoding (T08-R2).
type LiteralDefaultFacts struct {
	// Kind names the literal's value domain: "string" or "numeric".
	// Kinds never coerce — a string literal and a numeric literal never
	// prove equality, they prove unproven.
	Kind string
	// Value is the decoded literal value bytes exactly as the source
	// stores them: 'x' → x, '''x''' → 'x', 'O''Reilly' → O'Reilly on both
	// sides; a DECIMAL catalog may carry scale-normalized text (1.00)
	// while the AST integer carries canonical digits — same kind does not
	// prove a shared encoding.
	Value string
}

// Literal kinds. Only kinds whose cross-source value domain is provable
// without type coercion are named; encoding comparability is the
// comparison's domain check, not implied here (T08-R2).
const (
	LiteralDefaultString  = "string"
	LiteralDefaultNumeric = "numeric"
)

// CloneLiteralDefaultFacts deep-copies a literal-identity fact. Both fields
// are value types, so a nil-safe struct copy is the whole clone.
func CloneLiteralDefaultFacts(in *LiteralDefaultFacts) *LiteralDefaultFacts {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

// Partition boundary literal kinds. Only value domains that compare across
// the declaration/catalog boundary without coercion are named; anything
// else stays "expression" with its structured facts — never compared equal
// by identity text.
const (
	PartitionBoundNumeric    = "numeric"
	PartitionBoundString     = "string"
	PartitionBoundNull       = "null"
	PartitionBoundExpression = "expression"
	// PartitionBoundMaxValue marks a MAXVALUE item inside a COLUMNS bound
	// tuple — position-preserving, so `(10,MAXVALUE)` stays a two-item row
	// whose second element is +∞ rather than collapsing the whole bound to
	// a scalar tail. A row composed entirely of MAXVALUE items normalizes
	// back to the scalar PartitionBound.MaxValue sentinel.
	PartitionBoundMaxValue = "maxvalue"
)

// BoundLiteral is one comparable datum inside a partition boundary clause:
// a literal kind plus its canonical value text (numeric digits or decoded
// string bytes — never the authored quoting), or the structured identity
// facts of a non-literal bound item. A Kind outside the comparable set
// proves nothing about equality: two expressions are never equated by this
// model.
type BoundLiteral struct {
	Kind       string           `json:"kind,omitempty"`
	Value      string           `json:"value,omitempty"`
	Expression *ExpressionFacts `json:"expression,omitempty"`
}

// PartitionBound is one member's declared VALUES clause. Kind is
// "less_than" for RANGE(-family) members and "in" for LIST(-family)
// members; MaxValue marks the LESS THAN MAXVALUE sentinel. Rows keeps the
// authored tuple grouping — one row per IN-tuple, one row for LESS THAN —
// with the literal items inside each row in authored order. A nil Bound on
// PartitionDef means the member declared no VALUES clause (HASH/KEY
// members carry none) — never confused with an unparseable clause, which
// leaves the row items unproven instead.
type PartitionBound struct {
	Kind     string `json:"kind,omitempty"`
	MaxValue bool   `json:"max_value,omitempty"`
	// Default marks the MariaDB-compatible `VALUES IN (DEFAULT)` clause —
	// an empty Rows with Kind "in" is this form, never an unprojected
	// tuple list.
	Default bool             `json:"default,omitempty"`
	Rows    [][]BoundLiteral `json:"rows,omitempty"`
}

// PartitionDef is one declared partition member: its name, its declared
// boundary clause when the method carries one, and the subpartition mark
// that keeps member-level operations unproven on that member. The model
// never fabricates a boundary — a member whose clause exists but whose
// items cannot be projected keeps Bound with unproven rows.
type PartitionDef struct {
	Name           string          `json:"name,omitempty"`
	Bound          *PartitionBound `json:"bound,omitempty"`
	Subpartitioned bool            `json:"subpartitioned,omitempty"`
	// Placement carries a member-level PLACEMENT POLICY assignment declared
	// inside this partition definition (issue #99 T20).
	Placement *PlacementBinding `json:"placement,omitempty"`
}

// PartitionScheme is a partitioning declaration in normalized form — the
// payload of an ALTER ... PARTITION BY action: the method (same lowercase
// vocabulary as DDL.PartitionType), the COLUMNS member names, the
// partitioning expression's structured identity for expr methods, the
// authored PARTITIONS n count, the explicit member definitions, and the
// subpartition/interval marks that keep the member space unproven.
type PartitionScheme struct {
	Type           string           `json:"type,omitempty"`
	Columns        []string         `json:"columns,omitempty"`
	Expr           *ExpressionFacts `json:"expression,omitempty"`
	Count          *uint64          `json:"count,omitempty"`
	Defs           []PartitionDef   `json:"defs,omitempty"`
	Subpartitioned bool             `json:"subpartitioned,omitempty"`
	SubType        string           `json:"sub_type,omitempty"`
	Interval       bool             `json:"interval,omitempty"`
}

// ClonePartitionDefs deep-copies a member-definition list; bound rows and
// expression facts are value/reference copies per item.
func ClonePartitionDefs(in []PartitionDef) []PartitionDef {
	if in == nil {
		return nil
	}
	out := make([]PartitionDef, len(in))
	for i, def := range in {
		out[i] = def
		if def.Bound != nil {
			bound := *def.Bound
			if def.Bound.Rows != nil {
				bound.Rows = make([][]BoundLiteral, len(def.Bound.Rows))
				for j, row := range def.Bound.Rows {
					bound.Rows[j] = make([]BoundLiteral, len(row))
					for k, item := range row {
						bound.Rows[j][k] = item
						if item.Expression != nil {
							bound.Rows[j][k].Expression = CloneExpressionFacts(item.Expression)
						}
					}
				}
			}
			out[i].Bound = &bound
		}
		if def.Placement != nil {
			placement := *def.Placement
			out[i].Placement = &placement
		}
	}
	return out
}

// ClonePartitionScheme deep-copies a partitioning declaration.
func ClonePartitionScheme(in *PartitionScheme) *PartitionScheme {
	if in == nil {
		return nil
	}
	out := *in
	out.Columns = append([]string(nil), in.Columns...)
	out.Expr = CloneExpressionFacts(in.Expr)
	out.Defs = ClonePartitionDefs(in.Defs)
	if in.Count != nil {
		count := *in.Count
		out.Count = &count
	}
	return &out
}

// IndexKind identifies the semantic class of an index declaration.
type IndexKind string

// Supported index kinds.
const (
	IndexKindUnknown   IndexKind = "unknown"
	IndexKindPrimary   IndexKind = "primary"
	IndexKindSecondary IndexKind = "secondary"
	IndexKindUnique    IndexKind = "unique"
	IndexKindFulltext  IndexKind = "fulltext"
	IndexKindSpatial   IndexKind = "spatial"
	IndexKindVector    IndexKind = "vector"
	IndexKindColumnar  IndexKind = "columnar"
)

// IndexKeyPartKind classifies one index member row.
type IndexKeyPartKind string

// Supported member kinds. "column" binds a named table column; "expression"
// is a functional key part carrying structured expression identity facts;
// "unmodeled" is a member row the source could not classify (e.g. a named
// member with a NULL catalog collation).
const (
	IndexKeyPartColumn     IndexKeyPartKind = "column"
	IndexKeyPartExpression IndexKeyPartKind = "expression"
	IndexKeyPartUnmodeled  IndexKeyPartKind = "unmodeled"
)

// IndexKeyPart is one index member with its source semantics preserved:
// ordinal position inside the index, which column it binds or which
// expression identity it carries, the explicit prefix length when authored/
// cataloged, and the declared or cataloged sort direction. The aggregate
// marks (PrefixParts/DescParts/ExpressionCount/MultiValuedParts/
// UnmodeledKeyParts) are derived from this list — SetKeyParts keeps both in
// sync so a member position can never disagree with its count.
type IndexKeyPart struct {
	Ordinal      int              `json:"ordinal"`
	Kind         IndexKeyPartKind `json:"kind"`
	Column       string           `json:"column,omitempty"`
	PrefixLength *int             `json:"prefix_length,omitempty"`
	Descending   bool             `json:"descending,omitempty"`
	// DirectionUnknown marks a classified member (column or expression)
	// whose sort direction the source could not prove — e.g. a provider
	// catalog row with a NULL or unrecognized COLLATION. The member keeps
	// its kind and identity; only the direction answer is withheld, so the
	// index's key ordering stays unproven for comparisons.
	DirectionUnknown bool `json:"direction_unknown,omitempty"`
	// Expression carries the member's structured identity on expression
	// parts: fingerprint for sameness, References for the column
	// dependencies, Functions/TopForm for the governed shape. nil on
	// column/unmodeled parts.
	Expression *ExpressionFacts `json:"expression,omitempty"`
	// MultiValued marks the MySQL multi-valued member form
	// CAST(… AS … ARRAY); the member also has Kind=expression.
	MultiValued bool `json:"multi_valued,omitempty"`
	// MultiValuedCastType records the normalized cast-target family a
	// multi-valued member declares: signed, unsigned, char, binary, date,
	// time, datetime, decimal, double, float, json, year, vector — or ""
	// when the member is not multi-valued or the target could not be
	// classified. The member-legality check applies the product's allowed
	// cast family to it (MySQL and TiDB allow disjoint subsets).
	MultiValuedCastType string `json:"multi_valued_cast_type,omitempty"`
	// MultiValuedCastLengthSet records that the authored cast target
	// carried an explicit length — char and binary targets require one on
	// both products (the unspecified-length form answers 1235).
	MultiValuedCastLengthSet bool `json:"multi_valued_cast_length_set,omitempty"`
}

// CloneKeyParts deep-copies the member list; ExpressionFacts are reference
// counts and strings, so a slice copy per part is the whole clone.
func CloneKeyParts(in []IndexKeyPart) []IndexKeyPart {
	if in == nil {
		return nil
	}
	out := make([]IndexKeyPart, len(in))
	for i, part := range in {
		out[i] = part
		if part.PrefixLength != nil {
			length := *part.PrefixLength
			out[i].PrefixLength = &length
		}
		if part.Expression != nil {
			facts := *part.Expression
			facts.References = append([]ColumnReference(nil), part.Expression.References...)
			facts.Functions = append([]string(nil), part.Expression.Functions...)
			facts.Features = append([]string(nil), part.Expression.Features...)
			out[i].Expression = &facts
		}
	}
	return out
}

// Index describes an index declaration.
type Index struct {
	PGNullsNotDistinct bool           `json:"-"`
	Name               string         `json:"name"`
	Kind               IndexKind      `json:"kind,omitempty"`
	Columns            []string       `json:"columns,omitempty"`
	KeyParts           []IndexKeyPart `json:"key_parts,omitempty"`
	Cardinality        *int64         `json:"cardinality,omitempty"`
	AccessMethod       string         `json:"access_method,omitempty"`
	IncludedColumns    []string       `json:"included_columns,omitempty"`
	HasPredicate       bool           `json:"has_predicate,omitempty"`
	HasExpressionKeys  bool           `json:"has_expression_keys,omitempty"`
	ExpressionCount    int            `json:"expression_count,omitempty"`
	// PrefixParts/DescParts count column-prefix lengths and descending key
	// parts parsed on the index but not yet modeled for audit semantics.
	PrefixParts int `json:"prefix_parts,omitempty"`
	DescParts   int `json:"desc_parts,omitempty"`
	// MultiValuedParts counts CAST(… AS … ARRAY) key parts — the MySQL
	// multi-valued index member form. Those parts are also expression key
	// parts (ExpressionCount/HasExpressionKeys still count them); the
	// mark exists so coverage and version applicability can name the
	// multi-valued aspect without inspecting expression contents.
	MultiValuedParts int `json:"multi_valued_parts,omitempty"`
	// Visibility is the effective index visibility fact: "visible",
	// "invisible", or "" when no fact was established. Provider-loaded
	// members carry the catalog answer; declared members carry the authored
	// attribute or "" when none was written.
	Visibility string `json:"visibility,omitempty"`
	// VisibilityExplicit records that a VISIBLE|INVISIBLE attribute was
	// authored on a declared index path. Provider and post-state members
	// keep this false — state claims the effective fact, not the authored
	// form.
	VisibilityExplicit bool `json:"visibility_explicit,omitempty"`
	// UnmodeledKeyParts counts member rows the model cannot classify as a
	// plain ascending column part (e.g. a NULL or unrecognized COLLATION on
	// a provider-loaded row). Any nonzero count means the member definition
	// is not fully known and the index must not enter ordinary-key
	// comparisons.
	UnmodeledKeyParts int `json:"unmodeled_key_parts,omitempty"`
	// DirectionUnknownParts counts classified members (column or
	// expression kind) whose sort direction the source could not prove.
	// Any nonzero count means the index's key ordering is unproven, so it
	// must not enter ordinary-key comparisons either.
	DirectionUnknownParts int `json:"direction_unknown_parts,omitempty"`
	// Global marks the TiDB-only GLOBAL index modifier parsed on table-level
	// UNIQUE/PRIMARY KEY constraints and standalone CREATE INDEX statements.
	// MySQL has no such modifier, so it is a vendor boundary there.
	Global bool `json:"global,omitempty"`
	// PrimaryKeyType records a parsed `PRIMARY KEY … CLUSTERED|NONCLUSTERED`
	// option (TiDB syntax) on a primary-key declaration: "clustered",
	// "nonclustered", or "" when unwritten. It decides whether a declared
	// TiDB single-int PK becomes the row handle (no operable index object)
	// or a real PRIMARY index object.
	PrimaryKeyType string `json:"primary_key_type,omitempty"`
	// UnmodeledOptions lists bounded names of parsed IndexOption members the
	// normalized model does not keep (comment, key_block_size, index_type,
	// with_parser, primary_key_type, split_opt, secondary_engine_attr,
	// columnar_replica). Visibility graduated to Visibility/
	// VisibilityExplicit. Any name present means that parsed aspect is
	// unaudited.
	UnmodeledOptions []string `json:"unmodeled_options,omitempty"`
	// NameUnknown marks a member whose stored name the projection cannot
	// prove — set on every member when StoredIndexNames cannot resolve the
	// collection under the product's auto-naming rule (cross-member suffix
	// effects make per-member honesty all-or-nothing there), and cleared by
	// construction everywhere else: provider names are catalog facts and
	// members merged by an authored ADD/CREATE carry an authored name.
	// Name-keyed lookups must only bind members with a proven name.
	// Internal audit marker; not serialized.
	NameUnknown bool `json:"-"`
}

// SetKeyParts installs the member list and derives every aggregate mark from
// it, so count fields can never drift from the member facts.
func (i *Index) SetKeyParts(parts []IndexKeyPart) {
	i.KeyParts = parts
	i.ExpressionCount, i.PrefixParts, i.DescParts, i.MultiValuedParts, i.UnmodeledKeyParts, i.DirectionUnknownParts = 0, 0, 0, 0, 0, 0
	i.HasExpressionKeys = false
	for _, part := range parts {
		switch part.Kind {
		case IndexKeyPartExpression:
			i.ExpressionCount++
			i.HasExpressionKeys = true
			if part.MultiValued {
				i.MultiValuedParts++
			}
		case IndexKeyPartUnmodeled:
			i.UnmodeledKeyParts++
		}
		if part.PrefixLength != nil {
			i.PrefixParts++
		}
		if part.Descending {
			i.DescParts++
		}
		if part.DirectionUnknown {
			i.DirectionUnknownParts++
		}
	}
}

// Constraint describes a non-index table constraint worth preserving for later rules.
type Constraint struct {
	Type              string   `json:"type"`
	Name              string   `json:"name,omitempty"`
	Columns           []string `json:"columns,omitempty"`
	ReferencedSchema  string   `json:"referenced_schema,omitempty"`
	ReferencedTable   string   `json:"referenced_table,omitempty"`
	ReferencedColumns []string `json:"referenced_columns,omitempty"`
	// UnmodeledParts counts local key parts (foreign keys) that carry more
	// than a plain column name: expression parts, explicit prefix lengths
	// (including zero), and descending parts.
	UnmodeledParts int `json:"unmodeled_parts,omitempty"`
	// UnmodeledReferencedParts is the same count over the referenced
	// IndexPartSpecification list of a foreign key.
	UnmodeledReferencedParts int `json:"unmodeled_referenced_parts,omitempty"`
	// OnDelete/OnUpdate carry the declared referential actions as normalized
	// lowercase tokens (restrict, cascade, set_null, no_action, set_default);
	// an empty string means the clause was not declared.
	OnDelete string `json:"on_delete,omitempty"`
	OnUpdate string `json:"on_update,omitempty"`
	// UnmodeledReferActions counts parsed reference options a foreign key
	// carries that the normalized model does not keep: MATCH clauses. ON
	// DELETE and ON UPDATE are modeled facts in OnDelete/OnUpdate.
	UnmodeledReferActions int `json:"unmodeled_refer_actions,omitempty"`
	// Enforced is the CHECK member's enforcement state: "enforced",
	// "not_enforced", or "" when the state is unproven (provider did not
	// read it, a data-conditional flip could not be decided, or the member
	// lives on an arm where the state is not real). Only CHECK members
	// carry it; other constraint types leave it empty.
	Enforced string `json:"enforced,omitempty"`
	// EnforcedExplicit records that the authored text provably wrote an
	// ENFORCED or NOT ENFORCED clause on this CHECK declaration — a
	// parser-adapted fact read from the member's own clause, never guessed
	// from the Enforced default. It decides the pre-8.0.16 boundary: bare
	// CHECK parses-and-ignores there while an explicit clause refuses
	// 1064.
	EnforcedExplicit bool `json:"enforced_explicit,omitempty"`
	// EnforcedUnproven records that the authored text's enforcement clause
	// could not be attributed to this declaration — the clause text was
	// unavailable or unalignable (comment-split boundaries, multi-action
	// clauses whose elements could not be matched to AST members). It is
	// never set together with a decisive EnforcedExplicit answer: the
	// member's clause stays unproven instead of reading false as a proven
	// clause-free declaration.
	EnforcedUnproven bool `json:"enforced_unproven,omitempty"`
	// Expression records the evaluation-free structural facts of a CHECK
	// member's expression: column references, function names, feature
	// markers, root form, and a structural fingerprint. Raw expression
	// text is never retained. Expression.Known=false means the clause
	// could not be modeled — never an empty-expression claim. A nil
	// pointer means the member carries no modeled expression (all
	// non-CHECK members).
	Expression *ExpressionFacts `json:"expression,omitempty"`
	// InColumn marks a CHECK declared as a column option rather than a
	// table constraint — the catalog member is the same object type but
	// the declared identity binds the owning column.
	InColumn bool `json:"in_column,omitempty"`
	// NameUnknown marks a member whose stored name is unproven — a bare
	// foreign key added through ordered state, where the server derives a
	// catalog name the statement itself does not author. Name-keyed
	// lookups must never bind or disprove on the empty stored name.
	NameUnknown bool `json:"-"`
}

// AlterColumnChange describes statement-local column-change intent.
// These flags are parser-neutral hints about what the ALTER statement touches;
// they do not claim live-schema source truth on their own.
type AlterColumnChange struct {
	TouchesNullability   bool `json:"touches_nullability,omitempty"`
	TouchesDefault       bool `json:"touches_default,omitempty"`
	TouchesAutoIncrement bool `json:"touches_auto_increment,omitempty"`
	// DeclaresPrimaryKey records that this column definition itself writes
	// PRIMARY KEY. It is parser-owned presence, not an added-primary-key
	// post-state, and it stays out of public JSON.
	DeclaresPrimaryKey bool `json:"-"`
}

// AlterColumn describes a column-focused alter payload.
// OldName is only populated when the action targets an existing column name.
// Definition carries the target column shape after the action when available.
// Change carries parser-neutral statement-local relation facts for upcoming
// source-aware alter rules.
type AlterColumn struct {
	OldName    string             `json:"old_name,omitempty"`
	Definition *Column            `json:"definition,omitempty"`
	Change     *AlterColumnChange `json:"change,omitempty"`
}

// AlterIndex describes an index-focused alter payload.
// OldName is only populated when the action targets an existing index name.
// Definition carries the target index shape after the action when available.
type AlterIndex struct {
	OldName    string `json:"old_name,omitempty"`
	Definition *Index `json:"definition,omitempty"`
}

// AlterPosition carries a parsed FIRST|AFTER column-position clause as a
// normalized fact: Kind is "first" or "after" and After is the normalized
// relative column name (empty for "first").
type AlterPosition struct {
	Kind  string `json:"kind"`
	After string `json:"after,omitempty"`
}

// Alter describes a normalized alter action.
// Name is the canonical subject identifier for downstream matching:
// existing-object actions use the pre-change name, pure additions use the
// created object's name, and table-option actions leave it empty.
type Alter struct {
	Action string       `json:"action"`
	Name   string       `json:"name,omitempty"`
	Column *AlterColumn `json:"column,omitempty"`
	Index  *AlterIndex  `json:"index,omitempty"`
	// Constraint carries the declared constraint payload for constraint-bearing
	// alter specs (ADD CONSTRAINT ...) so coverage and rules can see the
	// constraint type even when no index definition is produced.
	Constraint *Constraint `json:"constraint,omitempty"`
	// PGColumnTransition retains lossless authored generation-transition facts.
	PGColumnTransition *PGColumnTransition `json:"-"`
	// PGColumnTuning retains authored statistics/column-option facts privately.
	PGColumnTuning *PGColumnTuning `json:"-"`
	// PGCompressionMethod retains the exact authored AST name; nil is unobserved.
	PGCompressionMethod *string `json:"-"`
	// PGColumnType preserves the exact modeled TYPE destination privately.
	PGColumnType          PGColumnTypeTarget     `json:"-"`
	PGColumnTypeModifiers *PGColumnTypeModifiers `json:"-"`
	PGColumnCollation     *PGColumnCollation     `json:"-"`
	// PGUsingIndexName preserves the exact PostgreSQL constraint index selection.
	PGUsingIndexName string `json:"-"`
	// PGKeyColumns and PGIncludeColumns retain exact ordered primary or unique index members.
	PGKeyColumns     []string `json:"-"`
	PGIncludeColumns []string `json:"-"`
	// PGCheckHasSubquery records a raw subquery in an ALTER TABLE CHECK predicate.
	PGCheckHasSubquery      bool     `json:"-"`
	PGCheckTrue             bool     `json:"-"`
	PGCheckNoInherit        bool     `json:"-"`
	PGCheckLiteral          string   `json:"-"`
	PGCheckNullTest         []string `json:"-"`
	PGCheckNullTestWholeRow bool     `json:"-"`
	// PGForeignKey preserves both ordered foreign-key column lists privately.
	PGForeignKey *PGForeignKeySelection `json:"-"`
	// PGAddColumnIfNotExists is the authored ADD COLUMN guard, separate from the table guard.
	PGAddColumnIfNotExists bool `json:"-"`
	// PGTableOwner carries the authored RoleSpec without serializing it.
	PGTableOwner PGTableOwnerTarget `json:"-"`
	// PGBulkTablespace preserves the authored endpoint and role selections.
	PGBulkTablespace *PGBulkTablespaceTarget `json:"-"`
	// PGTableReloptions preserves exact ordered SET/RESET table declarations.
	PGTableReloptions []PGTableReloption `json:"-"`
	// PGPartitionTarget preserves exact child target identity for ATTACH/DETACH PARTITION.
	PGPartitionTarget *PGDestructiveTableTarget `json:"-"`
	// Constraints carries CHECK members declared inside column definitions
	// of the same alter spec (ADD/MODIFY/CHANGE COLUMN ... CHECK(...)) —
	// the in-column form the catalog stores as a table-level CHECK member.
	Constraints []Constraint      `json:"constraints,omitempty"`
	Options     map[string]string `json:"options,omitempty"`
	// HasColumnPosition records a parsed FIRST|AFTER column-position clause;
	// Position carries the normalized fact (non-nil exactly when
	// HasColumnPosition is true).
	HasColumnPosition bool           `json:"has_column_position,omitempty"`
	Position          *AlterPosition `json:"position,omitempty"`
	// Partitions carries the named partition targets of a partition alter
	// action (DROP/TRUNCATE/EXCHANGE PARTITION), lower-cased as written and
	// in clause order. It is empty for the TRUNCATE PARTITION ALL form —
	// an empty name is never fabricated.
	Partitions []string `json:"partitions,omitempty"`
	// Placement carries the authored PLACEMENT POLICY assignment of the
	// `placement_policy` alter action — table-level (`Alter.Partitions`
	// empty) or partition-level (`Alter.Partitions` holds the bound member
	// names) (issue #99 T20).
	Placement *PlacementBinding `json:"placement,omitempty"`
	// AllPartitions marks the `TRUNCATE PARTITION ALL` form — a distinct
	// modeled fact from an empty Partitions list on the named forms.
	AllPartitions bool `json:"all_partitions,omitempty"`
	// ExchangeTable carries the exchanged counterpart table of
	// EXCHANGE PARTITION ... WITH TABLE x as written; Schema is empty when
	// the clause names an unqualified table.
	ExchangeTable *Table `json:"exchange_table,omitempty"`
	// ExchangeValidation is the effective validation clause of EXCHANGE
	// PARTITION: "without" only when WITHOUT VALIDATION is authored;
	// "with" covers both authored WITH VALIDATION and the absent clause —
	// the AST collapses the two, so "with" never proves the keyword was
	// explicit. The clause is never product-verified compatibility.
	ExchangeValidation string `json:"exchange_validation,omitempty"`
	// PartitionDefs carries the member definitions an ADD PARTITION or
	// REORGANIZE PARTITION ... INTO clause declares, with names and
	// boundary clauses in authored order. nil when the action declares no
	// member definitions (PARTITIONS n / bare forms).
	PartitionDefs []PartitionDef `json:"partition_defs,omitempty"`
	// PartitionCount carries the authored count of `ADD PARTITION
	// PARTITIONS n` and `COALESCE PARTITION n`; nil when the clause names
	// no count. Zero is never authored successfully — a written 0 stays
	// nil here because the AST stores the absent marker the same way.
	PartitionCount *uint64 `json:"partition_count,omitempty"`
	// PartitionScheme carries the new partitioning declaration of the
	// `partition` action (ALTER TABLE ... PARTITION BY ...). nil on every
	// other action.
	PartitionScheme *PartitionScheme `json:"partition_scheme,omitempty"`
	// OrderBy carries the authored ORDER BY column list of the
	// `order_by_columns` action in authored order — structure is captured
	// even though the server does not validate the names (probed:
	// ORDER BY <nonexistent> executes).
	OrderBy []OrderByItem `json:"order_by,omitempty"`
	// UnextractedOptions names parsed table-option clauses that were dropped
	// during extraction; see DDL.UnextractedOptions.
	UnextractedOptions []string `json:"unextracted_options,omitempty"`
	// TTL carries the authored TTL member on this ALTER spec — `TTL=`,
	// `TTL_ENABLE=`, or `TTL_JOB_INTERVAL=`. REMOVE TTL remains an action
	// (`remove_ttl`), not an option. The field records only what the clause
	// declares, never whether the catalog or prospective table has TTL.
	TTL []TTLDeclaration `json:"-"`
	// Attributes carries the authored ATTRIBUTES payload of the
	// `attributes` and `partition_attributes` actions. Partition targets
	// live in Alter.Partitions; the raw spec text stays unexported
	// vocabulary — consumers read Value/Default, never re-parse SQL
	// (issue #102 T23-R6).
	Attributes *AlterAttributesDecl `json:"-"`
	// TiFlashReplica carries the authored SET TIFLASH REPLICA declaration
	// of the `set_tiflash_replica` action — desired count, location
	// labels, and the hypothetical flag exactly as parsed.
	TiFlashReplica *TiFlashReplicaDecl `json:"-"`
}

// AlterAttributesDecl is one authored ATTRIBUTES clause.
type AlterAttributesDecl struct {
	// Value is the raw authored attribute list text
	// (`merge_option=allow,x=1`); empty when Default is set.
	Value string `json:"-"`
	// Default marks the authored `ATTRIBUTES=DEFAULT` clear form.
	Default bool `json:"-"`
}

// TiFlashReplicaDecl is one authored SET TIFLASH REPLICA declaration.
type TiFlashReplicaDecl struct {
	Count  uint64   `json:"-"`
	Labels []string `json:"-"`
	// Hypo marks the hypothetical-replica form used by the index advisor;
	// it mutates session state only and never reaches the catalog.
	Hypo bool `json:"-"`
}

// TTLClauseSource identifies how a parsed TTL clause was authored. TiDB
// feature comments and bare syntax reach the same AST nodes, so source
// preservation is required for the MySQL ignore/refusal distinction.
type TTLClauseSource string

const (
	TTLClauseSourceNative         TTLClauseSource = "native"
	TTLClauseSourceFeatureComment TTLClauseSource = "tidb_feature_comment"
	TTLClauseSourceUnproven       TTLClauseSource = "unproven"
)

// TTLDeclaration is one authored TTL member. Each optional fact is present
// only when the parser proved it; a missing member means unmodeled, never a
// catalog default or a proven absence.
type TTLDeclaration struct {
	Member        string          `json:"-"`
	Source        TTLClauseSource `json:"-"`
	TimeColumn    string          `json:"-"`
	IntervalValue string          `json:"-"`
	// IntervalExpr is the authored expression restored with SQL quoting —
	// the same member TiDB stores before checkTTLIntervalExpr evaluates it.
	// It stays empty when the expression could not be restored.
	IntervalExpr string   `json:"-"`
	IntervalUnit string   `json:"-"`
	Enabled      *bool    `json:"-"`
	JobInterval  string   `json:"-"`
	Unmodeled    []string `json:"-"`
}

// OrderByItem is one member of an ALTER TABLE ... ORDER BY declaration —
// the normalized column identity plus its authored direction.
type OrderByItem struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// IsPartitionAlterAction reports whether an alter-table action is a
// partition-scoped operation. The online-DDL classifier, coverage, and
// ordered state exclude these from the general modifier matrix because
// partition combinations carry their own adjudication (T14); the set is
// the one canonical vocabulary shared by rules, audit state, and
// coverage.
func IsPartitionAlterAction(action string) bool {
	switch action {
	case "drop_partition", "truncate_partition", "exchange_partition",
		"add_partitions", "reorganize_partition", "coalesce_partitions",
		"partition", "remove_partitioning",
		"rebuild_partition", "check_partitions", "optimize_partition",
		"repair_partition", "import_partition_tablespace", "discard_partition_tablespace":
		return true
	default:
		return false
	}
}
