// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

type statementChunk struct {
	File   string
	SQL    string
	Line   int
	Column int
}

const (
	scanNormal = iota
	scanSingleQuote
	scanDoubleQuote
	scanBacktick
	scanLineComment
	scanBlockComment
	scanDollarQuote
)

func splitSQLStatements(scanText string, dialect spec.Dialect) []statementChunk {
	return splitSQLStatementsWithSpans(scanText, dialect, nil)
}

func splitSQLStatementsWithSpans(scanText string, dialect spec.Dialect, spans []statementSpan) []statementChunk {
	chunks := make([]statementChunk, 0)
	delim := ";"
	var blanked []byte // allocated only for MySQL client input with real directives
	pos := sourceCursor{line: 1, column: 1}
	appendChunk := func(start, end int) {
		raw := scanText[start:end]
		if blanked != nil {
			raw = string(blanked[start:end])
		}
		trimmed := strings.TrimLeftFunc(raw, unicode.IsSpace)
		if statement := strings.TrimSpace(trimmed); statement != "" {
			pos.advance(scanText, start+len(raw)-len(trimmed))
			chunks = append(chunks, statementChunk{SQL: statement, Line: pos.line, Column: pos.column})
		}
	}

	state, start, blockDepth := scanNormal, 0, 0
	spanIdx := 0
	dollarQuote := ""
	quoteBackslashEscapes := false
	parenDepth := 0
	routineDepth := -1        // -1 = not inside a routine body
	endSuppressed := false    // an END's optional closing keyword pushes nothing
	memberStart := false      // next word begins a routine member — compound keywords only open there
	exprCase := 0             // open mid-member CASE expressions — their END pairs inside the member
	lastInitial := false      // previous word was member-initial — a ':' after it marks a label
	chunkHasRoutineHead := -1 // -1 unknown, 0 no, 1 yes
	resetChunkState := func() {
		chunkHasRoutineHead = -1
		parenDepth = 0
		routineDepth = -1
		endSuppressed = false
		memberStart, exprCase, lastInitial = false, 0, false
	}
	isWordByte := func(c byte) bool {
		// '$' is deliberately not a word byte: no SQL keyword contains it,
		// and treating it as one would swallow a `$$` client terminator
		// into the preceding word (`END$$` → "end$$", never matching "end"
		// or the delimiter) (T27/#106).
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	isRoutineCreatePrefix := func(upto int) bool {
		if chunkHasRoutineHead >= 0 {
			return chunkHasRoutineHead == 1
		}
		// Decide once per chunk: the authored prefix up to this point is a
		// stored-routine CREATE when its first word is CREATE and it names
		// PROCEDURE or FUNCTION. Only meaningful at parenDepth 0 — inside
		// the parameter/option lists words like FUNCTION never arm it.
		// T29 adds TRIGGER and T30 EVENT under CREATE; ALTER arms only for
		// EVENT — ALTER EVENT ... DO BEGIN…END is the sole ALTER form whose
		// clause introduces a compound body (T30/#109).
		prefix := scanText[start:upto]
		if blanked != nil {
			prefix = string(blanked[start:upto])
		}
		word, words := "", 0
		firstWord, hasRoutineKind, hasEventKind := "", false, false
		for i := 0; i < len(prefix); {
			c := prefix[i]
			switch {
			case isWordByte(c):
				j := i
				for j < len(prefix) && isWordByte(prefix[j]) {
					j++
				}
				word = strings.ToLower(prefix[i:j])
				if words == 0 {
					firstWord = word
					if word != "create" && word != "alter" {
						chunkHasRoutineHead = 0
						return false
					}
				}
				words++
				if word == "procedure" || word == "function" || word == "trigger" {
					hasRoutineKind = true
				}
				if word == "event" {
					hasEventKind = true
				}
				i = j
			case c == '\'' || c == '"' || c == '`':
				// quoted text cannot contribute keywords
				q := c
				i++
				for i < len(prefix) && prefix[i] != q {
					i++
				}
				i++
			case c == '-' && i+1 < len(prefix) && prefix[i+1] == '-' || c == '#':
				for i < len(prefix) && prefix[i] != '\n' {
					i++
				}
			case c == '/' && i+1 < len(prefix) && prefix[i+1] == '*':
				end := strings.Index(prefix[i+2:], "*/")
				if end < 0 {
					i = len(prefix)
				} else {
					i += 2 + end + 2
				}
			default:
				i++
			}
		}
		if words > 0 && ((firstWord == "create" && (hasRoutineKind || hasEventKind)) || (firstWord == "alter" && hasEventKind)) {
			chunkHasRoutineHead = 1
		} else {
			chunkHasRoutineHead = 0
		}
		return chunkHasRoutineHead == 1
	}

	for i := 0; i < len(scanText); {
		switch state {
		case scanNormal:
			if spanIdx < len(spans) && i >= spans[spanIdx].End {
				appendChunk(start, i)
				start = i
				spanIdx++
				resetChunkState()
				continue
			}
			if spanIdx < len(spans) && i == spans[spanIdx].Start && start < i {
				rawPrefix := scanText[start:i]
				if blanked != nil {
					rawPrefix = string(blanked[start:i])
				}
				if !chunkIsClosedCommentsOnly(rawPrefix, dialect) {
					appendChunk(start, i)
					start = i
					resetChunkState()
				}
			}
			inSpan := spanIdx < len(spans) && i >= spans[spanIdx].Start && i < spans[spanIdx].End
			if !inSpan && isMySQLFamilyDialect(dialect) && (i == 0 || scanText[i-1] == '\n') {
				if d, end := clientDelimiter(scanText, i); d != "" {
					if blanked == nil {
						blanked = []byte(scanText)
					}
					for j := i; j < end; j++ {
						blanked[j] = ' '
					}
					delim, i = d, end
					continue
				}
			}
			switch {
			case !inSpan && delim == ";" && scanText[i] == ';' && routineDepth <= 0:
				appendChunk(start, i+1)
				start = i + 1
				i++
				resetChunkState()
			case !inSpan && delim != ";" && strings.HasPrefix(scanText[i:], delim):
				// Non-";" terminators are client framing (DELIMITER //, $$,
				// …): they bound the statement but are never part of the SQL
				// handed to the parser (T27/#106).
				appendChunk(start, i)
				start = i + len(delim)
				i += len(delim)
				resetChunkState()
			case routineDepth > 0 && scanText[i] == ';':
				// Member boundary inside a routine body — the next word
				// is member-initial and any open case-expression ends.
				memberStart, exprCase, lastInitial = true, 0, false
				i++
			case scanText[i] == '\'':
				state = scanSingleQuote
				quoteBackslashEscapes = dialect != spec.DialectPostgreSQL || isPostgreSQLEscapeString(scanText, i)
				i++
			case scanText[i] == '"':
				state = scanDoubleQuote
				i++
			case scanText[i] == '`' && dialect != spec.DialectPostgreSQL:
				state = scanBacktick
				i++
			case startsLineComment(scanText, i, dialect):
				state = scanLineComment
				i += 2
			case scanText[i] == '#' && isMySQLFamilyDialect(dialect):
				state = scanLineComment
				i++
			case i+1 < len(scanText) && scanText[i:i+2] == "/*":
				state, blockDepth = scanBlockComment, 1
				i += 2
			case dialect == spec.DialectPostgreSQL && scanText[i] == '$':
				if delimiter := dollarQuoteDelimiter(scanText, i); delimiter != "" {
					state, dollarQuote = scanDollarQuote, delimiter
					i += len(delimiter)
				} else {
					i++
				}
			case routineDepth > 0 && scanText[i] == ':' && lastInitial:
				// Label prefix — the construct keyword after it still
				// sits in member-initial position (T28).
				memberStart, lastInitial = true, false
				i++
			case isMySQLFamilyDialect(dialect) && isWordByte(scanText[i]):
				j := i
				for j < len(scanText) && isWordByte(scanText[j]) {
					j++
				}
				word := strings.ToLower(scanText[i:j])
				if routineDepth > 0 {
					initial := memberStart
					memberStart = false
					switch {
					case word == "end" && exprCase > 0:
						exprCase--
					case word == "end":
						routineDepth--
						endSuppressed = true
					case endSuppressed:
						endSuppressed = false // END's optional closing keyword
					case initial && (word == "begin" || word == "if" || word == "case" || word == "loop" || word == "while" || word == "repeat"):
						routineDepth++
						if word == "begin" || word == "loop" || word == "repeat" {
							// These open the member list directly — the
							// word that follows sits member-initial too.
							memberStart = true
						}
					case word == "case" && !initial:
						exprCase++
					case (word == "then" || word == "else" || word == "do") && exprCase == 0:
						// Branch/loop connective — a member follows.
						memberStart = true
					}
					lastInitial = initial
				} else if word == "begin" && parenDepth == 0 && isRoutineCreatePrefix(i) {
					// The CREATE's compound body opens here; every BEGIN…END
					// and compound construct nests until the outer END —
					// semicolons inside are body separators, never outer
					// migration boundaries (T27/#106).
					routineDepth = 1
					memberStart = true // the body's first member follows
				}
				i = j
			case scanText[i] == '(':
				parenDepth++
				i++
			case scanText[i] == ')':
				if parenDepth > 0 {
					parenDepth--
				}
				i++
			default:
				i++
			}
		case scanSingleQuote:
			i = scanQuoted(scanText, i, '\'', quoteBackslashEscapes, &state)
		case scanDoubleQuote:
			i = scanQuoted(scanText, i, '"', isMySQLFamilyDialect(dialect), &state)
		case scanBacktick:
			i = scanQuoted(scanText, i, '`', true, &state)
		case scanLineComment:
			if scanText[i] == '\n' {
				state = scanNormal
			}
			i++
		case scanBlockComment:
			switch {
			case dialect == spec.DialectPostgreSQL && i+1 < len(scanText) && scanText[i:i+2] == "/*":
				blockDepth++
				i += 2
			case i+1 < len(scanText) && scanText[i:i+2] == "*/":
				blockDepth--
				i += 2
				if blockDepth == 0 {
					state = scanNormal
				}
			default:
				i++
			}
		case scanDollarQuote:
			if strings.HasPrefix(scanText[i:], dollarQuote) {
				state = scanNormal
				i += len(dollarQuote)
			} else {
				i++
			}
		}
	}
	appendChunk(start, len(scanText))
	return chunks
}

// Called only at a line start in normal lexical state, never inside SQL text.
func clientDelimiter(sql string, start int) (string, int) {
	const keyword = "delimiter"
	rest := strings.TrimLeft(sql[start:], " \t")
	if len(rest) <= len(keyword) || !strings.EqualFold(rest[:len(keyword)], keyword) || (rest[len(keyword)] != ' ' && rest[len(keyword)] != '\t') {
		return "", start
	}
	line, _, _ := strings.Cut(rest[len(keyword):], "\n")
	if fields := strings.Fields(line); len(fields) > 0 {
		return fields[0], len(sql) - len(rest) + len(keyword) + len(line)
	}
	return "", start
}

func isPostgreSQLEscapeString(sql string, quote int) bool {
	if quote == 0 || sql[quote-1] != 'E' && sql[quote-1] != 'e' {
		return false
	}
	if quote == 1 {
		return true
	}
	previous, _ := utf8.DecodeLastRuneInString(sql[:quote-1])
	return !isDollarTagPart(previous) && previous != '$'
}

func scanQuoted(sql string, i int, quote byte, backslashEscapes bool, state *int) int {
	if backslashEscapes && sql[i] == '\\' && i+1 < len(sql) {
		return i + 2
	}
	if sql[i] != quote {
		return i + 1
	}
	if i+1 < len(sql) && sql[i+1] == quote {
		return i + 2
	}
	*state = scanNormal
	return i + 1
}

func isMySQLFamilyDialect(dialect spec.Dialect) bool {
	return dialect == spec.DialectMySQL || dialect == spec.DialectTiDB
}

func startsLineComment(sql string, i int, dialect spec.Dialect) bool {
	if i+1 >= len(sql) || sql[i:i+2] != "--" {
		return false
	}
	return dialect == spec.DialectPostgreSQL || dialect == spec.DialectClickHouse || i+2 == len(sql) || sql[i+2] <= ' '
}

func dollarQuoteDelimiter(sql string, start int) string {
	if start+1 >= len(sql) {
		return ""
	}
	if start > 0 {
		previous, _ := utf8.DecodeLastRuneInString(sql[:start])
		if isDollarTagPart(previous) || previous == '$' {
			return ""
		}
	}
	if sql[start+1] == '$' {
		return "$$"
	}
	first, width := utf8.DecodeRuneInString(sql[start+1:])
	if !isDollarTagStart(first) {
		return ""
	}
	for i := start + 1 + width; i < len(sql); {
		if sql[i] == '$' {
			return sql[start : i+1]
		}
		char, width := utf8.DecodeRuneInString(sql[i:])
		if !isDollarTagPart(char) {
			return ""
		}
		i += width
	}
	return ""
}

func isDollarTagStart(char rune) bool {
	return char == '_' || unicode.IsLetter(char)
}

func isDollarTagPart(char rune) bool {
	return isDollarTagStart(char) || char >= '0' && char <= '9'
}

type sourceCursor struct{ offset, line, column int }

func (p *sourceCursor) advance(source string, offset int) {
	for ; p.offset < offset && p.offset < len(source); p.offset++ {
		if source[p.offset] == '\n' {
			p.line, p.column = p.line+1, 1
		} else {
			p.column++
		}
	}
}

func lineColumnAt(source string, offset int) (int, int) {
	pos := sourceCursor{line: 1, column: 1}
	pos.advance(source, offset)
	return pos.line, pos.column
}
