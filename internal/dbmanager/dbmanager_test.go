package dbmanager

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func TestBuildConnectionSpecsAllEnginesAndRuntimes(t *testing.T) {
	// Java: MySQL, PG, Oracle Service/SID + SYSDBA, DM (no /database), openGauss, GaussDB, SQLite read_only, Kingbase, SQL Server.
	t.Run("java_mysql_properties_no_url_password", func(t *testing.T) {
		spec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name:     "my1",
			Engine:   EngineMySQL,
			Host:     "10.0.0.1",
			Database: "app",
			Username: "root",
			Password: "super-secret-password",
			SSLMode:  "require",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec: %v", err)
		}
		if spec.URL != "jdbc:mysql://10.0.0.1:3306/app" {
			t.Fatalf("url = %q", spec.URL)
		}
		if strings.Contains(spec.URL, "super-secret-password") {
			t.Fatalf("password must not be embedded in JDBC URL: %s", spec.URL)
		}
		if spec.Props["password"] != "super-secret-password" || spec.Props["sslMode"] != "REQUIRED" {
			t.Fatalf("props = %+v", spec.Props)
		}
	})

	t.Run("java_oracle_service_sid_sysdba", func(t *testing.T) {
		svcSpec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name:     "ora1",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCLPDB1",
			Schema:   "APP_USER",
			Username: "sys",
			Password: "pw",
			Java: &JavaConnectionOptions{
				OracleLoginMode:   "sysdba",
				OracleAddressMode: "service",
			},
		})
		if err != nil {
			t.Fatalf("oracle service: %v", err)
		}
		if svcSpec.URL != "jdbc:oracle:thin:@//10.0.0.2:1521/ORCLPDB1" {
			t.Fatalf("url = %q", svcSpec.URL)
		}
		if svcSpec.Props["internal_logon"] != "sysdba" {
			t.Fatalf("internal_logon = %q", svcSpec.Props["internal_logon"])
		}
		if len(svcSpec.After) == 0 || !strings.Contains(svcSpec.After[0], `ALTER SESSION SET CURRENT_SCHEMA = "APP_USER"`) {
			t.Fatalf("after = %v", svcSpec.After)
		}

		sidSpec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name:     "ora2",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCL",
			Java:     &JavaConnectionOptions{OracleAddressMode: "sid"},
		})
		if err != nil {
			t.Fatalf("oracle sid: %v", err)
		}
		if sidSpec.URL != "jdbc:oracle:thin:@10.0.0.2:1521:ORCL" {
			t.Fatalf("sid url = %q", sidSpec.URL)
		}
	})

	t.Run("java_dm_no_database_path_segment", func(t *testing.T) {
		spec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name:     "dm1",
			Engine:   EngineDM,
			Host:     "10.0.0.3",
			Database: "SYSDBA",
		})
		if err != nil {
			t.Fatalf("dm: %v", err)
		}
		if spec.URL != "jdbc:dm://10.0.0.3:5236" {
			t.Fatalf("dm url = %q, must not append /database", spec.URL)
		}
		if spec.Props["schema"] != "SYSDBA" {
			t.Fatalf("dm schema prop = %q", spec.Props["schema"])
		}
	})

	t.Run("java_opengauss_and_kingbase_and_sqlite_readonly", func(t *testing.T) {
		ogSpec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name: "og1", Engine: EngineOpenGauss, Host: "10.0.0.4", Database: "postgres",
		})
		if err != nil || !strings.HasPrefix(ogSpec.URL, "jdbc:opengauss://10.0.0.4:5432/postgres") {
			t.Fatalf("opengauss = %+v err=%v", ogSpec, err)
		}
		kbSpec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name: "kb1", Engine: EngineKingbase, Host: "10.0.0.5", Database: "test",
		})
		if err != nil || !strings.HasPrefix(kbSpec.URL, "jdbc:kingbase8://10.0.0.5:54321/test") {
			t.Fatalf("kingbase = %+v err=%v", kbSpec, err)
		}
		sqSpec, err := BuildConnectionSpec("java", ConnectionConfig{
			Name: "sq1", Engine: EngineSQLite, Path: "/var/data/app.db", ReadOnly: true,
		})
		if err != nil || sqSpec.URL != "jdbc:sqlite:/var/data/app.db" || sqSpec.Props["open_mode"] != "1" {
			t.Fatalf("sqlite = %+v err=%v", sqSpec, err)
		}
	})

	// Test all 5 runtimes for every non-generic engine.
	for _, rt := range []string{"java", "dotnet", "php", "nodejs", "asp"} {
		for _, eng := range AllEngines() {
			cfg := ConnectionConfig{
				Name:     "conn-" + rt + "-" + eng.ID,
				Engine:   eng.ID,
				Host:     "127.0.0.1",
				Database: "testdb",
				Username: "u",
				Password: "p",
			}
			if eng.ID == EngineSQLite {
				cfg.Path = "/tmp/test.sqlite"
			}
			spec, err := BuildConnectionSpec(rt, cfg)
			if err != nil {
				t.Errorf("BuildConnectionSpec(%s, %s) error: %v", rt, eng.ID, err)
				continue
			}
			if spec.Engine != eng.ID || spec.Family != eng.Family {
				t.Errorf("BuildConnectionSpec(%s, %s) = %+v", rt, eng.ID, spec)
			}
		}
	}
}

func TestSQLTextSplitAndReadOnlyClassifier(t *testing.T) {
	// MySQL DELIMITER + # comments + backslash escape
	mysqlScript := `
# lead comment
SELECT 'a\'b;c';
DELIMITER $$
CREATE PROCEDURE p()
BEGIN
  SELECT 1;
  SELECT 2;
END$$
DELIMITER ;
SELECT 3;
`
	stmts, err := SplitStatements(FamilyMySQL, mysqlScript)
	if err != nil {
		t.Fatalf("SplitStatements(mysql): %v", err)
	}
	if len(stmts) != 3 {
		t.Fatalf("mysql stmts = %d (%+v), want 3", len(stmts), stmts)
	}

	// PostgreSQL dollar quoting & nested block comments
	pgScript := `/* outer /* inner ; */ */ SELECT $tag$hello;world$tag$; SELECT 2;`
	pgStmts, err := SplitStatements(FamilyPostgreSQL, pgScript)
	if err != nil || len(pgStmts) != 2 {
		t.Fatalf("pg stmts = %+v err=%v, want 2", pgStmts, err)
	}

	// Oracle standalone "/"
	oraScript := "BEGIN NULL; END;\n/\nSELECT 1 FROM DUAL;"
	oraStmts, err := SplitStatements(FamilyOracle, oraScript)
	if err != nil || len(oraStmts) != 2 {
		t.Fatalf("oracle stmts = %+v err=%v, want 2", oraStmts, err)
	}

	// SQL Server standalone "GO"
	mssqlScript := "SELECT 1\nGO\nSELECT 2\nGO"
	mssqlStmts, err := SplitStatements(FamilySQLServer, mssqlScript)
	if err != nil || len(mssqlStmts) != 2 {
		t.Fatalf("sqlserver stmts = %+v err=%v, want 2", mssqlStmts, err)
	}

	// Cursor offset selection
	st, err := StatementAtOffset(FamilyPostgreSQL, "SELECT 1; SELECT 2;", 13)
	if err != nil || st.Text != "SELECT 2" {
		t.Fatalf("StatementAtOffset = %+v err=%v", st, err)
	}

	// Unterminated literal / block comment
	if _, err := SplitStatements(FamilyPostgreSQL, "SELECT 'unterminated"); err == nil {
		t.Fatal("expected sql_syntax_error for unterminated string")
	}
	if _, err := SplitStatements(FamilyPostgreSQL, "/* outer /* inner */ SELECT 1"); err == nil {
		t.Fatal("expected sql_syntax_error for unterminated nested comment")
	}

	// Read-only classification
	allowedCases := []struct {
		family string
		sql    string
	}{
		{FamilyPostgreSQL, "SELECT id, name FROM users WHERE id = 1"},
		{FamilyPostgreSQL, "WITH active AS (SELECT id FROM users) SELECT * FROM active"},
		{FamilyPostgreSQL, "EXPLAIN SELECT * FROM users"},
		{FamilyPostgreSQL, "TABLE users"},
		{FamilyMySQL, "SHOW TABLES"},
		{FamilyMySQL, "DESCRIBE users"},
		{FamilySQLite, "PRAGMA table_xinfo('users')"},
		{FamilySQLite, "PRAGMA database_list"},
	}
	for _, tc := range allowedCases {
		res := ClassifyReadOnly(tc.family, tc.sql)
		if !res.Allowed {
			t.Errorf("ClassifyReadOnly(%s, %q) = denied (%s), want allowed", tc.family, tc.sql, res.Reason)
		}
	}

	deniedCases := []struct {
		family string
		sql    string
	}{
		{FamilyPostgreSQL, "INSERT INTO users VALUES (1)"},
		{FamilyPostgreSQL, "UPDATE users SET name = 'x'"},
		{FamilyPostgreSQL, "DELETE FROM users"},
		{FamilyPostgreSQL, "DROP TABLE users"},
		{FamilyPostgreSQL, "SELECT * FROM users FOR UPDATE"},
		{FamilyPostgreSQL, "SELECT * FROM users FOR SHARE"},
		{FamilyMySQL, "SELECT * FROM users LOCK IN SHARE MODE"},
		{FamilyMySQL, "SELECT * FROM users INTO OUTFILE '/tmp/x'"},
		{FamilyMySQL, "SELECT * FROM users INTO DUMPFILE '/tmp/x'"},
		{FamilyPostgreSQL, "SELECT * INTO backup_users FROM users"},
		{FamilyPostgreSQL, "WITH d AS (DELETE FROM users RETURNING *) SELECT * FROM d"},
		{FamilyPostgreSQL, "EXPLAIN ANALYZE SELECT * FROM users"},
		{FamilySQLite, "PRAGMA journal_mode = WAL"},
		{FamilySQLite, "PRAGMA writable_schema"},
		{FamilyPostgreSQL, "SELECT nextval('users_id_seq')"},
		{FamilyPostgreSQL, "SELECT pg_terminate_backend(1234)"},
		{FamilyPostgreSQL, "SELECT pg_read_binary_file('/etc/passwd')"},
		{FamilyPostgreSQL, "SELECT lo_import('/etc/passwd')"},
		{FamilyPostgreSQL, "SELECT dblink('host=1.2.3.4', 'select 1')"},
		{FamilyMySQL, "SELECT get_lock('a', 10)"},
		{FamilyMySQL, "SELECT sleep(5)"},
		{FamilySQLite, "SELECT load_extension('/tmp/evil.so')"},
		{FamilyPostgreSQL, "CALL do_work()"},
		{FamilyPostgreSQL, "SELECT 1; SELECT 2"},
	}
	for _, tc := range deniedCases {
		res := ClassifyReadOnly(tc.family, tc.sql)
		if res.Allowed {
			t.Errorf("ClassifyReadOnly(%s, %q) = allowed, want denied", tc.family, tc.sql)
		}
	}

	// HasFunctionCalls detection
	if !ClassifyReadOnly(FamilyPostgreSQL, "SELECT lower(name) FROM users").HasFunctionCalls {
		t.Error("expected HasFunctionCalls=true for lower(name)")
	}
	if ClassifyReadOnly(FamilyPostgreSQL, "SELECT id, name FROM users WHERE id IN (1, 2)").HasFunctionCalls {
		t.Error("expected HasFunctionCalls=false for pure projection with IN (...)")
	}
}

func TestProtocolGzipCarrierBudgetAndErrors(t *testing.T) {
	// Gzip roundtrip + null vs "NULL" vs $bin preservation
	rawJSON := `{"kind":"rows","columns":[{"name":"id","label":"id","kind":"int"},{"name":"note","label":"note","kind":"text"},{"name":"bin","label":"bin","kind":"binary"}],"rows":[["9007199254740993","NULL",null],["9007199254740994",null,{"$bin":"AQID","size":3,"truncated":false}]],"row_count":2}`
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write([]byte(rawJSON))
	_ = gzw.Close()

	dec, err := DecodePluginResponse(map[string]any{
		"ok":   "1",
		"mode": "stateful",
		"sid":  "s1",
		"rj":   gzBuf.Bytes(),
		"z":    "g",
		"sz":   len(rawJSON),
	})
	if err != nil {
		t.Fatalf("DecodePluginResponse(gzip): %v", err)
	}
	if dec.Result.Rows[0][0] != "9007199254740993" || dec.Result.Rows[0][1] != "NULL" || dec.Result.Rows[0][2] != nil {
		t.Fatalf("row 0 mismatch: %#v", dec.Result.Rows[0])
	}
	if dec.Result.Rows[1][1] != nil {
		t.Fatalf("row 1 null mismatch: %#v", dec.Result.Rows[1])
	}
	binCell, ok := dec.Result.Rows[1][2].(map[string]any)
	if !ok || binCell["$bin"] != "AQID" {
		t.Fatalf("row 1 binary cell mismatch: %#v", dec.Result.Rows[1][2])
	}

	// Oversized sz (> 4 MiB) rejected
	_, szErr := DecodePluginResponse(map[string]any{
		"ok": "1",
		"rj": gzBuf.Bytes(),
		"z":  "g",
		"sz": MaxUncompressedJSONBytes + 1,
	})
	if dbErr, ok := errors.AsType[*Error](szErr); !ok || dbErr.Code != CodeResultTooLarge {
		t.Fatalf("expected result_too_large, got %v", szErr)
	}

	// Non-body TrafficProfile clamps bb <= 1800 and rejects > 4096 encoded payload
	headerProfile := &traffic.TrafficProfile{
		Request: traffic.RequestSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Data"},
			Encoding: traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Ack"},
			Encoding: traffic.EncodingBase64URL,
		},
	}
	smallArgs := BuildPluginArgs(ActionParams{Action: "query", SQL: "SELECT 1", MaxBytes: 524288})
	if err := EnforceCarrierBudget(smallArgs, headerProfile, false); err != nil {
		t.Fatalf("small non-body request failed: %v", err)
	}
	if bb, _ := asInt(smallArgs["bb"]); bb > NonBodyCarrierMaxBytes {
		t.Fatalf("bb = %d, want <= %d", bb, NonBodyCarrierMaxBytes)
	}

	bigArgs := BuildPluginArgs(ActionParams{Action: "query", SQL: "SELECT '" + strings.Repeat("A", 3500) + "'"})
	if dbErr, ok := errors.AsType[*Error](EnforceCarrierBudget(bigArgs, headerProfile, false)); !ok || dbErr.Code != CodePayloadExceedsCarrier {
		t.Fatalf("expected payload_exceeds_carrier_limit, got %v", dbErr)
	}

	// Error classification checks
	for _, tc := range []struct {
		code, msg, state, vendor, want string
	}{
		{"", "ORA-01017: invalid username/password", "", "", CodeAuthFailed},
		{"", "ORA-00942: table or view does not exist", "", "", CodeObjectNotFound},
		{"", "duplicate key value", "23505", "", CodeConstraintViolation},
		{"", "deadlock detected", "40P01", "", CodeTransactionConflict},
		{"", "driver dm.jdbc.driver.DmDriver is not sequoia compliant", "", "", CodeDriverJVMIncompatible},
		{"", "Native Library already loaded in another classloader", "", "", CodeDriverNativeAlreadyLoaded},
		{"", "Provider cannot be found", "IM002", "3706", CodeProviderMissing},
		{"", "canceling statement due to user request", "57014", "", CodeCancelled},
	} {
		got := ClassifyError(tc.code, tc.msg, tc.state, tc.vendor)
		if got.Code != tc.want {
			t.Errorf("ClassifyError(%q,%q,%q,%q) = %q, want %q", tc.code, tc.msg, tc.state, tc.vendor, got.Code, tc.want)
		}
	}
}

func TestManagerLifecycleAffinityConcurrencyMutateAndExports(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	siteID := "site-dbmgr-1"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "DBMgr Test",
		Runtime:       "java",
		PSKHex:        strings.Repeat("22", 32),
		CredentialRef: "key-1",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	defer mgr.Close()

	conn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:   "local-sqlite",
		Engine: EngineSQLite,
		Path:   "/tmp/sample.db",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	var (
		mu             sync.Mutex
		bootID         = "boot-A"
		epID           = [envelope.EndpointIDSize]byte{1, 2, 3, 4}
		blockQueryCh   chan struct{}
		queryEnteredCh chan struct{}
		lastForceUnary bool
		mutCalls       int
	)

	siteCtx := &SiteContext{
		SiteID:    siteID,
		Runtime:   "java",
		VariantID: "java5-universal",
		PluginVer: PluginVer,
		Invoke: func(_ context.Context, args map[string]any, opts InvokeOptions) (*InvokeResponse, error) {
			mu.Lock()
			curBoot := bootID
			curEP := epID
			lastForceUnary = opts.ForceUnary
			bq := blockQueryCh
			qe := queryEnteredCh
			mu.Unlock()

			act := ntlv.ScalarString(args["a"])
			switch act {
			case "open", "test":
				rj, _ := json.Marshal(map[string]any{
					"kind": "ok",
					"server": map[string]any{
						"product": "SQLite",
						"version": "3.45.0",
						"driver":  "org.sqlite.JDBC",
					},
					"capabilities": map[string]any{
						"transactions_interactive": true,
						"transactions_batch":       true,
						"cursors":                  true,
						"cancel":                   true,
						"ddl_extract":              true,
						"binary_cells":             true,
						"read_only_session":        true,
						"structured_mutate":        true,
						"meta_fallback":            true,
					},
				})
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
				}, nil
			case "query":
				if qe != nil {
					close(qe)
				}
				if bq != nil {
					<-bq
				}
				sqlText := ntlv.ScalarString(args["q"])
				if strings.Contains(sqlText, "sqlite_master") && strings.Contains(sqlText, "SELECT sql") {
					rj, _ := json.Marshal(map[string]any{
						"kind":    "rows",
						"columns": []ColumnMeta{{Name: "sql", Label: "sql", Kind: "text"}},
						"rows":    [][]any{{"CREATE TABLE users (id INTEGER PRIMARY KEY, name TEXT)"}},
					})
					return &InvokeResponse{
						EndpointID:     curEP,
						BootInstanceID: curBoot,
						Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{
					"kind": "rows",
					"columns": []ColumnMeta{
						{Name: "id", Label: "id", Kind: "int"},
						{Name: "name", Label: "name", Kind: "text"},
					},
					"rows":      [][]any{{"1", "Alice"}, {"2", nil}},
					"row_count": 2,
					"has_more":  false,
				})
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
				}, nil
			case "tx":
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
				}, nil
			case "exec":
				if stList, ok := args["st"].([]any); ok && len(stList) > 0 {
					for idx, rawStmt := range stList {
						if strings.Contains(ntlv.ScalarString(rawStmt), "'Dup'") {
							return &InvokeResponse{
								EndpointID:     curEP,
								BootInstanceID: curBoot,
								Data: map[string]any{
									"ok":            "0",
									"error_code":    "constraint_violation",
									"error_message": "UNIQUE constraint failed",
									"sql_state":     "23505",
									"failed_index":  idx,
								},
							}, nil
						}
					}
					rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": len(stList)})
					return &InvokeResponse{
						EndpointID:     curEP,
						BootInstanceID: curBoot,
						Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
					}, nil
				}
				mu.Lock()
				mutCalls++
				callNo := mutCalls
				mu.Unlock()
				if callNo == 2 {
					return &InvokeResponse{
						EndpointID:     curEP,
						BootInstanceID: curBoot,
						Data: map[string]any{
							"ok":            "0",
							"error_code":    "constraint_violation",
							"error_message": "UNIQUE constraint failed",
							"sql_state":     "23505",
						},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": 1})
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": "remote-sid-1", "rj": rj},
				}, nil
			case "close":
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "1", "mode": "stateful", "rj": rj},
				}, nil
			default:
				return &InvokeResponse{
					EndpointID:     curEP,
					BootInstanceID: curBoot,
					Data:           map[string]any{"ok": "0", "error_code": "invalid_argument", "error_message": "unknown action " + act},
				}, nil
			}
		},
	}

	// 1. Open stateful session & verify ForceUnary on query
	openRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil || openRes.SessionID == "" || !openRes.Capabilities.Cancel {
		t.Fatalf("OpenSession = %+v err=%v", openRes, err)
	}
	qr, err := mgr.Query(ctx, siteCtx, conn, QueryRequest{SessionID: openRes.SessionID, SQL: "SELECT id, name FROM users"})
	if err != nil || qr.RowCount != 2 {
		t.Fatalf("Query = %+v err=%v", qr, err)
	}
	if !lastForceUnary {
		t.Fatal("expected ForceUnary=true for HTTP query")
	}

	// 2. Concurrent statement on same stateful session returns transaction_state_error
	mu.Lock()
	blockQueryCh = make(chan struct{})
	queryEnteredCh = make(chan struct{})
	mu.Unlock()
	doneCh := make(chan error, 1)
	go func() {
		_, qErr := mgr.Query(ctx, siteCtx, conn, QueryRequest{SessionID: openRes.SessionID, SQL: "SELECT 1", SkipHistory: true})
		doneCh <- qErr
	}()
	<-queryEnteredCh
	_, concErr := mgr.Query(ctx, siteCtx, conn, QueryRequest{SessionID: openRes.SessionID, SQL: "SELECT 2", SkipHistory: true})
	if dbErr, ok := errors.AsType[*Error](concErr); !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("concurrent query err = %v, want transaction_state_error", concErr)
	}
	close(blockQueryCh)
	mu.Lock()
	blockQueryCh = nil
	queryEnteredCh = nil
	mu.Unlock()
	if err := <-doneCh; err != nil {
		t.Fatalf("first query failed: %v", err)
	}

	// 3. Structured mutate: missing key rejected, constraint failure reports failed_index=1
	if _, err := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID:  openRes.SessionID,
		Table:      "users",
		Operations: []MutateOperation{{Op: "update", Values: map[string]any{"name": "Bob"}}},
	}); err == nil {
		t.Fatal("mutate without keys expected invalid_argument")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
		t.Fatalf("mutate without keys err = %v, want invalid_argument", err)
	}
	mutRes, mutErr := mgr.MutateRows(ctx, siteCtx, conn, MutateRequest{
		SessionID: openRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 3, "name": "Carol"}},
			{Op: "update", Keys: map[string]any{"id": 1}, Values: map[string]any{"name": "Dup"}},
		},
	})
	if dbErr, ok := errors.AsType[*Error](mutErr); !ok || dbErr.Code != CodeConstraintViolation || mutRes == nil || mutRes.FailedIndex == nil || *mutRes.FailedIndex != 1 {
		t.Fatalf("mutate failure = %+v err=%v, want constraint_violation failed_index=1", mutRes, mutErr)
	}

	// 4. Worker drift triggers worker_affinity_lost without silent reconnect
	mu.Lock()
	bootID = "boot-B"
	mu.Unlock()
	_, driftErr := mgr.Query(ctx, siteCtx, conn, QueryRequest{SessionID: openRes.SessionID, SQL: "SELECT 1", SkipHistory: true})
	if dbErr, ok := errors.AsType[*Error](driftErr); !ok || dbErr.Code != CodeWorkerAffinityLost {
		t.Fatalf("worker drift err = %v, want worker_affinity_lost", driftErr)
	}

	// 5. Native WebSocket overrides capabilities.cancel = false
	wsSiteCtx := *siteCtx
	wsSiteCtx.NativeWebSocket = true
	wsOpen, err := mgr.OpenSession(ctx, &wsSiteCtx, conn, false)
	if err != nil || wsOpen.Capabilities.Cancel {
		t.Fatalf("ws open = %+v err=%v, want cancel=false", wsOpen, err)
	}

	// 6. Background export (CSV, JSON, JSONL, SQL, DDL)
	for _, format := range []string{"csv", "json", "jsonl", "sql", "ddl"} {
		job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       format,
			TableRef:     &ExportTableRef{Table: "users"},
		})
		if err != nil {
			t.Fatalf("StartExport(%s): %v", format, err)
		}
		deadline := time.Now().Add(5 * time.Second)
		var finalJob *ExportJob
		for time.Now().Before(deadline) {
			j, gErr := mgr.GetExport(ctx, siteID, job.ID)
			if gErr != nil {
				t.Fatalf("GetExport(%s): %v", format, gErr)
			}
			if j.Status == "succeeded" || j.Status == "failed" || j.Status == "cancelled" {
				finalJob = j
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if finalJob == nil || finalJob.Status != "succeeded" {
			t.Fatalf("export %s did not succeed: %+v", format, finalJob)
		}
		raw, err := os.ReadFile(finalJob.ArtifactPath)
		if err != nil || len(raw) == 0 {
			t.Fatalf("export %s artifact unreadable or empty: err=%v", format, err)
		}
		if format == "csv" && !strings.Contains(string(raw), "Alice") {
			t.Fatalf("csv artifact missing Alice: %s", string(raw))
		}
		if format == "ddl" && !strings.Contains(string(raw), "CREATE TABLE users") {
			t.Fatalf("ddl artifact unexpected: %s", string(raw))
		}
		if err := mgr.DeleteExport(ctx, siteID, job.ID); err != nil {
			t.Fatalf("DeleteExport(%s): %v", format, err)
		}
	}
}

func TestOracleLegacyJavaOptionsNormalizationAndValidation(t *testing.T) {
	t.Run("legacy_only_promoted_and_java_cleared_to_nil", func(t *testing.T) {
		cfg := ConnectionConfig{
			Name:     "ora-legacy",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCL",
			Java: &JavaConnectionOptions{
				OracleAddressMode: " SID ",
				OracleLoginMode:   " SYSDBA ",
			},
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("Validate() unexpected error: %v", err)
		}
		norm := cfg.Normalized()
		if norm.Oracle == nil || norm.Oracle.AddressMode != "sid" || norm.Oracle.LoginMode != "sysdba" {
			t.Fatalf("norm.Oracle = %+v, want address_mode=sid login_mode=sysdba", norm.Oracle)
		}
		if norm.Java != nil {
			t.Fatalf("norm.Java = %+v, want nil when no other Java fields are set", norm.Java)
		}
		raw, err := json.Marshal(norm)
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if strings.Contains(string(raw), "oracle_address_mode") || strings.Contains(string(raw), "oracle_login_mode") {
			t.Fatalf("normalized JSON still contains deprecated java oracle keys: %s", string(raw))
		}
	})

	t.Run("legacy_with_other_java_fields_preserves_java_without_oracle_keys", func(t *testing.T) {
		cfg := ConnectionConfig{
			Name:     "ora-java-driver",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCLPDB1",
			Java: &JavaConnectionOptions{
				DriverClass:       " oracle.jdbc.OracleDriver ",
				OracleAddressMode: "service",
				OracleLoginMode:   "sysoper",
			},
		}
		norm := cfg.Normalized()
		if norm.Oracle == nil || norm.Oracle.AddressMode != "service" || norm.Oracle.LoginMode != "sysoper" {
			t.Fatalf("norm.Oracle = %+v, want address_mode=service login_mode=sysoper", norm.Oracle)
		}
		if norm.Java == nil {
			t.Fatal("norm.Java = nil, want preserved DriverClass")
		}
		if norm.Java.DriverClass != "oracle.jdbc.OracleDriver" {
			t.Fatalf("norm.Java.DriverClass = %q, want oracle.jdbc.OracleDriver", norm.Java.DriverClass)
		}
		if norm.Java.OracleAddressMode != "" || norm.Java.OracleLoginMode != "" {
			t.Fatalf("norm.Java legacy oracle fields not cleared: %+v", norm.Java)
		}
	})

	t.Run("canonical_oracle_takes_precedence_and_clears_legacy_java_fields", func(t *testing.T) {
		cfg := ConnectionConfig{
			Name:     "ora-both",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCLPDB1",
			Oracle: &OracleConnectionOptions{
				AddressMode: "service",
				LoginMode:   "normal",
			},
			Java: &JavaConnectionOptions{
				OracleAddressMode: "sid",
				OracleLoginMode:   "sysdba",
			},
		}
		norm := cfg.Normalized()
		if norm.Oracle == nil || norm.Oracle.AddressMode != "service" || norm.Oracle.LoginMode != "normal" {
			t.Fatalf("norm.Oracle = %+v, want canonical service/normal", norm.Oracle)
		}
		if norm.Java != nil {
			t.Fatalf("norm.Java = %+v, want nil", norm.Java)
		}
	})

	t.Run("validate_rejects_invalid_oracle_and_legacy_java_modes", func(t *testing.T) {
		cases := []struct {
			name string
			cfg  ConnectionConfig
			want string
		}{
			{
				name: "invalid_canonical_login_mode",
				cfg: ConnectionConfig{
					Name:   "bad1",
					Engine: EngineOracle,
					Host:   "10.0.0.2",
					Oracle: &OracleConnectionOptions{LoginMode: "admin"},
				},
				want: "oracle.login_mode",
			},
			{
				name: "invalid_canonical_address_mode",
				cfg: ConnectionConfig{
					Name:   "bad2",
					Engine: EngineOracle,
					Host:   "10.0.0.2",
					Oracle: &OracleConnectionOptions{AddressMode: "tns"},
				},
				want: "oracle.address_mode",
			},
			{
				name: "invalid_legacy_java_login_mode",
				cfg: ConnectionConfig{
					Name:   "bad3",
					Engine: EngineOracle,
					Host:   "10.0.0.2",
					Java:   &JavaConnectionOptions{OracleLoginMode: "root"},
				},
				want: "oracle.login_mode",
			},
			{
				name: "invalid_legacy_java_address_mode",
				cfg: ConnectionConfig{
					Name:   "bad4",
					Engine: EngineOracle,
					Host:   "10.0.0.2",
					Java:   &JavaConnectionOptions{OracleAddressMode: "alias"},
				},
				want: "oracle.address_mode",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := tc.cfg.Validate()
				if err == nil {
					t.Fatalf("Validate() = nil, want error containing %q", tc.want)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Validate() error = %q, want substring %q", err.Error(), tc.want)
				}
			})
		}
	})

	t.Run("persistence_strips_legacy_keys_and_unmigrated_records_remain_readable", func(t *testing.T) {
		ctx := context.Background()
		tmpDir := t.TempDir()
		st, err := store.Open(filepath.Join(tmpDir, "noone.db"))
		if err != nil {
			t.Fatalf("store.Open: %v", err)
		}
		defer func() { _ = st.Close() }()

		siteID := "site-ora-1"
		if err := st.CreateSite(ctx, store.Site{
			ID:            siteID,
			Name:          "Oracle Test",
			Runtime:       "java",
			PSKHex:        strings.Repeat("22", 32),
			CredentialRef: "key-1",
			CreatedAt:     "2026-01-01T00:00:00Z",
		}); err != nil {
			t.Fatalf("CreateSite: %v", err)
		}
		mgr := NewManager(st, filepath.Join(tmpDir, "exports"))
		defer mgr.Close()

		created, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
			Name:     "ora-create",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCL",
			Java: &JavaConnectionOptions{
				OracleAddressMode: "sid",
				OracleLoginMode:   "sysdba",
			},
		})
		if err != nil {
			t.Fatalf("CreateConnection: %v", err)
		}
		if created.Oracle == nil || created.Oracle.AddressMode != "sid" || created.Oracle.LoginMode != "sysdba" {
			t.Fatalf("created.Oracle = %+v", created.Oracle)
		}
		if created.Java != nil {
			t.Fatalf("created.Java = %+v, want nil", created.Java)
		}
		rec, err := st.GetDatabaseConnection(ctx, siteID, created.ID)
		if err != nil {
			t.Fatalf("GetDatabaseConnection: %v", err)
		}
		if strings.Contains(rec.ConfigJSON, "oracle_address_mode") || strings.Contains(rec.ConfigJSON, "oracle_login_mode") {
			t.Fatalf("persisted CreateConnection JSON contains legacy keys: %s", rec.ConfigJSON)
		}

		updated, _, err := mgr.UpdateConnectionWithDropped(ctx, siteID, created.ID, ConnectionConfig{
			Name:     "ora-update",
			Engine:   EngineOracle,
			Host:     "10.0.0.2",
			Database: "ORCLPDB1",
			Java: &JavaConnectionOptions{
				DriverClass:       "oracle.jdbc.OracleDriver",
				OracleAddressMode: "service",
				OracleLoginMode:   "sysoper",
			},
		})
		if err != nil {
			t.Fatalf("UpdateConnectionWithDropped: %v", err)
		}
		if updated.Oracle == nil || updated.Oracle.AddressMode != "service" || updated.Oracle.LoginMode != "sysoper" {
			t.Fatalf("updated.Oracle = %+v", updated.Oracle)
		}
		if updated.Java == nil || updated.Java.DriverClass != "oracle.jdbc.OracleDriver" || updated.Java.OracleAddressMode != "" || updated.Java.OracleLoginMode != "" {
			t.Fatalf("updated.Java = %+v", updated.Java)
		}
		rec, err = st.GetDatabaseConnection(ctx, siteID, created.ID)
		if err != nil {
			t.Fatalf("GetDatabaseConnection after update: %v", err)
		}
		if strings.Contains(rec.ConfigJSON, "oracle_address_mode") || strings.Contains(rec.ConfigJSON, "oracle_login_mode") {
			t.Fatalf("persisted UpdateConnectionWithDropped JSON contains legacy keys: %s", rec.ConfigJSON)
		}

		// Legacy unmigrated row in SQLite remains readable via connectionFromRecord + EffectiveOracleOptions.
		legacyConn, err := connectionFromRecord(store.DatabaseConnectionRecord{
			ID:         "dbconn-legacy",
			SiteID:     siteID,
			Name:       "ora-legacy-row",
			Engine:     EngineOracle,
			ConfigJSON: `{"host":"10.0.0.9","database":"XE","java":{"oracle_address_mode":"sid","oracle_login_mode":"sysdba"}}`,
		})
		if err != nil {
			t.Fatalf("connectionFromRecord: %v", err)
		}
		addrMode, loginMode := legacyConn.EffectiveOracleOptions()
		if addrMode != "sid" || loginMode != "sysdba" {
			t.Fatalf("EffectiveOracleOptions() = (%q, %q), want (sid, sysdba)", addrMode, loginMode)
		}
	})
}
