package dbmanager

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type SQLSnippet struct {
	Label string `json:"label"`
	SQL   string `json:"sql"`
}

type RuntimeEngineSupport struct {
	Runtime            string   `json:"runtime"`
	Supported          bool     `json:"supported"`
	Backends           []string `json:"backends,omitempty"`
	DefaultBackend     string   `json:"default_backend,omitempty"`
	RequiresCLIPath    bool     `json:"requires_cli_path,omitempty"`
	SupportsSSL        bool     `json:"supports_ssl"`
	SupportsCACert     bool     `json:"supports_ca_cert"`
	SupportsOracleMode bool     `json:"supports_oracle_mode,omitempty"`
	Note               string   `json:"note,omitempty"`
}

type EngineSpec struct {
	ID                      string                `json:"id"`
	Aliases                 []string              `json:"aliases,omitempty"`
	DisplayName             string                `json:"display_name"`
	ShortName               string                `json:"short_name,omitempty"`
	Family                  string                `json:"family"`
	FileBased               bool                  `json:"file_based,omitempty"`
	DefaultHost             string                `json:"default_host,omitempty"`
	DefaultPort             int                   `json:"default_port"`
	DefaultDatabase         string                `json:"default_database,omitempty"`
	DefaultCharset          string                `json:"default_charset,omitempty"`
	DefaultConnectTimeoutMS int                   `json:"default_connect_timeout_ms"`
	DefaultQueryTimeoutMS   int                   `json:"default_query_timeout_ms"`
	SSLModes                []string              `json:"ssl_modes,omitempty"`
	DefaultSQL              string                `json:"default_sql,omitempty"`
	CommonSQL               []SQLSnippet          `json:"common_sql,omitempty"`
	JavaDrivers             []string              `json:"java_drivers,omitempty"`
	DotNetProviders         []string              `json:"dotnet_providers,omitempty"`
	PHPBackends             []string              `json:"php_backends,omitempty"`
	NodeBackends            []string              `json:"node_backends,omitempty"`
	ASPProviders            []string              `json:"asp_providers,omitempty"`
	RuntimeSupport          *RuntimeEngineSupport `json:"runtime_support,omitempty"`
}

var engineAliases = map[string]string{
	"mysql5":        EngineMySQL,
	"mysql8":        EngineMySQL,
	"maria":         EngineMariaDB,
	"postgres":      EnginePostgreSQL,
	"pgsql":         EnginePostgreSQL,
	"pg":            EnginePostgreSQL,
	"ora":           EngineOracle,
	"oracle11":      EngineOracle,
	"oracle12":      EngineOracle,
	"dameng":        EngineDM,
	"dm7":           EngineDM,
	"dm8":           EngineDM,
	"gauss":         EngineGaussDB,
	"gaussdb-mysql": EngineGaussDBMySQL,
	"gaussdb_my":    EngineGaussDBMySQL,
	"sqlite3":       EngineSQLite,
	"kingbase8":     EngineKingbase,
	"kingbasees":    EngineKingbase,
	"mssql":         EngineSQLServer,
	"sqlsrv":        EngineSQLServer,
	"tsql":          EngineSQLServer,
	"custom":        EngineGeneric,
}

var engineRegistry = map[string]EngineSpec{
	EngineMySQL: {
		ID:                      EngineMySQL,
		Aliases:                 []string{"mysql5", "mysql8"},
		DisplayName:             "MySQL",
		ShortName:               "MySQL",
		Family:                  FamilyMySQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             3306,
		DefaultCharset:          "utf8mb4",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"PREFERRED", "DISABLED", "REQUIRED", "VERIFY_CA", "VERIFY_IDENTITY"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT VERSION();"},
			{Label: "Current User & DB", SQL: "SELECT USER(), DATABASE();"},
			{Label: "Show Databases", SQL: "SHOW DATABASES;"},
			{Label: "Show Processlist", SQL: "SHOW PROCESSLIST;"},
		},
		JavaDrivers:     []string{"com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MySQL ODBC 8.0 Unicode Driver", "MySQL ODBC 5.3 Unicode Driver", "MySQL ODBC 8.0 ANSI Driver"},
	},
	EngineMariaDB: {
		ID:                      EngineMariaDB,
		Aliases:                 []string{"maria"},
		DisplayName:             "MariaDB",
		ShortName:               "MariaDB",
		Family:                  FamilyMySQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             3306,
		DefaultCharset:          "utf8mb4",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"PREFERRED", "DISABLED", "REQUIRED", "VERIFY_CA", "VERIFY_IDENTITY"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT VERSION();"},
			{Label: "Current User & DB", SQL: "SELECT USER(), DATABASE();"},
			{Label: "Show Databases", SQL: "SHOW DATABASES;"},
		},
		JavaDrivers:     []string{"org.mariadb.jdbc.Driver", "com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MariaDB ODBC 3.1 Driver", "MySQL ODBC 8.0 Unicode Driver"},
	},
	EnginePostgreSQL: {
		ID:                      EnginePostgreSQL,
		Aliases:                 []string{"postgres", "pgsql", "pg"},
		DisplayName:             "PostgreSQL",
		ShortName:               "PG",
		Family:                  FamilyPostgreSQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             5432,
		DefaultDatabase:         "postgres",
		DefaultCharset:          "UTF8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"prefer", "disable", "allow", "require", "verify-ca", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT version();"},
			{Label: "Current User & DB", SQL: "SELECT current_user, current_database(), current_schema();"},
			{Label: "List Schemas", SQL: "SELECT schema_name FROM information_schema.schemata ORDER BY schema_name;"},
		},
		JavaDrivers:     []string{"org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pgsql", "pdo_pgsql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"pg_wire"},
		ASPProviders:    []string{"PostgreSQL Unicode", "PostgreSQL ANSI", "PostgreSQL OLE DB Provider"},
	},
	EngineOracle: {
		ID:                      EngineOracle,
		Aliases:                 []string{"ora", "oracle11", "oracle12"},
		DisplayName:             "Oracle",
		ShortName:               "Oracle",
		Family:                  FamilyOracle,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             1521,
		DefaultDatabase:         "ORCL",
		DefaultCharset:          "AL32UTF8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"disable"},
		DefaultSQL:              "SELECT 1 FROM DUAL;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT BANNER FROM V$VERSION;"},
			{Label: "Current User", SQL: "SELECT USER, SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') AS CURRENT_SCHEMA FROM DUAL;"},
			{Label: "User Tables", SQL: "SELECT TABLE_NAME FROM USER_TABLES ORDER BY TABLE_NAME;"},
		},
		JavaDrivers:     []string{"oracle.jdbc.OracleDriver", "oracle.jdbc.driver.OracleDriver"},
		DotNetProviders: []string{"Oracle.ManagedDataAccess.Client", "Oracle.DataAccess.Client", "System.Data.Odbc"},
		PHPBackends:     []string{"oci8", "pdo_oci", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"OraOLEDB.Oracle", "MSDAORA"},
	},
	EngineDM: {
		ID:                      EngineDM,
		Aliases:                 []string{"dameng", "dm7", "dm8"},
		DisplayName:             "Dameng DM",
		ShortName:               "DM",
		Family:                  FamilyOracle,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             5236,
		DefaultCharset:          "UTF-8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"disable"},
		DefaultSQL:              "SELECT 1 FROM DUAL;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT * FROM V$VERSION;"},
			{Label: "Current Schema", SQL: "SELECT USER, SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA') FROM DUAL;"},
		},
		JavaDrivers:     []string{"dm.jdbc.driver.DmDriver"},
		DotNetProviders: []string{"Dm.DmClientFactory", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"DM8 ODBC DRIVER", "DM7 ODBC DRIVER"},
	},
	EngineOpenGauss: {
		ID:                      EngineOpenGauss,
		DisplayName:             "openGauss",
		ShortName:               "openGauss",
		Family:                  FamilyPostgreSQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             5432,
		DefaultDatabase:         "postgres",
		DefaultCharset:          "UTF8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"prefer", "disable", "require", "verify-ca", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT version();"},
			{Label: "Current User & DB", SQL: "SELECT current_user, current_database();"},
		},
		JavaDrivers:     []string{"org.opengauss.Driver", "org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pgsql", "pdo_pgsql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"pg_wire", "cli"},
		ASPProviders:    []string{"PostgreSQL Unicode"},
	},
	EngineGaussDB: {
		ID:                      EngineGaussDB,
		Aliases:                 []string{"gauss"},
		DisplayName:             "Huawei GaussDB",
		ShortName:               "GaussDB",
		Family:                  FamilyPostgreSQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             8000,
		DefaultDatabase:         "postgres",
		DefaultCharset:          "UTF8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"prefer", "disable", "require", "verify-ca", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT version();"},
			{Label: "Current User & DB", SQL: "SELECT current_user, current_database();"},
		},
		JavaDrivers:     []string{"com.huawei.gaussdb.jdbc.Driver", "com.huawei.gauss200.jdbc.Driver", "org.opengauss.Driver", "org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc", "pgsql", "pdo_pgsql"},
		NodeBackends:    []string{"pg_wire", "cli"},
		ASPProviders:    []string{"GaussDB ODBC Driver", "PostgreSQL Unicode"},
	},
	EngineGaussDBMySQL: {
		ID:                      EngineGaussDBMySQL,
		Aliases:                 []string{"gaussdb-mysql", "gaussdb_my"},
		DisplayName:             "GaussDB (for MySQL)",
		ShortName:               "Gauss-MySQL",
		Family:                  FamilyMySQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             3306,
		DefaultCharset:          "utf8mb4",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"PREFERRED", "DISABLED", "REQUIRED", "VERIFY_CA", "VERIFY_IDENTITY"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT VERSION();"},
			{Label: "Current User & DB", SQL: "SELECT USER(), DATABASE();"},
		},
		JavaDrivers:     []string{"com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MySQL ODBC 8.0 Unicode Driver"},
	},
	EngineSQLite: {
		ID:                      EngineSQLite,
		Aliases:                 []string{"sqlite3"},
		DisplayName:             "SQLite",
		ShortName:               "SQLite",
		Family:                  FamilySQLite,
		FileBased:               true,
		DefaultPort:             0,
		DefaultCharset:          "UTF-8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT sqlite_version();"},
			{Label: "Tables", SQL: "SELECT name, type FROM sqlite_master WHERE type IN ('table', 'view') ORDER BY name;"},
		},
		JavaDrivers:     []string{"org.sqlite.JDBC"},
		DotNetProviders: []string{"Microsoft.Data.Sqlite", "System.Data.SQLite", "System.Data.Odbc"},
		PHPBackends:     []string{"sqlite3", "pdo_sqlite", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"node_sqlite", "sqlite_cli"},
		ASPProviders:    []string{"SQLite3 ODBC Driver"},
	},
	EngineKingbase: {
		ID:                      EngineKingbase,
		Aliases:                 []string{"kingbase8", "kingbasees"},
		DisplayName:             "KingbaseES",
		ShortName:               "Kingbase",
		Family:                  FamilyPostgreSQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             54321,
		DefaultDatabase:         "test",
		DefaultCharset:          "UTF8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"prefer", "disable", "require", "verify-ca", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT version();"},
			{Label: "Current User & DB", SQL: "SELECT current_user, current_database();"},
		},
		JavaDrivers:     []string{"com.kingbase8.Driver", "com.kingbase.Driver"},
		DotNetProviders: []string{"Kdbndp", "Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc", "pgsql", "pdo_pgsql"},
		NodeBackends:    []string{"pg_wire", "cli"},
		ASPProviders:    []string{"KingbaseES 8 ODBC Driver"},
	},
	EngineSQLServer: {
		ID:                      EngineSQLServer,
		Aliases:                 []string{"mssql", "sqlsrv", "tsql"},
		DisplayName:             "SQL Server",
		ShortName:               "MSSQL",
		Family:                  FamilySQLServer,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             1433,
		DefaultDatabase:         "master",
		DefaultCharset:          "UTF-8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"disable", "trust", "require", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Version", SQL: "SELECT @@VERSION;"},
			{Label: "Current User & DB", SQL: "SELECT SUSER_SNAME() AS login_name, DB_NAME() AS db_name;"},
			{Label: "List Databases", SQL: "SELECT name FROM sys.databases ORDER BY name;"},
		},
		JavaDrivers:     []string{"com.microsoft.sqlserver.jdbc.SQLServerDriver"},
		DotNetProviders: []string{"System.Data.SqlClient", "Microsoft.Data.SqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"sqlsrv", "pdo_sqlsrv", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"MSOLEDBSQL", "SQLOLEDB", "SQLNCLI11"},
	},
	EngineGeneric: {
		ID:                      EngineGeneric,
		Aliases:                 []string{"custom"},
		DisplayName:             "Generic / Custom",
		ShortName:               "Custom",
		Family:                  FamilyPostgreSQL,
		DefaultHost:             "127.0.0.1",
		DefaultPort:             0,
		DefaultCharset:          "UTF-8",
		DefaultConnectTimeoutMS: DefaultConnectTimeoutMS,
		DefaultQueryTimeoutMS:   DefaultQueryTimeoutMS,
		SSLModes:                []string{"disable", "prefer", "require", "verify-ca", "verify-full"},
		DefaultSQL:              "SELECT 1;",
		CommonSQL: []SQLSnippet{
			{Label: "Smoke Check", SQL: "SELECT 1;"},
		},
		JavaDrivers:     []string{},
		DotNetProviders: []string{"System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{},
	},
}

func NormalizeEngineID(id string) string {
	key := strings.ToLower(strings.TrimSpace(id))
	if canonical, ok := engineAliases[key]; ok {
		return canonical
	}
	return key
}

func LookupEngine(id string) (EngineSpec, bool) {
	spec, ok := engineRegistry[NormalizeEngineID(id)]
	return spec, ok
}

func AllEngines() []EngineSpec {
	order := []string{
		EngineMySQL, EngineMariaDB, EnginePostgreSQL, EngineOracle, EngineDM,
		EngineOpenGauss, EngineGaussDB, EngineGaussDBMySQL, EngineSQLite,
		EngineKingbase, EngineSQLServer, EngineGeneric,
	}
	out := make([]EngineSpec, 0, len(order))
	for _, id := range order {
		out = append(out, engineRegistry[id])
	}
	return out
}

func AllEnginesForRuntime(runtime string) []EngineSpec {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	engines := AllEngines()
	if rt == "" {
		return engines
	}
	for i := range engines {
		engines[i].RuntimeSupport = runtimeSupportForEngine(rt, engines[i])
	}
	return engines
}

func runtimeSupportForEngine(rt string, spec EngineSpec) *RuntimeEngineSupport {
	sup := &RuntimeEngineSupport{
		Runtime:            rt,
		Supported:          true,
		SupportsOracleMode: spec.ID == EngineOracle && (rt == "java" || rt == "dotnet" || rt == "php" || rt == "asp"),
	}
	switch rt {
	case "java":
		sup.Backends = append([]string(nil), spec.JavaDrivers...)
		if len(sup.Backends) > 0 {
			sup.DefaultBackend = sup.Backends[0]
		}
		sup.SupportsSSL = spec.ID != EngineSQLite && spec.ID != EngineOracle && spec.ID != EngineDM
		sup.SupportsCACert = spec.Family == FamilyPostgreSQL || spec.Family == FamilyMySQL
	case "dotnet":
		sup.Backends = append([]string(nil), spec.DotNetProviders...)
		if len(sup.Backends) > 0 {
			sup.DefaultBackend = sup.Backends[0]
		}
		sup.SupportsSSL = spec.ID != EngineSQLite && spec.ID != EngineOracle && spec.ID != EngineDM
		sup.SupportsCACert = spec.Family == FamilyPostgreSQL || spec.Family == FamilyMySQL
	case "php":
		sup.Backends = append([]string(nil), spec.PHPBackends...)
		if len(sup.Backends) > 0 {
			sup.DefaultBackend = sup.Backends[0]
		}
		sup.SupportsSSL = spec.ID != EngineSQLite && spec.ID != EngineOracle && spec.ID != EngineDM
		sup.SupportsCACert = spec.Family == FamilyPostgreSQL || spec.Family == FamilyMySQL
	case "nodejs":
		sup.Backends = append([]string(nil), spec.NodeBackends...)
		if len(sup.Backends) > 0 {
			sup.DefaultBackend = sup.Backends[0]
		}
		sup.RequiresCLIPath = sup.DefaultBackend == "cli" || sup.DefaultBackend == "sqlite_cli"
		sup.SupportsSSL = sup.DefaultBackend == "mysql_wire" || sup.DefaultBackend == "pg_wire"
		sup.SupportsCACert = sup.SupportsSSL
		if sup.RequiresCLIPath {
			sup.Note = "Requires external CLI binary path (cli_path) and arguments (cli_args); returns raw text without transactions or structured metadata."
		}
	case "asp":
		sup.Backends = append([]string(nil), spec.ASPProviders...)
		if len(sup.Backends) > 0 {
			sup.DefaultBackend = sup.Backends[0]
		}
		sup.SupportsSSL = spec.ID == EngineSQLServer
		sup.SupportsCACert = false
	default:
		sup.Supported = false
	}
	return sup
}

func IsValidDialectFamily(family string) bool {
	switch strings.ToLower(strings.TrimSpace(family)) {
	case FamilyMySQL, FamilyPostgreSQL, FamilyOracle, FamilySQLite, FamilySQLServer:
		return true
	default:
		return false
	}
}

func FamilyForFlavor(flavor string) (string, bool) {
	fl := strings.ToLower(strings.TrimSpace(flavor))
	if fl == "" || fl == EngineGeneric {
		return "", false
	}
	switch {
	case strings.Contains(fl, "mysql") || strings.Contains(fl, "mariadb"):
		return FamilyMySQL, true
	case strings.Contains(fl, "sqlserver") || strings.Contains(fl, "mssql"):
		return FamilySQLServer, true
	case strings.Contains(fl, "oracle") || fl == EngineDM || strings.Contains(fl, "dameng"):
		return FamilyOracle, true
	case strings.Contains(fl, "sqlite"):
		return FamilySQLite, true
	case strings.Contains(fl, "postgres") || strings.Contains(fl, "opengauss") || strings.Contains(fl, "gaussdb") || strings.Contains(fl, "kingbase"):
		return FamilyPostgreSQL, true
	default:
		return "", false
	}
}

func InferDialectFamilyFromConfig(cfg ConnectionConfig) (string, bool) {
	if df := strings.ToLower(strings.TrimSpace(cfg.DialectFamily)); IsValidDialectFamily(df) {
		return df, true
	}
	var hints []string
	if cfg.URLOverride != "" {
		hints = append(hints, cfg.URLOverride)
	}
	if cfg.ConnectionStringOverride != "" {
		hints = append(hints, cfg.ConnectionStringOverride)
	}
	if cfg.Java != nil && cfg.Java.DriverClass != "" {
		hints = append(hints, cfg.Java.DriverClass)
	}
	if cfg.DotNet != nil && cfg.DotNet.Provider != "" {
		hints = append(hints, cfg.DotNet.Provider)
	}
	if cfg.ASP != nil {
		if cfg.ASP.Provider != "" {
			hints = append(hints, cfg.ASP.Provider)
		}
		if cfg.ASP.ConnectionStringOverride != "" {
			hints = append(hints, cfg.ASP.ConnectionStringOverride)
		}
	}
	if cfg.PHP != nil && cfg.PHP.ODBCDriver != "" {
		hints = append(hints, cfg.PHP.ODBCDriver)
	}
	combined := strings.ToLower(strings.Join(hints, " "))
	if combined == "" {
		return "", false
	}
	// Embedded JDBC engines (H2/HSQLDB/Derby) keep standard SQL quoting and meta_fallback handling.
	if strings.Contains(combined, "jdbc:h2:") || strings.Contains(combined, "org.h2.driver") ||
		strings.Contains(combined, "jdbc:hsqldb:") || strings.Contains(combined, "hsqldb") ||
		strings.Contains(combined, "jdbc:derby:") || strings.Contains(combined, "apache.derby") {
		return "", false
	}
	switch {
	case strings.Contains(combined, "jdbc:mysql:") || strings.Contains(combined, "jdbc:mariadb:") ||
		strings.Contains(combined, "mysql://") || strings.Contains(combined, "mariadb://") ||
		strings.Contains(combined, "com.mysql.") || strings.Contains(combined, "org.mariadb.") ||
		strings.Contains(combined, "mysqlconnector") || strings.Contains(combined, "mysql.data") ||
		strings.Contains(combined, "mysql odbc"):
		return FamilyMySQL, true
	case strings.Contains(combined, "jdbc:sqlserver:") || strings.Contains(combined, "sqlserver://") ||
		strings.Contains(combined, "mssql://") || strings.Contains(combined, "sqlserverdriver") ||
		strings.Contains(combined, "sqlclient") || strings.Contains(combined, "msoledbsql") ||
		strings.Contains(combined, "sqloledb") || strings.Contains(combined, "sqlncli"):
		return FamilySQLServer, true
	case strings.Contains(combined, "jdbc:oracle:") || strings.Contains(combined, "oracle://") ||
		strings.Contains(combined, "oracle.jdbc") || strings.Contains(combined, "oraoledb") ||
		strings.Contains(combined, "oracle.manageddataaccess") || strings.Contains(combined, "jdbc:dm:") ||
		strings.Contains(combined, "dm.jdbc") || strings.Contains(combined, "dm8 odbc"):
		return FamilyOracle, true
	case strings.Contains(combined, "jdbc:sqlite:") || strings.Contains(combined, "sqlite://") ||
		strings.Contains(combined, "org.sqlite.") || strings.Contains(combined, "data.sqlite") ||
		strings.Contains(combined, "sqlite3 odbc"):
		return FamilySQLite, true
	case strings.Contains(combined, "jdbc:postgresql:") || strings.Contains(combined, "postgres://") ||
		strings.Contains(combined, "postgresql://") || strings.Contains(combined, "org.postgresql.") ||
		strings.Contains(combined, "npgsql") || strings.Contains(combined, "opengauss") ||
		strings.Contains(combined, "gaussdb") || strings.Contains(combined, "kingbase"):
		return FamilyPostgreSQL, true
	default:
		return "", false
	}
}

func ResolveDialectFamily(cfg ConnectionConfig, flavor string, srv *ServerInfo) string {
	engine := NormalizeEngineID(cfg.Engine)
	if engine != EngineGeneric {
		return FamilyForEngine(engine)
	}
	if df := strings.ToLower(strings.TrimSpace(cfg.DialectFamily)); IsValidDialectFamily(df) {
		return df
	}
	if fam, ok := FamilyForFlavor(flavor); ok {
		return fam
	}
	if srv != nil {
		if fam, ok := FamilyForFlavor(NormalizeFlavor(engine, srv)); ok {
			return fam
		}
	}
	if fam, ok := InferDialectFamilyFromConfig(cfg); ok {
		return fam
	}
	return FamilyPostgreSQL
}

func ValidateSSLModeForEngine(engine, mode string) error {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return nil
	}
	eng := NormalizeEngineID(engine)
	switch eng {
	case EngineSQLite:
		switch m {
		case "disable", "disabled", "off", "false", "none":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("ssl_mode %q is not supported for sqlite", mode))
		}
	case EngineOracle, EngineDM:
		switch m {
		case "disable", "disabled", "off", "false", "none":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("ssl_mode %q is not supported for %s connections; use disable or configure driver-specific TLS properties/URL override", mode, eng))
		}
	case EngineMySQL, EngineMariaDB, EngineGaussDBMySQL:
		switch m {
		case "disable", "disabled", "off", "false", "none", "prefer", "preferred", "require", "required", "verify-ca", "verify_ca", "verify-full", "verify_full", "verify_identity", "verify-identity":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported ssl_mode %q for %s", mode, eng))
		}
	case EnginePostgreSQL, EngineOpenGauss, EngineGaussDB, EngineKingbase:
		switch m {
		case "disable", "disabled", "off", "false", "none", "allow", "prefer", "preferred", "require", "required", "verify-ca", "verify_ca", "verify-full", "verify_full", "verify_identity", "verify-identity":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported ssl_mode %q for %s", mode, eng))
		}
	case EngineSQLServer:
		switch m {
		case "disable", "disabled", "off", "false", "none", "trust", "require", "required", "verify-ca", "verify_ca", "verify-full", "verify_full", "verify_identity", "verify-identity":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported ssl_mode %q for sqlserver", mode))
		}
	default:
		switch m {
		case "disable", "disabled", "off", "false", "none", "allow", "prefer", "preferred", "trust", "require", "required", "verify-ca", "verify_ca", "verify-full", "verify_full", "verify_identity", "verify-identity":
			return nil
		default:
			return NewError(CodeInvalidArgument, fmt.Sprintf("unsupported ssl_mode %q", mode))
		}
	}
}

func FamilyForEngine(engine string) string {
	if spec, ok := LookupEngine(engine); ok {
		return spec.Family
	}
	return FamilyPostgreSQL
}

// QuoteIdent quotes a database identifier according to the dialect family.
func QuoteIdent(family, name string) string {
	switch family {
	case FamilyMySQL:
		return "`" + strings.ReplaceAll(name, "`", "``") + "`"
	case FamilySQLServer:
		return "[" + strings.ReplaceAll(name, "]", "]]") + "]"
	default:
		// PostgreSQL, Oracle/DM, SQLite standard double quotes.
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
}

// QualifyTable produces a dialect-quoted table reference (optional schema + table).
func QualifyTable(family, schema, table string) string {
	schema = strings.TrimSpace(schema)
	table = strings.TrimSpace(table)
	if schema == "" {
		return QuoteIdent(family, table)
	}
	return QuoteIdent(family, schema) + "." + QuoteIdent(family, table)
}

// QuoteStringLiteral safely escapes a SQL string literal for the dialect family.
func QuoteStringLiteral(family, val string) string {
	switch family {
	case FamilyMySQL:
		var b strings.Builder
		b.Grow(len(val) + 4)
		b.WriteByte('\'')
		for i := 0; i < len(val); i++ {
			switch val[i] {
			case '\'':
				b.WriteString("''")
			case '\\':
				b.WriteString(`\\`)
			case 0:
				b.WriteString(`\0`)
			default:
				b.WriteByte(val[i])
			}
		}
		b.WriteByte('\'')
		return b.String()
	case FamilySQLServer:
		return "N'" + strings.ReplaceAll(val, "'", "''") + "'"
	default:
		return "'" + strings.ReplaceAll(val, "'", "''") + "'"
	}
}

// FormatBinaryLiteral formats raw bytes as a dialect-specific SQL binary literal.
func FormatBinaryLiteral(family string, data []byte) string {
	encoded := strings.ToUpper(hex.EncodeToString(data))
	switch family {
	case FamilySQLite:
		return "X'" + encoded + "'"
	case FamilyMySQL, FamilySQLServer:
		return "0x" + encoded
	case FamilyPostgreSQL:
		return `E'\\x` + strings.ToLower(encoded) + `'`
	case FamilyOracle:
		return "HEXTORAW('" + encoded + "')"
	default:
		return "X'" + encoded + "'"
	}
}

// Placeholder returns the parameter placeholder for a runtime + engine + 1-based index.
func Placeholder(runtime, engine string, idx int) string {
	return PlaceholderForFamily(runtime, FamilyForEngine(engine), idx)
}

// PlaceholderForFamily returns the parameter placeholder for a runtime + dialect family + 1-based index.
func PlaceholderForFamily(runtime, family string, idx int) string {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	fam := strings.ToLower(strings.TrimSpace(family))
	switch rt {
	case "nodejs":
		if fam == FamilyPostgreSQL {
			return fmt.Sprintf("$%d", idx)
		}
		return "?"
	case "dotnet":
		if fam == FamilyOracle {
			return fmt.Sprintf(":p%d", idx)
		}
		return fmt.Sprintf("@p%d", idx)
	case "php":
		// PHP PDO & mysqli & pgsql/oci8 adapters normalize "?" or "$n"; use "?" for standard positional binding.
		return "?"
	default:
		// Java JDBC & Classic ASP ADODB use positional "?"
		return "?"
	}
}

// WrapPagination wraps a single SELECT query with dialect-specific pagination.
func WrapPagination(family, flavor, rawSQL string, limit, offset int) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawSQL), "; \t\r\n")
	if limit <= 0 {
		limit = DefaultMaxRows
	}
	if offset < 0 {
		offset = 0
	}
	lowerFlavor := strings.ToLower(strings.TrimSpace(flavor))
	if strings.Contains(lowerFlavor, "derby") {
		return fmt.Sprintf("SELECT * FROM (%s) AS _p OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
	}
	switch family {
	case FamilyOracle:
		if strings.Contains(lowerFlavor, "oracle12") || strings.Contains(lowerFlavor, "oracle19") || strings.Contains(lowerFlavor, "oracle21") || strings.Contains(lowerFlavor, "oracle23") {
			return fmt.Sprintf("SELECT * FROM (%s) _p OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
		}
		upper := offset + limit
		return fmt.Sprintf("SELECT * FROM (SELECT _q.*, ROWNUM AS _rn FROM (%s) _q WHERE ROWNUM <= %d) WHERE _rn > %d", trimmed, upper, offset)
	case FamilySQLServer:
		return fmt.Sprintf("SELECT * FROM (%s) AS _p ORDER BY (SELECT NULL) OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
	default:
		return fmt.Sprintf("SELECT * FROM (%s) AS _p LIMIT %d OFFSET %d", trimmed, limit, offset)
	}
}

// BuildKeysetQuery constructs a dialect-aware keyset seek pagination query for a table export.
// When lastVals is empty, it returns the first page ordered by keyCols.
// When lastVals is non-empty, it expands a lexicographical seek predicate:
//
//	(k1 > v1) OR (k1 = v1 AND k2 > v2) OR ...
//
// combined with ref.Where (if present), ordered by keyCols, and limited to limit rows without OFFSET.
func BuildKeysetQuery(family, flavor string, ref *ExportTableRef, keyCols []ColumnMeta, lastVals []any, limit int) (string, error) {
	if ref == nil || strings.TrimSpace(ref.Table) == "" {
		return "", fmt.Errorf("keyset query requires table reference")
	}
	if len(keyCols) == 0 {
		return "", fmt.Errorf("keyset query requires at least one key column")
	}
	if len(lastVals) != 0 && len(lastVals) != len(keyCols) {
		return "", fmt.Errorf("keyset seek values count (%d) does not match key columns count (%d)", len(lastVals), len(keyCols))
	}
	if limit <= 0 {
		limit = MaxRowsLimit
	} else if limit > MaxRowsLimit {
		limit = MaxRowsLimit
	}

	quotedKeys := make([]string, len(keyCols))
	for i, kc := range keyCols {
		name := strings.TrimSpace(kc.Name)
		if name == "" {
			return "", fmt.Errorf("keyset column at index %d has empty name", i)
		}
		quotedKeys[i] = QuoteIdent(family, name)
	}

	var seekPredicate string
	if len(lastVals) > 0 {
		literals := make([]string, len(keyCols))
		for i, kc := range keyCols {
			lit, err := formatKeysetLiteral(family, kc, lastVals[i])
			if err != nil {
				return "", fmt.Errorf("format keyset value for column %q: %w", kc.Name, err)
			}
			literals[i] = lit
		}
		if len(keyCols) == 1 {
			seekPredicate = quotedKeys[0] + " > " + literals[0]
		} else {
			orTerms := make([]string, len(keyCols))
			for i := range keyCols {
				andTerms := make([]string, 0, i+1)
				for j := range i {
					andTerms = append(andTerms, quotedKeys[j]+" = "+literals[j])
				}
				andTerms = append(andTerms, quotedKeys[i]+" > "+literals[i])
				orTerms[i] = "(" + strings.Join(andTerms, " AND ") + ")"
			}
			seekPredicate = strings.Join(orTerms, " OR ")
		}
	}

	tbl := QualifyTable(family, ref.Schema, ref.Table)
	orderClause := " ORDER BY " + strings.Join(quotedKeys, ", ")

	whereClause := ""
	baseWhere := strings.TrimSpace(ref.Where)
	switch {
	case baseWhere != "" && seekPredicate != "":
		whereClause = " WHERE (" + baseWhere + ") AND (" + seekPredicate + ")"
	case baseWhere != "":
		whereClause = " WHERE " + baseWhere
	case seekPredicate != "":
		whereClause = " WHERE " + seekPredicate
	}

	lowerFlavor := strings.ToLower(strings.TrimSpace(flavor))
	if strings.Contains(lowerFlavor, "derby") {
		return fmt.Sprintf("SELECT * FROM %s%s%s FETCH FIRST %d ROWS ONLY", tbl, whereClause, orderClause, limit), nil
	}

	switch family {
	case FamilySQLServer:
		return fmt.Sprintf("SELECT TOP %d * FROM %s%s%s", limit, tbl, whereClause, orderClause), nil
	case FamilyOracle:
		if strings.Contains(lowerFlavor, "oracle12") || strings.Contains(lowerFlavor, "oracle19") || strings.Contains(lowerFlavor, "oracle21") || strings.Contains(lowerFlavor, "oracle23") {
			return fmt.Sprintf("SELECT * FROM %s%s%s FETCH FIRST %d ROWS ONLY", tbl, whereClause, orderClause, limit), nil
		}
		return fmt.Sprintf("SELECT * FROM (SELECT * FROM %s%s%s) WHERE ROWNUM <= %d", tbl, whereClause, orderClause, limit), nil
	default:
		return fmt.Sprintf("SELECT * FROM %s%s%s LIMIT %d", tbl, whereClause, orderClause, limit), nil
	}
}

func formatKeysetLiteral(family string, col ColumnMeta, val any) (string, error) {
	if val == nil {
		return "", fmt.Errorf("key value is null")
	}

	switch v := val.(type) {
	case BinaryCell:
		if v.Truncated {
			return "", fmt.Errorf("key binary value is truncated")
		}
		raw, err := base64.StdEncoding.DecodeString(v.Base64)
		if err != nil {
			return "", fmt.Errorf("decode key binary value: %w", err)
		}
		return FormatBinaryLiteral(family, raw), nil
	case *BinaryCell:
		if v == nil {
			return "", fmt.Errorf("key value is null")
		}
		if v.Truncated {
			return "", fmt.Errorf("key binary value is truncated")
		}
		raw, err := base64.StdEncoding.DecodeString(v.Base64)
		if err != nil {
			return "", fmt.Errorf("decode key binary value: %w", err)
		}
		return FormatBinaryLiteral(family, raw), nil
	case map[string]any:
		if tr, _ := v["truncated"].(bool); tr {
			return "", fmt.Errorf("key value is truncated")
		}
		if b64, hasBin := v["$bin"].(string); hasBin {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return "", fmt.Errorf("decode key binary value: %w", err)
			}
			return FormatBinaryLiteral(family, raw), nil
		}
		return "", fmt.Errorf("unsupported structured key value")
	case []byte:
		return FormatBinaryLiteral(family, v), nil
	case bool:
		return formatKeysetBool(family, v), nil
	case int:
		return strconv.FormatInt(int64(v), 10), nil
	case int8:
		return strconv.FormatInt(int64(v), 10), nil
	case int16:
		return strconv.FormatInt(int64(v), 10), nil
	case int32:
		return strconv.FormatInt(int64(v), 10), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case uint:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint64:
		return strconv.FormatUint(v, 10), nil
	case float32:
		return formatKeysetFloat(float64(v))
	case float64:
		return formatKeysetFloat(v)
	case json.Number:
		s := strings.TrimSpace(v.String())
		if !isKeysetNumericLiteral(s) {
			return "", fmt.Errorf("invalid numeric key value %q", s)
		}
		return s, nil
	case string:
		return formatKeysetStringValue(family, col, v)
	default:
		return "", fmt.Errorf("unsupported key value type %T", val)
	}
}

func formatKeysetBool(family string, b bool) string {
	switch family {
	case FamilyPostgreSQL, FamilyMySQL:
		if b {
			return "TRUE"
		}
		return "FALSE"
	default:
		if b {
			return "1"
		}
		return "0"
	}
}

func formatKeysetFloat(f float64) (string, error) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", fmt.Errorf("non-finite float key value")
	}
	if f == math.Trunc(f) && f >= -9007199254740992 && f <= 9007199254740992 {
		return strconv.FormatInt(int64(f), 10), nil
	}
	return strconv.FormatFloat(f, 'g', -1, 64), nil
}

func formatKeysetStringValue(family string, col ColumnMeta, s string) (string, error) {
	trimmed := strings.TrimSpace(s)
	switch col.Kind {
	case "int", "float", "decimal":
		if !isKeysetNumericLiteral(trimmed) {
			return "", fmt.Errorf("non-numeric value %q for %s key column", s, col.Kind)
		}
		return trimmed, nil
	case "bool":
		switch strings.ToLower(trimmed) {
		case "true", "t", "1":
			return formatKeysetBool(family, true), nil
		case "false", "f", "0":
			return formatKeysetBool(family, false), nil
		default:
			return "", fmt.Errorf("invalid boolean value %q for bool key column", s)
		}
	case "date":
		if family == FamilyOracle {
			if isISODateLiteral(trimmed) {
				return "DATE " + QuoteStringLiteral(family, trimmed), nil
			}
			if isISOTimestampLiteral(trimmed) {
				normalized := strings.Replace(trimmed, "T", " ", 1)
				if len(normalized) == 19 {
					return "TO_DATE(" + QuoteStringLiteral(family, normalized) + ", 'YYYY-MM-DD HH24:MI:SS')", nil
				}
				return "TIMESTAMP " + QuoteStringLiteral(family, normalized), nil
			}
			return "", fmt.Errorf("unsupported Oracle date key value %q", s)
		}
		return QuoteStringLiteral(family, s), nil
	case "timestamp":
		if family == FamilyOracle {
			if isISOTimestampLiteral(trimmed) {
				return "TIMESTAMP " + QuoteStringLiteral(family, strings.Replace(trimmed, "T", " ", 1)), nil
			}
			if isISODateLiteral(trimmed) {
				return "TIMESTAMP " + QuoteStringLiteral(family, trimmed+" 00:00:00"), nil
			}
			return "", fmt.Errorf("unsupported Oracle timestamp key value %q", s)
		}
		return QuoteStringLiteral(family, s), nil
	case "timestamp_tz":
		if family == FamilyOracle {
			return "", fmt.Errorf("unsupported Oracle timestamp_tz key value %q", s)
		}
		return QuoteStringLiteral(family, s), nil
	default:
		return QuoteStringLiteral(family, s), nil
	}
}

func isKeysetNumericLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '-' || s[i] == '+' {
		i++
		if i >= len(s) {
			return false
		}
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		fracDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			fracDigits++
		}
		if digits == 0 && fracDigits == 0 {
			return false
		}
		digits += fracDigits
	}
	if digits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			expDigits++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
}

func isISODateLiteral(s string) bool {
	if len(s) != 10 || s[4] != '-' || s[7] != '-' {
		return false
	}
	for i, ch := range s {
		if i == 4 || i == 7 {
			continue
		}
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func isISOTimestampLiteral(s string) bool {
	if len(s) < 19 || !isISODateLiteral(s[:10]) {
		return false
	}
	if s[10] != ' ' && s[10] != 'T' {
		return false
	}
	if s[13] != ':' || s[16] != ':' {
		return false
	}
	for _, idx := range []int{11, 12, 14, 15, 17, 18} {
		if s[idx] < '0' || s[idx] > '9' {
			return false
		}
	}
	if len(s) == 19 {
		return true
	}
	if s[19] != '.' || len(s) == 20 {
		return false
	}
	for i := 20; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// BuildConnectionSpec constructs the runtime-specific plugin connection spec `c`.
func BuildConnectionSpec(runtime string, cfg ConnectionConfig) (*PluginConnectionSpec, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	norm := cfg.Normalized()
	rt := strings.ToLower(strings.TrimSpace(runtime))
	switch rt {
	case "java":
		return buildJavaConnectionSpec(norm)
	case "dotnet":
		return buildDotNetConnectionSpec(norm)
	case "php":
		return buildPHPConnectionSpec(norm)
	case "nodejs":
		return buildNodeConnectionSpec(norm)
	case "asp":
		return buildASPConnectionSpec(norm)
	default:
		return nil, NewError(CodeEngineUnsupported, "unsupported runtime: "+runtime)
	}
}
