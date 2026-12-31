package dbmanager

import (
	"fmt"
	"maps"
	"strings"
)

func buildDotNetConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	provider := ""
	var libs []string
	if cfg.DotNet != nil {
		provider = strings.TrimSpace(cfg.DotNet.Provider)
		libs = append([]string(nil), cfg.DotNet.ProviderPaths...)
	}
	if provider == "" && len(spec.DotNetProviders) > 0 {
		provider = spec.DotNetProviders[0]
	}

	connectSec := max(1, (cfg.ConnectTimeoutMS+999)/1000)
	querySec := max(1, (cfg.QueryTimeoutMS+999)/1000)

	family := cfg.EffectiveDialectFamily()
	if family == FamilyMySQL {
		normalizeMySQLNativeCharsetProps(props, "charset", "character set", "characterset")
	}

	connStr := cfg.ConnectionStringOverride
	if connStr == "" && cfg.URLOverride != "" {
		connStr = cfg.URLOverride
	}
	if connStr != "" && family == FamilyMySQL {
		connStr = normalizeMySQLSemicolonCharset(connStr, "charset", "character set", "characterset")
	}
	var after []string

	if connStr == "" {
		switch cfg.Engine {
		case EngineSQLServer:
			encryptBool, trustBool := normalizeSQLServerTLS(cfg.SSLMode, cfg.SSLVerify)
			encrypt := "False"
			if encryptBool {
				encrypt = "True"
			}
			trustCert := "False"
			if trustBool {
				trustCert = "True"
			}
			connStr = fmt.Sprintf("Server=%s,%d;Database=%s;User Id=%s;Password=%s;Encrypt=%s;TrustServerCertificate=%s;Connection Timeout=%d",
				cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), encrypt, trustCert, connectSec)

		case EngineMySQL, EngineMariaDB, EngineGaussDBMySQL:
			sslMode := dotnetMySQLSSLMode(cfg.SSLMode, cfg.SSLVerify)
			connStr = fmt.Sprintf("Server=%s;Port=%d;Database=%s;Uid=%s;Pwd=%s;SslMode=%s;ConnectionTimeout=%d;DefaultCommandTimeout=%d",
				cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), sslMode, connectSec, querySec)
			if !hasNormalizedKey(props, "charset", "character set", "characterset") {
				if cs := normalizeMySQLNativeCharset(cfg.Charset); cs != "" {
					connStr += ";CharSet=" + cs
				}
			}
			if cfg.CACertPath != "" {
				connStr += ";SslCa=" + escapeConnVal(cfg.CACertPath)
			}

		case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
			sslMode := dotnetPGSSLMode(cfg.SSLMode, cfg.SSLVerify)
			connStr = fmt.Sprintf("Host=%s;Port=%d;Database=%s;Username=%s;Password=%s;Timeout=%d;Command Timeout=%d;SSL Mode=%s",
				cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), connectSec, querySec, sslMode)
			if cfg.CACertPath != "" {
				connStr += ";Root Certificate=" + escapeConnVal(cfg.CACertPath)
			}
			if cfg.Schema != "" {
				connStr += ";Search Path=" + escapeConnVal(cfg.Schema)
			}
			if cfg.QueryTimeoutMS > 0 {
				after = append(after, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
			}

		case EngineOracle:
			oracleAddrMode, oracleLoginMode := cfg.EffectiveOracleOptions()
			ds := fmt.Sprintf("%s:%d/%s", cfg.Host, cfg.Port, cfg.Database)
			if oracleAddrMode == "sid" {
				ds = fmt.Sprintf("(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=%s)(PORT=%d))(CONNECT_DATA=(SID=%s)))",
					cfg.Host, cfg.Port, cfg.Database)
			}
			connStr = fmt.Sprintf("Data Source=%s;User Id=%s;Password=%s;Connection Timeout=%d",
				escapeConnVal(ds), escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), connectSec)
			if oracleLoginMode == "sysdba" || oracleLoginMode == "sysoper" {
				connStr += ";DBA Privilege=" + strings.ToUpper(oracleLoginMode)
			}
			if cfg.Schema != "" {
				after = append(after, "ALTER SESSION SET CURRENT_SCHEMA = "+QuoteIdent(FamilyOracle, cfg.Schema))
			}

		case EngineSQLite:
			targetPath := cfg.Path
			if targetPath == "" {
				targetPath = cfg.Database
			}
			modePart := ""
			if cfg.ReadOnly {
				if strings.Contains(strings.ToLower(provider), "system.data.sqlite") {
					modePart = ";Read Only=True"
				} else {
					modePart = ";Mode=ReadOnly"
				}
			}
			busyTimeoutMS := max(cfg.ConnectTimeoutMS, cfg.QueryTimeoutMS)
			connStr = fmt.Sprintf("Data Source=%s;Default Timeout=%d%s", targetPath, max(1, (busyTimeoutMS+999)/1000), modePart)
			after = append(after, fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeoutMS))

		case EngineDM:
			connStr = fmt.Sprintf("Server=%s;Port=%d;User Id=%s;Password=%s;Connection Timeout=%d",
				cfg.Host, cfg.Port, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), connectSec)
			targetSchema := cfg.Schema
			if targetSchema == "" {
				targetSchema = cfg.Database
			}
			if targetSchema != "" {
				connStr += ";Schema=" + escapeConnVal(targetSchema)
			}
		}

		for k, v := range props {
			if strings.TrimSpace(k) != "" {
				connStr += fmt.Sprintf(";%s=%s", k, escapeConnVal(v))
			}
		}
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           cfg.EffectiveDialectFamily(),
		Backend:          provider,
		ConnStr:          connStr,
		Driver:           provider,
		Libs:             libs,
		Host:             cfg.Host,
		Port:             cfg.Port,
		Database:         cfg.Database,
		Schema:           cfg.Schema,
		User:             cfg.Username,
		Pass:             cfg.Password,
		Props:            props,
		After:            after,
		ConnectTimeoutMS: cfg.ConnectTimeoutMS,
		QueryTimeoutMS:   cfg.QueryTimeoutMS,
		ReadOnly:         cfg.ReadOnly,
		PreviewBytes:     DefaultPreviewBytes,
	}, nil
}

func escapeConnVal(v string) string {
	if strings.ContainsAny(v, ";=\"'") {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

func dotnetMySQLSSLMode(mode string, verify bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "disable", "disabled", "off", "false", "none":
		return "None"
	case "require", "required":
		return "Required"
	case "verify-ca", "verify_ca":
		return "VerifyCA"
	case "verify-full", "verify_identity", "verify-identity":
		return "VerifyFull"
	default:
		if verify {
			return "VerifyFull"
		}
		return "Preferred"
	}
}

func dotnetPGSSLMode(mode string, verify bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "disable", "disabled", "off", "false", "none":
		return "Disable"
	case "require", "required":
		return "Require"
	case "verify-ca", "verify_ca":
		return "VerifyCA"
	case "verify-full", "verify_identity", "verify-identity":
		return "VerifyFull"
	default:
		if verify {
			return "VerifyFull"
		}
		return "Prefer"
	}
}
