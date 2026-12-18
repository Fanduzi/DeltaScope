// Package policy defines audit policy configuration in domain terms.
package policy

import "github.com/Fanduzi/DeltaScope/internal/domain/rule"

func dmlRules() map[string]RulePolicy {
	return map[string]RulePolicy{
		"dml.where.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"dml.limit.forbid": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.order_by.forbid": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.subquery.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.join.on.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"dml.insert.rows.max_count": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"limit": 100,
			},
		},
		"dml.replace.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.insert.select.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.insert.on_duplicate.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"forbid": true,
			},
		},
		"dml.table.denylist.forbid": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"schemas":          []string{},
				"tables":           []string{},
				"qualified_tables": []string{},
			},
		},
		"dml.table.exists.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
		},
		"dml.ch.delete.where.require": {
			Enabled: true,
			Level:   rule.LevelBlocker,
			Params: map[string]any{
				"required": true,
			},
		},
		"dml.ch.insert.columns.require": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params: map[string]any{
				"required": true,
			},
		},
		"dml.ch.select.star.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"dml.ch.select.final.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
		"dml.ch.select.external_table_function.warn": {
			Enabled: true,
			Level:   rule.LevelWarning,
			Params:  map[string]any{},
		},
	}
}
