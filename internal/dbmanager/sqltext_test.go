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

func TestSQLLexemeScannerSharedBehavior(t *testing.T) {
	type wantTok struct {
		kind  sqlTokenKind
		text  string
		upper string
	}

	cases := []struct {
		name           string
		family         string
		sql            string
		wantStmts      []string
		wantTokens     []wantTok
		skipTokenCheck bool
	}{
		{
			name:           "dash_line_comment_preserves_newline_for_oracle_slash",
			family:         FamilyOracle,
			sql:            "BEGIN NULL; END; -- trailing comment;\n/\nSELECT 1 FROM DUAL;",
			wantStmts:      []string{"BEGIN NULL; END; -- trailing comment;", "SELECT 1 FROM DUAL"},
			skipTokenCheck: true,
		},
		{
			name:           "dash_line_comment_preserves_newline_for_sqlserver_go",
			family:         FamilySQLServer,
			sql:            "SELECT 1 -- comment before GO\nGO\nSELECT 2",
			wantStmts:      []string{"SELECT 1 -- comment before GO", "SELECT 2"},
			skipTokenCheck: true,
		},
		{
			name:           "mysql_hash_comment_preserves_newline_for_delimiter",
			family:         FamilyMySQL,
			sql:            "# comment with ; ignored\nDELIMITER //\nSELECT 1;//\nDELIMITER ;\nSELECT 2;",
			wantStmts:      []string{"SELECT 1;", "SELECT 2"},
			skipTokenCheck: true,
		},
		{
			name:      "mysql_hash_comment_tokenized_as_skipped",
			family:    FamilyMySQL,
			sql:       "SELECT 1 # trailing hash comment\n+ 2",
			wantStmts: []string{"SELECT 1 # trailing hash comment\n+ 2"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "1"},
				{kind: tokPunct, text: "+"},
				{kind: tokPunct, text: "2"},
			},
		},
		{
			name:      "non_mysql_hash_is_punctuation",
			family:    FamilyPostgreSQL,
			sql:       "SELECT a # b;",
			wantStmts: []string{"SELECT a # b"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokWord, text: "a", upper: "A"},
				{kind: tokPunct, text: "#"},
				{kind: tokWord, text: "b", upper: "B"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "nested_postgres_block_comment_with_semicolons",
			family:    FamilyPostgreSQL,
			sql:       "/* outer /* inner ; */ still comment */ SELECT 1; SELECT 2;",
			wantStmts: []string{"/* outer /* inner ; */ still comment */ SELECT 1", "SELECT 2"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "1"},
				{kind: tokPunct, text: ";"},
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "2"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:           "multiline_block_comment_does_not_reset_at_line_start",
			family:         FamilySQLServer,
			sql:            "SELECT 1 /* line1\nGO\n*/ GO\nSELECT 2",
			wantStmts:      []string{"SELECT 1 /* line1\nGO\n*/ GO\nSELECT 2"},
			skipTokenCheck: true,
		},
		{
			name:      "mysql_executable_comments_emit_token_and_skip_in_split",
			family:    FamilyMySQL,
			sql:       "SELECT 1 /*!50000 + 2; */ /*M!100000 + 3 */ /*m! + 4 */ /* regular */; SELECT 5;",
			wantStmts: []string{"SELECT 1 /*!50000 + 2; */ /*M!100000 + 3 */ /*m! + 4 */ /* regular */", "SELECT 5"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "1"},
				{kind: tokExecutableComment, text: "/*!50000 + 2; */"},
				{kind: tokExecutableComment, text: "/*M!100000 + 3 */"},
				{kind: tokExecutableComment, text: "/*m! + 4 */"},
				{kind: tokPunct, text: ";"},
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "5"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "non_mysql_bang_comment_is_regular_block_comment",
			family:    FamilyPostgreSQL,
			sql:       "SELECT /*!50000 1 */ 2;",
			wantStmts: []string{"SELECT /*!50000 1 */ 2"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokPunct, text: "2"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "single_quoted_strings_with_doubled_and_mysql_backslash_escapes",
			family:    FamilyMySQL,
			sql:       `SELECT 'it''s;ok', 'a\'b;c';`,
			wantStmts: []string{`SELECT 'it''s;ok', 'a\'b;c'`},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokString, text: `'it''s;ok'`},
				{kind: tokPunct, text: ","},
				{kind: tokString, text: `'a\'b;c'`},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "double_quoted_and_backtick_identifiers_with_escapes",
			family:    FamilySQLite,
			sql:       "SELECT \"col\"\"1;x\", `col``2;y` FROM tbl;",
			wantStmts: []string{"SELECT \"col\"\"1;x\", `col``2;y` FROM tbl"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokIdent, text: `"col""1;x"`, upper: `"COL""1;X"`},
				{kind: tokPunct, text: ","},
				{kind: tokIdent, text: "`col``2;y`", upper: "`COL``2;Y`"},
				{kind: tokWord, text: "FROM", upper: "FROM"},
				{kind: tokWord, text: "tbl", upper: "TBL"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "sqlserver_bracket_identifiers_with_escapes",
			family:    FamilySQLServer,
			sql:       "SELECT [a]]b;c] FROM [dbo].[my table];",
			wantStmts: []string{"SELECT [a]]b;c] FROM [dbo].[my table]"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokIdent, text: "[a]]b;c]", upper: "[A]]B;C]"},
				{kind: tokWord, text: "FROM", upper: "FROM"},
				{kind: tokIdent, text: "[dbo]", upper: "[DBO]"},
				{kind: tokPunct, text: "."},
				{kind: tokIdent, text: "[my table]", upper: "[MY TABLE]"},
				{kind: tokPunct, text: ";"},
			},
		},
		{
			name:      "postgres_dollar_quoted_strings_and_non_tag_dollar_params",
			family:    FamilyPostgreSQL,
			sql:       "SELECT $tag$semi;colon$tag$, $$raw;str$$, $1;",
			wantStmts: []string{"SELECT $tag$semi;colon$tag$, $$raw;str$$, $1"},
			wantTokens: []wantTok{
				{kind: tokWord, text: "SELECT", upper: "SELECT"},
				{kind: tokString, text: "$tag$semi;colon$tag$"},
				{kind: tokPunct, text: ","},
				{kind: tokString, text: "$$raw;str$$"},
				{kind: tokPunct, text: ","},
				{kind: tokPunct, text: "$"},
				{kind: tokPunct, text: "1"},
				{kind: tokPunct, text: ";"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stmts, err := SplitStatements(tc.family, tc.sql)
			if err != nil {
				t.Fatalf("SplitStatements(%s, %q): %v", tc.family, tc.sql, err)
			}
			if len(stmts) != len(tc.wantStmts) {
				t.Fatalf("SplitStatements len = %d, want %d: %+v", len(stmts), len(tc.wantStmts), stmts)
			}
			for i, want := range tc.wantStmts {
				if stmts[i].Text != want {
					t.Errorf("stmt[%d] = %q, want %q", i, stmts[i].Text, want)
				}
			}

			if tc.skipTokenCheck {
				return
			}
			tokens, err := tokenizeSQL(tc.family, tc.sql)
			if err != nil {
				t.Fatalf("tokenizeSQL(%s, %q): %v", tc.family, tc.sql, err)
			}
			if len(tokens) != len(tc.wantTokens) {
				t.Fatalf("tokenizeSQL len = %d, want %d: %+v", len(tokens), len(tc.wantTokens), tokens)
			}
			for i, want := range tc.wantTokens {
				got := tokens[i]
				if got.kind != want.kind || got.text != want.text || got.upper != want.upper {
					t.Errorf("token[%d] = {kind:%v text:%q upper:%q}, want {kind:%v text:%q upper:%q}",
						i, got.kind, got.text, got.upper, want.kind, want.text, want.upper)
				}
			}
		})
	}
}

func TestSQLLexemeScannerUnterminatedErrors(t *testing.T) {
	cases := []struct {
		name    string
		family  string
		sql     string
		wantMsg string
	}{
		{
			name:    "block_comment",
			family:  FamilySQLite,
			sql:     "SELECT /* unterminated",
			wantMsg: "unterminated block comment",
		},
		{
			name:    "nested_postgres_block_comment",
			family:  FamilyPostgreSQL,
			sql:     "SELECT /* outer /* inner */",
			wantMsg: "unterminated block comment",
		},
		{
			name:    "single_quoted_string",
			family:  FamilyMySQL,
			sql:     `SELECT 'escaped\'`,
			wantMsg: "unterminated single-quoted string",
		},
		{
			name:    "double_quoted_identifier",
			family:  FamilyPostgreSQL,
			sql:     `SELECT "unterminated`,
			wantMsg: `unterminated " quoted identifier`,
		},
		{
			name:    "backtick_quoted_identifier",
			family:  FamilyMySQL,
			sql:     "SELECT `unterminated",
			wantMsg: "unterminated ` quoted identifier",
		},
		{
			name:    "sqlserver_bracket_identifier",
			family:  FamilySQLServer,
			sql:     "SELECT [unterminated",
			wantMsg: "unterminated bracket identifier",
		},
		{
			name:    "postgres_dollar_quoted_string_tagged",
			family:  FamilyPostgreSQL,
			sql:     "SELECT $tag$unterminated",
			wantMsg: "unterminated dollar-quoted string $tag$",
		},
		{
			name:    "postgres_dollar_quoted_string_empty_tag",
			family:  FamilyPostgreSQL,
			sql:     "SELECT $$unterminated",
			wantMsg: "unterminated dollar-quoted string $$",
		},
	}

	assertSyntaxError := func(t *testing.T, fnName string, err error, wantMsg string) {
		t.Helper()
		dbErr, ok := errors.AsType[*Error](err)
		if !ok {
			t.Fatalf("%s error = %v, want *Error with code %s", fnName, err, CodeSQLSyntaxError)
		}
		if dbErr.Code != CodeSQLSyntaxError {
			t.Errorf("%s error code = %s, want %s", fnName, dbErr.Code, CodeSQLSyntaxError)
		}
		if dbErr.Message != wantMsg {
			t.Errorf("%s error message = %q, want %q", fnName, dbErr.Message, wantMsg)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, splitErr := SplitStatements(tc.family, tc.sql)
			assertSyntaxError(t, "SplitStatements", splitErr, tc.wantMsg)

			_, tokErr := tokenizeSQL(tc.family, tc.sql)
			assertSyntaxError(t, "tokenizeSQL", tokErr, tc.wantMsg)
		})
	}
}
