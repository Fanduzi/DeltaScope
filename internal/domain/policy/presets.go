// Package policy defines audit policy configuration in domain terms.
package policy

import (
	"errors"
	"fmt"
	"strings"
)

// Preset identifies a built-in DeltaScope policy baseline.
type Preset string

const (
	// PresetSafety enables high-signal production safety, lock/rewrite, data-loss,
	// security-definer, and schema-validity/existence checks while disabling style,
	// naming, housekeeping limits, and pure lifecycle notices.
	PresetSafety Preset = "safety"
	// PresetStandard keeps safety, locking, rewrite, validity, compatibility,
	// existence, keyword, and redundant-index checks enabled while disabling
	// opinionated house-style, naming, and blanket DDL forbid rules.
	PresetStandard Preset = "standard"
	// PresetStrict matches Default() verbatim for full backward compatibility.
	PresetStrict Preset = "strict"
)

var (
	// ErrInvalidPreset indicates an unsupported built-in policy preset name.
	ErrInvalidPreset = errors.New("unsupported preset")
	// ErrPresetConflict indicates a requested preset conflicts with the config file preset.
	ErrPresetConflict = errors.New("preset conflict")
)

// ParsePreset validates and canonicalizes a preset name.
// Empty or whitespace-only input returns "" (unspecified) with no error.
func ParsePreset(raw string) (Preset, error) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "":
		return "", nil
	case string(PresetSafety):
		return PresetSafety, nil
	case string(PresetStandard):
		return PresetStandard, nil
	case string(PresetStrict):
		return PresetStrict, nil
	default:
		return "", fmt.Errorf("%w %q: use safety, standard, or strict", ErrInvalidPreset, trimmed)
	}
}

// ForPreset builds the Policy baseline for the given built-in preset.
// Empty preset and PresetStrict return Default() verbatim.
func ForPreset(preset Preset) (Policy, error) {
	parsed, err := ParsePreset(string(preset))
	if err != nil {
		return Policy{}, err
	}

	switch parsed {
	case "", PresetStrict:
		return Default(), nil
	case PresetStandard:
		cfg := Default()
		disableRules(cfg, standardDisabledRuleIDs)
		return cfg, nil
	case PresetSafety:
		cfg := Default()
		disableRules(cfg, standardDisabledRuleIDs)
		disableRules(cfg, safetyExtraDisabledRuleIDs)
		for ruleID, ruleCfg := range cfg.Rules {
			if strings.HasSuffix(ruleID, ".notice") {
				if _, keep := safetyKeptNoticeRuleIDs[ruleID]; keep {
					continue
				}
				ruleCfg.Enabled = false
				cfg.Rules[ruleID] = ruleCfg
			}
		}
		return cfg, nil
	default:
		return Policy{}, fmt.Errorf("%w %q: use safety, standard, or strict", ErrInvalidPreset, string(preset))
	}
}

func disableRules(cfg Policy, ruleIDs []string) {
	for _, ruleID := range ruleIDs {
		ruleCfg, ok := cfg.Rules[ruleID]
		if !ok {
			continue
		}
		ruleCfg.Enabled = false
		cfg.Rules[ruleID] = ruleCfg
	}
}

var standardDisabledRuleIDs = []string{
	// Comments and audit columns.
	"ddl.table.comment.require",
	"ddl.table.comment.max_length",
	"ddl.column.comment.require",
	"ddl.table.audit_columns.require",

	// Explicit MySQL table and column charset/collation defaults.
	"ddl.table.engine.allowlist",
	"ddl.table.charset.allowlist",
	"ddl.table.row_format.allowlist",
	"ddl.table.auto_increment.init_value.require",
	"ddl.column.charset.allowlist",
	"ddl.column.collation.allowlist",
	"ddl.column.charset_collation.match.require",

	// Opinionated primary-key, column type, and default style checks.
	"ddl.table.primary_key.bigint.require",
	"ddl.table.primary_key.unsigned.require",
	"ddl.table.primary_key.auto_increment.require",
	"ddl.column.default.require",
	"ddl.column.not_null.require",
	"ddl.column.float_double.forbid",
	"ddl.column.blob_text.forbid",
	"ddl.column.json.forbid",
	"ddl.column.bit.forbid",
	"ddl.column.timestamp.forbid",
	"ddl.column.char.max_length",

	// Structured naming prefix/suffix/contains/pattern checks.
	"ddl.table.name.prefix.require",
	"ddl.table.name.suffix.require",
	"ddl.table.name.contains.require",
	"ddl.table.name.pattern.require",
	"ddl.column.name.prefix.require",
	"ddl.column.name.suffix.require",
	"ddl.column.name.contains.require",
	"ddl.column.name.pattern.require",
	"ddl.index.name.pattern.require",
	"ddl.index.unique.prefix.require",
	"ddl.index.unique.suffix.require",
	"ddl.index.unique.contains.require",
	"ddl.index.secondary.prefix.require",
	"ddl.index.secondary.suffix.require",
	"ddl.index.secondary.contains.require",
	"ddl.index.fulltext.prefix.require",
	"ddl.index.fulltext.suffix.require",
	"ddl.index.fulltext.contains.require",
	"ddl.constraint.primary_key.name.prefix.require",
	"ddl.constraint.primary_key.name.suffix.require",
	"ddl.constraint.primary_key.name.contains.require",
	"ddl.constraint.unique_key.name.prefix.require",
	"ddl.constraint.unique_key.name.suffix.require",
	"ddl.constraint.unique_key.name.contains.require",
	"ddl.constraint.foreign_key.name.prefix.require",
	"ddl.constraint.foreign_key.name.suffix.require",
	"ddl.constraint.foreign_key.name.contains.require",
	"ddl.constraint.check.name.prefix.require",
	"ddl.constraint.check.name.suffix.require",
	"ddl.constraint.check.name.contains.require",
	"ddl.alter.add_index.unique.prefix.require",
	"ddl.alter.add_index.unique.suffix.require",
	"ddl.alter.add_index.unique.contains.require",
	"ddl.alter.add_index.secondary.prefix.require",
	"ddl.alter.add_index.secondary.suffix.require",
	"ddl.alter.add_index.secondary.contains.require",
	"ddl.alter.add_index.fulltext.prefix.require",
	"ddl.alter.add_index.fulltext.suffix.require",
	"ddl.alter.add_index.fulltext.contains.require",

	// Blanket DDL bans commonly used in normal applications.
	"ddl.table.foreign_key.forbid",
	"ddl.table.partition.forbid",
	"ddl.table.create_like.forbid",
	"ddl.table.create_as.forbid",
	"ddl.view.create.forbid",
	"ddl.view.drop.forbid",
	"ddl.alter.change_column.forbid",
	"ddl.alter.modify_column.forbid",
	"ddl.alter.rename_index.forbid",

	// Syntactic blanket bans on MySQL/TiDB MODIFY/CHANGE full-definition restatements.
	// Real default and nullability transitions remain enforced by metadata/ordered-state-aware
	// ddl.alter.{modify,change}_column.compatibility.require and
	// ddl.alter.modify_column.explicit_nullability_change.forbid; PostgreSQL single-purpose
	// SET/DROP DEFAULT and SET/DROP NOT NULL rules remain enabled.
	"ddl.alter.modify_column.explicit_default_change.forbid",
	"ddl.alter.change_column.explicit_default_change.forbid",
	"ddl.alter.change_column.explicit_nullability_change.forbid",

	// ClickHouse style, comments, naming, and opinionated engine/type governance.
	"ddl.ch.table.engine.allowlist",
	"ddl.ch.table.comment.require",
	"ddl.ch.column.comment.require",
	"ddl.ch.table.name.pattern.require",
	"ddl.ch.column.name.pattern.require",
	"ddl.ch.column.float.warn",
	"ddl.ch.column.codec.recommend.notice",
}

// safetyKeptNoticeRuleIDs lists .notice-named rules that emit blockers for proven
// refusals and/or Audit Evidence Gaps, so safety keeps them enabled.
var safetyKeptNoticeRuleIDs = map[string]struct{}{
	"ddl.mysql.server.create.notice":           {},
	"ddl.mysql.server.alter.notice":            {},
	"ddl.mysql.server.drop.notice":             {},
	"ddl.alter.keys_toggle.notice":             {},
	"ddl.constraint.check.not_enforced.notice": {},
	"ddl.constraint.check.ignored.notice":      {},
}

var safetyExtraDisabledRuleIDs = []string{
	"ddl.index.total.max_count",
	"ddl.index.columns.max_count",
	"ddl.alter.add_index.columns.max_count",
	"ddl.table.primary_key.columns.max_count",
	"ddl.column.varchar.max_length",
	"ddl.table.columns.min_count",
	"ddl.alter.merge.mysql.require",
	"ddl.alter.merge.tidb.require",
	"dml.insert.rows.max_count",
	"dml.limit.forbid",
	"dml.order_by.forbid",
	"dml.subquery.forbid",
	"dml.insert.select.forbid",
	"dml.insert.on_duplicate.forbid",

	// Pure offline notice advisory for MODIFY COLUMN when prior nullability is unknown
	// (stays enabled in standard/strict; real transitions stay blocked in safety).
	"ddl.alter.modify_column.explicit_nullability_change.unknown_prior_state.advisory",

	// ClickHouse housekeeping/advisory checks disabled in safety preset.
	"ddl.ch.table.order_by.columns.max_count",
	"ddl.ch.table.replicated.cluster.warn",
	"ddl.ch.column.nullable.warn",
	"dml.ch.insert.columns.require",
	"dml.ch.select.star.warn",
}
