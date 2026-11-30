// Package policy defines audit policy configuration in domain terms.
package policy

import "github.com/Fanduzi/DeltaScope/internal/domain/rule"

func ddlPgRules() map[string]RulePolicy {
	return map[string]RulePolicy{
		// Bounded PG17 column tuning declarations and native clamping.
		"ddl.pg.alter.column.statistics.target.valid": {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		"ddl.pg.alter.column.statistics.clamp.warn":   {Enabled: true, Level: rule.LevelWarning, Params: map[string]any{}},
		"ddl.pg.alter.column.options.valid":           {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		"ddl.pg.alter.column.storage.valid":           {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		"ddl.pg.alter.column.compression.valid":       {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		// Bounded PG17 existing-column generation checks and authored identity risks.
		"ddl.pg.alter.column.generation.transition.valid": {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		"ddl.pg.alter.identity.sequence_options.valid":    {Enabled: true, Level: rule.LevelBlocker, Params: map[string]any{}},
		"ddl.pg.alter.identity.restart.warn":              {Enabled: true, Level: rule.LevelWarning, Params: map[string]any{}},
		"ddl.pg.alter.identity.cycle.warn":                {Enabled: true, Level: rule.LevelWarning, Params: map[string]any{}},
		// PG migration-safety rules (PostgreSQL-only).
		"ddl.pg.create_index.concurrently.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_column.non_null_default.rewrite.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.constraint_columns.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter.add_check.name.available": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_check.not_valid.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.column_type.destination.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.column_type.source.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_data_type.rewrite.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.table.foreign_key.cross_schema.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.not_valid_constraint.validate.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},
		"ddl.pg.drop_index.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_column.non_null_no_default.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_foreign_key.targets.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_foreign_key.not_valid.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.constraint_using_index.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_primary_key.concurrent_index.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.validate_constraint.target.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.constraint_deferrability.target.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.drop_constraint.target.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_unique_constraint.concurrent_index.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.drop_constraint.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG object lifecycle rules (PostgreSQL-only).
		"ddl.pg.alter.drop_column.advisory": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.validate_constraint.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_column.nullable.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.rename_table.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_schema.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_schema.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.owner.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.owner.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.disable_trigger.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.attach_partition.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.detach_partition.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.persistence.transition.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_logged.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_unlogged.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.tablespace.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_tablespace.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.access_method.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_access_method.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_replica_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_always_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_rule.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.disable_rule.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_replica_rule.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_always_rule.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.reloptions.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_reloptions.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.reset_reloptions.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_column_statistics.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_column_options.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.reset_column_options.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_column_storage.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_column_compression.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.cluster_on.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.set_without_cluster.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.detach_partition_finalize.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.replica_identity_full.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.replica_identity_nothing.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.replica_identity_using_index.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.replica_identity_using_index.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_schema.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_schema.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_schema.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_schema.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.sequence.declaration.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_sequence.cycle.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_sequence.restart.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_sequence.cycle.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_sequence.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_sequence.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_materialized_view.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_materialized_view.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.refresh_materialized_view.concurrently.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.refresh_materialized_view.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.refresh_materialized_view.no_data.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG type lifecycle rules (PostgreSQL-only).
		"ddl.pg.alter_type.enum.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_operator.change.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_type.change.target.valid":     {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.type.composite.valid":               {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.type.base.valid":                    {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_type.range.valid":            {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_type.enum.valid":             {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_type.enum.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.add_value.advisory": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.add_value.position.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_type.advisory": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_type.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PG composite type lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_type.composite.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.composite_rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.composite_set_schema.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG composite type attribute lifecycle rules (PostgreSQL-only).
		"ddl.pg.alter_type.add_attribute.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.drop_attribute.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.alter_attribute_type.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_type.rename_attribute.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG domain lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_domain.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_domain.constraint.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_domain.default.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_domain.not_null.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_domain.rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_domain.advisory": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_domain.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PG table privilege rules (PostgreSQL-only).
		"ddl.pg.grant.declaration.valid": {Enabled: true, Level: "blocker"},
		"ddl.pg.grant.table_privilege.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.grant.table_privilege.all.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.revoke.table_privilege.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.revoke.table_privilege.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PG extension lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_language.handler.valid": {Enabled: true, Level: "blocker"},
		"ddl.pg.create_extension.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_extension.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_extension.update.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_extension.set_schema.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_extension.advisory": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_extension.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_extension.add_member.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_extension.drop_member.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PG policy lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_policy.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_policy.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_policy.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_policy.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.enable_rls.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.disable_rls.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.force_rls.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.no_force_rls.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG trigger lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_constraint_trigger.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_trigger.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG function/procedure lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_function.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_function.security_definer.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_or_replace_function.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_function.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_procedure.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_procedure.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PG advanced view lifecycle rules (PostgreSQL-only).
		"ddl.pg.create_or_replace_view.advisory": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_temp_view.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_view.options.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.create_view.check_option.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_view.rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_view.set_schema.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_table.columns.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.inherits.valid":             {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.default_partition.valid":    {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.foreign_key.valid":          {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.expression.valid":           {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.keys.valid":                 {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.storage.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.of.valid":                   {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.on_commit.valid":            {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_table.like.target.valid":          {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_view.output.valid":                {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_index.include.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_index.opclass.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_index.destination.valid":           {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_index.options.valid":               {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_index.attach_partition.valid":      {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_operator_family.member.valid":      {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_operator_family.target.valid":     {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_view.column_default.valid":         {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_view.options.valid":                {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_materialized_view.extension.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_materialized_view.options.valid":   {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_view.owner.valid":                  {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_view.namespace.valid":              {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.drop_view.target.valid":                  {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.drop_view.cascade.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_schema.rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_schema.owner.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_index.rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_index.set_tablespace.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_materialized_view.rename.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_materialized_view.set_schema.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},

		"ddl.pg.create_publication.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_publication.target.valid": {Enabled: true, Level: "blocker"},
		"ddl.pg.alter_publication.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_publication.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_subscription.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_subscription.target.valid": {Enabled: true, Level: "blocker"},
		"ddl.pg.alter_subscription.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_subscription.disable.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_subscription.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},

		// PostgreSQL foreign object lifecycle rules (PG-only).
		"ddl.pg.create_foreign_table.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_foreign_table.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_foreign_table.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_foreign_table.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_foreign_server.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_foreign_server.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_foreign_server.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_user_mapping.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_user_mapping.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_user_mapping.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_foreign_data_wrapper.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_foreign_data_wrapper.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_foreign_data_wrapper.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_foreign_data_wrapper.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PostgreSQL annotation lifecycle rules (PG-only).
		"ddl.pg.comment_on.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.comment_on.remove.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.security_label.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.security_label.remove.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PostgreSQL event trigger lifecycle rules (PG-only).
		"ddl.pg.create_event_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_event_trigger.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_event_trigger.disable.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_event_trigger.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PostgreSQL rewrite rule lifecycle rules (PG-only).
		"ddl.pg.create_rule.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_rule.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_rule.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PostgreSQL collation lifecycle rules (PG-only).
		"ddl.pg.create_collation.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_collation.change.target.valid":  {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_collation.refresh.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_collation.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_collation.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		// PostgreSQL statistics lifecycle rules (PG-only).
		"ddl.pg.create_statistics.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_statistics.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_statistics.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_aggregate.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_aggregate.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_aggregate.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_operator.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_operator.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_operator.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_conversion.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_conversion.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_conversion.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_operator_family.change.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.create_operator_family.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_operator_family.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_operator_family.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_operator_class.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_operator_class.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_operator_class.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_text_search_configuration.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.text_search.change.target.valid": {Enabled: true, Level: rule.LevelBlocker},
		"ddl.pg.alter_text_search_configuration.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_text_search_configuration.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_text_search_dictionary.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_text_search_dictionary.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_text_search_dictionary.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_text_search_parser.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_text_search_parser.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_text_search_parser.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_text_search_template.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_text_search_template.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_text_search_template.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.create_transform.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.create_access_method.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_transform.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.drop_access_method.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"ddl.pg.alter_large_object.owner.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PostgreSQL table relationship rules (PG-only).
		"ddl.pg.alter.add_inherit.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.drop_inherit.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_of_type.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.drop_of_type.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PostgreSQL constraint deferrability rules (PG-only).
		"ddl.pg.alter.constraint_deferrable.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.constraint_initially_deferred.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		// PostgreSQL alter table final boundary rules (PG-only).
		"ddl.pg.alter.set_expression.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_identity.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.add_exclusion_constraint.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.move_all_tablespace.target.valid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params:  map[string]any{},
		},
		"ddl.pg.alter.move_all_tablespace.notice": {
			Enabled: true,
			Level:   rule.LevelNotice,
			Params:  map[string]any{},
		},
	}
}
