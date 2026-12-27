package dbmanager

import (
	"net/url"
	"path"
	"strconv"
	"strings"
)

func ParseConnectionURL(raw string) ParsedConnectionInfo {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ParsedConnectionInfo{}
	}
	lower := strings.ToLower(trimmed)

	if strings.HasPrefix(lower, "jdbc:") {
		return parseJDBCURL(trimmed)
	}
	if strings.Contains(trimmed, "://") {
		if parsed, ok := parseSchemeURI(trimmed); ok {
			return parsed
		}
	}
	if strings.HasPrefix(lower, "sqlite:") || strings.HasPrefix(lower, "sqlite3:") {
		idx := strings.IndexByte(trimmed, ':')
		pathPart := strings.TrimSpace(trimmed[idx+1:])
		cleanPath := stripQueryFragment(pathPart)
		return ParsedConnectionInfo{
			Engine:   EngineSQLite,
			Path:     cleanPath,
			Database: cleanPath,
		}
	}
	if parsed, ok := parsePDODSN(trimmed); ok {
		return parsed
	}
	if strings.Contains(trimmed, "=") {
		return parseKeyValueConnString(trimmed)
	}
	return ParsedConnectionInfo{}
}

func parseJDBCURL(raw string) ParsedConnectionInfo {
	rest := raw[len("jdbc:"):]
	lowerRest := strings.ToLower(rest)

	switch {
	case strings.HasPrefix(lowerRest, "mysql:"):
		return parseJDBCSlashURL(raw, rest[len("mysql:"):], EngineMySQL, "com.mysql.cj.jdbc.Driver", 3306)
	case strings.HasPrefix(lowerRest, "mariadb:"):
		return parseJDBCSlashURL(raw, rest[len("mariadb:"):], EngineMariaDB, "org.mariadb.jdbc.Driver", 3306)
	case strings.HasPrefix(lowerRest, "postgresql:"):
		return parseJDBCSlashURL(raw, rest[len("postgresql:"):], EnginePostgreSQL, "org.postgresql.Driver", 5432)
	case strings.HasPrefix(lowerRest, "opengauss:"):
		return parseJDBCSlashURL(raw, rest[len("opengauss:"):], EngineOpenGauss, "org.opengauss.Driver", 5432)
	case strings.HasPrefix(lowerRest, "gaussdb:"):
		return parseJDBCSlashURL(raw, rest[len("gaussdb:"):], EngineGaussDB, "com.huawei.gaussdb.jdbc.Driver", 8000)
	case strings.HasPrefix(lowerRest, "kingbase8:"):
		return parseJDBCSlashURL(raw, rest[len("kingbase8:"):], EngineKingbase, "com.kingbase8.Driver", 54321)
	case strings.HasPrefix(lowerRest, "kingbase:"):
		return parseJDBCSlashURL(raw, rest[len("kingbase:"):], EngineKingbase, "com.kingbase.Driver", 54321)
	case strings.HasPrefix(lowerRest, "dm:"):
		info := parseJDBCSlashURL(raw, rest[len("dm:"):], EngineDM, "dm.jdbc.driver.DmDriver", 5236)
		if info.Schema == "" && info.Database != "" {
			info.Schema = info.Database
		}
		return info
	case strings.HasPrefix(lowerRest, "oracle:"):
		return parseJDBCOracle(raw, rest[len("oracle:"):])
	case strings.HasPrefix(lowerRest, "sqlserver:"):
		return parseJDBCSQLServer(raw, rest[len("sqlserver:"):])
	case strings.HasPrefix(lowerRest, "sqlite:"):
		return parseJDBCSQLite(raw, rest[len("sqlite:"):])
	case strings.HasPrefix(lowerRest, "h2:"):
		return parseJDBCH2(raw, rest[len("h2:"):])
	case strings.HasPrefix(lowerRest, "hsqldb:"):
		return parseJDBCHSQLDB(raw, rest[len("hsqldb:"):])
	case strings.HasPrefix(lowerRest, "derby:"):
		return parseJDBCDerby(raw, rest[len("derby:"):])
	default:
		return ParsedConnectionInfo{
			Engine:      EngineGeneric,
			URLOverride: raw,
		}
	}
}

func parseJDBCSlashURL(raw, sub, engine, driver string, defaultPort int) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      engine,
		DriverClass: driver,
		Port:        defaultPort,
	}
	target := sub
	if strings.HasPrefix(target, "//") {
		target = "http:" + target
	} else {
		target = "http://" + strings.TrimLeft(target, "/")
	}
	u, err := url.Parse(target)
	if err != nil {
		info.URLOverride = raw
		return info
	}
	if u.User != nil {
		info.Username = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			info.Password = pw
		}
	}
	host := u.Hostname()
	if commaIdx := strings.IndexByte(host, ','); commaIdx >= 0 {
		host = host[:commaIdx]
		info.URLOverride = raw
	}
	info.Host = host
	if pStr := u.Port(); pStr != "" {
		if p, err := strconv.Atoi(pStr); err == nil && p > 0 && p <= 65535 {
			info.Port = p
		}
	}
	dbName := strings.TrimPrefix(u.Path, "/")
	if semiIdx := strings.IndexByte(dbName, ';'); semiIdx >= 0 {
		dbName = dbName[:semiIdx]
		info.URLOverride = raw
	}
	info.Database = dbName
	applyQueryParamsToInfo(&info, u.Query())
	if u.RawQuery != "" {
		info.URLOverride = raw
	}
	return info
}

func parseJDBCOracle(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineOracle,
		DriverClass: "oracle.jdbc.OracleDriver",
		Port:        1521,
	}
	body := sub
	lowerBody := strings.ToLower(body)
	if strings.HasPrefix(lowerBody, "thin:") {
		body = body[len("thin:"):]
	} else if strings.HasPrefix(lowerBody, "oci:") {
		body = body[len("oci:"):]
	}
	atIdx := strings.IndexByte(body, '@')
	if atIdx < 0 {
		info.URLOverride = raw
		return info
	}
	credPart := strings.TrimSpace(body[:atIdx])
	if credPart != "" {
		if user, pass, ok := strings.Cut(credPart, "/"); ok {
			info.Username = user
			info.Password = pass
		} else {
			info.Username = credPart
		}
	}
	addr := strings.TrimSpace(body[atIdx+1:])
	if strings.HasPrefix(addr, "(") {
		info.URLOverride = raw
		return info
	}
	if strings.HasPrefix(addr, "//") {
		info.OracleAddressMode = "service"
		u, err := url.Parse("http:" + addr)
		if err != nil {
			info.URLOverride = raw
			return info
		}
		info.Host = u.Hostname()
		if pStr := u.Port(); pStr != "" {
			if p, err := strconv.Atoi(pStr); err == nil && p > 0 {
				info.Port = p
			}
		}
		info.Database = strings.TrimPrefix(u.Path, "/")
		applyQueryParamsToInfo(&info, u.Query())
		return info
	}
	// Format: host:port:sid or host:port/service
	if hostPort, service, ok := strings.Cut(addr, "/"); ok {
		info.OracleAddressMode = "service"
		info.Database = stripQueryFragment(service)
		h, p := splitHostPort(hostPort, 1521)
		info.Host = h
		info.Port = p
		return info
	}
	parts := strings.Split(addr, ":")
	if len(parts) >= 3 {
		info.OracleAddressMode = "sid"
		info.Host = strings.TrimSpace(parts[0])
		if p, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && p > 0 {
			info.Port = p
		}
		info.Database = strings.TrimSpace(parts[2])
		return info
	}
	info.URLOverride = raw
	return info
}

func parseJDBCSQLServer(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineSQLServer,
		DriverClass: "com.microsoft.sqlserver.jdbc.SQLServerDriver",
		Port:        1433,
	}
	body := strings.TrimPrefix(sub, "//")
	hostPart, propPart, _ := strings.Cut(body, ";")
	if slash := strings.IndexByte(hostPart, '\\'); slash >= 0 {
		info.URLOverride = raw
		hostPart = hostPart[:slash]
	}
	h, p := splitHostPort(hostPart, 1433)
	info.Host = h
	info.Port = p
	if propPart != "" {
		props := map[string]string{}
		for _, kv := range ParseConnStringPairs(propPart) {
			kLow := strings.ToLower(strings.TrimSpace(kv[0]))
			v := kv[1]
			switch kLow {
			case "databasename", "database":
				info.Database = v
			case "user", "username":
				info.Username = v
			case "password":
				info.Password = v
			default:
				props[kv[0]] = v
			}
		}
		if len(props) > 0 {
			info.Properties = props
			info.URLOverride = raw
		}
	}
	return info
}

func parseJDBCSQLite(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineSQLite,
		DriverClass: "org.sqlite.JDBC",
	}
	target := strings.TrimSpace(sub)
	if strings.HasPrefix(strings.ToLower(target), "file:") {
		info.URLOverride = raw
		if u, err := url.Parse(target); err == nil {
			p := u.Path
			if p == "" {
				p = u.Opaque
			}
			info.Path = p
			info.Database = p
		}
		return info
	}
	if strings.Contains(target, "?") {
		info.URLOverride = raw
	}
	clean := stripQueryFragment(target)
	info.Path = clean
	info.Database = clean
	return info
}

func parseJDBCH2(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineGeneric,
		DriverClass: "org.h2.Driver",
		URLOverride: raw,
	}
	mainPart, optPart, hasOpts := strings.Cut(sub, ";")
	if hasOpts {
		for _, kv := range ParseConnStringPairs(optPart) {
			switch strings.ToLower(strings.TrimSpace(kv[0])) {
			case "user":
				info.Username = kv[1]
			case "password":
				info.Password = kv[1]
			case "schema":
				info.Schema = kv[1]
			}
		}
	}
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "mem:"):
		info.Database = strings.TrimSpace(mainPart[len("mem:"):])
	case strings.HasPrefix(lowerMain, "file:"):
		p := strings.TrimSpace(mainPart[len("file:"):])
		info.Path = p
		info.Database = path.Base(strings.ReplaceAll(p, `\`, "/"))
	case strings.HasPrefix(lowerMain, "tcp://") || strings.HasPrefix(lowerMain, "ssl://"):
		u, err := url.Parse("http://" + mainPart[len("tcp://"):])
		if err == nil {
			info.Host = u.Hostname()
			if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
				info.Port = p
			} else {
				info.Port = 9092
			}
			info.Database = strings.TrimPrefix(u.Path, "/")
			info.Path = u.Path
		}
	default:
		p := strings.TrimSpace(mainPart)
		info.Path = p
		info.Database = path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	return info
}

func parseJDBCHSQLDB(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineGeneric,
		DriverClass: "org.hsqldb.jdbc.JDBCDriver",
		URLOverride: raw,
	}
	mainPart, optPart, hasOpts := strings.Cut(sub, ";")
	if hasOpts {
		for _, kv := range ParseConnStringPairs(optPart) {
			switch strings.ToLower(strings.TrimSpace(kv[0])) {
			case "user":
				info.Username = kv[1]
			case "password":
				info.Password = kv[1]
			}
		}
	}
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "mem:"):
		info.Database = strings.TrimSpace(mainPart[len("mem:"):])
	case strings.HasPrefix(lowerMain, "file:"):
		p := strings.TrimSpace(mainPart[len("file:"):])
		info.Path = p
		info.Database = path.Base(strings.ReplaceAll(p, `\`, "/"))
	case strings.HasPrefix(lowerMain, "hsql://") || strings.HasPrefix(lowerMain, "hsqls://") || strings.HasPrefix(lowerMain, "http://") || strings.HasPrefix(lowerMain, "https://"):
		if _, after, ok := strings.Cut(mainPart, "://"); ok {
			if u, err := url.Parse("http://" + after); err == nil {
				info.Host = u.Hostname()
				if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
					info.Port = p
				} else {
					info.Port = 9001
				}
				info.Database = strings.TrimPrefix(u.Path, "/")
			}
		}
	default:
		info.Database = strings.TrimSpace(mainPart)
	}
	return info
}

func parseJDBCDerby(raw, sub string) ParsedConnectionInfo {
	info := ParsedConnectionInfo{
		Engine:      EngineGeneric,
		DriverClass: "org.apache.derby.jdbc.EmbeddedDriver",
		URLOverride: raw,
	}
	mainPart, optPart, hasOpts := strings.Cut(sub, ";")
	if hasOpts {
		for _, kv := range ParseConnStringPairs(optPart) {
			switch strings.ToLower(strings.TrimSpace(kv[0])) {
			case "user":
				info.Username = kv[1]
			case "password":
				info.Password = kv[1]
			}
		}
	}
	lowerMain := strings.ToLower(mainPart)
	switch {
	case strings.HasPrefix(lowerMain, "//"):
		info.DriverClass = "org.apache.derby.jdbc.ClientDriver"
		if u, err := url.Parse("http:" + mainPart); err == nil {
			info.Host = u.Hostname()
			if p, err := strconv.Atoi(u.Port()); err == nil && p > 0 {
				info.Port = p
			} else {
				info.Port = 1527
			}
			info.Database = strings.TrimPrefix(u.Path, "/")
		}
	case strings.HasPrefix(lowerMain, "memory:"):
		info.Database = strings.TrimSpace(mainPart[len("memory:"):])
	default:
		p := strings.TrimSpace(mainPart)
		info.Path = p
		info.Database = path.Base(strings.ReplaceAll(p, `\`, "/"))
	}
	return info
}
