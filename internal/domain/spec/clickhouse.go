// Package spec defines normalized statement specifications for rule evaluation.
package spec

// ClickHouseDDL captures parser-neutral ClickHouse DDL facts extracted from AST nodes.
type ClickHouseDDL struct {
	OnCluster string `json:"on_cluster,omitempty"`

	// Table creation / engine structure.
	EngineName   string   `json:"engine_name,omitempty"`
	EngineFamily string   `json:"engine_family,omitempty"`
	EngineArgs   []string `json:"-"`

	HasTemporary bool   `json:"has_temporary,omitempty"`
	OrReplace    bool   `json:"or_replace,omitempty"`
	IfNotExists  bool   `json:"if_not_exists,omitempty"`
	IfExists     bool   `json:"if_exists,omitempty"`
	HasAsTable   bool   `json:"has_as_table,omitempty"`
	HasAsSelect  bool   `json:"has_as_select,omitempty"`
	HasTableFunc bool   `json:"has_table_func,omitempty"`
	TableComment string `json:"table_comment,omitempty"`

	HasOrderBy          bool     `json:"has_order_by,omitempty"`
	OrderByIsTupleEmpty bool     `json:"order_by_is_tuple_empty,omitempty"`
	OrderByExprs        []string `json:"order_by_exprs,omitempty"`
	OrderByColumns      []string `json:"order_by_columns,omitempty"`

	HasPrimaryKey     bool     `json:"has_primary_key,omitempty"`
	PrimaryKeyExprs   []string `json:"primary_key_exprs,omitempty"`
	PrimaryKeyColumns []string `json:"primary_key_columns,omitempty"`

	HasPartitionBy             bool     `json:"has_partition_by,omitempty"`
	PartitionByExpr            string   `json:"partition_by_expr,omitempty"`
	PartitionByColumns         []string `json:"partition_by_columns,omitempty"`
	PartitionByHasFunc         bool     `json:"partition_by_has_func,omitempty"`
	UnbucketedPartitionColumns []string `json:"-"`

	HasSampleBy  bool                `json:"has_sample_by,omitempty"`
	SampleByExpr string              `json:"sample_by_expr,omitempty"`
	HasTTL       bool                `json:"has_ttl,omitempty"`
	TTLExpr      string              `json:"ttl_expr,omitempty"`
	Settings     []ClickHouseSetting `json:"settings,omitempty"`
	Columns      []ClickHouseColumn  `json:"columns,omitempty"`

	// Destructive / lifecycle modifiers.
	HasSync    bool   `json:"has_sync,omitempty"`
	HasNoDelay bool   `json:"has_no_delay,omitempty"`
	DropTarget string `json:"drop_target,omitempty"`

	// Database DDL.
	DatabaseName   string `json:"database_name,omitempty"`
	DatabaseEngine string `json:"database_engine,omitempty"`

	// Specialized ClickHouse object payloads.
	Distributed      *ClickHouseDistributed      `json:"distributed,omitempty"`
	MaterializedView *ClickHouseMaterializedView `json:"materialized_view,omitempty"`
	View             *ClickHouseView             `json:"view,omitempty"`
	Optimize         *ClickHouseOptimize         `json:"optimize,omitempty"`
	AlterActions     []ClickHouseAlterAction     `json:"alter_actions,omitempty"`

	// Sensitive indicates credential-bearing ClickHouse DDL (e.g., external table
	// engines with embedded credentials, CREATE USER, CREATE NAMED COLLECTION,
	// CREATE DICTIONARY) whose raw SQL must be redacted in public output.
	Sensitive      bool   `json:"-"`
	RedactedAction string `json:"-"`
}

// ClickHouseSetting represents one key=value entry in a ClickHouse SETTINGS clause.
type ClickHouseSetting struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
}

// ClickHouseColumn captures ClickHouse-specific column type and storage modifiers.
type ClickHouseColumn struct {
	Name                        string `json:"name"`
	RawType                     string `json:"raw_type,omitempty"`
	BaseType                    string `json:"base_type,omitempty"`
	IsNullable                  bool   `json:"is_nullable,omitempty"`
	IsLowCardinality            bool   `json:"is_low_cardinality,omitempty"`
	InvalidNullableLowCardOrder bool   `json:"invalid_nullable_low_card_order,omitempty"`
	LowCardinalityInnerBaseType string `json:"low_cardinality_inner_base_type,omitempty"`
	HasCodec                    bool   `json:"has_codec,omitempty"`
	CodecExpr                   string `json:"codec_expr,omitempty"`
	CodecIsNone                 bool   `json:"codec_is_none,omitempty"`
	HasTTL                      bool   `json:"has_ttl,omitempty"`
	HasDefault                  bool   `json:"has_default,omitempty"`
	DefaultKind                 string `json:"default_kind,omitempty"` // DEFAULT, MATERIALIZED, ALIAS
	Comment                     string `json:"comment,omitempty"`
}

// ClickHouseDistributed captures arguments of ENGINE = Distributed(cluster, db, table[, sharding_key[, policy]]).
type ClickHouseDistributed struct {
	Cluster        string `json:"cluster,omitempty"`
	RemoteDatabase string `json:"remote_database,omitempty"`
	RemoteTable    string `json:"remote_table,omitempty"`
	HasShardingKey bool   `json:"has_sharding_key,omitempty"`
	ShardingKey    string `json:"sharding_key,omitempty"`
}

// ClickHouseMaterializedView captures CREATE MATERIALIZED VIEW structural facts.
type ClickHouseMaterializedView struct {
	ToDatabase      string `json:"to_database,omitempty"`
	ToTable         string `json:"to_table,omitempty"`
	HasToTable      bool   `json:"has_to_table,omitempty"`
	HasEngine       bool   `json:"has_engine,omitempty"`
	Populate        bool   `json:"populate,omitempty"`
	HasRefresh      bool   `json:"has_refresh,omitempty"`
	SelectHasStar   bool   `json:"select_has_star,omitempty"`
	SelectHasFinal  bool   `json:"select_has_final,omitempty"`
	SelectHasJoin   bool   `json:"select_has_join,omitempty"`
	SelectHasGlobal bool   `json:"select_has_global_join,omitempty"`
	HasSelectQuery  bool   `json:"has_select_query,omitempty"`
}

// ClickHouseView captures CREATE VIEW structural facts.
type ClickHouseView struct {
	OrReplace      bool `json:"or_replace,omitempty"`
	SelectHasStar  bool `json:"select_has_star,omitempty"`
	SelectHasFinal bool `json:"select_has_final,omitempty"`
}

// ClickHouseOptimize captures OPTIMIZE TABLE statement facts.
type ClickHouseOptimize struct {
	Table        string `json:"table,omitempty"`
	Database     string `json:"database,omitempty"`
	OnCluster    string `json:"on_cluster,omitempty"`
	Final        bool   `json:"final,omitempty"`
	Deduplicate  bool   `json:"deduplicate,omitempty"`
	HasPartition bool   `json:"has_partition,omitempty"`
}

// ClickHouseAlterActionKind identifies one sub-action inside ALTER TABLE.
type ClickHouseAlterActionKind string

const (
	CHAlterAddColumn             ClickHouseAlterActionKind = "add_column"
	CHAlterDropColumn            ClickHouseAlterActionKind = "drop_column"
	CHAlterModifyColumn          ClickHouseAlterActionKind = "modify_column"
	CHAlterRenameColumn          ClickHouseAlterActionKind = "rename_column"
	CHAlterClearColumn           ClickHouseAlterActionKind = "clear_column"
	CHAlterAddIndex              ClickHouseAlterActionKind = "add_index"
	CHAlterDropIndex             ClickHouseAlterActionKind = "drop_index"
	CHAlterMaterializeIndex      ClickHouseAlterActionKind = "materialize_index"
	CHAlterClearIndex            ClickHouseAlterActionKind = "clear_index"
	CHAlterAddProjection         ClickHouseAlterActionKind = "add_projection"
	CHAlterDropProjection        ClickHouseAlterActionKind = "drop_projection"
	CHAlterMaterializeProjection ClickHouseAlterActionKind = "materialize_projection"
	CHAlterClearProjection       ClickHouseAlterActionKind = "clear_projection"
	CHAlterAttachPartition       ClickHouseAlterActionKind = "attach_partition"
	CHAlterDetachPartition       ClickHouseAlterActionKind = "detach_partition"
	CHAlterDropPartition         ClickHouseAlterActionKind = "drop_partition"
	CHAlterReplacePartition      ClickHouseAlterActionKind = "replace_partition"
	CHAlterFreezePartition       ClickHouseAlterActionKind = "freeze_partition"
	CHAlterModifyOrderBy         ClickHouseAlterActionKind = "modify_order_by"
	CHAlterModifyTTL             ClickHouseAlterActionKind = "modify_ttl"
	CHAlterRemoveTTL             ClickHouseAlterActionKind = "remove_ttl"
	CHAlterModifySetting         ClickHouseAlterActionKind = "modify_setting"
	CHAlterResetSetting          ClickHouseAlterActionKind = "reset_setting"
	CHAlterModifyQuery           ClickHouseAlterActionKind = "modify_query"
	CHAlterDeleteMutation        ClickHouseAlterActionKind = "delete_mutation"
	CHAlterUpdateMutation        ClickHouseAlterActionKind = "update_mutation"
)

// ClickHouseAlterAction captures one sub-action inside a ClickHouse ALTER TABLE statement.
type ClickHouseAlterAction struct {
	Kind            ClickHouseAlterActionKind `json:"kind"`
	ColumnName      string                    `json:"column_name,omitempty"`
	NewColumnName   string                    `json:"new_column_name,omitempty"`
	AfterColumn     string                    `json:"after_column,omitempty"`
	Column          *ClickHouseColumn         `json:"column,omitempty"`
	IfExists        bool                      `json:"if_exists,omitempty"`
	IfNotExists     bool                      `json:"if_not_exists,omitempty"`
	HasWhere        bool                      `json:"has_where,omitempty"`
	WhereAlwaysTrue bool                      `json:"where_always_true,omitempty"`
	InPartition     bool                      `json:"in_partition,omitempty"`
	HasDetached     bool                      `json:"has_detached,omitempty"`
	OrderByExpr     string                    `json:"order_by_expr,omitempty"`
	RemoveProperty  string                    `json:"remove_property,omitempty"`
}

// ClickHouseSelect captures ClickHouse SELECT/DML audit facts.
type ClickHouseSelect struct {
	HasSelectStar          bool     `json:"has_select_star,omitempty"`
	HasFinal               bool     `json:"has_final,omitempty"`
	HasJoin                bool     `json:"has_join,omitempty"`
	HasGlobalJoin          bool     `json:"has_global_join,omitempty"`
	HasLimit               bool     `json:"has_limit,omitempty"`
	HasOrderBy             bool     `json:"has_order_by,omitempty"`
	HasPrewhere            bool     `json:"has_prewhere,omitempty"`
	HasIntoOutfile         bool     `json:"has_into_outfile,omitempty"`
	ExternalTableFunctions []string `json:"external_table_functions,omitempty"`
	Tables                 []Table  `json:"tables,omitempty"`
}

// ClickHouseDML captures ClickHouse-specific DML attributes attached to spec.DML.
type ClickHouseDML struct {
	Sensitive       bool   `json:"-"`
	OnCluster       string `json:"on_cluster,omitempty"`
	WhereAlwaysTrue bool   `json:"where_always_true,omitempty"`
	HasColumnList   bool   `json:"has_column_list,omitempty"`
	SelectHasStar   bool   `json:"select_has_star,omitempty"`
	SelectHasFinal  bool   `json:"select_has_final,omitempty"`
}

// ClickHouseInstanceFacts holds live ClickHouse server facts read from system.* tables.
// Internal-only (`json:"-"` on InstanceFacts) so raw cluster names and metadata stay bounded.
type ClickHouseInstanceFacts struct {
	ClustersKnown  bool              `json:"-"`
	Clusters       map[string]bool   `json:"-"` // exact cluster name -> true
	DatabasesKnown bool              `json:"-"`
	Databases      map[string]string `json:"-"` // exact database name -> engine (Atomic, Ordinary, Replicated, ...)
}

// ClickHouseTableSnapshot holds live ClickHouse table metadata read from system.tables/columns/parts.
// Internal-only (`json:"-"` on TableSnapshot).
type ClickHouseTableSnapshot struct {
	Engine             string                        `json:"-"`
	EngineFull         string                        `json:"-"`
	SortingKey         string                        `json:"-"`
	PrimaryKey         string                        `json:"-"`
	PartitionKey       string                        `json:"-"`
	TotalRows          int64                         `json:"-"`
	TotalRowsKnown     bool                          `json:"-"`
	TotalBytes         int64                         `json:"-"`
	TotalBytesKnown    bool                          `json:"-"`
	ActiveParts        int                           `json:"-"`
	ActivePartsKnown   bool                          `json:"-"`
	ColumnsKnown       bool                          `json:"-"`
	Columns            map[string]ClickHouseColumn   `json:"-"` // exact case-sensitive column name -> metadata
	CaseMismatchTables []string                      `json:"-"` // case-insensitive table matches in the same database when Exists == false
	LocalTargetTable   *ClickHouseLocalTableSnapshot `json:"-"` // resolved local table for ENGINE = Distributed(...)
}

// ClickHouseLocalTableSnapshot records whether the local backing table referenced by
// ENGINE = Distributed(cluster, db, local_table) exists in system.tables.
type ClickHouseLocalTableSnapshot struct {
	Database           string   `json:"-"`
	Table              string   `json:"-"`
	Exists             bool     `json:"-"`
	Engine             string   `json:"-"`
	CaseMismatchTables []string `json:"-"`
}
