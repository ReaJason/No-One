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
	if cfg.Charset != "" {
		props["charset"] = cfg.Charset
	}
	if cfg.SSLMode != "" {
		props["ssl_mode"] = cfg.SSLMode
	}
	if cfg.CACertPath != "" {
		props["ca_cert_path"] = cfg.CACertPath
	}

	dsn := cfg.ConnectionStringOverride
	if dsn == "" && cfg.URLOverride != "" {
		dsn = cfg.URLOverride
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
				cs := cfg.Charset
				if cs == "" {
					cs = "utf8mb4"
				}
				dsn = fmt.Sprintf("mysql:host=%s;port=%d;dbname=%s;charset=%s", cfg.Host, cfg.Port, cfg.Database, cs)
			case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
				dsn = fmt.Sprintf("pgsql:host=%s;port=%d;dbname=%s", cfg.Host, cfg.Port, cfg.Database)
				if sslMode := normalizePGSSLMode(cfg.SSLMode, cfg.SSLVerify); sslMode != "" {
					dsn += ";sslmode=" + sslMode
				}
				if cfg.Schema != "" {
					after = append(after, "SET search_path TO "+QuoteIdent(FamilyPostgreSQL, cfg.Schema))
				}
				if cfg.QueryTimeoutMS > 0 {
					after = append(after, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
				}
			case EngineOracle:
				dsn = fmt.Sprintf("oci:dbname=//%s:%d/%s;charset=AL32UTF8", cfg.Host, cfg.Port, cfg.Database)
				if cfg.Schema != "" {
					after = append(after, "ALTER SESSION SET CURRENT_SCHEMA = "+QuoteIdent(FamilyOracle, cfg.Schema))
				}
			case EngineSQLServer:
				dsn = fmt.Sprintf("sqlsrv:Server=%s,%d;Database=%s", cfg.Host, cfg.Port, cfg.Database)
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
			}
		}
	}

	return &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           spec.Family,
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
