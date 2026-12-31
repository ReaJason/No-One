package dbmanager

import (
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
)

func buildNodeConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	family := cfg.EffectiveDialectFamily()
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	host := cfg.Host
	port := cfg.Port
	database := cfg.Database
	if cfg.Engine == EngineSQLite && cfg.Path != "" {
		database = cfg.Path
	}
	schema := cfg.Schema
	user := cfg.Username
	pass := cfg.Password
	sslMode := cfg.SSLMode
	charset := cfg.Charset
	caCertPath := cfg.CACertPath

	rawOverride := strings.TrimSpace(cfg.URLOverride)
	if rawOverride == "" {
		rawOverride = strings.TrimSpace(cfg.ConnectionStringOverride)
	}
	if rawOverride != "" {
		if parsed, ok := parseNodeOverrideURL(rawOverride, cfg.Engine); ok {
			if parsed.host != "" {
				host = parsed.host
			}
			if parsed.port > 0 {
				port = parsed.port
			}
			if parsed.database != "" {
				database = parsed.database
			}
			if parsed.schema != "" && schema == "" {
				schema = parsed.schema
			}
			if parsed.user != "" && user == "" {
				user = parsed.user
			}
			if parsed.pass != "" && pass == "" {
				pass = parsed.pass
			}
			if parsed.sslMode != "" && sslMode == "" {
				sslMode = parsed.sslMode
			}
			if parsed.caCertPath != "" && caCertPath == "" {
				caCertPath = parsed.caCertPath
			}
			if parsed.charset != "" && charset == "" {
				charset = parsed.charset
			}
			for k, v := range parsed.props {
				setDefaultProp(props, k, v)
			}
		}
	}

	backend := ""
	cliPath := ""
	var cliArgs []string
	var explicitTLSVerify *bool
	if cfg.NodeJS != nil {
		backend = strings.ToLower(strings.TrimSpace(cfg.NodeJS.Backend))
		cliPath = strings.TrimSpace(cfg.NodeJS.CLIPath)
		cliArgs = append([]string(nil), cfg.NodeJS.CLIArgs...)
		if cfg.NodeJS.AllowPublicKeyRetrieval {
			props["allowPublicKeyRetrieval"] = "true"
		}
		if cfg.NodeJS.TLSVerify != nil {
			v := *cfg.NodeJS.TLSVerify
			explicitTLSVerify = &v
			props["tls_verify"] = strconv.FormatBool(v)
		}
	}
	if backend == "" && len(spec.NodeBackends) > 0 && cfg.Engine != EngineSQLite {
		backend = spec.NodeBackends[0]
	}

	effectiveVerify := cfg.SSLVerify
	if explicitTLSVerify != nil {
		effectiveVerify = *explicitTLSVerify
	} else if cfg.SSLVerify {
		props["tls_verify"] = "true"
	}

	switch family {
	case FamilyMySQL:
		if sslMode != "" || effectiveVerify {
			normMode := normalizeMySQLSSLMode(sslMode, effectiveVerify)
			props["ssl_mode"] = normMode
			props["sslMode"] = normMode
			props["sslmode"] = normMode
		}
	case FamilyPostgreSQL:
		if sslMode != "" || effectiveVerify {
			normMode := normalizePGSSLMode(sslMode, effectiveVerify)
			props["ssl_mode"] = normMode
			props["sslmode"] = normMode
			props["sslMode"] = normMode
		}
	default:
		if sslMode != "" {
			props["ssl_mode"] = sslMode
			props["sslmode"] = sslMode
		}
	}

	if caCertPath != "" {
		props["ca_cert_path"] = caCertPath
	}
	if family == FamilyMySQL {
		normalizeMySQLNativeCharsetProps(props, "charset", "characterencoding")
		charset = normalizeMySQLNativeCharset(charset)
	}
	if charset != "" {
		props["charset"] = charset
	}

	var libs []string
	if cliPath != "" {
		libs = append(libs, cliPath)
		props["cli_path"] = cliPath
	}
	if len(cliArgs) > 0 {
		props["cli_args"] = strings.Join(cliArgs, " ")
	}

	var after []string
	switch cfg.Engine {
	case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
		if schema != "" {
			after = append(after, "SET search_path TO "+QuoteIdent(FamilyPostgreSQL, schema))
		}
		if cfg.QueryTimeoutMS > 0 {
			after = append(after, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
		}
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           family,
		Backend:          backend,
		URL:              cfg.URLOverride,
		ConnStr:          cfg.ConnectionStringOverride,
		Driver:           cliPath,
		Libs:             libs,
		Host:             host,
		Port:             port,
		Database:         database,
		Schema:           schema,
		User:             user,
		Pass:             pass,
		Props:            props,
		After:            after,
		ConnectTimeoutMS: cfg.ConnectTimeoutMS,
		QueryTimeoutMS:   cfg.QueryTimeoutMS,
		ReadOnly:         cfg.ReadOnly,
		PreviewBytes:     DefaultPreviewBytes,
	}, nil
}

type nodeParsedOverride struct {
	host       string
	port       int
	database   string
	schema     string
	user       string
	pass       string
	sslMode    string
	caCertPath string
	charset    string
	props      map[string]string
}

func parseNodeOverrideURL(raw, engine string) (nodeParsedOverride, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nodeParsedOverride{}, false
	}
	body := trimmed
	if strings.HasPrefix(strings.ToLower(body), "jdbc:") {
		body = body[5:]
	}
	lower := strings.ToLower(body)
	if strings.HasPrefix(lower, "sqlite:") {
		rest := strings.TrimPrefix(body[7:], "//")
		pathPart, _, _ := strings.Cut(rest, "?")
		return nodeParsedOverride{database: pathPart}, pathPart != ""
	}
	schemeIdx := strings.Index(body, "://")
	if schemeIdx <= 0 {
		return nodeParsedOverride{}, false
	}
	u, err := url.Parse("http://" + body[schemeIdx+3:])
	if err != nil {
		return nodeParsedOverride{}, false
	}
	out := nodeParsedOverride{
		host:     u.Hostname(),
		database: strings.TrimPrefix(u.Path, "/"),
		props:    make(map[string]string),
	}
	if p := u.Port(); p != "" {
		if n, convErr := strconv.Atoi(p); convErr == nil && n > 0 && n <= 65535 {
			out.port = n
		}
	}
	if u.User != nil {
		out.user = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			out.pass = pw
		}
	}
	for k, vals := range u.Query() {
		if len(vals) == 0 {
			continue
		}
		val := vals[0]
		switch strings.ToLower(k) {
		case "user", "username":
			if out.user == "" {
				out.user = val
			}
		case "password":
			if out.pass == "" {
				out.pass = val
			}
		case "sslmode", "ssl_mode":
			out.sslMode = val
		case "usessl":
			if out.sslMode == "" && strings.EqualFold(val, "false") {
				out.sslMode = "DISABLED"
			}
		case "sslrootcert", "ca_cert_path", "sslca":
			out.caCertPath = val
		case "charset", "characterencoding", "client_encoding":
			out.charset = val
		case "currentschema", "schema":
			out.schema = val
		default:
			out.props[k] = val
		}
	}
	if out.host == "" && out.database == "" {
		return nodeParsedOverride{}, false
	}
	if out.port == 0 {
		if spec, ok := LookupEngine(engine); ok && spec.DefaultPort > 0 {
			out.port = spec.DefaultPort
		}
	}
	return out, true
}
