package dbmanager

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
)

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
	parsed := parseCandidateConnectionStrings(cand)
	engine := resolveCandidateEngine(cand, parsed)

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

	engine, driverClass, urlOverride = resolveEmbeddedLocalJDBC(engine, driverClass, urlOverride, dbPath, cand.URL)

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

	cfg := ConnectionConfig{
		Name:                     buildCandidateConnectionName(cand.NameHint, engine, dbName, dbPath, host, port),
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
	applyRuntimeSuggestedOptions(&cfg, rt, cand, parsed, drivers, props, driverClass, driverLibs)
	return cfg.Normalized()
}

func parseCandidateConnectionStrings(cand DiscoveredDatabaseCandidate) ParsedConnectionInfo {
	var parsed ParsedConnectionInfo
	if strings.TrimSpace(cand.URL) != "" {
		parsed = ParseConnectionURL(cand.URL)
	}
	if strings.TrimSpace(cand.ConnectionString) != "" {
		parsedCS := ParseConnectionURL(cand.ConnectionString)
		parsed = mergeParsedConnectionInfo(parsed, parsedCS)
	}
	return parsed
}

func resolveCandidateEngine(cand DiscoveredDatabaseCandidate, parsed ParsedConnectionInfo) string {
	engine := strings.ToLower(strings.TrimSpace(cand.Engine))
	if (engine == "" || engine == EngineGeneric) && parsed.Engine != "" {
		engine = parsed.Engine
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
		return EngineGeneric
	}
	return engine
}

func resolveEmbeddedLocalJDBC(engine, driverClass, urlOverride, dbPath, candURL string) (string, string, string) {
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
	if engine == EngineGeneric && urlOverride == "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(candURL)), "jdbc:") {
		urlOverride = strings.TrimSpace(candURL)
	}
	return engine, driverClass, urlOverride
}

func applyRuntimeSuggestedOptions(
	cfg *ConnectionConfig,
	rt string,
	cand DiscoveredDatabaseCandidate,
	parsed ParsedConnectionInfo,
	drivers []DiscoveredDriverInfo,
	props map[string]string,
	driverClass string,
	driverLibs []string,
) {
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
			if loc.JDBCURL == "" && cfg.URLOverride != "" {
				loc.JDBCURL = cfg.URLOverride
			}
			if cfg.Password == "" || (cfg.Host == "" && cfg.Path == "" && cfg.URLOverride == "") {
				javaOpts.BorrowFromPool = true
			}
		}
		cfg.Java = javaOpts
	}
	if rt == "dotnet" {
		provider := firstNonEmpty(parsed.Provider, props["provider"])
		if provider == "" {
			for _, d := range drivers {
				if d.Provider != "" && (strings.EqualFold(d.EngineHint, cfg.Engine) || d.EngineHint == "") {
					provider = d.Provider
					break
				}
			}
		}
		if provider != "" {
			cfg.DotNet = &DotNetConnectionOptions{Provider: provider}
		}
	}
	if rt == "asp" && (cfg.ConnectionStringOverride != "" || parsed.Provider != "") {
		cfg.ASP = &ASPConnectionOptions{
			Provider:                 parsed.Provider,
			ConnectionStringOverride: cfg.ConnectionStringOverride,
		}
	}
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

	slices.SortFunc(deduped, func(a, b DiscoveredDatabaseCandidate) int {
		return cmp.Or(
			cmp.Compare(sourcePriority(b.SourceType), sourcePriority(a.SourceType)),
			cmp.Compare(confidencePriority(b.Confidence), confidencePriority(a.Confidence)),
			cmp.Compare(a.NameHint, b.NameHint),
			cmp.Compare(a.ID, b.ID),
		)
	})

	out.Candidates = deduped
	return out
}
