package dbmanager

import (
	"encoding/hex"
	"fmt"
	"strings"
)

type EngineSpec struct {
	ID              string   `json:"id"`
	DisplayName     string   `json:"display_name"`
	Family          string   `json:"family"`
	DefaultPort     int      `json:"default_port"`
	JavaDrivers     []string `json:"java_drivers,omitempty"`
	DotNetProviders []string `json:"dotnet_providers,omitempty"`
	PHPBackends     []string `json:"php_backends,omitempty"`
	NodeBackends    []string `json:"node_backends,omitempty"`
	ASPProviders    []string `json:"asp_providers,omitempty"`
}

var engineRegistry = map[string]EngineSpec{
	EngineMySQL: {
		ID:              EngineMySQL,
		DisplayName:     "MySQL",
		Family:          FamilyMySQL,
		DefaultPort:     3306,
		JavaDrivers:     []string{"com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MySQL ODBC 8.0 Unicode Driver", "MySQL ODBC 5.3 Unicode Driver", "MySQL ODBC 8.0 ANSI Driver"},
	},
	EngineMariaDB: {
		ID:              EngineMariaDB,
		DisplayName:     "MariaDB",
		Family:          FamilyMySQL,
		DefaultPort:     3306,
		JavaDrivers:     []string{"org.mariadb.jdbc.Driver", "com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MariaDB ODBC 3.1 Driver", "MySQL ODBC 8.0 Unicode Driver"},
	},
	EnginePostgreSQL: {
		ID:              EnginePostgreSQL,
		DisplayName:     "PostgreSQL",
		Family:          FamilyPostgreSQL,
		DefaultPort:     5432,
		JavaDrivers:     []string{"org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pgsql", "pdo_pgsql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"pg_wire"},
		ASPProviders:    []string{"PostgreSQL Unicode", "PostgreSQL ANSI", "PostgreSQL OLE DB Provider"},
	},
	EngineOracle: {
		ID:              EngineOracle,
		DisplayName:     "Oracle",
		Family:          FamilyOracle,
		DefaultPort:     1521,
		JavaDrivers:     []string{"oracle.jdbc.OracleDriver", "oracle.jdbc.driver.OracleDriver"},
		DotNetProviders: []string{"Oracle.ManagedDataAccess.Client", "Oracle.DataAccess.Client", "System.Data.Odbc"},
		PHPBackends:     []string{"oci8", "pdo_oci", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"OraOLEDB.Oracle", "MSDAORA"},
	},
	EngineDM: {
		ID:              EngineDM,
		DisplayName:     "Dameng DM",
		Family:          FamilyOracle,
		DefaultPort:     5236,
		JavaDrivers:     []string{"dm.jdbc.driver.DmDriver"},
		DotNetProviders: []string{"Dm.DmClientFactory", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"DM8 ODBC DRIVER", "DM7 ODBC DRIVER"},
	},
	EngineOpenGauss: {
		ID:              EngineOpenGauss,
		DisplayName:     "openGauss",
		Family:          FamilyPostgreSQL,
		DefaultPort:     5432,
		JavaDrivers:     []string{"org.opengauss.Driver", "org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pgsql", "pdo_pgsql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"pg_wire", "cli"},
		ASPProviders:    []string{"PostgreSQL Unicode"},
	},
	EngineGaussDB: {
		ID:              EngineGaussDB,
		DisplayName:     "Huawei GaussDB",
		Family:          FamilyPostgreSQL,
		DefaultPort:     8000,
		JavaDrivers:     []string{"com.huawei.gaussdb.jdbc.Driver", "com.huawei.gauss200.jdbc.Driver", "org.opengauss.Driver", "org.postgresql.Driver"},
		DotNetProviders: []string{"Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc", "pgsql", "pdo_pgsql"},
		NodeBackends:    []string{"cli", "pg_wire"},
		ASPProviders:    []string{"GaussDB ODBC Driver", "PostgreSQL Unicode"},
	},
	EngineGaussDBMySQL: {
		ID:              EngineGaussDBMySQL,
		DisplayName:     "GaussDB (for MySQL)",
		Family:          FamilyMySQL,
		DefaultPort:     3306,
		JavaDrivers:     []string{"com.mysql.cj.jdbc.Driver", "com.mysql.jdbc.Driver"},
		DotNetProviders: []string{"MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"mysqli", "pdo_mysql", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"mysql_wire"},
		ASPProviders:    []string{"MySQL ODBC 8.0 Unicode Driver"},
	},
	EngineSQLite: {
		ID:              EngineSQLite,
		DisplayName:     "SQLite",
		Family:          FamilySQLite,
		DefaultPort:     0,
		JavaDrivers:     []string{"org.sqlite.JDBC"},
		DotNetProviders: []string{"Microsoft.Data.Sqlite", "System.Data.SQLite", "System.Data.Odbc"},
		PHPBackends:     []string{"sqlite3", "pdo_sqlite", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"sqlite_cli"},
		ASPProviders:    []string{"SQLite3 ODBC Driver"},
	},
	EngineKingbase: {
		ID:              EngineKingbase,
		DisplayName:     "KingbaseES",
		Family:          FamilyPostgreSQL,
		DefaultPort:     54321,
		JavaDrivers:     []string{"com.kingbase8.Driver", "com.kingbase.Driver"},
		DotNetProviders: []string{"Kdbndp", "Npgsql", "System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc", "pgsql", "pdo_pgsql"},
		NodeBackends:    []string{"cli", "pg_wire"},
		ASPProviders:    []string{"KingbaseES 8 ODBC Driver"},
	},
	EngineSQLServer: {
		ID:              EngineSQLServer,
		DisplayName:     "SQL Server",
		Family:          FamilySQLServer,
		DefaultPort:     1433,
		JavaDrivers:     []string{"com.microsoft.sqlserver.jdbc.SQLServerDriver"},
		DotNetProviders: []string{"System.Data.SqlClient", "Microsoft.Data.SqlClient", "System.Data.Odbc"},
		PHPBackends:     []string{"sqlsrv", "pdo_sqlsrv", "pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{"MSOLEDBSQL", "SQLOLEDB", "SQLNCLI11"},
	},
	EngineGeneric: {
		ID:              EngineGeneric,
		DisplayName:     "Generic / Custom",
		Family:          FamilyPostgreSQL,
		DefaultPort:     0,
		JavaDrivers:     []string{},
		DotNetProviders: []string{"System.Data.Odbc"},
		PHPBackends:     []string{"pdo_odbc", "odbc"},
		NodeBackends:    []string{"cli"},
		ASPProviders:    []string{},
	},
}

func LookupEngine(id string) (EngineSpec, bool) {
	spec, ok := engineRegistry[strings.ToLower(strings.TrimSpace(id))]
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
	rt := strings.ToLower(strings.TrimSpace(runtime))
	fam := FamilyForEngine(engine)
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
		return fmt.Sprintf("SELECT * FROM (%s) AS noone_page OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
	}
	switch family {
	case FamilyOracle:
		if strings.Contains(lowerFlavor, "oracle12") || strings.Contains(lowerFlavor, "oracle19") || strings.Contains(lowerFlavor, "oracle21") || strings.Contains(lowerFlavor, "oracle23") {
			return fmt.Sprintf("SELECT * FROM (%s) noone_page OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
		}
		upper := offset + limit
		return fmt.Sprintf("SELECT * FROM (SELECT noone_inner.*, ROWNUM AS noone_rn FROM (%s) noone_inner WHERE ROWNUM <= %d) WHERE noone_rn > %d", trimmed, upper, offset)
	case FamilySQLServer:
		return fmt.Sprintf("SELECT * FROM (%s) AS noone_page ORDER BY (SELECT NULL) OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
	default:
		return fmt.Sprintf("SELECT * FROM (%s) AS noone_page LIMIT %d OFFSET %d", trimmed, limit, offset)
	}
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
