// Package audit orchestrates audit use cases at the application layer.
package audit

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
)

// MigrationFormat selects how migration-runner framing directives are projected
// before SQL statement splitting.
type MigrationFormat string

const (
	// MigrationFormatAuto detects top-level Goose or dbmate directives
	// automatically and falls back to plain SQL when none are present.
	MigrationFormatAuto MigrationFormat = "auto"
	// MigrationFormatNone disables migration directive projection and treats
	// all comments as ordinary SQL comments.
	MigrationFormatNone MigrationFormat = "none"
	// MigrationFormatGoose requires valid pressly/goose SQL migration framing.
	MigrationFormatGoose MigrationFormat = "goose"
	// MigrationFormatDbmate requires valid amacneil/dbmate SQL migration framing.
	MigrationFormatDbmate MigrationFormat = "dbmate"
)

var (
	// ErrInvalidMigrationFormat rejects an unknown migration_format token.
	ErrInvalidMigrationFormat = errors.New("audit migration_format must be auto, none, goose, or dbmate")
	// ErrMalformedMigrationDirective indicates migration framing directives are
	// unbalanced, out of order, unrecognized, mixed across formats, or preceded
	// by executable SQL before the Up section.
	ErrMalformedMigrationDirective = errors.New("malformed migration directive")
)

// ParseMigrationFormat validates a caller-supplied migration format token
// against the closed vocabulary. Empty string resolves to MigrationFormatAuto.
func ParseMigrationFormat(raw string) (MigrationFormat, error) {
	return normalizeMigrationFormat(MigrationFormat(raw))
}

func normalizeMigrationFormat(format MigrationFormat) (MigrationFormat, error) {
	switch format {
	case "", MigrationFormatAuto:
		return MigrationFormatAuto, nil
	case MigrationFormatNone, MigrationFormatGoose, MigrationFormatDbmate:
		return format, nil
	default:
		return "", ErrInvalidMigrationFormat
	}
}

// statementSpan bounds a projected byte interval [Start, End) produced by
// -- +goose StatementBegin ... -- +goose StatementEnd inside the Up section.
// Outer semicolon splitting is suppressed inside the span and flushed at End.
type statementSpan struct {
	Start int
	End   int
}

type projectedMigration struct {
	Format         MigrationFormat
	SQL            string
	StatementSpans []statementSpan
}

type migrationLineSlice struct {
	start      int // inclusive byte offset of line start
	contentEnd int // exclusive byte offset before trailing \r or \n
	end        int // exclusive byte offset after \n (or len(sql) at EOF)
	lineNo     int // 1-based physical line number
	topLevel   bool
}

// projectMigrationSource projects Goose or dbmate Up-section SQL while
// replacing prelude comments, directive lines, and Down-section lines with
// same-width ASCII spaces (' ') and preserving every '\r' and '\n' byte offset.
func projectMigrationSource(sql string, dialect spec.Dialect, requested MigrationFormat) (projectedMigration, error) {
	mode, err := normalizeMigrationFormat(requested)
	if err != nil {
		return projectedMigration{}, err
	}
	if mode == MigrationFormatNone {
		return projectedMigration{Format: MigrationFormatNone, SQL: sql}, nil
	}

	lines := scanTopLevelLines(sql, dialect)

	var sawGoose, sawDbmate bool
	for _, ln := range lines {
		if !ln.topLevel {
			continue
		}
		text := sql[ln.start:ln.contentEnd]
		if _, ok := classifyGooseDirectiveLine(text); ok {
			sawGoose = true
		}
		if _, ok := classifyDbmateDirectiveLine(text); ok {
			sawDbmate = true
		}
	}

	if sawGoose && sawDbmate {
		return projectedMigration{}, fmt.Errorf("%w: mixed goose and dbmate directives in one input", ErrMalformedMigrationDirective)
	}

	effective := mode
	if mode == MigrationFormatAuto {
		switch {
		case sawGoose:
			effective = MigrationFormatGoose
		case sawDbmate:
			effective = MigrationFormatDbmate
		default:
			return projectedMigration{Format: MigrationFormatNone, SQL: sql}, nil
		}
	} else {
		if mode == MigrationFormatGoose && sawDbmate {
			return projectedMigration{}, fmt.Errorf("%w: dbmate directive encountered under goose format", ErrMalformedMigrationDirective)
		}
		if mode == MigrationFormatDbmate && sawGoose {
			return projectedMigration{}, fmt.Errorf("%w: goose directive encountered under dbmate format", ErrMalformedMigrationDirective)
		}
	}

	buf := []byte(sql)
	maskRange := func(start, end int) {
		for i := start; i < end; i++ {
			if buf[i] != '\n' && buf[i] != '\r' {
				buf[i] = ' '
			}
		}
	}
	maskLine := func(ln migrationLineSlice) {
		maskRange(ln.start, ln.contentEnd)
	}

	switch effective {
	case MigrationFormatGoose:
		return projectGooseMigration(sql, buf, lines, dialect, maskLine, maskRange)
	case MigrationFormatDbmate:
		return projectDbmateMigration(sql, buf, lines, dialect, maskLine, maskRange)
	default:
		return projectedMigration{Format: MigrationFormatNone, SQL: sql}, nil
	}
}

func projectGooseMigration(
	sql string,
	buf []byte,
	lines []migrationLineSlice,
	dialect spec.Dialect,
	maskLine func(migrationLineSlice),
	maskRange func(int, int),
) (projectedMigration, error) {
	const (
		secPrelude = iota
		secUp
		secDown
	)
	section := secPrelude
	hasUp := false
	inStmtBlock := false
	stmtBlockStart := 0
	stmtBlockLine := 0
	var spans []statementSpan

	for _, ln := range lines {
		if ln.topLevel {
			if subcmd, ok := classifyGooseDirectiveLine(sql[ln.start:ln.contentEnd]); ok {
				fields := strings.Fields(strings.ToLower(subcmd))
				head := ""
				if len(fields) > 0 {
					head = fields[0]
				}
				switch {
				case head == "up" && len(fields) == 1:
					if hasUp || section != secPrelude {
						return projectedMigration{}, fmt.Errorf("%w at line %d: duplicate or out-of-order +goose Up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					if badLine, hasExec := preludeExecutableSQLLine(string(buf[:ln.start]), dialect); hasExec {
						return projectedMigration{}, fmt.Errorf("%w at line %d: executable SQL before +goose Up", ErrMalformedMigrationDirective, badLine)
					}
					hasUp = true
					section = secUp
					maskRange(0, ln.contentEnd)
					continue

				case head == "down" && len(fields) == 1:
					if section != secUp {
						return projectedMigration{}, fmt.Errorf("%w at line %d: +goose Down without active +goose Up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					if inStmtBlock {
						return projectedMigration{}, fmt.Errorf("%w at line %d: unclosed +goose StatementBegin (opened at line %d) before +goose Down", ErrMalformedMigrationDirective, ln.lineNo, stmtBlockLine)
					}
					section = secDown
					maskLine(ln)
					continue

				case head == "statementbegin" && len(fields) == 1:
					if section == secPrelude {
						return projectedMigration{}, fmt.Errorf("%w at line %d: +goose StatementBegin before +goose Up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					if inStmtBlock {
						return projectedMigration{}, fmt.Errorf("%w at line %d: nested +goose StatementBegin", ErrMalformedMigrationDirective, ln.lineNo)
					}
					inStmtBlock = true
					stmtBlockStart = ln.end
					stmtBlockLine = ln.lineNo
					maskLine(ln)
					continue

				case head == "statementend" && len(fields) == 1:
					if section == secPrelude {
						return projectedMigration{}, fmt.Errorf("%w at line %d: +goose StatementEnd before +goose Up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					if !inStmtBlock {
						return projectedMigration{}, fmt.Errorf("%w at line %d: unmatched +goose StatementEnd", ErrMalformedMigrationDirective, ln.lineNo)
					}
					inStmtBlock = false
					if section == secUp {
						spans = append(spans, statementSpan{Start: stmtBlockStart, End: ln.start})
					}
					maskLine(ln)
					continue

				case head == "no" && len(fields) == 2 && fields[1] == "transaction":
					maskLine(ln)
					continue

				case head == "envsub" && len(fields) == 2 && (fields[1] == "on" || fields[1] == "off"):
					// Never read os.Getenv or expand environment variables.
					maskLine(ln)
					continue

				default:
					return projectedMigration{}, fmt.Errorf("%w at line %d: unrecognized +goose directive", ErrMalformedMigrationDirective, ln.lineNo)
				}
			}
		}

		if section == secDown {
			maskLine(ln)
		}
	}

	if !hasUp {
		return projectedMigration{}, fmt.Errorf("%w: missing +goose Up directive", ErrMalformedMigrationDirective)
	}
	if inStmtBlock {
		return projectedMigration{}, fmt.Errorf("%w: unclosed +goose StatementBegin (opened at line %d)", ErrMalformedMigrationDirective, stmtBlockLine)
	}

	return projectedMigration{
		Format:         MigrationFormatGoose,
		SQL:            string(buf),
		StatementSpans: spans,
	}, nil
}

func projectDbmateMigration(
	sql string,
	buf []byte,
	lines []migrationLineSlice,
	dialect spec.Dialect,
	maskLine func(migrationLineSlice),
	maskRange func(int, int),
) (projectedMigration, error) {
	const (
		secPrelude = iota
		secUp
		secDown
	)
	section := secPrelude
	hasUp := false

	for _, ln := range lines {
		if ln.topLevel {
			if subcmd, ok := classifyDbmateDirectiveLine(sql[ln.start:ln.contentEnd]); ok {
				fields := strings.Fields(subcmd)
				head := ""
				if len(fields) > 0 {
					head = fields[0]
				}
				switch head {
				case "up":
					if err := validateDbmateOptions(fields[1:], ln.lineNo); err != nil {
						return projectedMigration{}, err
					}
					if hasUp || section != secPrelude {
						return projectedMigration{}, fmt.Errorf("%w at line %d: duplicate or out-of-order migrate:up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					if badLine, hasExec := preludeExecutableSQLLine(string(buf[:ln.start]), dialect); hasExec {
						return projectedMigration{}, fmt.Errorf("%w at line %d: executable SQL before migrate:up", ErrMalformedMigrationDirective, badLine)
					}
					hasUp = true
					section = secUp
					maskRange(0, ln.contentEnd)
					continue

				case "down":
					if err := validateDbmateOptions(fields[1:], ln.lineNo); err != nil {
						return projectedMigration{}, err
					}
					if section != secUp {
						return projectedMigration{}, fmt.Errorf("%w at line %d: migrate:down without active migrate:up", ErrMalformedMigrationDirective, ln.lineNo)
					}
					section = secDown
					maskLine(ln)
					continue

				default:
					return projectedMigration{}, fmt.Errorf("%w at line %d: unrecognized migrate directive", ErrMalformedMigrationDirective, ln.lineNo)
				}
			}
		}

		if section == secDown {
			maskLine(ln)
		}
	}

	if !hasUp {
		return projectedMigration{}, fmt.Errorf("%w: missing migrate:up directive", ErrMalformedMigrationDirective)
	}

	return projectedMigration{
		Format: MigrationFormatDbmate,
		SQL:    string(buf),
	}, nil
}

func validateDbmateOptions(opts []string, lineNo int) error {
	for _, opt := range opts {
		switch opt {
		case "transaction:true", "transaction:false":
		default:
			return fmt.Errorf("%w at line %d: unsupported dbmate option", ErrMalformedMigrationDirective, lineNo)
		}
	}
	return nil
}

func classifyGooseDirectiveLine(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "--") {
		return "", false
	}
	afterDash := strings.TrimLeft(trimmed[2:], " \t")
	const prefix = "+goose"
	if len(afterDash) < len(prefix) || !strings.EqualFold(afterDash[:len(prefix)], prefix) {
		return "", false
	}
	rest := afterDash[len(prefix):]
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", false
	}
	return strings.TrimSpace(rest), true
}

func classifyDbmateDirectiveLine(line string) (string, bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "--") {
		return "", false
	}
	afterDash := strings.TrimLeft(trimmed[2:], " \t")
	const prefix = "migrate:"
	if len(afterDash) < len(prefix) || !strings.EqualFold(afterDash[:len(prefix)], prefix) {
		return "", false
	}
	afterColon := afterDash[len(prefix):]
	trimmedAfterColon := strings.TrimSpace(afterColon)
	if trimmedAfterColon == "" {
		return "", true
	}
	// Require the subcommand token to immediately follow "migrate:" without
	// intervening spaces so English prose comments like "-- migrate: legacy rows"
	// are not misclassified under auto detection.
	if !isDirectiveWordByte(afterColon[0]) {
		return "", false
	}
	return trimmedAfterColon, true
}

// scanTopLevelLines indexes every physical line in sql and marks topLevel=true
// iff the line starts in normal top-level SQL lexical state (outside string
// literals, quoted identifiers, /* ... */ block comments, and PostgreSQL
// dollar-quoted bodies).
func scanTopLevelLines(sql string, dialect spec.Dialect) []migrationLineSlice {
	lines := make([]migrationLineSlice, 0, strings.Count(sql, "\n")+1)
	state := scanNormal
	blockDepth := 0
	dollarQuote := ""
	quoteBackslashEscapes := false

	lineStart := 0
	lineNo := 1
	lineTopLevel := true

	for i := 0; i < len(sql); {
		if sql[i] == '\n' {
			contentEnd := i
			if contentEnd > lineStart && sql[contentEnd-1] == '\r' {
				contentEnd--
			}
			lines = append(lines, migrationLineSlice{
				start:      lineStart,
				contentEnd: contentEnd,
				end:        i + 1,
				lineNo:     lineNo,
				topLevel:   lineTopLevel,
			})
			i++
			lineStart = i
			lineNo++
			lineTopLevel = (state == scanNormal)
			continue
		}

		switch state {
		case scanNormal:
			switch {
			case sql[i] == '\'':
				state = scanSingleQuote
				quoteBackslashEscapes = dialect != spec.DialectPostgreSQL || isPostgreSQLEscapeString(sql, i)
				i++
			case sql[i] == '"':
				state = scanDoubleQuote
				i++
			case sql[i] == '`' && dialect != spec.DialectPostgreSQL:
				state = scanBacktick
				i++
			case startsLineComment(sql, i, dialect):
				for i < len(sql) && sql[i] != '\n' {
					i++
				}
			case sql[i] == '#' && isMySQLFamilyDialect(dialect):
				for i < len(sql) && sql[i] != '\n' {
					i++
				}
			case i+1 < len(sql) && sql[i:i+2] == "/*":
				state = scanBlockComment
				blockDepth = 1
				i += 2
			case dialect == spec.DialectPostgreSQL && sql[i] == '$':
				if delimiter := dollarQuoteDelimiter(sql, i); delimiter != "" {
					state = scanDollarQuote
					dollarQuote = delimiter
					i += len(delimiter)
				} else {
					i++
				}
			default:
				i++
			}

		case scanSingleQuote:
			if quoteBackslashEscapes && sql[i] == '\\' && i+1 < len(sql) && sql[i+1] != '\n' {
				i += 2
				continue
			}
			if sql[i] == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i += 2
					continue
				}
				state = scanNormal
			}
			i++

		case scanDoubleQuote:
			if isMySQLFamilyDialect(dialect) && sql[i] == '\\' && i+1 < len(sql) && sql[i+1] != '\n' {
				i += 2
				continue
			}
			if sql[i] == '"' {
				if i+1 < len(sql) && sql[i+1] == '"' {
					i += 2
					continue
				}
				state = scanNormal
			}
			i++

		case scanBacktick:
			if dialect == spec.DialectClickHouse && sql[i] == '\\' && i+1 < len(sql) && sql[i+1] != '\n' {
				i += 2
				continue
			}
			if sql[i] == '`' {
				if i+1 < len(sql) && sql[i+1] == '`' {
					i += 2
					continue
				}
				state = scanNormal
			}
			i++

		case scanBlockComment:
			switch {
			case dialect == spec.DialectPostgreSQL && i+1 < len(sql) && sql[i:i+2] == "/*":
				blockDepth++
				i += 2
			case i+1 < len(sql) && sql[i:i+2] == "*/":
				blockDepth--
				i += 2
				if blockDepth == 0 {
					state = scanNormal
				}
			default:
				i++
			}

		case scanDollarQuote:
			if strings.HasPrefix(sql[i:], dollarQuote) {
				state = scanNormal
				i += len(dollarQuote)
			} else {
				i++
			}
		}
	}

	if lineStart <= len(sql) {
		contentEnd := len(sql)
		if contentEnd > lineStart && sql[contentEnd-1] == '\r' {
			contentEnd--
		}
		lines = append(lines, migrationLineSlice{
			start:      lineStart,
			contentEnd: contentEnd,
			end:        len(sql),
			lineNo:     lineNo,
			topLevel:   lineTopLevel,
		})
	}
	return lines
}

// preludeExecutableSQLLine reports the 1-based line number of the first
// non-comment SQL token (including MySQL/TiDB executable block comments or
// unclosed block comments) in prelude text preceding Up.
func preludeExecutableSQLLine(prelude string, dialect spec.Dialect) (int, bool) {
	line := 1
	for i := 0; i < len(prelude); {
		switch {
		case prelude[i] == '\n':
			line++
			i++
		case prelude[i] == ' ' || prelude[i] == '\t' || prelude[i] == '\r':
			i++
		case startsLineComment(prelude, i, dialect):
			for i < len(prelude) && prelude[i] != '\n' {
				i++
			}
		case prelude[i] == '#' && isMySQLFamilyDialect(dialect):
			for i < len(prelude) && prelude[i] != '\n' {
				i++
			}
		case i+1 < len(prelude) && prelude[i] == '/' && prelude[i+1] == '*':
			if isExecutableBlockComment(prelude, i, dialect) {
				return line, true
			}
			nextIdx, nextLine, closed := skipLeadingBlockComment(prelude, i, line, dialect)
			if !closed {
				return line, true
			}
			i = nextIdx
			line = nextLine
		default:
			return line, true
		}
	}
	return 0, false
}

// chunkIsClosedCommentsOnly reports whether src contains exclusively
// whitespace and properly closed non-executable comments. Unclosed /* block
// comments and MySQL/TiDB /*! or /*T! executable comments return false so
// dialect parsers still handle them.
func chunkIsClosedCommentsOnly(src string, dialect spec.Dialect) bool {
	_, hasExec := preludeExecutableSQLLine(src, dialect)
	return !hasExec
}
