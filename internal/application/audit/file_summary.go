package audit

import (
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

func withFileSummaries(result report.Result, files []SourceFile) report.Result {
	if len(files) == 0 {
		return result
	}
	type fileResults struct {
		statements  []report.StatementResult
		findings    []rule.Finding
		parseError  bool
		unsupported bool
	}
	byPath := make(map[string]*fileResults, len(files))
	for _, file := range files {
		byPath[file.Path] = &fileResults{}
	}
	for _, stmt := range result.Statements {
		if file := byPath[stmt.File]; file != nil {
			file.statements = append(file.statements, stmt)
		}
	}
	for _, finding := range result.GlobalFindings {
		if finding.Location != nil {
			if file := byPath[finding.Location.File]; file != nil {
				file.findings = append(file.findings, finding)
			}
		}
	}
	for _, item := range result.Unsupported {
		if file := byPath[item.File]; file != nil {
			file.unsupported = true
		}
	}
	for _, diagnostic := range result.Diagnostics {
		if diagnostic.Classification == spec.DiagnosticParserError {
			if file := byPath[diagnostic.File]; file != nil {
				file.parseError = true
			}
		}
	}

	result.Files = make([]report.FileSummary, 0, len(files))
	for _, source := range files {
		file := byPath[source.Path]
		aggregate := report.Aggregate(file.statements, file.findings)
		if file.parseError || file.unsupported {
			aggregate.Coverage.Status = report.CoverageIncomplete
			if aggregate.Verdict == report.VerdictPass {
				aggregate.Verdict = report.VerdictReview
			}
		}
		result.Files = append(result.Files, report.FileSummary{
			Path: source.Path, Verdict: aggregate.Verdict, Coverage: aggregate.Coverage,
			Summary: aggregate.Summary, ParseError: file.parseError,
		})
		if aggregate.Coverage.Status == report.CoverageIncomplete {
			result.Coverage.Status = report.CoverageIncomplete
		}
	}
	if result.Verdict == "" {
		result.Verdict = report.VerdictReview
	}
	return result
}
