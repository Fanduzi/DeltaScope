// Package ddl defines Tier-1 DDL rules.
package ddl

import (
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// Register installs the first Tier-1 DDL rule batch into the shared registry.
func Register(registry *rule.Registry, cfg policy.Policy) error {
	for _, factory := range []struct {
		ruleID    string
		construct func(policy.RulePolicy) (rule.StatementRule, error)
	}{
		{ruleID: ruleIDTableCommentRequired, construct: newTableCommentRequiredRule},
		{ruleID: ruleIDTableNameMaxLength, construct: newTableNameMaxLengthRule},
		{ruleID: ruleIDTableNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDTableNamePrefixRequire, "table", rule.LevelWarning, cfg, selectTableName)
		}},
		{ruleID: ruleIDTableNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDTableNameSuffixRequire, "table", rule.LevelWarning, cfg, selectTableName)
		}},
		{ruleID: ruleIDTableNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDTableNameContainsRequire, "table", rule.LevelWarning, cfg, selectTableName)
		}},
		{ruleID: ruleIDPrimaryKeyRequired, construct: newPrimaryKeyRequiredRule},
		{ruleID: ruleIDPrimaryKeyColumnsMaxCount, construct: newPrimaryKeyColumnCountRule},
		{ruleID: ruleIDPrimaryKeyBigintRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSinglePrimaryKeyColumnRule(ruleIDPrimaryKeyBigintRequire, rule.LevelBlocker, "must use bigint", "change the primary key column type to bigint", func(column spec.Column) bool {
				return baseType(column) == "bigint"
			}, cfg)
		}},
		{ruleID: ruleIDPrimaryKeyUnsignedRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSinglePrimaryKeyColumnRule(ruleIDPrimaryKeyUnsignedRequire, rule.LevelBlocker, "must be unsigned", "mark the primary key column as UNSIGNED", func(column spec.Column) bool {
				return column.Unsigned
			}, cfg)
		}},
		{ruleID: ruleIDPrimaryKeyAutoIncrementRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSinglePrimaryKeyColumnRule(ruleIDPrimaryKeyAutoIncrementRequire, rule.LevelBlocker, "must use auto_increment", "add AUTO_INCREMENT to the primary key column", func(column spec.Column) bool {
				return column.AutoIncrement
			}, cfg)
		}},
		{ruleID: ruleIDPrimaryKeyNotNullRequire, construct: newPrimaryKeyNotNullRule},
		{ruleID: ruleIDTableColumnsMinCount, construct: newTableColumnsMinCountRule},
		{ruleID: ruleIDTableAuditColumnsRequire, construct: newTableAuditColumnsRequiredRule},
		{ruleID: ruleIDColumnCommentRequire, construct: newColumnCommentRequiredRule},
		{ruleID: ruleIDColumnNameMaxLength, construct: newColumnNameMaxLengthRule},
		{ruleID: ruleIDColumnNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDColumnNamePrefixRequire, "column", rule.LevelWarning, cfg, selectColumnNames)
		}},
		{ruleID: ruleIDColumnNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDColumnNameSuffixRequire, "column", rule.LevelWarning, cfg, selectColumnNames)
		}},
		{ruleID: ruleIDColumnNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDColumnNameContainsRequire, "column", rule.LevelWarning, cfg, selectColumnNames)
		}},
		{ruleID: ruleIDTableNamePatternRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierPatternRule(ruleIDTableNamePatternRequire, "table", rule.LevelBlocker, cfg, selectTableName)
		}},
		{ruleID: ruleIDColumnNamePatternRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierPatternRule(ruleIDColumnNamePatternRequire, "column", rule.LevelBlocker, cfg, selectColumnNames)
		}},
		{ruleID: ruleIDIndexNamePatternRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierPatternRule(ruleIDIndexNamePatternRequire, "index", rule.LevelBlocker, cfg, selectIndexNames, appliesToDDLWithIndexes)
		}},
		{ruleID: ruleIDTableNameKeywordForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierKeywordRule(ruleIDTableNameKeywordForbid, "table", rule.LevelBlocker, cfg, selectTableName)
		}},
		{ruleID: ruleIDColumnNameKeywordForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierKeywordRule(ruleIDColumnNameKeywordForbid, "column", rule.LevelBlocker, cfg, selectColumnNames)
		}},
		{ruleID: ruleIDIndexNameKeywordForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIdentifierKeywordRule(ruleIDIndexNameKeywordForbid, "index", rule.LevelBlocker, cfg, selectIndexNames, appliesToDDLWithIndexes)
		}},
		{ruleID: ruleIDConstraintPrimaryKeyNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDConstraintPrimaryKeyNamePrefixRequire, "primary key constraint", rule.LevelWarning, cfg, selectPrimaryKeyConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintPrimaryKeyNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDConstraintPrimaryKeyNameSuffixRequire, "primary key constraint", rule.LevelWarning, cfg, selectPrimaryKeyConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintPrimaryKeyNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDConstraintPrimaryKeyNameContainsRequire, "primary key constraint", rule.LevelWarning, cfg, selectPrimaryKeyConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintUniqueKeyNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDConstraintUniqueKeyNamePrefixRequire, "unique key constraint", rule.LevelWarning, cfg, selectUniqueConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintUniqueKeyNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDConstraintUniqueKeyNameSuffixRequire, "unique key constraint", rule.LevelWarning, cfg, selectUniqueConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintUniqueKeyNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDConstraintUniqueKeyNameContainsRequire, "unique key constraint", rule.LevelWarning, cfg, selectUniqueConstraintNames, appliesToCreateTableOrAlterConstraintNames)
		}},
		{ruleID: ruleIDConstraintForeignKeyNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDConstraintForeignKeyNamePrefixRequire, "foreign key constraint", rule.LevelWarning, cfg, selectForeignKeyConstraintNames, appliesToCreateTableOrAlterFKConstraint)
		}},
		{ruleID: ruleIDConstraintForeignKeyNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDConstraintForeignKeyNameSuffixRequire, "foreign key constraint", rule.LevelWarning, cfg, selectForeignKeyConstraintNames, appliesToCreateTableOrAlterFKConstraint)
		}},
		{ruleID: ruleIDConstraintForeignKeyNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDConstraintForeignKeyNameContainsRequire, "foreign key constraint", rule.LevelWarning, cfg, selectForeignKeyConstraintNames, appliesToCreateTableOrAlterFKConstraint)
		}},
		{ruleID: ruleIDConstraintCheckNamePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingPrefixRule(ruleIDConstraintCheckNamePrefixRequire, "check constraint", rule.LevelWarning, cfg, selectCheckConstraintNames, appliesToCreateTableOrAlterCheckConstraint)
		}},
		{ruleID: ruleIDConstraintCheckNameSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingSuffixRule(ruleIDConstraintCheckNameSuffixRequire, "check constraint", rule.LevelWarning, cfg, selectCheckConstraintNames, appliesToCreateTableOrAlterCheckConstraint)
		}},
		{ruleID: ruleIDConstraintCheckNameContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newNamingContainsRule(ruleIDConstraintCheckNameContainsRequire, "check constraint", rule.LevelWarning, cfg, selectCheckConstraintNames, appliesToCreateTableOrAlterCheckConstraint)
		}},
		{ruleID: ruleIDColumnVarcharMaxLength, construct: newColumnVarcharMaxLengthRule},
		{ruleID: ruleIDColumnDefaultRequire, construct: newColumnDefaultRequiredRule},
		{ruleID: ruleIDColumnNotNullRequire, construct: newColumnNotNullRequiredRule},
		{ruleID: ruleIDColumnFloatDoubleForbid, construct: newColumnFloatDoubleForbiddenRule},
		{ruleID: ruleIDColumnBlobTextForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTypeForbiddenRule(ruleIDColumnBlobTextForbid, "blob/text", rule.LevelWarning, "switch to varchar or relax the blob/text policy intentionally", func(column spec.Column) bool {
				return isBlobTextLike(column) && !strings.EqualFold(baseType(column), "json")
			}, cfg)
		}},
		{ruleID: ruleIDColumnJSONForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTypeForbiddenRule(ruleIDColumnJSONForbid, "json", rule.LevelWarning, "store structured data in relational columns or relax the json policy intentionally", func(column spec.Column) bool {
				return strings.EqualFold(baseType(column), "json")
			}, cfg)
		}},
		{ruleID: ruleIDColumnBitForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTypeForbiddenRule(ruleIDColumnBitForbid, "bit", rule.LevelWarning, "use integer or boolean-friendly types instead of bit", func(column spec.Column) bool {
				return strings.EqualFold(baseType(column), "bit")
			}, cfg)
		}},
		{ruleID: ruleIDColumnTimestampForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTypeForbiddenRule(ruleIDColumnTimestampForbid, "timestamp", rule.LevelWarning, "prefer datetime unless the team intentionally allows timestamp columns", func(column spec.Column) bool {
				return strings.EqualFold(baseType(column), "timestamp")
			}, cfg)
		}},
		{ruleID: ruleIDColumnCharMaxLength, construct: newColumnCharMaxLengthRule},
		{ruleID: ruleIDColumnCharsetAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnValueAllowlistRule(ruleIDColumnCharsetAllowlist, "charset", []string{"utf8", "utf8mb4"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDColumnCollationAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnValueAllowlistRule(ruleIDColumnCollationAllowlist, "collation", []string{"utf8_general_ci", "utf8mb4_general_ci", "utf8mb4_bin"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDColumnCharsetCollationMatchRequire, construct: newColumnCharsetCollationMatchRule},
		{ruleID: ruleIDIndexTotalMaxCount, construct: newIndexTotalMaxCountRule},
		{ruleID: ruleIDIndexColumnsMaxCount, construct: newIndexColumnsMaxCountRule},
		{ruleID: ruleIDIndexUniquePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexPrefixRequiredRule(ruleIDIndexUniquePrefixRequire, spec.IndexKindUnique, "uniq_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexUniqueSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexSuffixRequiredRule(ruleIDIndexUniqueSuffixRequire, spec.IndexKindUnique, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexUniqueContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexContainsRequiredRule(ruleIDIndexUniqueContainsRequire, spec.IndexKindUnique, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexSecondaryPrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexPrefixRequiredRule(ruleIDIndexSecondaryPrefixRequire, spec.IndexKindSecondary, "idx_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexSecondarySuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexSuffixRequiredRule(ruleIDIndexSecondarySuffixRequire, spec.IndexKindSecondary, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexSecondaryContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexContainsRequiredRule(ruleIDIndexSecondaryContainsRequire, spec.IndexKindSecondary, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexFulltextPrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexPrefixRequiredRule(ruleIDIndexFulltextPrefixRequire, spec.IndexKindFulltext, "full_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexFulltextSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexSuffixRequiredRule(ruleIDIndexFulltextSuffixRequire, spec.IndexKindFulltext, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexFulltextContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexContainsRequiredRule(ruleIDIndexFulltextContainsRequire, spec.IndexKindFulltext, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDIndexDuplicateForbid, construct: newDuplicateIndexForbiddenRule},
		{ruleID: ruleIDIndexRedundantLeftPrefixForbid, construct: newRedundantLeftPrefixIndexRule},
		{ruleID: ruleIDIndexRedundantUniqueOverlapForbid, construct: newRedundantUniqueOverlapIndexRule},
		{ruleID: ruleIDAlterDropColumnForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropColumnForbid, "drop_column", "drop column", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterDropPrimaryKeyForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropPrimaryKeyForbid, "drop_primary_key", "drop primary key", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterDropIndexForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropIndexForbid, "drop_index", "drop index", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterRenameTableForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterRenameTableForbid, "rename_table", "rename table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterRenameColumnForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterRenameColumnForbid, "rename_column", "rename column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterRenameIndexForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterRenameRule(ruleIDAlterRenameIndexForbid, "rename_index", "rename index", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterDropPartitionForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDropPartitionForbidRule(cfg)
		}},
		{ruleID: ruleIDAlterTruncatePartitionForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTruncatePartitionForbidRule(cfg)
		}},
		{ruleID: ruleIDAlterExchangePartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newExchangePartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterDropPartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDropPartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterTruncatePartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTruncatePartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterExchangePartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newExchangePartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterDropPartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDropPartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterTruncatePartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTruncatePartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterExchangePartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newExchangePartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterExchangePartitionCounterpart, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newExchangeCounterpartCompatibilityRule(cfg)
		}},
		// T14: partition topology + maintenance — policy findings,
		// applicability gates, and member-target rules (frozen IDs per
		// CONTRACT §6; check_partition.target added by R1 amendment for
		// the missing-member soft-fail cell).
		{ruleID: ruleIDAlterReorganizePartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newReorganizePartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterAddPartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAddPartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterCoalescePartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCoalescePartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterPartitionByWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newPartitionByWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterRemovePartitioningWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRemovePartitioningWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterRebuildPartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRebuildPartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterOptimizePartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newOptimizePartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterRepairPartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRepairPartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterCheckPartitionWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCheckPartitionWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterImportPartitionTablespaceWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newImportPartitionTablespaceWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterDiscardPartitionTablespaceForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDiscardPartitionTablespaceForbidRule(cfg)
		}},
		{ruleID: ruleIDAlterReorganizePartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newReorganizePartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterAddPartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAddPartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterCoalescePartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCoalescePartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterPartitionByApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newPartitionByApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterRemovePartitioningApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRemovePartitioningApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterRebuildPartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRebuildPartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterOptimizePartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newOptimizePartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterRepairPartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRepairPartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterCheckPartitionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCheckPartitionApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterImportPartitionTablespaceApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newImportPartitionTablespaceApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterDiscardPartitionTablespaceApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDiscardPartitionTablespaceApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterReorganizePartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newReorganizePartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterAddPartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAddPartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterRebuildPartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRebuildPartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterOptimizePartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newOptimizePartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterRepairPartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRepairPartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterCheckPartitionTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCheckPartitionTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterImportPartitionTablespaceTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newImportPartitionTablespaceTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterDiscardPartitionTablespaceTarget, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDiscardPartitionTablespaceTargetRule(cfg)
		}},
		{ruleID: ruleIDAlterImportTablespaceWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newImportTablespaceWarnRule(cfg)
		}},
		{ruleID: ruleIDAlterDiscardTablespaceForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDiscardTablespaceForbidRule(cfg)
		}},
		{ruleID: ruleIDAlterImportTablespaceApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newImportTablespaceApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDAlterDiscardTablespaceApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDiscardTablespaceApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDMySQLTablespaceCreateWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTablespaceCreateWarnRule(cfg)
		}},
		{ruleID: ruleIDMySQLTablespaceAlterWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTablespaceAlterWarnRule(cfg)
		}},
		{ruleID: ruleIDMySQLTablespaceDropForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTablespaceDropForbidRule(cfg)
		}},
		{ruleID: ruleIDMySQLTablespaceApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTablespaceApplicabilityRule(cfg)
		}},
		{ruleID: ruleIDMySQLDropServerNotice, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLDropServerRule(cfg)
		}},
		{ruleID: ruleIDMySQLCreateServerNotice, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLCreateServerRule(cfg)
		}},
		{ruleID: ruleIDMySQLAlterServerNotice, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLAlterServerRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropSRID0, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropSRID0Rule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropDependency, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropDependencyRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropReserved, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropReservedRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropPrivilege, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropPrivilegeRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropAbsent, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropAbsentRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSDropAbsentNoop, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSDropAbsentNoopRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateSRID0, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateSRID0Rule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateDuplicateAttribute, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateDuplicateAttributeRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateMissingAttribute, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateMissingAttributeRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateExistence, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateExistenceRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateExistsNoop, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateExistsNoopRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateNameConflict, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateNameConflictRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreateOrgConflict, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreateOrgConflictRule(cfg)
		}},
		{ruleID: ruleIDMySQLSRSCreatePrivilege, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLSRSCreatePrivilegeRule(cfg)
		}},
		{ruleID: ruleIDMySQLAlterInstanceReloadTLS, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLAlterInstanceReloadTLSRule(cfg)
		}},
		{ruleID: ruleIDMySQLAlterInstanceRotateKey, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLAlterInstanceRotateKeyRule(cfg)
		}},
		{ruleID: ruleIDMySQLAlterInstancePrivilege, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMySQLAlterInstancePrivilegeRule(cfg)
		}},
		{ruleID: ruleIDAlterAddIndexColumnsMaxCount, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexColumnsMaxCountRule(8, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexDuplicateForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedDuplicateIndexForbiddenRule(rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexRedundantLeftPrefixForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedRedundantLeftPrefixRule(rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexRedundantUniqueOverlapForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedRedundantUniqueOverlapRule(rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexUniquePrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexPrefixRule(ruleIDAlterAddIndexUniquePrefixRequire, spec.IndexKindUnique, "uniq_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexUniqueSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexSuffixRule(ruleIDAlterAddIndexUniqueSuffixRequire, spec.IndexKindUnique, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexUniqueContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexContainsRule(ruleIDAlterAddIndexUniqueContainsRequire, spec.IndexKindUnique, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexSecondaryPrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexPrefixRule(ruleIDAlterAddIndexSecondaryPrefixRequire, spec.IndexKindSecondary, "idx_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexSecondarySuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexSuffixRule(ruleIDAlterAddIndexSecondarySuffixRequire, spec.IndexKindSecondary, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexSecondaryContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexContainsRule(ruleIDAlterAddIndexSecondaryContainsRequire, spec.IndexKindSecondary, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexFulltextPrefixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexPrefixRule(ruleIDAlterAddIndexFulltextPrefixRequire, spec.IndexKindFulltext, "full_", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexFulltextSuffixRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexSuffixRule(ruleIDAlterAddIndexFulltextSuffixRequire, spec.IndexKindFulltext, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterAddIndexFulltextContainsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterAddedIndexContainsRule(ruleIDAlterAddIndexFulltextContainsRequire, spec.IndexKindFulltext, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterChangeColumnForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterChangeColumnForbid, "change_column", "change column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterModifyColumnForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterModifyColumnForbid, "modify_column", "modify column", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterSetDataTypeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterSetDataTypeForbid, "set_data_type", "set data type", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterSetDefaultForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterSetDefaultForbid, "set_default", "set default", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterDropDefaultForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropDefaultForbid, "drop_default", "drop default", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterSetNotNullForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterSetNotNullForbid, "set_not_null", "set not null", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterDropNotNullForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropNotNullForbid, "drop_not_null", "drop not null", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterDropExpressionForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropExpressionForbid, "drop_expression", "drop expression", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterSetGeneratedForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterSetGeneratedForbid, "set_generated", "set generated", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterDropIdentityForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenAlterActionRule(ruleIDAlterDropIdentityForbid, "drop_identity", "drop identity", rule.LevelWarning, cfg, withDialectAllowlist(spec.DialectPostgreSQL))
		}},
		{ruleID: ruleIDAlterModifyColumnTargetTypeFamilyAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterTargetTypeFamilyRule(ruleIDAlterModifyColumnTargetTypeFamilyAllowlist, "modify_column", "modify column", rule.LevelBlocker, defaultConservativeAlterTypeFamilies, cfg)
		}},
		{ruleID: ruleIDAlterChangeColumnTargetTypeFamilyAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterTargetTypeFamilyRule(ruleIDAlterChangeColumnTargetTypeFamilyAllowlist, "change_column", "change column", rule.LevelBlocker, defaultConservativeAlterTypeFamilies, cfg)
		}},
		{ruleID: ruleIDAlterModifyColumnCompatibilityRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterColumnCompatibilityRule(ruleIDAlterModifyColumnCompatibilityRequire, "modify_column", "modify column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterChangeColumnCompatibilityRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterColumnCompatibilityRule(ruleIDAlterChangeColumnCompatibilityRequire, "change_column", "change column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterTableOptionCompatibilityRequire, construct: newAlterTableOptionCompatibilityRule},
		{ruleID: ruleIDAlterOnlineDDLApplicability, construct: newOnlineDDLApplicabilityRule},
		{ruleID: ruleIDAlterOnlineDDLWarn, construct: newOnlineDDLWarnRule},
		{ruleID: ruleIDTiDBAlterCompatOptionsNotice, construct: newTiDBAlterCompatOptionsNoticeRule},
		{ruleID: ruleIDAlterRebuildWarn, construct: newAlterRebuildWarnRule},
		{ruleID: ruleIDAlterKeysToggleNotice, construct: newAlterKeysToggleNoticeRule},
		{ruleID: ruleIDAlterCharsetConversionWarn, construct: newAlterCharsetConversionWarnRule},
		{ruleID: ruleIDAlterCharsetConversionApplicability, construct: newAlterCharsetConversionApplicabilityRule},
		{ruleID: ruleIDAlterTableOptionApplicability, construct: newAlterTableOptionApplicabilityRule},
		{ruleID: ruleIDAlterTableOptionWarn, construct: newAlterTableOptionWarnRule},
		{ruleID: ruleIDTiDBTTLWarn, construct: newTiDBTTLWarnRule},
		{ruleID: ruleIDTiDBPlacementWarn, construct: newTiDBPlacementWarnRule},
		{ruleID: ruleIDTiDBPlacementExistsRequire, construct: newTiDBPlacementExistsRequireRule},
		{ruleID: ruleIDAlterColumnDependencyRequire, construct: newColumnDependencyRule},
		{ruleID: ruleIDColumnAdvancedCompatibilityRequire, construct: newAdvancedCompatibilityRule},
		{ruleID: ruleIDAlterModifyColumnExplicitNullabilityChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newMetadataAwareForbiddenExplicitAlterColumnChangeRule(ruleIDAlterModifyColumnExplicitNullabilityChangeForbid, []string{"modify_column"}, "modify column", "explicit_nullability_change", rule.LevelBlocker, alterTouchesExplicitNullability, cfg)
		}},
		{ruleID: ruleIDAlterModifyColumnExplicitNullabilityUnknownPriorStateAdvisory, construct: newUnknownPriorNullabilityAdvisoryRule},
		{ruleID: ruleIDAlterChangeColumnExplicitNullabilityChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterChangeColumnExplicitNullabilityChangeForbid, []string{"change_column"}, "change column", "explicit_nullability_change", rule.LevelBlocker, alterTouchesExplicitNullability, cfg)
		}},
		{ruleID: ruleIDAlterModifyColumnExplicitDefaultChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterModifyColumnExplicitDefaultChangeForbid, []string{"modify_column"}, "modify column", "explicit_default_change", rule.LevelBlocker, alterTouchesExplicitDefault, cfg)
		}},
		{ruleID: ruleIDAlterChangeColumnExplicitDefaultChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterChangeColumnExplicitDefaultChangeForbid, []string{"change_column"}, "change column", "explicit_default_change", rule.LevelBlocker, alterTouchesExplicitDefault, cfg)
		}},

		// PG-native explicit default change semantic rules (action-space isolated).
		{ruleID: ruleIDAlterSetDefaultExplicitDefaultChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterSetDefaultExplicitDefaultChangeForbid, []string{"set_default", "set_column_default"}, "set default", "explicit_default_change", rule.LevelBlocker, alterTouchesExplicitDefault, cfg)
		}},
		{ruleID: ruleIDAlterDropDefaultExplicitDefaultChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterDropDefaultExplicitDefaultChangeForbid, []string{"drop_default", "drop_column_default"}, "drop default", "explicit_default_change", rule.LevelBlocker, alterTouchesExplicitDefault, cfg)
		}},

		// PG-native explicit nullability change semantic rules (action-space isolated).
		{ruleID: ruleIDAlterSetNotNullExplicitNullabilityChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterSetNotNullExplicitNullabilityChangeForbid, []string{"set_not_null"}, "set not null", "explicit_nullability_change", rule.LevelBlocker, alterTouchesExplicitNullability, cfg)
		}},
		{ruleID: ruleIDAlterDropNotNullExplicitNullabilityChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterDropNotNullExplicitNullabilityChangeForbid, []string{"drop_not_null"}, "drop not null", "explicit_nullability_change", rule.LevelBlocker, alterTouchesExplicitNullability, cfg)
		}},
		{ruleID: ruleIDAlterModifyColumnExplicitAutoIncrementChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterModifyColumnExplicitAutoIncrementChangeForbid, []string{"modify_column"}, "modify column", "explicit_auto_increment_change", rule.LevelBlocker, alterTouchesExplicitAutoIncrement, cfg)
		}},
		{ruleID: ruleIDAlterChangeColumnExplicitAutoIncrementChangeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenExplicitAlterColumnChangeRule(ruleIDAlterChangeColumnExplicitAutoIncrementChangeForbid, []string{"change_column"}, "change column", "explicit_auto_increment_change", rule.LevelBlocker, alterTouchesExplicitAutoIncrement, cfg)
		}},
		{ruleID: ruleIDTableCommentMaxLength, construct: newTableCommentMaxLengthRule},
		{ruleID: ruleIDTableEngineAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOptionAllowlistRule(ruleIDTableEngineAllowlist, "engine", "engine", []string{"InnoDB"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableRowSizeMaxBytesRequire, construct: newTableRowSizeRule},
		{ruleID: ruleIDTableCharsetAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOptionAllowlistRule(ruleIDTableCharsetAllowlist, "charset", "charset", []string{"utf8", "utf8mb4"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableCollationAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOptionAllowlistRule(ruleIDTableCollationAllowlist, "collate", "collation", []string{"utf8mb4_bin"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableRowFormatAllowlist, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOptionAllowlistRule(ruleIDTableRowFormatAllowlist, "row_format", "row format", []string{"DYNAMIC"}, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDIndexKeyLengthMaxBytesRequire, construct: newIndexKeyLengthRule},
		{ruleID: ruleIDTableAutoIncrementInitValueRequire, construct: newTableAutoIncrementInitValueRule},
		{ruleID: ruleIDTableForeignKeyForbid, construct: newTableForeignKeyForbidRule},
		{ruleID: ruleIDTablePartitionForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableBooleanShapeRule(ruleIDTablePartitionForbid, "partitioning", rule.LevelBlocker, func(ddl *spec.DDL) bool { return ddl.HasPartition }, cfg)
		}},
		{ruleID: ruleIDTableCreateLikeForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableBooleanShapeRule(ruleIDTableCreateLikeForbid, "like", rule.LevelBlocker, func(ddl *spec.DDL) bool { return ddl.HasReferTable }, cfg)
		}},
		{ruleID: ruleIDTableCreateAsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableBooleanShapeRule(ruleIDTableCreateAsForbid, "as select", rule.LevelBlocker, func(ddl *spec.DDL) bool { return ddl.HasSelect }, cfg)
		}},
		{ruleID: ruleIDViewCreateForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenDDLOperationRule(ruleIDViewCreateForbid, spec.DDLOperationCreateView, "create view", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDViewDropForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenDDLOperationRule(ruleIDViewDropForbid, spec.DDLOperationDropView, "drop view", rule.LevelBlocker, cfg)
		}},
		{ruleID: "ddl.view.target.valid", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.target.valid", rule.LevelBlocker, cfg), nil
		}},
		{ruleID: "ddl.view.source.valid", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.source.valid", rule.LevelBlocker, cfg), nil
		}},
		{ruleID: "ddl.view.security.definer.warn", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.security.definer.warn", rule.LevelWarning, cfg), nil
		}},
		{ruleID: "ddl.view.algorithm.warn", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.algorithm.warn", rule.LevelWarning, cfg), nil
		}},
		{ruleID: "ddl.view.check_option.valid", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.check_option.valid", rule.LevelBlocker, cfg), nil
		}},
		{ruleID: "ddl.view.options.ignored.warn", construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newViewLifecycleRule("ddl.view.options.ignored.warn", rule.LevelWarning, cfg), nil
		}},
		{ruleID: ruleIDTableDropForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenDDLOperationRule(ruleIDTableDropForbid, spec.DDLOperationDropTable, "drop table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableDropExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOperationExistenceRule(ruleIDTableDropExistsRequire, spec.DDLOperationDropTable, "drop table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableDropAdaptiveHashWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAdaptiveHashLifecycleRule(ruleIDTableDropAdaptiveHashWarn, spec.DDLOperationDropTable, "drop table", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDTableDropRowsMaxCount, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableRowCountRiskRule(ruleIDTableDropRowsMaxCount, spec.DDLOperationDropTable, "drop table", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDTableTruncateForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newForbiddenDDLOperationRule(ruleIDTableTruncateForbid, spec.DDLOperationTruncateTable, "truncate table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableTruncateExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOperationExistenceRule(ruleIDTableTruncateExistsRequire, spec.DDLOperationTruncateTable, "truncate table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableSplitRegionExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOperationExistenceRule(ruleIDTableSplitRegionExistsRequire, spec.DDLOperationSplitRegion, "split table region", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableCompactExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableOperationExistenceRule(ruleIDTableCompactExistsRequire, spec.DDLOperationCompactTable, "compact table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableTruncateInboundFK, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTruncateInboundFKRule(ruleIDTableTruncateInboundFK, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableRenameSourceExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRenameSourceExistsRequireRule(ruleIDTableRenameSourceExistsRequire, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableRenameDestExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newRenameDestExistsForbidRule(ruleIDTableRenameDestExistsForbid, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableLikeSourceExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newLikeSourceExistsRequireRule(ruleIDTableLikeSourceExistsRequire, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableCreateAsSourceExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newCreateAsSourceExistsRequireRule(ruleIDTableCreateAsSourceExistsRequire, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTiDBLocalTemporaryAlter, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTiDBLocalTemporaryRule(ruleIDTiDBLocalTemporaryAlter, "alter", "alter table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTiDBLocalTemporaryRename, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTiDBLocalTemporaryRule(ruleIDTiDBLocalTemporaryRename, "rename", "rename table", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTiDBLocalTemporaryLike, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTiDBLocalTemporaryRule(ruleIDTiDBLocalTemporaryLike, "like", "create table like", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableTruncateAdaptiveHashWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAdaptiveHashLifecycleRule(ruleIDTableTruncateAdaptiveHashWarn, spec.DDLOperationTruncateTable, "truncate table", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDTableTruncateRowsMaxCount, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableRowCountRiskRule(ruleIDTableTruncateRowsMaxCount, spec.DDLOperationTruncateTable, "truncate table", rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDTableTruncateCascadeWarn, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTruncateCascadeDependentsRule(ruleIDTableTruncateCascadeWarn, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDTableDenylistForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableDenylistRule(ruleIDTableDenylistForbid, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableExistsCreateForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableExistenceRule(ruleIDTableExistsCreateForbid, false, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDTableExistsAlterRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newTableExistenceRule(ruleIDTableExistsAlterRequire, true, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDCreateIndexColumnsExistRequire, construct: newCreateIndexColumnsExistRule},
		{ruleID: ruleIDAlterAddColumnExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterAddColumnExistsForbid, []string{"add_columns"}, "column", true, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterDropColumnExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterDropColumnExistsRequire, []string{"drop_column"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterModifyColumnExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterModifyColumnExistsRequire, []string{"modify_column"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterChangeColumnExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterChangeColumnExistsRequire, []string{"change_column"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterChangeColumnTargetExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTargetExistsRule(ruleIDAlterChangeColumnTargetExistsForbid, "change_column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterRenameColumnExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterRenameColumnExistsRequire, []string{"rename_column"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterRenameColumnTargetExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newColumnTargetExistsRule(ruleIDAlterRenameColumnTargetExistsForbid, "rename_column", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDAlterRenameColumnVersionRequire, construct: newRenameColumnVersionRule},
		{ruleID: ruleIDAlterSetDefaultExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterSetDefaultExistsRequire, []string{"set_column_default"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterDropDefaultExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterDropDefaultExistsRequire, []string{"drop_column_default"}, "column", false, rule.LevelBlocker, cfg, alterObjectName, snapshotHasColumn)
		}},
		{ruleID: ruleIDAlterColumnPositionExistsRequire, construct: newAlterColumnPositionExistsRule},
		{ruleID: ruleIDAlterAddIndexExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterAddIndexExistsForbid, []string{"add_constraint", "add_index", "create_index"}, "index", true, rule.LevelBlocker, cfg, alterIndexSubjectName, snapshotHasIndex)
		}},
		{ruleID: ruleIDAlterDropIndexExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexExistenceRule(ruleIDAlterDropIndexExistsRequire, []string{"drop_index"}, cfg, dropIndexTargetExists)
		}},
		{ruleID: ruleIDAlterRenameIndexExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newIndexExistenceRule(ruleIDAlterRenameIndexExistsRequire, []string{"rename_index"}, cfg, renameIndexTargetExists)
		}},
		{ruleID: ruleIDAlterIndexExistsRequire, construct: newAlterIndexExistsRule},
		{ruleID: ruleIDIndexInvisibleForbid, construct: newIndexInvisibleForbidRule},
		{ruleID: ruleIDIndexAdvancedCompatibilityRequire, construct: newIndexAdvancedCompatibilityRule},
		{ruleID: ruleIDAlterDropPrimaryKeyExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterPrimaryKeyExistenceRule(ruleIDAlterDropPrimaryKeyExistsRequire, rule.LevelBlocker, cfg)
		}},
		// PostgreSQL migration-safety rules (PG-only).
		{ruleID: ruleIDPGCreateIndexConcurrentlyRequire, construct: newCreateIndexConcurrentlyRequiredRule},
		{ruleID: ruleIDPGAlterAddColumnNonNullDefaultRewriteWarn, construct: newAddColumnNonNullDefaultRewriteWarnRule},
		{ruleID: ruleIDPGConstraintColumnsValid, construct: newPGConstraintColumnsRule},
		{ruleID: ruleIDPGAlterAddCheckNameAvailable, construct: newPGAddCheckNameRule},
		{ruleID: ruleIDPGAlterAddCheckNotValidRequire, construct: newAddCheckNotValidRequiredRule},
		{ruleID: ruleIDPGAlterColumnTypeDestinationValid, construct: newPGColumnTypeDestinationRule},
		{ruleID: ruleIDPGAlterColumnTypeSourceValid, construct: newPGColumnTypeSourceRule},
		{ruleID: ruleIDPGAlterSetDataTypeRewriteWarn, construct: newSetDataTypeRewriteWarnRule},
		{ruleID: ruleIDPGTableForeignKeyCrossSchemaAdvisory, construct: newTableForeignKeyCrossSchemaAdvisoryRule},
		{ruleID: ruleIDPGDropIndexAdvisory, construct: newDropIndexAdvisoryRule},
		{ruleID: ruleIDPGAlterAddColumnNonNullNoDefaultWarn, construct: newAddColumnNonNullNoDefaultWarnRule},
		{ruleID: ruleIDPGForeignKeyTargetsValid, construct: newPGForeignKeyTargetRule},
		{ruleID: ruleIDPGAlterAddForeignKeyNotValidRequire, construct: newPGForeignKeyNotValidRule},
		{ruleID: ruleIDPGConstraintUsingIndexValid, construct: newPGConstraintUsingIndexRule},
		{ruleID: ruleIDPGAlterAddPrimaryKeyConcurrentIndexWarn, construct: newPGPrimaryKeyConcurrentIndexRule},
		{ruleID: ruleIDPGAlterAddUniqueConstraintConcurrentIndexAdvisory, construct: newAddUniqueConstraintAdvisoryRule},
		{ruleID: ruleIDPGAlterDropConstraintAdvisory, construct: newDropConstraintAdvisoryRule},
		// PostgreSQL object lifecycle rules (PG-only).
		{ruleID: ruleIDPGAlterDropColumnAdvisory, construct: newDropColumnAdvisoryRule},
		{ruleID: ruleIDPGAlterValidateConstraintTargetRequire, construct: newPGValidateConstraintTargetRule},
		{ruleID: ruleIDPGAlterConstraintDeferrabilityTargetRequire, construct: newPGConstraintDeferrabilityTargetRule},
		{ruleID: ruleIDPGAlterDropConstraintTargetRequire, construct: newPGDropConstraintTargetRule},
		{ruleID: ruleIDPGAlterValidateConstraintAdvisory, construct: newValidateConstraintAdvisoryRule},
		{ruleID: ruleIDPGAlterAddColumnNullableNotice, construct: newAddColumnNullableNoticeRule},
		{ruleID: ruleIDPGAlterRenameTableTargetValid, construct: newPGRenameTableTargetRule},
		{ruleID: ruleIDPGAlterSetSchemaTargetValid, construct: newPGSetSchemaTargetRule},
		{ruleID: ruleIDPGAlterSetSchemaAdvisory, construct: newSetSchemaAdvisoryRule},
		{ruleID: ruleIDPGAlterTableOwnerTargetValid, construct: newPGTableOwnerTargetRule},
		{ruleID: ruleIDPGAlterOwnerAdvisory, construct: newOwnerAdvisoryRule},
		{ruleID: ruleIDPGAlterEnableTriggerNotice, construct: newEnableTriggerNoticeRule},
		{ruleID: ruleIDPGAlterDisableTriggerWarn, construct: newDisableTriggerWarnRule},
		{ruleID: ruleIDPGAlterAttachPartitionAdvisory, construct: newAttachPartitionAdvisoryRule},
		{ruleID: ruleIDPGAlterDetachPartitionWarn, construct: newDetachPartitionWarnRule},
		{ruleID: ruleIDPGAlterTablePersistenceValid, construct: newPGTablePersistenceRule},
		{ruleID: ruleIDPGAlterLoggedNotice, construct: newSetLoggedNoticeRule},
		{ruleID: ruleIDPGAlterUnloggedNotice, construct: newSetUnloggedNoticeRule},
		{ruleID: ruleIDPGAlterTableTablespaceTargetValid, construct: newPGTableTablespaceRule},
		{ruleID: ruleIDPGAlterSetTablespaceNotice, construct: newSetTablespaceNoticeRule},
		{ruleID: ruleIDPGAlterTableAccessMethodTargetValid, construct: newPGTableAccessMethodRule},
		{ruleID: ruleIDPGAlterSetAccessMethodWarn, construct: newSetAccessMethodWarnRule},
		{ruleID: ruleIDPGAlterEnableReplicaTriggerNotice, construct: newEnableReplicaTriggerNoticeRule},
		{ruleID: ruleIDPGAlterEnableAlwaysTriggerNotice, construct: newEnableAlwaysTriggerNoticeRule},
		{ruleID: ruleIDPGAlterEnableRuleNotice, construct: newEnableRuleNoticeRule},
		{ruleID: ruleIDPGAlterDisableRuleWarn, construct: newDisableRuleWarnRule},
		{ruleID: ruleIDPGAlterEnableReplicaRuleNotice, construct: newEnableReplicaRuleNoticeRule},
		{ruleID: ruleIDPGAlterEnableAlwaysRuleNotice, construct: newEnableAlwaysRuleNoticeRule},
		{ruleID: ruleIDPGAlterTableReloptionsValid, construct: newPGTableReloptionsRule},
		{ruleID: ruleIDPGAlterSetReloptionsWarn, construct: newSetReloptionsWarnRule},
		{ruleID: ruleIDPGAlterResetReloptionsNotice, construct: newResetReloptionsNoticeRule},
		// PostgreSQL column attribute rules (PG-only).
		{ruleID: ruleIDPGAlterSetColumnStatisticsNotice, construct: newSetColumnStatisticsNoticeRule},
		{ruleID: ruleIDPGAlterSetColumnOptionsNotice, construct: newSetColumnOptionsNoticeRule},
		{ruleID: ruleIDPGAlterResetColumnOptionsNotice, construct: newResetColumnOptionsNoticeRule},
		{ruleID: ruleIDPGAlterSetColumnStorageNotice, construct: newSetColumnStorageNoticeRule},
		{ruleID: ruleIDPGAlterSetColumnCompressionNotice, construct: newSetColumnCompressionNoticeRule},
		{ruleID: ruleIDPGAlterClusterOnNotice, construct: newClusterOnNoticeRule},
		{ruleID: ruleIDPGAlterSetWithoutClusterNotice, construct: newSetWithoutClusterNoticeRule},
		{ruleID: ruleIDPGAlterDetachPartitionFinalizeNotice, construct: newDetachPartitionFinalizeNoticeRule},
		{ruleID: ruleIDPGAlterReplicaIdentityFullWarn, construct: newReplicaIdentityFullWarnRule},
		{ruleID: ruleIDPGAlterReplicaIdentityNothingWarn, construct: newReplicaIdentityNothingWarnRule},
		{ruleID: ruleIDPGAlterReplicaIdentityIndexValid, construct: newPGReplicaIdentityIndexRule},
		{ruleID: ruleIDPGAlterReplicaIdentityUsingIndexNotice, construct: newReplicaIdentityUsingIndexNoticeRule},
		{ruleID: ruleIDPGDropSchemaAdvisory, construct: newDropSchemaAdvisoryRule},
		{ruleID: ruleIDPGDropSchemaCascadeWarn, construct: newDropSchemaCascadeWarnRule},
		{ruleID: ruleIDPGSequenceChangeValid, construct: newPGSequenceChangeRule},
		{ruleID: ruleIDPGCreateSequenceCycleWarn, construct: newCreateSequenceCycleWarnRule},
		{ruleID: ruleIDPGAlterSequenceRestartWarn, construct: newAlterSequenceRestartWarnRule},
		{ruleID: ruleIDPGAlterSequenceCycleWarn, construct: newAlterSequenceCycleWarnRule},
		{ruleID: ruleIDPGDropSequenceAdvisory, construct: newDropSequenceAdvisoryRule},
		{ruleID: ruleIDPGDropSequenceCascadeWarn, construct: newDropSequenceCascadeWarnRule},
		{ruleID: ruleIDPGDropMaterializedViewAdvisory, construct: newDropMaterializedViewAdvisoryRule},
		{ruleID: ruleIDPGDropMaterializedViewCascadeWarn, construct: newDropMaterializedViewCascadeWarnRule},
		{ruleID: ruleIDPGRefreshMaterializedViewConcurrentlyWarn, construct: newRefreshMaterializedViewConcurrentlyWarnRule},
		{ruleID: ruleIDPGRefreshMaterializedViewTargetValid, construct: newPGRefreshMaterializedViewTargetRule},
		{ruleID: ruleIDPGRefreshMaterializedViewNoDataNotice, construct: newRefreshMaterializedViewNoDataNoticeRule},
		// PostgreSQL type lifecycle rules (PG-only).
		{ruleID: ruleIDPGAlterEnumValid, construct: newPGAlterEnumRule},
		{ruleID: ruleIDPGOperatorChangeValid, construct: newPGOperatorChangeRule},
		{ruleID: ruleIDPGTypeChangeValid, construct: newPGTypeChangeRule},
		{ruleID: ruleIDPGCompositeValid, construct: newPGCompositeRule},
		{ruleID: ruleIDPGBaseTypeValid, construct: newPGBaseTypeRule},
		{ruleID: ruleIDPGRangeValid, construct: newPGRangeRule},
		{ruleID: ruleIDPGCreateEnumValid, construct: newPGCreateEnumRule},
		{ruleID: ruleIDPGCreateTypeEnumNotice, construct: newCreateTypeEnumNoticeRule},
		{ruleID: ruleIDPGAlterTypeAddValueAdvisory, construct: newAlterTypeAddValueAdvisoryRule},
		{ruleID: ruleIDPGAlterTypeAddValuePositionNotice, construct: newAlterTypeAddValuePositionNoticeRule},
		{ruleID: ruleIDPGDropTypeAdvisory, construct: newDropTypeAdvisoryRule},
		{ruleID: ruleIDPGDropTypeCascadeWarn, construct: newDropTypeCascadeWarnRule},
		// PostgreSQL composite type lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateTypeCompositeNotice, construct: newCreateTypeCompositeNoticeRule},
		{ruleID: ruleIDPGAlterTypeCompositeRenameNotice, construct: newAlterTypeCompositeRenameNoticeRule},
		{ruleID: ruleIDPGAlterTypeCompositeSetSchemaNotice, construct: newAlterTypeCompositeSetSchemaNoticeRule},
		// PostgreSQL composite type attribute lifecycle rules (PG-only).
		{ruleID: ruleIDPGAlterTypeAddAttributeNotice, construct: newAlterTypeAddAttributeNoticeRule},
		{ruleID: ruleIDPGAlterTypeDropAttributeWarn, construct: newAlterTypeDropAttributeWarnRule},
		{ruleID: ruleIDPGAlterTypeAlterAttributeTypeWarn, construct: newAlterTypeAlterAttributeTypeWarnRule},
		{ruleID: ruleIDPGAlterTypeRenameAttributeNotice, construct: newAlterTypeRenameAttributeNoticeRule},
		// PostgreSQL domain lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateDomainNotice, construct: newCreateDomainNoticeRule},
		{ruleID: ruleIDPGAlterDomainConstraintNotice, construct: newAlterDomainConstraintNoticeRule},
		{ruleID: ruleIDPGAlterDomainDefaultNotice, construct: newAlterDomainDefaultNoticeRule},
		{ruleID: ruleIDPGAlterDomainNotNullNotice, construct: newAlterDomainNotNullNoticeRule},
		{ruleID: ruleIDPGAlterDomainRenameNotice, construct: newAlterDomainRenameNoticeRule},
		{ruleID: ruleIDPGDropDomainAdvisory, construct: newDropDomainAdvisoryRule},
		{ruleID: ruleIDPGDropDomainCascadeWarn, construct: newDropDomainCascadeWarnRule},
		// PostgreSQL table privilege rules (PG-only).
		{ruleID: ruleIDPGGrantDeclarationValid, construct: newPGGrantDeclarationRule},
		{ruleID: ruleIDPGGrantTablePrivilegeNotice, construct: newGrantTablePrivilegeNoticeRule},
		{ruleID: ruleIDPGGrantTablePrivilegeAllWarn, construct: newGrantTablePrivilegeAllWarnRule},
		{ruleID: ruleIDPGRevokeTablePrivilegeNotice, construct: newRevokeTablePrivilegeNoticeRule},
		{ruleID: ruleIDPGRevokeTablePrivilegeCascadeWarn, construct: newRevokeTablePrivilegeCascadeWarnRule},
		// PostgreSQL extension lifecycle rules (PG-only).
		{ruleID: ruleIDPGLanguageDeclarationValid, construct: newPGLanguageDeclarationRule},
		{ruleID: ruleIDPGCreateExtensionNotice, construct: newCreateExtensionNoticeRule},
		{ruleID: ruleIDPGCreateExtensionCascadeWarn, construct: newCreateExtensionCascadeWarnRule},
		{ruleID: ruleIDPGAlterExtensionUpdateNotice, construct: newAlterExtensionUpdateNoticeRule},
		{ruleID: ruleIDPGAlterExtensionSetSchemaNotice, construct: newAlterExtensionSetSchemaNoticeRule},
		{ruleID: ruleIDPGDropExtensionAdvisory, construct: newDropExtensionAdvisoryRule},
		{ruleID: ruleIDPGDropExtensionCascadeWarn, construct: newDropExtensionCascadeWarnRule},
		{ruleID: ruleIDPGAlterExtensionAddMemberNotice, construct: newAlterExtensionAddMemberNoticeRule},
		{ruleID: ruleIDPGAlterExtensionDropMemberWarn, construct: newAlterExtensionDropMemberWarnRule},
		// MySQL/TiDB database lifecycle rules.
		{ruleID: ruleIDDatabaseCreateNotice, construct: newDatabaseCreateNoticeRule},
		{ruleID: ruleIDDatabaseDropWarn, construct: newDatabaseDropWarnRule},
		{ruleID: ruleIDDatabaseCreateExistsForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSchemaExistenceRule(ruleIDDatabaseCreateExistsForbid, spec.DDLOperationCreateSchema, false, "if_not_exists", "create database", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDDatabaseAlterExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSchemaExistenceRule(ruleIDDatabaseAlterExistsRequire, spec.DDLOperationAlterSchema, true, "", "alter database", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDDatabaseDropExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSchemaExistenceRule(ruleIDDatabaseDropExistsRequire, spec.DDLOperationDropSchema, true, "if_exists", "drop database", rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDDatabaseDenylistForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDatabaseDenylistRule(ruleIDDatabaseDenylistForbid, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDDatabaseSystemModifyForbid, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newDatabaseSystemModifyRule(ruleIDDatabaseSystemModifyForbid, rule.LevelBlocker, cfg)
		}},
		{ruleID: ruleIDDatabaseEncryptionApplicability, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newSchemaEncryptionApplicabilityRule(ruleIDDatabaseEncryptionApplicability, rule.LevelBlocker, cfg)
		}},
		// PostgreSQL create schema rule.
		{ruleID: ruleIDPGCreateSchemaTargetValid, construct: newPGCreateSchemaTargetRule},
		{ruleID: ruleIDPGCreateSchemaNotice, construct: newCreateSchemaNoticeRule},
		// PostgreSQL policy lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreatePolicyNotice, construct: newCreatePolicyNoticeRule},
		{ruleID: ruleIDPGAlterPolicyNotice, construct: newAlterPolicyNoticeRule},
		{ruleID: ruleIDPGDropPolicyWarn, construct: newDropPolicyWarnRule},
		{ruleID: ruleIDPGAlterEnableRLSNotice, construct: newEnableRLSNoticeRule},
		{ruleID: ruleIDPGAlterDisableRLSWarn, construct: newDisableRLSWarnRule},
		{ruleID: ruleIDPGAlterForceRLSNotice, construct: newForceRLSNoticeRule},
		{ruleID: ruleIDPGAlterNoForceRLSNotice, construct: newNoForceRLSNoticeRule},
		// PostgreSQL trigger lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateTriggerNotice, construct: newCreateTriggerNoticeRule},
		{ruleID: ruleIDPGCreateConstraintTriggerWarn, construct: newCreateConstraintTriggerWarnRule},
		{ruleID: ruleIDPGDropTriggerAdvisory, construct: newDropTriggerAdvisoryRule},
		// PostgreSQL function/procedure lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateFunctionNotice, construct: newCreateFunctionNoticeRule},
		{ruleID: ruleIDPGCreateFunctionSecurityDefinerWarn, construct: newCreateFunctionSecurityDefinerWarnRule},
		{ruleID: ruleIDPGCreateOrReplaceFunctionAdvisory, construct: newCreateOrReplaceFunctionAdvisoryRule},
		{ruleID: ruleIDPGDropFunctionAdvisory, construct: newDropFunctionAdvisoryRule},
		{ruleID: ruleIDPGCreateProcedureNotice, construct: newCreateProcedureNoticeRule},
		{ruleID: ruleIDPGDropProcedureAdvisory, construct: newDropProcedureAdvisoryRule},
		// PostgreSQL advanced view lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateOrReplaceViewAdvisory, construct: newCreateOrReplaceViewAdvisoryRule},
		{ruleID: ruleIDPGCreateTempViewNotice, construct: newCreateTempViewNoticeRule},
		{ruleID: ruleIDPGCreateViewOptionsValid, construct: newPGCreateViewOptionsRule},
		{ruleID: ruleIDPGCreateViewCheckOptionNotice, construct: newCreateViewCheckOptionNoticeRule},
		{ruleID: ruleIDPGAlterViewRenameNotice, construct: newAlterViewRenameNoticeRule},
		{ruleID: ruleIDPGIndexIncludeValid, construct: newPGIndexIncludeRule},
		{ruleID: ruleIDPGIndexOpclassValid, construct: newPGIndexOpclassRule},
		{ruleID: ruleIDPGIndexDestinationValid, construct: newPGIndexDestinationRule},
		{ruleID: ruleIDPGIndexOptionsValid, construct: newPGIndexOptionsRule},
		{ruleID: ruleIDPGIndexAttachmentValid, construct: newPGIndexAttachmentRule},
		{ruleID: ruleIDPGOperatorFamilyChangeValid, construct: newPGOperatorFamilyChangeRule},
		{ruleID: ruleIDPGOperatorFamilyMemberValid, construct: newPGOperatorFamilyMemberRule},
		{ruleID: ruleIDPGOperatorFamilyTargetValid, construct: newPGOperatorFamilyTargetRule},
		{ruleID: ruleIDPGCreateColumnsValid, construct: newPGCreateColumnsRule},
		{ruleID: ruleIDPGCreateInheritanceValid, construct: newPGCreateInheritanceRule},
		{ruleID: ruleIDPGCreateDefaultPartitionValid, construct: newPGCreateDefaultPartitionRule},
		{ruleID: ruleIDPGCreateForeignKeyValid, construct: newPGCreateForeignKeyRule},
		{ruleID: ruleIDPGCreateExpressionValid, construct: newPGCreateExpressionRule},
		{ruleID: ruleIDPGCreateKeysValid, construct: newPGCreateKeyRule},
		{ruleID: ruleIDPGCreateStorageValid, construct: newPGCreateStorageRule},
		{ruleID: ruleIDPGCreateTypedValid, construct: newPGCreateTypedRule},
		{ruleID: ruleIDPGCreateCommitValid, construct: newPGCreateCommitRule},
		{ruleID: ruleIDPGCreateLikeValid, construct: newPGCreateLikeRule},
		{ruleID: ruleIDPGCreateViewOutputValid, construct: newPGCreateViewOutputRule},
		{ruleID: ruleIDPGViewDefaultValid, construct: newPGViewDefaultRule},
		{ruleID: ruleIDPGAlterViewOptionsValid, construct: newPGAlterViewOptionsRule},
		{ruleID: ruleIDPGMaterializedViewExtensionValid, construct: newPGMaterializedViewExtensionRule},
		{ruleID: ruleIDPGMaterializedViewOptionsValid, construct: newPGMaterializedViewOptionsRule},
		{ruleID: ruleIDPGViewOwnerValid, construct: newPGViewOwnerRule},
		{ruleID: ruleIDPGViewNamespaceValid, construct: newPGViewNamespaceRule},
		{ruleID: ruleIDPGAlterViewSetSchemaNotice, construct: newAlterViewSetSchemaNoticeRule},
		{ruleID: ruleIDPGDropViewTargetValid, construct: newPGDropViewTargetRule},
		{ruleID: ruleIDPGDropViewCascadeWarn, construct: newDropViewCascadeWarnRule},
		// PostgreSQL alter object lifecycle rules (PG-only).
		{ruleID: ruleIDPGAlterSchemaRenameNotice, construct: newAlterSchemaRenameNoticeRule},
		{ruleID: ruleIDPGAlterSchemaOwnerNotice, construct: newAlterSchemaOwnerNoticeRule},
		{ruleID: ruleIDPGAlterIndexRenameNotice, construct: newAlterIndexRenameNoticeRule},
		{ruleID: ruleIDPGAlterIndexSetTablespaceNotice, construct: newAlterIndexSetTablespaceNoticeRule},
		{ruleID: ruleIDPGAlterMaterializedViewRenameNotice, construct: newAlterMaterializedViewRenameNoticeRule},
		{ruleID: ruleIDPGAlterMaterializedViewSetSchemaNotice, construct: newAlterMaterializedViewSetSchemaNoticeRule},

		{ruleID: ruleIDPGCreatePublicationNotice, construct: newCreatePublicationNoticeRule},
		{ruleID: ruleIDPGPublicationChangeValid, construct: newPGPublicationChangeRule},
		{ruleID: ruleIDPGAlterPublicationNotice, construct: newAlterPublicationNoticeRule},
		{ruleID: ruleIDPGDropPublicationWarn, construct: newDropPublicationWarnRule},
		{ruleID: ruleIDPGCreateSubscriptionNotice, construct: newCreateSubscriptionNoticeRule},
		{ruleID: ruleIDPGSubscriptionChangeValid, construct: newPGSubscriptionChangeRule},
		{ruleID: ruleIDPGAlterSubscriptionNotice, construct: newAlterSubscriptionNoticeRule},
		{ruleID: ruleIDPGAlterSubscriptionDisableWarn, construct: newAlterSubscriptionDisableWarnRule},
		{ruleID: ruleIDPGDropSubscriptionWarn, construct: newDropSubscriptionWarnRule},
		// PostgreSQL foreign object lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateForeignTableNotice, construct: newCreateForeignTableNoticeRule},
		{ruleID: ruleIDPGAlterForeignTableNotice, construct: newAlterForeignTableNoticeRule},
		{ruleID: ruleIDPGDropForeignTableWarn, construct: newDropForeignTableWarnRule},
		{ruleID: ruleIDPGCreateForeignServerNotice, construct: newCreateForeignServerNoticeRule},
		{ruleID: ruleIDPGAlterForeignServerNotice, construct: newAlterForeignServerNoticeRule},
		{ruleID: ruleIDPGDropForeignServerWarn, construct: newDropForeignServerWarnRule},
		{ruleID: ruleIDPGCreateUserMappingNotice, construct: newCreateUserMappingNoticeRule},
		{ruleID: ruleIDPGAlterUserMappingNotice, construct: newAlterUserMappingNoticeRule},
		{ruleID: ruleIDPGDropUserMappingWarn, construct: newDropUserMappingWarnRule},
		{ruleID: ruleIDPGCreateForeignDataWrapperNotice, construct: newCreateForeignDataWrapperNoticeRule},
		{ruleID: ruleIDPGForeignTableChangeValid, construct: newPGForeignTableChangeRule},
		{ruleID: ruleIDPGWrapperChangeValid, construct: newPGWrapperChangeRule},
		{ruleID: ruleIDPGAlterForeignDataWrapperNotice, construct: newAlterForeignDataWrapperNoticeRule},
		{ruleID: ruleIDPGDropForeignDataWrapperWarn, construct: newDropForeignDataWrapperWarnRule},
		// PostgreSQL annotation lifecycle rules (PG-only).
		{ruleID: ruleIDPGCommentOnNotice, construct: newCommentOnNoticeRule},
		{ruleID: ruleIDPGCommentOnRemoveNotice, construct: newCommentOnRemoveNoticeRule},
		{ruleID: ruleIDPGSecurityLabelNotice, construct: newSecurityLabelNoticeRule},
		{ruleID: ruleIDPGSecurityLabelRemoveNotice, construct: newSecurityLabelRemoveNoticeRule},
		// PostgreSQL event trigger lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateEventTriggerNotice, construct: newCreateEventTriggerNoticeRule},
		{ruleID: ruleIDPGAlterEventTriggerNotice, construct: newAlterEventTriggerNoticeRule},
		{ruleID: ruleIDPGAlterEventTriggerDisableWarn, construct: newAlterEventTriggerDisableWarnRule},
		{ruleID: ruleIDPGDropEventTriggerWarn, construct: newDropEventTriggerWarnRule},
		// PostgreSQL rewrite rule lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateRuleNotice, construct: newCreateRuleNoticeRule},
		{ruleID: ruleIDPGAlterRuleNotice, construct: newAlterRuleNoticeRule},
		{ruleID: ruleIDPGDropRuleWarn, construct: newDropRuleWarnRule},
		// PostgreSQL collation lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateCollationNotice, construct: newCreateCollationNoticeRule},
		{ruleID: ruleIDPGCollationChangeValid, construct: newPGCollationChangeRule},
		{ruleID: ruleIDPGPolicyChangeValid, construct: newPGPolicyChangeRule},
		{ruleID: ruleIDPGCollationRefreshValid, construct: newPGCollationRefreshRule},
		{ruleID: ruleIDPGAlterCollationNotice, construct: newAlterCollationNoticeRule},
		{ruleID: ruleIDPGDropCollationWarn, construct: newDropCollationWarnRule},
		// PostgreSQL statistics lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateStatisticsNotice, construct: newCreateStatisticsNoticeRule},
		{ruleID: ruleIDPGAlterStatisticsNotice, construct: newAlterStatisticsNoticeRule},
		{ruleID: ruleIDPGDropStatisticsWarn, construct: newDropStatisticsWarnRule},
		// PostgreSQL semantic object lifecycle rules (PG-only).
		{ruleID: ruleIDPGCreateAggregateNotice, construct: newCreateAggregateNoticeRule},
		{ruleID: ruleIDPGAlterAggregateNotice, construct: newAlterAggregateNoticeRule},
		{ruleID: ruleIDPGDropAggregateWarn, construct: newDropAggregateWarnRule},
		{ruleID: ruleIDPGCreateOperatorNotice, construct: newCreateOperatorNoticeRule},
		{ruleID: ruleIDPGAlterOperatorNotice, construct: newAlterOperatorNoticeRule},
		{ruleID: ruleIDPGDropOperatorWarn, construct: newDropOperatorWarnRule},
		{ruleID: ruleIDPGCreateConversionNotice, construct: newCreateConversionNoticeRule},
		{ruleID: ruleIDPGAlterConversionNotice, construct: newAlterConversionNoticeRule},
		{ruleID: ruleIDPGDropConversionWarn, construct: newDropConversionWarnRule},
		{ruleID: ruleIDPGCreateOperatorFamilyNotice, construct: newCreateOperatorFamilyNoticeRule},
		{ruleID: ruleIDPGAlterOperatorFamilyNotice, construct: newAlterOperatorFamilyNoticeRule},
		{ruleID: ruleIDPGDropOperatorFamilyWarn, construct: newDropOperatorFamilyWarnRule},
		{ruleID: ruleIDPGCreateOperatorClassNotice, construct: newCreateOperatorClassNoticeRule},
		{ruleID: ruleIDPGAlterOperatorClassNotice, construct: newAlterOperatorClassNoticeRule},
		{ruleID: ruleIDPGDropOperatorClassWarn, construct: newDropOperatorClassWarnRule},
		{ruleID: ruleIDPGCreateTextSearchConfigurationNotice, construct: newCreateTextSearchConfigurationNoticeRule},
		{ruleID: ruleIDPGTextSearchChangeValid, construct: newPGTextSearchChangeRule},
		{ruleID: ruleIDPGAlterTextSearchConfigurationNotice, construct: newAlterTextSearchConfigurationNoticeRule},
		{ruleID: ruleIDPGDropTextSearchConfigurationWarn, construct: newDropTextSearchConfigurationWarnRule},
		{ruleID: ruleIDPGCreateTextSearchDictionaryNotice, construct: newCreateTextSearchDictionaryNoticeRule},
		{ruleID: ruleIDPGAlterTextSearchDictionaryNotice, construct: newAlterTextSearchDictionaryNoticeRule},
		{ruleID: ruleIDPGDropTextSearchDictionaryWarn, construct: newDropTextSearchDictionaryWarnRule},
		{ruleID: ruleIDPGCreateTextSearchParserNotice, construct: newCreateTextSearchParserNoticeRule},
		{ruleID: ruleIDPGAlterTextSearchParserNotice, construct: newAlterTextSearchParserNoticeRule},
		{ruleID: ruleIDPGDropTextSearchParserWarn, construct: newDropTextSearchParserWarnRule},
		{ruleID: ruleIDPGCreateTextSearchTemplateNotice, construct: newCreateTextSearchTemplateNoticeRule},
		{ruleID: ruleIDPGAlterTextSearchTemplateNotice, construct: newAlterTextSearchTemplateNoticeRule},
		{ruleID: ruleIDPGDropTextSearchTemplateWarn, construct: newDropTextSearchTemplateWarnRule},
		{ruleID: ruleIDPGCreateTransformNotice, construct: newCreateTransformNoticeRule},
		{ruleID: ruleIDPGCreateAccessMethodNotice, construct: newCreateAccessMethodNoticeRule},
		{ruleID: ruleIDPGDropTransformWarn, construct: newDropTransformWarnRule},
		{ruleID: ruleIDPGDropAccessMethodWarn, construct: newDropAccessMethodWarnRule},
		{ruleID: ruleIDPGAlterLargeObjectOwnerNotice, construct: newAlterLargeObjectOwnerNoticeRule},
		// PostgreSQL table relationship rules (PG-only).
		{ruleID: ruleIDPGAlterAddInheritNotice, construct: newAddInheritNoticeRule},
		{ruleID: ruleIDPGAlterDropInheritNotice, construct: newDropInheritNoticeRule},
		{ruleID: ruleIDPGAlterAddOfTypeNotice, construct: newAddOfTypeNoticeRule},
		{ruleID: ruleIDPGAlterDropOfTypeNotice, construct: newDropOfTypeNoticeRule},
		// PostgreSQL constraint deferrability rules (PG-only).
		{ruleID: ruleIDPGAlterConstraintDeferrableNotice, construct: newAlterConstraintDeferrableNoticeRule},
		{ruleID: ruleIDPGAlterConstraintInitiallyDeferredNotice, construct: newAlterConstraintInitiallyDeferredNoticeRule},
		// PostgreSQL alter table final boundary rules (PG-only).
		{ruleID: ruleIDPGAlterSetExpressionNotice, construct: newSetExpressionNoticeRule},
		{ruleID: ruleIDPGAlterAddIdentityNotice, construct: newAddIdentityNoticeRule},
		{ruleID: ruleIDPGAlterAddExclusionConstraintNotice, construct: newAddExclusionConstraintNoticeRule},
		{ruleID: ruleIDPGAlterMoveAllTablespaceNotice, construct: newMoveAllTablespaceNoticeRule},
		{ruleID: ruleIDPGBulkTablespaceTargetsValid, construct: newPGBulkTablespaceRule},
		// MySQL/TiDB lifecycle notice rules.
		{ruleID: ruleIDRenameTableNotice, construct: newRenameTableNoticeRule},
		{ruleID: ruleIDCreateIndexNotice, construct: newCreateIndexNoticeRule},
		{ruleID: ruleIDDropIndexForeignKeyWarn, construct: newDropIndexForeignKeyWarnRule},
		{ruleID: ruleIDDropIndexNotice, construct: newDropIndexNoticeRule},
		{ruleID: ruleIDAlterDatabaseNotice, construct: newAlterDatabaseNoticeRule},
		{ruleID: ruleIDCreateProcedureNotice, construct: newMySQLTiDBCreateProcedureNoticeRule},
		{ruleID: ruleIDAlterProcedureNotice, construct: newMySQLTiDBAlterProcedureNoticeRule},
		{ruleID: ruleIDDropProcedureNotice, construct: newDropProcedureNoticeRule},
		{ruleID: ruleIDCreateFunctionNotice, construct: newMySQLTiDBCreateFunctionNoticeRule},
		{ruleID: ruleIDAlterFunctionNotice, construct: newMySQLTiDBAlterFunctionNoticeRule},
		{ruleID: ruleIDDropFunctionNotice, construct: newMySQLTiDBDropFunctionNoticeRule},
		// T29: trigger lifecycle notices.
		{ruleID: ruleIDCreateTriggerNotice, construct: newMySQLTiDBCreateTriggerNoticeRule},
		{ruleID: ruleIDDropTriggerNotice, construct: newMySQLTiDBDropTriggerNoticeRule},
		{ruleID: ruleIDMySQLStoredObjectValid, construct: newMySQLStoredObjectRule},
		{ruleID: ruleIDCreateTriggerOrderVersionRequire, construct: newTriggerOrderVersionRule},
		{ruleID: ruleIDCreateEventNotice, construct: newMySQLTiDBCreateEventNoticeRule},
		{ruleID: ruleIDAlterEventNotice, construct: newMySQLTiDBAlterEventNoticeRule},
		{ruleID: ruleIDDropEventNotice, construct: newMySQLTiDBDropEventNoticeRule},
		{ruleID: ruleIDEventEnabledExecutionWarn, construct: newEventEnabledExecutionWarnRule},
		{ruleID: ruleIDPGColumnStatisticsTargetValid, construct: newPGColumnStatisticsTargetRule},
		{ruleID: ruleIDPGColumnStatisticsClampWarn, construct: newPGColumnStatisticsClampRule},
		{ruleID: ruleIDPGColumnOptionsValid, construct: newPGColumnOptionsRule},
		{ruleID: ruleIDPGColumnStorageValid, construct: newPGColumnStorageRule},
		{ruleID: ruleIDPGColumnCompressionValid, construct: newPGColumnCompressionRule},
		{ruleID: ruleIDPGColumnGenerationTransitionValid, construct: newPGColumnGenerationTransitionRule},
		{ruleID: ruleIDPGAlterIdentityOptionsValid, construct: newPGAlterIdentityOptionsRule},
		{ruleID: ruleIDPGAlterIdentityRestartWarn, construct: newPGAlterIdentityRestartRule},
		{ruleID: ruleIDPGAlterIdentityCycleWarn, construct: newPGAlterIdentityCycleRule},
		{ruleID: ruleIDPGGenerationDeclarationValid, construct: newPGGenerationDeclarationRule},
		{ruleID: ruleIDPGIdentityCycleWarn, construct: newPGIdentityCycleRule},
		{ruleID: ruleIDMySQLRoutineTargetValid, construct: newMySQLRoutineTargetRule},
		{ruleID: ruleIDRoutineSecurityDefinerWarn, construct: newMySQLRoutineSecurityDefinerRule},
		// T28: routine-body variable shadowing analysis.
		{ruleID: ruleIDRoutineVariableShadowingWarn, construct: newMySQLTiDBRoutineVariableShadowingRule},
		{ruleID: ruleIDCreateUserNotice, construct: newCreateUserNoticeRule},
		{ruleID: ruleIDAlterUserNotice, construct: newAlterUserNoticeRule},
		{ruleID: ruleIDDropUserNotice, construct: newDropUserNoticeRule},
		{ruleID: ruleIDCreateRoleNotice, construct: newCreateRoleNoticeRule},
		{ruleID: ruleIDDropRoleNotice, construct: newDropRoleNoticeRule},
		{ruleID: ruleIDGrantNotice, construct: newGrantNoticeRule},
		{ruleID: ruleIDRevokeNotice, construct: newRevokeNoticeRule},
		{ruleID: ruleIDCreateResourceGroupNotice, construct: newCreateResourceGroupNoticeRule},
		{ruleID: ruleIDAlterResourceGroupNotice, construct: newAlterResourceGroupNoticeRule},
		{ruleID: ruleIDDropResourceGroupNotice, construct: newDropResourceGroupNoticeRule},
		{ruleID: ruleIDTiDBResourceGroupValid, construct: newTiDBResourceGroupValidRule},
		{ruleID: ruleIDTiDBResourceGroupBurstableWarn, construct: newTiDBResourceGroupBurstableWarnRule},
		{ruleID: ruleIDTiDBResourceGroupRunawayWarn, construct: newTiDBResourceGroupRunawayWarnRule},
		{ruleID: ruleIDMySQLResourceGroupValid, construct: newMySQLResourceGroupValidRule},
		{ruleID: ruleIDMySQLResourceGroupForceWarn, construct: newMySQLResourceGroupForceWarnRule},
		{ruleID: ruleIDMySQLResourceGroupAffinityWarn, construct: newMySQLResourceGroupAffinityWarnRule},
		{ruleID: ruleIDMySQLResourceGroupPriorityWarn, construct: newMySQLResourceGroupPriorityWarnRule},
		{ruleID: ruleIDTiDBTableAutoRandomValid, construct: newAutoRandomValidRule},
		{ruleID: ruleIDTiDBTableOptionsValid, construct: newAutoRandomOptionValidRule},
		{ruleID: ruleIDTiDBAlterAutoRandomValid, construct: newAlterAutoRandomValidRule},
		{ruleID: ruleIDTiDBAlterTableOptionsValid, construct: newAlterTableOptionsValidRule},
		{ruleID: ruleIDTiDBTableCacheValid, construct: newTableCacheValidRule},
		{ruleID: ruleIDTiDBTableAttributesValid, construct: newTableAttributesValidRule},
		{ruleID: ruleIDTiDBTableTiFlashValid, construct: newTableTiFlashValidRule},
		{ruleID: ruleIDTiDBTableSplitRegionValid, construct: newTableSplitRegionValidRule},
		{ruleID: ruleIDTiDBTableCompactValid, construct: newTableCompactValidRule},
		{ruleID: ruleIDCreatePlacementPolicyNotice, construct: newCreatePlacementPolicyNoticeRule},
		{ruleID: ruleIDAlterPlacementPolicyNotice, construct: newAlterPlacementPolicyNoticeRule},
		{ruleID: ruleIDDropPlacementPolicyNotice, construct: newDropPlacementPolicyNoticeRule},
		{ruleID: ruleIDCreateSequenceNotice, construct: newCreateSequenceNoticeRule},
		{ruleID: ruleIDAlterSequenceNotice, construct: newAlterSequenceNoticeRule},
		{ruleID: ruleIDDropSequenceNotice, construct: newDropSequenceNoticeRule},
		{ruleID: ruleIDTiDBSequenceValid, construct: newTiDBSequenceValidRule},
		{ruleID: ruleIDTiDBSequenceRestartWarn, construct: newTiDBSequenceRestartWarnRule},
		{ruleID: ruleIDTiDBSequenceCycleWarn, construct: newTiDBSequenceCycleWarnRule},
		{ruleID: ruleIDTiDBSequenceReferencesWarn, construct: newTiDBSequenceReferencesWarnRule},
		// MySQL/TiDB alter action notice rules.
		{ruleID: ruleIDAlterAddColumnNotice, construct: newAlterAddColumnNoticeRule},
		{ruleID: ruleIDAlterAddConstraintNotice, construct: newAlterAddConstraintNoticeRule},
		{ruleID: ruleIDAlterDropColumnNotice, construct: newAlterDropColumnNoticeRule},
		{ruleID: ruleIDAlterModifyColumnNotice, construct: newAlterModifyColumnNoticeRule},
		{ruleID: ruleIDAlterDropIndexNotice, construct: newAlterDropIndexNoticeRule},
		{ruleID: ruleIDAlterDropForeignKeyNotice, construct: newAlterDropForeignKeyNoticeRule},
		{ruleID: ruleIDAlterDropForeignKeyExistsRequire, construct: func(cfg policy.RulePolicy) (rule.StatementRule, error) {
			return newAlterObjectExistenceRule(ruleIDAlterDropForeignKeyExistsRequire,
				[]string{"drop_foreign_key"}, "foreign_key", false, rule.LevelBlocker, cfg,
				alterObjectName, snapshotHasForeignKeyConstraint)
		}},
		{ruleID: ruleIDConstraintCheckNotEnforcedNotice, construct: newCheckNotEnforcedNoticeRule},
		{ruleID: ruleIDConstraintCheckIgnoredNotice, construct: newCheckIgnoredNoticeRule},
		{ruleID: ruleIDAlterCheckExistsRequire, construct: newAlterCheckExistsRule},
		{ruleID: ruleIDAlterDropCheckExistsRequire, construct: newDropCheckExistsRule},
		{ruleID: ruleIDAlterCheckVersionRequire, construct: newAlterCheckVersionRule},
		{ruleID: ruleIDTiDBAlterTablePlacementPolicyNotice, construct: newTiDBAlterTablePlacementPolicyNoticeRule},
		// ClickHouse governance rules.
		{ruleID: ruleIDCHTableEngineRequire, construct: newCHTableEngineRequireRule},
		{ruleID: ruleIDCHTableEngineAllowlist, construct: newCHTableEngineAllowlistRule},
		{ruleID: ruleIDCHTableOrderByRequire, construct: newCHTableOrderByRequireRule},
		{ruleID: ruleIDCHTableOrderByNullableForbid, construct: newCHTableOrderByNullableForbidRule},
		{ruleID: ruleIDCHTableOrderByColumnsMaxCount, construct: newCHTableOrderByColumnsMaxCountRule},
		{ruleID: ruleIDCHTablePrimaryKeyPrefixRequire, construct: newCHTablePrimaryKeyPrefixRequireRule},
		{ruleID: ruleIDCHTablePartitionByNullableForbid, construct: newCHTablePartitionByNullableForbidRule},
		{ruleID: ruleIDCHTablePartitionByHighCardinalityWarn, construct: newCHTablePartitionByHighCardinalityWarnRule},
		{ruleID: ruleIDCHTableReplicatedClusterWarn, construct: newCHTableReplicatedClusterWarnRule},
		{ruleID: ruleIDCHDistributedShardingKeyRequire, construct: newCHDistributedShardingKeyRequireRule},
		{ruleID: ruleIDCHColumnNullableLowCardInvalid, construct: newCHColumnNullableLowCardInvalidRule},
		{ruleID: ruleIDCHColumnNullableWarn, construct: newCHColumnNullableWarnRule},
		{ruleID: ruleIDCHColumnLowCardinalityTypeWarn, construct: newCHColumnLowCardinalityTypeWarnRule},
		{ruleID: ruleIDCHColumnCodecNoneWarn, construct: newCHColumnCodecNoneWarnRule},
		{ruleID: ruleIDCHColumnCodecRecommendNotice, construct: newCHColumnCodecRecommendNoticeRule},
		{ruleID: ruleIDCHColumnFloatWarn, construct: newCHColumnFloatWarnRule},
		{ruleID: ruleIDCHTableCommentRequire, construct: newCHTableCommentRequireRule},
		{ruleID: ruleIDCHColumnCommentRequire, construct: newCHColumnCommentRequireRule},
		{ruleID: ruleIDCHTableNamePatternRequire, construct: newCHTableNamePatternRequireRule},
		{ruleID: ruleIDCHColumnNamePatternRequire, construct: newCHColumnNamePatternRequireRule},
		{ruleID: ruleIDCHMVToTableRequire, construct: newCHMVToTableRequireRule},
		{ruleID: ruleIDCHMVPopulateForbid, construct: newCHMVPopulateForbidRule},
		{ruleID: ruleIDCHMVSelectStarForbid, construct: newCHMVSelectStarForbidRule},
		{ruleID: ruleIDCHAlterMutationDeleteForbid, construct: newCHAlterMutationDeleteForbidRule},
		{ruleID: ruleIDCHAlterMutationUpdateWarn, construct: newCHAlterMutationUpdateWarnRule},
		{ruleID: ruleIDCHAlterMutationWhereRequire, construct: newCHAlterMutationWhereRequireRule},
		{ruleID: ruleIDCHAlterDropColumnWarn, construct: newCHAlterDropColumnWarnRule},
		{ruleID: ruleIDCHAlterModifyColumnWarn, construct: newCHAlterModifyColumnWarnRule},
		{ruleID: ruleIDCHAlterDropPartitionForbid, construct: newCHAlterDropPartitionForbidRule},
		{ruleID: ruleIDCHAlterModifyOrderByWarn, construct: newCHAlterModifyOrderByWarnRule},
		{ruleID: ruleIDCHAlterTTLChangeWarn, construct: newCHAlterTTLChangeWarnRule},
		{ruleID: ruleIDCHTableDropForbid, construct: newCHTableDropForbidRule},
		{ruleID: ruleIDCHTableTruncateForbid, construct: newCHTableTruncateForbidRule},
		{ruleID: ruleIDCHDatabaseDropForbid, construct: newCHDatabaseDropForbidRule},
		{ruleID: ruleIDCHDatabaseEngineOrdinaryForbid, construct: newCHDatabaseEngineOrdinaryForbidRule},
		{ruleID: ruleIDCHOptimizeFinalForbid, construct: newCHOptimizeFinalForbidRule},
		{ruleID: ruleIDCHTableExistsRequire, construct: newCHTableExistsRequireRule},
		{ruleID: ruleIDCHTableCreateExistsForbid, construct: newCHTableCreateExistsForbidRule},
		{ruleID: ruleIDCHAlterColumnExistsRequire, construct: newCHAlterColumnExistsRequireRule},
		{ruleID: ruleIDCHAlterAddColumnExistsForbid, construct: newCHAlterAddColumnExistsForbidRule},
		{ruleID: ruleIDCHClusterExistsRequire, construct: newCHClusterExistsRequireRule},
		{ruleID: ruleIDCHDistributedLocalTableExistsReq, construct: newCHDistributedLocalTableExistsRule},
		{ruleID: ruleIDCHPartsActiveMaxCount, construct: newCHPartsActiveMaxCountRule},
	} {
		ruleCfg, ok := cfg.Rules[factory.ruleID]
		if !ok || !ruleCfg.Enabled {
			continue
		}
		if policy.SuppressesForeignKeyNaming(cfg, factory.ruleID) {
			continue
		}

		statementRule, err := factory.construct(ruleCfg)
		if err != nil {
			return err
		}
		if err := registry.RegisterStatement(statementRule); err != nil {
			return err
		}
	}

	for _, factory := range []struct {
		ruleID    string
		construct func(policy.RulePolicy) (rule.GlobalRule, error)
	}{
		{ruleID: ruleIDAlterMergeMySQLRequire, construct: func(cfg policy.RulePolicy) (rule.GlobalRule, error) {
			return newMergeAlterRule(ruleIDAlterMergeMySQLRequire, spec.DialectMySQL, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDAlterMergeTiDBRequire, construct: func(cfg policy.RulePolicy) (rule.GlobalRule, error) {
			return newMergeAlterRule(ruleIDAlterMergeTiDBRequire, spec.DialectTiDB, rule.LevelWarning, cfg)
		}},
		{ruleID: ruleIDPGAlterNotValidConstraintValidateRequire, construct: newNotValidConstraintValidateRequiredRule},
	} {
		ruleCfg, ok := cfg.Rules[factory.ruleID]
		if !ok || !ruleCfg.Enabled {
			continue
		}
		globalRule, err := factory.construct(ruleCfg)
		if err != nil {
			return err
		}
		if err := registry.RegisterGlobal(globalRule); err != nil {
			return err
		}
	}

	return nil
}
