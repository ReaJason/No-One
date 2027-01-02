package dbmanager

import "testing"

func FuzzSQLClassifyAndAllowedRoots(f *testing.F) {
	seeds := []struct {
		family string
		sql    string
	}{
		{FamilySQLite, `SELECT id, name FROM users WHERE id = 1`},
		{FamilySQLite, `SELECT [load_extension]('/tmp/evil.so')`},
		{FamilySQLite, `ATTACH DATABASE '/etc/secret.db' AS ext`},
		{FamilySQLite, `ATTACH DATABASE 'C:../secret.db' AS ext`},
		{FamilySQLite, `VACUUM INTO '/tmp/dump.db'`},
		{FamilySQLite, `CREATE TRIGGER tr AFTER INSERT ON t BEGIN INSERT INTO l VALUES (1); END; SELECT 1;`},
		{FamilySQLite, `SELECT * FROM (WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d)`},
		{FamilyPostgreSQL, `/* outer /* inner ; */ comment */ SELECT $tag$a;b$tag$`},
		{FamilyPostgreSQL, `(COPY users TO '/etc/passwd')`},
		{FamilyPostgreSQL, `EXPLAIN (ANALYZE) COPY users FROM '/etc/passwd'`},
		{FamilyPostgreSQL, `WITH c AS (COPY users TO '/tmp/x') SELECT 1`},
		{FamilyPostgreSQL, `SELECT U&"pg_read_\0066ile"('/etc/passwd')`},
		{FamilyPostgreSQL, `SELECT U&"pg_read_!0066ile" UESCAPE '!' ('/etc/passwd')`},
		{FamilyPostgreSQL, `SELECT "pg_read_""file"('/etc/passwd')`},
		{FamilyPostgreSQL, `SELECT pg_read_file(E'/sandbox/\x2e\x2e/etc/passwd')`},
		{FamilyPostgreSQL, `DO $$ BEGIN PERFORM pg_read_file('/etc/passwd'); END $$`},
		{FamilyPostgreSQL, `PREPARE p AS COPY users TO '/etc/passwd'`},
		{FamilyPostgreSQL, `EXECUTE p`},
		{FamilyMySQL, "SELECT 1 /*!50000 INTO OUTFILE '/tmp/x' */"},
		{FamilyMySQL, "DELIMITER //\nSELECT 1//\nDELIMITER ;\nSELECT `load_file`('/etc/passwd');"},
		{FamilyMySQL, `LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE users`},
		{FamilySQLServer, "SELECT [load_]]extension]('/tmp/a')\nGO\nEXEC ('SELECT 1')"},
		{FamilyOracle, "BEGIN NULL; END;\n/\nEXECUTE IMMEDIATE 'SELECT 1'"},
	}
	for _, s := range seeds {
		f.Add(s.family, s.sql)
	}

	roots := []string{"/sandbox/db", `C:\sandbox\db`}

	f.Fuzz(func(t *testing.T, family, rawSQL string) {
		stmts, splitErr := SplitStatements(family, rawSQL)
		if rawSQL != "" {
			_, _ = StatementAtOffset(family, rawSQL, len(rawSQL)/2)
		}
		ro := ClassifyReadOnly(family, rawSQL)
		if ro.Allowed {
			if splitErr != nil || len(stmts) != 1 {
				t.Fatalf("ClassifyReadOnly(%q, %q) allowed invalid/multi statement (len=%d err=%v)",
					family, rawSQL, len(stmts), splitErr)
			}
		}
		_ = CheckSQLFileAccessAllowedRoots(family, rawSQL, nil, roots)
	})
}
