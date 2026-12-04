// Package cli exposes the command-line adapter for DeltaScope.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	appaudit "github.com/Fanduzi/DeltaScope/internal/application/audit"
	"github.com/spf13/cobra"
)

const (
	auditOrderIndependent = "independent"
	auditOrderOrdered     = "ordered"
)

func resolveAuditInput(cmd *cobra.Command, inlineSQL string, explicit, dirs, globs []string, order string) (sql, path string, files []appaudit.SourceFile, err error) {
	if order != auditOrderIndependent && order != auditOrderOrdered {
		return "", "", nil, newUserError("invalid --order: use independent or ordered")
	}
	sqlProvided := cmd.Flags().Changed("sql")
	orderProvided := cmd.Flags().Changed("order")
	fileInput := len(explicit)+len(dirs)+len(globs) > 0
	if orderProvided && !fileInput {
		return "", "", nil, newUserError("--order requires --file, --dir, or --glob")
	}
	if sqlProvided && fileInput {
		if len(dirs)+len(globs) == 0 {
			return "", "", nil, newUserError("use either --sql or --file, not both")
		}
		return "", "", nil, newUserError("--sql cannot be combined with --file, --dir, or --glob")
	}
	if len(explicit) > 1 || len(dirs)+len(globs) > 0 || orderProvided {
		files, err := resolveAuditFiles(explicit, dirs, globs)
		return "", "", files, err
	}
	if len(explicit) == 1 {
		path = explicit[0]
		if strings.TrimSpace(path) == "" {
			return "", "", nil, newUserError("--file requires a file path")
		}
	}
	sql, err = resolveAuditSQL(cmd.Context(), cmd.InOrStdin(), inlineSQL, path, cmd.ErrOrStderr(), stdinIsTerminal(cmd), sqlProvided)
	return sql, path, nil, err
}

func resolveCLISQL(ctx context.Context, stdin io.Reader, inlineSQL string, filePath string, stderr io.Writer, interactive bool, sqlProvided bool, emptyMsg string, mapFileErr func(error) error) (string, error) {
	if sqlProvided && strings.TrimSpace(filePath) != "" {
		return "", newUserError("use either --sql or --file, not both")
	}
	if sqlProvided {
		if strings.TrimSpace(inlineSQL) == "" {
			return "", newUserError(emptyMsg)
		}
		return inlineSQL, nil
	}
	if strings.TrimSpace(filePath) != "" {
		content, err := os.ReadFile(filePath)
		if err != nil {
			return "", mapFileErr(err)
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if strings.TrimSpace(string(content)) == "" {
			return "", newUserError(emptyMsg)
		}
		return string(content), nil
	}

	if interactive {
		if _, err := io.WriteString(stderr, "Waiting for SQL from stdin. Press Ctrl+D to finish.\n"); err != nil {
			return "", newUserError(fmt.Sprintf("write stdin hint: %v", err))
		}
	}

	content, err := io.ReadAll(stdin)
	if err != nil {
		return "", newUserError(fmt.Sprintf("read stdin: %v", err))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if strings.TrimSpace(string(content)) == "" {
		return "", newUserError(emptyMsg)
	}
	return string(content), nil
}
