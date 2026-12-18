// Package policy defines audit policy configuration in domain terms.
package policy

import "github.com/Fanduzi/DeltaScope/internal/domain/rule"

func ddlClickHouseRules() map[string]RulePolicy {
	return map[string]RulePolicy{
		// Table engine, sorting key, primary key, partitioning, cluster & distributed rules.
		"ddl.ch.table.engine.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.table.engine.allowlist": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"allowlist": []string{
					"mergetree",
					"replicated_mergetree",
					"shared_mergetree",
					"replacing_mergetree",
					"summing_mergetree",
					"aggregating_mergetree",
					"collapsing_mergetree",
					"versioned_collapsing_mergetree",
					"graphite_mergetree",
					"coalescing_mergetree",
					"distributed",
				},
			},
		},
		"ddl.ch.table.order_by.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.table.order_by.nullable.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.table.order_by.columns.max_count": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"limit": 4,
			},
		},
		"ddl.ch.table.primary_key.order_by_prefix.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.table.partition_by.nullable.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.table.partition_by.high_cardinality.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.table.replicated.cluster.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.distributed.sharding_key.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},

		// Column governance: Nullable, LowCardinality, Codec, Float, Comments, Naming.
		"ddl.ch.column.nullable_low_cardinality.invalid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.column.nullable.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.column.low_cardinality.type.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.column.codec.none.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.column.codec.recommend.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.ch.column.float.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.table.comment.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.column.comment.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.table.name.pattern.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"pattern": "^[a-z][a-z0-9_]*$",
			},
		},
		"ddl.ch.column.name.pattern.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"pattern": "^[a-z][a-z0-9_]*$",
			},
		},

		// Materialized views, views, databases, alter mutations & operations.
		"ddl.ch.mv.to_table.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.mv.populate.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.mv.select_star.forbid": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.alter.mutation.delete.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.alter.mutation.update.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.mutation.where.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.ch.alter.drop_column.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.modify_column.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.drop_partition.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.alter.modify_order_by.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.ttl.change.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.ch.table.drop.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.table.truncate.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.database.drop.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.database.engine.ordinary.forbid": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"ddl.ch.optimize.final.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},

		// Metadata-aware live ClickHouse system.* rules.
		"ddl.ch.table.exists.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.table.create.exists.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.column.exists.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.alter.add_column.exists.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.cluster.exists.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.distributed.local_table.exists.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.ch.parts.active.max_count": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"limit": 300,
			},
		},
	}
}
