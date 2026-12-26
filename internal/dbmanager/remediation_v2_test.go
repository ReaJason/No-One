package dbmanager

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"noone/internal/store"
)

func TestTypedGridMutationBindingAndPreviewParity(t *testing.T) {
	t.Run("postgres_typed_values_and_pk_where", func(t *testing.T) {
		ops := []MutateOperation{
			{
				Op: "insert",
				Values: map[string]any{
					"active":     "false",
					"created_at": "2026-01-02 03:04:05",
					"id":         "42",
					"price":      "19.95",
					"note":       nil,
				},
				ColumnTypes: map[string]string{
					"active":     "bool",
					"created_at": "timestamp",
					"id":         "int",
					"price":      "decimal",
					"note":       "text",
				},
			},
			{
				Op:     "update",
				Keys:   map[string]any{"id": "42"},
				Values: map[string]any{"active": "yes", "price": "20.50"},
				ColumnTypes: map[string]string{
					"id":     "int",
					"active": "bool",
					"price":  "float",
				},
			},
			{
				Op:          "delete",
				Keys:        map[string]any{"id": "-7"},
				ColumnTypes: map[string]string{"id": "int"},
			},
		}

		plan, err := BuildMutationPlan("java", EnginePostgreSQL, "public", "items", ops)
		if err != nil {
			t.Fatalf("BuildMutationPlan: %v", err)
		}
		if len(plan) != 3 {
			t.Fatalf("len(plan) = %d, want 3", len(plan))
		}
		// Insert: columns sorted -> active, created_at, id, note, price
		ins := plan[0]
		if ins.Params[0].Kind != "bool" || ins.Params[0].Value != false {
			t.Fatalf("insert active param = %+v, want bool false", ins.Params[0])
		}
		if ins.Params[1].Kind != "timestamp" || ins.Params[1].Value != "2026-01-02 03:04:05" {
			t.Fatalf("insert created_at param = %+v, want timestamp", ins.Params[1])
		}
		if ins.Params[2].Kind != "int" || ins.Params[2].Value != int64(42) {
			t.Fatalf("insert id param = %+v, want int 42", ins.Params[2])
		}
		if ins.Params[3].Kind != "null" || ins.Params[3].Value != nil {
			t.Fatalf("insert note param = %+v, want null", ins.Params[3])
		}
		if ins.Params[4].Kind != "decimal" || ins.Params[4].Value != "19.95" {
			t.Fatalf("insert price param = %+v, want decimal 19.95", ins.Params[4])
		}
		if !strings.Contains(ins.PreviewSQL, "VALUES (FALSE, '2026-01-02 03:04:05', 42, NULL, 19.95)") {
			t.Fatalf("unexpected insert preview SQL: %s", ins.PreviewSQL)
		}

		// Update: SET active=TRUE, price=20.50 WHERE id=42
		upd := plan[1]
		if upd.Params[0].Kind != "bool" || upd.Params[0].Value != true {
			t.Fatalf("update active param = %+v", upd.Params[0])
		}
		if upd.Params[1].Kind != "decimal" || upd.Params[1].Value != "20.50" {
			t.Fatalf("update price param = %+v", upd.Params[1])
		}
		if upd.Params[2].Kind != "int" || upd.Params[2].Value != int64(42) {
			t.Fatalf("update where id param = %+v, want int 42", upd.Params[2])
		}
		if !strings.Contains(upd.PreviewSQL, `SET "active" = TRUE, "price" = 20.50 WHERE "id" = 42`) {
			t.Fatalf("unexpected update preview SQL: %s", upd.PreviewSQL)
		}

		// Delete: WHERE id = -7
		del := plan[2]
		if del.Params[0].Kind != "int" || del.Params[0].Value != int64(-7) {
			t.Fatalf("delete where id param = %+v, want int -7", del.Params[0])
		}
		if !strings.Contains(del.PreviewSQL, `WHERE "id" = -7`) {
			t.Fatalf("unexpected delete preview SQL: %s", del.PreviewSQL)
		}
	})

	t.Run("oracle_and_sqlserver_bool_preview_uses_1_0", func(t *testing.T) {
		for _, eng := range []string{EngineOracle, EngineDM, EngineSQLServer} {
			plan, err := BuildMutationPlan("java", eng, "", "t", []MutateOperation{
				{
					Op:          "insert",
					Values:      map[string]any{"a": "true", "b": "0"},
					ColumnTypes: map[string]string{"a": "bool", "b": "bool"},
				},
			})
			if err != nil {
				t.Fatalf("BuildMutationPlan(%s): %v", eng, err)
			}
			if !strings.Contains(plan[0].PreviewSQL, "VALUES (1, 0)") {
				t.Fatalf("engine %s preview SQL = %s, want VALUES (1, 0)", eng, plan[0].PreviewSQL)
			}
		}
	})

	t.Run("rejects_unparseable_typed_values", func(t *testing.T) {
		badCases := []MutateOperation{
			{Op: "insert", Values: map[string]any{"active": "maybe"}, ColumnTypes: map[string]string{"active": "bool"}},
			{Op: "insert", Values: map[string]any{"id": "false"}, ColumnTypes: map[string]string{"id": "int"}},
			{Op: "update", Keys: map[string]any{"id": "abc"}, Values: map[string]any{"name": "x"}, ColumnTypes: map[string]string{"id": "int"}},
			{Op: "insert", Values: map[string]any{"price": "not-a-number"}, ColumnTypes: map[string]string{"price": "decimal"}},
			{Op: "insert", Values: map[string]any{"price": "1_000"}, ColumnTypes: map[string]string{"price": "float"}},
		}
		for i, op := range badCases {
			_, err := BuildMutationPlan("java", EnginePostgreSQL, "public", "t", []MutateOperation{op})
			if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
				t.Fatalf("case %d: err = %v, want %s", i, err, CodeInvalidArgument)
			}
		}
	})

	t.Run("mutate_rows_auto_loads_and_caches_column_types", func(t *testing.T) {
		mgr := NewManager(nil, t.TempDir())
		pgAutoCfg := ConnectionConfig{
			Name: "pg", Engine: EnginePostgreSQL, Host: "127.0.0.1", Database: "app",
		}
		conn := &Connection{
			ID:               "conn-pg-auto",
			SiteID:           "site-1",
			ConnectionConfig: pgAutoCfg,
		}
		catalogCalls := 0
		var capturedParams []any
		siteCtx := &SiteContext{
			SiteID:  "site-1",
			Runtime: "java",
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				act, _ := args["a"].(string)
				if act == "query" {
					catalogCalls++
					rj, _ := json.Marshal(QueryResult{
						Kind: "rows",
						Columns: []ColumnMeta{
							{Name: "name", Label: "name"},
							{Name: "native_type", Label: "native_type"},
							{Name: "is_nullable", Label: "is_nullable"},
						},
						Rows: [][]any{
							{"id", "int4", "NO"},
							{"active", "bool", "NO"},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				}
				if act == "exec" {
					capturedParams, _ = args["p"].([]any)
					rj, _ := json.Marshal(QueryResult{Kind: "update", AffectedRows: 1})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				}
				return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
			},
		}

		res, err := mgr.MutateRows(context.Background(), siteCtx, conn, MutateRequest{
			Schema: "public",
			Table:  "users",
			Operations: []MutateOperation{
				{Op: "update", Keys: map[string]any{"id": "5"}, Values: map[string]any{"active": "false"}},
			},
		})
		if err != nil || !res.OK {
			t.Fatalf("MutateRows = %+v err=%v", res, err)
		}
		if catalogCalls != 1 {
			t.Fatalf("catalogCalls = %d, want 1", catalogCalls)
		}
		if len(capturedParams) != 2 {
			t.Fatalf("capturedParams = %+v, want 2 typed params", capturedParams)
		}
		p0, _ := capturedParams[0].(map[string]any)
		p1, _ := capturedParams[1].(map[string]any)
		if p0["k"] != "bool" || p0["v"] != false || p1["k"] != "int" || p1["v"] != int64(5) {
			t.Fatalf("unexpected bound params: p0=%+v p1=%+v", p0, p1)
		}
		// Second call must reuse cached columns without extra catalog query.
		if _, err := mgr.MutateRows(context.Background(), siteCtx, conn, MutateRequest{
			Schema:     "public",
			Table:      "users",
			PreviewSQL: true,
			Operations: []MutateOperation{
				{Op: "update", Keys: map[string]any{"id": "5"}, Values: map[string]any{"active": "true"}},
			},
		}); err != nil {
			t.Fatalf("second MutateRows preview: %v", err)
		}
		if catalogCalls != 1 {
			t.Fatalf("expected column catalog cache hit, got catalogCalls=%d", catalogCalls)
		}
	})
}

func TestFailedTransactionSyncDerbyCancelAndPartialBatchHistory(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "tx.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	if err := st.CreateSite(ctx, store.Site{
		ID:            "site-tx",
		Name:          "TX Site",
		Runtime:       "java",
		PSKHex:        strings.Repeat("aa", 32),
		CredentialRef: "tx-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, t.TempDir())
	pgConn, err := mgr.CreateConnection(ctx, "site-tx", ConnectionConfig{
		Name: "pg-tx", Engine: EnginePostgreSQL, Host: "127.0.0.1", Database: "app",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	var txOps []string
	var closedRemoteSIDs []string
	siteCtx := &SiteContext{
		SiteID:  "site-tx",
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act, _ := args["a"].(string)
			switch act {
			case "open":
				rj, _ := json.Marshal(QueryResult{
					Kind: "ok",
					Capabilities: &Capabilities{
						TransactionsInteractive: true,
						Cancel:                  true,
					},
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateful", "sid": "rsid_1", "rj": string(rj)}}, nil
			case "tx":
				op, _ := args["op"].(string)
				txOps = append(txOps, op)
				nextTx := "none"
				if op == "begin" {
					nextTx = "active"
				}
				rj, _ := json.Marshal(QueryResult{
					Kind:    "ok",
					Session: &SessionState{Transaction: nextTx},
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateful", "sid": "rsid_1", "rj": string(rj)}}, nil
			case "query":
				q, _ := args["q"].(string)
				if strings.Contains(q, "FAIL_UNIQUE") {
					return &InvokeResponse{Data: map[string]any{
						"ok":            "0",
						"error_code":    CodeConstraintViolation,
						"error_message": "duplicate key value violates unique constraint",
						"sql_state":     "23505",
					}}, nil
				}
				rj, _ := json.Marshal(QueryResult{
					Kind:    "rows",
					Session: &SessionState{Transaction: "active"},
					Rows:    [][]any{{"1"}},
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateful", "sid": "rsid_1", "rj": string(rj)}}, nil
			case "exec":
				// Non-atomic batch returning 200 with 1 ok and 1 error statement.
				rj, _ := json.Marshal(QueryResult{
					Kind: "batch",
					Results: []StatementResult{
						{Index: 0, Kind: "update", AffectedRows: 1},
						{Index: 1, Kind: "error", ErrorCode: CodeConstraintViolation, ErrorMessage: "duplicate key", SQLState: "23505"},
					},
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateful", "sid": "rsid_1", "rj": string(rj)}}, nil
			case "cancel":
				return &InvokeResponse{Data: map[string]any{
					"ok":            "0",
					"error_code":    CodeCapabilityUnsupported,
					"error_message": "Feature not implemented: cancel.",
					"sql_state":     "0A000",
				}}, nil
			case "close":
				sid, _ := args["sid"].(string)
				closedRemoteSIDs = append(closedRemoteSIDs, sid)
				return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
			}
			return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
		},
	}

	openRes, err := mgr.OpenSession(ctx, siteCtx, pgConn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	sid := openRes.SessionID

	// 1. Begin transaction, fail a query inside PG tx -> session.Transaction transitions to "failed".
	if _, err := mgr.Transaction(ctx, siteCtx, pgConn, TransactionRequest{SessionID: sid, Op: "begin"}); err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	if _, err := mgr.Query(ctx, siteCtx, pgConn, QueryRequest{SessionID: sid, SQL: "INSERT INTO t VALUES ('FAIL_UNIQUE')"}); err == nil {
		t.Fatal("expected query error")
	}
	if sessSnap := mgr.getSession(sid); sessSnap == nil || sessSnap.Transaction != "failed" {
		t.Fatalf("session transaction after PG query error = %+v, want failed", sessSnap)
	}

	// MutateRows while tx is failed must refuse immediately with transaction_state_error.
	if _, err := mgr.MutateRows(ctx, siteCtx, pgConn, MutateRequest{
		SessionID:  sid,
		Table:      "t",
		Operations: []MutateOperation{{Op: "insert", Values: map[string]any{"id": 1}}},
	}); err == nil {
		t.Fatal("expected MutateRows on failed tx to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("MutateRows on failed tx err = %v, want %s", err, CodeTransactionStateError)
	}

	// Commit on failed tx must send rollback to plugin, reset tx="none", and return transaction_state_error (NEVER 200!).
	if _, err := mgr.Transaction(ctx, siteCtx, pgConn, TransactionRequest{SessionID: sid, Op: "commit"}); err == nil {
		t.Fatal("expected commit on failed tx to return transaction_state_error")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("commit on failed tx err = %v, want %s", err, CodeTransactionStateError)
	}
	if !slices.Equal(txOps, []string{"begin", "rollback"}) {
		t.Fatalf("txOps = %v, want [begin rollback]", txOps)
	}
	if sessSnap := mgr.getSession(sid); sessSnap == nil || sessSnap.Transaction != "none" {
		t.Fatalf("session transaction after failed commit rollback = %+v, want none", sessSnap)
	}

	// 2. Non-atomic batch execute returning 200 with a failed StatementResult records partial_failure history.
	if _, err := mgr.Execute(ctx, siteCtx, pgConn, ExecuteRequest{
		SessionID: sid,
		SQL:       "UPDATE t SET x = 1; INSERT INTO t VALUES (1);",
		Atomic:    false,
	}); err != nil {
		t.Fatalf("non-atomic Execute: %v", err)
	}
	hist, err := mgr.ListHistory(ctx, "site-tx", store.DatabaseQueryHistoryFilter{ConnectionID: pgConn.ID, Limit: 5})
	if err != nil || len(hist) == 0 {
		t.Fatalf("ListHistory = %+v err=%v", hist, err)
	}
	if hist[0].Status != "partial_failure" || hist[0].ErrorCode != CodeConstraintViolation || !strings.Contains(hist[0].ErrorMessage, "1 of 2 statements failed") {
		t.Fatalf("partial batch history entry = %+v, want partial_failure with summary", hist[0])
	}

	// 3. CancelQuery returning capability_unsupported (e.g. Derby) evicts and closes session.
	cancelled, cancelErr := mgr.CancelQuery(ctx, siteCtx, pgConn, sid)
	if cancelled {
		t.Fatal("expected cancelled=false on capability_unsupported")
	}
	if dbErr, ok := errors.AsType[*Error](cancelErr); !ok || dbErr.Code != CodeCapabilityUnsupported {
		t.Fatalf("cancelErr = %v, want %s", cancelErr, CodeCapabilityUnsupported)
	}
	if mgr.getSession(sid) != nil {
		t.Fatal("session should have been evicted after capability_unsupported cancel")
	}
	if !slices.Contains(closedRemoteSIDs, "rsid_1") {
		t.Fatalf("expected best-effort remote close of rsid_1, got %v", closedRemoteSIDs)
	}
}

func TestMultiEngineCatalogDDLAndDerbyPagination(t *testing.T) {
	ctx := context.Background()

	t.Run("derby_wrap_pagination_uses_sql2008_fetch", func(t *testing.T) {
		paged := WrapPagination(FamilyPostgreSQL, "derby", "SELECT * FROM app.users;", 50, 100)
		want := "SELECT * FROM (SELECT * FROM app.users) AS _p OFFSET 100 ROWS FETCH NEXT 50 ROWS ONLY"
		if paged != want {
			t.Fatalf("WrapPagination(derby) =\n%s\nwant:\n%s", paged, want)
		}
	})

	t.Run("wrap_pagination_has_no_project_prefixed_identifiers", func(t *testing.T) {
		cases := []struct {
			name   string
			family string
			flavor string
		}{
			{"oracle_legacy", FamilyOracle, "oracle11g"},
			{"oracle_fetch", FamilyOracle, "oracle19c"},
			{"sqlserver", FamilySQLServer, "sqlserver2019"},
			{"postgresql", FamilyPostgreSQL, "postgresql"},
			{"derby", FamilyPostgreSQL, "derby"},
		}
		for _, tc := range cases {
			paged := WrapPagination(tc.family, tc.flavor, "SELECT * FROM app.users", 50, 100)
			if strings.Contains(paged, "noone_") {
				t.Fatalf("WrapPagination(%s) =\n%s\ncontains legacy project-prefixed identifier", tc.name, paged)
			}
		}
	})

	t.Run("generic_embedded_never_runs_pg_sql_and_supports_constraints_and_databases", func(t *testing.T) {
		mgr := NewManager(nil, t.TempDir())
		h2Cfg := ConnectionConfig{
			Name:        "H2 Embedded",
			Engine:      EngineGeneric,
			Database:    "testdb",
			URLOverride: "jdbc:h2:mem:testdb",
		}
		h2Conn := &Connection{
			ID:               "conn-h2",
			SiteID:           "site-cat",
			ConnectionConfig: h2Cfg,
		}
		var sawSQLQuery bool
		var metaOps []string
		siteCtx := &SiteContext{
			SiteID: "site-cat", Runtime: "java",
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				act, _ := args["a"].(string)
				if act == "query" {
					sawSQLQuery = true
					return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeSQLSyntaxError, "error_message": "should not run SQL"}}, nil
				}
				if act == "meta_fallback" {
					op, _ := args["op"].(string)
					metaOps = append(metaOps, op)
					switch op {
					case "columns":
						rj, _ := json.Marshal(QueryResult{
							Kind: "meta",
							Columns: []ColumnMeta{
								{Name: "COLUMN_NAME", Label: "COLUMN_NAME"},
								{Name: "DATA_TYPE", Label: "DATA_TYPE"},
								{Name: "IS_NULLABLE", Label: "IS_NULLABLE"},
								{Name: "PRIMARY_KEY", Label: "PRIMARY_KEY"},
								{Name: "COLUMN_SIZE", Label: "COLUMN_SIZE"},
							},
							Rows: [][]any{
								// Bare numeric JDBC type codes must be mapped to SQL type names, never kept as "4"/"12"/"16".
								{"ID", "4", "YES", "true", "10"},
								{"CODE", "12", "NO", "false", "50"},
								{"ACTIVE", "16", "YES", "false", "1"},
							},
						})
						return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
					case "indexes":
						rj, _ := json.Marshal(QueryResult{
							Kind: "meta",
							Columns: []ColumnMeta{
								{Name: "INDEX_NAME", Label: "INDEX_NAME"},
								{Name: "COLUMN_NAME", Label: "COLUMN_NAME"},
								{Name: "NON_UNIQUE", Label: "NON_UNIQUE"},
							},
							Rows: [][]any{
								{"IDX_CODE", "CODE", "true"},
							},
						})
						return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
					case "constraints":
						rj, _ := json.Marshal(QueryResult{
							Kind: "meta",
							Columns: []ColumnMeta{
								{Name: "name", Label: "name"},
								{Name: "type", Label: "type"},
								{Name: "columns", Label: "columns"},
								{Name: "ref_table", Label: "ref_table"},
								{Name: "ref_columns", Label: "ref_columns"},
							},
							Rows: [][]any{
								{"PK_ITEMS", "PRIMARY KEY", "ID", "", ""},
								{"UQ_ITEMS_CODE", "UNIQUE", "CODE", "", ""},
								{"FK_ITEMS_ORG", "FOREIGN KEY", "ORG_ID", "ORGS", "ID"},
							},
						})
						return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
					}
				}
				return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
			},
		}

		dbs, err := mgr.LoadCatalog(ctx, siteCtx, h2Conn, CatalogRequest{Action: "databases"})
		if err != nil {
			t.Fatalf("LoadCatalog(databases): %v", err)
		}
		if !slices.Equal(dbs.Databases, []string{"testdb"}) {
			t.Fatalf("H2 databases = %v, want [testdb]", dbs.Databases)
		}

		cols, err := mgr.LoadCatalog(ctx, siteCtx, h2Conn, CatalogRequest{Action: "columns", Schema: "PUBLIC", Table: "ITEMS"})
		if err != nil {
			t.Fatalf("LoadCatalog(columns): %v", err)
		}
		if len(cols.Columns) != 3 {
			t.Fatalf("cols = %+v", cols.Columns)
		}
		if cols.Columns[0].NativeType != "INTEGER" || !cols.Columns[0].PrimaryKey || cols.Columns[0].Nullable {
			t.Fatalf("col[0] = %+v, want INTEGER PK NOT NULL", cols.Columns[0])
		}
		if cols.Columns[1].NativeType != "VARCHAR" || cols.Columns[1].Kind != "text" {
			t.Fatalf("col[1] = %+v, want VARCHAR text", cols.Columns[1])
		}
		if cols.Columns[2].NativeType != "BOOLEAN" || cols.Columns[2].Kind != "bool" {
			t.Fatalf("col[2] = %+v, want BOOLEAN bool", cols.Columns[2])
		}

		cons, err := mgr.LoadCatalog(ctx, siteCtx, h2Conn, CatalogRequest{Action: "constraints", Schema: "PUBLIC", Table: "ITEMS"})
		if err != nil {
			t.Fatalf("LoadCatalog(constraints): %v", err)
		}
		if len(cons.Constraints) != 3 || cons.Constraints[1].Type != "UNIQUE" || !slices.Equal(cons.Constraints[1].Columns, []string{"CODE"}) {
			t.Fatalf("constraints = %+v", cons.Constraints)
		}

		ddl, err := mgr.LoadCatalog(ctx, siteCtx, h2Conn, CatalogRequest{Action: "ddl", Schema: "PUBLIC", Table: "ITEMS"})
		if err != nil {
			t.Fatalf("LoadCatalog(ddl): %v", err)
		}
		for _, want := range []string{
			`"ID" INTEGER NOT NULL`,
			`"CODE" VARCHAR(50) NOT NULL`,
			`"ACTIVE" BOOLEAN`,
			`CONSTRAINT "PK_ITEMS" PRIMARY KEY ("ID")`,
			`CONSTRAINT "UQ_ITEMS_CODE" UNIQUE ("CODE")`,
			`CONSTRAINT "FK_ITEMS_ORG" FOREIGN KEY ("ORG_ID") REFERENCES "ORGS" ("ID")`,
			`CREATE INDEX "IDX_CODE" ON "PUBLIC"."ITEMS" ("CODE");`,
		} {
			if !strings.Contains(ddl.DDL, want) {
				t.Fatalf("H2 assembled DDL missing %q:\n%s", want, ddl.DDL)
			}
		}

		if sawSQLQuery {
			t.Fatal("generic/embedded H2 connection must not run PostgreSQL SQL catalog queries")
		}
		if !slices.Contains(metaOps, "constraints") {
			t.Fatalf("expected meta_fallback constraints op, got %v", metaOps)
		}
	})

	t.Run("sqlserver_oracle_sqlite_catalog_queries_and_enrichment", func(t *testing.T) {
		mssqlCols, err := CatalogQueries(FamilySQLServer, "sqlserver", "columns", "app", "dbo", "users", "", 100)
		if err != nil || len(mssqlCols) == 0 || !strings.Contains(mssqlCols[0], "is_primary_key = 1") || !strings.Contains(mssqlCols[0], "'max'") {
			t.Fatalf("mssql columns SQL = %v err=%v", mssqlCols, err)
		}
		mssqlCons, err := CatalogQueries(FamilySQLServer, "sqlserver", "constraints", "app", "dbo", "users", "", 100)
		if err != nil || len(mssqlCons) == 0 || !strings.Contains(mssqlCons[0], "sys.key_constraints") || !strings.Contains(mssqlCons[0], "sys.check_constraints") || !strings.Contains(mssqlCons[0], "sys.foreign_keys") {
			t.Fatalf("mssql constraints SQL = %v err=%v", mssqlCons, err)
		}
		oraCols, err := CatalogQueries(FamilyOracle, "oracle12", "columns", "", "SYSTEM", "USERS", "", 100)
		if err != nil || len(oraCols) == 0 || !strings.Contains(oraCols[0], "ALL_CONSTRAINTS") || !strings.Contains(oraCols[0], "column_key") {
			t.Fatalf("oracle columns SQL = %v err=%v", oraCols, err)
		}
		sqTrigs, err := CatalogQueries(FamilySQLite, "sqlite", "triggers", "", "", "users", "", 100)
		if err != nil || len(sqTrigs) == 0 || !strings.Contains(sqTrigs[0], "tbl_name AS table_name") {
			t.Fatalf("sqlite triggers SQL = %v err=%v", sqTrigs, err)
		}

		// SQLite constraints enrichment (PK + UNIQUE + FK) and DDL enrichment (index + trigger).
		mgr := NewManager(nil, t.TempDir())
		sqCfg := ConnectionConfig{Name: "sq", Engine: EngineSQLite, Path: "/tmp/a.db"}
		sqConn := &Connection{
			ID:               "conn-sq",
			SiteID:           "site-sq",
			ConnectionConfig: sqCfg,
		}
		siteCtx := &SiteContext{
			SiteID: "site-sq", Runtime: "java",
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				q, _ := args["q"].(string)
				switch {
				case strings.HasPrefix(q, "PRAGMA foreign_key_list"):
					rj, _ := json.Marshal(QueryResult{
						Kind: "rows",
						Columns: []ColumnMeta{
							{Name: "id", Label: "id"}, {Name: "table", Label: "table"},
							{Name: "from", Label: "from"}, {Name: "to", Label: "to"},
						},
						Rows: [][]any{{"0", "orgs", "org_id", "id"}},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case strings.HasPrefix(q, "PRAGMA table_info"):
					rj, _ := json.Marshal(QueryResult{
						Kind: "rows",
						Columns: []ColumnMeta{
							{Name: "cid", Label: "cid"}, {Name: "name", Label: "name"}, {Name: "type", Label: "type"},
							{Name: "notnull", Label: "notnull"}, {Name: "dflt_value", Label: "dflt_value"}, {Name: "pk", Label: "pk"},
						},
						Rows: [][]any{{"0", "id", "INTEGER", "0", nil, "1"}},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case strings.HasPrefix(q, "PRAGMA index_list"):
					rj, _ := json.Marshal(QueryResult{
						Kind: "rows",
						Columns: []ColumnMeta{
							{Name: "seq", Label: "seq"}, {Name: "name", Label: "name"},
							{Name: "unique", Label: "unique"}, {Name: "origin", Label: "origin"},
						},
						Rows: [][]any{{"0", "sqlite_autoindex_users_1", "1", "u"}},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case strings.HasPrefix(q, "PRAGMA index_info"):
					rj, _ := json.Marshal(QueryResult{
						Kind:    "rows",
						Columns: []ColumnMeta{{Name: "seqno", Label: "seqno"}, {Name: "cid", Label: "cid"}, {Name: "name", Label: "name"}},
						Rows:    [][]any{{"0", "1", "email"}},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case strings.Contains(q, "type IN ('table','view')"):
					rj, _ := json.Marshal(QueryResult{
						Kind:    "rows",
						Columns: []ColumnMeta{{Name: "sql", Label: "sql"}},
						Rows:    [][]any{{"CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT UNIQUE)"}},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case strings.Contains(q, "type IN ('index','trigger')"):
					rj, _ := json.Marshal(QueryResult{
						Kind:    "rows",
						Columns: []ColumnMeta{{Name: "sql", Label: "sql"}},
						Rows: [][]any{
							{"CREATE INDEX idx_users_email ON users(email)"},
							{"CREATE TRIGGER trg_u AFTER INSERT ON users BEGIN SELECT 1; END"},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				}
				return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
			},
		}

		consRes, err := mgr.LoadCatalog(ctx, siteCtx, sqConn, CatalogRequest{Action: "constraints", Table: "users"})
		if err != nil {
			t.Fatalf("SQLite constraints: %v", err)
		}
		if len(consRes.Constraints) != 3 {
			t.Fatalf("SQLite constraints = %+v, want 3 (PK, UNIQUE, FK)", consRes.Constraints)
		}
		if consRes.Constraints[0].Type != "PRIMARY KEY" || consRes.Constraints[1].Type != "UNIQUE" || consRes.Constraints[2].Type != "FOREIGN KEY" {
			t.Fatalf("SQLite constraint types = %+v", consRes.Constraints)
		}

		ddlRes, err := mgr.LoadCatalog(ctx, siteCtx, sqConn, CatalogRequest{Action: "ddl", Table: "users"})
		if err != nil {
			t.Fatalf("SQLite ddl: %v", err)
		}
		if !strings.Contains(ddlRes.DDL, "CREATE TABLE users") ||
			!strings.Contains(ddlRes.DDL, "CREATE INDEX idx_users_email") ||
			!strings.Contains(ddlRes.DDL, "CREATE TRIGGER trg_u") {
			t.Fatalf("SQLite DDL missing index/trigger:\n%s", ddlRes.DDL)
		}
	})
}

func TestReadOnlyEnforcementOnExportAndStatefulSessions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ro.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	if err := st.CreateSite(ctx, store.Site{
		ID: "site-ro", Name: "RO Site", Runtime: "java",
		PSKHex: strings.Repeat("bb", 32), CredentialRef: "ro-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	mgr := NewManager(st, t.TempDir())
	conn, err := mgr.CreateConnection(ctx, "site-ro", ConnectionConfig{
		Name: "pg-rw", Engine: EnginePostgreSQL, Host: "127.0.0.1", Database: "app", ReadOnly: false,
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	var invokedQuery bool
	siteCtx := &SiteContext{
		SiteID: "site-ro", Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act, _ := args["a"].(string)
			if act == "open" {
				rj, _ := json.Marshal(QueryResult{Kind: "ok", Capabilities: &Capabilities{}})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateful", "sid": "rsid_rw", "rj": string(rj)}}, nil
			}
			if act == "query" {
				invokedQuery = true
			}
			return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
		},
	}

	// 1. Open writable stateful session, then send Query with ReadOnly=true and DELETE SQL -> MUST reject!
	openRes, err := mgr.OpenSession(ctx, siteCtx, conn, false)
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	_, qErr := mgr.Query(ctx, siteCtx, conn, QueryRequest{
		SessionID: openRes.SessionID,
		SQL:       "DELETE FROM users",
		ReadOnly:  true,
	})
	if dbErr, ok := errors.AsType[*Error](qErr); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("Query(ReadOnly=true) on writable session = %v, want %s", qErr, CodeReadOnlyViolation)
	}
	if invokedQuery {
		t.Fatal("write SQL reached plugin despite ReadOnly=true")
	}

	// 2. StartExport rejects destructive source_sql and stacked/write TableRef.Where.
	if _, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		SourceSQL:    "DELETE FROM users",
	}); err == nil {
		t.Fatal("expected StartExport to reject DELETE source_sql")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("StartExport(DELETE) err = %v, want %s", err, CodeReadOnlyViolation)
	}

	if _, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		TableRef: &ExportTableRef{
			Table: "users",
			Where: "1=1; DROP TABLE users",
		},
	}); err == nil {
		t.Fatal("expected StartExport to reject stacked TableRef.Where")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("StartExport(stacked where) err = %v, want %s", err, CodeReadOnlyViolation)
	}
}

func TestInspectorSizeCapsCanonicalDedupAndClassifyError(t *testing.T) {
	// 1. Oversized uncompressed rj and plaintext d rejected unconditionally.
	oversized := strings.Repeat("a", MaxUncompressedJSONBytes+1)
	if _, err := DecodeSiteInspectionResponse(map[string]any{"ok": "1", "rj": oversized}); err == nil {
		t.Fatal("expected oversized uncompressed rj to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeResultTooLarge {
		t.Fatalf("oversized rj err = %v, want %s", err, CodeResultTooLarge)
	}
	if _, err := DecodeSiteInspectionResponse(map[string]any{"ok": "1", "d": oversized}); err == nil {
		t.Fatal("expected oversized plaintext d to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeResultTooLarge {
		t.Fatalf("oversized d err = %v, want %s", err, CodeResultTooLarge)
	}

	// 2. Canonical deduplication & AlreadySaved matching across syntax variants.
	savedSqCfg := ConnectionConfig{
		Name:   "saved-sq",
		Engine: EngineSQLite,
		Path:   "/data/app.sqlite",
	}
	savedPgCfg := ConnectionConfig{
		Name:        "saved-pg",
		Engine:      EnginePostgreSQL,
		URLOverride: "jdbc:postgresql://db.local:5432/shop?user=alice&b=2&a=1",
	}
	existing := []Connection{
		{ID: "conn-sq-saved", ConnectionConfig: savedSqCfg},
		{ID: "conn-pg-saved", ConnectionConfig: savedPgCfg},
	}
	norm := NormalizeSiteInspection("site-1", "java", &SiteInspectionResult{
		Candidates: []DiscoveredDatabaseCandidate{
			{SourceType: "local_db_file", Engine: EngineSQLite, Path: "/data/./app.sqlite"},
			{SourceType: "config_file", URL: "jdbc:sqlite:/data/app.sqlite"},
			{SourceType: "env_var", URL: "jdbc:postgresql://db.local:5432/shop?a=1&b=2&user=alice"},
			{SourceType: "config_file", URL: "postgres://alice:pw@db.local/shop?b=2&a=1"},
		},
	}, existing)
	if len(norm.Candidates) != 2 {
		t.Fatalf("expected 2 deduplicated canonical candidates, got %d: %+v", len(norm.Candidates), norm.Candidates)
	}
	for _, c := range norm.Candidates {
		if !c.AlreadySaved || c.MatchedConnectionID == "" {
			t.Fatalf("expected canonical candidate %+v to match saved connection", c)
		}
	}

	// 3. ClassifyError precision checks.
	errCases := []struct {
		name       string
		pluginCode string
		msg        string
		sqlState   string
		vendor     string
		want       string
	}{
		{"pg_42804_reclassified_from_syntax", CodeSQLSyntaxError, "column active is of type boolean", "42804", "", CodeInvalidArgument},
		{"pg_42883_reclassified", CodeSQLSyntaxError, "operator does not exist: integer = character varying", "42883", "", CodeInvalidArgument},
		{"pg_42846", CodeExecFailed, "cannot coerce", "42846", "", CodeInvalidArgument},
		{"sqlstate_22P02", CodeExecFailed, "invalid input syntax for type integer", "22P02", "", CodeInvalidArgument},
		{"mysql_1366", CodeExecFailed, "Incorrect integer value: 'false'", "HY000", "1366", CodeInvalidArgument},
		{"mssql_102_S0001", CodeExecFailed, "Incorrect syntax near 'FRM'", "S0001", "102", CodeSQLSyntaxError},
		{"mysql_1064", CodeExecFailed, "You have an error in your SQL syntax", "42000", "1064", CodeSQLSyntaxError},
		{"h2_90022", CodeExecFailed, "Function CURRENT_SCHEMA not found", "90022", "90022", CodeSQLSyntaxError},
		{"pg_42601", CodeExecFailed, "syntax error", "42601", "", CodeSQLSyntaxError},
		{"derby_42X01", CodeExecFailed, "Syntax error", "42X01", "30000", CodeSQLSyntaxError},
		{"hsqldb_42581", CodeExecFailed, "unexpected token", "42581", "-5581", CodeSQLSyntaxError},
		{"sqlite_26_notadb", CodeExecFailed, "[SQLITE_NOTADB] file is not a database", "", "26", CodeConnectFailed},
		{"pg_25P02", CodeExecFailed, "current transaction is aborted", "25P02", "", CodeTransactionStateError},
		{"pg_25006", CodeExecFailed, "cannot execute in a read-only transaction", "25006", "", CodeReadOnlyViolation},
		{"timeout_HYT00", CodeExecFailed, "query timeout expired", "HYT00", "", CodeTimeout},
		{"timeout_HYT01", CodeExecFailed, "connection timeout", "HYT01", "", CodeTimeout},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyError(tc.pluginCode, tc.msg, tc.sqlState, tc.vendor)
			if got.Code != tc.want {
				t.Fatalf("ClassifyError(%q,%q,%q,%q) = %q, want %q", tc.pluginCode, tc.msg, tc.sqlState, tc.vendor, got.Code, tc.want)
			}
		})
	}
}
