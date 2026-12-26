package dbmanager

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/url"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"noone/internal/comm/ntlv"
)

const (
	InspectorPluginID  = "db.inspector"
	InspectorPluginVer = "1.0.0"

	DefaultInspectorMaxFiles = 64
	MaxInspectorMaxFiles     = 256
)

type RuntimeInfo struct {
	Language string `json:"language,omitempty"`
	Version  string `json:"version,omitempty"`
	OS       string `json:"os,omitempty"`
}

type SiteInspectionRequest struct {
	Roots    []string `json:"roots,omitempty"`
	MaxFiles int      `json:"max_files,omitempty"`
}

type DiscoveredDriverInfo struct {
	DriverClass string `json:"driver_class,omitempty"`
	JarPath     string `json:"jar_path,omitempty"`
	EngineHint  string `json:"engine_hint,omitempty"`
	Provider    string `json:"provider,omitempty"`
	Backend     string `json:"backend,omitempty"`
}

type DiscoveredDatabaseCandidate struct {
	ID                  string            `json:"id"`
	SourceType          string            `json:"source_type"`
	SourceDetail        string            `json:"source_detail"`
	Confidence          string            `json:"confidence"`
	Engine              string            `json:"engine"`
	NameHint            string            `json:"name_hint"`
	Host                string            `json:"host,omitempty"`
	Port                int               `json:"port,omitempty"`
	Database            string            `json:"database,omitempty"`
	Schema              string            `json:"schema,omitempty"`
	Path                string            `json:"path,omitempty"`
	Username            string            `json:"username,omitempty"`
	Password            string            `json:"password,omitempty"`
	URL                 string            `json:"url,omitempty"`
	ConnectionString    string            `json:"connection_string,omitempty"`
	DriverClass         string            `json:"driver_class,omitempty"`
	DriverLibs          []string          `json:"driver_libs,omitempty"`
	PoolType            string            `json:"pool_type,omitempty"`
	Borrowable          bool              `json:"borrowable,omitempty"`
	PoolLocator         *PoolLocator      `json:"pool_locator,omitempty"`
	DecryptedVia        string            `json:"decrypted_via,omitempty"`
	RawEncryptedValue   string            `json:"raw_encrypted_value,omitempty"`
	Properties          map[string]string `json:"properties,omitempty"`
	SuggestedConfig     ConnectionConfig  `json:"suggested_config"`
	AlreadySaved        bool              `json:"already_saved"`
	MatchedConnectionID string            `json:"matched_connection_id,omitempty"`
}

type SiteInspectionResult struct {
	Kind             string                        `json:"kind,omitempty"`
	SiteID           string                        `json:"site_id"`
	Runtime          *RuntimeInfo                  `json:"runtime,omitempty"`
	Candidates       []DiscoveredDatabaseCandidate `json:"candidates"`
	AvailableDrivers []DiscoveredDriverInfo        `json:"available_drivers,omitempty"`
	Warnings         []string                      `json:"warnings,omitempty"`
	ElapsedMS        int64                         `json:"elapsed_ms,omitempty"`
}

type ParsedConnectionInfo struct {
	Engine                   string
	Host                     string
	Port                     int
	Database                 string
	Schema                   string
	Path                     string
	Username                 string
	Password                 string
	URLOverride              string
	ConnectionStringOverride string
	DriverClass              string
	Provider                 string
	OracleAddressMode        string
	SSLMode                  string
	Properties               map[string]string
}

func BuildInspectorPluginArgs(req SiteInspectionRequest) map[string]any {
	args := map[string]any{
		"a": "inspect",
	}
	if len(req.Roots) > 0 {
		roots := make([]any, 0, len(req.Roots))
		for _, r := range req.Roots {
			if trimmed := strings.TrimSpace(r); trimmed != "" {
				roots = append(roots, trimmed)
			}
		}
		if len(roots) > 0 {
			args["roots"] = roots
		}
	}
	maxFiles := req.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultInspectorMaxFiles
	}
	if maxFiles > MaxInspectorMaxFiles {
		maxFiles = MaxInspectorMaxFiles
	}
	args["max_files"] = maxFiles
	return args
}

func DecodeSiteInspectionResponse(data map[string]any) (*SiteInspectionResult, error) {
	if data == nil {
		return nil, NewError(CodeExecFailed, "empty db.inspector plugin response")
	}

	okStr := strings.TrimSpace(ntlv.ScalarString(data["ok"]))
	if okStr != "1" && !strings.EqualFold(okStr, "true") {
		errCode := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		errMsg := ntlv.ScalarString(data["error_message"])
		if errMsg == "" {
			errMsg = ntlv.ScalarString(data["error"])
		}
		if errCode == "" && errMsg == "" {
			errCode = CodeExecFailed
			errMsg = "db.inspector plugin returned ok=" + okStr
		}
		return nil, ClassifyError(errCode, errMsg, "", "")
	}

	rawJSON, err := extractInspectorPayloadJSON(data)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(rawJSON)) == 0 {
		return &SiteInspectionResult{
			Kind:       "site_db_inspection",
			Candidates: []DiscoveredDatabaseCandidate{},
		}, nil
	}

	var res SiteInspectionResult
	dec := json.NewDecoder(bytes.NewReader(rawJSON))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		return nil, NewError(CodeExecFailed, "decode db.inspector JSON: "+err.Error())
	}
	if res.Candidates == nil {
		res.Candidates = []DiscoveredDatabaseCandidate{}
	}
	return &res, nil
}

func extractInspectorPayloadJSON(data map[string]any) ([]byte, error) {
	var rjBytes []byte
	switch v := data["rj"].(type) {
	case []byte:
		rjBytes = v
	case string:
		rjBytes = []byte(v)
	case nil:
	default:
		rjBytes = []byte(ntlv.ScalarString(v))
	}

	if len(rjBytes) > 0 {
		zFlag := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(data["z"])))
		szVal, hasSZ := asInt(data["sz"])
		if hasSZ && (szVal < 0 || szVal > MaxUncompressedJSONBytes) {
			return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector reported uncompressed size %d exceeds %d byte limit", szVal, MaxUncompressedJSONBytes))
		}
		raw := rjBytes
		if zFlag == "g" {
			decompressed, err := gunzipLimited(rjBytes, MaxUncompressedJSONBytes)
			if err != nil {
				return nil, err
			}
			raw = decompressed
		}
		if len(raw) > MaxUncompressedJSONBytes {
			return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector result size %d exceeds %d byte limit", len(raw), MaxUncompressedJSONBytes))
		}
		if hasSZ && szVal > 0 && len(raw) != szVal {
			return nil, NewError(CodeExecFailed, fmt.Sprintf("db.inspector result size mismatch: got %d bytes, sz=%d", len(raw), szVal))
		}
		return raw, nil
	}

	var dBytes []byte
	switch v := data["d"].(type) {
	case []byte:
		dBytes = v
	case string:
		dBytes = []byte(v)
	case nil:
		return nil, nil
	default:
		dBytes = []byte(ntlv.ScalarString(v))
	}
	if bytes.HasPrefix(dBytes, []byte("gz64:")) {
		encoded := bytes.TrimSpace(dBytes[len("gz64:"):])
		decoded, err := base64.StdEncoding.DecodeString(string(encoded))
		if err != nil {
			return nil, NewError(CodeExecFailed, "decode db.inspector gz64 payload: "+err.Error())
		}
		return gunzipLimited(decoded, MaxUncompressedJSONBytes)
	}
	if len(dBytes) > MaxUncompressedJSONBytes {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector result size %d exceeds %d byte limit", len(dBytes), MaxUncompressedJSONBytes))
	}
	return dBytes, nil
}

func gunzipLimited(compressed []byte, maxBytes int64) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, NewError(CodeExecFailed, "invalid gzip payload from db.inspector: "+err.Error())
	}
	defer gz.Close()
	out, err := io.ReadAll(io.LimitReader(gz, maxBytes+1))
	if err != nil {
		return nil, NewError(CodeExecFailed, "decompress db.inspector payload: "+err.Error())
	}
	if int64(len(out)) > maxBytes {
		return nil, NewError(CodeResultTooLarge, fmt.Sprintf("db.inspector decompressed result exceeds %d byte limit", maxBytes))
	}
	return out, nil
}

func (m *Manager) InspectSite(
	ctx context.Context,
	siteCtx *SiteContext,
	req SiteInspectionRequest,
	existingConns []Connection,
) (*SiteInspectionResult, error) {
	if siteCtx == nil || siteCtx.Invoke == nil {
		return nil, NewError(CodeExecFailed, "site context invoker is required")
	}
	args := BuildInspectorPluginArgs(req)
	started := time.Now()
	rawResp, err := siteCtx.Invoke(ctx, args, InvokeOptions{
		ForceUnary: !siteCtx.NativeWebSocket,
		TimeoutMS:  MaxTimeoutMS,
	})
	if err != nil {
		return nil, err
	}
	decoded, err := DecodeSiteInspectionResponse(rawResp.Data)
	if err != nil {
		return nil, err
	}
	if decoded.ElapsedMS == 0 {
		decoded.ElapsedMS = time.Since(started).Milliseconds()
	}
	return NormalizeSiteInspection(siteCtx.SiteID, siteCtx.Runtime, decoded, existingConns), nil
}

// ParseConnectionURL parses JDBC URLs, URI schemes, PHP PDO DSNs, and ADO.NET/ODBC key=value connection strings.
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

func inferEngineFromDriverClass(driverClass string) string {
	lower := strings.ToLower(strings.TrimSpace(driverClass))
	switch {
	case lower == "":
		return ""
	case strings.Contains(lower, "mariadb"):
		return EngineMariaDB
	case strings.Contains(lower, "mysql"):
		return EngineMySQL
	case strings.Contains(lower, "opengauss"):
		return EngineOpenGauss
	case strings.Contains(lower, "gauss"):
		return EngineGaussDB
	case strings.Contains(lower, "kingbase"):
		return EngineKingbase
	case strings.Contains(lower, "postgresql"):
		return EnginePostgreSQL
	case strings.Contains(lower, "oracle"):
		return EngineOracle
	case strings.Contains(lower, "dm.jdbc") || strings.Contains(lower, "dmdriver"):
		return EngineDM
	case strings.Contains(lower, "sqlserver") || strings.Contains(lower, "jtds"):
		return EngineSQLServer
	case strings.Contains(lower, "sqlite"):
		return EngineSQLite
	case strings.Contains(lower, "h2") || strings.Contains(lower, "hsqldb") || strings.Contains(lower, "derby"):
		return EngineGeneric
	default:
		return ""
	}
}

func matchAvailableDriverLibs(engine, driverClass string, drivers []DiscoveredDriverInfo) (string, []string) {
	resolvedDriver := strings.TrimSpace(driverClass)
	var libs []string
	seen := map[string]bool{}
	addLib := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			libs = append(libs, p)
		}
	}

	if resolvedDriver != "" {
		for _, d := range drivers {
			if strings.EqualFold(strings.TrimSpace(d.DriverClass), resolvedDriver) {
				addLib(d.JarPath)
			}
		}
		if len(libs) > 0 {
			return resolvedDriver, libs
		}
	}

	spec, hasSpec := LookupEngine(engine)
	for _, d := range drivers {
		dClass := strings.TrimSpace(d.DriverClass)
		dHint := strings.ToLower(strings.TrimSpace(d.EngineHint))
		matched := false
		switch {
		case dHint != "" && dHint == engine:
			matched = true
		case hasSpec && dClass != "":
			for _, known := range spec.JavaDrivers {
				if strings.EqualFold(known, dClass) {
					matched = true
					break
				}
			}
		case dClass != "" && inferEngineFromDriverClass(dClass) == engine && engine != EngineGeneric:
			matched = true
		}
		if matched {
			if resolvedDriver == "" && dClass != "" {
				resolvedDriver = dClass
			}
			addLib(d.JarPath)
		}
	}
	return resolvedDriver, libs
}

// BuildSuggestedConfig builds a normalized ConnectionConfig from a discovered candidate and available runtime drivers.
func BuildSuggestedConfig(runtime string, cand DiscoveredDatabaseCandidate, drivers []DiscoveredDriverInfo) ConnectionConfig {
	rt := strings.ToLower(strings.TrimSpace(runtime))

	var parsed ParsedConnectionInfo
	if strings.TrimSpace(cand.URL) != "" {
		parsed = ParseConnectionURL(cand.URL)
	}
	if strings.TrimSpace(cand.ConnectionString) != "" {
		parsedCS := ParseConnectionURL(cand.ConnectionString)
		parsed = mergeParsedConnectionInfo(parsed, parsedCS)
	}

	engine := strings.ToLower(strings.TrimSpace(cand.Engine))
	if engine == "" || engine == EngineGeneric {
		if parsed.Engine != "" {
			engine = parsed.Engine
		}
	}
	if engine == "" {
		engine = inferEngineFromDriverClass(firstNonEmpty(cand.DriverClass, parsed.DriverClass))
	}
	if engine == "" {
		lowerPath := strings.ToLower(strings.TrimSpace(firstNonEmpty(cand.Path, parsed.Path)))
		switch {
		case strings.HasSuffix(lowerPath, ".mv.db") || strings.HasSuffix(lowerPath, ".script"):
			engine = EngineGeneric
		case looksLikeSQLitePath(lowerPath):
			engine = EngineSQLite
		default:
			engine = EngineGeneric
		}
	}
	if _, ok := LookupEngine(engine); !ok {
		engine = EngineGeneric
	}

	host := firstNonEmpty(cand.Host, parsed.Host)
	port := cand.Port
	if port <= 0 {
		port = parsed.Port
	}
	dbName := firstNonEmpty(cand.Database, parsed.Database)
	schema := firstNonEmpty(cand.Schema, parsed.Schema)
	dbPath := firstNonEmpty(cand.Path, parsed.Path)
	username := firstNonEmpty(cand.Username, parsed.Username)
	password := firstNonEmpty(cand.Password, parsed.Password)
	driverClass := firstNonEmpty(cand.DriverClass, parsed.DriverClass)
	urlOverride := parsed.URLOverride
	connStrOverride := firstNonEmpty(cand.ConnectionString, parsed.ConnectionStringOverride)

	// Convert discovered H2 / HSQLDB local file paths into ready-to-connect JDBC URLs.
	lowerPath := strings.ToLower(dbPath)
	if urlOverride == "" && dbPath != "" {
		switch {
		case strings.HasSuffix(lowerPath, ".mv.db"):
			base := dbPath[:len(dbPath)-len(".mv.db")]
			urlOverride = "jdbc:h2:file:" + base
			if driverClass == "" {
				driverClass = "org.h2.Driver"
			}
			engine = EngineGeneric
		case strings.HasSuffix(lowerPath, ".script"):
			base := dbPath[:len(dbPath)-len(".script")]
			urlOverride = "jdbc:hsqldb:file:" + base
			if driverClass == "" {
				driverClass = "org.hsqldb.jdbc.JDBCDriver"
			}
			engine = EngineGeneric
		}
	}
	if engine == EngineGeneric && urlOverride == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(cand.URL)), "jdbc:") {
		urlOverride = strings.TrimSpace(cand.URL)
	}

	props := map[string]string{}
	maps.Copy(props, parsed.Properties)
	maps.Copy(props, cand.Properties)

	driverLibs := cleanUniqueStrings(cand.DriverLibs)
	if len(driverLibs) == 0 && (rt == "java" || driverClass != "" || strings.HasPrefix(strings.ToLower(urlOverride), "jdbc:")) {
		matchedDriver, matchedLibs := matchAvailableDriverLibs(engine, driverClass, drivers)
		if driverClass == "" {
			driverClass = matchedDriver
		}
		driverLibs = matchedLibs
	}

	name := buildCandidateConnectionName(cand.NameHint, engine, dbName, dbPath, host, port)

	cfg := ConnectionConfig{
		Name:                     name,
		Engine:                   engine,
		Host:                     host,
		Port:                     port,
		Path:                     dbPath,
		Database:                 dbName,
		Schema:                   schema,
		Username:                 username,
		Password:                 password,
		SSLMode:                  parsed.SSLMode,
		URLOverride:              urlOverride,
		ConnectionStringOverride: connStrOverride,
	}
	if len(props) > 0 {
		cfg.Properties = props
	}
	if parsed.OracleAddressMode != "" {
		cfg.Oracle = &OracleConnectionOptions{
			AddressMode: parsed.OracleAddressMode,
		}
	}
	if rt == "java" || driverClass != "" || len(driverLibs) > 0 || cand.PoolLocator != nil {
		javaOpts := &JavaConnectionOptions{
			DriverClass: driverClass,
			DriverLibs:  driverLibs,
		}
		if cand.PoolLocator != nil {
			loc := cand.PoolLocator.Normalized()
			javaOpts.PoolLocator = &loc
			if loc.DriverClass == "" && driverClass != "" {
				loc.DriverClass = driverClass
			}
			if loc.JDBCURL == "" && urlOverride != "" {
				loc.JDBCURL = urlOverride
			}
			if password == "" || (host == "" && dbPath == "" && urlOverride == "") {
				javaOpts.BorrowFromPool = true
			}
		}
		cfg.Java = javaOpts
	}
	if rt == "dotnet" {
		provider := firstNonEmpty(parsed.Provider, props["provider"])
		if provider == "" {
			for _, d := range drivers {
				if d.Provider != "" && (strings.EqualFold(d.EngineHint, engine) || d.EngineHint == "") {
					provider = d.Provider
					break
				}
			}
		}
		if provider != "" {
			cfg.DotNet = &DotNetConnectionOptions{Provider: provider}
		}
	}
	if rt == "asp" && (connStrOverride != "" || parsed.Provider != "") {
		cfg.ASP = &ASPConnectionOptions{
			Provider:                 parsed.Provider,
			ConnectionStringOverride: connStrOverride,
		}
	}
	return cfg.Normalized()
}

func mergeParsedConnectionInfo(primary, secondary ParsedConnectionInfo) ParsedConnectionInfo {
	out := primary
	if out.Engine == "" || out.Engine == EngineGeneric {
		if secondary.Engine != "" {
			out.Engine = secondary.Engine
		}
	}
	if out.Host == "" {
		out.Host = secondary.Host
	}
	if out.Port == 0 {
		out.Port = secondary.Port
	}
	if out.Database == "" {
		out.Database = secondary.Database
	}
	if out.Schema == "" {
		out.Schema = secondary.Schema
	}
	if out.Path == "" {
		out.Path = secondary.Path
	}
	if out.Username == "" {
		out.Username = secondary.Username
	}
	if out.Password == "" {
		out.Password = secondary.Password
	}
	if out.URLOverride == "" {
		out.URLOverride = secondary.URLOverride
	}
	if out.ConnectionStringOverride == "" {
		out.ConnectionStringOverride = secondary.ConnectionStringOverride
	}
	if out.DriverClass == "" {
		out.DriverClass = secondary.DriverClass
	}
	if out.Provider == "" {
		out.Provider = secondary.Provider
	}
	if out.OracleAddressMode == "" {
		out.OracleAddressMode = secondary.OracleAddressMode
	}
	if out.SSLMode == "" {
		out.SSLMode = secondary.SSLMode
	}
	if len(secondary.Properties) > 0 {
		if out.Properties == nil {
			out.Properties = map[string]string{}
		}
		for k, v := range secondary.Properties {
			if _, exists := out.Properties[k]; !exists {
				out.Properties[k] = v
			}
		}
	}
	return out
}

func buildCandidateConnectionName(nameHint, engine, dbName, dbPath, host string, port int) string {
	name := strings.TrimSpace(nameHint)
	if name == "" {
		switch {
		case dbName != "" && host != "":
			name = fmt.Sprintf("%s-%s-%s", engine, host, dbName)
		case dbName != "":
			name = fmt.Sprintf("%s-%s", engine, dbName)
		case dbPath != "":
			name = fmt.Sprintf("%s-%s", engine, path.Base(strings.ReplaceAll(dbPath, `\`, "/")))
		case host != "" && port > 0:
			name = fmt.Sprintf("%s-%s-%d", engine, host, port)
		case host != "":
			name = fmt.Sprintf("%s-%s", engine, host)
		default:
			name = engine + "-discovered"
		}
	}
	if len(name) > 128 {
		name = name[:128]
	}
	return name
}

func sourcePriority(sourceType string) int {
	switch strings.ToLower(strings.TrimSpace(sourceType)) {
	case "memory_pool":
		return 6
	case "jndi":
		return 5
	case "framework_config":
		return 4
	case "env_var":
		return 3
	case "config_file":
		return 2
	case "local_db_file":
		return 1
	default:
		return 0
	}
}

func confidencePriority(confidence string) int {
	switch strings.ToLower(strings.TrimSpace(confidence)) {
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func cleanCanonicalDBPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.EqualFold(p, ":memory:") {
		return ":memory:"
	}
	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "file:") {
		if u, err := url.Parse(p); err == nil {
			target := strings.TrimSpace(u.Path)
			if target == "" {
				target = strings.TrimSpace(u.Opaque)
			}
			if target != "" {
				p = target
			}
		}
	}
	p = stripQueryFragment(p)
	p = strings.ReplaceAll(p, `\`, "/")
	if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'A' && p[1] <= 'Z') || (p[1] >= 'a' && p[1] <= 'z')) && p[2] == ':' {
		p = p[1:]
	}
	if p == "" {
		return ""
	}
	cleaned := path.Clean(p)
	if len(cleaned) >= 2 && cleaned[1] == ':' {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

type canonicalConnFields struct {
	engine      string
	host        string
	port        int
	database    string
	schema      string
	cleanedPath string
	username    string
}

func canonicalFieldsFromConfig(cfg ConnectionConfig) canonicalConnFields {
	norm := cfg.Normalized()
	out := canonicalConnFields{
		engine:      norm.Engine,
		host:        strings.ToLower(strings.TrimSpace(norm.Host)),
		port:        norm.Port,
		database:    strings.ToLower(strings.TrimSpace(norm.Database)),
		schema:      strings.ToLower(strings.TrimSpace(norm.Schema)),
		cleanedPath: cleanCanonicalDBPath(norm.Path),
		username:    strings.ToLower(strings.TrimSpace(norm.Username)),
	}

	// Fill missing structured fields from URLOverride or ConnectionStringOverride so
	// equivalent connections using different syntax produce identical canonical fingerprints.
	var parsed ParsedConnectionInfo
	if norm.URLOverride != "" {
		parsed = ParseConnectionURL(norm.URLOverride)
	}
	if norm.ConnectionStringOverride != "" {
		parsed = mergeParsedConnectionInfo(parsed, ParseConnectionURL(norm.ConnectionStringOverride))
	}
	if norm.ASP != nil && strings.TrimSpace(norm.ASP.ConnectionStringOverride) != "" {
		parsed = mergeParsedConnectionInfo(parsed, ParseConnectionURL(norm.ASP.ConnectionStringOverride))
	}
	if out.engine == "" || out.engine == EngineGeneric {
		if parsed.Engine != "" {
			out.engine = parsed.Engine
		}
	}
	if out.host == "" {
		out.host = strings.ToLower(strings.TrimSpace(parsed.Host))
	}
	if out.port == 0 && parsed.Port > 0 {
		out.port = parsed.Port
	}
	if out.port == 0 {
		if spec, ok := LookupEngine(out.engine); ok && spec.DefaultPort > 0 {
			out.port = spec.DefaultPort
		}
	}
	if out.database == "" {
		out.database = strings.ToLower(strings.TrimSpace(parsed.Database))
	}
	if out.schema == "" {
		out.schema = strings.ToLower(strings.TrimSpace(parsed.Schema))
	}
	if out.cleanedPath == "" {
		out.cleanedPath = cleanCanonicalDBPath(parsed.Path)
	}
	if out.engine == EngineSQLite && out.cleanedPath == "" && out.database != "" {
		out.cleanedPath = cleanCanonicalDBPath(norm.Database)
		if out.cleanedPath == "" {
			out.cleanedPath = cleanCanonicalDBPath(parsed.Database)
		}
	}
	if out.username == "" {
		out.username = strings.ToLower(strings.TrimSpace(parsed.Username))
	}
	return out
}

func candidateFingerprint(c DiscoveredDatabaseCandidate) string {
	cfg := c.SuggestedConfig
	if cfg.Engine == "" {
		cfg = ConnectionConfig{
			Engine:                   c.Engine,
			Host:                     c.Host,
			Port:                     c.Port,
			Database:                 c.Database,
			Schema:                   c.Schema,
			Path:                     c.Path,
			Username:                 c.Username,
			URLOverride:              c.URL,
			ConnectionStringOverride: c.ConnectionString,
		}
	}
	f := canonicalFieldsFromConfig(cfg)
	if f.engine == EngineSQLite {
		if f.cleanedPath != "" {
			return strings.Join([]string{f.engine, "", "0", "", "", f.cleanedPath, ""}, "|")
		}
		return strings.Join([]string{f.engine, "", "0", "", "", "", strings.TrimSpace(firstNonEmpty(c.URL, c.ConnectionString))}, "|")
	}
	if f.host == "" && f.cleanedPath == "" && f.database == "" {
		fallback := strings.TrimSpace(firstNonEmpty(c.URL, c.ConnectionString, cfg.URLOverride, cfg.ConnectionStringOverride))
		return strings.Join([]string{f.engine, "", strconv.Itoa(f.port), "", f.schema, "", f.username, fallback}, "|")
	}
	return strings.Join([]string{f.engine, f.host, strconv.Itoa(f.port), f.database, f.schema, f.cleanedPath, f.username}, "|")
}

func candidateStableID(fp string) string {
	sum := sha256.Sum256([]byte(fp))
	return "cand_" + hex.EncodeToString(sum[:6])
}

func isHigherRankedCandidate(a, b DiscoveredDatabaseCandidate) bool {
	if pa, pb := sourcePriority(a.SourceType), sourcePriority(b.SourceType); pa != pb {
		return pa > pb
	}
	if ca, cb := confidencePriority(a.Confidence), confidencePriority(b.Confidence); ca != cb {
		return ca > cb
	}
	if (a.Password != "") != (b.Password != "") {
		return a.Password != ""
	}
	if len(a.DriverLibs) != len(b.DriverLibs) {
		return len(a.DriverLibs) > len(b.DriverLibs)
	}
	return a.NameHint < b.NameHint
}

func mergeCandidateSecondaryFields(primary, secondary DiscoveredDatabaseCandidate) DiscoveredDatabaseCandidate {
	out := primary
	if out.Password == "" && secondary.Password != "" {
		out.Password = secondary.Password
		if out.DecryptedVia == "" {
			out.DecryptedVia = secondary.DecryptedVia
		}
		if out.RawEncryptedValue == "" {
			out.RawEncryptedValue = secondary.RawEncryptedValue
		}
	} else {
		if out.DecryptedVia == "" && secondary.DecryptedVia != "" {
			out.DecryptedVia = secondary.DecryptedVia
		}
		if out.RawEncryptedValue == "" && secondary.RawEncryptedValue != "" {
			out.RawEncryptedValue = secondary.RawEncryptedValue
		}
	}
	if out.Username == "" {
		out.Username = secondary.Username
	}
	if out.DriverClass == "" {
		out.DriverClass = secondary.DriverClass
	}
	if len(out.DriverLibs) == 0 && len(secondary.DriverLibs) > 0 {
		out.DriverLibs = append([]string(nil), secondary.DriverLibs...)
	}
	if out.PoolType == "" {
		out.PoolType = secondary.PoolType
	}
	if out.PoolLocator == nil && secondary.PoolLocator != nil {
		loc := secondary.PoolLocator.Normalized()
		out.PoolLocator = &loc
		out.Borrowable = true
	} else if out.PoolLocator != nil {
		out.Borrowable = true
	}
	if out.URL == "" {
		out.URL = secondary.URL
	}
	if out.ConnectionString == "" {
		out.ConnectionString = secondary.ConnectionString
	}
	if len(secondary.Properties) > 0 {
		if out.Properties == nil {
			out.Properties = map[string]string{}
		}
		for k, v := range secondary.Properties {
			if _, exists := out.Properties[k]; !exists {
				out.Properties[k] = v
			}
		}
	}
	return out
}

func matchExistingConnection(cand DiscoveredDatabaseCandidate, existingConns []Connection) string {
	cf := canonicalFieldsFromConfig(cand.SuggestedConfig)
	candURL := strings.TrimSpace(cand.SuggestedConfig.URLOverride)
	candCS := strings.TrimSpace(cand.SuggestedConfig.ConnectionStringOverride)
	for _, conn := range existingConns {
		ef := canonicalFieldsFromConfig(conn.ConnectionConfig)
		if !strings.EqualFold(ef.engine, cf.engine) {
			continue
		}
		if cf.engine == EngineSQLite {
			if cf.cleanedPath != "" && cf.cleanedPath == ef.cleanedPath {
				return conn.ID
			}
			if candURL != "" && candURL == strings.TrimSpace(conn.URLOverride) {
				return conn.ID
			}
			continue
		}
		if cf.engine == EngineGeneric {
			if cf.cleanedPath != "" && ef.cleanedPath != "" && cf.cleanedPath == ef.cleanedPath {
				return conn.ID
			}
			if cf.host != "" && cf.host == ef.host && cf.port == ef.port && cf.database == ef.database && (cf.username == "" || ef.username == "" || cf.username == ef.username) {
				return conn.ID
			}
			if cf.host == "" && cf.cleanedPath == "" && cf.database != "" && cf.database == ef.database && cf.schema == ef.schema {
				// Embedded in-memory generic databases (e.g. jdbc:h2:mem:testdb vs jdbc:derby:memory:testdb)
				cDrv := ""
				eDrv := ""
				if cand.SuggestedConfig.Java != nil {
					cDrv = strings.ToLower(strings.TrimSpace(cand.SuggestedConfig.Java.DriverClass))
				}
				if conn.Java != nil {
					eDrv = strings.ToLower(strings.TrimSpace(conn.Java.DriverClass))
				}
				if cDrv == "" || eDrv == "" || cDrv == eDrv {
					return conn.ID
				}
			}
			if candURL != "" && candURL == strings.TrimSpace(conn.URLOverride) {
				return conn.ID
			}
			if candCS != "" && candCS == strings.TrimSpace(conn.ConnectionStringOverride) {
				return conn.ID
			}
			continue
		}
		if cf.host != "" && cf.host == ef.host && cf.port == ef.port && cf.database == ef.database && cf.username == ef.username && (cf.schema == "" || ef.schema == "" || cf.schema == ef.schema) {
			return conn.ID
		}
		if candURL != "" && candURL == strings.TrimSpace(conn.URLOverride) {
			return conn.ID
		}
		if candCS != "" && candCS == strings.TrimSpace(conn.ConnectionStringOverride) {
			return conn.ID
		}
	}
	return ""
}

// NormalizeSiteInspection parses URLs/connection strings, enriches driver libraries, deduplicates by fingerprint,
// builds SuggestedConfig, and matches against existing saved connections.
func NormalizeSiteInspection(siteID, runtime string, raw *SiteInspectionResult, existingConns []Connection) *SiteInspectionResult {
	out := &SiteInspectionResult{
		Kind:       "site_db_inspection",
		SiteID:     siteID,
		Candidates: []DiscoveredDatabaseCandidate{},
	}
	if raw != nil {
		out.Runtime = raw.Runtime
		out.AvailableDrivers = append([]DiscoveredDriverInfo(nil), raw.AvailableDrivers...)
		out.Warnings = append([]string(nil), raw.Warnings...)
		out.ElapsedMS = raw.ElapsedMS
	}
	if out.Runtime == nil && strings.TrimSpace(runtime) != "" {
		out.Runtime = &RuntimeInfo{Language: strings.ToLower(strings.TrimSpace(runtime))}
	} else if out.Runtime != nil && out.Runtime.Language == "" && strings.TrimSpace(runtime) != "" {
		out.Runtime.Language = strings.ToLower(strings.TrimSpace(runtime))
	}
	if raw == nil || len(raw.Candidates) == 0 {
		return out
	}

	effectiveRT := strings.ToLower(strings.TrimSpace(runtime))
	if effectiveRT == "" && out.Runtime != nil {
		effectiveRT = strings.ToLower(strings.TrimSpace(out.Runtime.Language))
	}

	byFP := make(map[string]DiscoveredDatabaseCandidate, len(raw.Candidates))
	for _, rawCand := range raw.Candidates {
		cand := rawCand
		if cand.PoolLocator != nil {
			loc := cand.PoolLocator.Normalized()
			cand.PoolLocator = &loc
			cand.Borrowable = true
		}
		sug := BuildSuggestedConfig(effectiveRT, cand, out.AvailableDrivers)
		cand.Engine = sug.Engine
		cand.Host = sug.Host
		cand.Port = sug.Port
		cand.Database = sug.Database
		cand.Schema = sug.Schema
		cand.Path = sug.Path
		cand.Username = sug.Username
		cand.Password = sug.Password
		cand.NameHint = sug.Name
		if cand.URL == "" && sug.URLOverride != "" {
			cand.URL = sug.URLOverride
		}
		if cand.ConnectionString == "" && sug.ConnectionStringOverride != "" {
			cand.ConnectionString = sug.ConnectionStringOverride
		}
		if sug.Java != nil {
			if cand.DriverClass == "" {
				cand.DriverClass = sug.Java.DriverClass
			}
			if len(cand.DriverLibs) == 0 && len(sug.Java.DriverLibs) > 0 {
				cand.DriverLibs = append([]string(nil), sug.Java.DriverLibs...)
			}
		}
		if cand.Confidence == "" {
			switch sourcePriority(cand.SourceType) {
			case 6, 5:
				cand.Confidence = "high"
			case 4, 3, 2:
				cand.Confidence = "medium"
			default:
				cand.Confidence = "low"
			}
		}
		cand.SuggestedConfig = sug

		fp := candidateFingerprint(cand)
		if existing, exists := byFP[fp]; exists {
			var winner, loser DiscoveredDatabaseCandidate
			if isHigherRankedCandidate(cand, existing) {
				winner, loser = cand, existing
			} else {
				winner, loser = existing, cand
			}
			winner = mergeCandidateSecondaryFields(winner, loser)
			winner.SuggestedConfig = BuildSuggestedConfig(effectiveRT, winner, out.AvailableDrivers)
			byFP[fp] = winner
		} else {
			byFP[fp] = cand
		}
	}

	deduped := make([]DiscoveredDatabaseCandidate, 0, len(byFP))
	for fp, cand := range byFP {
		if strings.TrimSpace(cand.ID) == "" {
			cand.ID = candidateStableID(fp)
		}
		if matchedID := matchExistingConnection(cand, existingConns); matchedID != "" {
			cand.AlreadySaved = true
			cand.MatchedConnectionID = matchedID
		} else {
			cand.AlreadySaved = false
			cand.MatchedConnectionID = ""
		}
		deduped = append(deduped, cand)
	}

	sort.Slice(deduped, func(i, j int) bool {
		if pi, pj := sourcePriority(deduped[i].SourceType), sourcePriority(deduped[j].SourceType); pi != pj {
			return pi > pj
		}
		if ci, cj := confidencePriority(deduped[i].Confidence), confidencePriority(deduped[j].Confidence); ci != cj {
			return ci > cj
		}
		if deduped[i].NameHint != deduped[j].NameHint {
			return deduped[i].NameHint < deduped[j].NameHint
		}
		return deduped[i].ID < deduped[j].ID
	})

	out.Candidates = deduped
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cleanUniqueStrings(in []string) []string {
	var out []string
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}
