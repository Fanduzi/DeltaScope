package catalog_test

import (
	"strings"
	"testing"

	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	rulecatalog "github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/ddl"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/dml"
)

func TestMetadataAwareCatalogConsistency(t *testing.T) {
	t.Parallel()
	registry := rule.NewRegistry()
	cfg := domainpolicy.Default()
	for _, entry := range rulecatalog.All() {
		cfg.Rules[entry.RuleID] = domainpolicy.RulePolicy{
			// The FK forbid suppresses the FK naming rules.
			Enabled: entry.RuleID != "ddl.table.foreign_key.forbid",
			Level:   entry.DefaultLevel,
			Params:  entry.DefaultParams,
		}
	}
	if err := ddl.Register(registry, cfg); err != nil {
		t.Fatal(err)
	}
	if err := dml.Register(registry, cfg); err != nil {
		t.Fatal(err)
	}

	// These rule implementations report missing declaration evidence or
	// share an EvidenceGaps method with rules that require metadata.
	declarationOnly := map[string]bool{
		"ddl.alter.add_index.columns.max_count":              true,
		"ddl.event.enabled_execution.warn":                   true,
		"ddl.pg.alter.add_foreign_key.not_valid.require":     true,
		"ddl.pg.alter.add_primary_key.concurrent_index.warn": true,
		"ddl.pg.column.generation.declaration.valid":         true,
		"ddl.pg.column.identity.cycle.warn":                  true,
		"ddl.routine.security.definer.warn":                  true,
		"ddl.view.options.ignored.warn":                      true,
	}
	for _, registered := range registry.StatementRules() {
		if _, reportsGaps := registered.(rule.EvidenceReporter); !reportsGaps {
			continue
		}
		entry, ok := rulecatalog.Lookup(registered.ID())
		if !ok {
			t.Errorf("evidence-gap rule %q has no catalog entry", registered.ID())
			continue
		}
		if want := !declarationOnly[registered.ID()]; entry.MetadataAware != want {
			t.Errorf("evidence-gap rule %q has MetadataAware=%t, want %t", registered.ID(), entry.MetadataAware, want)
		}
	}
	for _, entry := range rulecatalog.All() {
		if entry.MetadataNotes != nil && !entry.MetadataAware {
			t.Errorf("rule %q has metadata notes but is not MetadataAware", entry.RuleID)
		}
	}
}

func TestDialectScopedDDLRulesReportTheirDialect(t *testing.T) {
	t.Parallel()
	for _, entry := range rulecatalog.All() {
		want := ""
		switch {
		case strings.HasPrefix(entry.RuleID, "ddl.mysql."):
			want = "mysql"
		case strings.HasPrefix(entry.RuleID, "ddl.pg."):
			want = "postgresql"
		case strings.HasPrefix(entry.RuleID, "ddl.tidb."):
			want = "tidb"
		case strings.HasPrefix(entry.RuleID, "ddl.ch."), strings.HasPrefix(entry.RuleID, "dml.ch."):
			want = "clickhouse"
		}
		if want == "" {
			continue
		}
		if len(entry.Dialects) != 1 || entry.Dialects[0] != want {
			t.Errorf("rule %q dialects=%v, want [%s]", entry.RuleID, entry.Dialects, want)
		}
	}
}
