package dbmanager

import (
	"fmt"
	"maps"
	"strings"
)

func buildPHPConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	backendOrder := spec.PHPBackends
	var odbcDSN, odbcDriver string
	if cfg.PHP != nil {
		if len(cfg.PHP.BackendOrder) > 0 {
			backendOrder = cfg.PHP.BackendOrder
		}
		odbcDSN = strings.TrimSpace(cfg.PHP.ODBCDSN)
		odbcDriver = strings.TrimSpace(cfg.PHP.ODBCDriver)
	}
	backend := ""
	if len(backendOrder) > 0 {
		backend = strings.Join(backendOrder, ",")
	}
	family := cfg.EffectiveDialectFamily()
	if family == FamilyMySQL {
		normalizeMySQLNativeCharsetProps(props, "charset", "characterencoding")
	}
	if cfg.Charset != "" {
		cs := cfg.Charset
		if family == FamilyMySQL {
			cs = normalizeMySQLNativeCharset(cs)
		}
		props["charset"] = cs
	}
	if cfg.SSLVerify {
		props["ssl_verify"] = "true"
	}
	if cfg.CACertPath != "" {
		props["ca_cert_path"] = cfg.CACertPath
	}

	switch family {
	case FamilyMySQL:
		if cfg.SSLMode != "" || cfg.SSLVerify {
			mode := normalizeMySQLSSLMode(cfg.SSLMode, cfg.SSLVerify)
			props["ssl_mode"] = mode
			props["sslMode"] = mode
			props["sslmode"] = mode
		}
	case FamilyPostgreSQL:
		if cfg.SSLMode != "" || cfg.SSLVerify {
			mode := normalizePGSSLMode(cfg.SSLMode, cfg.SSLVerify)
			props["ssl_mode"] = mode
			props["sslmode"] = mode
		}
	case FamilySQLServer:
		if cfg.SSLMode != "" || cfg.SSLVerify {
			enc, tsc := normalizeSQLServerTLS(cfg.SSLMode, cfg.SSLVerify)
			props["ssl_mode"] = cfg.SSLMode
			if enc {
				props["encrypt"] = "true"
			} else {
				props["encrypt"] = "false"
			}
			if tsc {
				props["TrustServerCertificate"] = "true"
			} else {
				props["TrustServerCertificate"] = "false"
			}
		}
	default:
		if cfg.SSLMode != "" {
			props["ssl_mode"] = cfg.SSLMode
		}
	}

	oracleAddrMode, oracleLoginMode := cfg.EffectiveOracleOptions()
	if cfg.Engine == EngineOracle && (oracleLoginMode == "sysdba" || oracleLoginMode == "sysoper") {
		setDefaultProp(props, "internal_logon", oracleLoginMode)
	}

	dsn := cfg.ConnectionStringOverride
	if dsn == "" && cfg.URLOverride != "" {
		dsn = cfg.URLOverride
	}
	if dsn != "" && family == FamilyMySQL {
		dsn = normalizeMySQLPDODSNCharset(dsn)
	}
	var after []string

	if dsn == "" {
		switch {
		case odbcDSN != "":
			dsn = "odbc:" + odbcDSN
		case odbcDriver != "":
			dsn = fmt.Sprintf("odbc:Driver={%s};Server=%s;Port=%d;Database=%s;", odbcDriver, cfg.Host, cfg.Port, cfg.Database)
		default:
			switch cfg.Engine {
			case EngineMySQL, EngineMariaDB, EngineGaussDBMySQL:
				cs := normalizeMySQLNativeCharset(cfg.Charset)
				if cs == "" {
					if v, ok := getPropFold(props, "charset"); ok && strings.TrimSpace(v) != "" {
						cs = normalizeMySQLNativeCharset(v)
					} else if v, ok := getPropFold(props, "characterEncoding"); ok && strings.TrimSpace(v) != "" {
						cs = normalizeMySQLNativeCharset(v)
					}
				}
				if cs == "" {
					cs = "utf8mb4"
				}
				dsn = fmt.Sprintf("mysql:host=%s;port=%d;dbname=%s;charset=%s", cfg.Host, cfg.Port, cfg.Database, cs)
			case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
				dsn = fmt.Sprintf("pgsql:host=%s;port=%d;dbname=%s", cfg.Host, cfg.Port, cfg.Database)
				if sslMode := normalizePGSSLMode(cfg.SSLMode, cfg.SSLVerify); sslMode != "" {
					dsn += ";sslmode=" + sslMode
				}
				if cfg.CACertPath != "" {
					dsn += ";sslrootcert=" + cfg.CACertPath
				}
				if cfg.Schema != "" {
					after = append(after, "SET search_path TO "+QuoteIdent(FamilyPostgreSQL, cfg.Schema))
				}
				if cfg.QueryTimeoutMS > 0 {
					after = append(after, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
				}
			case EngineOracle:
				oraCharset := phpOracleCharset(cfg.Charset)
				dbname := fmt.Sprintf("//%s:%d/%s", cfg.Host, cfg.Port, cfg.Database)
				if oracleAddrMode == "sid" {
					dbname = fmt.Sprintf("(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=%s)(PORT=%d))(CONNECT_DATA=(SID=%s)))",
						cfg.Host, cfg.Port, cfg.Database)
				}
				dsn = fmt.Sprintf("oci:dbname=%s;charset=%s", dbname, oraCharset)
				props["oracle_charset"] = oraCharset
				if cfg.Schema != "" {
					after = append(after, "ALTER SESSION SET CURRENT_SCHEMA = "+QuoteIdent(FamilyOracle, cfg.Schema))
				}
			case EngineSQLServer:
				enc, tsc := normalizeSQLServerTLS(cfg.SSLMode, cfg.SSLVerify)
				encVal := "0"
				if enc {
					encVal = "1"
				}
				tscVal := "0"
				if tsc {
					tscVal = "1"
				}
				dsn = fmt.Sprintf("sqlsrv:Server=%s,%d;Database=%s;Encrypt=%s;TrustServerCertificate=%s",
					cfg.Host, cfg.Port, cfg.Database, encVal, tscVal)
			case EngineSQLite:
				targetPath := cfg.Path
				if targetPath == "" {
					targetPath = cfg.Database
				}
				dsn = "sqlite:" + targetPath
				busyTimeoutMS := max(cfg.ConnectTimeoutMS, cfg.QueryTimeoutMS)
				after = append(after, fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeoutMS))
			case EngineDM:
				drv := "DM8 ODBC DRIVER"
				dsn = fmt.Sprintf("odbc:Driver={%s};Server=%s;Port=%d;", drv, cfg.Host, cfg.Port)
				targetSchema := cfg.Schema
				if targetSchema == "" {
					targetSchema = cfg.Database
				}
				if targetSchema != "" {
					dsn += fmt.Sprintf("Schema=%s;", targetSchema)
					after = append(after, "SET SCHEMA "+QuoteIdent(FamilyOracle, targetSchema))
				}
			}
		}
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           family,
		Backend:          backend,
		DSN:              dsn,
		Driver:           odbcDriver,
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

func phpOracleCharset(charset string) string {
	cs := strings.TrimSpace(charset)
	if cs == "" {
		return "AL32UTF8"
	}
	switch strings.ToUpper(strings.ReplaceAll(cs, "-", "")) {
	case "UTF8", "UTF8MB4":
		return "AL32UTF8"
	default:
		return cs
	}
}
