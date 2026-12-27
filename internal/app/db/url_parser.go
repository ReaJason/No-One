package db

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"noone/internal/dbmanager"
)

func isFilePathTLSProperty(key string) bool {
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "sslrootcert", "sslcert", "sslkey", "sslca", "ssl_ca", "ssl_cert", "ssl_key",
		"ca_cert_path", "trustcertificatekeystoreurl", "clientcertificatekeystoreurl",
		"keystore", "truststore", "cli_path":
		return true
	default:
		return false
	}
}

func looksLikeLocalFilePath(val string) bool {
	v := strings.TrimSpace(val)
	if v == "" {
		return false
	}
	lower := strings.ToLower(v)
	if strings.HasPrefix(lower, "file:") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, `\`) ||
		strings.HasPrefix(v, "./") || strings.HasPrefix(v, "../") || strings.HasPrefix(v, `.\`) ||
		strings.HasPrefix(v, `..\`) || strings.HasPrefix(v, "~") {
		return true
	}
	if len(v) >= 3 && ((v[0] >= 'A' && v[0] <= 'Z') || (v[0] >= 'a' && v[0] <= 'z')) && v[1] == ':' && (v[2] == '\\' || v[2] == '/') {
		return true
	}
	for _, ext := range []string{".sqlite", ".sqlite3", ".db", ".s3db", ".mdf", ".ldf", ".mdb", ".accdb", ".mv.db", ".h2.db", ".script", ".fdb", ".duckdb"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func extractH2URLPath(sub string) ([]string, bool) {
	mainPart, _, _ := strings.Cut(strings.TrimSpace(sub), ";")
	mainPart = strings.TrimSpace(mainPart)
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "mem:"):
		return nil, true
	case strings.HasPrefix(lowerMain, "tcp://") || strings.HasPrefix(lowerMain, "ssl://"):
		return nil, true
	case strings.HasPrefix(lowerMain, "file:"):
		p := strings.TrimSpace(mainPart[len("file:"):])
		if p == "" || strings.HasPrefix(p, "~") {
			return nil, false
		}
		return []string{p}, true
	case strings.HasPrefix(lowerMain, "nio:") || strings.HasPrefix(lowerMain, "zip:") ||
		strings.HasPrefix(lowerMain, "split:") || strings.HasPrefix(lowerMain, "async:") ||
		strings.HasPrefix(lowerMain, "retry:"):
		_, rest, _ := strings.Cut(mainPart, ":")
		rest = strings.TrimSpace(rest)
		if rest == "" || strings.HasPrefix(rest, "~") {
			return nil, false
		}
		if strings.HasPrefix(strings.ToLower(rest), "file:") {
			rest = strings.TrimSpace(rest[len("file:"):])
		}
		if rest == "" || strings.HasPrefix(rest, "~") {
			return nil, false
		}
		return []string{rest}, true
	default:
		if mainPart == "" || strings.HasPrefix(mainPart, "~") {
			return nil, false
		}
		return []string{mainPart}, true
	}
}

func extractHSQLDBURLPath(sub string) ([]string, bool) {
	mainPart, _, _ := strings.Cut(strings.TrimSpace(sub), ";")
	mainPart = strings.TrimSpace(mainPart)
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "mem:"):
		return nil, true
	case strings.HasPrefix(lowerMain, "hsql://") || strings.HasPrefix(lowerMain, "hsqls://") ||
		strings.HasPrefix(lowerMain, "http://") || strings.HasPrefix(lowerMain, "https://"):
		return nil, true
	case strings.HasPrefix(lowerMain, "file:"):
		p := strings.TrimSpace(mainPart[len("file:"):])
		if p == "" || strings.HasPrefix(p, "~") {
			return nil, false
		}
		return []string{p}, true
	default:
		return nil, false
	}
}

func extractDerbyURLPath(sub string) ([]string, bool) {
	mainPart, _, _ := strings.Cut(strings.TrimSpace(sub), ";")
	mainPart = strings.TrimSpace(mainPart)
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "memory:") || strings.EqualFold(lowerMain, ":memory:"):
		return nil, true
	case strings.HasPrefix(lowerMain, "//"):
		return nil, true
	case strings.HasPrefix(lowerMain, "directory:"):
		p := strings.TrimSpace(mainPart[len("directory:"):])
		if p == "" || strings.HasPrefix(p, "~") {
			return nil, false
		}
		return []string{p}, true
	case strings.HasPrefix(lowerMain, "jar:") || strings.HasPrefix(lowerMain, "classpath:"):
		return nil, false
	default:
		if mainPart == "" || strings.HasPrefix(mainPart, "~") {
			return nil, false
		}
		return []string{mainPart}, true
	}
}

func extractEmbeddedOrFileURLPaths(raw string, isGeneric bool) (paths []string, handled, ok bool) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)

	if strings.HasPrefix(lower, "file:") {
		p, valid := extractSQLiteTargetValue(trimmed)
		return p, true, valid
	}
	if strings.HasPrefix(lower, "jdbc:h2:") {
		p, valid := extractH2URLPath(trimmed[len("jdbc:h2:"):])
		return p, true, valid
	}
	if strings.HasPrefix(lower, "jdbc:hsqldb:") {
		p, valid := extractHSQLDBURLPath(trimmed[len("jdbc:hsqldb:"):])
		return p, true, valid
	}
	if strings.HasPrefix(lower, "jdbc:derby:") {
		p, valid := extractDerbyURLPath(trimmed[len("jdbc:derby:"):])
		return p, true, valid
	}
	if isGeneric && strings.HasPrefix(lower, "jdbc:") {
		rest := trimmed[len("jdbc:"):]
		if subproto, afterSub, hasColon := strings.Cut(rest, ":"); hasColon {
			lowerSub := strings.ToLower(strings.TrimSpace(subproto))
			lowerAfter := strings.ToLower(strings.TrimSpace(afterSub))
			isSingleSlashPath := strings.HasPrefix(lowerAfter, "/") && !strings.HasPrefix(lowerAfter, "//")
			isTripleSlashPath := strings.HasPrefix(lowerAfter, "///")
			isFileSubproto := lowerSub == "ucanaccess" || lowerSub == "duckdb" || lowerSub == "csv" || lowerSub == "dbf" || lowerSub == "xls"
			if strings.HasPrefix(lowerAfter, "file:") || strings.HasPrefix(lowerAfter, "directory:") ||
				isSingleSlashPath || isTripleSlashPath ||
				strings.HasPrefix(lowerAfter, "./") || strings.HasPrefix(lowerAfter, "../") ||
				strings.Contains(lowerAfter, "file:") ||
				(isFileSubproto && !strings.HasPrefix(lowerAfter, "mem:") && !strings.HasPrefix(lowerAfter, ":memory:")) {
				return nil, true, false
			}
		}
	}
	return nil, false, true
}

var (
	jdbcRunscriptFromRe = regexp.MustCompile(`(?i)\bRUNSCRIPT\b[^;]*?\bFROM\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcScriptToRe      = regexp.MustCompile(`(?i)\bSCRIPT\b[^;]*?\bTO\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcBackupToRe      = regexp.MustCompile(`(?i)\bBACKUP\b[^;]*?\bTO\s+(?:'([^']*)'|"([^"]*)"|([^\s;'"]+))`)
	jdbcFileFuncRe      = regexp.MustCompile(`(?i)\b(?:CSVREAD|CSVWRITE|FILE_READ|FILE_WRITE)\s*\(\s*(?:'([^']*)'|"([^"]*)"|([^\s,)'"]+))`)
	jdbcRunscriptKwRe   = regexp.MustCompile(`(?i)\bRUNSCRIPT\b|\b(?:CSVREAD|CSVWRITE|FILE_READ|FILE_WRITE)\s*\(`)
)

func checkFileOrPathValue(val, fullLabel string, checkPath func(string, string) error) error {
	if strings.HasPrefix(strings.ToLower(val), "file:") {
		extracted, ok := extractSQLiteTargetValue(val)
		if !ok {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s cannot be resolved inside allowed_roots", fullLabel))
		}
		for _, p := range extracted {
			if err := checkPath(p, fullLabel); err != nil {
				return err
			}
		}
		return nil
	}
	return checkPath(val, fullLabel)
}

func checkJDBCSemicolonScriptTargets(
	scan string,
	label string,
	checkPath func(string, string) error,
) error {
	if strings.TrimSpace(scan) == "" {
		return nil
	}
	checkTarget := func(target, attrLabel string) error {
		t := strings.TrimSpace(target)
		if t == "" {
			return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.%s cannot be resolved inside allowed_roots", label, attrLabel))
		}
		return checkFileOrPathValue(t, label+"."+attrLabel, checkPath)
	}
	firstGroup := func(m []string) string {
		for i := 1; i < len(m); i++ {
			if m[i] != "" {
				return m[i]
			}
		}
		return ""
	}
	patterns := []struct {
		re   *regexp.Regexp
		attr string
	}{
		{jdbcRunscriptFromRe, "init.runscript"},
		{jdbcScriptToRe, "init.script"},
		{jdbcBackupToRe, "init.backup"},
		{jdbcFileFuncRe, "init.file_func"},
	}
	matchedCount := 0
	for _, pat := range patterns {
		for _, m := range pat.re.FindAllStringSubmatch(scan, -1) {
			matchedCount++
			if err := checkTarget(firstGroup(m), pat.attr); err != nil {
				return err
			}
		}
	}
	if matchedCount == 0 && jdbcRunscriptKwRe.MatchString(scan) {
		return dbmanager.NewError(dbmanager.CodePathOutsideAllowedRoots, fmt.Sprintf("%s.init contains unresolved file-access clause under allowed_roots", label))
	}
	return nil
}

func isASCIIDigitsOnly(s string) bool {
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

func checkConnStringFileAttributes(
	raw string,
	label string,
	checkPath func(string, string) error,
	checkTLSFileProp func(string, string) error,
) error {
	scan := raw
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "jdbc:") {
		_, afterSemi, ok := strings.Cut(raw, ";")
		if !ok {
			return nil
		}
		scan = afterSemi
		if err := checkJDBCSemicolonScriptTargets(scan, label, checkPath); err != nil {
			return err
		}
	}
	for _, kv := range dbmanager.ParseConnStringPairs(scan) {
		key := strings.ToLower(strings.Join(strings.Fields(kv[0]), " "))
		val := strings.TrimSpace(kv[1])
		if val == "" {
			continue
		}
		if isFilePathTLSProperty(key) {
			if err := checkTLSFileProp(val, label+"."+key); err != nil {
				return err
			}
			continue
		}
		switch key {
		case "attachdbfilename", "initial file name", "dbq", "filename", "uri",
			"script", "createfrom", "restorefrom", "rollforwardrecoveryfrom", "backup", "trace_file", "log_file":
			if err := checkFileOrPathValue(val, label+"."+key, checkPath); err != nil {
				return err
			}
		case "trace_level_file":
			if !isASCIIDigitsOnly(val) {
				if err := checkPath(val, label+"."+key); err != nil {
					return err
				}
			}
		case "data source", "datasource", "database", "dbname":
			if looksLikeLocalFilePath(val) {
				if err := checkFileOrPathValue(val, label+"."+key, checkPath); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func looksLikeSQLiteOverride(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.HasPrefix(lower, "jdbc:sqlite:") ||
		strings.HasPrefix(lower, "sqlite:") ||
		strings.HasPrefix(lower, "sqlite3:") ||
		strings.Contains(lower, "sqlite")
}

func extractSQLitePathsFromOverride(raw string) ([]string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, true
	}
	lower := strings.ToLower(trimmed)

	for _, prefix := range []string{"jdbc:sqlite:", "sqlite:", "sqlite3:"} {
		if strings.HasPrefix(lower, prefix) {
			return extractSQLiteTargetValue(strings.TrimSpace(trimmed[len(prefix):]))
		}
	}
	if strings.HasPrefix(lower, "odbc:") {
		trimmed = strings.TrimSpace(trimmed[len("odbc:"):])
		if !strings.Contains(trimmed, "=") {
			return nil, false
		}
	}
	if strings.HasPrefix(lower, "file:") {
		return extractSQLiteTargetValue(trimmed)
	}
	if strings.Contains(trimmed, "=") {
		var paths []string
		foundKey := false
		for _, kv := range dbmanager.ParseConnStringPairs(trimmed) {
			key := strings.ToLower(strings.Join(strings.Fields(kv[0]), " "))
			switch key {
			case "data source", "datasource", "database", "dbq", "uri", "filename", "attachdbfilename":
				foundKey = true
				extracted, ok := extractSQLiteTargetValue(kv[1])
				if !ok {
					return nil, false
				}
				paths = append(paths, extracted...)
			}
		}
		if !foundKey {
			return nil, false
		}
		return paths, true
	}
	return nil, false
}

func extractSQLiteTargetValue(raw string) ([]string, bool) {
	val := strings.TrimSpace(raw)
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		val = strings.TrimSpace(val[1 : len(val)-1])
	}
	if val == "" {
		return nil, false
	}
	lower := strings.ToLower(val)
	if lower == ":memory:" {
		return nil, true
	}
	if strings.HasPrefix(lower, ":resource:") {
		return nil, false
	}
	if strings.HasPrefix(lower, "file:") {
		u, err := url.Parse(val)
		if err != nil || (u.Host != "" && !strings.EqualFold(u.Host, "localhost")) {
			return nil, false
		}
		target := u.Path
		if target == "" {
			target = u.Opaque
		}
		target = strings.TrimSpace(target)
		if strings.EqualFold(target, ":memory:") {
			return nil, true
		}
		if target == "" {
			if strings.EqualFold(u.Query().Get("mode"), "memory") {
				return nil, true
			}
			return nil, false
		}
		if len(target) >= 3 && target[0] == '/' && ((target[1] >= 'A' && target[1] <= 'Z') || (target[1] >= 'a' && target[1] <= 'z')) && target[2] == ':' {
			target = target[1:]
		}
		return []string{target}, true
	}
	if qIdx := strings.IndexByte(val, '?'); qIdx >= 0 {
		val = strings.TrimSpace(val[:qIdx])
	}
	if strings.EqualFold(val, ":memory:") {
		return nil, true
	}
	if val == "" {
		return nil, false
	}
	return []string{val}, true
}
