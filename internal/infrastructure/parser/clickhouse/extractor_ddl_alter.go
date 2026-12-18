package clickhouseparser

import (
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func extractAlterTable(stmt *spec.Statement, n *chparser.AlterTable) {
	tbl := extractTableIdentifier(n.TableIdentifier)
	ch := &spec.ClickHouseDDL{
		OnCluster: extractClusterName(n.OnCluster),
	}

	if n.Settings != nil {
		for _, item := range n.Settings.Items {
			if item == nil || item.Name == nil {
				continue
			}
			ch.Settings = append(ch.Settings, spec.ClickHouseSetting{
				Name:  unquoteIdent(item.Name.Name),
				Value: strings.TrimSpace(chparser.Format(item.Expr)),
			})
		}
	}

	for _, clause := range n.AlterExprs {
		action := extractAlterClause(clause)
		ch.AlterActions = append(ch.AlterActions, action)
	}

	ddl := &spec.DDL{
		Operation:  spec.DDLOperationAlterTable,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractAlterClause(clause chparser.AlterTableClause) spec.ClickHouseAlterAction {
	switch c := clause.(type) {
	case *chparser.AlterTableAddColumn:
		act := spec.ClickHouseAlterAction{
			Kind:        spec.CHAlterAddColumn,
			IfNotExists: c.IfNotExists,
			AfterColumn: nestedIdentName(c.After),
		}
		if c.Column != nil {
			col := extractClickHouseColumn(c.Column)
			act.ColumnName = col.Name
			act.Column = &col
		}
		return act
	case *chparser.AlterTableDropColumn:
		return spec.ClickHouseAlterAction{
			Kind:       spec.CHAlterDropColumn,
			ColumnName: nestedIdentName(c.ColumnName),
			IfExists:   c.IfExists,
		}
	case *chparser.AlterTableModifyColumn:
		act := spec.ClickHouseAlterAction{
			Kind:     spec.CHAlterModifyColumn,
			IfExists: c.IfExists,
		}
		if c.Column != nil {
			col := extractClickHouseColumn(c.Column)
			act.ColumnName = col.Name
			act.Column = &col
		}
		if c.RemovePropertyType != nil && c.RemovePropertyType.PropertyType != nil {
			act.RemoveProperty = strings.TrimSpace(chparser.Format(c.RemovePropertyType.PropertyType))
		}
		return act
	case *chparser.AlterTableRenameColumn:
		return spec.ClickHouseAlterAction{
			Kind:          spec.CHAlterRenameColumn,
			IfExists:      c.IfExists,
			ColumnName:    nestedIdentName(c.OldColumnName),
			NewColumnName: nestedIdentName(c.NewColumnName),
		}
	case *chparser.AlterTableClearColumn:
		return spec.ClickHouseAlterAction{
			Kind:        spec.CHAlterClearColumn,
			IfExists:    c.IfExists,
			ColumnName:  nestedIdentName(c.ColumnName),
			InPartition: c.PartitionExpr != nil,
		}
	case *chparser.AlterTableAddIndex:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterAddIndex}
	case *chparser.AlterTableDropIndex:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterDropIndex}
	case *chparser.AlterTableMaterializeIndex:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterMaterializeIndex}
	case *chparser.AlterTableClearIndex:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterClearIndex}
	case *chparser.AlterTableAddProjection:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterAddProjection}
	case *chparser.AlterTableDropProjection:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterDropProjection}
	case *chparser.AlterTableMaterializeProjection:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterMaterializeProjection}
	case *chparser.AlterTableClearProjection:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterClearProjection}
	case *chparser.AlterTableAttachPartition:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterAttachPartition}
	case *chparser.AlterTableDetachPartition:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterDetachPartition}
	case *chparser.AlterTableDropPartition:
		return spec.ClickHouseAlterAction{
			Kind:        spec.CHAlterDropPartition,
			HasDetached: c.HasDetached,
		}
	case *chparser.AlterTableReplacePartition:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterReplacePartition}
	case *chparser.AlterTableFreezePartition:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterFreezePartition}
	case *chparser.AlterTableModifyOrderBy:
		act := spec.ClickHouseAlterAction{Kind: spec.CHAlterModifyOrderBy}
		if c.OrderBy != nil {
			act.OrderByExpr = strings.TrimSpace(chparser.Format(c.OrderBy))
		}
		return act
	case *chparser.AlterTableModifyTTL:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterModifyTTL}
	case *chparser.AlterTableRemoveTTL:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterRemoveTTL}
	case *chparser.AlterTableModifySetting:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterModifySetting}
	case *chparser.AlterTableResetSetting:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterResetSetting}
	case *chparser.AlterTableModifyQuery:
		return spec.ClickHouseAlterAction{Kind: spec.CHAlterModifyQuery}
	case *chparser.AlterTableDelete:
		return spec.ClickHouseAlterAction{
			Kind:            spec.CHAlterDeleteMutation,
			HasWhere:        c.WhereClause != nil,
			WhereAlwaysTrue: isTautologicalWhereExpr(c.WhereClause),
		}
	case *chparser.AlterTableUpdate:
		return spec.ClickHouseAlterAction{
			Kind:            spec.CHAlterUpdateMutation,
			HasWhere:        c.WhereClause != nil,
			WhereAlwaysTrue: isTautologicalWhereExpr(c.WhereClause),
			InPartition:     c.InPartition != nil,
		}
	default:
		return spec.ClickHouseAlterAction{}
	}
}
