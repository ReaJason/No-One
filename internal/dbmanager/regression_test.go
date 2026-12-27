package dbmanager

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	_ "noone/internal/sqlitedb"
	"noone/internal/store"
)

func TestSQLTextMySQLExecutableCommentsAndReplaceFunction(t *testing.T) {
	denied := []struct {
		family string
		sql    string
	}{
		{FamilyMySQL, "SELECT 1 /*!50000 FOR UPDATE */"},
		{FamilyMySQL, "SELECT /*!50000 SLEEP(5) */ 1"},
		{FamilyMySQL, "/*!50000 DROP TABLE users */"},
		{FamilyMySQL, "SELECT 1 /*! INTO OUTFILE '/tmp/pwn' */"},
		{FamilyMySQL, "SELECT 1 /*M!100001 FOR UPDATE */"},
		{FamilyMySQL, "SELECT 1; /*!50000 DELETE FROM users */"},
		{FamilyMySQL, "REPLACE INTO users (id, name) VALUES (1, 'a')"},
		{FamilyMySQL, "WITH x AS (REPLACE INTO users VALUES (1, 'a')) SELECT * FROM x"},
		{FamilyMySQL, "EXPLAIN REPLACE INTO users VALUES (1, 'a')"},
	}
	for _, tc := range denied {
		got := ClassifyReadOnly(tc.family, tc.sql)
		if got.Allowed {
			t.Errorf("ClassifyReadOnly(%s, %q) = allowed, want denied", tc.family, tc.sql)
		}
	}

	allowed := []struct {
		family   string
		sql      string
		wantFunc bool
	}{
		{FamilyMySQL, "SELECT /* ordinary comment */ id FROM users", false},
		{FamilyPostgreSQL, "SELECT REPLACE(name, 'a', 'b') FROM users", true},
		{FamilyPostgreSQL, "WITH cleaned AS (SELECT REPLACE(name, 'a', 'b') AS n FROM users) SELECT * FROM cleaned", true},
		{FamilyMySQL, "WITH cleaned AS (SELECT REPLACE(name, 'a', 'b') AS n FROM users) SELECT * FROM cleaned", true},
		{FamilyPostgreSQL, "EXPLAIN SELECT REPLACE(name, 'a', 'b') FROM users", true},
		{FamilyMySQL, "EXPLAIN SELECT REPLACE(name, 'a', 'b') FROM users", true},
	}
	for _, tc := range allowed {
		got := ClassifyReadOnly(tc.family, tc.sql)
		if !got.Allowed {
			t.Errorf("ClassifyReadOnly(%s, %q) = denied (%s), want allowed", tc.family, tc.sql, got.Reason)
		}
		if got.HasFunctionCalls != tc.wantFunc {
			t.Errorf("ClassifyReadOnly(%s, %q).HasFunctionCalls = %v, want %v", tc.family, tc.sql, got.HasFunctionCalls, tc.wantFunc)
		}
	}
}

func TestPGAndSQLiteCatalogQueriesAndParsers(t *testing.T) {
	// PG columns SQL must return column_key with 'PRI' for primary keys.
	pgColQueries, err := CatalogQueries(FamilyPostgreSQL, EnginePostgreSQL, "columns", "noonelab", "public", "users", "", 500)
	if err != nil || len(pgColQueries) < 2 {
		t.Fatalf("CatalogQueries(pg columns) = %v err=%v", pgColQueries, err)
	}
	if !strings.Contains(pgColQueries[0], "pg_index") || !strings.Contains(pgColQueries[0], "AS column_key") {
		t.Fatalf("PG columns SQL missing pg_index/column_key: %s", pgColQueries[0])
	}
	cols := parseCatalogColumns(&QueryResult{
		Columns: []ColumnMeta{
			{Name: "name", Label: "name"},
			{Name: "native_type", Label: "native_type"},
			{Name: "is_nullable", Label: "is_nullable"},
			{Name: "default_value", Label: "default_value"},
			{Name: "column_key", Label: "column_key"},
		},
		Rows: [][]any{
			{"id", "int4", "NO", "nextval('users_id_seq'::regclass)", "PRI"},
			{"email", "varchar", "NO", nil, ""},
		},
	}, FamilyPostgreSQL, "public", "users")
	if len(cols) != 2 || !cols[0].PrimaryKey || cols[1].PrimaryKey {
		t.Fatalf("PG parseCatalogColumns primary key mismatch: %+v", cols)
	}

	// PG indexes SQL + parser with 't'/'f', '1'/'0', composite keys, and DDL fallback.
	pgIdxQueries, err := CatalogQueries(FamilyPostgreSQL, EnginePostgreSQL, "indexes", "noonelab", "public", "users", "", 500)
	if err != nil || len(pgIdxQueries) < 2 {
		t.Fatalf("CatalogQueries(pg indexes) = %v err=%v", pgIdxQueries, err)
	}
	if !strings.Contains(pgIdxQueries[0], "pg_index") || !strings.Contains(pgIdxQueries[0], "is_primary") || !strings.Contains(pgIdxQueries[0], "column_name") {
		t.Fatalf("PG indexes SQL missing structured columns: %s", pgIdxQueries[0])
	}
	idxs := parseCatalogIndexes(&QueryResult{
		Columns: []ColumnMeta{
			{Name: "name", Label: "name"},
			{Name: "column_name", Label: "column_name"},
			{Name: "is_unique", Label: "is_unique"},
			{Name: "is_primary", Label: "is_primary"},
			{Name: "ddl", Label: "ddl"},
		},
		Rows: [][]any{
			{"users_pkey", "tenant_id", "t", "t", "CREATE UNIQUE INDEX users_pkey ON public.users USING btree (tenant_id, id)"},
			{"users_pkey", "id", "t", "t", "CREATE UNIQUE INDEX users_pkey ON public.users USING btree (tenant_id, id)"},
			{"uq_users_email", "email", "1", "0", "CREATE UNIQUE INDEX uq_users_email ON public.users USING btree (email)"},
			{"idx_users_created", "", "f", "f", "CREATE INDEX idx_users_created ON public.users USING btree (created_at DESC)"},
		},
	}, FamilyPostgreSQL)
	if len(idxs) != 3 {
		t.Fatalf("PG indexes len = %d, want 3: %+v", len(idxs), idxs)
	}
	if !idxs[0].Primary || !idxs[0].Unique || len(idxs[0].Columns) != 2 || idxs[0].Columns[0] != "tenant_id" || idxs[0].Columns[1] != "id" {
		t.Fatalf("PG composite PK index = %+v", idxs[0])
	}
	if idxs[1].Primary || !idxs[1].Unique || len(idxs[1].Columns) != 1 || idxs[1].Columns[0] != "email" {
		t.Fatalf("PG unique index = %+v", idxs[1])
	}
	if idxs[2].Primary || idxs[2].Unique || len(idxs[2].Columns) != 1 || idxs[2].Columns[0] != "created_at" {
		t.Fatalf("PG DDL fallback index = %+v", idxs[2])
	}

	// AssembleTableDDL must not duplicate PRIMARY KEY or constraint-backed indexes.
	ddl := AssembleTableDDL(FamilyPostgreSQL, "public", "users", cols, idxs, []ConstraintMeta{
		{Name: "users_pkey", Type: "PRIMARY KEY", Definition: "PRIMARY KEY (id)"},
		{Name: "uq_users_email", Type: "UNIQUE", Definition: "UNIQUE (email)"},
	})
	if strings.Count(ddl, "PRIMARY KEY") != 1 {
		t.Fatalf("AssembleTableDDL duplicated PRIMARY KEY:\n%s", ddl)
	}
	if strings.Contains(ddl, "CREATE UNIQUE INDEX users_pkey") || strings.Contains(ddl, "CREATE UNIQUE INDEX uq_users_email") {
		t.Fatalf("AssembleTableDDL emitted constraint-backing indexes:\n%s", ddl)
	}
	if !strings.Contains(ddl, "CREATE INDEX idx_users_created") {
		t.Fatalf("AssembleTableDDL dropped non-constraint index:\n%s", ddl)
	}

	// SQLite objects query must escape underscore in sqlite_% pattern.
	sqliteObjs, err := CatalogQueries(FamilySQLite, EngineSQLite, "objects", "", "", "", "", 500)
	if err != nil || len(sqliteObjs) != 1 || !strings.Contains(sqliteObjs[0], `name NOT LIKE 'sqlite\_%' ESCAPE '\'`) {
		t.Fatalf("SQLite objects SQL = %v err=%v", sqliteObjs, err)
	}

	// Oracle and SQL Server objects queries must include name_pattern filters.
	oraObjs, err := CatalogQueries(FamilyOracle, EngineOracle, "objects", "", "HR", "", "EMP", 500)
	if err != nil || len(oraObjs) != 1 || !strings.Contains(oraObjs[0], "TABLE_NAME LIKE '%EMP%'") || !strings.Contains(oraObjs[0], "VIEW_NAME LIKE '%EMP%'") {
		t.Fatalf("Oracle objects SQL missing name_pattern: %v err=%v", oraObjs, err)
	}
	mssqlObjs, err := CatalogQueries(FamilySQLServer, EngineSQLServer, "objects", "", "dbo", "", "ord", 500)
	if err != nil || len(mssqlObjs) != 1 || !strings.Contains(mssqlObjs[0], "o.name LIKE N'%ord%'") {
		t.Fatalf("SQL Server objects SQL missing name_pattern: %v err=%v", mssqlObjs, err)
	}
}

func TestJSONAndJSONLExportFormattingAndDedup(t *testing.T) {
	cols := []ColumnMeta{
		{Name: "id", Label: "id", Kind: "int"},
		{Name: "big_id", Label: "big_id", Kind: "int"},
		{Name: "price", Label: "price", Kind: "decimal"},
		{Name: "precise", Label: "precise", Kind: "decimal"},
		{Name: "ratio", Label: "ratio", Kind: "float"},
		{Name: "active", Label: "active", Kind: "bool"},
		{Name: "disabled", Label: "disabled", Kind: "bool"},
		{Name: "note", Label: "note", Kind: "text"},
		{Name: "empty_val", Label: "empty_val", Kind: "text"},
		{Name: "payload", Label: "payload", Kind: "binary"},
	}
	row := []any{
		"42",
		"9007199254740993",
		"123.45",
		"1234567890123456789012345678.1234567890",
		"3.25",
		"t",
		"false",
		"NULL",
		nil,
		map[string]any{"$bin": "AQID", "size": int64(3), "truncated": false},
	}

	var jsonBuf bytes.Buffer
	jf := &jsonExportFormatter{w: &jsonBuf}
	if err := jf.WriteHeader(cols); err != nil {
		t.Fatalf("json WriteHeader: %v", err)
	}
	if err := jf.WriteRow(cols, row); err != nil {
		t.Fatalf("json WriteRow: %v", err)
	}
	if err := jf.Close(); err != nil {
		t.Fatalf("json Close: %v", err)
	}

	var parsed struct {
		Rows [][]any `json:"rows"`
	}
	dec := json.NewDecoder(&jsonBuf)
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatalf("decode json export: %v", err)
	}
	gotRow := parsed.Rows[0]
	if n, ok := gotRow[0].(json.Number); !ok || n.String() != "42" {
		t.Fatalf("int col = %T(%v), want JSON number 42", gotRow[0], gotRow[0])
	}
	if s, ok := gotRow[1].(string); !ok || s != "9007199254740993" {
		t.Fatalf("bigint > 53bit col = %T(%v), want string 9007199254740993", gotRow[1], gotRow[1])
	}
	if n, ok := gotRow[2].(json.Number); !ok || n.String() != "123.45" {
		t.Fatalf("short decimal col = %T(%v), want JSON number 123.45", gotRow[2], gotRow[2])
	}
	if s, ok := gotRow[3].(string); !ok || s != "1234567890123456789012345678.1234567890" {
		t.Fatalf("high-precision decimal col = %T(%v), want string", gotRow[3], gotRow[3])
	}
	if n, ok := gotRow[4].(json.Number); !ok || n.String() != "3.25" {
		t.Fatalf("float col = %T(%v), want JSON number 3.25", gotRow[4], gotRow[4])
	}
	if b, ok := gotRow[5].(bool); !ok || !b {
		t.Fatalf("bool true col = %T(%v), want true", gotRow[5], gotRow[5])
	}
	if b, ok := gotRow[6].(bool); !ok || b {
		t.Fatalf("bool false col = %T(%v), want false", gotRow[6], gotRow[6])
	}
	if s, ok := gotRow[7].(string); !ok || s != "NULL" {
		t.Fatalf("literal NULL text = %T(%v), want string \"NULL\"", gotRow[7], gotRow[7])
	}
	if gotRow[8] != nil {
		t.Fatalf("SQL NULL = %T(%v), want nil", gotRow[8], gotRow[8])
	}
	if binMap, ok := gotRow[9].(map[string]any); !ok || binMap["$bin"] != "AQID" {
		t.Fatalf("binary cell = %#v, want $bin map", gotRow[9])
	}

	// JSONL duplicate column deduplication.
	dupCols := []ColumnMeta{
		{Name: "id", Label: "id", Kind: "int"},
		{Name: "id", Label: "id", Kind: "int"},
		{Name: "id_2", Label: "id_2", Kind: "text"},
		{Name: "id", Label: "id", Kind: "int"},
	}
	var jsonlBuf bytes.Buffer
	jlf := &jsonlExportFormatter{w: &jsonlBuf}
	if err := jlf.WriteHeader(dupCols); err != nil {
		t.Fatalf("jsonl WriteHeader: %v", err)
	}
	if err := jlf.WriteRow(dupCols, []any{"1", "2", "explicit", "3"}); err != nil {
		t.Fatalf("jsonl WriteRow: %v", err)
	}
	var lineObj map[string]any
	jlDec := json.NewDecoder(&jsonlBuf)
	jlDec.UseNumber()
	if err := jlDec.Decode(&lineObj); err != nil {
		t.Fatalf("decode jsonl line: %v", err)
	}
	if len(lineObj) != 4 {
		t.Fatalf("jsonl dedup lost columns: %+v", lineObj)
	}
	if lineObj["id"] != json.Number("1") || lineObj["id_2"] != json.Number("2") || lineObj["id_2_2"] != "explicit" || lineObj["id_3"] != json.Number("3") {
		t.Fatalf("unexpected jsonl dedup keys/values: %+v", lineObj)
	}
}

func TestNTLVBindParamNormalizationAndProtocolFailedIndex(t *testing.T) {
	one := int64(1)
	args := BuildPluginArgs(ActionParams{
		Action: "exec",
		SQL:    "UPDATE t SET a=?, b=?, c=?, d=?, e=?",
		Params: []BindParam{
			{Kind: "int", Value: json.Number("42")},
			{Kind: "int", Value: json.Number("9007199254740993")},
			{Kind: "decimal", Value: json.Number("12345678901234567890.12345")},
			{Kind: "float", Value: float64(3.14159)},
			{Kind: "int", Value: uint64(math.MaxUint64)},
		},
		Statements: []string{"INSERT INTO t VALUES (1)", "DELETE FROM t WHERE id = 2"},
		StatementBounds: []AffBounds{
			{MinAff: &one, MaxAff: &one},
			{MinAff: &one, MaxAff: &one},
		},
		Atomic: true,
	})
	raw, err := ntlv.Encode(args)
	if err != nil {
		t.Fatalf("ntlv.Encode failed on normalized bind params and st_bounds: %v", err)
	}
	decoded, err := ntlv.DecodeMap(raw)
	if err != nil {
		t.Fatalf("ntlv.DecodeMap failed: %v", err)
	}
	bounds, ok := decoded["st_bounds"].([]any)
	if !ok || len(bounds) != 2 {
		t.Fatalf("decoded st_bounds = %#v, want len 2", decoded["st_bounds"])
	}

	// DecodePluginResponse preserves real failed_index and keeps nil when absent.
	_, errWithIdx := DecodePluginResponse(map[string]any{
		"ok":            "0",
		"error_code":    "constraint_violation",
		"error_message": "duplicate key",
		"failed_index":  int64(2),
	})
	dbErr, ok := errors.AsType[*Error](errWithIdx)
	if !ok || dbErr.FailedIndex == nil || *dbErr.FailedIndex != 2 {
		t.Fatalf("DecodePluginResponse failed_index = %+v, want 2", dbErr)
	}

	_, errWithoutIdx := DecodePluginResponse(map[string]any{
		"ok":            "0",
		"error_code":    "constraint_violation",
		"error_message": "duplicate key",
	})
	dbErrNoIdx, ok := errors.AsType[*Error](errWithoutIdx)
	if !ok || dbErrNoIdx.FailedIndex != nil {
		t.Fatalf("DecodePluginResponse without failed_index = %+v, want nil FailedIndex", dbErrNoIdx)
	}
}

func TestHistoryPreviewMultiStatementAndFilenameLimit(t *testing.T) {
	bigVal := strings.Repeat("X", 2048)
	rows := make([][]any, 100)
	for i := range rows {
		rows[i] = []any{fmt.Sprintf("%d", i), bigVal}
	}
	res := &QueryResult{
		Kind: "batch",
		Results: []StatementResult{
			{Index: 0, Kind: "rows", Columns: []ColumnMeta{{Name: "id"}, {Name: "val"}}, Rows: rows, RowCount: len(rows)},
			{Index: 1, Kind: "rows", Columns: []ColumnMeta{{Name: "id"}, {Name: "val"}}, Rows: rows, RowCount: len(rows)},
		},
	}
	raw := BuildResultPreviewJSON(res)
	if len(raw) == 0 || len(raw) > store.MaxDatabasePreviewBytes {
		t.Fatalf("BuildResultPreviewJSON len = %d, want (0, %d]", len(raw), store.MaxDatabasePreviewBytes)
	}
	var preview struct {
		Truncated bool              `json:"truncated"`
		Results   []StatementResult `json:"results"`
	}
	if err := json.Unmarshal(raw, &preview); err != nil {
		t.Fatalf("unmarshal preview: %v", err)
	}
	if len(preview.Results) != 2 || !preview.Truncated {
		t.Fatalf("multi-statement preview lost results or truncated flag: len=%d truncated=%v", len(preview.Results), preview.Truncated)
	}
	if len(preview.Results[0].Rows) == 0 || len(preview.Results[1].Rows) == 0 {
		t.Fatalf("expected non-empty trimmed sub-results: %d, %d", len(preview.Results[0].Rows), len(preview.Results[1].Rows))
	}
	// Original res.Results must not be mutated.
	if len(res.Results[0].Rows) != 100 {
		t.Fatalf("original res.Results[0].Rows mutated to %d", len(res.Results[0].Rows))
	}

	// Long UTF-8 filename truncation preserves valid UTF-8 and caps byte length.
	longName := strings.Repeat("数据库表", 40)
	sanitized := sanitizeExportFileName(longName)
	if len(sanitized) > maxExportFileNameSegmentBytes || !utf8.ValidString(sanitized) {
		t.Fatalf("sanitizeExportFileName(%q) = %q (len=%d, valid=%v)", longName, sanitized, len(sanitized), utf8.ValidString(sanitized))
	}
}

func TestSQLiteBusyTimeoutUsesMaxTimeout(t *testing.T) {
	cfg := ConnectionConfig{
		Name:             "sq-timeout",
		Engine:           EngineSQLite,
		Path:             "/tmp/test.sqlite",
		ConnectTimeoutMS: 4000,
		QueryTimeoutMS:   22000,
	}
	for _, rt := range []string{"php", "java", "dotnet", "asp"} {
		spec, err := BuildConnectionSpec(rt, cfg)
		if err != nil {
			t.Fatalf("BuildConnectionSpec(%s): %v", rt, err)
		}
		found := false
		for _, stmt := range spec.After {
			if stmt == "PRAGMA busy_timeout = 22000" {
				found = true
			}
		}
		if !found {
			t.Errorf("runtime %s After = %v, want PRAGMA busy_timeout = 22000", rt, spec.After)
		}
		if rt == "java" && spec.Props["busy_timeout"] != "22000" {
			t.Errorf("java busy_timeout prop = %q, want 22000", spec.Props["busy_timeout"])
		}
	}
}

func TestBuildMutationPlanRejectsCrossTableAndSchema(t *testing.T) {
	_, err := BuildMutationPlan("java", EnginePostgreSQL, "public", "users", []MutateOperation{
		{Op: "insert", Schema: "public", Table: "users", Values: map[string]any{"id": 1}},
		{Op: "insert", Schema: "public", Table: "orders", Values: map[string]any{"id": 2}},
	})
	if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
		t.Fatalf("cross-table mutate err = %v, want invalid_argument", err)
	}

	_, err = BuildMutationPlan("java", EnginePostgreSQL, "public", "users", []MutateOperation{
		{Op: "insert", Schema: "analytics", Table: "users", Values: map[string]any{"id": 1}},
	})
	if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeInvalidArgument {
		t.Fatalf("cross-schema mutate err = %v, want invalid_argument", err)
	}
}

// realSQLitePluginHarness executes SQL statements against an actual local SQLite database
// (real database/sql driver, no mocks) to verify control-plane session, savepoint, rollback,
// catalog, and export state machines end-to-end.
type realSQLitePluginHarness struct {
	mu                 sync.Mutex
	db                 *sql.DB
	tx                 *sql.Tx
	sidSeq             int
	activeSID          string
	txState            string
	executedSQL        []string
	executedActions    []string
	failSavepoint      bool
	failRollback       bool
	failOnSQLSubstring string
	failWithErrorCode  string
	blockQueryCh       chan struct{}
	queryEnteredCh     chan struct{}
	queryDelay         time.Duration
	budgetMaxRowsPage  int
	zeroProgressOnce   bool
	lastQueryDB        string
	lastQuerySchema    string
}

func newRealSQLitePluginHarness(t *testing.T) *realSQLitePluginHarness {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "harness.sqlite")
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`
		CREATE TABLE users (
			id INTEGER PRIMARY KEY,
			email TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL
		);
		INSERT INTO users (id, email, name) VALUES (1, 'a@lab.local', 'Alice'), (2, 'b@lab.local', 'Bob');
	`)
	if err != nil {
		t.Fatalf("seed harness db: %v", err)
	}
	return &realSQLitePluginHarness{db: db, txState: "none"}
}

func (h *realSQLitePluginHarness) siteContext(siteID, runtime string) *SiteContext {
	return &SiteContext{
		SiteID:    siteID,
		Runtime:   runtime,
		VariantID: runtime + "-test",
		PluginVer: PluginVer,
		Invoke: func(ctx context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act := ntlv.ScalarString(args["a"])
			sqlText := ntlv.ScalarString(args["q"])

			h.mu.Lock()
			h.executedActions = append(h.executedActions, act)
			if sqlText != "" {
				h.executedSQL = append(h.executedSQL, sqlText)
			}
			if cMap, ok := args["c"].(map[string]any); ok {
				h.lastQueryDB = ntlv.ScalarString(cMap["database"])
				h.lastQuerySchema = ntlv.ScalarString(cMap["schema"])
			}
			bq := h.blockQueryCh
			qe := h.queryEnteredCh
			delay := h.queryDelay
			failSP := h.failSavepoint
			failRB := h.failRollback
			failSub := h.failOnSQLSubstring
			failCode := h.failWithErrorCode
			budgetCap := h.budgetMaxRowsPage
			zeroProg := h.zeroProgressOnce
			h.mu.Unlock()

			if act == "query" && qe != nil {
				select {
				case <-qe:
				default:
					close(qe)
				}
			}
			if act == "query" && bq != nil {
				select {
				case <-bq:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			if act == "query" && delay > 0 {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}

			if failSub != "" && strings.Contains(sqlText, failSub) {
				code := failCode
				if code == "" {
					code = CodeConnectionLost
				}
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data: map[string]any{
						"ok":            "0",
						"error_code":    code,
						"error_message": "injected error for " + failSub,
					},
				}, nil
			}

			switch act {
			case "open":
				h.mu.Lock()
				h.sidSeq++
				sid := fmt.Sprintf("rsid-%d", h.sidSeq)
				h.activeSID = sid
				h.txState = "none"
				h.mu.Unlock()
				rj, _ := json.Marshal(map[string]any{
					"kind": "ok",
					"server": map[string]any{
						"product": "SQLite",
						"version": "3.46.0",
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
					},
				})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": sid, "rj": rj},
				}, nil

			case "close":
				h.mu.Lock()
				if h.tx != nil {
					_ = h.tx.Rollback()
					h.tx = nil
					h.txState = "none"
				}
				h.mu.Unlock()
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "rj": rj},
				}, nil

			case "cancel":
				rj, _ := json.Marshal(map[string]any{"kind": "ok"})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "rj": rj},
				}, nil

			case "tx":
				op := ntlv.ScalarString(args["op"])
				h.mu.Lock()
				defer h.mu.Unlock()
				switch op {
				case "begin":
					tx, err := h.db.BeginTx(ctx, nil)
					if err != nil {
						return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeExecFailed, "error_message": err.Error()}}, nil
					}
					h.tx = tx
					h.txState = "active"
				case "commit":
					if h.tx != nil {
						if err := h.tx.Commit(); err != nil {
							return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeExecFailed, "error_message": err.Error()}}, nil
						}
						h.tx = nil
					}
					h.txState = "none"
				case "rollback":
					if failRB {
						return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeConnectionLost, "error_message": "rollback connection lost"}}, nil
					}
					if h.tx != nil {
						_ = h.tx.Rollback()
						h.tx = nil
					}
					h.txState = "none"
				}
				rj, _ := json.Marshal(map[string]any{
					"kind":    "ok",
					"session": map[string]any{"transaction": h.txState},
				})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": h.activeSID, "rj": rj},
				}, nil

			case "exec":
				if failSP && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlText)), "SAVEPOINT") {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{1},
						BootInstanceID: "boot-1",
						Data:           map[string]any{"ok": "0", "error_code": CodeCapabilityUnsupported, "error_message": "savepoint unavailable"},
					}, nil
				}
				if failRB && strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlText)), "ROLLBACK TO SAVEPOINT") {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{1},
						BootInstanceID: "boot-1",
						Data:           map[string]any{"ok": "0", "error_code": CodeConnectionLost, "error_message": "savepoint rollback failed"},
					}, nil
				}
				// Batch exec path (supports both stateful sessions with optional active tx savepoint and stateless mode)
				if stList, ok := args["st"].([]any); ok && len(stList) > 0 {
					isStateful := ntlv.ScalarString(args["sid"]) != ""
					h.mu.Lock()
					curTx := h.tx
					h.mu.Unlock()

					var (
						execTx   *sql.Tx
						tempTx   *sql.Tx
						usedSP   bool
						beginErr error
					)
					if isStateful && curTx != nil {
						if failSP {
							return &InvokeResponse{
								EndpointID:     [envelope.EndpointIDSize]byte{1},
								BootInstanceID: "boot-1",
								Data:           map[string]any{"ok": "0", "error_code": CodeCapabilityUnsupported, "error_message": "savepoint unavailable"},
							}, nil
						}
						if _, spErr := curTx.ExecContext(ctx, "SAVEPOINT sp_batch"); spErr != nil {
							return &InvokeResponse{
								EndpointID:     [envelope.EndpointIDSize]byte{1},
								BootInstanceID: "boot-1",
								Data:           map[string]any{"ok": "0", "error_code": CodeCapabilityUnsupported, "error_message": spErr.Error()},
							}, nil
						}
						execTx = curTx
						usedSP = true
					} else {
						tempTx, beginErr = h.db.BeginTx(ctx, nil)
						if beginErr != nil {
							return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeExecFailed, "error_message": beginErr.Error()}}, nil
						}
						execTx = tempTx
					}

					rollbackBatch := func() {
						if usedSP {
							_, _ = execTx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT sp_batch")
							_, _ = execTx.ExecContext(ctx, "RELEASE SAVEPOINT sp_batch")
						} else if tempTx != nil {
							_ = tempTx.Rollback()
						}
					}

					stBounds, _ := args["st_bounds"].([]any)
					var totalAff int64
					results := make([]StatementResult, 0, len(stList))
					for idx, rawStmt := range stList {
						res, eErr := execTx.ExecContext(ctx, ntlv.ScalarString(rawStmt))
						if eErr != nil {
							rollbackBatch()
							return &InvokeResponse{
								EndpointID:     [envelope.EndpointIDSize]byte{1},
								BootInstanceID: "boot-1",
								Data: map[string]any{
									"ok":            "0",
									"error_code":    ClassifyError("", eErr.Error(), "", "").Code,
									"error_message": eErr.Error(),
									"failed_index":  idx,
								},
							}, nil
						}
						aff, _ := res.RowsAffected()
						if idx < len(stBounds) {
							if bm, ok := stBounds[idx].(map[string]any); ok {
								if minVal, ok := asInt(bm["min_aff"]); ok && aff < int64(minVal) {
									rollbackBatch()
									return &InvokeResponse{
										EndpointID:     [envelope.EndpointIDSize]byte{1},
										BootInstanceID: "boot-1",
										Data: map[string]any{
											"ok":            "0",
											"error_code":    CodeConstraintViolation,
											"error_message": fmt.Sprintf("statement #%d affected rows %d below min_aff %d", idx, aff, minVal),
											"failed_index":  idx,
										},
									}, nil
								}
								if maxVal, ok := asInt(bm["max_aff"]); ok && aff > int64(maxVal) {
									rollbackBatch()
									return &InvokeResponse{
										EndpointID:     [envelope.EndpointIDSize]byte{1},
										BootInstanceID: "boot-1",
										Data: map[string]any{
											"ok":            "0",
											"error_code":    CodeConstraintViolation,
											"error_message": fmt.Sprintf("statement #%d affected rows %d above max_aff %d", idx, aff, maxVal),
											"failed_index":  idx,
										},
									}, nil
								}
							}
						}
						totalAff += aff
						results = append(results, StatementResult{
							Index:        idx,
							Kind:         "update",
							AffectedRows: aff,
						})
					}
					if usedSP {
						if _, relErr := execTx.ExecContext(ctx, "RELEASE SAVEPOINT sp_batch"); relErr != nil {
							return &InvokeResponse{
								EndpointID:     [envelope.EndpointIDSize]byte{1},
								BootInstanceID: "boot-1",
								Data:           map[string]any{"ok": "0", "error_code": CodeExecFailed, "error_message": relErr.Error()},
							}, nil
						}
					} else if tempTx != nil {
						if err := tempTx.Commit(); err != nil {
							return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeExecFailed, "error_message": err.Error()}}, nil
						}
					}
					rj, _ := json.Marshal(map[string]any{"kind": "batch", "affected_rows": totalAff, "results": results})
					if isStateful {
						return &InvokeResponse{
							EndpointID:     [envelope.EndpointIDSize]byte{1},
							BootInstanceID: "boot-1",
							Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": h.activeSID, "rj": rj},
						}, nil
					}
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}

				var bindVals []any
				if pList, ok := args["p"].([]any); ok {
					for _, item := range pList {
						if pm, ok := item.(map[string]any); ok {
							bindVals = append(bindVals, pm["v"])
						}
					}
				}
				h.mu.Lock()
				curTx := h.tx
				h.mu.Unlock()
				var (
					res  sql.Result
					eErr error
				)
				if curTx != nil {
					res, eErr = curTx.ExecContext(ctx, sqlText, bindVals...)
				} else {
					res, eErr = h.db.ExecContext(ctx, sqlText, bindVals...)
				}
				if eErr != nil {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{1},
						BootInstanceID: "boot-1",
						Data: map[string]any{
							"ok":            "0",
							"error_code":    ClassifyError("", eErr.Error(), "", "").Code,
							"error_message": eErr.Error(),
						},
					}, nil
				}
				aff, _ := res.RowsAffected()
				rj, _ := json.Marshal(map[string]any{"kind": "update", "affected_rows": aff})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": h.activeSID, "rj": rj},
				}, nil

			case "query":
				if zeroProg {
					rj, _ := json.Marshal(map[string]any{
						"kind":             "rows",
						"columns":          []ColumnMeta{{Name: "id", Label: "id", Kind: "int"}},
						"rows":             [][]any{},
						"row_count":        0,
						"has_more":         true,
						"budget_exhausted": true,
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}
				h.mu.Lock()
				curTx := h.tx
				h.mu.Unlock()
				var (
					sqlRows *sql.Rows
					qErr    error
				)
				if curTx != nil {
					sqlRows, qErr = curTx.QueryContext(ctx, sqlText)
				} else {
					sqlRows, qErr = h.db.QueryContext(ctx, sqlText)
				}
				if qErr != nil {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{1},
						BootInstanceID: "boot-1",
						Data: map[string]any{
							"ok":            "0",
							"error_code":    ClassifyError("", qErr.Error(), "", "").Code,
							"error_message": qErr.Error(),
						},
					}, nil
				}
				defer sqlRows.Close()
				colNames, _ := sqlRows.Columns()
				cols := make([]ColumnMeta, len(colNames))
				for i, c := range colNames {
					cols[i] = ColumnMeta{Name: c, Label: c, Kind: "text"}
				}
				var outRows [][]any
				hasMore := false
				budgetExhausted := false
				for sqlRows.Next() {
					if budgetCap > 0 && len(outRows) >= budgetCap {
						hasMore = true
						budgetExhausted = true
						break
					}
					vals := make([]any, len(colNames))
					ptrs := make([]any, len(colNames))
					for i := range vals {
						ptrs[i] = &vals[i]
					}
					_ = sqlRows.Scan(ptrs...)
					row := make([]any, len(colNames))
					for i, v := range vals {
						if b, ok := v.([]byte); ok {
							row[i] = string(b)
						} else if v != nil {
							row[i] = fmt.Sprint(v)
						}
					}
					outRows = append(outRows, row)
				}
				if err := sqlRows.Err(); err != nil {
					return &InvokeResponse{
						EndpointID:     [envelope.EndpointIDSize]byte{1},
						BootInstanceID: "boot-1",
						Data: map[string]any{
							"ok":            "0",
							"error_code":    CodeExecFailed,
							"error_message": err.Error(),
						},
					}, nil
				}
				rj, _ := json.Marshal(map[string]any{
					"kind":             "rows",
					"columns":          cols,
					"rows":             outRows,
					"row_count":        len(outRows),
					"has_more":         hasMore,
					"budget_exhausted": budgetExhausted,
				})
				return &InvokeResponse{
					EndpointID:     [envelope.EndpointIDSize]byte{1},
					BootInstanceID: "boot-1",
					Data:           map[string]any{"ok": "1", "mode": "stateful", "sid": h.activeSID, "rj": rj},
				}, nil
			}
			return &InvokeResponse{Data: map[string]any{"ok": "0", "error_code": CodeInvalidArgument, "error_message": "unsupported " + act}}, nil
		},
	}
}

func TestSessionOwnershipContextConcurrencySavepointAndEviction(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	siteID := "site-reg-1"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Reg Test",
		Runtime:       "java",
		PSKHex:        strings.Repeat("33", 32),
		CredentialRef: "key-reg",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	mgr.sessionExecWaitTimeout = 500 * time.Millisecond
	defer mgr.Close()

	connA, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "pg-a",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "noonelab",
		Schema:   "public",
	})
	if err != nil {
		t.Fatalf("CreateConnection A: %v", err)
	}
	connB, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "pg-b",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "otherdb",
	})
	if err != nil {
		t.Fatalf("CreateConnection B: %v", err)
	}

	h := newRealSQLitePluginHarness(t)
	siteCtx := h.siteContext(siteID, "java")

	// 1. OpenSession applies optional database/schema override and binds ownership.
	sessRes, err := mgr.OpenSession(ctx, siteCtx, connA, false, OpenSessionOptions{
		Database: "noonelab_alt",
		Schema:   "analytics",
	})
	if err != nil || sessRes.Session == nil || sessRes.Session.Database != "noonelab_alt" || sessRes.Session.Schema != "analytics" {
		t.Fatalf("OpenSession override = %+v err=%v", sessRes, err)
	}

	// Cross-connection session reuse must be rejected.
	if _, err := mgr.Query(ctx, siteCtx, connB, QueryRequest{SessionID: sessRes.SessionID, SQL: "SELECT 1", SkipHistory: true}); err == nil {
		t.Fatal("expected error reusing connA session on connB")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeSessionNotFound {
		t.Fatalf("cross-conn err = %v, want session_not_found", err)
	}

	// Cross-database stateful request must be rejected instead of silently dropping req.Database.
	if _, err := mgr.Query(ctx, siteCtx, connA, QueryRequest{SessionID: sessRes.SessionID, Database: "noonelab", SQL: "SELECT 1", SkipHistory: true}); err == nil {
		t.Fatal("expected error executing against mismatched database on stateful session")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("cross-db err = %v, want transaction_state_error", err)
	}

	// Matching database succeeds.
	if qr, err := mgr.Query(ctx, siteCtx, connA, QueryRequest{SessionID: sessRes.SessionID, Database: "noonelab_alt", SQL: "SELECT id FROM users", SkipHistory: true}); err != nil || qr.RowCount != 2 {
		t.Fatalf("matching db query = %+v err=%v", qr, err)
	}

	// 2. Concurrent requests on the same stateful session serialize instead of immediately 409-ing.
	h.mu.Lock()
	h.queryDelay = 60 * time.Millisecond
	h.mu.Unlock()
	var wg sync.WaitGroup
	var errCount atomic.Int32
	for range 4 {
		wg.Go(func() {
			if _, qErr := mgr.Query(ctx, siteCtx, connA, QueryRequest{SessionID: sessRes.SessionID, SQL: "SELECT id FROM users", SkipHistory: true}); qErr != nil {
				errCount.Add(1)
			}
		})
	}
	wg.Wait()
	h.mu.Lock()
	h.queryDelay = 0
	h.mu.Unlock()
	if errCount.Load() != 0 {
		t.Fatalf("serialized concurrent queries had %d errors, want 0", errCount.Load())
	}

	// 3. Transaction: reject duplicate begin, separate TxReadOnly from connection ReadOnly.
	txState, err := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin", ReadOnly: true})
	if err != nil || txState.Transaction != "active" || !txState.ReadOnly {
		t.Fatalf("begin ro tx = %+v err=%v", txState, err)
	}
	if _, dupErr := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); dupErr == nil {
		t.Fatal("duplicate begin expected transaction_state_error")
	} else if dbErr, ok := errors.AsType[*Error](dupErr); !ok || dbErr.Code != CodeTransactionStateError {
		t.Fatalf("duplicate begin err = %v, want transaction_state_error", dupErr)
	}
	txAfterCommit, err := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "commit"})
	if err != nil || txAfterCommit.Transaction != "none" || txAfterCommit.ReadOnly {
		t.Fatalf("after commit ro tx = %+v err=%v, want ReadOnly=false", txAfterCommit, err)
	}

	// 4. MutateRows inside active interactive transaction uses SAVEPOINT and rolls back partial writes on failure.
	if _, err := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); err != nil {
		t.Fatalf("begin tx for savepoint test: %v", err)
	}
	mutRes, mutErr := mgr.MutateRows(ctx, siteCtx, connA, MutateRequest{
		SessionID: sessRes.SessionID,
		Table:     "users",
		Operations: []MutateOperation{
			{Op: "insert", Values: map[string]any{"id": 10, "email": "c@lab.local", "name": "Carol"}},
			{Op: "insert", Values: map[string]any{"id": 11, "email": "a@lab.local", "name": "DupEmail"}},
		},
	})
	if mutErr == nil || mutRes == nil || mutRes.Applied != 0 || mutRes.AffectedRows != 0 || mutRes.FailedIndex == nil || *mutRes.FailedIndex != 1 {
		t.Fatalf("savepoint rollback mutate = %+v err=%v, want Applied=0 AffectedRows=0 FailedIndex=1", mutRes, mutErr)
	}
	// Commit outer transaction and verify row 10 was rolled back by the savepoint!
	if _, err := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "commit"}); err != nil {
		t.Fatalf("commit outer tx: %v", err)
	}
	checkQR, err := mgr.Query(ctx, siteCtx, connA, QueryRequest{SessionID: sessRes.SessionID, SQL: "SELECT id FROM users WHERE id = 10", SkipHistory: true})
	if err != nil || checkQR.RowCount != 0 {
		t.Fatalf("row 10 leaked past savepoint rollback: %+v err=%v", checkQR, err)
	}

	// Savepoint creation failure must refuse write immediately without executing any op.
	if _, err := mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "begin"}); err != nil {
		t.Fatalf("begin tx for savepoint fail test: %v", err)
	}
	h.mu.Lock()
	h.failSavepoint = true
	h.mu.Unlock()
	if _, spErr := mgr.MutateRows(ctx, siteCtx, connA, MutateRequest{
		SessionID:  sessRes.SessionID,
		Table:      "users",
		Operations: []MutateOperation{{Op: "insert", Values: map[string]any{"id": 12, "email": "d@lab.local", "name": "Dave"}}},
	}); spErr == nil {
		t.Fatal("expected error when SAVEPOINT creation fails")
	}
	h.mu.Lock()
	h.failSavepoint = false
	h.mu.Unlock()
	_, _ = mgr.Transaction(ctx, siteCtx, connA, TransactionRequest{SessionID: sessRes.SessionID, Op: "rollback"})
	checkQR2, _ := mgr.Query(ctx, siteCtx, connA, QueryRequest{SessionID: sessRes.SessionID, SQL: "SELECT id FROM users WHERE id = 12", SkipHistory: true})
	if checkQR2 == nil || checkQR2.RowCount != 0 {
		t.Fatalf("row 12 must not have been written when SAVEPOINT failed: %+v", checkQR2)
	}

	// 5. UpdateConnection closes existing sessions immediately.
	updatedCfg := connA.ConnectionConfig
	updatedCfg.Database = "new_default_db"
	updatedConn, err := mgr.UpdateConnection(ctx, siteID, connA.ID, updatedCfg)
	if err != nil {
		t.Fatalf("UpdateConnection: %v", err)
	}
	if _, err := mgr.Query(ctx, siteCtx, updatedConn, QueryRequest{SessionID: sessRes.SessionID, SQL: "SELECT 1", SkipHistory: true}); err == nil {
		t.Fatal("expected old session to be closed after UpdateConnection")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeSessionNotFound {
		t.Fatalf("post-update err = %v, want session_not_found", err)
	}

	// 6. connection_lost evicts dead session from Manager.sessions, and LoadCatalog does NOT wrap it as capability_unsupported.
	sess2, err := mgr.OpenSession(ctx, siteCtx, updatedConn, false)
	if err != nil {
		t.Fatalf("OpenSession 2: %v", err)
	}
	h.mu.Lock()
	h.failOnSQLSubstring = "information_schema"
	h.failWithErrorCode = CodeConnectionLost
	h.mu.Unlock()
	_, catErr := mgr.LoadCatalog(ctx, siteCtx, updatedConn, CatalogRequest{
		SessionID: sess2.SessionID,
		Action:    "objects",
		Refresh:   true,
	})
	h.mu.Lock()
	h.failOnSQLSubstring = ""
	h.mu.Unlock()
	if dbErr, ok := errors.AsType[*Error](catErr); !ok || dbErr.Code != CodeConnectionLost {
		t.Fatalf("LoadCatalog on connection_lost = %v, want connection_lost (never capability_unsupported)", catErr)
	}
	if mgr.getSession(sess2.SessionID) != nil {
		t.Fatal("session was not evicted after connection_lost")
	}

	// 7. Context cancellation while waiting on remote query sends remote cancel before releasing lock.
	sess3, err := mgr.OpenSession(ctx, siteCtx, updatedConn, false)
	if err != nil {
		t.Fatalf("OpenSession 3: %v", err)
	}
	h.mu.Lock()
	h.executedActions = nil
	h.blockQueryCh = make(chan struct{})
	h.queryEnteredCh = make(chan struct{})
	h.mu.Unlock()

	cancelCtx, cancelFn := context.WithCancel(ctx)
	doneCh := make(chan error, 1)
	go func() {
		_, qErr := mgr.Query(cancelCtx, siteCtx, updatedConn, QueryRequest{SessionID: sess3.SessionID, SQL: "SELECT 1", SkipHistory: true})
		doneCh <- qErr
	}()
	<-h.queryEnteredCh
	cancelFn()
	if qErr := <-doneCh; qErr == nil {
		t.Fatal("expected error from cancelled query")
	}
	close(h.blockQueryCh)

	h.mu.Lock()
	sawCancel := slices.Contains(h.executedActions, "cancel")
	h.mu.Unlock()
	if !sawCancel {
		t.Fatalf("expected best-effort remote cancel on ctx cancellation, actions=%v", h.executedActions)
	}
}

func TestExportPaginationBudgetZeroProgressCancelAndAtomicPartial(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	siteID := "site-exp-1"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Export Test",
		Runtime:       "php",
		PSKHex:        strings.Repeat("44", 32),
		CredentialRef: "key-exp",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	defer mgr.Close()

	conn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:     "pg-exp",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "defaultdb",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	h := newRealSQLitePluginHarness(t)
	// Seed 7 rows total.
	for i := 3; i <= 7; i++ {
		_, _ = h.db.Exec(`INSERT INTO users (id, email, name) VALUES (?, ?, ?)`, i, fmt.Sprintf("u%d@lab.local", i), fmt.Sprintf("User%d", i))
	}
	siteCtx := h.siteContext(siteID, "php")

	// 1. Budget-truncated stateless export (pageSize=5, budget returns 2 rows/page with has_more=true) must export ALL 7 rows
	// and pass TableRef.Database & TableRef.Schema to QueryRequest.
	h.mu.Lock()
	h.budgetMaxRowsPage = 2
	h.mu.Unlock()
	job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "jsonl",
		TableRef:     &ExportTableRef{Database: "altdb", Schema: "", Table: "users", OrderCols: []string{"id"}},
		Options:      &ExportOptions{PageSize: 5},
	})
	if err != nil {
		t.Fatalf("StartExport(budget): %v", err)
	}
	final := waitForExportTerminal(t, mgr, siteID, job.ID)
	if final.Status != "succeeded" || final.RowsWritten != 7 {
		t.Fatalf("budget-truncated export = %+v, want succeeded with 7 rows", final)
	}
	if h.lastQueryDB != "altdb" {
		t.Fatalf("export did not pass TableRef.Database: got %q, want altdb", h.lastQueryDB)
	}

	// 2. Zero-progress page (0 rows with has_more=true) fails cleanly with CodeResultTooLarge instead of looping forever.
	h.mu.Lock()
	h.budgetMaxRowsPage = 0
	h.zeroProgressOnce = true
	h.mu.Unlock()
	zpJob, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		TableRef:     &ExportTableRef{Table: "users"},
	})
	if err != nil {
		t.Fatalf("StartExport(zero-progress): %v", err)
	}
	zpFinal := waitForExportTerminal(t, mgr, siteID, zpJob.ID)
	if zpFinal.Status != "failed" || zpFinal.ErrorCode != CodeResultTooLarge {
		t.Fatalf("zero-progress export = %+v, want failed/result_too_large", zpFinal)
	}
	if _, statErr := os.Stat(zpFinal.ArtifactPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed export left artifact on disk: %v", statErr)
	}

	// 3. Cancelling running export leaves NO 0-byte artifact file on disk, and queued jobs are properly cancelled on CancelExportsForConnection.
	h.mu.Lock()
	h.zeroProgressOnce = false
	h.blockQueryCh = make(chan struct{})
	h.queryEnteredCh = make(chan struct{})
	h.mu.Unlock()

	runJob, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "json",
		TableRef:     &ExportTableRef{Table: "users"},
	})
	if err != nil {
		t.Fatalf("StartExport(running): %v", err)
	}
	<-h.queryEnteredCh

	queuedJob, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
		ConnectionID: conn.ID,
		Format:       "csv",
		TableRef:     &ExportTableRef{Table: "users"},
	})
	if err != nil {
		t.Fatalf("StartExport(queued): %v", err)
	}

	mgr.CancelExportsForConnection(siteID, conn.ID)
	close(h.blockQueryCh)

	runFinal := waitForExportTerminal(t, mgr, siteID, runJob.ID)
	if runFinal.Status != "cancelled" {
		t.Fatalf("running job after CancelExportsForConnection = %+v, want cancelled", runFinal)
	}
	if _, statErr := os.Stat(runFinal.ArtifactPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancelled export left artifact file on disk: %v", statErr)
	}
	if _, statErr := os.Stat(runFinal.ArtifactPath + ".partial"); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("cancelled export left .partial file on disk: %v", statErr)
	}

	queuedFinal, err := mgr.GetExport(ctx, siteID, queuedJob.ID)
	if err != nil || queuedFinal.Status != "cancelled" {
		t.Fatalf("queued job after CancelExportsForConnection = %+v err=%v, want cancelled", queuedFinal, err)
	}
	mgr.mu.Lock()
	_, stillInMap := mgr.exports[queuedJob.ID]
	mgr.mu.Unlock()
	if stillInMap {
		t.Fatalf("cancelled queued job %s remained in m.exports", queuedJob.ID)
	}
}

func waitForExportTerminal(t *testing.T, mgr *Manager, siteID, jobID string) *ExportJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		st := mgr.exports[jobID]
		var doneCh <-chan struct{}
		if st != nil {
			doneCh = st.done
		}
		mgr.mu.Unlock()
		if doneCh != nil {
			// Wait for the export goroutine to finish closing and removing .partial files.
			select {
			case <-doneCh:
			case <-time.After(time.Until(deadline)):
				t.Fatalf("export job %s goroutine did not exit within 5s", jobID)
			}
		}

		j, err := mgr.GetExport(context.Background(), siteID, jobID)
		if err != nil {
			t.Fatalf("GetExport(%s): %v", jobID, err)
		}
		if isTerminalExportStatus(j.Status) {
			return j
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("export job %s did not reach terminal state within 5s", jobID)
	return nil
}
