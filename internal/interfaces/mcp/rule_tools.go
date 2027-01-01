// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"fmt"
	"strings"

	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	rulecatalog "github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
)

// ruleDescription captures the full catalog metadata returned by describe_rule.
type ruleDescription struct {
	RuleID          string                     `json:"rule_id"`
	Summary         string                     `json:"summary"`
	Description     string                     `json:"description"`
	StatementKinds  []string                   `json:"statement_kinds"`
	DefaultEnabled  bool                       `json:"default_enabled"`
	DefaultLevel    rule.Level                 `json:"default_level"`
	DefaultParams   map[string]any             `json:"default_params"`
	MetadataAware   bool                       `json:"metadata_aware"`
	TriggerExample  string                     `json:"trigger_example,omitempty"`
	ValidExample    string                     `json:"valid_example,omitempty"`
	ConfigExample   string                     `json:"config_example,omitempty"`
	RemediationHint string                     `json:"remediation_hint,omitempty"`
	Why             string                     `json:"why,omitempty"`
	Risk            string                     `json:"risk,omitempty"`
	Suggestion      string                     `json:"suggestion,omitempty"`
	ConfigHints     []string                   `json:"config_hints,omitempty"`
	MetadataNotes   *rulecatalog.MetadataNotes `json:"metadata_notes,omitempty"`
}

// ruleListItem is the compact catalog row returned by list_rules.
type ruleListItem struct {
	RuleID  string `json:"rule_id"`
	Level   string `json:"level"`
	Dialect string `json:"dialect"`
	Kind    string `json:"kind"`
	Summary string `json:"summary"`
}

type listRulesResponse struct {
	Query    string         `json:"query,omitempty"`
	Dialect  string         `json:"dialect,omitempty"`
	Level    string         `json:"level,omitempty"`
	Kind     string         `json:"kind,omitempty"`
	Category string         `json:"category,omitempty"`
	Preset   string         `json:"preset,omitempty"`
	Count    int            `json:"count"`
	Total    int            `json:"total"`
	Offset   int            `json:"offset,omitempty"`
	Limit    int            `json:"limit,omitempty"`
	HasMore  bool           `json:"has_more,omitempty"`
	Rules    []ruleListItem `json:"rules"`
}

// queryAccessCapability is the get_capabilities Query Access discovery object.
// Surfaces order is stable: cli, then http.
type queryAccessCapability struct {
	Available bool     `json:"available"`
	Surfaces  []string `json:"surfaces"`
}

type capabilitiesResponse struct {
	Transport                 string                `json:"transport"`
	Tools                     []string              `json:"tools"`
	QueryAccess               queryAccessCapability `json:"query_access"`
	AuditModes                []string              `json:"audit_modes"`
	Dialects                  []string              `json:"dialects"`
	TopLevelInputs            []string              `json:"top_level_inputs"`
	ConnectionInputs          []string              `json:"connection_inputs"`
	InputRules                []string              `json:"input_rules"`
	ConnectionRefPath         string                `json:"connection_ref_path"`
	ConnectionRefOverrideFlag string                `json:"connection_ref_override_flag"`
	ResultFields              []string              `json:"result_fields"`
	ContextFields             []string              `json:"context_fields"`
	StructuredErrors          []string              `json:"structured_errors"`
	MetadataFeatures          []string              `json:"metadata_features"`
	RuleCatalogTools          []string              `json:"rule_catalog_tools"`
	CapabilityVersion         string                `json:"capability_version"`
}

func describeRulePayload(ruleID string) (ruleDescription, error) {
	entry, ok := rulecatalog.Lookup(ruleID)
	if !ok {
		return ruleDescription{}, fmt.Errorf("rule %q not found", ruleID)
	}
	return toRuleDescription(entry), nil
}

func listRulesPayload(input listRulesInput) (listRulesResponse, error) {
	query := strings.TrimSpace(input.Query)
	dialect := strings.ToLower(strings.TrimSpace(input.Dialect))
	level := strings.ToLower(strings.TrimSpace(input.Level))
	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	category := strings.TrimSpace(input.Category)

	if input.Offset < 0 {
		return listRulesResponse{}, fmt.Errorf("invalid offset %d: must be non-negative", input.Offset)
	}

	preset, err := domainpolicy.ParsePreset(input.Preset)
	if err != nil {
		return listRulesResponse{}, err
	}

	catalogQuery := rulecatalog.Query{
		Dialect:  dialect,
		Level:    level,
		Kind:     kind,
		Category: category,
		Limit:    input.Limit,
	}
	if err := catalogQuery.Validate(); err != nil {
		return listRulesResponse{}, err
	}

	entries := rulecatalog.Search(query)

	catalogQuery.Limit = 0
	filtered, err := rulecatalog.QueryEntries(entries, catalogQuery)
	if err != nil {
		return listRulesResponse{}, err
	}
	matched := filtered.Entries

	if preset != "" {
		policyCfg, err := domainpolicy.ForPreset(preset)
		if err != nil {
			return listRulesResponse{}, err
		}
		presetMatched := make([]rulecatalog.Entry, 0, len(matched))
		for _, entry := range matched {
			if rp, ok := policyCfg.Rules[entry.RuleID]; ok && rp.Enabled {
				presetMatched = append(presetMatched, entry)
			}
		}
		matched = presetMatched
	}

	total := len(matched)
	start := input.Offset
	if start > total {
		start = total
	}
	end := total
	if input.Limit > 0 && input.Limit < total-start {
		end = start + input.Limit
	}
	page := matched[start:end]

	rules := make([]ruleListItem, 0, len(page))
	for _, entry := range page {
		rules = append(rules, toRuleListItem(entry))
	}

	return listRulesResponse{
		Query:    query,
		Dialect:  dialect,
		Level:    level,
		Kind:     kind,
		Category: category,
		Preset:   string(preset),
		Count:    len(rules),
		Total:    total,
		Offset:   input.Offset,
		Limit:    input.Limit,
		HasMore:  end < total,
		Rules:    rules,
	}, nil
}

func toRuleListItem(entry rulecatalog.Entry) ruleListItem {
	return ruleListItem{
		RuleID:  entry.RuleID,
		Level:   string(entry.DefaultLevel),
		Dialect: strings.Join(entry.Dialects, ","),
		Kind:    strings.Join(entry.StatementKinds, ","),
		Summary: entry.Summary,
	}
}

func renderListRulesText(resp listRulesResponse) string {
	var b strings.Builder
	paginated := resp.HasMore || resp.Offset > 0
	if paginated {
		fmt.Fprintf(&b, "%d of %d rules", resp.Count, resp.Total)
	} else {
		fmt.Fprintf(&b, "%d rules", resp.Count)
	}
	if resp.Query != "" {
		fmt.Fprintf(&b, " matching %q", resp.Query)
	}

	meta := make([]string, 0, 7)
	if resp.Dialect != "" {
		meta = append(meta, "dialect="+resp.Dialect)
	}
	if resp.Level != "" {
		meta = append(meta, "level="+resp.Level)
	}
	if resp.Kind != "" {
		meta = append(meta, "kind="+resp.Kind)
	}
	if resp.Category != "" {
		meta = append(meta, "category="+resp.Category)
	}
	if resp.Preset != "" {
		meta = append(meta, "preset="+resp.Preset)
	}
	if paginated {
		meta = append(meta, fmt.Sprintf("offset=%d", resp.Offset))
		if resp.Limit > 0 {
			meta = append(meta, fmt.Sprintf("limit=%d", resp.Limit))
		}
	}
	if len(meta) > 0 || resp.HasMore {
		b.WriteString(" (")
		b.WriteString(strings.Join(meta, ", "))
		if resp.HasMore {
			remaining := resp.Total - (resp.Offset + resp.Count)
			if len(meta) > 0 {
				b.WriteString("; ")
			}
			fmt.Fprintf(&b, "%d more available", remaining)
		}
		b.WriteByte(')')
	}
	b.WriteByte('\n')
	if len(resp.Rules) == 0 {
		return b.String()
	}

	headers := []string{"RULE ID", "LEVEL", "DIALECT", "KIND", "SUMMARY"}
	rows := make([][]string, len(resp.Rules))
	widths := make([]int, len(headers))
	for i, header := range headers {
		widths[i] = len(header)
	}
	for i, item := range resp.Rules {
		row := []string{item.RuleID, item.Level, item.Dialect, item.Kind, item.Summary}
		rows[i] = row
		for j, value := range row {
			if len(value) > widths[j] {
				widths[j] = len(value)
			}
		}
	}

	writeRow := func(cols []string) {
		for i, col := range cols {
			if i > 0 {
				b.WriteString("  ")
			}
			if i == len(cols)-1 {
				// The trailing column carries no alignment duty — writing it
				// unpadded keeps the catalog compact as the rule set grows.
				b.WriteString(col)
				continue
			}
			fmt.Fprintf(&b, "%-*s", widths[i], col)
		}
		b.WriteByte('\n')
	}

	b.WriteByte('\n')
	writeRow(headers)
	for i, width := range widths {
		if i > 0 {
			b.WriteString("  ")
		}
		b.WriteString(strings.Repeat("-", width))
	}
	b.WriteByte('\n')
	for _, row := range rows {
		writeRow(row)
	}
	return b.String()
}

func capabilitiesPayload(connectionsPath string) capabilitiesResponse {
	if connectionsPath == "" {
		connectionsPath = DefaultConnectionsPath
	}
	return capabilitiesResponse{
		Transport: "stdio",
		Tools: []string{
			"audit_sql",
			"describe_rule",
			"list_rules",
			"get_capabilities",
		},
		QueryAccess: queryAccessCapability{
			Available: false,
			Surfaces:  []string{"cli", "http"},
		},
		AuditModes: []string{"offline", "metadata-aware"},
		Dialects:   []string{"mysql", "tidb", "postgresql", "clickhouse"},
		TopLevelInputs: []string{
			"sql",
			"dialect",
			"config_path",
			"preset",
			"target_version",
			"migration_format",
			"connection_ref",
			"connection",
		},
		ConnectionInputs: []string{
			"connection.host",
			"connection.port",
			"connection.socket",
			"connection.user",
			"connection.database",
			"connection.schema",
			"connection.dialect",
			"connection.password",
			"connection.password_env",
			"connection.password_file",
			"connection.connect_timeout",
			"connection.tls_mode",
			"connection.tls_ca_file",
		},
		InputRules:                []string{"connection_ref and connection are mutually exclusive", "top-level dialect overrides connection.dialect when both are set", "connection inputs support mysql, tidb, postgresql, and clickhouse metadata-aware audit"},
		ConnectionRefPath:         connectionsPath,
		ConnectionRefOverrideFlag: "-connections-path",
		ResultFields:              []string{"verdict", "coverage", "summary", "statements", "global_findings", "unsupported", "rejected_suppressions", "explanation", "diagnostics", "version", "context"},
		ContextFields:             []string{"mode", "dialect", "dialect_source", "schema", "schema_source", "metadata_source", "note", "unproven"},
		StructuredErrors:          []string{"bad_request", "connection_invalid", "connection_failed", "config_invalid"},
		MetadataFeatures:          []string{"schema context", "instance facts", "target table snapshots", "placement policies"},
		RuleCatalogTools:          []string{"describe_rule", "list_rules"},
		CapabilityVersion:         "mcp-v1",
	}
}

func toRuleDescription(entry rulecatalog.Entry) ruleDescription {
	return ruleDescription{
		RuleID:          entry.RuleID,
		Summary:         entry.Summary,
		Description:     entry.Description,
		StatementKinds:  append([]string(nil), entry.StatementKinds...),
		DefaultEnabled:  entry.DefaultEnabled,
		DefaultLevel:    entry.DefaultLevel,
		DefaultParams:   cloneAnyMap(entry.DefaultParams),
		MetadataAware:   entry.MetadataAware,
		TriggerExample:  entry.TriggerExample,
		ValidExample:    entry.ValidExample,
		ConfigExample:   entry.ConfigExample,
		RemediationHint: entry.RemediationHint,
		Why:             entry.Why,
		Risk:            entry.Risk,
		Suggestion:      entry.Suggestion,
		ConfigHints:     append([]string(nil), entry.ConfigHints...),
		MetadataNotes:   cloneMetadataNotes(entry.MetadataNotes),
	}
}

func cloneAnyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func cloneMetadataNotes(in *rulecatalog.MetadataNotes) *rulecatalog.MetadataNotes {
	if in == nil {
		return nil
	}
	return &rulecatalog.MetadataNotes{
		Kinds:    append([]rulecatalog.MetadataKind(nil), in.Kinds...),
		Required: in.Required,
		Missing:  in.Missing,
	}
}
