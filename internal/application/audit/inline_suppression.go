// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"sort"
	"strings"
	"unicode/utf8"

	domainpolicy "github.com/Fanduzi/DeltaScope/internal/domain/policy"
	"github.com/Fanduzi/DeltaScope/internal/domain/report"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule"
	"github.com/Fanduzi/DeltaScope/internal/domain/rule/catalog"
	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

const (
	inlineSuppressionKeyword        = "deltascope:ignore"
	inlineSuppressionMaxReasonRunes = 200
	inlineSuppressionMaxRuleIDLen   = 128

	suppressionStatusInvalidSyntax     = "invalid_syntax"
	suppressionStatusUnknownRule       = "unknown_rule"
	suppressionStatusDisabled          = "disabled"
	suppressionStatusBlockerDisallowed = "blocker_disallowed"
	suppressionStatusOrphaned          = "orphaned"

	suppressionMsgInvalidSyntax     = "invalid inline suppression directive syntax"
	suppressionMsgUnknownRule       = "unknown rule ID in inline suppression directive"
	suppressionMsgDisabled          = "inline suppression is disabled by policy"
	suppressionMsgBlockerDisallowed = "blocker findings cannot be suppressed inline under current policy"
	suppressionMsgOrphaned          = "inline suppression directive is not attached to a following SQL statement"
)

type inlineSuppressionDirective struct {
	RuleID string
	Reason string
	Line   int
}

type parsedInlineItem struct {
	directive *inlineSuppressionDirective
	rejection *report.RejectedSuppression
}

type chunkInlineSuppressions struct {
	file  string
	items []parsedInlineItem
}

type inlineSuppressionPlan struct {
	policy      domainpolicy.InlineSuppressionPolicy
	byStatement map[int]*chunkInlineSuppressions
	orphaned    []report.RejectedSuppression
}

func resolveOrphanedSuppressions(chunks []*chunkInlineSuppressions, cfg domainpolicy.InlineSuppressionPolicy) []report.RejectedSuppression {
	if len(chunks) == 0 {
		return nil
	}
	var out []report.RejectedSuppression
	for _, chunk := range chunks {
		if chunk == nil || len(chunk.items) == 0 {
			continue
		}
		for _, item := range chunk.items {
			if item.rejection != nil {
				rejected := *item.rejection
				rejected.File = chunk.file
				out = append(out, rejected)
				continue
			}
			if item.directive == nil {
				continue
			}
			dir := *item.directive
			if _, ok := catalog.Lookup(dir.RuleID); !ok {
				out = append(out, report.RejectedSuppression{
					RuleID:  dir.RuleID,
					Status:  suppressionStatusUnknownRule,
					Message: suppressionMsgUnknownRule,
					File:    chunk.file,
					Line:    dir.Line,
				})
				continue
			}
			if !cfg.Enabled {
				out = append(out, report.RejectedSuppression{
					RuleID:  dir.RuleID,
					Status:  suppressionStatusDisabled,
					Message: suppressionMsgDisabled,
					File:    chunk.file,
					Line:    dir.Line,
				})
				continue
			}
			out = append(out, report.RejectedSuppression{
				RuleID:  dir.RuleID,
				Status:  suppressionStatusOrphaned,
				Message: suppressionMsgOrphaned,
				File:    chunk.file,
				Line:    dir.Line,
			})
		}
	}
	if len(out) > 1 && out[0].File == "" {
		sort.SliceStable(out, func(i, j int) bool {
			return out[i].Line < out[j].Line
		})
	}
	return out
}

func buildInlineSuppressionPlan(parsed ParsedSQL, cfg domainpolicy.InlineSuppressionPolicy) *inlineSuppressionPlan {
	var byStatement map[int]*chunkInlineSuppressions
	for i := range parsed.Statements {
		if parsed.Statements[i].inlineSuppressions == nil || len(parsed.Statements[i].inlineSuppressions.items) == 0 {
			continue
		}
		if byStatement == nil {
			byStatement = make(map[int]*chunkInlineSuppressions)
		}
		byStatement[i] = parsed.Statements[i].inlineSuppressions
	}
	orphaned := resolveOrphanedSuppressions(parsed.orphanedChunks, cfg)
	if len(byStatement) == 0 && len(orphaned) == 0 {
		return nil
	}
	return &inlineSuppressionPlan{
		policy:      cfg,
		byStatement: byStatement,
		orphaned:    orphaned,
	}
}

// parseLeadingInlineSuppressions scans ONLY leading whitespace and comments
// before the first non-comment SQL token in chunk.SQL. Comments inside string
// literals, quoted identifiers, block comments, or a statement body are never
// scanned.
func parseLeadingInlineSuppressions(chunk statementChunk, dialect spec.Dialect) *chunkInlineSuppressions {
	src := chunk.SQL
	line := chunk.Line
	if line <= 0 {
		line = 1
	}

	var items []parsedInlineItem
	for i := 0; i < len(src); {
		switch {
		case src[i] == ' ' || src[i] == '\t' || src[i] == '\r':
			i++
		case src[i] == '\n':
			line++
			i++
		case startsLineComment(src, i, dialect):
			commentLine := line
			start := i + 2
			end := start
			for end < len(src) && src[end] != '\n' {
				end++
			}
			body := strings.TrimSuffix(src[start:end], "\r")
			if parsedItems, ok := parseInlineSuppressionComment(body, commentLine); ok {
				items = append(items, parsedItems...)
			}
			i = end
		case src[i] == '#' && dialect != spec.DialectPostgreSQL:
			// Regular MySQL/TiDB hash comment: skip without breaking attachment.
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case i+1 < len(src) && src[i] == '/' && src[i+1] == '*':
			// Executable MySQL/TiDB feature comments begin SQL execution.
			if isExecutableBlockComment(src, i, dialect) {
				i = len(src)
				break
			}
			nextIdx, nextLine, closed := skipLeadingBlockComment(src, i, line, dialect)
			if !closed {
				i = len(src)
				break
			}
			i = nextIdx
			line = nextLine
		default:
			// First non-comment SQL token reached; stop scanning leading trivia.
			i = len(src)
		}
	}

	if len(items) == 0 {
		return nil
	}
	return &chunkInlineSuppressions{file: chunk.File, items: items}
}

func isExecutableBlockComment(src string, i int, dialect spec.Dialect) bool {
	if dialect == spec.DialectPostgreSQL {
		return false
	}
	if i+2 < len(src) && src[i+2] == '!' {
		return true
	}
	if i+3 < len(src) && (src[i+2] == 'T' || src[i+2] == 't') && src[i+3] == '!' {
		return true
	}
	return false
}

func skipLeadingBlockComment(src string, start int, line int, dialect spec.Dialect) (int, int, bool) {
	depth := 1
	i := start + 2
	for i < len(src) && depth > 0 {
		switch {
		case src[i] == '\n':
			line++
			i++
		case dialect == spec.DialectPostgreSQL && i+1 < len(src) && src[i] == '/' && src[i+1] == '*':
			depth++
			i += 2
		case i+1 < len(src) && src[i] == '*' && src[i+1] == '/':
			depth--
			i += 2
		default:
			i++
		}
	}
	return i, line, depth == 0
}

func parseInlineSuppressionComment(body string, line int) ([]parsedInlineItem, bool) {
	trimmed := strings.TrimLeft(body, " \t")
	if len(trimmed) < len(inlineSuppressionKeyword) || !strings.EqualFold(trimmed[:len(inlineSuppressionKeyword)], inlineSuppressionKeyword) {
		return nil, false
	}
	if len(trimmed) > len(inlineSuppressionKeyword) && isDirectiveWordByte(trimmed[len(inlineSuppressionKeyword)]) {
		return nil, false
	}

	rest := trimmed[len(inlineSuppressionKeyword):]
	if rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return invalidSyntaxItem(line), true
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return invalidSyntaxItem(line), true
	}

	pos := 0
	var ruleIDs []string
	foundReason := false
	for pos < len(rest) {
		pos = skipHorizontalSpace(rest, pos)
		if pos >= len(rest) {
			break
		}
		if strings.HasPrefix(rest[pos:], "reason=") {
			foundReason = true
			break
		}
		if rest[pos] == ',' {
			return invalidSyntaxItem(line), true
		}

		start := pos
		for pos < len(rest) && rest[pos] != ' ' && rest[pos] != '\t' && rest[pos] != ',' {
			pos++
		}
		token := rest[start:pos]
		if !isValidInlineRuleIDToken(token) {
			return invalidSyntaxItem(line), true
		}
		ruleIDs = append(ruleIDs, token)

		pos = skipHorizontalSpace(rest, pos)
		if pos < len(rest) && rest[pos] == ',' {
			pos++
			pos = skipHorizontalSpace(rest, pos)
			if pos >= len(rest) || rest[pos] == ',' || strings.HasPrefix(rest[pos:], "reason=") {
				return invalidSyntaxItem(line), true
			}
		}
	}

	if !foundReason || len(ruleIDs) == 0 {
		return invalidSyntaxItem(line), true
	}

	reason, ok := parseInlineSuppressionReason(rest[pos+len("reason="):])
	if !ok {
		return invalidSyntaxItem(line), true
	}

	items := make([]parsedInlineItem, 0, len(ruleIDs))
	for _, ruleID := range ruleIDs {
		dir := inlineSuppressionDirective{
			RuleID: ruleID,
			Reason: reason,
			Line:   line,
		}
		items = append(items, parsedInlineItem{directive: &dir})
	}
	return items, true
}

func parseInlineSuppressionReason(raw string) (string, bool) {
	if raw == "" || raw[0] != '"' {
		return "", false
	}

	var b strings.Builder
	closed := false
	pos := 1
	for pos < len(raw) {
		ch := raw[pos]
		if ch == '\\' {
			if pos+1 >= len(raw) {
				return "", false
			}
			next := raw[pos+1]
			if next != '"' && next != '\\' {
				return "", false
			}
			b.WriteByte(next)
			pos += 2
			continue
		}
		if ch == '"' {
			closed = true
			pos++
			break
		}
		b.WriteByte(ch)
		pos++
	}
	if !closed {
		return "", false
	}
	if strings.TrimSpace(raw[pos:]) != "" {
		return "", false
	}

	reason := strings.TrimSpace(b.String())
	if reason == "" || !utf8.ValidString(reason) || strings.ContainsAny(reason, "\x00\r\n") {
		return "", false
	}
	if utf8.RuneCountInString(reason) > inlineSuppressionMaxReasonRunes {
		return "", false
	}
	return reason, true
}

func invalidSyntaxItem(line int) []parsedInlineItem {
	rej := report.RejectedSuppression{
		Status:  suppressionStatusInvalidSyntax,
		Message: suppressionMsgInvalidSyntax,
		Line:    line,
	}
	return []parsedInlineItem{{rejection: &rej}}
}

func skipHorizontalSpace(s string, pos int) int {
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	return pos
}

func isDirectiveWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func isValidInlineRuleIDToken(token string) bool {
	if token == "" || len(token) > inlineSuppressionMaxRuleIDLen {
		return false
	}
	if strings.EqualFold(token, "all") {
		return false
	}
	if token[0] == '.' || token[len(token)-1] == '.' {
		return false
	}
	prevDot := false
	for i := 0; i < len(token); i++ {
		c := token[i]
		if c == '.' {
			if prevDot {
				return false
			}
			prevDot = true
			continue
		}
		prevDot = false
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// applyInlineSuppressions applies fail-closed inline suppression directives to
// statement-level Findings only. It never touches EvidenceGaps, Coverage,
// Unsupported, Diagnostics, or GlobalFindings.
func applyInlineSuppressions(statementResults []report.StatementResult, plan *inlineSuppressionPlan) {
	if plan == nil || len(plan.byStatement) == 0 {
		return
	}

	for idx := range statementResults {
		chunk := plan.byStatement[idx]
		if chunk == nil || len(chunk.items) == 0 {
			continue
		}

		var (
			validDirectives []inlineSuppressionDirective
			byRule          = make(map[string]inlineSuppressionDirective)
			rejections      []report.RejectedSuppression
		)

		for _, item := range chunk.items {
			if item.rejection != nil {
				rejections = append(rejections, *item.rejection)
				continue
			}
			if item.directive == nil {
				continue
			}
			dir := *item.directive
			if _, ok := catalog.Lookup(dir.RuleID); !ok {
				rejections = append(rejections, report.RejectedSuppression{
					RuleID:  dir.RuleID,
					Status:  suppressionStatusUnknownRule,
					Message: suppressionMsgUnknownRule,
					Line:    dir.Line,
				})
				continue
			}
			// Deterministic first-wins when the same rule ID appears multiple times on one statement.
			if _, seen := byRule[dir.RuleID]; seen {
				continue
			}
			byRule[dir.RuleID] = dir
			validDirectives = append(validDirectives, dir)
		}

		if !plan.policy.Enabled {
			for _, dir := range validDirectives {
				rejections = append(rejections, report.RejectedSuppression{
					RuleID:  dir.RuleID,
					Status:  suppressionStatusDisabled,
					Message: suppressionMsgDisabled,
					Line:    dir.Line,
				})
			}
			if len(rejections) > 0 {
				sort.SliceStable(rejections, func(i, j int) bool {
					return rejections[i].Line < rejections[j].Line
				})
				for i := range rejections {
					rejections[i].File = chunk.file
				}
				statementResults[idx].RejectedSuppressions = rejections
			}
			continue
		}

		if len(byRule) > 0 && len(statementResults[idx].Findings) > 0 {
			remaining := make([]rule.Finding, 0, len(statementResults[idx].Findings))
			var suppressed []report.SuppressedFinding
			blockerRejected := make(map[string]bool)

			for _, finding := range statementResults[idx].Findings {
				dir, matched := byRule[finding.RuleID]
				if !matched {
					remaining = append(remaining, finding)
					continue
				}
				if finding.Level == rule.LevelBlocker && !plan.policy.AllowBlocker {
					remaining = append(remaining, finding)
					if !blockerRejected[dir.RuleID] {
						blockerRejected[dir.RuleID] = true
						rejections = append(rejections, report.RejectedSuppression{
							RuleID:  dir.RuleID,
							Status:  suppressionStatusBlockerDisallowed,
							Message: suppressionMsgBlockerDisallowed,
							Line:    dir.Line,
						})
					}
					continue
				}
				suppressed = append(suppressed, report.SuppressedFinding{
					RuleID:  finding.RuleID,
					Level:   finding.Level,
					Message: finding.Message,
					Reason:  dir.Reason,
					File:    chunk.file,
					Line:    dir.Line,
				})
			}

			if len(remaining) == 0 {
				statementResults[idx].Findings = nil
			} else {
				statementResults[idx].Findings = remaining
			}
			if len(suppressed) > 0 {
				statementResults[idx].SuppressedFindings = suppressed
			}
		}

		if len(rejections) > 0 {
			sort.SliceStable(rejections, func(i, j int) bool {
				return rejections[i].Line < rejections[j].Line
			})
			for i := range rejections {
				rejections[i].File = chunk.file
			}
			statementResults[idx].RejectedSuppressions = rejections
		}
	}
}
