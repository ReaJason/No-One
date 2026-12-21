package dbmanager

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"noone/internal/fsmanager"
)

type SQLStatement struct {
	Text        string `json:"text"`
	StartOffset int    `json:"start_offset"`
	EndOffset   int    `json:"end_offset"`
}

type ReadOnlyClassification struct {
	Allowed          bool   `json:"allowed"`
	PrimaryKeyword   string `json:"primary_keyword,omitempty"`
	Reason           string `json:"reason,omitempty"`
	HasFunctionCalls bool   `json:"has_function_calls,omitempty"`
}

type sqlTokenKind int

const (
	tokWord sqlTokenKind = iota
	tokString
	tokIdent
	tokPunct
	tokExecutableComment
)

type sqlToken struct {
	kind  sqlTokenKind
	text  string
	upper string
	start int
	end   int
}

var readOnlyPragmaWhitelist = map[string]bool{
	"database_list":    true,
	"table_info":       true,
	"table_xinfo":      true,
	"index_list":       true,
	"index_info":       true,
	"foreign_key_list": true,
	"collation_list":   true,
	"compile_options":  true,
}

var forbiddenReadOnlyFunctions = map[string]bool{
	"nextval":              true,
	"setval":               true,
	"pg_terminate_backend": true,
	"pg_cancel_backend":    true,
	"pg_reload_conf":       true,
	"pg_rotate_logfile":    true,
	"pg_read_binary_file":  true,
	"lo_import":            true,
	"lo_export":            true,
	"lo_unlink":            true,
	"dblink":               true,
	"dblink_exec":          true,
	"get_lock":             true,
	"release_lock":         true,
	"sleep":                true,
	"load_extension":       true,
	"fts3_tokenizer":       true,
}

var dmlKeywords = map[string]bool{
	"INSERT":   true,
	"UPDATE":   true,
	"DELETE":   true,
	"MERGE":    true,
	"REPLACE":  true,
	"CREATE":   true,
	"ALTER":    true,
	"DROP":     true,
	"TRUNCATE": true,
	"GRANT":    true,
	"REVOKE":   true,
	"COPY":     true,
	"CALL":     true,
	"EXEC":     true,
	"EXECUTE":  true,
	"DO":       true,
	"SET":      true,
	"USE":      true,
	"BEGIN":    true,
	"COMMIT":   true,
	"ROLLBACK": true,
	"VACUUM":   true,
	"ATTACH":   true,
	"DETACH":   true,
	"REINDEX":  true,
}

// SplitStatements splits a SQL script into individual statements with byte offsets.
// Handles strings, identifiers, line/nested block comments, PG dollar quoting, MySQL DELIMITER,
// Oracle standalone "/", and SQL Server standalone "GO".
func SplitStatements(family, src string) ([]SQLStatement, error) {
	if len(src) > MaxBatchSQLBytes {
		return nil, NewError(CodeInvalidArgument, fmt.Sprintf("SQL script exceeds %d byte limit", MaxBatchSQLBytes))
	}

	delimiter := ";"
	allowBackslashEscape := family == FamilyMySQL
	allowHashComment := family == FamilyMySQL
	allowNestedBlockComment := family == FamilyPostgreSQL
	allowDollarQuote := family == FamilyPostgreSQL
	allowBracketIdent := family == FamilySQLServer
	allowOracleSlash := family == FamilyOracle
	allowSQLServerGO := family == FamilySQLServer
	allowTriggerBeginEnd := family == FamilySQLite || family == "" || family == EngineGeneric

	var out []SQLStatement
	n := len(src)
	stmtStart := 0
	i := 0
	atLineStart := true
	inOraclePLSQL := false
	triggerBlockDepth := 0
	prevWasDot := false
	var stmtHeadWords []string

	flush := func(end int) {
		inOraclePLSQL = false
		triggerBlockDepth = 0
		prevWasDot = false
		stmtHeadWords = stmtHeadWords[:0]
		seg := src[stmtStart:end]
		trimmed := strings.TrimSpace(seg)
		if trimmed == "" {
			return
		}
		if !hasMeaningfulCode(family, trimmed) {
			return
		}
		leadTrim := len(seg) - len(strings.TrimLeft(seg, " \t\r\n"))
		trailTrim := len(seg) - len(strings.TrimRight(seg, " \t\r\n"))
		out = append(out, SQLStatement{
			Text:        trimmed,
			StartOffset: stmtStart + leadTrim,
			EndOffset:   end - trailTrim,
		})
	}

	for i < n {
		// Line-level directives when at start of a line outside quotes/comments.
		if atLineStart {
			lineEnd := i
			for lineEnd < n && src[lineEnd] != '\n' {
				lineEnd++
			}
			rawLine := src[i:lineEnd]
			trimmedLine := strings.TrimSpace(rawLine)
			upperLine := strings.ToUpper(trimmedLine)

			// MySQL DELIMITER directive
			if family == FamilyMySQL && (strings.HasPrefix(upperLine, "DELIMITER ") || strings.HasPrefix(upperLine, "DELIMITER\t")) {
				flush(i)
				newDelim := strings.TrimSpace(trimmedLine[len("DELIMITER"):])
				if newDelim == "" {
					return nil, NewError(CodeSQLSyntaxError, "empty DELIMITER directive")
				}
				delimiter = newDelim
				i = lineEnd
				if i < n && src[i] == '\n' {
					i++
				}
				stmtStart = i
				atLineStart = true
				continue
			}

			// Oracle standalone "/" line
			if allowOracleSlash && trimmedLine == "/" {
				flush(i)
				i = lineEnd
				if i < n && src[i] == '\n' {
					i++
				}
				stmtStart = i
				atLineStart = true
				continue
			}

			// SQL Server standalone "GO" batch separator
			if allowSQLServerGO && (upperLine == "GO" || strings.HasPrefix(upperLine, "GO ") || strings.HasPrefix(upperLine, "GO\t")) {
				rest := strings.TrimSpace(upperLine[2:])
				if rest == "" || isAllDigits(rest) {
					flush(i)
					i = lineEnd
					if i < n && src[i] == '\n' {
						i++
					}
					stmtStart = i
					atLineStart = true
					continue
				}
			}
		}

		c := src[i]
		if c == '\n' {
			atLineStart = true
			i++
			continue
		}
		if c != ' ' && c != '\t' && c != '\r' {
			atLineStart = false
		}

		// Line comment: --
		if c == '-' && i+1 < n && src[i+1] == '-' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// MySQL line comment: #
		if allowHashComment && c == '#' {
			i++
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}

		// Block comment: /* ... */ (with optional nesting for PostgreSQL)
		if c == '/' && i+1 < n && src[i+1] == '*' {
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if allowNestedBlockComment && src[i] == '/' && i+1 < n && src[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth != 0 {
				return nil, NewError(CodeSQLSyntaxError, "unterminated block comment")
			}
			continue
		}

		// Single-quoted string literal
		if c == '\'' {
			i++
			closed := false
			for i < n {
				if allowBackslashEscape && src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == '\'' {
					if i+1 < n && src[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, "unterminated single-quoted string")
			}
			continue
		}

		// Double-quoted or backtick identifier
		if c == '"' || c == '`' {
			quote := c
			i++
			closed := false
			for i < n {
				if src[i] == quote {
					if i+1 < n && src[i+1] == quote {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, fmt.Sprintf("unterminated %c quoted identifier", quote))
			}
			continue
		}

		// SQL Server [bracket] identifier
		if allowBracketIdent && c == '[' {
			i++
			closed := false
			for i < n {
				if src[i] == ']' {
					if i+1 < n && src[i+1] == ']' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, "unterminated bracket identifier")
			}
			continue
		}

		// PostgreSQL dollar-quoted string $tag$...$tag$
		if allowDollarQuote && c == '$' {
			if tag, tagLen, ok := parseDollarTag(src[i:]); ok {
				i += tagLen
				endIdx := strings.Index(src[i:], tag)
				if endIdx < 0 {
					return nil, NewError(CodeSQLSyntaxError, "unterminated dollar-quoted string "+tag)
				}
				i += endIdx + len(tag)
				continue
			}
		}

		// Current statement delimiter
		if delimiter != "" && strings.HasPrefix(src[i:], delimiter) {
			if allowOracleSlash && delimiter == ";" {
				if !inOraclePLSQL && startsOraclePLSQLBlock(src[stmtStart:i]) {
					inOraclePLSQL = true
				}
				if inOraclePLSQL {
					i += len(delimiter)
					continue
				}
			}
			if allowTriggerBeginEnd && delimiter == ";" && triggerBlockDepth > 0 {
				i += len(delimiter)
				prevWasDot = false
				continue
			}
			flush(i)
			i += len(delimiter)
			stmtStart = i
			continue
		}

		if allowTriggerBeginEnd && delimiter == ";" {
			if isIdentStart(c) {
				start := i
				i++
				for i < n && (isIdentPart(src[i]) || src[i] == '$') {
					i++
				}
				word := strings.ToUpper(src[start:i])
				if len(stmtHeadWords) < 4 {
					stmtHeadWords = append(stmtHeadWords, word)
				}
				if !prevWasDot && isTriggerStatementHead(stmtHeadWords) {
					switch word {
					case "BEGIN":
						triggerBlockDepth++
					case "CASE":
						if triggerBlockDepth > 0 {
							triggerBlockDepth++
						}
					case "END":
						if triggerBlockDepth > 0 {
							triggerBlockDepth--
						}
					}
				}
				prevWasDot = false
				continue
			}
			if c == '.' {
				prevWasDot = true
				i++
				continue
			}
			if c != ' ' && c != '\t' && c != '\r' && c != '\n' {
				prevWasDot = false
			}
		}

		i++
	}

	flush(n)
	return out, nil
}

// StatementAtOffset returns the SQL statement containing cursor byte offset (or nearest preceding statement).
func StatementAtOffset(family, src string, offset int) (SQLStatement, error) {
	stmts, err := SplitStatements(family, src)
	if err != nil {
		return SQLStatement{}, err
	}
	if len(stmts) == 0 {
		return SQLStatement{}, NewError(CodeInvalidArgument, "SQL statement is empty")
	}
	if offset < 0 {
		return stmts[0], nil
	}
	for _, st := range stmts {
		if offset >= st.StartOffset && offset <= st.EndOffset {
			return st, nil
		}
	}
	// If cursor is on trailing whitespace after a statement, pick the closest preceding statement.
	best := stmts[0]
	for _, st := range stmts {
		if st.StartOffset <= offset {
			best = st
		}
	}
	return best, nil
}

// ClassifyReadOnly inspects a single SQL statement and reports whether it is safe for read-only execution.
func ClassifyReadOnly(family, rawSQL string) ReadOnlyClassification {
	stmts, err := SplitStatements(family, rawSQL)
	if err != nil {
		return ReadOnlyClassification{Allowed: false, Reason: err.Error()}
	}
	if len(stmts) == 0 {
		return ReadOnlyClassification{Allowed: false, Reason: "empty SQL statement"}
	}
	if len(stmts) > 1 {
		return ReadOnlyClassification{Allowed: false, Reason: "multiple SQL statements are not allowed in read-only query"}
	}

	tokens, err := tokenizeSQL(family, stmts[0].Text)
	if err != nil {
		return ReadOnlyClassification{Allowed: false, Reason: err.Error()}
	}
	if len(tokens) == 0 {
		return ReadOnlyClassification{Allowed: false, Reason: "empty SQL statement"}
	}

	// Scan for MySQL executable comments, forbidden functions, locking clauses, SELECT INTO / OUTFILE / DUMPFILE, and track function calls.
	hasFuncCalls := false
	for idx, tok := range tokens {
		if tok.kind == tokExecutableComment {
			return ReadOnlyClassification{
				Allowed:          false,
				Reason:           "MySQL executable comments (/*!...*/) are forbidden in read-only mode",
				HasFunctionCalls: hasFuncCalls,
			}
		}
		if (tok.kind == tokWord || tok.kind == tokIdent) && idx+1 < len(tokens) && tokens[idx+1].kind == tokPunct && tokens[idx+1].text == "(" {
			lowerName := strings.ToLower(unquoteIdent(tok.text))
			if forbiddenReadOnlyFunctions[lowerName] {
				return ReadOnlyClassification{
					Allowed:          false,
					Reason:           fmt.Sprintf("side-effect function %q is forbidden in read-only mode", lowerName),
					HasFunctionCalls: true,
				}
			}
			// Exclude SQL keywords followed by "(" such as SELECT (...), IN (...), EXISTS (...), CAST (...), VALUES (...).
			if !isSQLKeywordBeforeParen(tok.upper) {
				hasFuncCalls = true
			}
		}

		if tok.kind == tokWord {
			// FOR UPDATE / FOR SHARE / FOR NO KEY UPDATE / FOR KEY SHARE
			if tok.upper == "FOR" && idx+1 < len(tokens) && tokens[idx+1].kind == tokWord {
				next := tokens[idx+1].upper
				if next == "UPDATE" || next == "SHARE" || next == "NO" || next == "KEY" {
					return ReadOnlyClassification{
						Allowed:          false,
						Reason:           "locking SELECT FOR UPDATE/SHARE clause is forbidden in read-only mode",
						HasFunctionCalls: hasFuncCalls,
					}
				}
			}
			// LOCK IN SHARE MODE
			if tok.upper == "LOCK" && idx+2 < len(tokens) && tokens[idx+1].upper == "IN" && tokens[idx+2].upper == "SHARE" {
				return ReadOnlyClassification{
					Allowed:          false,
					Reason:           "LOCK IN SHARE MODE is forbidden in read-only mode",
					HasFunctionCalls: hasFuncCalls,
				}
			}
			// SELECT ... INTO / INTO OUTFILE / INTO DUMPFILE
			if tok.upper == "INTO" {
				if idx+1 < len(tokens) && (tokens[idx+1].upper == "OUTFILE" || tokens[idx+1].upper == "DUMPFILE") {
					return ReadOnlyClassification{
						Allowed:          false,
						Reason:           "SELECT INTO OUTFILE/DUMPFILE is forbidden in read-only mode",
						HasFunctionCalls: hasFuncCalls,
					}
				}
				return ReadOnlyClassification{
					Allowed:          false,
					Reason:           "SELECT INTO is forbidden in read-only mode",
					HasFunctionCalls: hasFuncCalls,
				}
			}
		}
	}

	// Skip leading parentheses.
	pos := 0
	for pos < len(tokens) && tokens[pos].kind == tokPunct && tokens[pos].text == "(" {
		pos++
	}
	if pos >= len(tokens) || tokens[pos].kind != tokWord {
		return ReadOnlyClassification{Allowed: false, Reason: "unrecognized statement start", HasFunctionCalls: hasFuncCalls}
	}

	primary := tokens[pos].upper
	switch primary {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "TABLE":
		return ReadOnlyClassification{Allowed: true, PrimaryKeyword: primary, HasFunctionCalls: hasFuncCalls}

	case "EXPLAIN":
		for idx := pos + 1; idx < len(tokens); idx++ {
			tok := tokens[idx]
			if tok.kind == tokWord && (tok.upper == "ANALYZE" || isDMLKeywordAt(tokens, idx)) {
				return ReadOnlyClassification{
					Allowed:          false,
					PrimaryKeyword:   primary,
					Reason:           fmt.Sprintf("EXPLAIN with %s is forbidden in read-only mode", tok.upper),
					HasFunctionCalls: hasFuncCalls,
				}
			}
		}
		return ReadOnlyClassification{Allowed: true, PrimaryKeyword: primary, HasFunctionCalls: hasFuncCalls}

	case "PRAGMA":
		for _, tok := range tokens[pos+1:] {
			if tok.kind == tokPunct && tok.text == "=" {
				return ReadOnlyClassification{
					Allowed:          false,
					PrimaryKeyword:   primary,
					Reason:           "PRAGMA assignment is forbidden in read-only mode",
					HasFunctionCalls: hasFuncCalls,
				}
			}
		}
		if pos+1 >= len(tokens) {
			return ReadOnlyClassification{Allowed: false, PrimaryKeyword: primary, Reason: "incomplete PRAGMA statement", HasFunctionCalls: hasFuncCalls}
		}
		pragmaName := strings.ToLower(unquoteIdent(tokens[pos+1].text))
		// Handle schema.pragma_name
		if pos+3 < len(tokens) && tokens[pos+2].kind == tokPunct && tokens[pos+2].text == "." {
			pragmaName = strings.ToLower(unquoteIdent(tokens[pos+3].text))
		}
		if !readOnlyPragmaWhitelist[pragmaName] {
			return ReadOnlyClassification{
				Allowed:          false,
				PrimaryKeyword:   primary,
				Reason:           fmt.Sprintf("PRAGMA %q is not in read-only whitelist", pragmaName),
				HasFunctionCalls: hasFuncCalls,
			}
		}
		return ReadOnlyClassification{Allowed: true, PrimaryKeyword: primary, HasFunctionCalls: hasFuncCalls}

	case "WITH":
		// Reject any write/DML keyword inside CTEs or main query.
		for idx := pos + 1; idx < len(tokens); idx++ {
			tok := tokens[idx]
			if isDMLKeywordAt(tokens, idx) {
				return ReadOnlyClassification{
					Allowed:          false,
					PrimaryKeyword:   primary,
					Reason:           fmt.Sprintf("data-modifying CTE (%s) is forbidden in read-only mode", tok.upper),
					HasFunctionCalls: hasFuncCalls,
				}
			}
		}
		mainKW := findWithMainKeyword(tokens[pos+1:])
		if mainKW == "SELECT" || mainKW == "TABLE" || mainKW == "VALUES" {
			return ReadOnlyClassification{Allowed: true, PrimaryKeyword: "WITH", HasFunctionCalls: hasFuncCalls}
		}
		return ReadOnlyClassification{
			Allowed:          false,
			PrimaryKeyword:   primary,
			Reason:           fmt.Sprintf("WITH main query keyword %q is not read-only", mainKW),
			HasFunctionCalls: hasFuncCalls,
		}

	default:
		return ReadOnlyClassification{
			Allowed:          false,
			PrimaryKeyword:   primary,
			Reason:           fmt.Sprintf("statement %q is not permitted in read-only mode", primary),
			HasFunctionCalls: hasFuncCalls,
		}
	}
}

func findWithMainKeyword(tokens []sqlToken) string {
	depth := 0
	for _, tok := range tokens {
		if tok.kind == tokPunct {
			if tok.text == "(" {
				depth++
			} else if tok.text == ")" && depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && tok.kind == tokWord {
			switch tok.upper {
			case "SELECT", "TABLE", "VALUES", "INSERT", "UPDATE", "DELETE", "MERGE":
				return tok.upper
			}
		}
	}
	return ""
}

func isDMLKeywordAt(tokens []sqlToken, idx int) bool {
	tok := tokens[idx]
	if tok.kind != tokWord || !dmlKeywords[tok.upper] {
		return false
	}
	// Distinguish the SQL string function REPLACE(...) from the DML statement REPLACE INTO.
	if tok.upper == "REPLACE" && idx+1 < len(tokens) && tokens[idx+1].kind == tokPunct && tokens[idx+1].text == "(" {
		return false
	}
	return true
}

func isSQLKeywordBeforeParen(upper string) bool {
	switch upper {
	case "SELECT", "IN", "NOT", "AND", "OR", "EXISTS", "VALUES", "FROM", "WHERE", "JOIN", "USING", "OVER", "PARTITION", "WITH", "AS", "CASE", "WHEN", "THEN", "ELSE", "ON", "HAVING", "TABLE", "UNION", "INTERSECT", "EXCEPT", "FILTER", "GROUPING", "SETS", "ROLLUP", "CUBE":
		return true
	default:
		return false
	}
}

func unquoteIdent(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '`' && s[len(s)-1] == '`') || (s[0] == '[' && s[len(s)-1] == ']') {
			return s[1 : len(s)-1]
		}
	}
	return s
}

func parseDollarTag(s string) (string, int, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", 0, false
	}
	if s[1] == '$' {
		return "$$", 2, true
	}
	if !isIdentStart(s[1]) {
		return "", 0, false
	}
	j := 2
	for j < len(s) && isIdentPart(s[j]) {
		j++
	}
	if j < len(s) && s[j] == '$' {
		return s[:j+1], j + 1, true
	}
	return "", 0, false
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func startsOraclePLSQLBlock(prefix string) bool {
	tokens, err := tokenizeSQL(FamilyOracle, prefix)
	if err != nil || len(tokens) == 0 {
		return false
	}
	first := tokens[0].upper
	if first == "BEGIN" || first == "DECLARE" {
		return true
	}
	if first == "CREATE" {
		for _, tok := range tokens[1:min(len(tokens), 6)] {
			switch tok.upper {
			case "PROCEDURE", "FUNCTION", "TRIGGER", "PACKAGE", "TYPE":
				return true
			}
		}
	}
	return false
}

func hasMeaningfulCode(family, src string) bool {
	tokens, err := tokenizeSQL(family, src)
	return err == nil && len(tokens) > 0
}

func tokenizeSQL(family, src string) ([]sqlToken, error) {
	allowBackslashEscape := family == FamilyMySQL
	allowHashComment := family == FamilyMySQL
	allowNestedBlockComment := family == FamilyPostgreSQL
	allowDollarQuote := family == FamilyPostgreSQL
	allowBracketIdent := family == FamilySQLServer

	var out []sqlToken
	n := len(src)
	for i := 0; i < n; {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			i++
			continue
		}
		if c == '-' && i+1 < n && src[i+1] == '-' {
			i += 2
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if allowHashComment && c == '#' {
			i++
			for i < n && src[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && src[i+1] == '*' {
			start := i
			isMySQLExecComment := family == FamilyMySQL && ((i+2 < n && src[i+2] == '!') ||
				(i+3 < n && (src[i+2] == 'M' || src[i+2] == 'm') && src[i+3] == '!'))
			depth := 1
			i += 2
			for i < n && depth > 0 {
				if allowNestedBlockComment && src[i] == '/' && i+1 < n && src[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if src[i] == '*' && i+1 < n && src[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth != 0 {
				return nil, NewError(CodeSQLSyntaxError, "unterminated block comment")
			}
			if isMySQLExecComment {
				out = append(out, sqlToken{kind: tokExecutableComment, text: src[start:i], start: start, end: i})
			}
			continue
		}
		if c == '\'' {
			start := i
			i++
			closed := false
			for i < n {
				if allowBackslashEscape && src[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				if src[i] == '\'' {
					if i+1 < n && src[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, "unterminated single-quoted string")
			}
			out = append(out, sqlToken{kind: tokString, text: src[start:i], start: start, end: i})
			continue
		}
		if c == '"' || c == '`' {
			start := i
			quote := c
			i++
			closed := false
			for i < n {
				if src[i] == quote {
					if i+1 < n && src[i+1] == quote {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, "unterminated quoted identifier")
			}
			txt := src[start:i]
			out = append(out, sqlToken{kind: tokIdent, text: txt, upper: strings.ToUpper(txt), start: start, end: i})
			continue
		}
		if allowBracketIdent && c == '[' {
			start := i
			i++
			closed := false
			for i < n {
				if src[i] == ']' {
					if i+1 < n && src[i+1] == ']' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, NewError(CodeSQLSyntaxError, "unterminated bracket identifier")
			}
			txt := src[start:i]
			out = append(out, sqlToken{kind: tokIdent, text: txt, upper: strings.ToUpper(txt), start: start, end: i})
			continue
		}
		if allowDollarQuote && c == '$' {
			if tag, tagLen, ok := parseDollarTag(src[i:]); ok {
				start := i
				i += tagLen
				endIdx := strings.Index(src[i:], tag)
				if endIdx < 0 {
					return nil, NewError(CodeSQLSyntaxError, "unterminated dollar-quoted string "+tag)
				}
				i += endIdx + len(tag)
				out = append(out, sqlToken{kind: tokString, text: src[start:i], start: start, end: i})
				continue
			}
		}
		if isIdentStart(c) {
			start := i
			i++
			for i < n && (isIdentPart(src[i]) || src[i] == '$') {
				i++
			}
			txt := src[start:i]
			out = append(out, sqlToken{kind: tokWord, text: txt, upper: strings.ToUpper(txt), start: start, end: i})
			continue
		}
		if c >= '0' && c <= '9' {
			start := i
			i++
			for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.') {
				i++
			}
			out = append(out, sqlToken{kind: tokPunct, text: src[start:i], start: start, end: i})
			continue
		}
		out = append(out, sqlToken{kind: tokPunct, text: src[i : i+1], start: i, end: i + 1})
		i++
	}
	return out, nil
}

func isTriggerStatementHead(words []string) bool {
	if len(words) < 2 || words[0] != "CREATE" {
		return false
	}
	if words[1] == "TRIGGER" {
		return true
	}
	return len(words) >= 3 && (words[1] == "TEMP" || words[1] == "TEMPORARY") && words[2] == "TRIGGER"
}

// CheckSQLFileAccessAllowedRoots scans SQL statements for file-targeting commands
// (SQLite ATTACH/VACUUM INTO/load_extension, MySQL INTO OUTFILE/DUMPFILE/LOAD DATA/LOAD_FILE,
// PostgreSQL COPY TO/FROM and server file functions) and denies any path outside allowedRoots
// or any target path expression that cannot be statically verified inside allowedRoots.
func CheckSQLFileAccessAllowedRoots(family, rawSQL string, statements, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	var allStmts []string
	if len(statements) > 0 {
		for _, s := range statements {
			if strings.TrimSpace(s) == "" {
				continue
			}
			parsed, err := SplitStatements(family, s)
			if err != nil {
				allStmts = append(allStmts, s)
				continue
			}
			for _, p := range parsed {
				allStmts = append(allStmts, p.Text)
			}
		}
	} else if strings.TrimSpace(rawSQL) != "" {
		parsed, err := SplitStatements(family, rawSQL)
		if err != nil {
			allStmts = []string{rawSQL}
		} else {
			for _, p := range parsed {
				allStmts = append(allStmts, p.Text)
			}
		}
	}

	for _, stmt := range allStmts {
		tokens, err := tokenizeSQL(family, stmt)
		if err != nil {
			// If tokenization fails on unterminated input while allowedRoots is active,
			// reject rather than silently bypassing file-targeting inspection.
			return err
		}
		expanded := expandExecutableCommentTokens(family, tokens)
		if err := checkSQLTokensFileAccess(family, expanded, allowedRoots); err != nil {
			return err
		}
	}
	return nil
}

func expandExecutableCommentTokens(family string, tokens []sqlToken) []sqlToken {
	hasExec := false
	for _, t := range tokens {
		if t.kind == tokExecutableComment {
			hasExec = true
			break
		}
	}
	if !hasExec {
		return tokens
	}
	out := make([]sqlToken, 0, len(tokens))
	for _, t := range tokens {
		if t.kind != tokExecutableComment {
			out = append(out, t)
			continue
		}
		body := t.text
		if strings.HasPrefix(body, "/*") && strings.HasSuffix(body, "*/") {
			body = body[2 : len(body)-2]
		}
		body = strings.TrimPrefix(body, "M")
		body = strings.TrimPrefix(body, "m")
		body = strings.TrimPrefix(body, "!")
		i := 0
		for i < len(body) && body[i] >= '0' && body[i] <= '9' {
			i++
		}
		inner, err := tokenizeSQL(family, body[i:])
		if err != nil {
			out = append(out, t)
			continue
		}
		out = append(out, inner...)
	}
	return out
}

func checkSQLTokensFileAccess(family string, tokens []sqlToken, allowedRoots []string) error {
	for idx, tok := range tokens {

		// Function calls targeting local files.
		if (tok.kind == tokWord || tok.kind == tokIdent) && idx+1 < len(tokens) && tokens[idx+1].kind == tokPunct && tokens[idx+1].text == "(" {
			fn := strings.ToLower(unquoteIdent(tok.text))
			argIdx := -1
			switch fn {
			case "load_extension", "load_file", "pg_read_file", "pg_read_binary_file", "pg_ls_dir", "pg_stat_file", "lo_import":
				argIdx = 0
			case "lo_export":
				argIdx = 1
			}
			if argIdx >= 0 {
				argTokens, ok := extractFuncArgTokens(tokens, idx+1, argIdx)
				if !ok {
					return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s() target path cannot be statically verified inside allowed_roots", fn))
				}
				if err := checkStaticFileTargetExpr(family, argTokens, allowedRoots, fn+"()", false); err != nil {
					return err
				}
			}
		}

		if tok.kind != tokWord {
			continue
		}

		switch tok.upper {
		case "ATTACH":
			exprStart := idx + 1
			if exprStart < len(tokens) && tokens[exprStart].kind == tokWord && tokens[exprStart].upper == "DATABASE" {
				exprStart++
			}
			asIdx := findKeywordAtZeroDepth(tokens, exprStart, "AS")
			if asIdx < 0 {
				asIdx = len(tokens)
			}
			if err := checkStaticFileTargetExpr(family, tokens[exprStart:asIdx], allowedRoots, "ATTACH DATABASE", true); err != nil {
				return err
			}

		case "VACUUM":
			intoIdx := findKeywordAtZeroDepth(tokens, idx+1, "INTO")
			if intoIdx >= 0 {
				if err := checkStaticFileTargetExpr(family, tokens[intoIdx+1:], allowedRoots, "VACUUM INTO", false); err != nil {
					return err
				}
			}

		case "INTO":
			if idx+1 < len(tokens) && tokens[idx+1].kind == tokWord &&
				(tokens[idx+1].upper == "OUTFILE" || tokens[idx+1].upper == "DUMPFILE") {
				opLabel := "INTO " + tokens[idx+1].upper
				expr := extractClauseLeadingExpr(tokens, idx+2, map[string]bool{
					"CHARACTER": true, "FIELDS": true, "COLUMNS": true, "LINES": true,
					"OPTIONALLY": true, "TERMINATED": true, "ENCLOSED": true, "ESCAPED": true,
					"STARTING": true, "FROM": true, "WHERE": true, "ORDER": true, "LIMIT": true,
				})
				if err := checkStaticFileTargetExpr(family, expr, allowedRoots, opLabel, false); err != nil {
					return err
				}
			}

		case "LOAD":
			if idx+1 < len(tokens) && tokens[idx+1].kind == tokWord &&
				(tokens[idx+1].upper == "DATA" || tokens[idx+1].upper == "XML") {
				infileIdx := findKeywordAtZeroDepth(tokens, idx+2, "INFILE")
				if infileIdx < 0 {
					return NewError(CodePathOutsideAllowedRoots, "LOAD DATA target path cannot be statically verified inside allowed_roots")
				}
				expr := extractClauseLeadingExpr(tokens, infileIdx+1, map[string]bool{
					"REPLACE": true, "IGNORE": true, "INTO": true, "CHARACTER": true,
					"FIELDS": true, "COLUMNS": true, "LINES": true, "ROWS": true,
				})
				if err := checkStaticFileTargetExpr(family, expr, allowedRoots, "LOAD DATA INFILE", false); err != nil {
					return err
				}
			}

		case "COPY":
			// Only inspect top-level COPY statements (not column aliases/names inside SELECT).
			if idx == 0 {
				dirIdx := findAnyKeywordAtZeroDepth(tokens, idx+1, "TO", "FROM")
				if dirIdx >= 0 && dirIdx+1 < len(tokens) {
					next := tokens[dirIdx+1]
					if next.kind == tokWord && (next.upper == "STDIN" || next.upper == "STDOUT") {
						continue
					}
					if next.kind == tokWord && next.upper == "PROGRAM" {
						return NewError(CodePathOutsideAllowedRoots, "COPY PROGRAM is not allowed while allowed_roots is configured")
					}
					expr := extractClauseLeadingExpr(tokens, dirIdx+1, map[string]bool{
						"WITH": true, "BINARY": true, "DELIMITER": true, "NULL": true,
						"HEADER": true, "QUOTE": true, "ESCAPE": true, "FORCE": true,
						"ENCODING": true, "FORMAT": true, "CSV": true, "WHERE": true,
					})
					if err := checkStaticFileTargetExpr(family, expr, allowedRoots, "COPY "+tokens[dirIdx].upper, false); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func findKeywordAtZeroDepth(tokens []sqlToken, start int, kw string) int {
	return findAnyKeywordAtZeroDepth(tokens, start, kw)
}

func findAnyKeywordAtZeroDepth(tokens []sqlToken, start int, kws ...string) int {
	depth := 0
	for i := start; i < len(tokens); i++ {
		if tokens[i].kind == tokPunct {
			if tokens[i].text == "(" {
				depth++
			} else if tokens[i].text == ")" && depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 && tokens[i].kind == tokWord {
			if slices.Contains(kws, tokens[i].upper) {
				return i
			}
		}
	}
	return -1
}

func extractClauseLeadingExpr(tokens []sqlToken, start int, stopWords map[string]bool) []sqlToken {
	if start >= len(tokens) {
		return nil
	}
	depth := 0
	end := len(tokens)
	for i := start; i < len(tokens); i++ {
		if tokens[i].kind == tokPunct {
			switch tokens[i].text {
			case "(":
				if depth == 0 && i > start {
					end = i
				} else {
					depth++
				}
			case ")":
				if depth > 0 {
					depth--
				}
			case ";":
				if depth == 0 {
					end = i
				}
			}
			if end != len(tokens) {
				break
			}
			continue
		}
		if depth == 0 && tokens[i].kind == tokWord && stopWords[tokens[i].upper] {
			end = i
			break
		}
	}
	return tokens[start:end]
}

func extractFuncArgTokens(tokens []sqlToken, openParenIdx, targetArg int) ([]sqlToken, bool) {
	if openParenIdx >= len(tokens) || tokens[openParenIdx].kind != tokPunct || tokens[openParenIdx].text != "(" {
		return nil, false
	}
	depth := 0
	argIdx := 0
	argStart := openParenIdx + 1
	for i := openParenIdx + 1; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.kind == tokPunct {
			switch tok.text {
			case "(":
				depth++
			case ")":
				if depth == 0 {
					if argIdx == targetArg {
						return tokens[argStart:i], true
					}
					return nil, false
				}
				depth--
			case ",":
				if depth == 0 {
					if argIdx == targetArg {
						return tokens[argStart:i], true
					}
					argIdx++
					argStart = i + 1
				}
			}
		}
	}
	return nil, false
}

func checkStaticFileTargetExpr(family string, expr []sqlToken, allowedRoots []string, opLabel string, allowMemory bool) error {
	// Trim trailing semicolons if any.
	for len(expr) > 0 && expr[len(expr)-1].kind == tokPunct && expr[len(expr)-1].text == ";" {
		expr = expr[:len(expr)-1]
	}
	if len(expr) != 1 || expr[0].kind != tokString {
		return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s target path cannot be statically verified inside allowed_roots", opLabel))
	}
	rawPath, ok := unquoteSQLStringLiteral(family, expr[0].text)
	if !ok {
		return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s target path cannot be statically verified inside allowed_roots", opLabel))
	}
	trimmed := strings.TrimSpace(rawPath)
	if allowMemory && strings.EqualFold(trimmed, ":memory:") {
		return nil
	}
	if trimmed == "" {
		return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s empty path is not allowed while allowed_roots is configured", opLabel))
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s file URI %q cannot be resolved inside allowed_roots", opLabel, trimmed))
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s remote file URI %q is outside allowed_roots", opLabel, trimmed))
		}
		target := strings.TrimSpace(u.Path)
		if target == "" {
			target = strings.TrimSpace(u.Opaque)
		}
		if allowMemory && (strings.EqualFold(target, ":memory:") || (target == "" && strings.EqualFold(u.Query().Get("mode"), "memory"))) {
			return nil
		}
		if target == "" {
			return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s file URI %q has no verifiable path", opLabel, trimmed))
		}
		if len(target) >= 3 && target[0] == '/' && ((target[1] >= 'A' && target[1] <= 'Z') || (target[1] >= 'a' && target[1] <= 'z')) && target[2] == ':' {
			target = target[1:]
		}
		trimmed = target
	}
	if err := fsmanager.CheckAllowedRoots(trimmed, allowedRoots); err != nil {
		return NewError(CodePathOutsideAllowedRoots, fmt.Sprintf("%s path %q is outside site allowed_roots", opLabel, trimmed))
	}
	return nil
}

func unquoteSQLStringLiteral(family, raw string) (string, bool) {
	if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		inner := raw[1 : len(raw)-1]
		allowBackslash := family == FamilyMySQL
		var b strings.Builder
		b.Grow(len(inner))
		for i := 0; i < len(inner); i++ {
			if allowBackslash && inner[i] == '\\' && i+1 < len(inner) {
				i++
				b.WriteByte(inner[i])
				continue
			}
			if inner[i] == '\'' && i+1 < len(inner) && inner[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			b.WriteByte(inner[i])
		}
		return b.String(), true
	}
	if family == FamilyPostgreSQL && strings.HasPrefix(raw, "$") {
		if tag, tagLen, ok := parseDollarTag(raw); ok && len(raw) >= 2*tagLen && strings.HasSuffix(raw, tag) {
			return raw[tagLen : len(raw)-tagLen], true
		}
	}
	return "", false
}
