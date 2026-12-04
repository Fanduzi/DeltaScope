// Package gitlabcodequality renders audit results as GitLab Code Quality JSON.
package gitlabcodequality

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output"
)

// Options carries renderer configuration.
type Options struct {
	// Path is the source file path. When empty, the renderer uses "deltascope.sql".
	Path string
}

// Render formats an audit result into a GitLab Code Quality JSON array.
// Unsupported statements are not included; parser-error diagnostics are included.
func Render(result report.Result, options Options) ([]byte, error) {
	path := resolvePath(options.Path)
	issues := make([]issue, 0, len(result.Statements))

	for _, stmt := range result.Statements {
		for _, finding := range stmt.Findings {
			finding.Location = output.FindingLocation(finding, stmt)
			issues = append(issues, buildIssue(finding, path))
		}
	}
	for _, finding := range result.GlobalFindings {
		issues = append(issues, buildIssue(finding, path))
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Classification == spec.DiagnosticParserError {
			issues = append(issues, buildDiagnosticIssue(diagnostic, path))
		}
	}

	if issues == nil {
		issues = []issue{}
	}

	return json.Marshal(issues)
}

func buildDiagnosticIssue(diagnostic spec.Diagnostic, path string) issue {
	discriminator := -1
	if diagnostic.File != "" {
		path = resolvePath(diagnostic.File)
		discriminator = diagnostic.Column
	}
	line := diagnostic.Line
	if line <= 0 {
		line = 1
	}
	description := diagnostic.Reason
	if diagnostic.ActionHint != "" {
		description += " Action: " + diagnostic.ActionHint
	}
	return issue{
		Description: description,
		CheckName:   diagnostic.Classification,
		Fingerprint: computeFingerprint(diagnostic.Classification, path, line, discriminator, description),
		Severity:    "major",
		Location:    location{Path: path, Lines: lines{Begin: line}},
	}
}

type issue struct {
	Description string   `json:"description"`
	CheckName   string   `json:"check_name"`
	Fingerprint string   `json:"fingerprint"`
	Severity    string   `json:"severity"`
	Location    location `json:"location"`
}

type location struct {
	Path  string `json:"path"`
	Lines lines  `json:"lines"`
}

type lines struct {
	Begin int `json:"begin"`
}

func buildIssue(finding rule.Finding, path string) issue {
	discriminator := finding.StatementIndex
	if loc := finding.Location; loc != nil && loc.File != "" {
		path = resolvePath(loc.File)
		discriminator = loc.Column
	}
	line := resolveLine(finding)
	return issue{
		Description: buildDescription(finding),
		CheckName:   finding.RuleID,
		Fingerprint: computeFingerprint(finding.RuleID, path, line, discriminator, finding.Message),
		Severity:    mapSeverity(finding.Level),
		Location:    location{Path: path, Lines: lines{Begin: line}},
	}
}

func buildDescription(finding rule.Finding) string {
	msg := finding.Message
	if finding.Explanation != nil && finding.Explanation.Suggestion != "" {
		msg += " Suggestion: " + finding.Explanation.Suggestion
	}
	return msg
}

func resolvePath(filePath string) string {
	if filePath == "" {
		return "deltascope.sql"
	}
	return strings.TrimPrefix(filepath.ToSlash(filePath), "./")
}

func resolveLine(finding rule.Finding) int {
	if finding.Location != nil {
		if finding.Location.Line > 0 {
			return finding.Location.Line
		}
		if finding.Location.File != "" {
			return 1
		}
	}
	if finding.StatementIndex > 0 {
		return finding.StatementIndex + 1
	}
	return 1
}

func mapSeverity(level rule.Level) string {
	switch level {
	case rule.LevelBlocker:
		return "major"
	case rule.LevelWarning:
		return "minor"
	case rule.LevelNotice:
		return "info"
	default:
		return "minor"
	}
}

func computeFingerprint(ruleID, path string, line, statementIndex int, message string) string {
	h := sha256.New()
	h.Write([]byte(ruleID))
	h.Write([]byte{0})
	h.Write([]byte(path))
	h.Write([]byte{0})
	h.Write([]byte{byte(line >> 24), byte(line >> 16), byte(line >> 8), byte(line)})
	h.Write([]byte{0})
	h.Write([]byte{byte(statementIndex >> 24), byte(statementIndex >> 16), byte(statementIndex >> 8), byte(statementIndex)})
	h.Write([]byte{0})
	h.Write([]byte(message))
	return hex.EncodeToString(h.Sum(nil))
}
