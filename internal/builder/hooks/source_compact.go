package hooks

import (
	"strconv"
	"strings"
)

func isCodeWord(value byte) bool {
	return value >= 'a' && value <= 'z' ||
		value >= 'A' && value <= 'Z' ||
		value >= '0' && value <= '9' ||
		value == '_' ||
		value == '$'
}

func needsCodeSeparator(left, right byte) bool {
	if isCodeWord(left) && isCodeWord(right) {
		return true
	}
	pair := string([]byte{left, right})
	switch pair {
	case "//", "/*", "*/", "++", "--", "&&", "||", "==", "!=", "<=", ">=",
		"<<", ">>", "**", "??", "=>", "->", "::", ".=":
		return true
	}
	return false
}

func compactSourceWhitespace(source string) string {
	var out strings.Builder
	out.Grow(len(source))
	var previous byte
	pendingSpace := false
	for index := 0; index < len(source); {
		value := source[index]
		if value == ' ' || value == '\t' || value == '\r' || value == '\n' {
			pendingSpace = true
			index++
			continue
		}
		if value == '"' || value == '\'' || value == '`' {
			if pendingSpace && previous != 0 && needsCodeSeparator(previous, value) {
				out.WriteByte(' ')
			}
			pendingSpace = false
			end := index + 1
			for end < len(source) {
				if source[end] == '\\' {
					end += 2
					continue
				}
				current := source[end]
				end++
				if current == value {
					break
				}
			}
			out.WriteString(source[index:end])
			previous = source[end-1]
			index = end
			continue
		}
		if value == '/' && index+1 < len(source) && source[index+1] == '/' {
			if pendingSpace && previous != 0 && needsCodeSeparator(previous, value) {
				out.WriteByte(' ')
			}
			pendingSpace = false
			end := index + 2
			for end < len(source) && source[end] != '\n' {
				end++
			}
			out.WriteString(source[index:end])
			out.WriteByte('\n')
			if end < len(source) {
				end++
			}
			previous = 0
			index = end
			continue
		}
		if value == '/' && index+1 < len(source) && source[index+1] == '*' {
			if pendingSpace && previous != 0 && needsCodeSeparator(previous, value) {
				out.WriteByte(' ')
			}
			pendingSpace = false
			end := index + 2
			for end+1 < len(source) && !(source[end] == '*' && source[end+1] == '/') {
				end++
			}
			if end+1 < len(source) {
				end += 2
			} else {
				end = len(source)
			}
			out.WriteString(source[index:end])
			previous = source[end-1]
			index = end
			continue
		}
		if pendingSpace && previous != 0 && needsCodeSeparator(previous, value) {
			out.WriteByte(' ')
		}
		pendingSpace = false
		out.WriteByte(value)
		previous = value
		index++
	}
	return out.String()
}

func protectCodeContracts(source string, contracts []string) (string, []string) {
	placeholders := make([]string, 0, len(contracts))
	for index, contract := range contracts {
		placeholder := "__nncontract" + strconv.Itoa(index) + "__"
		if !strings.Contains(source, contract) {
			continue
		}
		source = strings.ReplaceAll(source, contract, placeholder)
		placeholders = append(placeholders, contract, placeholder)
	}
	return source, placeholders
}

func restoreCodeContracts(source string, placeholders []string) string {
	for index := 0; index+1 < len(placeholders); index += 2 {
		source = strings.ReplaceAll(source, placeholders[index+1], placeholders[index])
	}
	return source
}

func compactSourcePreservingContracts(source string, contracts []string) string {
	protected, placeholders := protectCodeContracts(source, contracts)
	return restoreCodeContracts(compactSourceWhitespace(protected), placeholders)
}

func compactPHPSource(source string) string {
	return compactSourcePreservingContracts(source, []string{
		"call_user_func(function ()",
		"LOCK_EX | LOCK_NB",
		"DIRECTORY_SEPARATOR === '\\\\'",
	})
}
