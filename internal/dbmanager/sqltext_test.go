package dbmanager

import (
	"errors"
	"strings"
	"testing"
)

func TestSplitStatementsSQLiteCreateTrigger(t *testing.T) {
	t.Run("trigger_with_multiple_body_statements_and_following_sql", func(t *testing.T) {
		script := `
CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT);
CREATE TABLE log (msg TEXT);
CREATE TRIGGER trg_t AFTER INSERT ON t
BEGIN
  INSERT INTO log VALUES (new.v);
  UPDATE log SET msg = msg || '!';
END;
INSERT INTO t(v) VALUES ('a');
SELECT * FROM log;
`
		stmts, err := SplitStatements(FamilySQLite, script)
		if err != nil {
			t.Fatalf("SplitStatements: %v", err)
		}
		if len(stmts) != 5 {
			t.Fatalf("len(stmts) = %d, want 5: %+v", len(stmts), stmts)
		}
		if !strings.HasPrefix(stmts[2].Text, "CREATE TRIGGER trg_t") || !strings.HasSuffix(stmts[2].Text, "END") {
			t.Fatalf("trigger statement = %q", stmts[2].Text)
		}
		if stmts[3].Text != "INSERT INTO t(v) VALUES ('a')" {
			t.Fatalf("stmt[3] = %q", stmts[3].Text)
		}
		if stmts[4].Text != "SELECT * FROM log" {
			t.Fatalf("stmt[4] = %q", stmts[4].Text)
		}

		// Cursor placed right before "END;" must resolve to the entire CREATE TRIGGER statement.
		endPos := strings.Index(script, "END;")
		if endPos < 0 {
			t.Fatal("missing END; in script")
		}
		atEnd, err := StatementAtOffset(FamilySQLite, script, endPos)
		if err != nil {
			t.Fatalf("StatementAtOffset: %v", err)
		}
		if !strings.HasPrefix(atEnd.Text, "CREATE TRIGGER trg_t") {
			t.Fatalf("StatementAtOffset before END; = %q, want full trigger", atEnd.Text)
		}
	})

	t.Run("temp_and_temporary_trigger_with_nested_case_and_literals", func(t *testing.T) {
		script := `
CREATE TEMP TRIGGER trg_case AFTER UPDATE ON items
BEGIN
  -- comment with END; and ; inside
  /* block comment END; BEGIN */
  UPDATE audit SET
    note = CASE WHEN new.score > 0 THEN 'END;' ELSE 'BEGIN;' END,
    tag = new.end
  WHERE id = new.id;
END;
CREATE TEMPORARY TRIGGER IF NOT EXISTS trg_tmp BEFORE DELETE ON items
BEGIN
  INSERT INTO audit(note) VALUES (CASE WHEN old.id = 1 THEN 'one' ELSE 'other' END);
END;
SELECT 1;
`
		stmts, err := SplitStatements(FamilySQLite, script)
		if err != nil {
			t.Fatalf("SplitStatements: %v", err)
		}
		if len(stmts) != 3 {
			t.Fatalf("len(stmts) = %d, want 3: %+v", len(stmts), stmts)
		}
		if !strings.HasPrefix(stmts[0].Text, "CREATE TEMP TRIGGER trg_case") || !strings.HasSuffix(stmts[0].Text, "END") {
			t.Fatalf("stmt[0] = %q", stmts[0].Text)
		}
		if !strings.HasPrefix(stmts[1].Text, "CREATE TEMPORARY TRIGGER") || !strings.HasSuffix(stmts[1].Text, "END") {
			t.Fatalf("stmt[1] = %q", stmts[1].Text)
		}
		if stmts[2].Text != "SELECT 1" {
			t.Fatalf("stmt[2] = %q", stmts[2].Text)
		}
	})

	t.Run("generic_family_also_preserves_sqlite_trigger_and_normal_begin_tx_still_splits", func(t *testing.T) {
		triggerSQL := `CREATE TRIGGER trg_g AFTER INSERT ON t BEGIN INSERT INTO l VALUES (1); END; SELECT 2;`
		stmts, err := SplitStatements("", triggerSQL)
		if err != nil || len(stmts) != 2 {
			t.Fatalf("generic SplitStatements(trigger) = %+v err=%v, want 2", stmts, err)
		}
		txSQL := `BEGIN TRANSACTION; INSERT INTO t VALUES (1); COMMIT;`
		txStmts, err := SplitStatements(FamilySQLite, txSQL)
		if err != nil || len(txStmts) != 3 {
			t.Fatalf("SplitStatements(tx) = %+v err=%v, want 3", txStmts, err)
		}
	})
}

func TestCheckSQLFileAccessAllowedRoots(t *testing.T) {
	roots := []string{"/sandbox/db"}

	denied := []struct {
		name   string
		family string
		sql    string
	}{
		{"sqlite_attach_outside", FamilySQLite, `ATTACH DATABASE '/etc/secret.db' AS ext`},
		{"sqlite_attach_short_outside", FamilySQLite, `ATTACH '/etc/secret.db' AS ext`},
		{"sqlite_attach_dynamic_expr", FamilySQLite, `ATTACH DATABASE char(47) || 'etc/secret.db' AS ext`},
		{"sqlite_attach_empty_temp", FamilySQLite, `ATTACH DATABASE '' AS tmp`},
		{"sqlite_attach_file_uri_outside", FamilySQLite, `ATTACH DATABASE 'file:/etc/secret.db?mode=ro' AS ext`},
		{"sqlite_vacuum_into_outside", FamilySQLite, `VACUUM INTO '/tmp/dump.sqlite'`},
		{"sqlite_vacuum_schema_into_dynamic", FamilySQLite, `VACUUM main INTO ?`},
		{"sqlite_load_extension_outside", FamilySQLite, `SELECT load_extension('/tmp/evil.so')`},
		{"sqlite_load_extension_dynamic", FamilySQLite, `SELECT load_extension(lower('/sandbox/db/ext.so'))`},
		{"mysql_into_outfile_outside", FamilyMySQL, `SELECT * FROM users INTO OUTFILE '/tmp/out.csv'`},
		{"mysql_into_dumpfile_outside", FamilyMySQL, `SELECT 1 INTO DUMPFILE '/tmp/out.bin'`},
		{"mysql_exec_comment_outfile", FamilyMySQL, `SELECT 1 /*!50000 INTO OUTFILE '/tmp/out.txt' */`},
		{"mysql_load_data_outside", FamilyMySQL, `LOAD DATA LOCAL INFILE '/etc/passwd' INTO TABLE users`},
		{"mysql_load_file_outside", FamilyMySQL, `SELECT load_file('/etc/passwd')`},
		{"pg_copy_to_outside", FamilyPostgreSQL, `COPY users TO '/tmp/users.csv'`},
		{"pg_copy_from_outside", FamilyPostgreSQL, `COPY users FROM '/etc/passwd'`},
		{"pg_copy_program", FamilyPostgreSQL, `COPY users TO PROGRAM 'cat > /tmp/pwn'`},
		{"pg_read_file_outside", FamilyPostgreSQL, `SELECT pg_read_file('/etc/passwd')`},
		{"pg_lo_import_outside", FamilyPostgreSQL, `SELECT lo_import('/etc/passwd')`},
		{"pg_lo_export_outside", FamilyPostgreSQL, `SELECT lo_export(12345, '/tmp/out.bin')`},
	}

	for _, tc := range denied {
		t.Run("deny_"+tc.name, func(t *testing.T) {
			err := CheckSQLFileAccessAllowedRoots(tc.family, tc.sql, nil, roots)
			if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodePathOutsideAllowedRoots {
				t.Fatalf("CheckSQLFileAccessAllowedRoots(%q) = %v, want %s", tc.sql, err, CodePathOutsideAllowedRoots)
			}
		})
	}

	allowed := []struct {
		name   string
		family string
		sql    string
	}{
		{"sqlite_attach_inside", FamilySQLite, `ATTACH DATABASE '/sandbox/db/extra.sqlite' AS ext`},
		{"sqlite_attach_memory", FamilySQLite, `ATTACH DATABASE ':memory:' AS mem`},
		{"sqlite_vacuum_into_inside", FamilySQLite, `VACUUM INTO '/sandbox/db/backup.sqlite'`},
		{"mysql_into_outfile_inside", FamilyMySQL, `SELECT * FROM users INTO OUTFILE '/sandbox/db/out.csv' FIELDS TERMINATED BY ','`},
		{"mysql_load_data_inside", FamilyMySQL, `LOAD DATA INFILE '/sandbox/db/in.csv' INTO TABLE users`},
		{"pg_copy_stdout", FamilyPostgreSQL, `COPY users TO STDOUT WITH (FORMAT csv)`},
		{"pg_copy_stdin", FamilyPostgreSQL, `COPY users FROM STDIN`},
		{"pg_copy_inside", FamilyPostgreSQL, `COPY users TO '/sandbox/db/users.csv' WITH (FORMAT csv)`},
		{"regular_select_with_attach_string", FamilySQLite, `SELECT 'ATTACH DATABASE ''/etc/passwd'' AS x'`},
	}

	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if err := CheckSQLFileAccessAllowedRoots(tc.family, tc.sql, nil, roots); err != nil {
				t.Fatalf("CheckSQLFileAccessAllowedRoots(%q) = %v, want nil", tc.sql, err)
			}
		})
	}
}
