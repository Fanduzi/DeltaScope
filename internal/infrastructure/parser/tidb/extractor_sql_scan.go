package tidbparser

import (
	"strings"
	"unicode"

	"github.com/Fanduzi/DeltaScope/internal/domain/spec"
	"github.com/pingcap/tidb/pkg/parser/ast"
)

// sqlBareWords returns the unquoted, uncommented word tokens of one SQL
// fragment — the parser adaptation layer's way to recover facts the PingCAP
// AST normalized away (CHECK vs CONSTRAINT spelling, an authored [NOT]
// ENFORCED clause) from the exact clause text the grammar consumed. Quoted
// identifiers and string literals contribute nothing; comments, including
// versioned /*! ... */ blocks, are skipped wholesale (their inner text is
// not trusted as a fact source). Input is guaranteed to have parsed, so
// unterminated constructs simply end the scan.
func sqlBareWords(text string) []string {
	words := make([]string, 0, 8)
	i, n := 0, len(text)
	for i < n {
		c := text[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			quote := c
			i++
			for i < n {
				if text[i] == '\\' && quote != '`' {
					i += 2
					continue
				}
				if text[i] == quote {
					if quote != '`' && i+1 < n && text[i+1] == quote {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
		case c == '-' && dashDashOpensComment(text, i):
			for i < n && text[i] != '\n' {
				i++
			}
		case c == '#':
			for i < n && text[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < n && text[i+1] == '*':
			i += 2
			for i+1 < n && (text[i] != '*' || text[i+1] != '/') {
				i++
			}
			if i+1 < n {
				i += 2
			}
		case isBareWordChar(c):
			start := i
			for i < n && isBareWordChar(text[i]) {
				i++
			}
			words = append(words, strings.ToLower(text[start:i]))
		default:
			i++
		}
	}
	return words
}

func isBareWordChar(c byte) bool {
	return c == '_' || c == '$' || ('0' <= c && c <= '9') || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// createTableOptionTail returns the CREATE TABLE tail in which table
// options may legally appear: after the qualified table name, and after the
// parenthesized element list when one exists. Restricting attribution to
// this tail keeps table and column names that happen to spell TTL members
// out of the source scan; an unalignable header answers empty text, which
// leaves source unproven rather than guessing from the whole statement.
func createTableOptionTail(rawSQL string) string {
	word, end, ok := nextBareWordAfterComments(rawSQL, 0)
	if !ok || word != "create" {
		return ""
	}
	pos := end
	for {
		word, end, ok = nextBareWordAfterComments(rawSQL, pos)
		if !ok {
			return ""
		}
		pos = end
		if word == "table" {
			break
		}
	}
	pos = skipSpaceAndCommentsOnly(rawSQL, pos)
	if word, end, ok = nextBareWordAfterComments(rawSQL, pos); ok && word == "if" {
		if word, end, ok = nextBareWordAfterComments(rawSQL, end); !ok || word != "not" {
			return ""
		}
		if word, end, ok = nextBareWordAfterComments(rawSQL, end); !ok || word != "exists" {
			return ""
		}
		pos = end
	}
	nameEnd, ok := consumeQualifiedSQLIdentifier(rawSQL, pos)
	if !ok {
		return ""
	}
	start := skipSpaceAndCommentsOnly(rawSQL, nameEnd)
	if start < len(rawSQL) && rawSQL[start] == '(' {
		closeIdx, ok := matchingParenClose(rawSQL, start)
		if !ok {
			return ""
		}
		start = closeIdx + 1
	}
	stop := len(rawSQL)
	depth := 0
	for i := start; i < len(rawSQL); {
		if next := skipCommentOrQuoted(rawSQL, i); next > i {
			i = next
			continue
		}
		switch {
		case rawSQL[i] == '(':
			depth++
			i++
		case rawSQL[i] == ')':
			if depth > 0 {
				depth--
			}
			i++
		case isBareWordChar(rawSQL[i]):
			wordStart := i
			for i < len(rawSQL) && isBareWordChar(rawSQL[i]) {
				i++
			}
			if depth == 0 && createTableTailBoundary(rawSQL, strings.ToLower(rawSQL[wordStart:i]), i) {
				stop = wordStart
				return rawSQL[start:stop]
			}
		default:
			i++
		}
	}
	return rawSQL[start:stop]
}

func createTableTailBoundary(text string, word string, end int) bool {
	switch word {
	case "partition", "as", "select", "ignore", "replace", "on", "duplicate", "for", "with":
		return true
	case "union":
		next := skipSpaceAndCommentsOnly(text, end)
		return next >= len(text) || (text[next] != '=' && text[next] != '(')
	default:
		return false
	}
}

// ttlClauseSource attributes one parsed TTL member to bare syntax or a
// /*T![ttl] ... */ feature comment. The shared AST loses that wrapper, so
// the clause's exact text is searched by member shape: `TTL=`/`REMOVE TTL`
// binding positions count, while identifiers that merely spell ttl,
// ttl_enable, or remove.ttl do not. Ordinary comments and quoted text never
// become executable syntax; mixed or missing attribution stays unproven.
func ttlClauseSource(clause string, member string) spec.TTLClauseSource {
	outside := ttlMemberPresent(clause, member)
	inside := false
	for _, body := range ttlFeatureCommentBodies(clause) {
		inside = ttlMemberPresent(body, member) || inside
	}
	switch {
	case outside && !inside:
		return spec.TTLClauseSourceNative
	case inside && !outside:
		return spec.TTLClauseSourceFeatureComment
	default:
		return spec.TTLClauseSourceUnproven
	}
}

func ttlFeatureCommentBodies(text string) []string {
	var bodies []string
	for i := 0; i < len(text); {
		if next := skipCommentOrQuoted(text, i); next > i {
			if text[i] == '/' && i+9 <= len(text) && strings.EqualFold(text[i:i+9], "/*T![ttl]") {
				bodyEnd := next
				if bodyEnd >= i+11 && text[bodyEnd-2:bodyEnd] == "*/" {
					bodyEnd -= 2
				}
				if bodyEnd >= i+9 {
					bodies = append(bodies, text[i+9:bodyEnd])
				}
			}
			i = next
			continue
		}
		i++
	}
	return bodies
}

func ttlMemberPresent(text string, member string) bool {
	for i := 0; i < len(text); {
		if next := skipCommentOrQuoted(text, i); next > i {
			i = next
			continue
		}
		if !isBareWordChar(text[i]) {
			i++
			continue
		}
		start := i
		for i < len(text) && isBareWordChar(text[i]) {
			i++
		}
		word := strings.ToLower(text[start:i])
		switch member {
		case "ttl":
			if word == "ttl" && ttlDefinitionMemberAt(text, i) {
				return true
			}
		case "ttl_enable", "ttl_job_interval":
			if word == member && ttlScalarMemberAt(text, i) {
				return true
			}
		case "remove_ttl":
			if word == "remove" {
				next, _, ok := nextBareWordAfterComments(text, i)
				if ok && next == "ttl" {
					return true
				}
			}
		}
	}
	return false
}

func ttlDefinitionMemberAt(text string, i int) bool {
	i = skipSpaceAndCommentsOnly(text, i)
	if i < len(text) && text[i] == '=' {
		i = skipSpaceAndCommentsOnly(text, i+1)
	}
	identifierEnd, ok := consumeQualifiedSQLIdentifier(text, i)
	if !ok {
		return false
	}
	i = skipSpaceAndCommentsOnly(text, identifierEnd)
	if i >= len(text) || text[i] != '+' {
		return false
	}
	word, _, ok := nextBareWordAfterComments(text, i+1)
	return ok && word == "interval"
}

func ttlScalarMemberAt(text string, i int) bool {
	i = skipSpaceAndCommentsOnly(text, i)
	if i < len(text) && text[i] == '=' {
		i = skipSpaceAndCommentsOnly(text, i+1)
	}
	return i < len(text) && (text[i] == '\'' || text[i] == '"')
}

func nextBareWordAfterComments(text string, i int) (word string, end int, ok bool) {
	i = skipSpaceAndCommentsOnly(text, i)
	if i >= len(text) || !isBareWordChar(text[i]) {
		return "", 0, false
	}
	start := i
	for i < len(text) && isBareWordChar(text[i]) {
		i++
	}
	return strings.ToLower(text[start:i]), i, true
}

func skipSpaceAndCommentsOnly(text string, i int) int {
	for i < len(text) {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if (c == '-' && dashDashOpensComment(text, i)) || c == '#' || (c == '/' && i+1 < len(text) && text[i+1] == '*') {
			i = skipCommentOrQuoted(text, i)
			continue
		}
		break
	}
	return i
}

func consumeQualifiedSQLIdentifier(text string, i int) (int, bool) {
	end, ok := consumeSQLIdentifier(text, i)
	if !ok {
		return i, false
	}
	for {
		next := skipSpaceAndCommentsOnly(text, end)
		if next >= len(text) || text[next] != '.' {
			return end, true
		}
		end, ok = consumeSQLIdentifier(text, next+1)
		if !ok {
			return i, false
		}
	}
}

func consumeSQLIdentifier(text string, i int) (int, bool) {
	i = skipSpaceAndCommentsOnly(text, i)
	if i >= len(text) {
		return i, false
	}
	if text[i] == '\'' || text[i] == '"' || text[i] == '`' {
		end := skipCommentOrQuoted(text, i)
		return end, end > i
	}
	if !isBareWordChar(text[i]) {
		return i, false
	}
	for i < len(text) && isBareWordChar(text[i]) {
		i++
	}
	return i, true
}

// checkSpellingForClause recovers whether one alter_check|drop_check
// action was authored as CHECK or as the generic CONSTRAINT alias: the
// spelling keyword is the word immediately after the action verb. The
// clause may still carry its ALTER TABLE <name> prefix (or be the whole
// raw statement when splitting could not align), so the answer is the
// first check|constraint word that directly follows an alter|drop verb —
// a table or constraint name spelled "check" elsewhere in the text is
// never preceded by a verb and cannot collide. Anything else answers ""
// — the spelling is then unproven, never guessed.
func checkSpellingForClause(clause string) string {
	words := sqlBareWords(clause)
	for i := 1; i < len(words); i++ {
		if words[i-1] != "alter" && words[i-1] != "drop" {
			continue
		}
		switch words[i] {
		case "check":
			return spec.CheckSpellingCheck
		case "constraint":
			return spec.CheckSpellingConstraint
		}
	}
	return ""
}

// clauseDeclaresEnforced reports whether the clause carries an authored
// [NOT] ENFORCED clause in binding position: a bare ENFORCED word must
// immediately follow the closing parenthesis of a CHECK(...) expression,
// optionally preceded by NOT. `enforced` is a legal non-reserved
// identifier — a word inside the CHECK expression, a column or constraint
// name, or a comment never declares the clause. Callers apply the answer
// at clause scope: a shared multi-member clause marks every declared
// member, which stays sound because an explicit clause refuses the whole
// statement on the one boundary where the fact matters (MySQL <8.0.16).
func clauseDeclaresEnforced(clause string) bool {
	i, n := 0, len(clause)
	for i < n {
		if next := skipCommentOrQuoted(clause, i); next > i {
			i = next
			continue
		}
		if !isBareWordChar(clause[i]) {
			i++
			continue
		}
		start := i
		for i < n && isBareWordChar(clause[i]) {
			i++
		}
		if strings.ToLower(clause[start:i]) != "check" {
			continue
		}
		open := skipSpaceAndComments(clause, i)
		if open >= n || clause[open] != '(' {
			continue
		}
		closeIdx, ok := matchingParenClose(clause, open)
		if !ok {
			return false
		}
		word, wordEnd, found := nextBareWordAfter(clause, closeIdx+1)
		if !found {
			continue
		}
		if word == "enforced" {
			return true
		}
		if word != "not" {
			continue
		}
		if word, _, found = nextBareWordAfter(clause, wordEnd); found && word == "enforced" {
			return true
		}
	}
	return false
}

// dashDashOpensComment reports whether the `--` at text[i] opens a MySQL
// line comment — only at end-of-input or when a whitespace/control
// character follows (the MySQL manual's comment syntax and the locked
// TiDB lexer's startWithDash rule). `v--1` is `v - -1`, never a comment,
// so the closing paren and an authored [NOT] ENFORCED clause after it
// still reach the attribution scan.
func dashDashOpensComment(text string, i int) bool {
	return i+1 < len(text) && text[i+1] == '-' &&
		(i+2 >= len(text) || unicode.IsSpace(rune(text[i+2])))
}

// skipCommentOrQuoted returns the index just past a comment or quoted
// section starting at i, or i itself when the position starts neither.
func skipCommentOrQuoted(text string, i int) int {
	n := len(text)
	switch text[i] {
	case '\'', '"', '`':
		quote := text[i]
		i++
		for i < n {
			if text[i] == '\\' && quote != '`' {
				i += 2
				continue
			}
			if text[i] == quote {
				if quote != '`' && i+1 < n && text[i+1] == quote {
					i += 2
					continue
				}
				return i + 1
			}
			i++
		}
		return i
	case '-':
		if dashDashOpensComment(text, i) {
			for i < n && text[i] != '\n' {
				i++
			}
			return i
		}
	case '#':
		for i < n && text[i] != '\n' {
			i++
		}
		return i
	case '/':
		if i+1 < n && text[i+1] == '*' {
			i += 2
			for i+1 < n && (text[i] != '*' || text[i+1] != '/') {
				i++
			}
			if i+1 < n {
				return i + 2
			}
			return n
		}
	}
	return i
}

// skipSpaceAndComments returns the first index at or after i that is
// neither whitespace nor comment text.
func skipSpaceAndComments(text string, i int) int {
	n := len(text)
	for i < n {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v' {
			i++
			continue
		}
		if next := skipCommentOrQuoted(text, i); next > i {
			i = next
			continue
		}
		break
	}
	return i
}

// matchingParenClose finds the ')' closing the '(' at open, skipping
// quoted and commented text. ok=false means the parens never balance.
func matchingParenClose(text string, open int) (int, bool) {
	depth := 0
	for i := open; i < len(text); i++ {
		if next := skipCommentOrQuoted(text, i); next > i {
			i = next - 1
			continue
		}
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, true
			}
		}
	}
	return 0, false
}

// nextBareWordAfter reads the first bare word at or after i, skipping
// whitespace and comments.
func nextBareWordAfter(text string, i int) (word string, end int, ok bool) {
	i = skipSpaceAndComments(text, i)
	if i >= len(text) || !isBareWordChar(text[i]) {
		return "", 0, false
	}
	start := i
	for i < len(text) && isBareWordChar(text[i]) {
		i++
	}
	return strings.ToLower(text[start:i]), i, true
}

// createCheckExplicitFlags splits the CREATE TABLE element list and marks
// which Constraints and Cols entries provably carried an authored
// ENFORCED token — the AST records neither the clause's presence nor the
// element boundary, so the comma-split element text (same splitter ALTER
// clauses use) is correlated by position: constraint elements consume the
// Constraints order, everything else consumes the Cols order. An
// unalignable body answers empty maps — the fact stays unproven rather
// than guessed.
func createCheckExplicitFlags(stmt *ast.CreateTableStmt, rawSQL string) (constraintExplicit, columnExplicit map[int]bool, attributed bool) {
	constraintExplicit = map[int]bool{}
	columnExplicit = map[int]bool{}
	body := createTableElementBody(rawSQL)
	if body == "" {
		return constraintExplicit, columnExplicit, false
	}
	elements := splitAlterTableClauses(body)
	if len(elements) != len(stmt.Cols)+len(stmt.Constraints) {
		return constraintExplicit, columnExplicit, false
	}
	constraintIdx, columnIdx := 0, 0
	for _, element := range elements {
		words := sqlBareWords(element)
		explicit := clauseDeclaresEnforced(element)
		if len(words) > 0 && createElementIsConstraint(words[0]) {
			if explicit {
				constraintExplicit[constraintIdx] = true
			}
			constraintIdx++
			continue
		}
		if explicit {
			columnExplicit[columnIdx] = true
		}
		columnIdx++
	}
	if constraintIdx != len(stmt.Constraints) || columnIdx != len(stmt.Cols) {
		return map[int]bool{}, map[int]bool{}, false
	}
	return constraintExplicit, columnExplicit, true
}

// createTableElementBody extracts the parenthesized element list of a
// CREATE TABLE statement — the first top-level (...) after the table
// name. Statements without an element list (LIKE, pure AS SELECT) answer "".
func createTableElementBody(rawSQL string) string {
	var quote byte
	depth := 0
	start := -1
	for i := 0; i < len(rawSQL); i++ {
		c := rawSQL[i]
		if quote != 0 {
			if c == '\\' && quote != '`' {
				i++
				continue
			}
			if c == quote {
				if quote != '`' && i+1 < len(rawSQL) && rawSQL[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '-':
			if dashDashOpensComment(rawSQL, i) {
				for i < len(rawSQL) && rawSQL[i] != '\n' {
					i++
				}
			}
		case '#':
			for i < len(rawSQL) && rawSQL[i] != '\n' {
				i++
			}
		case '/':
			if i+1 < len(rawSQL) && rawSQL[i+1] == '*' {
				i += 2
				for i+1 < len(rawSQL) && (rawSQL[i] != '*' || rawSQL[i+1] != '/') {
					i++
				}
				if i+1 < len(rawSQL) {
					i++
				}
			}
		case '(':
			if depth == 0 {
				start = i + 1
			}
			depth++
		case ')':
			depth--
			if depth == 0 && start >= 0 {
				return rawSQL[start:i]
			}
		}
	}
	return ""
}

// createElementIsConstraint classifies a split element's first bare word:
// everything the grammar allows to open a table-level constraint or index
// clause consumes a Constraints slot; identifiers and column types fall
// through to the Cols order.
func createElementIsConstraint(word string) bool {
	switch word {
	case "constraint", "check", "primary", "unique", "key", "index", "foreign", "fulltext", "spatial", "vector":
		return true
	default:
		return false
	}
}
