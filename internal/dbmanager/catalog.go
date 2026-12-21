package dbmanager

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// NormalizeFlavor refines an engine + server metadata pair into a concrete dialect flavor.
func NormalizeFlavor(engine string, srv *ServerInfo) string {
	eng := strings.ToLower(strings.TrimSpace(engine))
	if srv == nil {
		return eng
	}
	prod := strings.ToLower(strings.TrimSpace(srv.Product))
	ver := strings.ToLower(strings.TrimSpace(srv.Version))
	switch {
	case strings.Contains(prod, "opengauss"):
		return "opengauss"
	case strings.Contains(prod, "gaussdb") && (strings.Contains(prod, "mysql") || eng == EngineGaussDBMySQL):
		return "gaussdb_mysql"
	case strings.Contains(prod, "gaussdb"):
		return "gaussdb"
	case strings.Contains(prod, "kingbase"):
		return "kingbase"
	case strings.Contains(prod, "dm") || strings.Contains(prod, "dameng"):
		return "dm"
	case strings.Contains(prod, "mariadb"):
		return "mariadb"
	case strings.Contains(prod, "oracle"):
		if major := parseLeadingMajorVersion(ver); major > 0 && major <= 11 {
			return "oracle11"
		}
		return "oracle12"
	case strings.Contains(prod, "sqlite"):
		return "sqlite"
	case strings.Contains(prod, "microsoft sql server") || strings.Contains(prod, "sql server"):
		return "sqlserver"
	case strings.Contains(prod, "postgresql"):
		return "postgresql"
	case strings.Contains(prod, "mysql"):
		if strings.HasPrefix(ver, "5.") {
			return "mysql5"
		}
		return "mysql8"
	case strings.Contains(prod, "h2"):
		return "h2"
	case strings.Contains(prod, "hsql"):
		return "hsqldb"
	case strings.Contains(prod, "derby"):
		return "derby"
	default:
		return eng
	}
}

func parseLeadingMajorVersion(ver string) int {
	s := strings.TrimSpace(ver)
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			j := i
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			// Ignore standalone single digits inside product labels like "Oracle9i" only if followed by letters?
			// Actually "Oracle9i" -> 9, "Oracle Database 10g ... 10.2.0.5" -> 10, "11.2.0.4" -> 11, "19.3.0.0" -> 19.
			if n, err := strconv.Atoi(s[i:j]); err == nil && n > 0 {
				return n
			}
			break
		}
	}
	return 0
}

// CatalogQueries returns an ordered list of SQL queries to try for a catalog action
// on the given dialect family. Control plane executes these via the plugin's `query` action.
func CatalogQueries(family, flavor, action, database, schema, table, pattern string, limit int) ([]string, error) {
	act := strings.ToLower(strings.TrimSpace(action))
	if limit <= 0 || limit > MaxRowsLimit {
		limit = 500
	}
	if schema == "" && database != "" && (family == FamilyMySQL || family == FamilyOracle) {
		schema = database
	}
	if schema == "" {
		switch strings.ToLower(strings.TrimSpace(flavor)) {
		case "h2", "hsqldb":
			schema = "PUBLIC"
		case "derby":
			schema = "APP"
		case EngineGeneric:
			// Generic JDBC connections should not assume PostgreSQL's lowercase "public" schema.
		default:
			switch family {
			case FamilyPostgreSQL:
				schema = "public"
			case FamilySQLServer:
				schema = "dbo"
			}
		}
	}

	switch act {
	case "databases":
		return catalogDatabasesSQL(family), nil
	case "schemas":
		return catalogSchemasSQL(family), nil
	case "objects", "tables", "views":
		return catalogObjectsSQL(family, act, database, schema, pattern, limit), nil
	case "columns":
		if strings.TrimSpace(table) == "" {
			return nil, NewError(CodeInvalidArgument, "table is required for columns catalog")
		}
		return catalogColumnsSQL(family, database, schema, table), nil
	case "indexes":
		if strings.TrimSpace(table) == "" {
			return nil, NewError(CodeInvalidArgument, "table is required for indexes catalog")
		}
		return catalogIndexesSQL(family, database, schema, table), nil
	case "constraints", "foreign_keys":
		if strings.TrimSpace(table) == "" {
			return nil, NewError(CodeInvalidArgument, "table is required for constraints catalog")
		}
		return catalogConstraintsSQL(family, act, database, schema, table), nil
	case "triggers":
		return catalogTriggersSQL(family, database, schema, table), nil
	case "routines":
		return catalogRoutinesSQL(family, schema, limit), nil
	case "ddl":
		if strings.TrimSpace(table) == "" {
			return nil, NewError(CodeInvalidArgument, "table is required for ddl catalog")
		}
		return catalogDDLSQL(family, flavor, database, schema, table), nil
	default:
		return nil, NewError(CodeInvalidArgument, "unsupported catalog action: "+action)
	}
}

func catalogDatabasesSQL(family string) []string {
	switch family {
	case FamilyMySQL:
		return []string{
			`SELECT SCHEMA_NAME AS name FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME`,
			`SHOW DATABASES`,
		}
	case FamilyPostgreSQL:
		return []string{
			`SELECT datname AS name FROM pg_database WHERE datistemplate = false ORDER BY datname`,
		}
	case FamilyOracle:
		return []string{
			`SELECT USERNAME AS name FROM ALL_USERS ORDER BY USERNAME`,
		}
	case FamilySQLite:
		return []string{
			`PRAGMA database_list`,
		}
	case FamilySQLServer:
		return []string{
			`SELECT name FROM sys.databases ORDER BY name`,
		}
	default:
		return []string{`SELECT SCHEMA_NAME AS name FROM information_schema.SCHEMATA ORDER BY SCHEMA_NAME`}
	}
}

func catalogSchemasSQL(family string) []string {
	switch family {
	case FamilyMySQL:
		return catalogDatabasesSQL(family)
	case FamilyPostgreSQL:
		return []string{
			`SELECT schema_name AS name FROM information_schema.schemata WHERE schema_name NOT IN ('information_schema', 'pg_catalog', 'pg_toast') AND schema_name NOT LIKE 'pg_temp_%' ORDER BY schema_name`,
			`SELECT nspname AS name FROM pg_namespace WHERE nspname NOT LIKE 'pg_%' AND nspname <> 'information_schema' ORDER BY nspname`,
		}
	case FamilyOracle:
		return []string{
			`SELECT USERNAME AS name FROM ALL_USERS ORDER BY USERNAME`,
		}
	case FamilySQLite:
		return []string{`PRAGMA database_list`}
	case FamilySQLServer:
		return []string{
			`SELECT name FROM sys.schemas ORDER BY name`,
		}
	default:
		return []string{`SELECT schema_name AS name FROM information_schema.schemata ORDER BY schema_name`}
	}
}

func isSQLiteAttachedDB(database string) bool {
	db := strings.TrimSpace(database)
	if db == "" || strings.EqualFold(db, "main") {
		return false
	}
	if strings.ContainsAny(db, `/\:`) {
		return false
	}
	lower := strings.ToLower(db)
	if strings.HasSuffix(lower, ".sqlite") || strings.HasSuffix(lower, ".sqlite3") || strings.HasSuffix(lower, ".db") {
		return false
	}
	return true
}

func catalogObjectsSQL(family, act, database, schema, pattern string, limit int) []string {
	patFilter := ""
	oracleViewPatFilter := ""
	if strings.TrimSpace(pattern) != "" {
		likeLit := QuoteStringLiteral(family, "%"+pattern+"%")
		switch family {
		case FamilyMySQL:
			patFilter = " AND TABLE_NAME LIKE " + likeLit
		case FamilyPostgreSQL:
			patFilter = " AND table_name LIKE " + likeLit
		case FamilyOracle:
			patFilter = " AND TABLE_NAME LIKE " + likeLit
			oracleViewPatFilter = " AND VIEW_NAME LIKE " + likeLit
		case FamilySQLite:
			patFilter = " AND name LIKE " + likeLit
		case FamilySQLServer:
			patFilter = " AND o.name LIKE " + likeLit
		}
	}

	switch family {
	case FamilyMySQL:
		typeCond := ""
		switch act {
		case "tables":
			typeCond = " AND TABLE_TYPE = 'BASE TABLE'"
		case "views":
			typeCond = " AND TABLE_TYPE LIKE '%VIEW%'"
		}
		schemaCond := "TABLE_SCHEMA = DATABASE()"
		if schema != "" {
			schemaCond = "TABLE_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT TABLE_NAME AS name, TABLE_TYPE AS type, TABLE_SCHEMA AS schema_name, ENGINE AS engine, TABLE_ROWS AS row_count, TABLE_COMMENT AS comment FROM information_schema.TABLES WHERE %s%s%s ORDER BY TABLE_TYPE, TABLE_NAME LIMIT %d`,
				schemaCond, typeCond, patFilter, limit),
		}

	case FamilyPostgreSQL:
		typeCond := ""
		switch act {
		case "tables":
			typeCond = " AND table_type = 'BASE TABLE'"
		case "views":
			typeCond = " AND table_type = 'VIEW'"
		}
		return []string{
			fmt.Sprintf(`SELECT table_name AS name, table_type AS type, table_schema AS schema_name FROM information_schema.tables WHERE table_schema = %s%s%s ORDER BY table_type, table_name LIMIT %d`,
				QuoteStringLiteral(family, schema), typeCond, patFilter, limit),
		}

	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		if act == "views" {
			return []string{
				fmt.Sprintf(`SELECT VIEW_NAME AS name, 'VIEW' AS type, OWNER AS schema_name FROM ALL_VIEWS WHERE OWNER = %s%s ORDER BY VIEW_NAME`, ownerExpr, oracleViewPatFilter),
			}
		}
		if act == "tables" {
			return []string{
				fmt.Sprintf(`SELECT TABLE_NAME AS name, 'BASE TABLE' AS type, OWNER AS schema_name, NUM_ROWS AS row_count FROM ALL_TABLES WHERE OWNER = %s%s ORDER BY TABLE_NAME`, ownerExpr, patFilter),
			}
		}
		return []string{
			fmt.Sprintf(`SELECT TABLE_NAME AS name, 'BASE TABLE' AS type, OWNER AS schema_name FROM ALL_TABLES WHERE OWNER = %s%s UNION ALL SELECT VIEW_NAME AS name, 'VIEW' AS type, OWNER AS schema_name FROM ALL_VIEWS WHERE OWNER = %s%s ORDER BY 2, 1`, ownerExpr, patFilter, ownerExpr, oracleViewPatFilter),
		}

	case FamilySQLite:
		typeCond := `type IN ('table','view')`
		switch act {
		case "tables":
			typeCond = `type = 'table'`
		case "views":
			typeCond = `type = 'view'`
		}
		master := "sqlite_master"
		if isSQLiteAttachedDB(database) {
			master = QuoteIdent(family, database) + ".sqlite_master"
		}
		return []string{
			fmt.Sprintf(`SELECT name, type, COALESCE(sql, '') AS definition FROM %s WHERE %s AND name NOT LIKE 'sqlite\_%%' ESCAPE '\'%s ORDER BY type, name LIMIT %d`,
				master, typeCond, patFilter, limit),
		}

	case FamilySQLServer:
		typeCond := "o.type IN ('U','V')"
		switch act {
		case "tables":
			typeCond = "o.type = 'U'"
		case "views":
			typeCond = "o.type = 'V'"
		}
		return []string{
			fmt.Sprintf(`SELECT TOP %d o.name AS name, CASE o.type WHEN 'V' THEN 'VIEW' ELSE 'BASE TABLE' END AS type, s.name AS schema_name FROM sys.objects o JOIN sys.schemas s ON o.schema_id = s.schema_id WHERE %s AND s.name = %s%s ORDER BY o.type, o.name`,
				limit, typeCond, QuoteStringLiteral(family, schema), patFilter),
		}
	}
	return nil
}

func catalogColumnsSQL(family, database, schema, table string) []string {
	tblLit := QuoteStringLiteral(family, table)
	switch family {
	case FamilyMySQL:
		schemaCond := "TABLE_SCHEMA = DATABASE()"
		if schema != "" {
			schemaCond = "TABLE_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT COLUMN_NAME AS name, COLUMN_TYPE AS native_type, IS_NULLABLE AS is_nullable, COLUMN_DEFAULT AS default_value, COLUMN_KEY AS column_key, EXTRA AS extra, COLUMN_COMMENT AS comment FROM information_schema.COLUMNS WHERE %s AND TABLE_NAME = %s ORDER BY ORDINAL_POSITION`,
				schemaCond, tblLit),
		}
	case FamilyPostgreSQL:
		schemaLit := QuoteStringLiteral(family, schema)
		return []string{
			fmt.Sprintf(`SELECT c.column_name AS name, c.udt_name AS native_type, c.is_nullable AS is_nullable, c.column_default AS default_value, CASE WHEN EXISTS (SELECT 1 FROM pg_catalog.pg_index pk JOIN pg_catalog.pg_attribute att ON att.attrelid = pk.indrelid AND att.attnum = ANY(pk.indkey) WHERE pk.indrelid = cls.oid AND pk.indisprimary AND att.attname = c.column_name) THEN 'PRI' ELSE '' END AS column_key, c.numeric_precision AS precision, c.numeric_scale AS scale, COALESCE(pgd.description, '') AS comment FROM information_schema.columns c LEFT JOIN pg_catalog.pg_namespace nsp ON nsp.nspname = c.table_schema LEFT JOIN pg_catalog.pg_class cls ON cls.relnamespace = nsp.oid AND cls.relname = c.table_name LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = cls.oid AND a.attname = c.column_name AND NOT a.attisdropped LEFT JOIN pg_catalog.pg_description pgd ON pgd.objoid = cls.oid AND pgd.objsubid = a.attnum WHERE c.table_schema = %s AND c.table_name = %s ORDER BY c.ordinal_position`,
				schemaLit, tblLit),
			fmt.Sprintf(`SELECT c.column_name AS name, c.data_type AS native_type, c.is_nullable AS is_nullable, c.column_default AS default_value, CASE WHEN EXISTS (SELECT 1 FROM information_schema.table_constraints tc JOIN information_schema.key_column_usage kcu ON tc.constraint_schema = kcu.constraint_schema AND tc.constraint_name = kcu.constraint_name AND tc.table_name = kcu.table_name WHERE tc.table_schema = c.table_schema AND tc.table_name = c.table_name AND tc.constraint_type = 'PRIMARY KEY' AND kcu.column_name = c.column_name) THEN 'PRI' ELSE '' END AS column_key FROM information_schema.columns c WHERE c.table_schema = %s AND c.table_name = %s ORDER BY c.ordinal_position`,
				schemaLit, tblLit),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT c.COLUMN_NAME AS name, c.DATA_TYPE AS native_type, c.NULLABLE AS is_nullable, c.DATA_DEFAULT AS default_value, CASE WHEN EXISTS (SELECT 1 FROM ALL_CONSTRAINTS ac JOIN ALL_CONS_COLUMNS acc ON ac.OWNER = acc.OWNER AND ac.CONSTRAINT_NAME = acc.CONSTRAINT_NAME WHERE ac.OWNER = c.OWNER AND ac.TABLE_NAME = c.TABLE_NAME AND ac.CONSTRAINT_TYPE = 'P' AND acc.COLUMN_NAME = c.COLUMN_NAME) THEN 'PRI' ELSE '' END AS column_key, CASE WHEN c.DATA_TYPE IN ('VARCHAR2','NVARCHAR2','CHAR','NCHAR','VARCHAR') THEN c.CHAR_LENGTH ELSE c.DATA_PRECISION END AS precision, c.DATA_SCALE AS scale, COALESCE(cm.COMMENTS, '') AS comment FROM ALL_TAB_COLUMNS c LEFT JOIN ALL_COL_COMMENTS cm ON cm.OWNER = c.OWNER AND cm.TABLE_NAME = c.TABLE_NAME AND cm.COLUMN_NAME = c.COLUMN_NAME WHERE c.OWNER = %s AND c.TABLE_NAME = %s ORDER BY c.COLUMN_ID`,
				ownerExpr, tblLit),
		}
	case FamilySQLite:
		prefix := ""
		if isSQLiteAttachedDB(database) {
			prefix = QuoteIdent(family, database) + "."
		}
		return []string{
			fmt.Sprintf(`PRAGMA %stable_xinfo(%s)`, prefix, QuoteStringLiteral(family, table)),
			fmt.Sprintf(`PRAGMA %stable_info(%s)`, prefix, QuoteStringLiteral(family, table)),
		}
	case FamilySQLServer:
		schemaLit := QuoteStringLiteral(family, schema)
		return []string{
			fmt.Sprintf(`SELECT c.name AS name, CASE WHEN ty.name IN ('varchar','char','varbinary','binary') THEN ty.name + '(' + CASE WHEN c.max_length = -1 THEN 'max' ELSE CAST(c.max_length AS VARCHAR(16)) END + ')' WHEN ty.name IN ('nvarchar','nchar') THEN ty.name + '(' + CASE WHEN c.max_length = -1 THEN 'max' ELSE CAST(c.max_length / 2 AS VARCHAR(16)) END + ')' WHEN ty.name IN ('decimal','numeric') THEN ty.name + '(' + CAST(c.precision AS VARCHAR(16)) + ',' + CAST(c.scale AS VARCHAR(16)) + ')' ELSE ty.name END AS native_type, c.is_nullable AS is_nullable, dc.definition AS default_value, CASE WHEN EXISTS (SELECT 1 FROM sys.index_columns ic JOIN sys.indexes ix ON ic.object_id = ix.object_id AND ic.index_id = ix.index_id WHERE ic.object_id = c.object_id AND ic.column_id = c.column_id AND ix.is_primary_key = 1) THEN 'PRI' ELSE '' END AS column_key, c.is_identity AS is_identity, CASE WHEN ty.name IN ('nvarchar','nchar') AND c.max_length > 0 THEN c.max_length / 2 WHEN ty.name IN ('varchar','char','varbinary','binary') AND c.max_length > 0 THEN c.max_length ELSE c.precision END AS precision, c.scale AS scale FROM sys.columns c JOIN sys.objects o ON c.object_id = o.object_id JOIN sys.schemas s ON o.schema_id = s.schema_id JOIN sys.types ty ON c.user_type_id = ty.user_type_id LEFT JOIN sys.default_constraints dc ON c.default_object_id = dc.object_id WHERE s.name = %s AND o.name = %s ORDER BY c.column_id`,
				schemaLit, tblLit),
		}
	}
	return nil
}

func catalogIndexesSQL(family, database, schema, table string) []string {
	tblLit := QuoteStringLiteral(family, table)
	switch family {
	case FamilyMySQL:
		schemaCond := "TABLE_SCHEMA = DATABASE()"
		if schema != "" {
			schemaCond = "TABLE_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT INDEX_NAME AS name, COLUMN_NAME AS column_name, NON_UNIQUE AS non_unique, INDEX_TYPE AS index_type FROM information_schema.STATISTICS WHERE %s AND TABLE_NAME = %s ORDER BY INDEX_NAME, SEQ_IN_INDEX`,
				schemaCond, tblLit),
		}
	case FamilyPostgreSQL:
		schemaLit := QuoteStringLiteral(family, schema)
		return []string{
			fmt.Sprintf(`SELECT i.relname AS name, COALESCE(a.attname, '') AS column_name, CASE WHEN ix.indisunique THEN 1 ELSE 0 END AS is_unique, CASE WHEN ix.indisprimary THEN 1 ELSE 0 END AS is_primary, pg_catalog.pg_get_indexdef(ix.indexrelid) AS ddl FROM pg_catalog.pg_index ix JOIN pg_catalog.pg_class t ON t.oid = ix.indrelid JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace JOIN pg_catalog.pg_class i ON i.oid = ix.indexrelid LEFT JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord) ON true LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum AND k.attnum > 0 WHERE n.nspname = %s AND t.relname = %s ORDER BY i.relname, k.ord`,
				schemaLit, tblLit),
			fmt.Sprintf(`SELECT i.relname AS name, COALESCE(a.attname, '') AS column_name, CASE WHEN ix.indisunique THEN 1 ELSE 0 END AS is_unique, CASE WHEN ix.indisprimary THEN 1 ELSE 0 END AS is_primary, pg_catalog.pg_get_indexdef(ix.indexrelid) AS ddl FROM pg_catalog.pg_index ix JOIN pg_catalog.pg_class t ON t.oid = ix.indrelid JOIN pg_catalog.pg_namespace n ON n.oid = t.relnamespace JOIN pg_catalog.pg_class i ON i.oid = ix.indexrelid LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = t.oid AND a.attnum = ANY(ix.indkey) WHERE n.nspname = %s AND t.relname = %s ORDER BY i.relname, a.attnum`,
				schemaLit, tblLit),
			fmt.Sprintf(`SELECT indexname AS name, indexdef AS ddl FROM pg_indexes WHERE schemaname = %s AND tablename = %s ORDER BY indexname`,
				schemaLit, tblLit),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT i.INDEX_NAME AS name, ic.COLUMN_NAME AS column_name, i.UNIQUENESS AS uniqueness, i.INDEX_TYPE AS index_type FROM ALL_INDEXES i JOIN ALL_IND_COLUMNS ic ON i.OWNER = ic.INDEX_OWNER AND i.INDEX_NAME = ic.INDEX_NAME WHERE i.TABLE_OWNER = %s AND i.TABLE_NAME = %s ORDER BY i.INDEX_NAME, ic.COLUMN_POSITION`,
				ownerExpr, tblLit),
		}
	case FamilySQLite:
		prefix := ""
		if isSQLiteAttachedDB(database) {
			prefix = QuoteIdent(family, database) + "."
		}
		return []string{
			fmt.Sprintf(`PRAGMA %sindex_list(%s)`, prefix, QuoteStringLiteral(family, table)),
		}
	case FamilySQLServer:
		return []string{
			fmt.Sprintf(`SELECT i.name AS name, c.name AS column_name, i.is_unique AS is_unique, i.is_primary_key AS is_primary, i.type_desc AS index_type FROM sys.indexes i JOIN sys.index_columns ic ON i.object_id = ic.object_id AND i.index_id = ic.index_id JOIN sys.columns c ON ic.object_id = c.object_id AND ic.column_id = c.column_id JOIN sys.objects o ON i.object_id = o.object_id JOIN sys.schemas s ON o.schema_id = s.schema_id WHERE s.name = %s AND o.name = %s AND i.name IS NOT NULL ORDER BY i.name, ic.key_ordinal`,
				QuoteStringLiteral(family, schema), tblLit),
		}
	}
	return nil
}

func catalogConstraintsSQL(family, act, database, schema, table string) []string {
	tblLit := QuoteStringLiteral(family, table)
	switch family {
	case FamilyMySQL:
		schemaCond := "kcu.TABLE_SCHEMA = DATABASE()"
		if schema != "" {
			schemaCond = "kcu.TABLE_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		if act == "foreign_keys" {
			return []string{
				fmt.Sprintf(`SELECT kcu.CONSTRAINT_NAME AS name, 'FOREIGN KEY' AS type, kcu.COLUMN_NAME AS column_name, kcu.REFERENCED_TABLE_SCHEMA AS ref_schema, kcu.REFERENCED_TABLE_NAME AS ref_table, kcu.REFERENCED_COLUMN_NAME AS ref_column, rc.UPDATE_RULE AS on_update, rc.DELETE_RULE AS on_delete FROM information_schema.KEY_COLUMN_USAGE kcu JOIN information_schema.REFERENTIAL_CONSTRAINTS rc ON kcu.CONSTRAINT_SCHEMA = rc.CONSTRAINT_SCHEMA AND kcu.CONSTRAINT_NAME = rc.CONSTRAINT_NAME WHERE %s AND kcu.TABLE_NAME = %s AND kcu.REFERENCED_TABLE_NAME IS NOT NULL ORDER BY kcu.CONSTRAINT_NAME, kcu.ORDINAL_POSITION`,
					schemaCond, tblLit),
			}
		}
		return []string{
			fmt.Sprintf(`SELECT tc.CONSTRAINT_NAME AS name, tc.CONSTRAINT_TYPE AS type, kcu.COLUMN_NAME AS column_name, kcu.REFERENCED_TABLE_SCHEMA AS ref_schema, kcu.REFERENCED_TABLE_NAME AS ref_table, kcu.REFERENCED_COLUMN_NAME AS ref_column FROM information_schema.TABLE_CONSTRAINTS tc LEFT JOIN information_schema.KEY_COLUMN_USAGE kcu ON tc.CONSTRAINT_SCHEMA = kcu.CONSTRAINT_SCHEMA AND tc.TABLE_NAME = kcu.TABLE_NAME AND tc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME WHERE %s AND tc.TABLE_NAME = %s ORDER BY tc.CONSTRAINT_NAME, kcu.ORDINAL_POSITION`,
				strings.ReplaceAll(schemaCond, "kcu.", "tc."), tblLit),
		}
	case FamilyPostgreSQL:
		return []string{
			fmt.Sprintf(`SELECT con.conname AS name, CASE con.contype WHEN 'p' THEN 'PRIMARY KEY' WHEN 'u' THEN 'UNIQUE' WHEN 'f' THEN 'FOREIGN KEY' WHEN 'c' THEN 'CHECK' ELSE con.contype::text END AS type, pg_get_constraintdef(con.oid) AS definition FROM pg_constraint con JOIN pg_class rel ON rel.oid = con.conrelid JOIN pg_namespace nsp ON nsp.oid = rel.relnamespace WHERE nsp.nspname = %s AND rel.relname = %s ORDER BY con.conname`,
				QuoteStringLiteral(family, schema), tblLit),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT c.CONSTRAINT_NAME AS name, CASE c.CONSTRAINT_TYPE WHEN 'P' THEN 'PRIMARY KEY' WHEN 'U' THEN 'UNIQUE' WHEN 'R' THEN 'FOREIGN KEY' WHEN 'C' THEN 'CHECK' ELSE c.CONSTRAINT_TYPE END AS type, cc.COLUMN_NAME AS column_name FROM ALL_CONSTRAINTS c LEFT JOIN ALL_CONS_COLUMNS cc ON c.OWNER = cc.OWNER AND c.CONSTRAINT_NAME = cc.CONSTRAINT_NAME WHERE c.OWNER = %s AND c.TABLE_NAME = %s ORDER BY c.CONSTRAINT_NAME, cc.POSITION`,
				ownerExpr, tblLit),
		}
	case FamilySQLite:
		prefix := ""
		if isSQLiteAttachedDB(database) {
			prefix = QuoteIdent(family, database) + "."
		}
		return []string{
			fmt.Sprintf(`PRAGMA %sforeign_key_list(%s)`, prefix, QuoteStringLiteral(family, table)),
		}
	case FamilySQLServer:
		schemaLit := QuoteStringLiteral(family, schema)
		fkSQL := fmt.Sprintf(`SELECT fk.name AS name, 'FOREIGN KEY' AS type, cp.name AS column_name, '' AS definition, rs.name AS ref_schema, rt.name AS ref_table, cr.name AS ref_column, fk.update_referential_action_desc AS on_update, fk.delete_referential_action_desc AS on_delete FROM sys.foreign_keys fk JOIN sys.foreign_key_columns fkc ON fk.object_id = fkc.constraint_object_id JOIN sys.tables pt ON fkc.parent_object_id = pt.object_id JOIN sys.schemas ps ON pt.schema_id = ps.schema_id JOIN sys.columns cp ON fkc.parent_object_id = cp.object_id AND fkc.parent_column_id = cp.column_id JOIN sys.tables rt ON fkc.referenced_object_id = rt.object_id JOIN sys.schemas rs ON rt.schema_id = rs.schema_id JOIN sys.columns cr ON fkc.referenced_object_id = cr.object_id AND fkc.referenced_column_id = cr.column_id WHERE ps.name = %s AND pt.name = %s`,
			schemaLit, tblLit)
		if act == "foreign_keys" {
			return []string{fkSQL + ` ORDER BY fk.name, fkc.constraint_column_id`}
		}
		keySQL := fmt.Sprintf(`SELECT kc.name AS name, CASE kc.type WHEN 'PK' THEN 'PRIMARY KEY' WHEN 'UQ' THEN 'UNIQUE' ELSE kc.type END AS type, col.name AS column_name, '' AS definition, '' AS ref_schema, '' AS ref_table, '' AS ref_column, '' AS on_update, '' AS on_delete FROM sys.key_constraints kc JOIN sys.tables t ON kc.parent_object_id = t.object_id JOIN sys.schemas s ON t.schema_id = s.schema_id JOIN sys.index_columns ic ON kc.parent_object_id = ic.object_id AND kc.unique_index_id = ic.index_id JOIN sys.columns col ON ic.object_id = col.object_id AND ic.column_id = col.column_id WHERE s.name = %s AND t.name = %s`,
			schemaLit, tblLit)
		checkSQL := fmt.Sprintf(`SELECT cc.name AS name, 'CHECK' AS type, '' AS column_name, cc.definition AS definition, '' AS ref_schema, '' AS ref_table, '' AS ref_column, '' AS on_update, '' AS on_delete FROM sys.check_constraints cc JOIN sys.tables t ON cc.parent_object_id = t.object_id JOIN sys.schemas s ON t.schema_id = s.schema_id WHERE s.name = %s AND t.name = %s`,
			schemaLit, tblLit)
		return []string{
			keySQL + ` UNION ALL ` + checkSQL + ` UNION ALL ` + fkSQL + ` ORDER BY name`,
		}
	}
	return nil
}

func catalogTriggersSQL(family, database, schema, table string) []string {
	switch family {
	case FamilyMySQL:
		cond := "TRIGGER_SCHEMA = DATABASE()"
		if schema != "" {
			cond = "TRIGGER_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		if table != "" {
			cond += " AND EVENT_OBJECT_TABLE = " + QuoteStringLiteral(family, table)
		}
		return []string{
			fmt.Sprintf(`SELECT TRIGGER_NAME AS name, ACTION_TIMING AS timing, EVENT_MANIPULATION AS event, ACTION_STATEMENT AS definition FROM information_schema.TRIGGERS WHERE %s ORDER BY TRIGGER_NAME`, cond),
		}
	case FamilyPostgreSQL:
		cond := "event_object_schema = " + QuoteStringLiteral(family, schema)
		if table != "" {
			cond += " AND event_object_table = " + QuoteStringLiteral(family, table)
		}
		return []string{
			fmt.Sprintf(`SELECT trigger_name AS name, action_timing AS timing, event_manipulation AS event, action_statement AS definition FROM information_schema.triggers WHERE %s ORDER BY trigger_name`, cond),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		cond := "OWNER = " + ownerExpr
		if table != "" {
			cond += " AND TABLE_NAME = " + QuoteStringLiteral(family, table)
		}
		return []string{
			fmt.Sprintf(`SELECT TRIGGER_NAME AS name, TRIGGER_TYPE AS timing, TRIGGERING_EVENT AS event, TRIGGER_BODY AS definition FROM ALL_TRIGGERS WHERE %s ORDER BY TRIGGER_NAME`, cond),
		}
	case FamilySQLite:
		master := "sqlite_master"
		if isSQLiteAttachedDB(database) {
			master = QuoteIdent(family, database) + ".sqlite_master"
		}
		cond := "type = 'trigger'"
		if table != "" {
			cond += " AND tbl_name = " + QuoteStringLiteral(family, table)
		}
		return []string{
			fmt.Sprintf(`SELECT name, tbl_name AS table_name, '' AS timing, '' AS event, COALESCE(sql, '') AS definition FROM %s WHERE %s ORDER BY name`, master, cond),
		}
	case FamilySQLServer:
		cond := "s.name = " + QuoteStringLiteral(family, schema)
		if table != "" {
			cond += " AND o.name = " + QuoteStringLiteral(family, table)
		}
		return []string{
			fmt.Sprintf(`SELECT tr.name AS name, '' AS timing, '' AS event, OBJECT_DEFINITION(tr.object_id) AS definition FROM sys.triggers tr JOIN sys.objects o ON tr.parent_id = o.object_id JOIN sys.schemas s ON o.schema_id = s.schema_id WHERE %s ORDER BY tr.name`, cond),
		}
	}
	return nil
}

func catalogRoutinesSQL(family, schema string, limit int) []string {
	switch family {
	case FamilyMySQL:
		cond := "ROUTINE_SCHEMA = DATABASE()"
		if schema != "" {
			cond = "ROUTINE_SCHEMA = " + QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT ROUTINE_NAME AS name, ROUTINE_TYPE AS type, ROUTINE_SCHEMA AS schema_name, DATA_TYPE AS return_type FROM information_schema.ROUTINES WHERE %s ORDER BY ROUTINE_NAME LIMIT %d`, cond, limit),
		}
	case FamilyPostgreSQL:
		return []string{
			fmt.Sprintf(`SELECT routine_name AS name, routine_type AS type, routine_schema AS schema_name, data_type AS return_type FROM information_schema.routines WHERE routine_schema = %s ORDER BY routine_name LIMIT %d`,
				QuoteStringLiteral(family, schema), limit),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		return []string{
			fmt.Sprintf(`SELECT OBJECT_NAME AS name, OBJECT_TYPE AS type, OWNER AS schema_name FROM ALL_OBJECTS WHERE OWNER = %s AND OBJECT_TYPE IN ('FUNCTION','PROCEDURE','PACKAGE') ORDER BY OBJECT_NAME`, ownerExpr),
		}
	case FamilySQLite:
		return nil
	case FamilySQLServer:
		return []string{
			fmt.Sprintf(`SELECT TOP %d ROUTINE_NAME AS name, ROUTINE_TYPE AS type, ROUTINE_SCHEMA AS schema_name, DATA_TYPE AS return_type FROM INFORMATION_SCHEMA.ROUTINES WHERE ROUTINE_SCHEMA = %s ORDER BY ROUTINE_NAME`,
				limit, QuoteStringLiteral(family, schema)),
		}
	}
	return nil
}

func catalogDDLSQL(family, flavor, database, schema, table string) []string {
	switch family {
	case FamilyMySQL:
		q := QualifyTable(family, schema, table)
		return []string{
			"SHOW CREATE TABLE " + q,
			"SHOW CREATE VIEW " + q,
		}
	case FamilySQLite:
		master := "sqlite_master"
		if isSQLiteAttachedDB(database) {
			master = QuoteIdent(family, database) + ".sqlite_master"
		}
		return []string{
			fmt.Sprintf(`SELECT sql FROM %s WHERE name = %s AND type IN ('table','view')`, master, QuoteStringLiteral(family, table)),
		}
	case FamilyOracle:
		ownerExpr := "USER"
		if schema != "" {
			ownerExpr = QuoteStringLiteral(family, schema)
		}
		tblLit := QuoteStringLiteral(family, table)
		if flavor == "dm" {
			return []string{
				fmt.Sprintf(`SELECT DBMS_METADATA.GET_DDL('TABLE', %s, %s) AS ddl FROM DUAL`, tblLit, ownerExpr),
				fmt.Sprintf(`CALL SP_TABLEDEF(%s, %s)`, ownerExpr, tblLit),
			}
		}
		return []string{
			fmt.Sprintf(`SELECT DBMS_METADATA.GET_DDL('TABLE', %s, %s) AS ddl FROM DUAL`, tblLit, ownerExpr),
			fmt.Sprintf(`SELECT DBMS_METADATA.GET_DDL('VIEW', %s, %s) AS ddl FROM DUAL`, tblLit, ownerExpr),
		}
	case FamilySQLServer:
		return []string{
			fmt.Sprintf(`SELECT OBJECT_DEFINITION(OBJECT_ID(%s)) AS ddl`, QuoteStringLiteral(family, QualifyTable(family, schema, table))),
		}
	default:
		// PostgreSQL family returns view definitions directly for views/materialized views and empty string for regular tables
		// so LoadCatalog cleanly assembles table DDL from columns, constraints, and indexes without erroring in active transactions.
		return []string{
			fmt.Sprintf(`SELECT CASE WHEN c.relkind IN ('v', 'm') THEN pg_catalog.pg_get_viewdef(c.oid, true) ELSE '' END AS ddl FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = %s AND c.relname = %s`,
				QuoteStringLiteral(family, schema), QuoteStringLiteral(family, table)),
			fmt.Sprintf(`SELECT pg_get_viewdef(%s::regclass, true) AS ddl`, QuoteStringLiteral(family, QualifyTable(family, schema, table))),
		}
	}
}

// AssembleTableDDL constructs a CREATE TABLE statement from column, constraint, and index metadata
// when native DDL extraction is unavailable or returns empty.
func AssembleTableDDL(family, schema, table string, cols []ColumnMeta, indexes []IndexMeta, constraints []ConstraintMeta) string {
	var b strings.Builder
	qualifiedTable := QualifyTable(family, schema, table)
	b.WriteString("CREATE TABLE ")
	b.WriteString(qualifiedTable)
	b.WriteString(" (\n")
	var pkCols []string
	for i, col := range cols {
		if i > 0 {
			b.WriteString(",\n")
		}
		b.WriteString("  ")
		b.WriteString(QuoteIdent(family, col.Name))
		b.WriteByte(' ')
		b.WriteString(formatColumnDDLType(col))
		if !col.Nullable || col.PrimaryKey {
			b.WriteString(" NOT NULL")
		}
		if col.DefaultValue != "" {
			b.WriteString(" DEFAULT ")
			b.WriteString(col.DefaultValue)
		}
		if col.PrimaryKey {
			pkCols = append(pkCols, QuoteIdent(family, col.Name))
		}
	}
	hasPKConstraint := false
	constraintIndexNames := make(map[string]bool, len(constraints))
	uniqueColSigs := make(map[string]bool, len(constraints))
	var formattedConstraints []struct {
		name string
		body string
	}
	for _, con := range constraints {
		cType := strings.ToUpper(strings.TrimSpace(con.Type))
		body := strings.TrimSpace(con.Definition)
		if body == "" {
			body = formatConstraintBody(family, cType, con)
		} else if cType == "CHECK" && !strings.HasPrefix(strings.ToUpper(body), "CHECK") {
			body = "CHECK " + body
		}
		if body == "" {
			continue
		}
		if cType == "PRIMARY KEY" || strings.HasPrefix(strings.ToUpper(body), "PRIMARY KEY") {
			hasPKConstraint = true
		}
		if name := strings.ToLower(strings.TrimSpace(con.Name)); name != "" {
			constraintIndexNames[name] = true
		}
		if cType == "UNIQUE" && len(con.Columns) > 0 {
			uniqueColSigs[normalizedColumnListKey(con.Columns)] = true
		}
		formattedConstraints = append(formattedConstraints, struct {
			name string
			body string
		}{name: strings.TrimSpace(con.Name), body: body})
	}
	if len(pkCols) > 0 && !hasPKConstraint {
		b.WriteString(",\n  PRIMARY KEY (")
		b.WriteString(strings.Join(pkCols, ", "))
		b.WriteByte(')')
	}
	for _, con := range formattedConstraints {
		b.WriteString(",\n  ")
		if con.name != "" {
			b.WriteString("CONSTRAINT ")
			b.WriteString(QuoteIdent(family, con.name))
			b.WriteByte(' ')
		}
		b.WriteString(con.body)
	}
	b.WriteString("\n);")
	pkEmitted := hasPKConstraint || len(pkCols) > 0
	for _, idx := range indexes {
		if pkEmitted && idx.Primary {
			continue
		}
		if constraintIndexNames[strings.ToLower(strings.TrimSpace(idx.Name))] {
			continue
		}
		if idx.Unique && len(idx.Columns) > 0 && uniqueColSigs[normalizedColumnListKey(idx.Columns)] {
			continue
		}
		idxDDL := strings.TrimSpace(idx.DDL)
		if idxDDL == "" && len(idx.Columns) > 0 && strings.TrimSpace(idx.Name) != "" {
			qCols := make([]string, len(idx.Columns))
			for i, c := range idx.Columns {
				qCols[i] = QuoteIdent(family, c)
			}
			createKW := "CREATE INDEX "
			if idx.Unique {
				createKW = "CREATE UNIQUE INDEX "
			}
			idxDDL = fmt.Sprintf("%s%s ON %s (%s);", createKW, QuoteIdent(family, idx.Name), qualifiedTable, strings.Join(qCols, ", "))
		}
		if idxDDL == "" {
			continue
		}
		b.WriteString("\n")
		b.WriteString(idxDDL)
		if !strings.HasSuffix(idxDDL, ";") {
			b.WriteByte(';')
		}
	}
	return b.String()
}

func formatColumnDDLType(col ColumnMeta) string {
	tName := strings.TrimSpace(col.NativeType)
	if tName == "" {
		tName = strings.TrimSpace(col.Kind)
	}
	if tName == "" {
		return "TEXT"
	}
	if strings.Contains(tName, "(") || col.Precision <= 0 || col.Precision >= 100000 {
		return tName
	}
	lower := strings.ToLower(tName)
	switch {
	case strings.Contains(lower, "decimal") || strings.Contains(lower, "numeric") || lower == "number":
		if col.Scale > 0 {
			return fmt.Sprintf("%s(%d,%d)", tName, col.Precision, col.Scale)
		}
		return fmt.Sprintf("%s(%d)", tName, col.Precision)
	case strings.Contains(lower, "varchar") || strings.Contains(lower, "character varying") ||
		lower == "char" || lower == "nchar" || lower == "character" ||
		lower == "binary" || lower == "varbinary":
		return fmt.Sprintf("%s(%d)", tName, col.Precision)
	default:
		return tName
	}
}

func formatConstraintBody(family, cType string, con ConstraintMeta) string {
	quoteList := func(cols []string) string {
		q := make([]string, len(cols))
		for i, c := range cols {
			q[i] = QuoteIdent(family, c)
		}
		return strings.Join(q, ", ")
	}
	switch cType {
	case "PRIMARY KEY":
		if len(con.Columns) == 0 {
			return ""
		}
		return "PRIMARY KEY (" + quoteList(con.Columns) + ")"
	case "UNIQUE":
		if len(con.Columns) == 0 {
			return ""
		}
		return "UNIQUE (" + quoteList(con.Columns) + ")"
	case "FOREIGN KEY":
		if len(con.Columns) == 0 || strings.TrimSpace(con.RefTable) == "" {
			return ""
		}
		ref := QualifyTable(family, con.RefSchema, con.RefTable)
		out := "FOREIGN KEY (" + quoteList(con.Columns) + ") REFERENCES " + ref
		if len(con.RefColumns) > 0 {
			out += " (" + quoteList(con.RefColumns) + ")"
		}
		if up := strings.TrimSpace(con.OnUpdate); up != "" && !strings.EqualFold(up, "NO ACTION") && !strings.EqualFold(up, "NO_ACTION") {
			out += " ON UPDATE " + strings.ReplaceAll(up, "_", " ")
		}
		if del := strings.TrimSpace(con.OnDelete); del != "" && !strings.EqualFold(del, "NO ACTION") && !strings.EqualFold(del, "NO_ACTION") {
			out += " ON DELETE " + strings.ReplaceAll(del, "_", " ")
		}
		return out
	default:
		return ""
	}
}

func normalizedColumnListKey(cols []string) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = strings.ToLower(strings.TrimSpace(c))
	}
	return strings.Join(parts, ",")
}

func cellStr(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func colIndexMap(cols []ColumnMeta) map[string]int {
	m := make(map[string]int, len(cols))
	for i, c := range cols {
		key := strings.ToLower(strings.TrimSpace(c.Label))
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(c.Name))
		}
		m[key] = i
	}
	return m
}

func rowCellByKey(row []any, idx map[string]int, keys ...string) string {
	for _, k := range keys {
		if i, ok := idx[k]; ok && i < len(row) {
			return cellStr(row[i])
		}
	}
	return ""
}

func parseCatalogItems(action string, qr *QueryResult, family, database, schema string) []CatalogItem {
	if qr == nil || len(qr.Rows) == 0 {
		return []CatalogItem{}
	}
	idx := colIndexMap(qr.Columns)
	items := make([]CatalogItem, 0, len(qr.Rows))
	for _, row := range qr.Rows {
		if len(row) == 0 {
			continue
		}
		var name string
		if family == FamilySQLite && (action == "databases" || action == "schemas") {
			// PRAGMA database_list returns: seq, name, file
			name = rowCellByKey(row, idx, "name")
			if name == "" && len(row) >= 2 {
				name = cellStr(row[1])
			}
		} else {
			name = rowCellByKey(row, idx, "name", "table_name", "schema_name", "table_schem", "table_cat", "datname", "username")
			if name == "" {
				name = cellStr(row[0])
			}
		}
		if name == "" {
			continue
		}
		var itemType string
		switch action {
		case "databases":
			itemType = "database"
		case "schemas":
			itemType = "schema"
		default:
			rawType := strings.ToLower(rowCellByKey(row, idx, "type", "table_type"))
			switch {
			case strings.Contains(rawType, "view"):
				itemType = "view"
			case strings.Contains(rawType, "table"):
				itemType = "table"
			case rawType != "":
				itemType = rawType
			default:
				itemType = "table"
			}
		}
		item := CatalogItem{
			Name:       name,
			Type:       itemType,
			Database:   database,
			Schema:     rowCellByKey(row, idx, "schema_name", "table_schema", "table_schem", "owner"),
			Engine:     rowCellByKey(row, idx, "engine"),
			Comment:    rowCellByKey(row, idx, "comment", "remarks"),
			Definition: rowCellByKey(row, idx, "definition", "sql"),
		}
		if item.Schema == "" {
			item.Schema = schema
		}
		if rcStr := rowCellByKey(row, idx, "row_count", "table_rows", "num_rows"); rcStr != "" {
			if n, err := strconv.ParseInt(rcStr, 10, 64); err == nil {
				item.RowCount = &n
				item.RowEstimate = &n
			}
		}
		items = append(items, item)
	}
	return items
}

func parseCatalogColumns(qr *QueryResult, family, schema, table string) []ColumnMeta {
	if qr == nil || len(qr.Rows) == 0 {
		return []ColumnMeta{}
	}
	idx := colIndexMap(qr.Columns)
	cols := make([]ColumnMeta, 0, len(qr.Rows))
	for _, row := range qr.Rows {
		if len(row) == 0 {
			continue
		}
		var col ColumnMeta
		if family == FamilySQLite {
			// PRAGMA table_xinfo / table_info: cid, name, type, notnull, dflt_value, pk[, hidden]
			col.Name = rowCellByKey(row, idx, "name")
			if col.Name == "" && len(row) > 1 {
				col.Name = cellStr(row[1])
			}
			col.Label = col.Name
			col.NativeType = rowCellByKey(row, idx, "type")
			if col.NativeType == "" && len(row) > 2 {
				col.NativeType = cellStr(row[2])
			}
			notNull := rowCellByKey(row, idx, "notnull")
			if notNull == "" && len(row) > 3 {
				notNull = cellStr(row[3])
			}
			col.Nullable = notNull != "1" && !strings.EqualFold(notNull, "true")
			col.DefaultValue = rowCellByKey(row, idx, "dflt_value")
			if col.DefaultValue == "" && len(row) > 4 {
				col.DefaultValue = cellStr(row[4])
			}
			pk := rowCellByKey(row, idx, "pk")
			if pk == "" && len(row) > 5 {
				pk = cellStr(row[5])
			}
			col.PrimaryKey = pk != "" && pk != "0"
		} else {
			col.Name = rowCellByKey(row, idx, "name", "column_name")
			col.Label = col.Name
			col.NativeType = resolveCatalogNativeType(row, idx)
			nullStr := strings.ToUpper(strings.TrimSpace(rowCellByKey(row, idx, "is_nullable", "nullable")))
			col.Nullable = nullStr == "YES" || nullStr == "Y" || nullStr == "1" || nullStr == "TRUE"
			col.DefaultValue = rowCellByKey(row, idx, "default_value", "column_default", "column_def")
			col.Comment = rowCellByKey(row, idx, "comment", "remarks")
			keyStr := strings.ToUpper(strings.TrimSpace(rowCellByKey(row, idx, "column_key")))
			pkStr := strings.ToUpper(strings.TrimSpace(rowCellByKey(row, idx, "primary_key")))
			col.PrimaryKey = keyStr == "PRI" || pkStr == "1" || pkStr == "TRUE" || pkStr == "T" || pkStr == "YES"
			extra := strings.ToLower(rowCellByKey(row, idx, "extra", "is_identity", "is_autoincrement"))
			col.AutoIncrement = strings.Contains(extra, "auto_increment") || extra == "1" || extra == "true" || extra == "yes"
			if p, err := strconv.Atoi(rowCellByKey(row, idx, "precision", "column_size", "character_maximum_length")); err == nil {
				col.Precision = p
			}
			if s, err := strconv.Atoi(rowCellByKey(row, idx, "scale", "decimal_digits")); err == nil {
				col.Scale = s
			}
			if explicitKind := strings.ToLower(strings.TrimSpace(rowCellByKey(row, idx, "kind"))); explicitKind != "" && explicitKind != "unknown" {
				col.Kind = explicitKind
			}
		}
		if col.PrimaryKey {
			col.Nullable = false
		}
		if col.Kind == "" || col.Kind == "unknown" {
			col.Kind = inferColumnKind(col.NativeType)
		}
		col.Schema = schema
		col.Table = table
		if col.Name != "" {
			cols = append(cols, col)
		}
	}
	return cols
}

func resolveCatalogNativeType(row []any, idx map[string]int) string {
	var numericFallback string
	for _, key := range []string{"native_type", "column_type", "type_name", "data_type"} {
		val := strings.TrimSpace(rowCellByKey(row, idx, key))
		if val == "" {
			continue
		}
		if _, err := strconv.Atoi(val); err == nil {
			if numericFallback == "" {
				numericFallback = val
			}
			continue
		}
		return val
	}
	if numericFallback != "" {
		if code, err := strconv.Atoi(numericFallback); err == nil {
			return jdbcTypeCodeToSQLName(code)
		}
	}
	return ""
}

func jdbcTypeCodeToSQLName(code int) string {
	switch code {
	case -7:
		return "BIT"
	case -6:
		return "TINYINT"
	case 5:
		return "SMALLINT"
	case 4:
		return "INTEGER"
	case -5:
		return "BIGINT"
	case 6:
		return "FLOAT"
	case 7:
		return "REAL"
	case 8:
		return "DOUBLE"
	case 2:
		return "NUMERIC"
	case 3:
		return "DECIMAL"
	case 1:
		return "CHAR"
	case 12:
		return "VARCHAR"
	case -1:
		return "LONGVARCHAR"
	case -15:
		return "NCHAR"
	case -9:
		return "NVARCHAR"
	case -16:
		return "LONGNVARCHAR"
	case 91:
		return "DATE"
	case 92:
		return "TIME"
	case 93:
		return "TIMESTAMP"
	case 2013:
		return "TIME WITH TIME ZONE"
	case 2014:
		return "TIMESTAMP WITH TIME ZONE"
	case -2:
		return "BINARY"
	case -3:
		return "VARBINARY"
	case -4:
		return "LONGVARBINARY"
	case 2004:
		return "BLOB"
	case 2005:
		return "CLOB"
	case 2011:
		return "NCLOB"
	case 16:
		return "BOOLEAN"
	case 2003:
		return "ARRAY"
	case 2009:
		return "XML"
	default:
		return "VARCHAR"
	}
}

func inferColumnKind(nativeType string) string {
	t := strings.ToLower(strings.TrimSpace(nativeType))
	switch {
	case strings.Contains(t, "bool"):
		return "bool"
	case strings.Contains(t, "int") || strings.Contains(t, "serial"):
		return "int"
	case strings.Contains(t, "decimal") || strings.Contains(t, "numeric") || strings.Contains(t, "money"):
		return "decimal"
	case strings.Contains(t, "float") || strings.Contains(t, "double") || strings.Contains(t, "real"):
		return "float"
	case strings.Contains(t, "json"):
		return "json"
	case strings.Contains(t, "uuid"):
		return "uuid"
	case strings.Contains(t, "blob") || strings.Contains(t, "bytea") || strings.Contains(t, "binary") || strings.Contains(t, "raw") || strings.Contains(t, "image"):
		return "binary"
	case strings.Contains(t, "timestamptz") || strings.Contains(t, "with time zone"):
		return "timestamp_tz"
	case strings.Contains(t, "timestamp") || strings.Contains(t, "datetime"):
		return "timestamp"
	case t == "date":
		return "date"
	case t == "time" || strings.HasPrefix(t, "time("):
		return "time"
	case strings.Contains(t, "geom") || strings.Contains(t, "geog") || strings.Contains(t, "point"):
		return "geometry"
	case strings.HasSuffix(t, "[]") || strings.Contains(t, "array"):
		return "array"
	case strings.Contains(t, "char") || strings.Contains(t, "text") || strings.Contains(t, "clob") || strings.Contains(t, "xml") || strings.Contains(t, "enum"):
		return "text"
	default:
		return "unknown"
	}
}

func parseCatalogIndexes(qr *QueryResult, family string) []IndexMeta {
	if qr == nil || len(qr.Rows) == 0 {
		return []IndexMeta{}
	}
	idx := colIndexMap(qr.Columns)
	byName := make(map[string]*IndexMeta)
	var order []string
	for _, row := range qr.Rows {
		if len(row) == 0 {
			continue
		}
		name := rowCellByKey(row, idx, "name", "indexname", "index_name")
		if name == "" && family == FamilySQLite && len(row) > 1 {
			name = cellStr(row[1])
		}
		if name == "" {
			continue
		}
		entry, exists := byName[name]
		if !exists {
			ddl := rowCellByKey(row, idx, "ddl", "indexdef")
			entry = &IndexMeta{
				Name:       name,
				Type:       rowCellByKey(row, idx, "index_type", "type"),
				DDL:        ddl,
				Definition: ddl,
				Primary:    strings.EqualFold(name, "PRIMARY") || strings.HasPrefix(strings.ToUpper(name), "PRIMARY_KEY") || strings.HasPrefix(strings.ToUpper(name), "SYS_IDX_PK_"),
			}
			if u := rowCellByKey(row, idx, "unique", "is_unique"); u == "1" || strings.EqualFold(u, "true") || strings.EqualFold(u, "t") {
				entry.Unique = true
			}
			if nu := rowCellByKey(row, idx, "non_unique"); nu == "0" || strings.EqualFold(nu, "false") || strings.EqualFold(nu, "f") {
				entry.Unique = true
			}
			if strings.EqualFold(rowCellByKey(row, idx, "uniqueness"), "UNIQUE") {
				entry.Unique = true
			}
			if strings.Contains(strings.ToUpper(entry.DDL), "UNIQUE INDEX") {
				entry.Unique = true
			}
			if p := rowCellByKey(row, idx, "is_primary"); p == "1" || strings.EqualFold(p, "true") || strings.EqualFold(p, "t") {
				entry.Primary = true
			}
			if family == FamilySQLite {
				origin := rowCellByKey(row, idx, "origin")
				if origin == "" && len(row) > 3 {
					origin = cellStr(row[3])
				}
				if strings.EqualFold(origin, "pk") {
					entry.Primary = true
					entry.Unique = true
				}
			}
			byName[name] = entry
			order = append(order, name)
		}
		if colName := rowCellByKey(row, idx, "column_name"); colName != "" {
			entry.Columns = append(entry.Columns, colName)
		}
	}
	out := make([]IndexMeta, 0, len(order))
	for _, name := range order {
		entry := byName[name]
		if len(entry.Columns) == 0 && entry.DDL != "" && family == FamilyPostgreSQL {
			entry.Columns = extractPGIndexColumnsFromDDL(entry.DDL)
		}
		out = append(out, *entry)
	}
	return out
}

func extractPGIndexColumnsFromDDL(ddl string) []string {
	openIdx := strings.IndexByte(ddl, '(')
	if openIdx < 0 {
		return nil
	}
	depth := 0
	closeIdx := -1
	for i := openIdx; i < len(ddl); i++ {
		switch ddl[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx <= openIdx+1 {
		return nil
	}
	inner := ddl[openIdx+1 : closeIdx]
	var cols []string
	for part := range strings.SplitSeq(inner, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.Contains(part, "(") {
			continue
		}
		// Strip trailing sort/nulls modifiers (e.g. "col DESC NULLS LAST").
		if part[0] == '"' {
			endQ := strings.IndexByte(part[1:], '"')
			if endQ >= 0 {
				cols = append(cols, strings.ReplaceAll(part[1:1+endQ], `""`, `"`))
				continue
			}
		}
		fields := strings.Fields(part)
		if len(fields) > 0 {
			cols = append(cols, strings.Trim(fields[0], `"`))
		}
	}
	return cols
}

func parseCatalogConstraints(qr *QueryResult, family string) []ConstraintMeta {
	if qr == nil || len(qr.Rows) == 0 {
		return []ConstraintMeta{}
	}
	idx := colIndexMap(qr.Columns)
	if family == FamilySQLite {
		// PRAGMA foreign_key_list: id, seq, table, from, to, on_update, on_delete, match
		byID := make(map[string]*ConstraintMeta)
		var order []string
		for _, row := range qr.Rows {
			fkID := rowCellByKey(row, idx, "id")
			if fkID == "" && len(row) > 0 {
				fkID = cellStr(row[0])
			}
			key := "fk_" + fkID
			entry, exists := byID[key]
			if !exists {
				entry = &ConstraintMeta{
					Name:     key,
					Type:     "FOREIGN KEY",
					RefTable: rowCellByKey(row, idx, "table"),
					OnUpdate: rowCellByKey(row, idx, "on_update"),
					OnDelete: rowCellByKey(row, idx, "on_delete"),
				}
				byID[key] = entry
				order = append(order, key)
			}
			if fromCol := rowCellByKey(row, idx, "from"); fromCol != "" {
				entry.Columns = append(entry.Columns, fromCol)
			}
			if toCol := rowCellByKey(row, idx, "to"); toCol != "" {
				entry.RefColumns = append(entry.RefColumns, toCol)
			}
		}
		out := make([]ConstraintMeta, 0, len(order))
		for _, k := range order {
			out = append(out, *byID[k])
		}
		return out
	}

	byName := make(map[string]*ConstraintMeta)
	var order []string
	for _, row := range qr.Rows {
		name := rowCellByKey(row, idx, "name", "constraint_name", "fk_name")
		if name == "" {
			continue
		}
		entry, exists := byName[name]
		if !exists {
			cType := rowCellByKey(row, idx, "type", "constraint_type")
			if cType == "" && rowCellByKey(row, idx, "pktable_name") != "" {
				cType = "FOREIGN KEY"
			}
			entry = &ConstraintMeta{
				Name:       name,
				Type:       cType,
				Definition: rowCellByKey(row, idx, "definition"),
				RefSchema:  rowCellByKey(row, idx, "ref_schema", "pktable_schem"),
				RefTable:   rowCellByKey(row, idx, "ref_table", "pktable_name"),
				OnUpdate:   rowCellByKey(row, idx, "on_update", "update_rule"),
				OnDelete:   rowCellByKey(row, idx, "on_delete", "delete_rule"),
			}
			byName[name] = entry
			order = append(order, name)
		}
		if c := rowCellByKey(row, idx, "column_name", "fkcolumn_name"); c != "" {
			entry.Columns = appendUniqueColumn(entry.Columns, c)
		}
		if colsRaw := rowCellByKey(row, idx, "columns"); colsRaw != "" {
			for _, c := range splitConstraintColumnList(colsRaw) {
				entry.Columns = appendUniqueColumn(entry.Columns, c)
			}
		}
		if rc := rowCellByKey(row, idx, "ref_column", "pkcolumn_name"); rc != "" {
			entry.RefColumns = appendUniqueColumn(entry.RefColumns, rc)
		}
		if refColsRaw := rowCellByKey(row, idx, "ref_columns"); refColsRaw != "" {
			for _, rc := range splitConstraintColumnList(refColsRaw) {
				entry.RefColumns = appendUniqueColumn(entry.RefColumns, rc)
			}
		}
	}
	out := make([]ConstraintMeta, 0, len(order))
	for _, name := range order {
		out = append(out, *byName[name])
	}
	return out
}

func appendUniqueColumn(cols []string, col string) []string {
	c := strings.TrimSpace(col)
	if c == "" || slices.Contains(cols, c) {
		return cols
	}
	return append(cols, c)
}

func splitConstraintColumnList(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	trimmed = strings.TrimPrefix(trimmed, "[")
	trimmed = strings.TrimSuffix(trimmed, "]")
	var out []string
	for part := range strings.SplitSeq(trimmed, ",") {
		p := strings.TrimSpace(part)
		p = strings.Trim(p, `"'`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseCatalogTriggers(qr *QueryResult) []TriggerMeta {
	if qr == nil || len(qr.Rows) == 0 {
		return []TriggerMeta{}
	}
	idx := colIndexMap(qr.Columns)
	out := make([]TriggerMeta, 0, len(qr.Rows))
	for _, row := range qr.Rows {
		name := rowCellByKey(row, idx, "name", "trigger_name")
		if name == "" && len(row) > 0 {
			name = cellStr(row[0])
		}
		if name == "" {
			continue
		}
		out = append(out, TriggerMeta{
			Name:       name,
			Timing:     rowCellByKey(row, idx, "timing", "action_timing"),
			Event:      rowCellByKey(row, idx, "event", "event_manipulation"),
			Definition: rowCellByKey(row, idx, "definition", "action_statement", "sql"),
		})
	}
	return out
}

func parseCatalogRoutines(qr *QueryResult) []RoutineMeta {
	if qr == nil || len(qr.Rows) == 0 {
		return []RoutineMeta{}
	}
	idx := colIndexMap(qr.Columns)
	out := make([]RoutineMeta, 0, len(qr.Rows))
	for _, row := range qr.Rows {
		name := rowCellByKey(row, idx, "name", "routine_name")
		if name == "" && len(row) > 0 {
			name = cellStr(row[0])
		}
		if name == "" {
			continue
		}
		out = append(out, RoutineMeta{
			Name:       name,
			Type:       rowCellByKey(row, idx, "type", "routine_type"),
			Schema:     rowCellByKey(row, idx, "schema_name", "routine_schema"),
			ReturnType: rowCellByKey(row, idx, "return_type", "data_type"),
			Definition: rowCellByKey(row, idx, "definition"),
		})
	}
	return out
}
