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
	compacted := compactSourcePreservingContracts(source, []string{
		"call_user_func(function ()",
		"LOCK_EX | LOCK_NB",
		"DIRECTORY_SEPARATOR === '\\\\'",
	})
	return compactPHPIdentifiers(compacted)
}

func compactCSharpSource(source string) string {
	protected, placeholders := protectCodeContracts(source, []string{
		"FrameMin=76",
		"StageHead = 56",
		"RawMax = 262144",
		"ActiveMax = 4",
		"PartMax = 64",
		"Seen = new byte[256][]",
		"GZipStream",
		"new byte[24]",
		"plain[4] = 5",
		"nnep5/magic",
		"AesCtrXor",
		"new AesGcm",
		"Invoke(active, wire)",
		"RuntimeFlags = 4",
		"RuntimeFlags = 7",
		"RuntimeFlags = 8",
		"RuntimeFlags = 16",
		"RuntimeFlags = 260",
		"RuntimeFlags = 264",
		"RuntimeFlags = 272",
		"RuntimeFlags = 519",
	})
	var out strings.Builder
	var run strings.Builder
	flush := func() {
		if run.Len() == 0 {
			return
		}
		out.WriteString(compactSourceWhitespace(run.String()))
		run.Reset()
	}
	for line := range strings.SplitSeq(protected, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		keep := strings.HasPrefix(trimmed, "#") ||
			strings.Contains(trimmed, "<%") ||
			strings.HasPrefix(lower, "<script") ||
			strings.HasPrefix(lower, "</script") ||
			strings.Contains(trimmed, "//") ||
			(strings.HasPrefix(trimmed, "using ") && strings.HasSuffix(trimmed, ";") && !strings.Contains(trimmed, "(") && !strings.Contains(trimmed, "="))
		if keep {
			flush()
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteByte('\n')
			}
			out.WriteString(line)
			out.WriteByte('\n')
			continue
		}
		if run.Len() > 0 {
			run.WriteByte('\n')
		}
		run.WriteString(line)
	}
	flush()
	return restoreCodeContracts(out.String(), placeholders)
}

var phpGeneratedVariables = map[string]string{
	"$cfg":        "$C",
	"$req":        "$q",
	"$slot":       "$L",
	"$conn":       "$K",
	"$boot":       "$B",
	"$read":       "$R",
	"$write":      "$W",
	"$del":        "$X",
	"$pack":       "$P",
	"$err":        "$E",
	"$u32":        "$U",
	"$unpack":     "$V",
	"$connFn":     "$F",
	"$eq":         "$Q",
	"$rand":       "$Z",
	"$gate":       "$g",
	"$carrier":    "$ca",
	"$wire":       "$wi",
	"$body":       "$bd",
	"$rawCT":      "$ct",
	"$isBody":     "$ib",
	"$lvl":        "$lv",
	"$enc":        "$ec",
	"$actual":     "$ac",
	"$rule":       "$ru",
	"$stashed":    "$sh",
	"$stash":      "$sz",
	"$header":     "$H",
	"$matchValue": "$M",
	"$pairs":      "$PR",
	"$parts":      "$ps",
	"$plain":      "$pl",
	"$len":        "$ln",
	"$src":        "$x",
	"$idx":        "$i",
	"$tot":        "$T",
	"$decl":       "$D",
	"$act":        "$A",
	"$ring":       "$G",
	"$out":        "$O",
	"$ok":         "$J",
	"$nn":         "$N",
	"$inner":      "$ni",
	"$memStore":   "$ms",
	"$outWire":    "$ow",
	"$found":      "$fd",
	"$lock":       "$lk",
	"$nonce":      "$nc",
	"$slice":      "$sc",
	"$verify":     "$vf",
	"$accept":     "$ap",
	"$existing":   "$ex",
	"$timeout":    "$to",
	"$aadFn":      "$af",
}

func isPHPIdentifierStart(value byte) bool {
	return value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value == '_'
}

func isPHPIdentifierPart(value byte) bool {
	return isPHPIdentifierStart(value) || value >= '0' && value <= '9'
}

func compactPHPIdentifiers(source string) string {
	var out strings.Builder
	out.Grow(len(source))
	for index := 0; index < len(source); {
		value := source[index]
		if value == '\'' || value == '"' {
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
			if end > len(source) {
				end = len(source)
			}
			out.WriteString(source[index:end])
			index = end
			continue
		}
		if value == '/' && index+1 < len(source) && source[index+1] == '/' {
			end := index + 2
			for end < len(source) && source[end] != '\n' {
				end++
			}
			out.WriteString(source[index:end])
			index = end
			continue
		}
		if value == '/' && index+1 < len(source) && source[index+1] == '*' {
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
			index = end
			continue
		}
		if value == '$' && index+1 < len(source) && isPHPIdentifierStart(source[index+1]) {
			end := index + 2
			for end < len(source) && isPHPIdentifierPart(source[end]) {
				end++
			}
			token := source[index:end]
			if replacement, ok := phpGeneratedVariables[token]; ok {
				out.WriteString(replacement)
			} else {
				out.WriteString(token)
			}
			index = end
			continue
		}
		out.WriteByte(value)
		index++
	}
	return out.String()
}
