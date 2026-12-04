// Package cli exposes the command-line adapter for DeltaScope.
package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/spf13/cobra"
)

func newConfigInitCmd(exitCode *int) *cobra.Command {
	var preset string

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Print a usable YAML policy template",
		RunE: func(cmd *cobra.Command, args []string) error {
			var (
				output []byte
				err    error
			)
			if strings.TrimSpace(preset) == "" {
				output, err = renderExampleConfig()
			} else {
				parsed, parseErr := policy.ParsePreset(preset)
				if parseErr != nil {
					*exitCode = exitUser
					return newUserError(parseErr.Error())
				}
				output = renderPresetStarterConfig(parsed)
			}
			if err != nil {
				*exitCode = exitInternal
				return err
			}
			if _, err := cmd.OutOrStdout().Write(output); err != nil {
				*exitCode = exitInternal
				return err
			}
			*exitCode = exitOK
			return nil
		},
	}

	cmd.Flags().StringVar(&preset, "preset", "", "built-in policy preset for a compact starter config: safety, standard, or strict")
	return cmd
}

func renderPresetStarterConfig(preset policy.Preset) []byte {
	return []byte(fmt.Sprintf(`# DeltaScope starter policy config (preset: %s)
# Built-in presets: safety, standard, strict
# Use "overrides:" for safe field-level changes without replacing the rest of the rule policy.
preset: %s

inline_suppression:
  enabled: true
  allow_blocker: false

# overrides:
#   dml.where.require:
#     level: warning
#   ddl.table.name.max_length:
#     params:
#       limit: 64
#   ddl.table.comment.require:
#     enabled: true
`, preset, preset))
}

func renderExampleConfig() ([]byte, error) {
	return renderPolicyConfig(policy.Default()), nil
}

func renderPolicyConfig(cfg policy.Policy) []byte {
	ruleIDs := make([]string, 0, len(cfg.Rules))
	for ruleID := range cfg.Rules {
		ruleIDs = append(ruleIDs, ruleID)
	}
	sort.Strings(ruleIDs)

	var builder strings.Builder
	builder.WriteString("rules:\n")
	for i, ruleID := range ruleIDs {
		ruleCfg := cfg.Rules[ruleID]
		builder.WriteString(fmt.Sprintf("  %s:\n", ruleID))
		builder.WriteString(fmt.Sprintf("    enabled: %t\n", ruleCfg.Enabled))
		builder.WriteString(fmt.Sprintf("    level: %s\n", ruleCfg.Level))
		builder.WriteString("    params:\n")

		paramKeys := make([]string, 0, len(ruleCfg.Params))
		for key := range ruleCfg.Params {
			paramKeys = append(paramKeys, key)
		}
		sort.Strings(paramKeys)
		for _, key := range paramKeys {
			builder.WriteString(fmt.Sprintf("      %s: %s\n", key, formatConfigParamYAML(ruleCfg.Params[key])))
		}
		if i < len(ruleIDs)-1 {
			builder.WriteString("\n")
		}
	}
	builder.WriteString("\ninline_suppression:\n")
	builder.WriteString(fmt.Sprintf("  enabled: %t\n", cfg.InlineSuppression.Enabled))
	builder.WriteString(fmt.Sprintf("  allow_blocker: %t\n", cfg.InlineSuppression.AllowBlocker))

	return []byte(builder.String())
}

// formatConfigParamYAML encodes one default-policy param so the generated YAML
// round-trips through config lint. Empty strings must be quoted; a bare
// `suffix:` is YAML null and fails the string type check. String lists need
// explicit flow syntax — `%v` renders `[a b]` which YAML reads as one scalar.
func formatConfigParamYAML(value any) string {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return `""`
		}
		return typed
	case []string:
		quoted := make([]string, len(typed))
		for i, item := range typed {
			quoted[i] = strconv.Quote(item)
		}
		return "[" + strings.Join(quoted, ", ") + "]"
	default:
		return fmt.Sprintf("%v", value)
	}
}
