package dbmanager

import (
	"net"
	"net/url"
	"strconv"
	"strings"
)

func parseSchemeURI(raw string) (ParsedConnectionInfo, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return ParsedConnectionInfo{}, false
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	var engine string
	var defaultPort int
	switch scheme {
	case "mysql", "mysql2":
		engine = EngineMySQL
		defaultPort = 3306
	case "mariadb":
		engine = EngineMariaDB
		defaultPort = 3306
	case "postgres", "postgresql":
		engine = EnginePostgreSQL
		defaultPort = 5432
	case "oracle":
		engine = EngineOracle
		defaultPort = 1521
	case "sqlserver", "mssql":
		engine = EngineSQLServer
		defaultPort = 1433
	case "sqlite", "sqlite3":
		p := u.Path
		if u.Host != "" && u.Host != "localhost" {
			p = u.Host + p
		}
		if p == "" {
			p = u.Opaque
		}
		p = stripQueryFragment(p)
		return ParsedConnectionInfo{
			Engine:   EngineSQLite,
			Path:     p,
			Database: p,
		}, true
	case "dm":
		engine = EngineDM
		defaultPort = 5236
	case "opengauss":
		engine = EngineOpenGauss
		defaultPort = 5432
	case "gaussdb":
		engine = EngineGaussDB
		defaultPort = 8000
	case "kingbase", "kingbase8":
		engine = EngineKingbase
		defaultPort = 54321
	default:
		return ParsedConnectionInfo{}, false
	}

	info := ParsedConnectionInfo{
		Engine:   engine,
		Host:     u.Hostname(),
		Port:     defaultPort,
		Database: strings.TrimPrefix(u.Path, "/"),
	}
	if pStr := u.Port(); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 65535 {
			info.Port = p
		}
	}
	if u.User != nil {
		info.Username = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			info.Password = pw
		}
	}
	applyQueryParamsToInfo(&info, u.Query())
	return info, true
}

func parsePDODSN(raw string) (ParsedConnectionInfo, bool) {
	colonIdx := strings.IndexByte(raw, ':')
	if colonIdx <= 0 || colonIdx > 16 {
		return ParsedConnectionInfo{}, false
	}
	prefix := strings.ToLower(strings.TrimSpace(raw[:colonIdx]))
	rest := strings.TrimSpace(raw[colonIdx+1:])
	switch prefix {
	case "mysql", "pgsql", "sqlsrv", "oci", "odbc":
	default:
		return ParsedConnectionInfo{}, false
	}
	info := parseKeyValueConnString(rest)
	switch prefix {
	case "mysql":
		info.Engine = EngineMySQL
		if info.Port == 0 {
			info.Port = 3306
		}
	case "pgsql":
		info.Engine = EnginePostgreSQL
		if info.Port == 0 {
			info.Port = 5432
		}
	case "sqlsrv":
		info.Engine = EngineSQLServer
		if info.Port == 0 {
			info.Port = 1433
		}
	case "oci":
		info.Engine = EngineOracle
		if info.Port == 0 {
			info.Port = 1521
		}
	case "odbc":
		if info.Engine == "" {
			info.Engine = EngineGeneric
		}
		info.ConnectionStringOverride = raw
	}
	return info, true
}

func parseKeyValueConnString(raw string) ParsedConnectionInfo {
	pairs := ParseConnStringPairs(raw)
	if len(pairs) == 0 {
		return ParsedConnectionInfo{}
	}
	info := ParsedConnectionInfo{
		ConnectionStringOverride: raw,
	}
	var providerHint, driverHint string
	hasInitialCatalog := false
	hasIntegratedSec := false

	for _, kv := range pairs {
		key := strings.ToLower(strings.Join(strings.Fields(kv[0]), " "))
		val := strings.TrimSpace(kv[1])
		switch key {
		case "server", "host", "addr", "address", "network address":
			h, p := splitConnServerHostPort(val)
			if h != "" {
				info.Host = h
			}
			if p > 0 {
				info.Port = p
			}
		case "data source", "datasource":
			if looksLikeLocalDBPath(val) {
				info.Path = val
				info.Database = val
			} else {
				h, p := splitConnServerHostPort(val)
				if h != "" {
					info.Host = h
				}
				if p > 0 {
					info.Port = p
				}
			}
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 {
				info.Port = p
			}
		case "initial catalog":
			hasInitialCatalog = true
			info.Database = val
		case "database", "dbname", "dbq":
			if looksLikeLocalDBPath(val) && info.Path == "" {
				info.Path = val
			}
			info.Database = val
		case "schema", "search path":
			info.Schema = val
		case "user id", "userid", "uid", "user", "username":
			info.Username = val
		case "password", "pwd":
			info.Password = val
		case "provider":
			providerHint = val
			info.Provider = val
		case "driver":
			driverHint = val
			if info.Provider == "" {
				info.Provider = val
			}
		case "ssl mode", "sslmode":
			info.SSLMode = val
		case "integrated security", "trusted_connection":
			hasIntegratedSec = true
		}
	}

	hint := strings.ToLower(providerHint + " " + driverHint)
	switch {
	case strings.Contains(hint, "npgsql") || strings.Contains(hint, "postgres"):
		info.Engine = EnginePostgreSQL
	case strings.Contains(hint, "mariadb"):
		info.Engine = EngineMariaDB
	case strings.Contains(hint, "mysql"):
		info.Engine = EngineMySQL
	case strings.Contains(hint, "sqlite") || looksLikeSQLitePath(info.Path):
		info.Engine = EngineSQLite
	case strings.Contains(hint, "oracle") || strings.Contains(hint, "oraole") || strings.Contains(hint, "msdaora"):
		info.Engine = EngineOracle
	case strings.Contains(hint, "dm8") || strings.Contains(hint, "dm7") || strings.Contains(hint, "dameng"):
		info.Engine = EngineDM
	case strings.Contains(hint, "kingbase") || strings.Contains(hint, "kdbndp"):
		info.Engine = EngineKingbase
	case strings.Contains(hint, "gaussdb"):
		info.Engine = EngineGaussDB
	case strings.Contains(hint, "sql server") || strings.Contains(hint, "sqloledb") || strings.Contains(hint, "msoledbsql") || strings.Contains(hint, "sqlncli") || strings.Contains(hint, "sqlclient") || hasInitialCatalog || hasIntegratedSec:
		info.Engine = EngineSQLServer
	case info.Port == 3306:
		info.Engine = EngineMySQL
	case info.Port == 5432:
		info.Engine = EnginePostgreSQL
	case info.Port == 1433:
		info.Engine = EngineSQLServer
	case info.Port == 1521:
		info.Engine = EngineOracle
	case info.Port == 5236:
		info.Engine = EngineDM
	case info.Port == 54321:
		info.Engine = EngineKingbase
	default:
		info.Engine = EngineGeneric
	}
	return info
}

func applyQueryParamsToInfo(info *ParsedConnectionInfo, q url.Values) {
	if len(q) == 0 {
		return
	}
	for k, vals := range q {
		if len(vals) == 0 {
			continue
		}
		v := vals[0]
		switch strings.ToLower(k) {
		case "user", "username":
			if info.Username == "" {
				info.Username = v
			}
		case "password", "pass":
			if info.Password == "" {
				info.Password = v
			}
		case "currentschema", "schema":
			if info.Schema == "" {
				info.Schema = v
			}
		case "sslmode":
			if info.SSLMode == "" {
				info.SSLMode = v
			}
		default:
			if info.Properties == nil {
				info.Properties = map[string]string{}
			}
			info.Properties[k] = v
		}
	}
}

func splitHostPort(hostPort string, defaultPort int) (string, int) {
	hp := strings.TrimSpace(hostPort)
	if hp == "" {
		return "", defaultPort
	}
	if h, pStr, err := net.SplitHostPort(hp); err == nil {
		if p, pErr := strconv.Atoi(pStr); pErr == nil && p > 0 && p <= 65535 {
			return h, p
		}
		return h, defaultPort
	}
	if idx := strings.LastIndexByte(hp, ':'); idx > 0 && !strings.Contains(hp[idx+1:], "]") {
		if p, err := strconv.Atoi(strings.TrimSpace(hp[idx+1:])); err == nil && p > 0 && p <= 65535 {
			return strings.TrimSpace(hp[:idx]), p
		}
	}
	return hp, defaultPort
}

func splitConnServerHostPort(raw string) (string, int) {
	val := strings.TrimSpace(raw)
	if val == "" {
		return "", 0
	}
	val = strings.TrimPrefix(val, "tcp:")
	// SQL Server uses Server=host,port
	if comma := strings.LastIndexByte(val, ','); comma > 0 {
		if p, err := strconv.Atoi(strings.TrimSpace(val[comma+1:])); err == nil && p > 0 && p <= 65535 {
			return strings.TrimSpace(val[:comma]), p
		}
	}
	return splitHostPort(val, 0)
}

func stripQueryFragment(s string) string {
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func looksLikeSQLitePath(p string) bool {
	lower := strings.ToLower(strings.TrimSpace(p))
	return lower == ":memory:" ||
		strings.HasSuffix(lower, ".sqlite") ||
		strings.HasSuffix(lower, ".sqlite3") ||
		strings.HasSuffix(lower, ".db") ||
		strings.HasSuffix(lower, ".s3db")
}

func looksLikeLocalDBPath(p string) bool {
	lower := strings.ToLower(strings.TrimSpace(p))
	return looksLikeSQLitePath(lower) ||
		strings.HasSuffix(lower, ".mv.db") ||
		strings.HasSuffix(lower, ".mdb") ||
		strings.HasSuffix(lower, ".accdb") ||
		strings.HasSuffix(lower, ".script") ||
		strings.HasPrefix(lower, "/") ||
		(len(lower) >= 3 && lower[1] == ':' && (lower[2] == '\\' || lower[2] == '/'))
}

func ParseConnStringPairs(raw string) [][2]string {
	var out [][2]string
	n := len(raw)
	for i := 0; i < n; {
		for i < n && (raw[i] == ';' || raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		eqIdx := -1
		for j := i; j < n; j++ {
			if raw[j] == ';' {
				break
			}
			if raw[j] == '=' {
				eqIdx = j
				break
			}
		}
		if eqIdx < 0 {
			for i < n && raw[i] != ';' {
				i++
			}
			continue
		}
		key := strings.TrimSpace(raw[i:eqIdx])
		vStart := eqIdx + 1
		for vStart < n && (raw[vStart] == ' ' || raw[vStart] == '\t') {
			vStart++
		}
		var val string
		if vStart < n && (raw[vStart] == '"' || raw[vStart] == '\'' || raw[vStart] == '{') {
			openCh := raw[vStart]
			closeCh := openCh
			if openCh == '{' {
				closeCh = '}'
			}
			j := vStart + 1
			var b strings.Builder
			for j < n {
				if raw[j] == closeCh {
					if closeCh != '}' && j+1 < n && raw[j+1] == closeCh {
						b.WriteByte(closeCh)
						j += 2
						continue
					}
					j++
					break
				}
				b.WriteByte(raw[j])
				j++
			}
			val = b.String()
			for j < n && raw[j] != ';' {
				j++
			}
			i = j
		} else {
			j := vStart
			for j < n && raw[j] != ';' {
				j++
			}
			val = strings.TrimSpace(raw[vStart:j])
			i = j
		}
		if key != "" {
			out = append(out, [2]string{key, val})
		}
	}
	return out
}
