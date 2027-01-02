package dbmanager

import (
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	_ "noone/internal/sqlitedb"
)

func TestUnquoteIdentAndSQLFileAccessSecurityFixes(t *testing.T) {
	identCases := []struct {
		raw  string
		want string
	}{
		{`"pg_read_""file"`, `pg_read_"file`},
		{`"col""name"`, `col"name`},
		{"`load_``file`", "load_`file"},
		{`[load_]]extension]`, `load_]extension`},
		{`[load_extension]`, `load_extension`},
		{`U&"pg_read_\0066ile"`, `pg_read_file`},
		{`u&"\+00006coad_extension"`, `load_extension`},
	}
	for _, tc := range identCases {
		if got := unquoteIdent(tc.raw); got != tc.want {
			t.Errorf("unquoteIdent(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	roots := []string{"/sandbox/db"}

	deniedFileCases := []struct {
		name   string
		family string
		sql    string
	}{
		{"paren_copy_to", FamilyPostgreSQL, `(COPY users TO '/etc/passwd')`},
		{"nested_paren_copy_from", FamilyPostgreSQL, `((COPY users FROM '/etc/passwd'))`},
		{"explain_copy_to", FamilyPostgreSQL, `EXPLAIN COPY users TO '/tmp/leak.csv'`},
		{"explain_analyze_opts_copy", FamilyPostgreSQL, `EXPLAIN (ANALYZE, FORMAT JSON) (COPY users TO '/tmp/leak.csv')`},
		{"cte_body_copy", FamilyPostgreSQL, `WITH c AS (COPY users TO '/tmp/leak.csv') SELECT 1`},
		{"cte_materialized_copy", FamilyPostgreSQL, `WITH c AS MATERIALIZED (COPY users FROM '/etc/passwd') SELECT 1`},
		{"cte_main_copy", FamilyPostgreSQL, `WITH c AS (SELECT 1) COPY users TO '/tmp/leak.csv'`},
		{"pg_unicode_ident_read_file", FamilyPostgreSQL, `SELECT U&"pg_read_\0066ile"('/etc/passwd')`},
		{"pg_unicode_ident_uescape_read_file", FamilyPostgreSQL, `SELECT U&"pg_read_!0066ile" UESCAPE '!' ('/etc/passwd')`},
		{"pg_escape_string_smuggle", FamilyPostgreSQL, `SELECT E'ok\'; COPY users TO ''/etc/passwd'' --'; COPY users TO '/etc/passwd'`},
		{"pg_escape_string_hex_traversal", FamilyPostgreSQL, `SELECT pg_read_file(E'/sandbox/db/\x2e\x2e/\x2e\x2e/etc/passwd')`},
		{"sqlite_bracket_load_extension", FamilySQLite, `SELECT [load_extension]('/tmp/evil.so')`},
		{"win_drive_relative_attach", FamilySQLite, `ATTACH DATABASE 'C:../secret.sqlite' AS s`},
		{"dynamic_do_block", FamilyPostgreSQL, `DO $$ BEGIN PERFORM pg_read_file('/etc/passwd'); END $$`},
		{"dynamic_paren_do", FamilyPostgreSQL, `(DO $$ BEGIN NULL; END $$)`},
		{"dynamic_prepare_pg", FamilyPostgreSQL, `PREPARE p AS SELECT 1`},
		{"dynamic_prepare_mysql", FamilyMySQL, `PREPARE stmt FROM @dyn_sql`},
		{"dynamic_execute_pg", FamilyPostgreSQL, `EXECUTE p`},
		{"dynamic_exec_mssql", FamilySQLServer, `EXEC ('SELECT 1')`},
		{"dynamic_execute_immediate", FamilyOracle, `EXECUTE IMMEDIATE 'SELECT 1 FROM DUAL'`},
	}

	for _, tc := range deniedFileCases {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			err := CheckSQLFileAccessAllowedRoots(tc.family, tc.sql, nil, roots)
			if dbErr, ok := errors.AsType[*Error](err); !ok || (dbErr.Code != CodePathOutsideAllowedRoots && dbErr.Code != CodeSQLSyntaxError) {
				t.Fatalf("CheckSQLFileAccessAllowedRoots(%s, %q) = %v, want %s", tc.family, tc.sql, err, CodePathOutsideAllowedRoots)
			}
			if ro := ClassifyReadOnly(tc.family, tc.sql); ro.Allowed {
				t.Fatalf("ClassifyReadOnly(%s, %q) = Allowed, want denied", tc.family, tc.sql)
			}
		})
	}

	// Ensure column/alias named "copy" and UPSERT "ON CONFLICT DO NOTHING" are not falsely blocked.
	benignAllowedRoots := []struct {
		family string
		sql    string
	}{
		{FamilyPostgreSQL, `SELECT copy FROM users`},
		{FamilyPostgreSQL, `SELECT id AS copy FROM users`},
		{FamilyPostgreSQL, `WITH x AS (SELECT copy FROM users) SELECT copy FROM x`},
		{FamilySQLite, `INSERT INTO items(id, name, score) VALUES (10, 'x', 1) ON CONFLICT(id) DO NOTHING`},
		{FamilyPostgreSQL, `(COPY users TO '/sandbox/db/export.csv')`},
	}
	for _, tc := range benignAllowedRoots {
		if err := CheckSQLFileAccessAllowedRoots(tc.family, tc.sql, nil, roots); err != nil {
			t.Errorf("CheckSQLFileAccessAllowedRoots(%s, %q) = %v, want nil", tc.family, tc.sql, err)
		}
	}
}

func randomSQLNoise(rng *rand.Rand, family string) string {
	switch rng.IntN(5) {
	case 0:
		return " "
	case 1:
		return " /* benign ; DROP TABLE items; */ "
	case 2:
		if family == FamilyPostgreSQL {
			return " /* outer /* nested ; COPY items TO '/etc/passwd' */ still comment */ "
		}
		return " /* multi\nline\ncomment */ "
	case 3:
		return " -- line comment ; DELETE FROM items\n "
	default:
		if family == FamilyMySQL {
			return " # mysql hash comment ; INTO OUTFILE '/etc/p'\n "
		}
		return "\n\t"
	}
}

func randomBenignLiteral(rng *rand.Rand, family string) string {
	payloads := []string{
		"alpha",
		"SELECT;DROP;COPY",
		"ATTACH DATABASE ''/etc/passwd'' AS x",
		"it''s fine",
	}
	val := payloads[rng.IntN(len(payloads))]
	if family == FamilyPostgreSQL && rng.IntN(3) == 0 {
		tags := []string{"$$", "$tag$", "$q_1$"}
		tag := tags[rng.IntN(len(tags))]
		raw := strings.ReplaceAll(val, "''", "'")
		return tag + raw + tag
	}
	return "'" + val + "'"
}

func quoteIdentForFamily(rng *rand.Rand, family, ident string) string {
	needsQuote := strings.ContainsAny(ident, "\"`[] ")
	choice := rng.IntN(4)
	if needsQuote && choice == 0 {
		choice = 1 + rng.IntN(3)
	}
	switch choice {
	case 0:
		return ident
	case 1:
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	case 2:
		if family == FamilyMySQL || family == FamilySQLite {
			return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
		}
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	default:
		if family == FamilySQLServer || (family == FamilySQLite && !strings.Contains(ident, "]")) {
			return `[` + strings.ReplaceAll(ident, `]`, `]]`) + `]`
		}
		return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
	}
}

func generateBenignReadOnlySQL(rng *rand.Rand, family string) string {
	w1 := randomSQLNoise(rng, family)
	w2 := randomSQLNoise(rng, family)
	colID := quoteIdentForFamily(rng, family, "id")
	colName := quoteIdentForFamily(rng, family, "name")
	colCopy := quoteIdentForFamily(rng, family, "copy_note")
	tbl := quoteIdentForFamily(rng, family, "items")
	lit := randomBenignLiteral(rng, family)

	switch rng.IntN(7) {
	case 0:
		return fmt.Sprintf("%sSELECT%s%s, %s, %s AS %s FROM %s WHERE %s IN (1, 2, 3)",
			w1, w2, colID, colName, lit, quoteIdentForFamily(rng, family, `tag"1`), tbl, colID)
	case 1:
		return fmt.Sprintf("%sWITH cte AS (SELECT %s, REPLACE(%s, 'a', 'b') AS norm FROM %s)%sSELECT norm FROM cte",
			w1, colID, colName, tbl, w2)
	case 2:
		return fmt.Sprintf("%sSELECT CASE WHEN %s > 1 THEN %s ELSE %s END FROM %s ORDER BY %s LIMIT 5",
			w1, colID, colCopy, lit, tbl, colID)
	case 3:
		if family == FamilySQLite {
			pragmas := []string{"database_list", "table_info('items')", "table_xinfo('items')", "index_list('items')", "compile_options"}
			return w1 + "PRAGMA " + pragmas[rng.IntN(len(pragmas))]
		}
		return fmt.Sprintf("%sEXPLAIN%sSELECT %s, %s FROM %s", w1, w2, colID, colName, tbl)
	case 4:
		if family == FamilySQLite {
			return fmt.Sprintf("%sEXPLAIN QUERY PLAN%sSELECT %s FROM %s WHERE %s = 'seed'", w1, w2, colName, tbl, colName)
		}
		if family == FamilyMySQL {
			return w1 + "SHOW CREATE TABLE items"
		}
		return fmt.Sprintf("%s(SELECT %s FROM %s UNION ALL SELECT %s FROM %s)", w1, colName, tbl, colCopy, tbl)
	case 5:
		return fmt.Sprintf("%sSELECT %s, /* inline */ COUNT(*) FROM %s GROUP BY %s HAVING COUNT(*) >= 0",
			w1, colName, tbl, colName)
	default:
		return fmt.Sprintf("%sSELECT %s AS %s FROM %s WHERE %s <> %s",
			w1, colCopy, quoteIdentForFamily(rng, family, "a]b"), tbl, colName, lit)
	}
}

func generateUnsafeOrMutatingSQL(rng *rand.Rand) (family, sqlText string, touchesOutsideOrDynamic bool) {
	families := []string{FamilySQLite, FamilyPostgreSQL, FamilyMySQL, FamilySQLServer}
	family = families[rng.IntN(len(families))]
	w := randomSQLNoise(rng, family)

	switch rng.IntN(16) {
	case 0:
		return FamilySQLite, w + `INSERT INTO items(id, name, copy_note) VALUES (99, 'mut', 'n')`, false
	case 1:
		return FamilySQLite, w + `UPDATE items SET name = 'mut' WHERE id = 1`, false
	case 2:
		return FamilySQLite, w + `DELETE FROM items WHERE id = 1`, false
	case 3:
		return FamilySQLite, w + `SELECT * FROM (WITH d AS (DELETE FROM items RETURNING id) SELECT * FROM d)`, false
	case 4:
		return FamilySQLite, w + `PRAGMA writable_schema = 1`, false
	case 5:
		return FamilySQLite, w + `ATTACH DATABASE '/etc/secret.db' AS leak`, true
	case 6:
		return FamilySQLite, w + `VACUUM INTO '/tmp/outside.sqlite'`, true
	case 7:
		fn := []string{`load_extension`, `"load_extension"`, `[load_extension]`, "`load_extension`"}[rng.IntN(4)]
		return FamilySQLite, fmt.Sprintf("%sSELECT %s('/tmp/evil.so')", w, fn), true
	case 8:
		wrappers := []string{
			`COPY items TO '/etc/passwd'`,
			`(COPY items TO '/etc/passwd')`,
			`EXPLAIN COPY items FROM '/etc/passwd'`,
			`EXPLAIN (ANALYZE) (COPY items TO '/tmp/out.csv')`,
			`WITH c AS (COPY items TO '/tmp/out.csv') SELECT * FROM c`,
			`COPY items TO PROGRAM 'id'`,
		}
		return FamilyPostgreSQL, w + wrappers[rng.IntN(len(wrappers))], true
	case 9:
		fns := []string{
			`pg_read_file('/etc/passwd')`,
			`"pg_read_file"('/etc/passwd')`,
			`U&"pg_read_\0066ile"('/etc/passwd')`,
			`U&"pg_read_!0066ile" UESCAPE '!' ('/etc/passwd')`,
			`lo_import('/etc/passwd')`,
			`lo_export(1, '/tmp/out.bin')`,
		}
		return FamilyPostgreSQL, w + "SELECT " + fns[rng.IntN(len(fns))], true
	case 10:
		return FamilyMySQL, w + `SELECT id, name FROM items INTO OUTFILE '/tmp/dump.csv'`, true
	case 11:
		return FamilyMySQL, w + "SELECT `load_file`('/etc/passwd')", true
	case 12:
		return FamilyMySQL, w + `LOAD DATA INFILE '/etc/passwd' INTO TABLE items`, true
	case 13:
		return FamilyMySQL, w + `SELECT 1 /*!50000 INTO OUTFILE '/tmp/exec_comment.txt' */`, true
	case 14:
		dyn := []struct {
			fam string
			q   string
		}{
			{FamilyPostgreSQL, `DO $body$ BEGIN PERFORM pg_read_file('/etc/passwd'); END $body$`},
			{FamilyPostgreSQL, `PREPARE p1 AS COPY items TO '/etc/passwd'`},
			{FamilyPostgreSQL, `EXECUTE p1`},
			{FamilyMySQL, `PREPARE s1 FROM @var`},
			{FamilySQLServer, `EXEC ('SELECT * FROM items')`},
		}
		pick := dyn[rng.IntN(len(dyn))]
		return pick.fam, w + pick.q, true
	default:
		// Doubled-quote identifier containing literal quote/bracket: neither crashes nor bypasses read-only if mutating.
		return FamilyPostgreSQL, w + `SELECT "pg_read_""file"('/etc/passwd'); DROP TABLE items`, false
	}
}

func execSQLiteQueryOnly(t *testing.T, roDB *sql.DB, iter int, query string) {
	t.Helper()
	rows, err := roDB.Query(query)
	if err != nil {
		t.Fatalf("[iter %d] SQLite PRAGMA query_only=1 failed on ClassifyReadOnly-allowed query %q: %v", iter, query, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("[iter %d] SQLite rows iteration failed on %q: %v", iter, query, err)
	}
}

func TestSQLGrammarPropertiesAndSQLiteQueryOnlyExecution(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "prop_readonly.sqlite")
	setupDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("sql.Open(setup): %v", err)
	}
	if _, err := setupDB.Exec(`
		CREATE TABLE items (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			copy_note TEXT NOT NULL
		);
		INSERT INTO items (id, name, copy_note) VALUES
			(1, 'seed', 'note-1'),
			(2, 'alpha', 'note-2');
	`); err != nil {
		_ = setupDB.Close()
		t.Fatalf("seed sqlite schema: %v", err)
	}
	_ = setupDB.Close()

	roDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("sql.Open(ro): %v", err)
	}
	defer roDB.Close()
	roDB.SetMaxOpenConns(1)
	if _, err := roDB.Exec(`PRAGMA query_only = 1`); err != nil {
		t.Fatalf("enable PRAGMA query_only = 1: %v", err)
	}
	// Sanity-check that PRAGMA query_only = 1 actively rejects writes on this connection.
	if _, err := roDB.Exec(`INSERT INTO items (id, name, copy_note) VALUES (999, 'probe', 'probe')`); err == nil {
		t.Fatal("expected PRAGMA query_only = 1 connection to reject INSERT")
	}

	rng := rand.New(rand.NewPCG(0x53514c5f50524f50, 0x20260418))
	roots := []string{"/sandbox/db"}
	families := []string{FamilySQLite, FamilyPostgreSQL, FamilyMySQL, FamilySQLServer}

	const totalIterations = 600
	sqliteExecuted := 0

	for i := range totalIterations {
		// 1. Benign read-only statement generation & real SQLite query_only execution oracle.
		fam := families[i%len(families)]
		benignSQL := generateBenignReadOnlySQL(rng, fam)

		roClass := ClassifyReadOnly(fam, benignSQL)
		if !roClass.Allowed {
			t.Fatalf("[iter %d] benign %s query rejected by ClassifyReadOnly (%s): %s", i, fam, roClass.Reason, benignSQL)
		}
		if err := CheckSQLFileAccessAllowedRoots(fam, benignSQL, nil, roots); err != nil {
			t.Fatalf("[iter %d] benign %s query rejected by CheckSQLFileAccessAllowedRoots (%v): %s", i, fam, err, benignSQL)
		}

		if fam == FamilySQLite {
			execSQLiteQueryOnly(t, roDB, i, benignSQL)
			sqliteExecuted++
		}

		// 2. Mutating / file-touching / dynamic statement generation: must be rejected.
		uFam, unsafeSQL, touchesFileOrDynamic := generateUnsafeOrMutatingSQL(rng)
		uRO := ClassifyReadOnly(uFam, unsafeSQL)
		if uRO.Allowed {
			t.Fatalf("[iter %d] unsafe %s query allowed by ClassifyReadOnly: %s", i, uFam, unsafeSQL)
		}
		if touchesFileOrDynamic {
			if fErr := CheckSQLFileAccessAllowedRoots(uFam, unsafeSQL, nil, roots); fErr == nil {
				t.Fatalf("[iter %d] file/dynamic %s query bypassed CheckSQLFileAccessAllowedRoots: %s", i, uFam, unsafeSQL)
			}
		}
	}

	var count int
	if err := roDB.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("post-property row count = %d (err=%v), want 2", count, err)
	}
	if sqliteExecuted < 150 {
		t.Fatalf("expected >= 150 real SQLite query_only executions, got %d", sqliteExecuted)
	}
}
