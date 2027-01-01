// Package sarif renders audit results as SARIF 2.1.0 JSON.
package sarif

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/Fanduzi/DeltaScope/internal/infrastructure/output"
)

const sarifSchema = "https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/schemas/sarif-schema-2.1.0.json"

// Options carries renderer configuration.
type Options struct {
	// Path is the source file URI. When empty, locations omit artifactLocation.
	Path string
	// Version is the tool driver version reported in tool.driver.version.
	// When empty, tool.driver.version is omitted.
	Version string
}

// Render formats an audit result into SARIF 2.1.0 JSON.
// Unsupported statements are not included; parser-error diagnostics are included.
func Render(result report.Result, options Options) ([]byte, error) {
	ruleMeta := make(map[string]*sarifRule, 8)
	var results []sarifResult

	collectFinding := func(finding rule.Finding) {
		if _, exists := ruleMeta[finding.RuleID]; !exists {
			ruleMeta[finding.RuleID] = buildRuleMeta(finding)
		}
		results = append(results, toSARIFResult(finding, options))
	}

	for _, stmt := range result.Statements {
		for _, finding := range stmt.Findings {
			finding.Location = output.FindingLocation(finding, stmt)
			collectFinding(finding)
		}
		for _, suppressed := range stmt.SuppressedFindings {
			if suppressed.File == "" {
				suppressed.File = stmt.File
			}
			if _, exists := ruleMeta[suppressed.RuleID]; !exists {
				ruleMeta[suppressed.RuleID] = buildSuppressedRuleMeta(suppressed.RuleID)
			}
			results = append(results, toSARIFSuppressedResult(suppressed, options))
		}
	}
	for _, finding := range result.GlobalFindings {
		collectFinding(finding)
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Classification != spec.DiagnosticParserError {
			continue
		}
		if _, exists := ruleMeta[diagnostic.Classification]; !exists {
			ruleMeta[diagnostic.Classification] = &sarifRule{
				ID:   diagnostic.Classification,
				Help: &sarifMessage{Text: diagnostic.ActionHint},
			}
		}
		results = append(results, parserDiagnosticResult(diagnostic, options))
	}

	rules := make([]sarifRule, 0, len(ruleMeta))
	for _, r := range ruleMeta {
		rules = append(rules, *r)
	}
	sort.Slice(rules, func(i, j int) bool { return rules[i].ID < rules[j].ID })

	if results == nil {
		results = []sarifResult{}
	}
	if rules == nil {
		rules = []sarifRule{}
	}

	doc := sarifDocument{
		Schema:  sarifSchema,
		Version: "2.1.0",
		Runs: []sarifRun{{
			Tool: sarifTool{
				Driver: sarifDriver{
					Name:           "DeltaScope",
					Version:        strings.TrimSpace(options.Version),
					InformationURI: "https://github.com/Fanduzi/DeltaScope",
					Rules:          rules,
				},
			},
			Results: results,
		}},
	}

	return json.Marshal(doc)
}

func parserDiagnosticResult(diagnostic spec.Diagnostic, options Options) sarifResult {
	result := sarifResult{
		RuleID:  diagnostic.Classification,
		Level:   "error",
		Message: sarifMessage{Text: diagnostic.Reason + "\nAction: " + diagnostic.ActionHint},
	}
	if diagnostic.Line <= 0 {
		return result
	}
	location := sarifLocation{PhysicalLocation: sarifPhysicalLocation{
		Region: sarifRegion{StartLine: diagnostic.Line, StartColumn: diagnostic.Column},
	}}
	if path := artifactURI(diagnostic.File, options.Path); path != "" {
		location.PhysicalLocation.ArtifactLocation = &sarifArtifactLocation{URI: path}
	}
	result.Locations = []sarifLocation{location}
	return result
}

func buildRuleMeta(finding rule.Finding) *sarifRule {
	sr := &sarifRule{ID: finding.RuleID}
	if finding.Explanation == nil {
		return sr
	}
	if finding.Explanation.Suggestion != "" {
		sr.Help = &sarifMessage{Text: finding.Explanation.Suggestion}
	}
	return sr
}

func buildSuppressedRuleMeta(ruleID string) *sarifRule {
	sr := &sarifRule{ID: ruleID}
	if entry, ok := catalog.Lookup(ruleID); ok && entry.Suggestion != "" {
		sr.Help = &sarifMessage{Text: entry.Suggestion}
	}
	return sr
}

func toSARIFSuppressedResult(suppressed report.SuppressedFinding, options Options) sarifResult {
	sr := sarifResult{
		RuleID:  suppressed.RuleID,
		Level:   mapLevel(suppressed.Level),
		Message: sarifMessage{Text: suppressed.Message},
		Suppressions: []sarifSuppression{{
			Kind:          "inSource",
			Justification: suppressed.Reason,
		}},
	}
	if suppressed.Line > 0 {
		loc := sarifLocation{
			PhysicalLocation: sarifPhysicalLocation{
				Region: sarifRegion{
					StartLine: suppressed.Line,
				},
			},
		}
		if path := artifactURI(suppressed.File, options.Path); path != "" {
			loc.PhysicalLocation.ArtifactLocation = &sarifArtifactLocation{URI: path}
		}
		sr.Locations = []sarifLocation{loc}
	}
	return sr
}

func toSARIFResult(finding rule.Finding, options Options) sarifResult {
	sr := sarifResult{
		RuleID:  finding.RuleID,
		Level:   mapLevel(finding.Level),
		Message: sarifMessage{Text: finding.Message},
	}

	if finding.Explanation != nil {
		var parts []string
		if finding.Explanation.Why != "" {
			parts = append(parts, "Why: "+finding.Explanation.Why)
		}
		if finding.Explanation.Risk != "" {
			parts = append(parts, "Risk: "+finding.Explanation.Risk)
		}
		if finding.Explanation.Suggestion != "" {
			parts = append(parts, "Suggestion: "+finding.Explanation.Suggestion)
		}
		if len(parts) > 0 {
			sr.Message = sarifMessage{Text: finding.Message + "\n" + joinParts(parts)}
		}
	}

	if finding.Location != nil {
		loc := sarifLocation{
			PhysicalLocation: sarifPhysicalLocation{
				Region: sarifRegion{
					StartLine:   finding.Location.Line,
					StartColumn: finding.Location.Column,
				},
			},
		}
		if path := artifactURI(finding.Location.File, options.Path); path != "" {
			loc.PhysicalLocation.ArtifactLocation = &sarifArtifactLocation{URI: path}
		}
		sr.Locations = []sarifLocation{loc}
	}

	return sr
}

func artifactURI(file, fallback string) string {
	if file == "" {
		return fallback
	}
	slash := filepath.ToSlash(file)
	if isWindowsDrivePath(slash) {
		return (&url.URL{Scheme: "file", Path: "/" + slash}).String()
	}
	return (&url.URL{Path: slash}).String()
}

func isWindowsDrivePath(slashPath string) bool {
	if len(slashPath) < 3 || slashPath[1] != ':' || slashPath[2] != '/' {
		return false
	}
	drive := slashPath[0]
	return (drive >= 'A' && drive <= 'Z') || (drive >= 'a' && drive <= 'z')
}

func joinParts(parts []string) string {
	return strings.Join(parts, "\n")
}

func mapLevel(level rule.Level) string {
	switch level {
	case rule.LevelBlocker:
		return "error"
	case rule.LevelWarning:
		return "warning"
	case rule.LevelNotice:
		return "note"
	default:
		return "none"
	}
}

type sarifDocument struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	Version        string      `json:"version,omitempty"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID   string        `json:"id"`
	Help *sarifMessage `json:"help,omitempty"`
}

type sarifResult struct {
	RuleID       string             `json:"ruleId"`
	Level        string             `json:"level"`
	Message      sarifMessage       `json:"message"`
	Locations    []sarifLocation    `json:"locations,omitempty"`
	Suppressions []sarifSuppression `json:"suppressions,omitempty"`
}

type sarifSuppression struct {
	Kind          string `json:"kind"`
	Justification string `json:"justification,omitempty"`
}

type sarifMessage struct {
	Text string `json:"text"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation *sarifArtifactLocation `json:"artifactLocation,omitempty"`
	Region           sarifRegion            `json:"region"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine   int `json:"startLine,omitempty"`
	StartColumn int `json:"startColumn,omitempty"`
}
