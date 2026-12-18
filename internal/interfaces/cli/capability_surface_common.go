package cli

func productDialects() []string {
	return []string{"mysql", "tidb", "postgresql", "clickhouse"}
}

func unifiedRootCommandShort() string {
	return "Offline SQL review for MySQL, TiDB, PostgreSQL, and ClickHouse"
}

func dialectFlagPrefix() string {
	return "SQL dialect: mysql, tidb, postgresql, or clickhouse"
}
