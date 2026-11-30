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

func assessPGIndexOpclass(s spec.Statement) (reason, fact string) {
	if !pgConstraintTargetVersionKnown(s) {
		return "", "instance.version"
	}
	target := s.DDL.PGIndexOpclass
	if !target.Qualified() {
		return "", "index.opclass_identity"
	}
	if target.HasUnprovenClauses {
		return "", "index.opclass_shape"
	}
	state := s.Metadata.PGIndexOpclass
	if state == nil || state.Target != *target {
		return "", "index.opclass_catalog"
	}
	if !state.Exists {
		return "index_opclass_absent", ""
	}
	switch state.InputCompatibility {
	case "compatible":
	case "incompatible":
		return "index_opclass_input_type_mismatch", ""
	default:
		return "", "index.opclass_input_type"
	}
	if !target.HasParameters {
		return "", ""
	}
	if state.DestinationStatus == "occupied" && target.IfNotExists {
		return "", ""
	}
	if state.DestinationStatus != "vacant" {
		return "", "index.opclass_parameter_destination"
	}
	if state.ParameterSupport == "absent" {
		return "index_opclass_parameters_unsupported", ""
	}
	return "", "index.opclass_parameters"
}

func (r pgIndexOpclassRule) Evaluate(ctx context.Context, s spec.Statement) ([]rule.Finding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.AppliesTo(s) {
		return nil, nil
	}
	reason, _ := assessPGIndexOpclass(s)
	var message string
	switch reason {
	case "index_opclass_absent":
		message = "The PostgreSQL index operator class does not exist for the selected access method"
	case "index_opclass_input_type_mismatch":
		message = "The PostgreSQL index operator class does not accept the index column type"
	case "index_opclass_parameters_unsupported":
		message = "The PostgreSQL index operator class does not accept key parameters"
	default:
		return nil, nil
	}
	target := s.DDL.PGIndexOpclass.Table.Table
	return []rule.Finding{{Level: r.level, Message: message, Metadata: map[string]any{
		"schema": target.Schema, "table": target.Name, "reason_code": reason,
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
