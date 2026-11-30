package ddl

import (
	"context"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type pgCreateDefaultPartitionRule struct{ level rule.Level }

func newPGCreateDefaultPartitionRule(cfg policy.RulePolicy) (rule.StatementRule, error) {
	return pgCreateDefaultPartitionRule{level: configuredLevel(cfg, rule.LevelBlocker)}, nil
}

func (r pgCreateDefaultPartitionRule) ID() string { return ruleIDPGCreateDefaultPartitionValid }

func (r pgCreateDefaultPartitionRule) AppliesTo(s spec.Statement) bool {
	return spec.PGCreateDefaultPartitionLookup(s) != nil
}

func assessPGCreateDefaultPartition(s spec.Statement) (reason, gap string) {
	if !pgConstraintTargetVersionKnown(s) {
		return "", "instance.version"
	}
	decl, state := s.DDL.PGCreateDefaultPartition, s.Metadata.PGCreateDefaultPartition
	if state == nil || state.Target != decl.Target || state.Parent != decl.Parent {
		return "", "create_table.partition_catalog"
	}
	if !state.SchemaExists {
		return "", "create_table.partition_destination"
	}
	if state.TargetExists {
		if decl.IfNotExists {
			return "", ""
		}
		return "", "create_table.partition_destination"
	}
	if state.ParentKind == "" {
		return "default_partition_parent_absent", ""
	}
	if state.ParentPersistence != "p" {
		return "", "create_table.partition_parent"
	}
	switch state.ParentKind {
	case "r":
		return "default_partition_parent_not_partitioned", ""
	case "p":
	default:
		return "", "create_table.partition_parent"
	}
	switch state.Strategy {
	case "h":
		return "default_partition_hash_parent", ""
	case "r", "l":
	default:
		return "", "create_table.partition_strategy"
	}
	switch state.DefaultSlot {
	case "occupied":
		return "default_partition_occupied", ""
	case "free":
		return "", "create_table.partition_inherited_definition"
	default:
		return "", "create_table.partition_default_slot"
	}
}

func (r pgCreateDefaultPartitionRule) Evaluate(ctx context.Context, s spec.Statement) ([]rule.Finding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !r.AppliesTo(s) {
		return nil, nil
	}
	reason, _ := assessPGCreateDefaultPartition(s)
	var message string
	switch reason {
	case "default_partition_parent_absent":
		message = "The PostgreSQL default partition parent does not exist"
	case "default_partition_parent_not_partitioned":
		message = "The PostgreSQL default partition parent is not partitioned"
	case "default_partition_hash_parent":
		message = "A PostgreSQL hash-partitioned table cannot have a default partition"
	case "default_partition_occupied":
		message = "The PostgreSQL parent already has a default partition"
	default:
		return nil, nil
	}
	target := s.DDL.PGCreateDefaultPartition.Target.Table
	return []rule.Finding{{Level: r.level, Message: message, Metadata: map[string]any{
		"schema": target.Schema, "table": target.Name, "reason_code": reason,
	}}}, nil
}

func (r pgCreateDefaultPartitionRule) EvidenceGaps(s spec.Statement) []rule.EvidenceGap {
	if r.AppliesTo(s) {
		if _, fact := assessPGCreateDefaultPartition(s); fact != "" {
			return []rule.EvidenceGap{{ReasonCode: "unproven_pg_default_partition", RequiredFacts: []string{fact}}}
		}
	}
	return nil
}
