// Package cli exposes the command-line adapter for DeltaScope.
package cli

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	auditmeta "github.com/Fanduzi/DeltaScope/internal/application/auditmeta"
	"github.com/Fanduzi/DeltaScope/internal/application/connresolve"
	"github.com/Fanduzi/DeltaScope/internal/application/online"
	apppolicy "github.com/Fanduzi/DeltaScope/internal/application/policy"
	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output/githubactions"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output/githubsummary"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output/gitlabcodequality"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output/markdown"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output/sarif"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

type userError struct {
	message string
}

func (e userError) Error() string { return e.message }

func newUserError(message string) error {
	return userError{message: message}
}

type runtimeError struct {
	message string
}

func (e runtimeError) Error() string { return e.message }

func newRuntimeError(message string) error {
	return runtimeError{message: message}
}

func newAuditCmd(options *cliOptions, exitCode *int) *cobra.Command {
	var inlineSQL string
	var filePaths, directories, globs []string
	var order string
	var sortMode string
	var gitDiffRange string
	var migrationFormat string
	var includeSkippedRules bool

	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Audit SQL from flags, files, or stdin",
		Long: "Audit SQL in offline mode or enrich the same audit engine with live metadata.\n" +
			"With connection flags, DeltaScope infers the schema when possible and auto-detects the dialect for MySQL and TiDB. For PostgreSQL use --dialect postgresql. ClickHouse requires --dialect clickhouse.\n" +
			"SQL input comes from --sql, --file, --dir, --glob, --git-diff, or stdin. Explicit empty or whitespace-only --sql fails with \"audit: SQL input must not be empty\" and exit 2 without reading stdin.\n" +
			"Fail Threshold (--fail-on) controls process exit only; it does not change Verdict.\n" +
			"Exit codes:\n" +
			"  0  completed; findings below --fail-on\n" +
			"  1  findings met or exceeded --fail-on\n" +
			"  2  user error (including empty --sql)\n" +
			"  3  runtime or connection failure",
		PreRunE: func(cmd *cobra.Command, args []string) error {
			switch options.Format {
			case "markdown", "json", "github-actions", "github-summary", "sarif", "gitlab-codequality":
			default:
				*exitCode = exitUser
				return newUserError("format must be markdown, json, github-actions, github-summary, sarif, or gitlab-codequality")
			}

			switch options.FailOn {
			case "blocker", "warning", "notice", "none":
				return nil
			default:
				*exitCode = exitUser
				return newUserError("unsupported fail threshold: use blocker, warning, notice, or none")
			}
		},
		Example: "Offline example:\n" +
			"  deltascope audit --sql \"delete from users\" --dialect mysql\n" +
			"  deltascope audit --sql \"drop index idx_name;\" --dialect postgresql\n" +
			"  deltascope audit --sql \"CREATE TABLE events (id UInt64) ENGINE = MergeTree() ORDER BY id\" --dialect clickhouse\n\n" +
			"Metadata-aware example:\n" +
			"  deltascope audit --sql \"alter table users add column email varchar(255)\" --host 127.0.0.1 --port 3306 --user root --ask-password --schema app",
		RunE: func(cmd *cobra.Command, args []string) error {
			parsedMigrationFormat, err := appaudit.ParseMigrationFormat(migrationFormat)
			if err != nil {
				*exitCode = exitUser
				return newUserError(err.Error())
			}
			sql, filePath, files, zeroChanged, err := resolveAuditInputWithOptions(cmd, inlineSQL, filePaths, directories, globs, order, sortMode, gitDiffRange)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					*exitCode = exitInternal
					return err
				}
				*exitCode = exitUser
				return err
			}

			// Shared target_version and preset/policy preflights: malformed values
			// and preset conflicts are input errors and must win over any connection
			// lookup or open.
			if err := spec.ValidateTargetVersion(options.TargetVersion); err != nil {
				*exitCode = exitUser
				return newUserError(err.Error())
			}
			if _, err := domainpolicy.ParsePreset(options.Preset); err != nil {
				*exitCode = exitUser
				return newUserError(err.Error())
			}
			if strings.TrimSpace(options.ConfigPath) != "" {
				if _, err := apppolicy.LoadWithOptions(apppolicy.LoadOptions{
					Path:   options.ConfigPath,
					Preset: options.Preset,
				}); err != nil {
					return mapAuditError(exitCode, fmt.Errorf("load policy: %w", err))
				}
			}

			connection, err := resolveConnectionOptions(cmd, options)
			if err != nil {
				*exitCode = exitUser
				return err
			}

			var deploymentEvidence *spec.DeploymentEvidence
			if options.DeploymentEvidenceFile != "" {
				deploymentEvidence, err = loadDeploymentEvidenceFile(options.DeploymentEvidenceFile)
				if err != nil {
					*exitCode = exitUser
					return newUserError(err.Error())
				}
			}

			dialect := parseDialect(options.Dialect)
			var metadataProvider appaudit.MetadataProvider
			var schema string
			runContext := &auditRunContext{
				Mode:          "offline",
				Dialect:       string(dialect),
				DialectSource: dialectSource(cmd.Flags().Changed("dialect")),
				Note:          existenceNotCheckedNote,
				Unproven:      offlineExistenceUnproven(),
			}

			if zeroChanged {
				if dialect != spec.DialectMySQL && dialect != spec.DialectTiDB && dialect != spec.DialectPostgreSQL && dialect != spec.DialectClickHouse {
					return mapAuditError(exitCode, appaudit.ErrUnknownDialect)
				}
				runContext.Order, runContext.FileCount = order, 0
				result := report.Aggregate(nil, nil)
				output, err := renderResult(options.Format, options.Quiet, result, runContext, "", includeSkippedRules, options.FailOn)
				if err != nil {
					*exitCode = exitInternal
					return err
				}
				if _, err := cmd.OutOrStdout().Write(output); err != nil {
					*exitCode = exitInternal
					return err
				}
				if len(output) == 0 || output[len(output)-1] != '\n' {
					if _, err := io.WriteString(cmd.OutOrStdout(), "\n"); err != nil {
						*exitCode = exitInternal
						return err
					}
				}
				*exitCode = exitOK
				return nil
			}

			connection.MigrationFormat = parsedMigrationFormat
			if connection.Enabled() {
				client, resolvedDialect, resolvedSchema, metadataContext, err := prepareMetadataAudit(cmd.Context(), sql, connection, dialect, cmd.Flags().Changed("dialect"), files...)
				if err != nil {
					mapped := mapMetadataPrepareError(err, connection)
					*exitCode = exitCodeForCLIError(mapped)
					return mapped
				}
				defer client.Close()
				dialect = resolvedDialect
				schema = resolvedSchema
				metadataProvider = newCLIMetadataProvider(client)
				runContext = metadataContext
			}

			if len(files) > 0 {
				runContext.Order, runContext.FileCount = order, countTargetSourceFiles(files)
			}

			request := appaudit.Request{
				SQL:                sql,
				Files:              files,
				Dialect:            dialect,
				ConfigPath:         options.ConfigPath,
				Preset:             options.Preset,
				Schema:             schema,
				MetadataProvider:   metadataProvider,
				TargetVersion:      options.TargetVersion,
				DeploymentEvidence: deploymentEvidence,
				TargetIdentity:     options.TargetIdentity,
				MigrationFormat:    parsedMigrationFormat,
			}
			var result report.Result
			var auditErr error
			if len(files) > 0 && order == auditOrderIndependent {
				result, auditErr = auditIndependentFiles(cmd.Context(), request)
			} else {
				result, auditErr = appaudit.AuditSQL(cmd.Context(), request)
			}
			if auditErr != nil && !errors.Is(auditErr, appaudit.ErrUnsupportedStatement) && !hasRenderableAuditResult(result) {
				return mapAuditError(exitCode, auditErr)
			}

			output, err := renderResult(options.Format, options.Quiet, result, runContext, filePath, includeSkippedRules, options.FailOn)
			if err != nil {
				*exitCode = exitInternal
				return err
			}

			if _, err := cmd.OutOrStdout().Write(output); err != nil {
				*exitCode = exitInternal
				return err
			}
			if len(output) == 0 || output[len(output)-1] != '\n' {
				if _, err := io.WriteString(cmd.OutOrStdout(), "\n"); err != nil {
					*exitCode = exitInternal
					return err
				}
			}

			if auditErr != nil && !errors.Is(auditErr, appaudit.ErrUnsupportedStatement) {
				return mapAuditError(exitCode, auditErr)
			}
			*exitCode = exitCodeForResult(result, options.FailOn)
			return nil
		},
	}

	cmd.Flags().BoolP("help", "h", false, "help for audit")
	cmd.Flags().StringVar(&inlineSQL, "sql", "", "inline SQL text to audit")
	cmd.Flags().StringArrayVar(&filePaths, "file", nil, "SQL file path (repeatable)")
	cmd.Flags().StringArrayVar(&directories, "dir", nil, "directory to search recursively for SQL files (repeatable)")
	cmd.Flags().StringArrayVar(&globs, "glob", nil, "file glob pattern with recursive ** support (repeatable)")
	cmd.Flags().StringVar(&order, "order", auditOrderIndependent, "file audit order: independent or ordered")
	cmd.Flags().StringVar(&sortMode, "sort", auditSortLexical, "discovered file sort order: lexical or numeric")
	cmd.Flags().StringVar(&gitDiffRange, "git-diff", "", "git revision range to filter changed SQL files (for example origin/main...HEAD)")
	cmd.Flags().StringVar(&migrationFormat, "migration-format", string(appaudit.MigrationFormatAuto), "migration directive framing: auto, none, goose, or dbmate")
	cmd.Flags().StringVar(&options.Format, "format", options.Format, "output format: markdown, json, github-actions, github-summary, sarif, or gitlab-codequality")
	cmd.Flags().StringVar(&options.Preset, "preset", "", "built-in policy preset: safety, standard, or strict")
	cmd.Flags().BoolVar(&includeSkippedRules, "include-skipped-rules", false, "include full skipped-rule details in JSON output")
	cmd.Flags().StringVar(&options.FailOn, "fail-on", options.FailOn, "Fail Threshold for process exit: blocker, warning, notice, or none; does not change Verdict")
	cmd.Flags().StringVarP(&options.Host, "host", "H", "", "database host for metadata-aware audit")
	cmd.Flags().IntVarP(&options.Port, "port", "P", options.Port, "database port for metadata-aware audit (3306 for MySQL/TiDB/auto-detect; 5432 for explicit PostgreSQL; 9000 for explicit ClickHouse)")
	cmd.Flags().StringVarP(&options.User, "user", "u", "", "database user for metadata-aware audit")
	cmd.Flags().StringVar(&options.PasswordEnv, "password-env", "", "environment variable that contains the database password for metadata-aware audit")
	cmd.Flags().StringVar(&options.PasswordFile, "password-file", "", "file path that contains the database password for metadata-aware audit")
	cmd.Flags().BoolVar(&options.AskPassword, "ask-password", false, "prompt for a database password without echo")
	cmd.Flags().StringVarP(&options.Schema, "schema", "D", "", "schema for metadata-aware audit (MySQL/TiDB/ClickHouse catalog; PostgreSQL schema)")
	cmd.Flags().StringVarP(&options.Socket, "socket", "S", "", "database Unix socket for metadata-aware audit")
	cmd.Flags().StringVar(&options.Database, "database", "", "database/catalog for metadata-aware audit (MySQL/TiDB/ClickHouse alias of --schema; PostgreSQL database)")
	cmd.Flags().StringVar(&options.MetadataConnectTimeout, "metadata-connect-timeout", "", "metadata connection timeout for metadata-aware audit, for example 5s or 500ms")
	cmd.Flags().StringVar(&options.TargetVersion, "target-version", "", "expected server version [v]MAJOR.MINOR.PATCH; offline it is the version fact, online it is verified against the observed version")
	cmd.Flags().StringVar(&options.DeploymentEvidenceFile, "deployment-evidence-file", "", "read-only local JSON deployment evidence file (source/product/version/target plus host_vcpus, priority_capable, feature_supported) for MySQL resource-group premises")
	cmd.Flags().StringVar(&options.TargetIdentity, "target-identity", "", "declared non-secret target identity a target-bound deployment evidence bundle must match when no server UUID is observed")
	cmd.Flags().StringVar(&options.TLSMode, "tls-mode", "disabled", "TLS mode for database connection: disabled or enabled")
	cmd.Flags().StringVar(&options.TLSCAFile, "tls-ca-file", "", "path to TLS CA certificate PEM file (requires tls-mode=enabled)")
	return cmd
}

type auditConnectionOptions struct {
	Host              string
	Port              int
	PortSet           bool
	User              string
	Password          string
	PasswordEnv       string
	PasswordFile      string
	Schema            string
	Database          string
	Socket            string
	Dialect           string
	ConnectTimeout    time.Duration
	TLSMode           string
	TLSCAFile         string
	CACert            *x509.CertPool
	MigrationFormat   appaudit.MigrationFormat
	passwordSourceSet bool
}

var passwordPrompt = promptPassword

func resolveConnectionOptions(cmd *cobra.Command, options *cliOptions) (auditConnectionOptions, error) {
	portSet := cmd.Flags().Changed("port")
	dialectExplicit := cmd.Flags().Changed("dialect")
	req := connresolve.Request{
		Host:            options.Host,
		Port:            options.Port,
		PortExplicit:    portSet,
		User:            options.User,
		Socket:          options.Socket,
		Database:        options.Database,
		Schema:          options.Schema,
		ConnectTimeout:  options.MetadataConnectTimeout,
		TLSMode:         options.TLSMode,
		TLSCAFile:       options.TLSCAFile,
		PasswordEnv:     options.PasswordEnv,
		PasswordFile:    options.PasswordFile,
		DialectExplicit: dialectExplicit,
	}
	if dialectExplicit {
		req.Dialect = options.Dialect
	}

	if options.AskPassword && (strings.TrimSpace(options.PasswordEnv) != "" || strings.TrimSpace(options.PasswordFile) != "") {
		return auditConnectionOptions{}, newUserError("--password-env, --password-file, and --ask-password are mutually exclusive")
	}
	if options.AskPassword {
		password, err := passwordPrompt(cmd.ErrOrStderr())
		if err != nil {
			return auditConnectionOptions{}, newUserError(fmt.Sprintf("prompt password: %v", err))
		}
		req.Password = password
		req.PasswordEnv = ""
		req.PasswordFile = ""
	}

	cfg, err := connresolve.Resolve(req, connresolve.Options{})
	if err != nil {
		return auditConnectionOptions{}, mapConnresolveCLIError(err)
	}

	resolved := auditConnectionOptions{
		Host:              cfg.Host,
		Port:              cfg.Port,
		PortSet:           portSet,
		User:              cfg.User,
		Password:          cfg.Password,
		PasswordEnv:       strings.TrimSpace(options.PasswordEnv),
		PasswordFile:      strings.TrimSpace(options.PasswordFile),
		Schema:            strings.TrimSpace(options.Schema),
		Database:          strings.TrimSpace(options.Database),
		Socket:            cfg.Socket,
		Dialect:           cfg.Dialect,
		ConnectTimeout:    cfg.ConnectTimeout,
		TLSMode:           cfg.TLSMode,
		TLSCAFile:         strings.TrimSpace(options.TLSCAFile),
		CACert:            cfg.CACert,
		passwordSourceSet: options.AskPassword || strings.TrimSpace(options.PasswordEnv) != "" || strings.TrimSpace(options.PasswordFile) != "" || cfg.Password != "",
	}
	if dialectExplicit && (cfg.Dialect == string(spec.DialectMySQL) || cfg.Dialect == string(spec.DialectTiDB) || cfg.Dialect == string(spec.DialectClickHouse)) {
		resolved.Database = cfg.Database
	}
	return resolved, nil
}

func mapConnresolveCLIError(err error) error {
	var resolved *connresolve.Error
	if !errors.As(err, &resolved) {
		return newUserError(err.Error())
	}
	switch resolved.Code {
	case connresolve.CodeSocketTCPConflict:
		return newUserError("--socket cannot be combined with host/port TCP options")
	case connresolve.CodeTLSMode:
		return newUserError("invalid --tls-mode: must be disabled or enabled")
	case connresolve.CodeTLSCARequiresEnabled:
		return newUserError("--tls-ca-file requires --tls-mode=enabled")
	case connresolve.CodeTLSRequiresHost:
		return newUserError("--tls-mode=enabled requires --host")
	case connresolve.CodeTLSRequiresUser:
		return newUserError("--tls-mode=enabled requires --user")
	case connresolve.CodeTLSNoSocket:
		return newUserError("--tls-mode=enabled cannot be used with --socket")
	case connresolve.CodeTLSCAPath:
		return newUserError("invalid TLS CA file path")
	case connresolve.CodeTLSCARead:
		return newUserError("cannot read TLS CA file")
	case connresolve.CodeTLSCAPEM:
		return newUserError("invalid TLS CA certificate")
	case connresolve.CodeTimeout:
		if unwrapped := resolved.Unwrap(); unwrapped != nil {
			return newUserError(fmt.Sprintf("invalid --metadata-connect-timeout: %v", unwrapped))
		}
		return newUserError("--metadata-connect-timeout must be a non-negative duration such as 5s")
	case connresolve.CodePasswordSource, connresolve.CodePasswordLookup:
		return newUserError("invalid password source")
	case connresolve.CodeCatalogConflict:
		return newUserError("--database, --schema, and --default-schema must match; use one catalog value")
	default:
		return newUserError(resolved.Error())
	}
}

func (o auditConnectionOptions) Enabled() bool {
	return o.Host != "" || o.PortSet || o.User != "" || o.Password != "" || o.Schema != "" || o.Socket != ""
}

const emptyAuditSQLMessage = "audit: SQL input must not be empty"

func resolveAuditSQL(ctx context.Context, stdin io.Reader, inlineSQL string, filePath string, stderr io.Writer, interactive bool, sqlProvided bool) (string, error) {
	return resolveCLISQL(ctx, stdin, inlineSQL, filePath, stderr, interactive, sqlProvided, emptyAuditSQLMessage, func(err error) error {
		return newUserError(fmt.Sprintf("read SQL file: %v", err))
	})
}

func stdinIsTerminal(cmd *cobra.Command) bool {
	file, ok := cmd.InOrStdin().(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(file.Fd()))
}

func parseDialect(value string) spec.Dialect {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "mysql":
		return spec.DialectMySQL
	case "tidb":
		return spec.DialectTiDB
	case "postgresql":
		return spec.DialectPostgreSQL
	case "clickhouse":
		return spec.DialectClickHouse
	default:
		return spec.Dialect(strings.ToLower(strings.TrimSpace(value)))
	}
}

func dialectSource(explicit bool) string {
	if explicit {
		return "flag"
	}
	return "default"
}

func hasRenderableAuditResult(result report.Result) bool {
	return len(result.Statements) > 0 || len(result.GlobalFindings) > 0 || len(result.Unsupported) > 0 || len(result.RejectedSuppressions) > 0 || result.RuleSummary != nil || result.Explanation != nil || result.Verdict != "" || result.Summary != (report.Summary{}) || len(result.Diagnostics) > 0
}

func renderResult(format string, quiet bool, result report.Result, runContext *auditRunContext, sourcePath string, includeSkippedRules bool, failOn string) ([]byte, error) {
	switch format {
	case "json":
		return renderJSONResultWithSkippedRules(result, runContext, includeSkippedRules, failOn)
	case "github-actions":
		return githubactions.Render(result, githubactions.Options{Path: sourcePath})
	case "github-summary":
		return githubsummary.Render(result)
	case "sarif":
		return sarif.Render(result, sarif.Options{Path: sourcePath})
	case "gitlab-codequality":
		return gitlabcodequality.Render(result, gitlabcodequality.Options{Path: sourcePath})
	case "markdown":
		if quiet {
			return renderQuietResult(result, runContext), nil
		}
		return renderMarkdownResult(result, runContext)
	default:
		if quiet {
			return renderQuietResult(result, runContext), nil
		}
		return renderMarkdownResult(result, runContext)
	}
}

func renderMarkdownResult(result report.Result, runContext *auditRunContext) ([]byte, error) {
	body, err := markdown.Render(result)
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	if runContext != nil {
		b.WriteString("## Audit Context\n")
		fmt.Fprintf(&b, "- Mode: `%s`\n", runContext.Mode)
		fmt.Fprintf(&b, "- Dialect: `%s` (%s)\n", runContext.Dialect, runContext.DialectSource)
		if runContext.Schema != "" {
			fmt.Fprintf(&b, "- Schema: `%s` (%s)\n", runContext.Schema, runContext.SchemaSource)
		}
		if runContext.Order != "" {
			fmt.Fprintf(&b, "- Input Order: `%s`\n- Files: %d\n", runContext.Order, runContext.FileCount)
		}
		if hasPostgreSQLSyntaxNotice(result) {
			fmt.Fprintf(&b, "- Trust Note: Dialect remains `%s` (%s). DeltaScope did not auto-switch dialect.\n", runContext.Dialect, runContext.DialectSource)
		}
		if runContext.Note != "" {
			fmt.Fprintf(&b, "- %s\n", runContext.Note)
		}
		b.WriteString("\n")
	}
	body = insertActionSummaryNote(body, runContext)
	b.Write(body)
	return []byte(b.String()), nil
}

func insertActionSummaryNote(body []byte, runContext *auditRunContext) []byte {
	if runContext == nil || runContext.Note == "" {
		return body
	}
	const heading = "## Action Summary\n\n"
	text := string(body)
	idx := strings.Index(text, heading)
	if idx < 0 {
		return body
	}
	insertAt := idx + len(heading)
	return []byte(text[:insertAt] + runContext.Note + "\n\n" + text[insertAt:])
}

type cliJSONRuleSummary struct {
	Loaded       int                `json:"loaded"`
	Applicable   int                `json:"applicable"`
	Skipped      []cliSkippedReason `json:"skipped"`
	SkippedRules []rule.SkippedRule `json:"skipped_rules,omitempty"`
}

type cliSkippedReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

func renderJSONResult(result report.Result, runContext *auditRunContext, failOn string) ([]byte, error) {
	return renderJSONResultWithSkippedRules(result, runContext, false, failOn)
}

func renderJSONResultWithSkippedRules(result report.Result, runContext *auditRunContext, includeSkippedRules bool, failOn string) ([]byte, error) {
	ruleSummary := result.RuleSummary
	triggered := failOnTriggered(result, failOn)
	result = resultWithoutAggregateExplanations(result)
	result.RuleSummary = nil
	payload := struct {
		report.Result
		FailOnTriggered bool                `json:"fail_on_triggered"`
		RuleSummary     *cliJSONRuleSummary `json:"rule_summary,omitempty"`
		Context         *auditRunContext    `json:"context,omitempty"`
	}{
		Result:          result,
		FailOnTriggered: triggered,
		RuleSummary:     cliJSONRuleSummaryFor(ruleSummary, includeSkippedRules),
		Context:         runContext,
	}
	return json.Marshal(payload)
}

func cliJSONRuleSummaryFor(summary *report.RuleSummary, includeSkippedRules bool) *cliJSONRuleSummary {
	if summary == nil {
		return nil
	}
	rendered := &cliJSONRuleSummary{
		Loaded:     summary.Loaded,
		Applicable: summary.Applicable,
		Skipped:    aggregateSkippedRuleReasons(summary.Skipped),
	}
	if includeSkippedRules {
		rendered.SkippedRules = append([]rule.SkippedRule(nil), summary.Skipped...)
	}
	return rendered
}

func aggregateSkippedRuleReasons(skipped []rule.SkippedRule) []cliSkippedReason {
	counts := make(map[rule.SkipReason]int, len(skipped))
	for _, skippedRule := range skipped {
		counts[skippedRule.Reason]++
	}

	reasons := make([]rule.SkipReason, 0, len(counts))
	for reason := range counts {
		reasons = append(reasons, reason)
	}
	sort.Slice(reasons, func(i, j int) bool { return reasons[i] < reasons[j] })

	groups := make([]cliSkippedReason, 0, len(reasons))
	for _, reason := range reasons {
		groups = append(groups, cliSkippedReason{Reason: string(reason), Count: counts[reason]})
	}
	return groups
}

func resultWithoutAggregateExplanations(result report.Result) report.Result {
	result.Explanation = nil
	for i := range result.Statements {
		result.Statements[i].Explanation = nil
	}
	return result
}

func renderQuietResult(result report.Result, runContext *auditRunContext) []byte {
	lines := make([]string, 0)
	for _, statement := range result.Statements {
		for _, finding := range statement.Findings {
			finding.Location = output.FindingLocation(finding, statement)
			lines = append(lines, formatQuietFinding(finding))
		}
	}
	for _, finding := range result.GlobalFindings {
		lines = append(lines, formatQuietFinding(finding))
	}
	for _, item := range result.Unsupported {
		lines = append(lines, quietSourcePrefix(item.File, item.Line)+fmt.Sprintf("[unsupported] %s: %s", item.Feature, item.Reason))
	}
	for _, d := range result.Diagnostics {
		line := fmt.Sprintf("[diagnostic] classification=%s action_hint=%s reason=%s audited=%v dialect=%s", d.Classification, d.ActionHint, d.Reason, d.Audited, d.Dialect)
		if d.Line > 0 {
			line += fmt.Sprintf(" line=%d", d.Line)
		}
		if d.Column > 0 {
			line += fmt.Sprintf(" column=%d", d.Column)
		}
		if d.GuidanceCode != "" {
			line += fmt.Sprintf(" guidance_code=%s", d.GuidanceCode)
		}
		if d.EvidenceRef != "" {
			line += fmt.Sprintf(" evidence_ref=%s", d.EvidenceRef)
		}
		lines = append(lines, quietSourcePrefix(d.File, d.Line)+line)
	}
	if result.RuleSummary != nil {
		lines = append(lines, fmt.Sprintf("[summary] loaded=%d applicable=%d skipped=%d",
			result.RuleSummary.Loaded,
			result.RuleSummary.Applicable,
			len(result.RuleSummary.Skipped)))
	}
	if len(lines) == 0 {
		return []byte("pass")
	}
	if runContext != nil {
		contextLine := fmt.Sprintf("[context] mode=%s dialect=%s dialect_source=%s", runContext.Mode, runContext.Dialect, runContext.DialectSource)
		if runContext.Schema != "" {
			contextLine += fmt.Sprintf(" schema=%s schema_source=%s", runContext.Schema, runContext.SchemaSource)
		}
		if runContext.Note != "" {
			contextLine += " " + runContext.Note
		}
		lines = append(lines, contextLine)
	}
	return []byte(strings.Join(lines, "\n"))
}

func hasPostgreSQLSyntaxNotice(result report.Result) bool {
	for _, finding := range result.GlobalFindings {
		if finding.RuleID == "dialect.postgresql.syntax.detected.notice" {
			return true
		}
	}
	return false
}

func formatQuietFinding(finding rule.Finding) string {
	line := fmt.Sprintf("[%s] %s: %s", finding.Level, finding.RuleID, finding.Message)
	if loc := finding.Location; loc != nil {
		return quietSourcePrefix(loc.File, loc.Line) + line
	}
	return line
}

func quietSourcePrefix(file string, line int) string {
	if file == "" {
		return ""
	}
	if line > 0 {
		return fmt.Sprintf("%s:%d: ", output.SingleLinePath(file), line)
	}
	return output.SingleLinePath(file) + ": "
}

// failOnTriggered maps findings to the configured threshold; evidence gaps
// carry warning-equivalent weight — they trip warning and notice thresholds
// but never blocker, and none disables the check entirely.
func failOnTriggered(result report.Result, threshold string) bool {
	switch threshold {
	case "none":
		return false
	case "notice":
		return result.Summary.Notices > 0 || result.Summary.Warnings > 0 || result.Summary.Blockers > 0 || hasEvidenceGaps(result)
	case "warning":
		return result.Summary.Warnings > 0 || result.Summary.Blockers > 0 || hasEvidenceGaps(result)
	default:
		return result.Summary.Blockers > 0
	}
}

func hasEvidenceGaps(result report.Result) bool {
	for _, statement := range result.Statements {
		if len(statement.EvidenceGaps) > 0 {
			return true
		}
	}
	return false
}

func exitCodeForResult(result report.Result, threshold string) int {
	if len(result.Unsupported) > 0 {
		return exitAudit
	}
	if failOnTriggered(result, threshold) {
		return exitAudit
	}
	return exitOK
}

func mapAuditError(exitCode *int, err error) error {
	var inputErr userError
	var fileNotFoundErr viper.ConfigFileNotFoundError
	var configParseErr viper.ConfigParseError
	var capabilityErr *appaudit.PostgreSQLCapabilityBoundaryError
	switch {
	case errors.As(err, &inputErr):
		*exitCode = exitUser
	case errors.Is(err, appaudit.ErrEmptySQL), errors.Is(err, appaudit.ErrUnknownDialect), errors.Is(err, appaudit.ErrUnsupportedStatement),
		errors.Is(err, appaudit.ErrInvalidTargetVersion), errors.Is(err, appaudit.ErrTargetVersionMismatch),
		errors.Is(err, appaudit.ErrDialectProductMismatch),
		errors.Is(err, appaudit.ErrInvalidPreset), errors.Is(err, appaudit.ErrPresetConflict),
		errors.Is(err, appaudit.ErrInvalidMigrationFormat), errors.Is(err, appaudit.ErrMalformedMigrationDirective):
		*exitCode = exitUser
	case errors.As(err, &fileNotFoundErr), errors.As(err, &configParseErr):
		*exitCode = exitUser
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		*exitCode = exitInternal
	case errors.As(err, &capabilityErr):
		*exitCode = exitUser
	case strings.Contains(err.Error(), "parse sql:"):
		*exitCode = exitUser
	case strings.Contains(err.Error(), "statement was not audited because the selected dialect parser could not parse it"):
		*exitCode = exitUser
	case strings.Contains(err.Error(), "load policy:"):
		*exitCode = exitUser
	case isOnlineConnectionError(err):
		*exitCode = exitInternal
		return mapOnlineCLIBoundaryError(err)
	default:
		*exitCode = exitInternal
	}
	return err
}

func isBoundedApplicationError(err error) bool {
	var ue userError
	if errors.As(err, &ue) {
		return true
	}
	var capabilityErr *appaudit.PostgreSQLCapabilityBoundaryError
	if errors.As(err, &capabilityErr) {
		return true
	}
	var auditMetaErr *auditmeta.Error
	if errors.As(err, &auditMetaErr) {
		return isUserFacingAuditMetaErrorKind(auditMetaErr.Kind)
	}
	return false
}

func isUserFacingAuditMetaErrorKind(kind auditmeta.ErrorKind) bool {
	switch kind {
	case auditmeta.ErrorDialectMismatch, auditmeta.ErrorSchemaHintRequired, auditmeta.ErrorPostgreSQLDatabaseRequired, auditmeta.ErrorMySQLDatabaseSchemaConflict:
		return true
	default:
		return false
	}
}

func mapMetadataPrepareError(err error, connection auditConnectionOptions) error {
	if isBoundedApplicationError(err) {
		return err
	}
	var auditMetaErr *auditmeta.Error
	if errors.As(err, &auditMetaErr) {
		return applyPasswordSourceHint(mapAuditMetaErrorToBounded(auditMetaErr), connection)
	}
	return applyPasswordSourceHint(mapOnlineCLIBoundaryError(err), connection)
}

func exitCodeForCLIError(err error) int {
	var ue userError
	if errors.As(err, &ue) {
		return exitUser
	}
	var re runtimeError
	if errors.As(err, &re) {
		return exitInternal
	}
	var auditMetaErr *auditmeta.Error
	if errors.As(err, &auditMetaErr) {
		if isUserFacingAuditMetaErrorKind(auditMetaErr.Kind) {
			return exitUser
		}
	}
	var capabilityErr *appaudit.PostgreSQLCapabilityBoundaryError
	if errors.As(err, &capabilityErr) {
		return exitUser
	}
	return exitInternal
}

func mapAuditMetaErrorToBounded(err *auditmeta.Error) error {
	switch err.Kind {
	case auditmeta.ErrorConnectionOpen:
		return classifyConnectionError(err)
	case auditmeta.ErrorDialectDetect:
		return newUserError("server identity error")
	case auditmeta.ErrorSchemaLookupFailed:
		return newUserError("metadata analysis failed")
	case auditmeta.ErrorInvalidSQL:
		if errors.Is(err, appaudit.ErrMalformedMigrationDirective) || errors.Is(err, appaudit.ErrInvalidMigrationFormat) {
			if unwrapped := err.Unwrap(); unwrapped != nil {
				return newUserError(unwrapped.Error())
			}
		}
		return newUserError("invalid SQL input")
	default:
		return newRuntimeError("connection failed")
	}
}

func classifyConnectionError(err error) error {
	switch connresolve.Classify(err) {
	case connresolve.ClassAuthentication:
		return newRuntimeError("authentication failed")
	case connresolve.ClassRefused:
		return newRuntimeError("connection refused")
	case connresolve.ClassTLSHostname:
		return newRuntimeError("TLS hostname mismatch")
	case connresolve.ClassTLSUnknownCA:
		return newRuntimeError("TLS unknown certificate authority")
	case connresolve.ClassTLSNotOffered:
		return newRuntimeError("TLS server did not offer TLS")
	case connresolve.ClassTLSCertificate:
		return newRuntimeError("TLS certificate verification failed")
	case connresolve.ClassTLSHandshake:
		return newRuntimeError("TLS handshake failed")
	case connresolve.ClassTimeout:
		return newRuntimeError("connection timed out")
	default:
		return newRuntimeError("connection failed")
	}
}

func applyPasswordSourceHint(err error, connection auditConnectionOptions) error {
	if err != nil && err.Error() == "authentication failed" && !connection.passwordSourceSet {
		return newUserError("password source required: use --password-env, --password-file, or --ask-password")
	}
	return err
}

func isOnlineConnectionError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "no route to host") ||
		strings.Contains(msg, "network is unreachable") ||
		strings.Contains(msg, "host unreachable") ||
		strings.Contains(msg, "certificate") ||
		strings.Contains(msg, "timeout") ||
		strings.Contains(msg, "dial tcp") ||
		strings.Contains(msg, "dial unix") ||
		strings.Contains(msg, "tls:") ||
		strings.Contains(msg, "x509:") ||
		strings.Contains(msg, "connection failed") ||
		strings.Contains(msg, "pgpass") ||
		online.IsAuthenticationFailure(err)
}

func promptPassword(stderr io.Writer) (string, error) {
	if _, err := io.WriteString(stderr, "Password: "); err != nil {
		return "", err
	}

	file, err := os.Open("/dev/tty")
	if err != nil {
		return "", errors.New("interactive password prompt requires a TTY")
	}
	defer file.Close()

	if term.IsTerminal(int(file.Fd())) {
		bytes, err := term.ReadPassword(int(file.Fd()))
		if _, writeErr := io.WriteString(stderr, "\n"); writeErr != nil && err == nil {
			err = writeErr
		}
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(bytes)), nil
	}

	line, err := bufio.NewReader(file).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if _, writeErr := io.WriteString(stderr, "\n"); writeErr != nil && err == nil {
		err = writeErr
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
