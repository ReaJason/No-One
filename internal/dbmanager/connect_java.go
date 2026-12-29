package dbmanager

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
)

func buildJavaConnectionSpec(cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	spec, _ := LookupEngine(cfg.Engine)
	props := make(map[string]string)
	maps.Copy(props, cfg.Properties)

	if cfg.Username != "" {
		props["user"] = cfg.Username
	}
	if cfg.Password != "" {
		props["password"] = cfg.Password
	}

	driver := ""
	driverExplicit := false
	var libs []string
	if cfg.Java != nil {
		driver = strings.TrimSpace(cfg.Java.DriverClass)
		driverExplicit = driver != ""
		for _, rawLib := range cfg.Java.DriverLibs {
			trimmed := strings.TrimSpace(rawLib)
			if trimmed == "" {
				continue
			}
			// Preserve jar:<jar_id> / jar_* memory JAR references verbatim without path normalization.
			libs = append(libs, trimmed)
		}
	}
	oracleAddrMode, oracleLoginMode := cfg.EffectiveOracleOptions()
	if driver == "" && cfg.Java != nil && cfg.Java.PoolLocator != nil {
		driver = strings.TrimSpace(cfg.Java.PoolLocator.DriverClass)
	}
	if driver == "" && len(spec.JavaDrivers) > 0 {
		driver = spec.JavaDrivers[0]
	}

	out := &PluginConnectionSpec{
		Engine:           cfg.Engine,
		Family:           cfg.EffectiveDialectFamily(),
		Backend:          driver,
		Driver:           driver,
		DriverExplicit:   driverExplicit,
		Libs:             libs,
		Host:             cfg.Host,
		Port:             cfg.Port,
		Database:         cfg.Database,
		Schema:           cfg.Schema,
		User:             cfg.Username,
		Pass:             cfg.Password,
		Props:            props,
		ConnectTimeoutMS: cfg.ConnectTimeoutMS,
		QueryTimeoutMS:   cfg.QueryTimeoutMS,
		ReadOnly:         cfg.ReadOnly,
		PreviewBytes:     DefaultPreviewBytes,
	}

	if cfg.Java != nil && cfg.Java.BorrowFromPool {
		out.BorrowFromPool = true
		if cfg.Java.PoolLocator != nil {
			loc := cfg.Java.PoolLocator.Normalized()
			out.PoolSourceType = loc.SourceType
			out.PoolContextLabel = loc.ContextLabel
			out.PoolBeanName = loc.BeanName
			out.PoolClass = loc.PoolClass
			out.PoolJDBCURL = loc.JDBCURL
			out.PoolIdentityHash = loc.IdentityHash
		}
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else if out.PoolJDBCURL != "" {
			out.URL = out.PoolJDBCURL
		}
		return out, nil
	}

	connectSec := max(1, (cfg.ConnectTimeoutMS+999)/1000)
	querySec := max(1, (cfg.QueryTimeoutMS+999)/1000)

	switch cfg.Engine {
	case EngineMySQL, EngineMariaDB, EngineGaussDBMySQL:
		scheme := "jdbc:mysql://"
		if cfg.Engine == EngineMariaDB && strings.Contains(strings.ToLower(driver), "mariadb") {
			scheme = "jdbc:mariadb://"
		}
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else {
			out.URL = fmt.Sprintf("%s%s:%d/%s", scheme, cfg.Host, cfg.Port, cfg.Database)
		}
		setDefaultProp(props, "connectTimeout", strconv.Itoa(cfg.ConnectTimeoutMS))
		setDefaultProp(props, "socketTimeout", strconv.Itoa(cfg.QueryTimeoutMS))
		if charset := strings.TrimSpace(cfg.Charset); charset != "" {
			if strings.EqualFold(charset, "utf8mb4") || strings.EqualFold(charset, "utf8mb3") || strings.EqualFold(charset, "utf8") {
				charset = "UTF-8"
			}
			setDefaultProp(props, "characterEncoding", charset)
		}
		sslModeInput := cfg.SSLMode
		if sslModeInput == "" {
			if useSSL, ok := getPropFold(props, "useSSL"); ok && strings.EqualFold(strings.TrimSpace(useSSL), "false") {
				sslModeInput = "DISABLED"
			}
		}
		sslMode := normalizeMySQLSSLMode(sslModeInput, cfg.SSLVerify)
		if strings.EqualFold(driver, "com.mysql.jdbc.Driver") {
			if sslMode == "DISABLED" {
				setDefaultProp(props, "useSSL", "false")
			} else {
				setDefaultProp(props, "useSSL", "true")
				setDefaultProp(props, "requireSSL", strconv.FormatBool(sslMode != "PREFERRED"))
				setDefaultProp(props, "verifyServerCertificate", strconv.FormatBool(sslMode == "VERIFY_CA" || sslMode == "VERIFY_IDENTITY"))
			}
		} else {
			setDefaultProp(props, "sslMode", sslMode)
		}
		if sslMode == "DISABLED" || sslMode == "PREFERRED" {
			if _, exists := getPropFold(props, "allowPublicKeyRetrieval"); !exists {
				setDefaultProp(props, "allowPublicKeyRetrieval", "true")
			}
		}
		if cfg.CACertPath != "" {
			setDefaultProp(props, "trustCertificateKeyStoreUrl", cfg.CACertPath)
		}

	case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
		scheme := javaPGScheme(cfg.Engine, driver)
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else {
			out.URL = fmt.Sprintf("%s%s:%d/%s", scheme, cfg.Host, cfg.Port, cfg.Database)
		}
		setDefaultProp(props, "connectTimeout", strconv.Itoa(connectSec))
		setDefaultProp(props, "socketTimeout", strconv.Itoa(querySec))
		setDefaultProp(props, "loginTimeout", strconv.Itoa(connectSec))
		if cfg.Schema != "" {
			setDefaultProp(props, "currentSchema", cfg.Schema)
		}
		if cfg.Charset != "" && cfg.Engine == EngineKingbase {
			setDefaultProp(props, "clientEncoding", cfg.Charset)
		}
		if sslMode := normalizePGSSLMode(cfg.SSLMode, cfg.SSLVerify); sslMode != "" {
			setDefaultProp(props, "sslmode", sslMode)
		}
		if cfg.CACertPath != "" {
			setDefaultProp(props, "sslrootcert", cfg.CACertPath)
		}
		if cfg.ReadOnly {
			setDefaultProp(props, "readOnly", "true")
		}
		if cfg.QueryTimeoutMS > 0 {
			out.After = append(out.After, fmt.Sprintf("SET statement_timeout = %d", cfg.QueryTimeoutMS))
		}

	case EngineOracle:
		switch {
		case cfg.URLOverride != "":
			out.URL = cfg.URLOverride
		case oracleAddrMode == "sid":
			out.URL = fmt.Sprintf("jdbc:oracle:thin:@%s:%d:%s", cfg.Host, cfg.Port, cfg.Database)
		default:
			out.URL = fmt.Sprintf("jdbc:oracle:thin:@//%s:%d/%s", cfg.Host, cfg.Port, cfg.Database)
		}
		if oracleLoginMode == "sysdba" || oracleLoginMode == "sysoper" {
			setDefaultProp(props, "internal_logon", oracleLoginMode)
		}
		setDefaultProp(props, "oracle.net.CONNECT_TIMEOUT", strconv.Itoa(cfg.ConnectTimeoutMS))
		setDefaultProp(props, "oracle.jdbc.ReadTimeout", strconv.Itoa(cfg.QueryTimeoutMS))
		if cfg.Schema != "" {
			out.After = append(out.After, "ALTER SESSION SET CURRENT_SCHEMA = "+QuoteIdent(FamilyOracle, cfg.Schema))
		}

	case EngineDM:
		// DM JDBC URL prohibits appending "/database" after host:port; map database/schema to schema property.
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else {
			out.URL = fmt.Sprintf("jdbc:dm://%s:%d", cfg.Host, cfg.Port)
		}
		targetSchema := cfg.Schema
		if targetSchema == "" {
			targetSchema = cfg.Database
		}
		if targetSchema != "" {
			setDefaultProp(props, "schema", targetSchema)
			out.After = append(out.After, "SET SCHEMA "+QuoteIdent(FamilyOracle, targetSchema))
		}
		setDefaultProp(props, "connectTimeout", strconv.Itoa(cfg.ConnectTimeoutMS))
		setDefaultProp(props, "socketTimeout", strconv.Itoa(cfg.QueryTimeoutMS))

	case EngineSQLite:
		targetPath := cfg.Path
		if targetPath == "" {
			targetPath = cfg.Database
		}
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else {
			out.URL = "jdbc:sqlite:" + targetPath
		}
		if cfg.ReadOnly {
			setDefaultProp(props, "open_mode", "1")
		}
		busyTimeoutMS := max(cfg.ConnectTimeoutMS, cfg.QueryTimeoutMS)
		setDefaultProp(props, "busy_timeout", strconv.Itoa(busyTimeoutMS))
		out.After = append(out.After, fmt.Sprintf("PRAGMA busy_timeout = %d", busyTimeoutMS))

	case EngineSQLServer:
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else {
			encryptBool, trustBool := normalizeSQLServerTLS(cfg.SSLMode, cfg.SSLVerify)
			out.URL = fmt.Sprintf("jdbc:sqlserver://%s:%d;databaseName=%s;encrypt=%t;trustServerCertificate=%t",
				cfg.Host, cfg.Port, cfg.Database, encryptBool, trustBool)
		}
		setDefaultProp(props, "loginTimeout", strconv.Itoa(connectSec))
		setDefaultProp(props, "socketTimeout", strconv.Itoa(cfg.QueryTimeoutMS))
		setDefaultProp(props, "queryTimeout", strconv.Itoa(querySec))

	default:
		if cfg.URLOverride != "" {
			out.URL = cfg.URLOverride
		} else if cfg.ConnectionStringOverride != "" {
			out.URL = cfg.ConnectionStringOverride
		}
	}

	return out, nil
}

func javaPGScheme(engine, driver string) string {
	lower := strings.ToLower(strings.TrimSpace(driver))
	switch engine {
	case EngineOpenGauss:
		if strings.Contains(lower, "postgresql") {
			return "jdbc:postgresql://"
		}
		return "jdbc:opengauss://"
	case EngineGaussDB:
		if strings.Contains(lower, "postgresql") {
			return "jdbc:postgresql://"
		}
		if strings.Contains(lower, "opengauss") {
			return "jdbc:opengauss://"
		}
		return "jdbc:gaussdb://"
	case EngineKingbase:
		if lower == "com.kingbase.driver" {
			return "jdbc:kingbase://"
		}
		return "jdbc:kingbase8://"
	default:
		return "jdbc:postgresql://"
	}
}

func setDefaultProp(props map[string]string, key, val string) {
	if _, exists := props[key]; !exists && val != "" {
		props[key] = val
	}
}

func getPropFold(props map[string]string, key string) (string, bool) {
	for k, v := range props {
		if strings.EqualFold(k, key) {
			return v, true
		}
	}
	return "", false
}

func normalizeSQLServerTLS(mode string, verify bool) (encrypt, trustServerCertificate bool) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "disable", "disabled", "off", "false", "none":
		return false, true
	case "trust":
		return true, true
	case "verify-ca", "verify_ca", "verify-full", "verify_full", "verify-identity", "verify_identity":
		return true, false
	case "require", "required":
		return true, !verify
	default:
		if verify {
			return true, false
		}
		return false, true
	}
}

func normalizeMySQLSSLMode(mode string, verify bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "disable", "disabled", "off", "false", "none":
		return "DISABLED"
	case "require", "required":
		return "REQUIRED"
	case "verify-ca", "verify_ca":
		return "VERIFY_CA"
	case "verify-full", "verify_identity", "verify-identity":
		return "VERIFY_IDENTITY"
	case "prefer", "preferred", "":
		if verify {
			return "VERIFY_IDENTITY"
		}
		return "PREFERRED"
	default:
		return strings.ToUpper(strings.TrimSpace(mode))
	}
}

func normalizePGSSLMode(mode string, verify bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "disable", "disabled", "off", "false", "none":
		return "disable"
	case "allow":
		return "allow"
	case "prefer", "preferred":
		return "prefer"
	case "require", "required":
		return "require"
	case "verify-ca", "verify_ca":
		return "verify-ca"
	case "verify-full", "verify_full", "verify-identity", "verify_identity":
		return "verify-full"
	case "":
		if verify {
			return "verify-full"
		}
		return "prefer"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}
