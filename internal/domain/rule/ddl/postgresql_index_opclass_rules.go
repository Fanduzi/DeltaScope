package ddl

import (
	"context"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgIndexOpclassRule struct{ level rule.Level }

func newPGIndexOpclassRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return pgIndexOpclassRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r pgIndexOpclassRule) ID() string { return ruleIDPGIndexOpclassValid }

func (r pgIndexOpclassRule) AppliesTo(s spec.Statement) bool {
	return s.Dialect == spec.DialectPostgreSQL && s.Kind == spec.KindDDL && s.Unsupported == nil && s.DDL != nil &&
		s.DDL.Operation == spec.DDLOperationCreateIndex && s.DDL.PGIndexOpclass != nil
}

func assessPGIndexOpclass(s spec.Statement) (absent bool, fact string) {
	if !pgConstraintTargetVersionKnown(s) {
		return false, "instance.version"
	}
	target := s.DDL.PGIndexOpclass
	if !target.Qualified() {
		return false, "index.opclass_identity"
	}
	state := s.Metadata.PGIndexOpclass
	if state == nil || state.Target != *target {
		return false, "index.opclass_catalog"
	}
	return !state.Exists, ""
}

func (r pgIndexOpclassRule) Evaluate(ctx context.Context, s spec.Statement) ([]rule.Finding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.AppliesTo(s) {
		return nil, nil
	}
	absent, _ := assessPGIndexOpclass(s)
	if !absent {
		return nil, nil
	}
	target := s.DDL.PGIndexOpclass.Table.Table
	return []rule.Finding{{Level: r.level, Message: "The PostgreSQL index operator class does not exist for the selected access method", Metadata: map[string]any{
		"schema": target.Schema, "table": target.Name, "reason_code": "index_opclass_absent",
	}}}, nil
}

func (r pgIndexOpclassRule) EvidenceGaps(s spec.Statement) []rule.EvidenceGap {
	if r.AppliesTo(s) {
		if _, fact := assessPGIndexOpclass(s); fact != "" {
			return []rule.EvidenceGap{{ReasonCode: "unproven_pg_index_opclass", RequiredFacts: []string{fact}}}
		}
	}
	return nil
}
