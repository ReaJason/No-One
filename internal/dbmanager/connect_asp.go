package dbmanager

import (
	"fmt"
	"maps"
	"strings"
)

func buildASPConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	provider := ""
	connStr := cfg.ConnectionStringOverride
	queryTimeoutMS := cfg.QueryTimeoutMS
	if cfg.ASP != nil {
		if p := strings.TrimSpace(cfg.ASP.Provider); p != "" {
			provider = p
		}
		if cs := strings.TrimSpace(cfg.ASP.ConnectionStringOverride); cs != "" {
			connStr = cs
		}
		if cfg.ASP.CommandTimeoutSec > 0 {
			queryTimeoutMS = min(MaxTimeoutMS, cfg.ASP.CommandTimeoutSec*1000)
		}
	}
	if connStr == "" && cfg.URLOverride != "" {
		connStr = cfg.URLOverride
	}
	if provider == "" && len(spec.ASPProviders) > 0 {
		provider = spec.ASPProviders[0]
	}

	var after []string
	if connStr == "" {
		switch cfg.Engine {
		case EngineSQLServer:
			encryptBool, trustBool := normalizeSQLServerTLS(cfg.SSLMode, cfg.SSLVerify)
			encrypt := "no"
			if encryptBool {
				encrypt = "yes"
			}
			trustCert := "no"
			if trustBool {
				trustCert = "yes"
			}
			connStr = fmt.Sprintf("Provider=%s;Server=%s,%d;Database=%s;Uid=%s;Pwd=%s;Encrypt=%s;TrustServerCertificate=%s;",
				provider, cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password), encrypt, trustCert)

		case EngineMySQL, EngineMariaDB, EngineGaussDBMySQL:
			connStr = fmt.Sprintf("Driver={%s};Server=%s;Port=%d;Database=%s;User=%s;Password=%s;Option=3;",
				provider, cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password))

		case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
			connStr = fmt.Sprintf("Driver={%s};Server=%s;Port=%d;Database=%s;Uid=%s;Pwd=%s;",
				provider, cfg.Host, cfg.Port, cfg.Database, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password))
			if cfg.Schema != "" {
				after = append(after, "SET search_path TO "+QuoteIdent(FamilyPostgreSQL, cfg.Schema))
			}

		case EngineOracle:
			oracleAddrMode, oracleLoginMode := cfg.EffectiveOracleOptions()
			ds := fmt.Sprintf("//%s:%d/%s", cfg.Host, cfg.Port, cfg.Database)
			if oracleAddrMode == "sid" {
				ds = fmt.Sprintf("%s:%d:%s", cfg.Host, cfg.Port, cfg.Database)
			}
			connStr = fmt.Sprintf("Provider=%s;Data Source=%s;User ID=%s;Password=%s;",
				provider, ds, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password))
			if oracleLoginMode == "sysdba" || oracleLoginMode == "sysoper" {
				connStr += fmt.Sprintf("DBA Privilege=%s;", strings.ToUpper(oracleLoginMode))
			}

		case EngineSQLite:
			targetPath := cfg.Path
			if targetPath == "" {
				targetPath = cfg.Database
			}
			busyTimeoutMS := max(cfg.ConnectTimeoutMS, queryTimeoutMS)
			connStr = fmt.Sprintf("Driver={%s};Database=%s;", provider, targetPath)
			after = append(after, fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeoutMS))

		case EngineDM:
			connStr = fmt.Sprintf("Driver={%s};Server=%s;Port=%d;Uid=%s;Pwd=%s;",
				provider, cfg.Host, cfg.Port, escapeConnVal(cfg.Username), escapeConnVal(cfg.Password))
		}

		for k, v := range cfg.Properties {
			if strings.TrimSpace(k) != "" {
				connStr += fmt.Sprintf("%s=%s;", k, escapeConnVal(v))
			}
		}
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           cfg.EffectiveDialectFamily(),
		Backend:          provider,
		ConnStr:          connStr,
		Driver:           provider,
		Host:             cfg.Host,
		Port:             cfg.Port,
		Database:         cfg.Database,
		Schema:           cfg.Schema,
		User:             cfg.Username,
		Pass:             cfg.Password,
		Props:            props,
		After:            after,
		ConnectTimeoutMS: cfg.ConnectTimeoutMS,
		QueryTimeoutMS:   queryTimeoutMS,
		ReadOnly:         cfg.ReadOnly,
		PreviewBytes:     DefaultPreviewBytes,
	}, nil
}
