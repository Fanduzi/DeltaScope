// Package mcpapi exposes the MCP adapter for DeltaScope.
package mcpapi

import (
	"context"
	"errors"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/application/connresolve"
	publicapi "github.com/Fanduzi/DeltaScope/pkg/deltascope"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func toolError(code, message string) (*sdkmcp.CallToolResult, error) {
	return &sdkmcp.CallToolResult{
		IsError: true,
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: message},
		},
		StructuredContent: toolErrorPayload{Code: code, Message: message},
	}, nil
}

type toolDiagnosticErrorPayload struct {
	AuditSQLResult
	Code    string `json:"code"`
	Message string `json:"message"`
}

func toolDiagnosticError(code, message string, result AuditSQLResult) *sdkmcp.CallToolResult {
	return &sdkmcp.CallToolResult{
		IsError: true,
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: message},
		},
		StructuredContent: toolDiagnosticErrorPayload{AuditSQLResult: result, Code: code, Message: message},
	}
}

func auditToolFailure(err error) (*sdkmcp.CallToolResult, any, error) {
	code := mapAuditToolError(err)
	result, toolErr := toolError(code, mapAuditToolErrorMessage(err, code))
	return result, nil, toolErr
}

func auditToolDiagnosticFailure(err error, result AuditSQLResult) *sdkmcp.CallToolResult {
	message := "statement was not audited because the selected dialect parser could not parse it"
	if errors.Is(err, publicapi.ErrUnsupportedStatement) {
		message = "audit includes unsupported statements"
	}
	return toolDiagnosticError(mapAuditToolError(err), message, result)
}

// mapAuditToolErrorMessage selects client guidance without reflecting error text.
func mapAuditToolErrorMessage(err error, code string) string {
	var pgCapability *appaudit.PostgreSQLCapabilityBoundaryError
	var prepErr *auditmeta.Error
	var resolveErr *connresolve.Error
	switch {
	case errors.Is(err, appaudit.ErrEmptySQL):
		return "audit SQL must not be empty"
	case errors.Is(err, appaudit.ErrUnknownDialect):
		return "unsupported dialect: use mysql, tidb, postgresql, or clickhouse"
	case errors.Is(err, appaudit.ErrInvalidTargetVersion):
		return "invalid target_version: use [v]MAJOR.MINOR.PATCH"
	case errors.Is(err, appaudit.ErrTargetVersionMismatch):
		return "target_version does not match the observed server version"
	case errors.Is(err, appaudit.ErrDialectProductMismatch):
		return "dialect does not match the observed server product"
	case errors.Is(err, appaudit.ErrInvalidPreset):
		return "unsupported preset: use safety, standard, or strict"
	case errors.Is(err, appaudit.ErrPresetConflict):
		return "preset conflict: the requested preset differs from the policy file preset"
	case errors.Is(err, appaudit.ErrInvalidMigrationFormat):
		return "unsupported migration_format: use auto, none, goose, or dbmate"
	case errors.Is(err, appaudit.ErrMalformedMigrationDirective):
		return boundedMalformedDirectiveToolMessage(err)
	case errors.Is(err, context.DeadlineExceeded):
		return "operation timed out"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	case errors.As(err, &pgCapability):
		return "PostgreSQL support requires a PG-capable DeltaScope build; rebuild with -tags postgresql or use a PostgreSQL-capable DeltaScope binary"
	case errors.As(err, &prepErr):
		switch prepErr.Kind {
		case auditmeta.ErrorInvalidSQL:
			return "statement was not audited because the selected dialect parser could not parse it"
		case auditmeta.ErrorDialectMismatch:
			return "dialect disagrees with server"
		case auditmeta.ErrorPostgreSQLDatabaseRequired:
			return "connection.database is required when connection.schema is set for PostgreSQL"
		case auditmeta.ErrorMySQLDatabaseSchemaConflict:
			return "connection.database and connection.schema must match for MySQL and TiDB"
		case auditmeta.ErrorConnectionOpen:
			if msg := mapTLSOpenErrorMessage(prepErr); msg != "" {
				return msg
			}
		}
	case errors.As(err, &resolveErr):
		return mapConnresolveToolMessage(resolveErr)
	case errors.Is(err, errConnectionTLSNoSocket):
		return errConnectionTLSNoSocket.Error()
	}

	switch code {
	case "config_invalid":
		if strings.HasPrefix(err.Error(), "load policy:") {
			return "invalid policy configuration"
		}
		return "invalid connections configuration"
	case "connection_invalid":
		switch message := err.Error(); message {
		case "connection_ref and connection are mutually exclusive",
			"connection must include at least one non-password field",
			"connection must include host/user, socket/user, or connection_ref",
			"connection socket cannot be combined with host/port TCP options",
			"connection connect_timeout must be a valid positive duration such as 5s",
			"connection password sources are mutually exclusive":
			return message
		}
		return "invalid connection settings"
	case "connection_failed":
		return "connection failed"
	default:
		return "audit failed"
	}
}

func mapConnresolveToolMessage(err *connresolve.Error) string {
	switch err.Code {
	case connresolve.CodeSocketTCPConflict:
		return "connection socket cannot be combined with host/port TCP options"
	case connresolve.CodeTimeout:
		return "connection connect_timeout must be a valid positive duration such as 5s"
	case connresolve.CodePasswordSource:
		return "connection password sources are mutually exclusive"
	case connresolve.CodeTLSMode:
		return "invalid connection tls_mode: must be disabled or enabled"
	case connresolve.CodeTLSCARequiresEnabled:
		return "connection tls_ca_file requires tls_mode=enabled"
	case connresolve.CodeTLSRequiresHost, connresolve.CodeTLSRequiresUser:
		return "connection tls_mode=enabled requires host and user"
	case connresolve.CodeTLSNoSocket:
		return "connection tls_mode=enabled cannot be used with socket"
	case connresolve.CodeTLSCAPath, connresolve.CodeTLSCARead:
		return "connection tls_ca_file cannot be read"
	case connresolve.CodeTLSCAPEM:
		return "connection tls_ca_file is not a valid PEM certificate"
	default:
		return "invalid connection settings"
	}
}

func mapTLSOpenErrorMessage(err error) string {
	switch connresolve.Classify(err) {
	case connresolve.ClassTLSHostname:
		return "TLS hostname mismatch"
	case connresolve.ClassTLSUnknownCA:
		return "TLS unknown certificate authority"
	case connresolve.ClassTLSNotOffered:
		return "TLS server did not offer TLS"
	case connresolve.ClassTLSCertificate:
		return "TLS certificate verification failed"
	case connresolve.ClassTLSHandshake:
		return "TLS handshake failed"
	default:
		return ""
	}
}

func mapAuditToolError(err error) string {
	var prepErr *auditmeta.Error
	if errors.As(err, &prepErr) {
		switch prepErr.Kind {
		case auditmeta.ErrorInvalidSQL, auditmeta.ErrorDialectMismatch:
			return "bad_request"
		case auditmeta.ErrorSchemaHintRequired:
			return "connection_invalid"
		case auditmeta.ErrorConnectionOpen:
			switch connresolve.Classify(prepErr) {
			case connresolve.ClassValidation:
				return "connection_invalid"
			default:
				return "connection_failed"
			}
		case auditmeta.ErrorSchemaLookupFailed, auditmeta.ErrorDialectDetect:
			return "connection_failed"
		}
	}

	var resolveErr *connresolve.Error
	if errors.As(err, &resolveErr) || errors.Is(err, errConnectionTLSNoSocket) {
		return "connection_invalid"
	}

	switch {
	case errors.Is(err, appaudit.ErrEmptySQL), errors.Is(err, appaudit.ErrUnknownDialect),
		errors.Is(err, appaudit.ErrInvalidTargetVersion), errors.Is(err, appaudit.ErrTargetVersionMismatch),
		errors.Is(err, appaudit.ErrDialectProductMismatch),
		errors.Is(err, appaudit.ErrInvalidPreset), errors.Is(err, appaudit.ErrPresetConflict),
		errors.Is(err, appaudit.ErrInvalidMigrationFormat), errors.Is(err, appaudit.ErrMalformedMigrationDirective):
		return "bad_request"
	case strings.Contains(err.Error(), "load policy:"),
		strings.Contains(err.Error(), "read connections config:"),
		strings.Contains(err.Error(), "connection_ref config:"):
		return "config_invalid"
	case strings.Contains(err.Error(), "connection_ref"),
		strings.Contains(err.Error(), "password source"),
		strings.Contains(err.Error(), "password env"),
		strings.Contains(err.Error(), "read password file:"),
		strings.Contains(err.Error(), "connection must include at least one non-password field"),
		strings.Contains(err.Error(), "connection must include host/user, socket/user, or connection_ref"),
		strings.Contains(err.Error(), "connection socket cannot be combined"),
		strings.Contains(err.Error(), "connection connect_timeout"):
		return "connection_invalid"
	case strings.Contains(err.Error(), "open metadata connection"), strings.Contains(err.Error(), "detect dialect"), strings.Contains(err.Error(), "resolve schema for table"):
		return "connection_failed"
	default:
		return "bad_request"
	}
}

func boundedMalformedDirectiveToolMessage(err error) string {
	const prefix = "malformed migration directive"
	if msg := err.Error(); strings.Contains(msg, prefix) {
		return msg[strings.Index(msg, prefix):]
	}
	return prefix
}
