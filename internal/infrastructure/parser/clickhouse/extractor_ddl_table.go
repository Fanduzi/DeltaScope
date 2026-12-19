package clickhouseparser

import (
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func extractCreateTable(stmt *spec.Statement, n *chparser.CreateTable) {
	ch := &spec.ClickHouseDDL{
		OnCluster:    extractClusterName(n.OnCluster),
		HasTemporary: n.HasTemporary,
		OrReplace:    n.OrReplace,
		IfNotExists:  n.IfNotExists,
		HasAsSelect:  n.SubQuery != nil,
		HasTableFunc: n.TableFunction != nil,
	}
	if n.Comment != nil {
		ch.TableComment = n.Comment.Literal
	}

	tbl := extractTableIdentifier(n.Name)
	if tbl != nil && ch.TableComment != "" {
		tbl.Comment = ch.TableComment
	}

	var specCols []spec.Column
	if n.TableSchema != nil {
		if n.TableSchema.AliasTable != nil {
			ch.HasAsTable = true
		}
		if n.TableSchema.TableFunction != nil {
			ch.HasTableFunc = true
		}
		for _, item := range n.TableSchema.Columns {
			colDef, ok := item.(*chparser.ColumnDef)
			if !ok {
				continue
			}
			chCol := extractClickHouseColumn(colDef)
			ch.Columns = append(ch.Columns, chCol)
			specCols = append(specCols, spec.Column{
				Name:       chCol.Name,
				Type:       chCol.RawType,
				Comment:    chCol.Comment,
				NotNull:    !chCol.IsNullable,
				HasDefault: chCol.HasDefault,
			})
		}
	}

	if n.Engine != nil {
		extractEngine(ch, n.Engine)
	}

	// External table functions or credential-bearing external table engines
	// (MySQL, PostgreSQL, S3, URL, MongoDB, ODBC, JDBC, HDFS) can embed secrets.
	if ch.EngineFamily == "external" || ch.HasTableFunc ||
		(n.SubQuery != nil && len(inspectSelectQuery(n.SubQuery.Select).ExternalTableFunctions) > 0) {
		ch.Sensitive = true
		ch.RedactedAction = "CREATE TABLE <redacted>"
		ch.EngineArgs = nil
	}

	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreateTable,
		Table:      tbl,
		Columns:    specCols,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractEngine(ch *spec.ClickHouseDDL, eng *chparser.EngineExpr) {
	if eng == nil {
		return
	}
	ch.EngineName = strings.TrimSpace(eng.Name)
	ch.EngineFamily = classifyClickHouseEngineFamily(ch.EngineName)

	if eng.Params != nil {
		ch.EngineArgs = extractParamExprListArgs(eng.Params)
	}

	if ch.EngineFamily == "distributed" {
		ch.Distributed = parseDistributedEngineArgs(ch.EngineArgs)
	}

	if eng.OrderBy != nil {
		ch.HasOrderBy = true
		ch.OrderByExprs, ch.OrderByColumns, ch.OrderByIsTupleEmpty = extractOrderByClause(eng.OrderBy)
	}
	if eng.PrimaryKey != nil && eng.PrimaryKey.Expr != nil {
		ch.HasPrimaryKey = true
		ch.PrimaryKeyExprs, ch.PrimaryKeyColumns = extractKeyExprs(eng.PrimaryKey.Expr)
	}
	if eng.PartitionBy != nil && eng.PartitionBy.Expr != nil {
		ch.HasPartitionBy = true
		ch.PartitionByExpr = strings.TrimSpace(chparser.Format(eng.PartitionBy.Expr))
		ch.PartitionByColumns = collectIdentifiersFromExpr(eng.PartitionBy.Expr)
		ch.PartitionByHasFunc = exprHasFunctionCall(eng.PartitionBy.Expr)
	}
	if eng.SampleBy != nil && eng.SampleBy.Expr != nil {
		ch.HasSampleBy = true
		ch.SampleByExpr = strings.TrimSpace(chparser.Format(eng.SampleBy.Expr))
	}
	if eng.TTL != nil {
		ch.HasTTL = true
		ch.TTLExpr = strings.TrimSpace(chparser.Format(eng.TTL))
	}
	if eng.Settings != nil {
		for _, item := range eng.Settings.Items {
			if item == nil || item.Name == nil {
				continue
			}
			ch.Settings = append(ch.Settings, spec.ClickHouseSetting{
				Name:  unquoteIdent(item.Name.Name),
				Value: strings.TrimSpace(chparser.Format(item.Expr)),
			})
		}
	}
}

func classifyClickHouseEngineFamily(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(lower, "replicated") && strings.HasSuffix(lower, "mergetree"):
		return "replicated_mergetree"
	case strings.HasPrefix(lower, "shared") && strings.HasSuffix(lower, "mergetree"):
		return "shared_mergetree"
	case lower == "mergetree":
		return "mergetree"
	case lower == "replacingmergetree":
		return "replacing_mergetree"
	case lower == "summingmergetree":
		return "summing_mergetree"
	case lower == "aggregatingmergetree":
		return "aggregating_mergetree"
	case lower == "collapsingmergetree":
		return "collapsing_mergetree"
	case lower == "versionedcollapsingmergetree":
		return "versioned_collapsing_mergetree"
	case lower == "graphitemergetree":
		return "graphite_mergetree"
	case lower == "coalescingmergetree":
		return "coalescing_mergetree"
	case strings.HasSuffix(lower, "mergetree"):
		return "mergetree"
	case lower == "distributed":
		return "distributed"
	case lower == "memory":
		return "memory"
	case lower == "tinylog":
		return "tinylog"
	case lower == "stripelog":
		return "stripelog"
	case lower == "log":
		return "log"
	case lower == "buffer":
		return "buffer"
	case lower == "null":
		return "null"
	case lower == "merge":
		return "merge"
	case lower == "set", lower == "join", lower == "dictionary", lower == "keepermap", lower == "embeddedrocksdb", lower == "file", lower == "generate_random":
		return "special"
	case lower == "mysql", lower == "postgresql", lower == "s3", lower == "s3queue",
		lower == "redis", lower == "url", lower == "mongodb", lower == "odbc", lower == "jdbc",
		lower == "hdfs", lower == "kafka", lower == "rabbitmq", lower == "nats",
		lower == "azureblobstorage", lower == "iceberg", lower == "deltalake", lower == "hudi":
		return "external"
	default:
		return "other"
	}
}

func extractParamExprListArgs(params *chparser.ParamExprList) []string {
	if params == nil {
		return nil
	}
	var items []chparser.Expr
	if params.Items != nil {
		items = params.Items.Items
	} else if params.ColumnArgList != nil {
		items = params.ColumnArgList.Items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, strings.TrimSpace(chparser.Format(item)))
	}
	return out
}

func parseDistributedEngineArgs(args []string) *spec.ClickHouseDistributed {
	if len(args) < 3 {
		return &spec.ClickHouseDistributed{}
	}
	d := &spec.ClickHouseDistributed{
		Cluster:        trimSQLStringOrIdent(args[0]),
		RemoteDatabase: trimSQLStringOrIdent(args[1]),
		RemoteTable:    trimSQLStringOrIdent(args[2]),
	}
	if len(args) >= 4 && strings.TrimSpace(args[3]) != "" {
		d.HasShardingKey = true
		d.ShardingKey = strings.TrimSpace(args[3])
	}
	return d
}

func trimSQLStringOrIdent(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') ||
			(s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '`' && s[len(s)-1] == '`') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func extractOrderByClause(clause *chparser.OrderByClause) (exprs []string, cols []string, isTupleEmpty bool) {
	if clause == nil {
		return nil, nil, false
	}
	for _, item := range clause.Items {
		target := item
		if ord, ok := item.(*chparser.OrderExpr); ok && ord.Expr != nil {
			target = ord.Expr
		}
		if isEmptyTupleExpr(target) {
			isTupleEmpty = true
			continue
		}
		e, c := extractKeyExprs(target)
		exprs = append(exprs, e...)
		cols = append(cols, c...)
	}
	return exprs, cols, isTupleEmpty && len(exprs) == 0
}

func isEmptyTupleExpr(expr chparser.Expr) bool {
	if expr == nil {
		return false
	}
	formatted := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(chparser.Format(expr)), " ", ""))
	return formatted == "tuple()" || formatted == "()"
}

func extractKeyExprs(expr chparser.Expr) (exprs []string, cols []string) {
	if expr == nil {
		return nil, nil
	}
	switch v := expr.(type) {
	case *chparser.ColumnExprList:
		for _, item := range v.Items {
			e, c := extractKeyExprs(item)
			exprs = append(exprs, e...)
			cols = append(cols, c...)
		}
		return exprs, cols
	case *chparser.ColumnArgList:
		for _, item := range v.Items {
			e, c := extractKeyExprs(item)
			exprs = append(exprs, e...)
			cols = append(cols, c...)
		}
		return exprs, cols
	case *chparser.ParamExprList:
		if v.Items != nil {
			return extractKeyExprs(v.Items)
		}
		if v.ColumnArgList != nil {
			return extractKeyExprs(v.ColumnArgList)
		}
		return nil, nil
	case *chparser.FunctionExpr:
		if v.Name != nil && strings.EqualFold(v.Name.Name, "tuple") && v.Params != nil {
			var tupleItems []chparser.Expr
			if v.Params.Items != nil {
				tupleItems = v.Params.Items.Items
			} else if v.Params.ColumnArgList != nil {
				tupleItems = v.Params.ColumnArgList.Items
			}
			for _, item := range tupleItems {
				e, c := extractKeyExprs(item)
				exprs = append(exprs, e...)
				cols = append(cols, c...)
			}
			return exprs, cols
		}
	case *chparser.ColumnExpr:
		if v.Expr != nil {
			return extractKeyExprs(v.Expr)
		}
	}
	formatted := strings.TrimSpace(chparser.Format(expr))
	if formatted != "" {
		exprs = append(exprs, formatted)
	}
	cols = append(cols, collectIdentifiersFromExpr(expr)...)
	return exprs, cols
}

func collectIdentifiersFromExpr(expr chparser.Expr) []string {
	if expr == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	chparser.Walk(expr, func(node chparser.Expr) bool {
		switch n := node.(type) {
		case *chparser.FunctionExpr:
			// Skip function name itself, walk arguments only.
			if n.Params != nil {
				chparser.Walk(n.Params, func(inner chparser.Expr) bool {
					switch in := inner.(type) {
					case *chparser.FunctionExpr:
						return true
					case *chparser.Ident:
						name := unquoteIdent(in.Name)
						if name != "" && name != "*" {
							if _, ok := seen[name]; !ok {
								seen[name] = struct{}{}
								out = append(out, name)
							}
						}
					case *chparser.NestedIdentifier:
						name := nestedIdentName(in)
						if name != "" {
							if _, ok := seen[name]; !ok {
								seen[name] = struct{}{}
								out = append(out, name)
							}
						}
						return false
					}
					return true
				})
			}
			return false
		case *chparser.NestedIdentifier:
			name := nestedIdentName(n)
			if name != "" {
				if _, ok := seen[name]; !ok {
					seen[name] = struct{}{}
					out = append(out, name)
				}
			}
			return false
		case *chparser.Ident:
			name := unquoteIdent(n.Name)
			if name != "" && name != "*" {
				if _, ok := seen[name]; !ok {
					seen[name] = struct{}{}
					out = append(out, name)
				}
			}
		}
		return true
	})
	return out
}

func exprHasFunctionCall(expr chparser.Expr) bool {
	if expr == nil {
		return false
	}
	found := false
	chparser.Walk(expr, func(node chparser.Expr) bool {
		if fn, ok := node.(*chparser.FunctionExpr); ok && fn.Name != nil {
			if !strings.EqualFold(fn.Name.Name, "tuple") {
				found = true
				return false
			}
		}
		return true
	})
	return found
}

func extractClickHouseColumn(col *chparser.ColumnDef) spec.ClickHouseColumn {
	out := spec.ClickHouseColumn{
		Name: nestedIdentName(col.Name),
	}
	if col.Type != nil {
		out.RawType = strings.TrimSpace(chparser.Format(col.Type))
		inspectClickHouseType(col.Type, &out, false)
	}
	if col.Nullable != nil {
		out.IsNullable = true
	}
	if col.DefaultExpr != nil {
		out.HasDefault = true
		out.DefaultKind = "DEFAULT"
	} else if col.MaterializedExpr != nil {
		out.HasDefault = true
		out.DefaultKind = "MATERIALIZED"
	} else if col.AliasExpr != nil {
		out.HasDefault = true
		out.DefaultKind = "ALIAS"
	}
	if col.Codec != nil {
		out.HasCodec = true
		out.CodecExpr = strings.TrimSpace(chparser.Format(col.Codec))
		out.CodecIsNone = codecIsNone(col.Codec, out.CodecExpr)
	} else if col.CompressionCodec != nil {
		out.HasCodec = true
		out.CodecExpr = strings.TrimSpace(col.CompressionCodec.Name)
		out.CodecIsNone = strings.EqualFold(out.CodecExpr, "NONE")
	}
	if col.TTL != nil {
		out.HasTTL = true
	}
	if col.Comment != nil {
		out.Comment = col.Comment.Literal
	}
	return out
}

func inspectClickHouseType(t chparser.ColumnType, out *spec.ClickHouseColumn, insideNullable bool) {
	if t == nil {
		return
	}
	switch v := t.(type) {
	case *chparser.ComplexType:
		if v.Name == nil {
			return
		}
		wrapper := strings.ToLower(unquoteIdent(v.Name.Name))
		switch wrapper {
		case "nullable":
			out.IsNullable = true
			if len(v.Params) > 0 {
				inspectClickHouseType(v.Params[0], out, true)
			}
		case "lowcardinality":
			out.IsLowCardinality = true
			if insideNullable {
				out.InvalidNullableLowCardOrder = true
			}
			if len(v.Params) > 0 {
				inspectClickHouseType(v.Params[0], out, insideNullable)
				if out.LowCardinalityInnerBaseType == "" {
					out.LowCardinalityInnerBaseType = out.BaseType
				}
			}
		default:
			if out.BaseType == "" {
				out.BaseType = unquoteIdent(v.Name.Name)
			}
		}
	case *chparser.ScalarType:
		if v.Name != nil && out.BaseType == "" {
			out.BaseType = unquoteIdent(v.Name.Name)
		}
	case *chparser.TypeWithParams:
		if v.Name != nil && out.BaseType == "" {
			out.BaseType = unquoteIdent(v.Name.Name)
		}
	case *chparser.TypeWithNamedParams:
		if v.Name != nil && out.BaseType == "" {
			out.BaseType = unquoteIdent(v.Name.Name)
		}
	case *chparser.EnumType:
		if v.Name != nil && out.BaseType == "" {
			out.BaseType = unquoteIdent(v.Name.Name)
		}
	case *chparser.NestedType:
		if v.Name != nil && out.BaseType == "" {
			out.BaseType = unquoteIdent(v.Name.Name)
		}
	case *chparser.JSONType:
		if out.BaseType == "" {
			out.BaseType = "JSON"
		}
	default:
		if out.BaseType == "" {
			raw := strings.TrimSpace(chparser.Format(t))
			if idx := strings.IndexByte(raw, '('); idx > 0 {
				raw = raw[:idx]
			}
			out.BaseType = raw
		}
	}
}

func codecIsNone(codec *chparser.CompressionCodec, expr string) bool {
	if codec != nil {
		if codec.Name != nil && strings.EqualFold(codec.Name.Name, "NONE") && codec.Type == nil {
			return true
		}
		if codec.Type != nil && strings.EqualFold(codec.Type.Name, "NONE") && codec.Name == nil {
			return true
		}
	}
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(expr), " ", ""))
	return norm == "CODEC(NONE)" || norm == "NONE"
}
