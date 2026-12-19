package clickhouseparser

import (
	"strings"

	chparser "github.com/AfterShip/clickhouse-sql-parser/parser"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func extractCreateMaterializedView(stmt *spec.Statement, n *chparser.CreateMaterializedView) {
	tbl := extractTableIdentifier(n.Name)
	mv := &spec.ClickHouseMaterializedView{
		HasEngine:  n.Engine != nil,
		Populate:   n.Populate,
		HasRefresh: n.Refresh != nil,
	}
	if n.Destination != nil && n.Destination.TableIdentifier != nil {
		mv.HasToTable = true
		dest := extractTableIdentifier(n.Destination.TableIdentifier)
		if dest != nil {
			mv.ToDatabase = dest.Schema
			mv.ToTable = dest.Name
		}
	}
	ch := &spec.ClickHouseDDL{
		OnCluster:        extractClusterName(n.OnCluster),
		OrReplace:        n.OrReplace,
		IfNotExists:      n.IfNotExists,
		MaterializedView: mv,
	}
	if n.SubQuery != nil && n.SubQuery.Select != nil {
		mv.HasSelectQuery = true
		sel := inspectSelectQuery(n.SubQuery.Select)
		mv.SelectHasStar = sel.HasSelectStar
		mv.SelectHasFinal = sel.HasFinal
		mv.SelectHasJoin = sel.HasJoin
		mv.SelectHasGlobal = sel.HasGlobalJoin
		if len(sel.ExternalTableFunctions) > 0 {
			ch.Sensitive = true
			ch.RedactedAction = "CREATE MATERIALIZED VIEW <redacted>"
		}
	}
	if n.Comment != nil {
		ch.TableComment = n.Comment.Literal
	}
	if n.Engine != nil {
		extractEngine(ch, n.Engine)
	}

	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreateMaterializedView,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractCreateView(stmt *spec.Statement, n *chparser.CreateView) {
	tbl := extractTableIdentifier(n.Name)
	vw := &spec.ClickHouseView{
		OrReplace: n.OrReplace,
	}
	ch := &spec.ClickHouseDDL{
		OnCluster:   extractClusterName(n.OnCluster),
		OrReplace:   n.OrReplace,
		IfNotExists: n.IfNotExists,
		View:        vw,
	}
	if n.SubQuery != nil && n.SubQuery.Select != nil {
		sel := inspectSelectQuery(n.SubQuery.Select)
		vw.SelectHasStar = sel.HasSelectStar
		vw.SelectHasFinal = sel.HasFinal
		if len(sel.ExternalTableFunctions) > 0 {
			ch.Sensitive = true
			ch.RedactedAction = "CREATE VIEW <redacted>"
		}
	}
	if n.Comment != nil {
		ch.TableComment = n.Comment.Literal
	}

	ddl := &spec.DDL{
		Operation:  spec.DDLOperationCreateView,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractCreateDatabase(stmt *spec.Statement, n *chparser.CreateDatabase) {
	dbName := ""
	if n.Name != nil {
		dbName = trimSQLStringOrIdent(chparser.Format(n.Name))
	}
	ch := &spec.ClickHouseDDL{
		OnCluster:    extractClusterName(n.OnCluster),
		IfNotExists:  n.IfNotExists,
		DatabaseName: dbName,
	}
	if n.Engine != nil {
		ch.DatabaseEngine = strings.TrimSpace(n.Engine.Name)
	}
	if n.Comment != nil {
		ch.TableComment = n.Comment.Literal
	}
	stmt.DDL = &spec.DDL{
		Operation:  spec.DDLOperationCreateDatabase,
		ObjectType: "database",
		ObjectName: dbName,
		ClickHouse: ch,
	}
}

func extractDropDatabase(stmt *spec.Statement, n *chparser.DropDatabase) {
	dbName := ""
	if n.Name != nil {
		dbName = unquoteIdent(n.Name.Name)
	}
	mod := strings.ToUpper(strings.TrimSpace(n.Modifier))
	ch := &spec.ClickHouseDDL{
		OnCluster:    extractClusterName(n.OnCluster),
		IfExists:     n.IfExists,
		DatabaseName: dbName,
		HasSync:      mod == "SYNC",
		HasNoDelay:   mod == "NO DELAY",
	}
	stmt.DDL = &spec.DDL{
		Operation:  spec.DDLOperationDropDatabase,
		ObjectType: "database",
		ObjectName: dbName,
		ClickHouse: ch,
	}
}

func extractDropStmt(stmt *spec.Statement, n *chparser.DropStmt) {
	tbl := extractTableIdentifier(n.Name)
	target := strings.ToUpper(strings.TrimSpace(n.DropTarget))
	mod := strings.ToUpper(strings.TrimSpace(n.Modifier))
	ch := &spec.ClickHouseDDL{
		OnCluster:    extractClusterName(n.OnCluster),
		IfExists:     n.IfExists,
		HasTemporary: n.IsTemporary,
		HasSync:      mod == "SYNC",
		HasNoDelay:   mod == "NO DELAY",
		DropTarget:   target,
	}

	op := spec.DDLOperationDropTable
	switch target {
	case "VIEW":
		op = spec.DDLOperationDropView
	case "DICTIONARY":
		op = spec.DDLOperationDropDictionary
	case "DATABASE":
		op = spec.DDLOperationDropDatabase
		if tbl != nil {
			ch.DatabaseName = tbl.Name
		}
	}

	ddl := &spec.DDL{
		Operation:  op,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil && op != spec.DDLOperationDropDatabase {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractTruncateTable(stmt *spec.Statement, n *chparser.TruncateTable) {
	tbl := extractTableIdentifier(n.Name)
	ch := &spec.ClickHouseDDL{
		OnCluster:    extractClusterName(n.OnCluster),
		IfExists:     n.IfExists,
		HasTemporary: n.IsTemporary,
	}
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationTruncateTable,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}

func extractRenameStmt(stmt *spec.Statement, n *chparser.RenameStmt) {
	if n.RenameTarget != chparser.KeywordTable {
		stmt.Unsupported = &spec.UnsupportedDetail{
			Feature: "rename_" + strings.ToLower(n.RenameTarget),
			Reason:  "clickhouse RENAME " + n.RenameTarget + " is recognized but not yet audited",
			SQL:     stmt.RawSQL,
		}
		return
	}
	ch := &spec.ClickHouseDDL{
		OnCluster: extractClusterName(n.OnCluster),
	}
	var targets []spec.Table
	var primary *spec.Table
	for _, pair := range n.TargetPairList {
		if pair == nil {
			continue
		}
		if oldTbl := extractTableIdentifier(pair.Old); oldTbl != nil {
			if primary == nil {
				cp := *oldTbl
				primary = &cp
			}
			targets = append(targets, *oldTbl)
		}
		if newTbl := extractTableIdentifier(pair.New); newTbl != nil {
			targets = append(targets, *newTbl)
		}
	}
	stmt.DDL = &spec.DDL{
		Operation:  spec.DDLOperationRenameTable,
		Table:      primary,
		Targets:    targets,
		ClickHouse: ch,
	}
}

func extractOptimizeStmt(stmt *spec.Statement, n *chparser.OptimizeStmt) {
	tbl := extractTableIdentifier(n.Table)
	opt := &spec.ClickHouseOptimize{
		OnCluster:    extractClusterName(n.OnCluster),
		Final:        n.HasFinal,
		Deduplicate:  n.Deduplicate != nil,
		HasPartition: n.Partition != nil,
	}
	if tbl != nil {
		opt.Database = tbl.Schema
		opt.Table = tbl.Name
	}
	ch := &spec.ClickHouseDDL{
		OnCluster: opt.OnCluster,
		Optimize:  opt,
	}
	ddl := &spec.DDL{
		Operation:  spec.DDLOperationOptimizeTable,
		Table:      tbl,
		ClickHouse: ch,
	}
	if tbl != nil {
		ddl.Targets = []spec.Table{*tbl}
	}
	stmt.DDL = ddl
}
