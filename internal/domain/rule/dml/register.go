// Package dml defines Tier-1 DML rules.
package dml

import (
	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
)

// Register installs the first Tier-1 DML rule batch into the shared registry.
func Register(registry *rule.Registry, cfg policy.Policy) error {
	for _, factory := range []struct {
		ruleID    string
		construct func(policy.RulePolicy) (rule.StatementRule, error)
	}{
		{ruleID: ruleIDTableDenylistForbid, construct: newTableDenylistRule},
		{ruleID: ruleIDTableExistsRequire, construct: newTableExistenceRule},
		{ruleID: ruleIDWhereRequire, construct: newWhereRequiredRule},
		{ruleID: ruleIDImpactEstimate, construct: newImpactEstimateRule},
		{ruleID: ruleIDImpactRowsMaxCount, construct: newImpactRowsMaxCountRule},
		{ruleID: ruleIDImpactRatioMaxPercent, construct: newImpactRatioMaxPercentRule},
		{ruleID: ruleIDLimitForbid, construct: newLimitForbiddenRule},
		{ruleID: ruleIDOrderByForbid, construct: newOrderByForbiddenRule},
		{ruleID: ruleIDSubqueryForbid, construct: newSubqueryForbiddenRule},
		{ruleID: ruleIDJoinOnRequire, construct: newJoinOnRequiredRule},
		{ruleID: ruleIDInsertRowsMaxCount, construct: newInsertRowsMaxCountRule},
		{ruleID: ruleIDReplaceForbid, construct: newReplaceForbiddenRule},
		{ruleID: ruleIDInsertSelectForbid, construct: newInsertSelectForbiddenRule},
		{ruleID: ruleIDOnDuplicateForbid, construct: newOnDuplicateForbiddenRule},
		{ruleID: ruleIDCHDeleteWhereRequire, construct: newCHDeleteWhereRequireRule},
		{ruleID: ruleIDCHInsertColumnsRequire, construct: newCHInsertColumnsRequireRule},
		{ruleID: ruleIDCHSelectStarWarn, construct: newCHSelectStarWarnRule},
		{ruleID: ruleIDCHSelectFinalWarn, construct: newCHSelectFinalWarnRule},
		{ruleID: ruleIDCHSelectExternalTableFunctionWarn, construct: newCHSelectExternalTableFunctionWarnRule},
	} {
		ruleCfg, ok := cfg.Rules[factory.ruleID]
		if !ok || !ruleCfg.Enabled {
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

	return nil
}
