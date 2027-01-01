// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"context"
	"log"
	"log/slog"
	"os"
	"runtime"
	"time"

	"github.com/Fanduzi/DeltaScope/internal/infrastructure/logger"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Config configures the DeltaScope MCP server bootstrap.
type Config struct {
	Version                string
	ConnectionsPath        string
	Logger                 *slog.Logger // Optional structured logger. Defaults to stderr JSON if nil.
	MetadataConnectTimeout time.Duration
}

// NewServer returns a configured MCP server with the core DeltaScope tools registered.
func NewServer(config Config) *sdkmcp.Server {
	panicLog := newPanicLogger(config.Logger)

	server := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "deltascope-mcp",
		Version: config.Version,
	}, nil)

	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name:         "audit_sql",
		Description:  "Audit SQL statements with DeltaScope.",
		OutputSchema: auditSQLResultSchema,
	}, recoverTool(newAuditSQLTool(config), panicLog))
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name:         "describe_rule",
		Description:  "Describe one shipped DeltaScope rule by rule ID.",
		OutputSchema: describeRuleOutputSchema,
	}, recoverTool(describeRuleTool, panicLog))
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name:         "list_rules",
		Description:  "List shipped DeltaScope rules as compact catalog rows. Filter with dialect, level, kind, category, preset, query, or paginate with limit/offset to keep responses small. Use describe_rule for the full body of one rule.",
		OutputSchema: listRulesOutputSchema,
	}, recoverTool(listRulesTool, panicLog))
	sdkmcp.AddTool(server, &sdkmcp.Tool{
		Name:         "get_capabilities",
		Description:  "Return a concise DeltaScope capability summary for MCP clients.",
		OutputSchema: capabilitiesOutputSchema,
	}, recoverTool(newGetCapabilitiesTool(config), panicLog))

	return server
}

type describeRuleInput struct {
	RuleID string `json:"rule_id" jsonschema:"Shipped DeltaScope rule identifier"`
}

type listRulesInput struct {
	Query    string `json:"query,omitempty" jsonschema:"Optional keyword query across rule ID, summary, description, and statement kinds"`
	Dialect  string `json:"dialect,omitempty" jsonschema:"Optional catalog dialect filter: mysql, tidb, postgresql, clickhouse, or common (common rules apply across dialects)"`
	Level    string `json:"level,omitempty" jsonschema:"Optional default finding level filter: blocker, warning, or notice"`
	Kind     string `json:"kind,omitempty" jsonschema:"Optional statement kind filter: ddl or dml"`
	Category string `json:"category,omitempty" jsonschema:"Optional case-insensitive category substring filter"`
	Preset   string `json:"preset,omitempty" jsonschema:"Optional built-in policy preset filter (returns rules enabled in that preset): safety, standard, or strict"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Optional maximum number of rules to return (0 means no limit)"`
	Offset   int    `json:"offset,omitempty" jsonschema:"Optional 0-based pagination offset (default 0)"`
}

type getCapabilitiesInput struct{}

func describeRuleTool(_ context.Context, _ *sdkmcp.CallToolRequest, input describeRuleInput) (*sdkmcp.CallToolResult, any, error) {
	result, err := describeRulePayload(input.RuleID)
	if err != nil {
		toolResult, toolErr := toolError("bad_request", err.Error())
		return toolResult, nil, toolErr
	}
	return nil, result, nil
}

func listRulesTool(_ context.Context, _ *sdkmcp.CallToolRequest, input listRulesInput) (*sdkmcp.CallToolResult, any, error) {
	payload, err := listRulesPayload(input)
	if err != nil {
		toolResult, toolErr := toolError("bad_request", err.Error())
		return toolResult, nil, toolErr
	}
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: renderListRulesText(payload)},
		},
	}, payload, nil
}

func newGetCapabilitiesTool(config Config) func(context.Context, *sdkmcp.CallToolRequest, getCapabilitiesInput) (*sdkmcp.CallToolResult, any, error) {
	return func(_ context.Context, _ *sdkmcp.CallToolRequest, _ getCapabilitiesInput) (*sdkmcp.CallToolResult, any, error) {
		return nil, capabilitiesPayload(config.ConnectionsPath), nil
	}
}

// recoverTool wraps a tool handler with panic recovery. If the handler panics,
// the panic is caught, logged with a stack trace, and a structured error is
// returned to the client instead of crashing the entire MCP service.
func recoverTool[T any](handler func(context.Context, *sdkmcp.CallToolRequest, T) (*sdkmcp.CallToolResult, any, error), panicLog *log.Logger) func(context.Context, *sdkmcp.CallToolRequest, T) (*sdkmcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *sdkmcp.CallToolRequest, input T) (result *sdkmcp.CallToolResult, structured any, err error) {
		defer func() {
			if r := recover(); r != nil {
				buf := make([]byte, 4096)
				n := runtime.Stack(buf, false)
				panicLog.Printf("MCP panic recovered: %v\nStack trace:\n%s", r, string(buf[:n]))
				errorResult, _ := toolError("internal_error", "internal server error")
				result, structured, err = errorResult, nil, nil
			}
		}()
		return handler(ctx, req, input)
	}
}

func newPanicLogger(sl *slog.Logger) *log.Logger {
	if sl != nil {
		return logger.NewStdLogger(sl)
	}
	return log.New(os.Stderr, "mcp: ", log.LstdFlags)
}
