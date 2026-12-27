package dbmanager

import (
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"noone/internal/comm/ntlv"
	_ "noone/internal/sqlitedb"
	"noone/internal/store"
)

func TestBuildKeysetQueryAllDialectsSingleAndComposite(t *testing.T) {
	singleKey := []ColumnMeta{{Name: "id", Kind: "int"}}
	compositeKey := []ColumnMeta{
		{Name: "tenant_id", Kind: "text"},
		{Name: "id", Kind: "int"},
	}
	tripleKey := []ColumnMeta{
		{Name: "region", Kind: "text"},
		{Name: "bucket", Kind: "int"},
		{Name: "seq", Kind: "int"},
	}

	t.Run("first_page_single_key_all_dialects", func(t *testing.T) {
		cases := []struct {
			name   string
			family string
			flavor string
			ref    *ExportTableRef
			limit  int
			want   string
		}{
			{
				name:   "mysql",
				family: FamilyMySQL,
				flavor: "mysql8",
				ref:    &ExportTableRef{Schema: "app", Table: "users"},
				limit:  1000,
				want:   "SELECT * FROM `app`.`users` ORDER BY `id` LIMIT 1000",
			},
			{
				name:   "postgresql",
				family: FamilyPostgreSQL,
				flavor: "postgresql",
				ref:    &ExportTableRef{Schema: "public", Table: "users"},
				limit:  1000,
				want:   `SELECT * FROM "public"."users" ORDER BY "id" LIMIT 1000`,
			},
			{
				name:   "sqlite",
				family: FamilySQLite,
				flavor: "sqlite",
				ref:    &ExportTableRef{Table: "users"},
				limit:  1000,
				want:   `SELECT * FROM "users" ORDER BY "id" LIMIT 1000`,
			},
			{
				name:   "sqlserver",
				family: FamilySQLServer,
				flavor: "sqlserver",
				ref:    &ExportTableRef{Schema: "dbo", Table: "users"},
				limit:  1000,
				want:   "SELECT TOP 1000 * FROM [dbo].[users] ORDER BY [id]",
			},
			{
				name:   "oracle11",
				family: FamilyOracle,
				flavor: "oracle11",
				ref:    &ExportTableRef{Schema: "HR", Table: "USERS"},
				limit:  1000,
				want:   `SELECT * FROM (SELECT * FROM "HR"."USERS" ORDER BY "id") WHERE ROWNUM <= 1000`,
			},
			{
				name:   "oracle19",
				family: FamilyOracle,
				flavor: "oracle19",
				ref:    &ExportTableRef{Schema: "HR", Table: "USERS"},
				limit:  1000,
				want:   `SELECT * FROM "HR"."USERS" ORDER BY "id" FETCH FIRST 1000 ROWS ONLY`,
			},
			{
				name:   "derby",
				family: FamilyPostgreSQL,
				flavor: "derby",
				ref:    &ExportTableRef{Schema: "APP", Table: "USERS"},
				limit:  500,
				want:   `SELECT * FROM "APP"."USERS" ORDER BY "id" FETCH FIRST 500 ROWS ONLY`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := BuildKeysetQuery(tc.family, tc.flavor, tc.ref, singleKey, nil, tc.limit)
				if err != nil {
					t.Fatalf("BuildKeysetQuery: %v", err)
				}
				if got != tc.want {
					t.Fatalf("BuildKeysetQuery(%s) =\n  %s\nwant:\n  %s", tc.name, got, tc.want)
				}
				if strings.Contains(strings.ToUpper(got), "OFFSET") {
					t.Fatalf("keyset query must not contain OFFSET: %s", got)
				}
			})
		}
	})

	t.Run("seek_single_key_with_where_all_dialects", func(t *testing.T) {
		cases := []struct {
			name   string
			family string
			flavor string
			ref    *ExportTableRef
			want   string
		}{
			{
				name:   "mysql",
				family: FamilyMySQL,
				flavor: "mysql8",
				ref:    &ExportTableRef{Table: "users", Where: "status = 'active' OR role = 'admin'"},
				want:   "SELECT * FROM `users` WHERE (status = 'active' OR role = 'admin') AND (`id` > 42) ORDER BY `id` LIMIT 1000",
			},
			{
				name:   "postgresql",
				family: FamilyPostgreSQL,
				flavor: "postgresql",
				ref:    &ExportTableRef{Table: "users", Where: "active = true"},
				want:   `SELECT * FROM "users" WHERE (active = true) AND ("id" > 42) ORDER BY "id" LIMIT 1000`,
			},
			{
				name:   "sqlite",
				family: FamilySQLite,
				flavor: "sqlite",
				ref:    &ExportTableRef{Table: "users", Where: "active = 1"},
				want:   `SELECT * FROM "users" WHERE (active = 1) AND ("id" > 42) ORDER BY "id" LIMIT 1000`,
			},
			{
				name:   "sqlserver",
				family: FamilySQLServer,
				flavor: "sqlserver",
				ref:    &ExportTableRef{Table: "users", Where: "active = 1"},
				want:   "SELECT TOP 1000 * FROM [users] WHERE (active = 1) AND ([id] > 42) ORDER BY [id]",
			},
			{
				name:   "oracle11",
				family: FamilyOracle,
				flavor: "oracle11",
				ref:    &ExportTableRef{Table: "USERS", Where: "ACTIVE = 1"},
				want:   `SELECT * FROM (SELECT * FROM "USERS" WHERE (ACTIVE = 1) AND ("id" > 42) ORDER BY "id") WHERE ROWNUM <= 1000`,
			},
			{
				name:   "oracle12",
				family: FamilyOracle,
				flavor: "oracle12",
				ref:    &ExportTableRef{Table: "USERS", Where: "ACTIVE = 1"},
				want:   `SELECT * FROM "USERS" WHERE (ACTIVE = 1) AND ("id" > 42) ORDER BY "id" FETCH FIRST 1000 ROWS ONLY`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := BuildKeysetQuery(tc.family, tc.flavor, tc.ref, singleKey, []any{"42"}, 0)
				if err != nil {
					t.Fatalf("BuildKeysetQuery: %v", err)
				}
				if got != tc.want {
					t.Fatalf("BuildKeysetQuery(%s) =\n  %s\nwant:\n  %s", tc.name, got, tc.want)
				}
			})
		}
	})

	t.Run("seek_composite_key_all_dialects", func(t *testing.T) {
		lastVals := []any{"o'brien\\x", "9007199254740993"}
		cases := []struct {
			name   string
			family string
			flavor string
			want   string
		}{
			{
				name:   "mysql",
				family: FamilyMySQL,
				flavor: "mysql8",
				want:   "SELECT * FROM `orders` WHERE (`tenant_id` > 'o''brien\\\\x') OR (`tenant_id` = 'o''brien\\\\x' AND `id` > 9007199254740993) ORDER BY `tenant_id`, `id` LIMIT 250",
			},
			{
				name:   "postgresql",
				family: FamilyPostgreSQL,
				flavor: "postgresql",
				want:   `SELECT * FROM "orders" WHERE ("tenant_id" > 'o''brien\x') OR ("tenant_id" = 'o''brien\x' AND "id" > 9007199254740993) ORDER BY "tenant_id", "id" LIMIT 250`,
			},
			{
				name:   "sqlite",
				family: FamilySQLite,
				flavor: "sqlite",
				want:   `SELECT * FROM "orders" WHERE ("tenant_id" > 'o''brien\x') OR ("tenant_id" = 'o''brien\x' AND "id" > 9007199254740993) ORDER BY "tenant_id", "id" LIMIT 250`,
			},
			{
				name:   "sqlserver",
				family: FamilySQLServer,
				flavor: "sqlserver",
				want:   `SELECT TOP 250 * FROM [orders] WHERE ([tenant_id] > N'o''brien\x') OR ([tenant_id] = N'o''brien\x' AND [id] > 9007199254740993) ORDER BY [tenant_id], [id]`,
			},
			{
				name:   "oracle11",
				family: FamilyOracle,
				flavor: "oracle11",
				want:   `SELECT * FROM (SELECT * FROM "orders" WHERE ("tenant_id" > 'o''brien\x') OR ("tenant_id" = 'o''brien\x' AND "id" > 9007199254740993) ORDER BY "tenant_id", "id") WHERE ROWNUM <= 250`,
			},
			{
				name:   "oracle19",
				family: FamilyOracle,
				flavor: "oracle19",
				want:   `SELECT * FROM "orders" WHERE ("tenant_id" > 'o''brien\x') OR ("tenant_id" = 'o''brien\x' AND "id" > 9007199254740993) ORDER BY "tenant_id", "id" FETCH FIRST 250 ROWS ONLY`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got, err := BuildKeysetQuery(tc.family, tc.flavor, &ExportTableRef{Table: "orders"}, compositeKey, lastVals, 250)
				if err != nil {
					t.Fatalf("BuildKeysetQuery: %v", err)
				}
				if got != tc.want {
					t.Fatalf("BuildKeysetQuery(%s) =\n  %s\nwant:\n  %s", tc.name, got, tc.want)
				}
			})
		}
	})

	t.Run("seek_three_column_composite_key", func(t *testing.T) {
		got, err := BuildKeysetQuery(FamilyPostgreSQL, "postgresql", &ExportTableRef{Table: "events"}, tripleKey, []any{"us", 3, 99}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery: %v", err)
		}
		want := `SELECT * FROM "events" WHERE ("region" > 'us') OR ("region" = 'us' AND "bucket" > 3) OR ("region" = 'us' AND "bucket" = 3 AND "seq" > 99) ORDER BY "region", "bucket", "seq" LIMIT 100`
		if got != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", got, want)
		}
	})

	t.Run("rejects_null_truncated_and_invalid_values", func(t *testing.T) {
		ref := &ExportTableRef{Table: "items"}
		if _, err := BuildKeysetQuery(FamilyPostgreSQL, "postgresql", ref, singleKey, []any{nil}, 100); err == nil {
			t.Fatal("expected error for nil key value")
		}
		if _, err := BuildKeysetQuery(FamilyPostgreSQL, "postgresql", ref, []ColumnMeta{{Name: "k", Kind: "binary"}}, []any{map[string]any{"$bin": "AQID", "truncated": true}}, 100); err == nil {
			t.Fatal("expected error for truncated map key value")
		}
		if _, err := BuildKeysetQuery(FamilyPostgreSQL, "postgresql", ref, []ColumnMeta{{Name: "k", Kind: "binary"}}, []any{BinaryCell{Base64: "AQID", Truncated: true}}, 100); err == nil {
			t.Fatal("expected error for truncated BinaryCell key value")
		}
		if _, err := BuildKeysetQuery(FamilyPostgreSQL, "postgresql", ref, singleKey, []any{"1; DROP TABLE items"}, 100); err == nil {
			t.Fatal("expected error for non-numeric value on int key column")
		}
	})

	t.Run("oracle_date_and_timestamp_literals", func(t *testing.T) {
		ref := &ExportTableRef{Schema: "HR", Table: "EVENTS"}

		got, err := BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_date", Kind: "date"}}, []any{"2025-01-02"}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery(oracle date): %v", err)
		}
		want := `SELECT * FROM "HR"."EVENTS" WHERE "ev_date" > DATE '2025-01-02' ORDER BY "ev_date" FETCH FIRST 100 ROWS ONLY`
		if got != want {
			t.Fatalf("oracle date =\n  %s\nwant:\n  %s", got, want)
		}

		got, err = BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_date", Kind: "date"}}, []any{"2025-01-02 03:04:05"}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery(oracle date with time): %v", err)
		}
		want = `SELECT * FROM "HR"."EVENTS" WHERE "ev_date" > TO_DATE('2025-01-02 03:04:05', 'YYYY-MM-DD HH24:MI:SS') ORDER BY "ev_date" FETCH FIRST 100 ROWS ONLY`
		if got != want {
			t.Fatalf("oracle date with time =\n  %s\nwant:\n  %s", got, want)
		}

		got, err = BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_date", Kind: "date"}}, []any{"2025-01-02T03:04:05"}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery(oracle date with T): %v", err)
		}
		if got != want {
			t.Fatalf("oracle date with T =\n  %s\nwant:\n  %s", got, want)
		}

		got, err = BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_date", Kind: "date"}}, []any{"2025-01-02 03:04:05.123"}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery(oracle date with frac): %v", err)
		}
		want = `SELECT * FROM "HR"."EVENTS" WHERE "ev_date" > TIMESTAMP '2025-01-02 03:04:05.123' ORDER BY "ev_date" FETCH FIRST 100 ROWS ONLY`
		if got != want {
			t.Fatalf("oracle date with frac =\n  %s\nwant:\n  %s", got, want)
		}

		got, err = BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_ts", Kind: "timestamp"}}, []any{"2025-01-02T03:04:05.123456"}, 100)
		if err != nil {
			t.Fatalf("BuildKeysetQuery(oracle timestamp): %v", err)
		}
		want = `SELECT * FROM "HR"."EVENTS" WHERE "ev_ts" > TIMESTAMP '2025-01-02 03:04:05.123456' ORDER BY "ev_ts" FETCH FIRST 100 ROWS ONLY`
		if got != want {
			t.Fatalf("oracle timestamp =\n  %s\nwant:\n  %s", got, want)
		}

		// Non-ISO / timezone-suffixed Oracle temporal values must return an error so the caller falls back to WrapPagination.
		for _, bad := range []struct {
			kind string
			val  string
		}{
			{kind: "date", val: "02-JAN-25"},
			{kind: "date", val: "2025-01-02T03:04:05Z"},
			{kind: "timestamp", val: "2025-01-02T03:04:05+08:00"},
			{kind: "timestamp", val: "2025-01-02 03:04:05 UTC"},
			{kind: "timestamp_tz", val: "2025-01-02 03:04:05 +08:00"},
		} {
			if _, err := BuildKeysetQuery(FamilyOracle, "oracle19", ref, []ColumnMeta{{Name: "ev_k", Kind: bad.kind}}, []any{bad.val}, 100); err == nil {
				t.Fatalf("expected error for unsupported Oracle %s literal %q", bad.kind, bad.val)
			}
		}
	})
}

func TestSelectKeysetColumns(t *testing.T) {
	cols := []ColumnMeta{
		{Name: "id", Kind: "int", Nullable: false, PrimaryKey: true},
		{Name: "tenant_id", Kind: "text", Nullable: false, PrimaryKey: true},
		{Name: "email", Kind: "text", Nullable: false},
		{Name: "nullable_code", Kind: "text", Nullable: true},
		{Name: "created_at", Kind: "timestamp", Nullable: false},
		{Name: "note", Kind: "text", Nullable: true},
	}
	indexes := []IndexMeta{
		{Name: "pk_orders", Columns: []string{"tenant_id", "id"}, Primary: true, Unique: true},
		{Name: "uq_email", Columns: []string{"email"}, Unique: true},
		{Name: "uq_nullable", Columns: []string{"nullable_code"}, Unique: true},
		{Name: "uq_partial", Columns: []string{"created_at"}, Unique: true, DDL: "CREATE UNIQUE INDEX uq_partial ON orders (created_at) WHERE deleted_at IS NULL"},
	}

	// 1. Default order prefers PK in index column order (tenant_id, id).
	got := selectKeysetColumns(cols, indexes, nil, nil)
	if len(got) != 2 || got[0].Name != "tenant_id" || got[1].Name != "id" {
		t.Fatalf("default PK selection = %+v, want [tenant_id, id]", got)
	}

	// 2. Table without PK falls back to shortest non-nullable UNIQUE key, ignoring nullable & partial unique indexes.
	noPKCols := []ColumnMeta{
		{Name: "email", Kind: "text", Nullable: false},
		{Name: "nullable_code", Kind: "text", Nullable: true},
		{Name: "created_at", Kind: "timestamp", Nullable: false},
	}
	got = selectKeysetColumns(noPKCols, indexes[1:], nil, nil)
	if len(got) != 1 || got[0].Name != "email" {
		t.Fatalf("unique key fallback = %+v, want [email]", got)
	}

	// 3. Only nullable or partial unique indexes -> nil (must fall back to WrapPagination).
	onlyBadUnique := []IndexMeta{indexes[2], indexes[3]}
	if got := selectKeysetColumns(noPKCols, onlyBadUnique, nil, nil); len(got) != 0 {
		t.Fatalf("expected nil for nullable/partial unique indexes, got %+v", got)
	}

	// 4. Custom OrderCols ending in verified unique key with non-nullable prefix -> accepted.
	got = selectKeysetColumns(cols, indexes, nil, []string{"created_at", "email"})
	if len(got) != 2 || got[0].Name != "created_at" || got[1].Name != "email" {
		t.Fatalf("custom OrderCols ending in unique key = %+v, want [created_at, email]", got)
	}

	// 5. Custom OrderCols ending in unique key but with nullable leading column -> rejected.
	if got := selectKeysetColumns(cols, indexes, nil, []string{"note", "email"}); len(got) != 0 {
		t.Fatalf("expected nil for OrderCols with nullable leading column, got %+v", got)
	}

	// 6. Custom OrderCols NOT ending in a unique key -> rejected.
	if got := selectKeysetColumns(cols, indexes, nil, []string{"created_at"}); len(got) != 0 {
		t.Fatalf("expected nil for non-unique OrderCols, got %+v", got)
	}

	// 7. Multiline/tabbed WHERE partial unique indexes must be rejected, while quoted identifiers named "where" must be accepted.
	multilinePartial := []IndexMeta{
		{Name: "uq_newline", Columns: []string{"created_at"}, Unique: true, DDL: "CREATE UNIQUE INDEX uq_newline ON orders (created_at)\nWHERE deleted_at IS NULL"},
		{Name: "uq_tab", Columns: []string{"email"}, Unique: true, DDL: "CREATE UNIQUE INDEX uq_tab ON orders (email)\tWHERE active = 1"},
	}
	if got := selectKeysetColumns(noPKCols, multilinePartial, nil, nil); len(got) != 0 {
		t.Fatalf("expected nil for multiline/tabbed partial unique indexes, got %+v", got)
	}
	quotedWhereIdx := []IndexMeta{
		{Name: "where", Columns: []string{"email"}, Unique: true, DDL: `CREATE UNIQUE INDEX "where" ON "orders" ("email")`},
	}
	if got := selectKeysetColumns(noPKCols, quotedWhereIdx, nil, nil); len(got) != 1 || got[0].Name != "email" {
		t.Fatalf("expected quoted identifier index to be accepted, got %+v", got)
	}
	if isPartialIndexDDL(`CREATE UNIQUE INDEX [where] ON [orders] ([email])`) {
		t.Fatal("bracket-quoted [where] identifier should not be treated as partial index")
	}
	if isPartialIndexDDL("CREATE UNIQUE INDEX uq_comment ON orders (email) -- WHERE active = 1") {
		t.Fatal("commented WHERE should not be treated as partial index")
	}
	if !isPartialIndexDDL("CREATE UNIQUE INDEX uq_crlf ON orders (email)\r\n\tWHERE (active = 1)") {
		t.Fatal("CRLF + tab WHERE should be detected as partial index")
	}
}

func TestStatelessExportKeysetPaginationSingleAndComposite(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	siteID := "site-keyset-1"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Keyset Test",
		Runtime:       "php",
		PSKHex:        strings.Repeat("55", 32),
		CredentialRef: "key-ks",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	defer mgr.Close()

	conn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:   "sqlite-ks",
		Engine: EngineSQLite,
		Path:   "/tmp/ks.sqlite",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	h := newRealSQLitePluginHarness(t)
	// Seed single-PK table `items` (12 rows) and composite-PK table `tenant_items` (9 rows).
	if _, err := h.db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT NOT NULL)`); err != nil {
		t.Fatalf("create items: %v", err)
	}
	for i := 1; i <= 12; i++ {
		if _, err := h.db.Exec(`INSERT INTO items (id, label) VALUES (?, ?)`, i, fmt.Sprintf("item-%02d", i)); err != nil {
			t.Fatalf("insert item %d: %v", i, err)
		}
	}
	if _, err := h.db.Exec(`CREATE TABLE tenant_items (tenant TEXT NOT NULL, seq INTEGER NOT NULL, payload TEXT, PRIMARY KEY (tenant, seq))`); err != nil {
		t.Fatalf("create tenant_items: %v", err)
	}
	for _, tenant := range []string{"a", "b", "c"} {
		for seq := 1; seq <= 3; seq++ {
			if _, err := h.db.Exec(`INSERT INTO tenant_items (tenant, seq, payload) VALUES (?, ?, ?)`, tenant, seq, fmt.Sprintf("%s-%d", tenant, seq)); err != nil {
				t.Fatalf("insert tenant_item: %v", err)
			}
		}
	}

	siteCtx := h.siteContext(siteID, "php")

	t.Run("single_pk_multi_page_zero_offset", func(t *testing.T) {
		h.mu.Lock()
		h.executedSQL = nil
		h.mu.Unlock()

		job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       "csv",
			TableRef:     &ExportTableRef{Table: "items", Where: "id >= 2"},
			Options:      &ExportOptions{PageSize: 4},
		})
		if err != nil {
			t.Fatalf("StartExport: %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 11 {
			t.Fatalf("export result = %+v, want succeeded with 11 rows", final)
		}

		// Verify exported rows: ids 2..12 exactly once in order.
		f, err := os.Open(final.ArtifactPath)
		if err != nil {
			t.Fatalf("open artifact: %v", err)
		}
		recs, err := csv.NewReader(f).ReadAll()
		_ = f.Close()
		if err != nil {
			t.Fatalf("read csv: %v", err)
		}
		if len(recs) != 12 { // 1 header + 11 data rows
			t.Fatalf("csv rows = %d, want 12", len(recs))
		}
		for i := 1; i < len(recs); i++ {
			wantID := fmt.Sprintf("%d", i+1)
			if recs[i][0] != wantID {
				t.Fatalf("row %d id = %q, want %q", i, recs[i][0], wantID)
			}
		}

		// Verify SQL queries: zero OFFSET, and seek predicates carry previous page's last key (5, 9).
		h.mu.Lock()
		sqls := append([]string(nil), h.executedSQL...)
		h.mu.Unlock()
		var dataQueries []string
		for _, q := range sqls {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT") {
				dataQueries = append(dataQueries, q)
				if strings.Contains(strings.ToUpper(q), "OFFSET") {
					t.Fatalf("stateless keyed export unexpectedly used OFFSET: %s", q)
				}
			}
		}
		if len(dataQueries) != 3 {
			t.Fatalf("expected 3 data page queries, got %d: %v", len(dataQueries), dataQueries)
		}
		if !strings.Contains(dataQueries[1], `"id" > 5`) {
			t.Fatalf("page 2 missing seek predicate for last key 5: %s", dataQueries[1])
		}
		if !strings.Contains(dataQueries[2], `"id" > 9`) {
			t.Fatalf("page 3 missing seek predicate for last key 9: %s", dataQueries[2])
		}
	})

	t.Run("composite_pk_multi_page_zero_offset", func(t *testing.T) {
		h.mu.Lock()
		h.executedSQL = nil
		h.mu.Unlock()

		job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       "csv",
			TableRef:     &ExportTableRef{Table: "tenant_items"},
			Options:      &ExportOptions{PageSize: 4},
		})
		if err != nil {
			t.Fatalf("StartExport: %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 9 {
			t.Fatalf("composite export = %+v, want succeeded with 9 rows", final)
		}

		f, err := os.Open(final.ArtifactPath)
		if err != nil {
			t.Fatalf("open artifact: %v", err)
		}
		recs, err := csv.NewReader(f).ReadAll()
		_ = f.Close()
		if err != nil {
			t.Fatalf("read csv: %v", err)
		}
		wantOrder := []string{"a-1", "a-2", "a-3", "b-1", "b-2", "b-3", "c-1", "c-2", "c-3"}
		if len(recs) != len(wantOrder)+1 {
			t.Fatalf("csv rows = %d, want %d", len(recs), len(wantOrder)+1)
		}
		for i, want := range wantOrder {
			if recs[i+1][2] != want {
				t.Fatalf("row %d payload = %q, want %q", i, recs[i+1][2], want)
			}
		}

		h.mu.Lock()
		sqls := append([]string(nil), h.executedSQL...)
		h.mu.Unlock()
		var dataQueries []string
		for _, q := range sqls {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT") {
				dataQueries = append(dataQueries, q)
				if strings.Contains(strings.ToUpper(q), "OFFSET") {
					t.Fatalf("composite keyed export unexpectedly used OFFSET: %s", q)
				}
			}
		}
		if len(dataQueries) != 3 {
			t.Fatalf("expected 3 data page queries, got %d: %v", len(dataQueries), dataQueries)
		}
		if !strings.Contains(dataQueries[1], `("tenant" > 'b') OR ("tenant" = 'b' AND "seq" > 1)`) {
			t.Fatalf("page 2 missing composite seek predicate: %s", dataQueries[1])
		}
		if !strings.Contains(dataQueries[2], `("tenant" > 'c') OR ("tenant" = 'c' AND "seq" > 2)`) {
			t.Fatalf("page 3 missing composite seek predicate: %s", dataQueries[2])
		}
	})
}

func TestExportFallbackKeylessCustomSQLAndTruncatedKey(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	siteID := "site-fallback-1"
	if err := st.CreateSite(ctx, store.Site{
		ID:            siteID,
		Name:          "Fallback Test",
		Runtime:       "php",
		PSKHex:        strings.Repeat("66", 32),
		CredentialRef: "key-fb",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	mgr := NewManager(st, wsDir)
	defer mgr.Close()

	conn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
		Name:   "sqlite-fb",
		Engine: EngineSQLite,
		Path:   "/tmp/fb.sqlite",
	})
	if err != nil {
		t.Fatalf("CreateConnection: %v", err)
	}

	h := newRealSQLitePluginHarness(t)
	if _, err := h.db.Exec(`CREATE TABLE keyless_logs (msg TEXT, val INTEGER)`); err != nil {
		t.Fatalf("create keyless_logs: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := h.db.Exec(`INSERT INTO keyless_logs (msg, val) VALUES (?, ?)`, fmt.Sprintf("m%d", i), i); err != nil {
			t.Fatalf("insert keyless_logs: %v", err)
		}
	}
	siteCtx := h.siteContext(siteID, "php")

	t.Run("keyless_table_uses_wrap_pagination_with_default_1000", func(t *testing.T) {
		h.mu.Lock()
		h.executedSQL = nil
		h.mu.Unlock()

		job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       "csv",
			TableRef:     &ExportTableRef{Table: "keyless_logs"},
		})
		if err != nil {
			t.Fatalf("StartExport(keyless): %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 5 {
			t.Fatalf("keyless export = %+v, want succeeded with 5 rows", final)
		}

		h.mu.Lock()
		sqls := append([]string(nil), h.executedSQL...)
		h.mu.Unlock()
		foundWrap := false
		for _, q := range sqls {
			if strings.Contains(q, "LIMIT 1000 OFFSET 0") {
				foundWrap = true
				break
			}
		}
		if !foundWrap {
			t.Fatalf("expected WrapPagination with default pageSize 1000 (LIMIT 1000 OFFSET 0), got: %v", sqls)
		}
	})

	t.Run("custom_source_sql_uses_wrap_pagination_with_clamped_1000", func(t *testing.T) {
		h.mu.Lock()
		h.executedSQL = nil
		h.mu.Unlock()

		job, err := mgr.StartExport(ctx, siteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       "jsonl",
			SourceSQL:    "SELECT msg, val FROM keyless_logs WHERE val >= 2 ORDER BY val",
			Options:      &ExportOptions{PageSize: 5000}, // must clamp to MaxRowsLimit (1000)
		})
		if err != nil {
			t.Fatalf("StartExport(custom): %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 4 {
			t.Fatalf("custom SQL export = %+v, want succeeded with 4 rows", final)
		}

		h.mu.Lock()
		sqls := append([]string(nil), h.executedSQL...)
		h.mu.Unlock()
		if len(sqls) != 1 || !strings.Contains(sqls[0], "LIMIT 1000 OFFSET 0") {
			t.Fatalf("expected single WrapPagination query with LIMIT 1000 OFFSET 0, got: %v", sqls)
		}
	})

	t.Run("truncated_key_cell_falls_back_to_wrap_pagination", func(t *testing.T) {
		var (
			mu         sync.Mutex
			queries    []string
			dataCallNo int
		)
		mockSiteCtx := &SiteContext{
			SiteID:    siteID,
			Runtime:   "php",
			VariantID: "php-test",
			PluginVer: PluginVer,
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				sqlText := ntlv.ScalarString(args["q"])
				mu.Lock()
				queries = append(queries, sqlText)
				mu.Unlock()

				if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(sqlText)), "PRAGMA") {
					rj, _ := json.Marshal(map[string]any{
						"kind": "rows",
						"columns": []ColumnMeta{
							{Name: "cid", Label: "cid", Kind: "int"},
							{Name: "name", Label: "name", Kind: "text"},
							{Name: "type", Label: "type", Kind: "text"},
							{Name: "notnull", Label: "notnull", Kind: "int"},
							{Name: "dflt_value", Label: "dflt_value", Kind: "text"},
							{Name: "pk", Label: "pk", Kind: "int"},
						},
						"rows": [][]any{
							{"0", "k", "BLOB", "1", nil, "1"},
							{"1", "v", "TEXT", "0", nil, "0"},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}

				mu.Lock()
				dataCallNo++
				call := dataCallNo
				mu.Unlock()
				if call == 1 {
					// Return 2 rows (full page) where last row's key cell is truncated.
					rj, _ := json.Marshal(map[string]any{
						"kind": "rows",
						"columns": []ColumnMeta{
							{Name: "k", Label: "k", Kind: "binary"},
							{Name: "v", Label: "v", Kind: "text"},
						},
						"rows": [][]any{
							{map[string]any{"$bin": "AQ==", "size": 1, "truncated": false}, "r1"},
							{map[string]any{"$bin": "Ag==", "size": 999999, "truncated": true}, "r2"},
						},
						"row_count": 2,
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}
				rj, _ := json.Marshal(map[string]any{
					"kind": "rows",
					"columns": []ColumnMeta{
						{Name: "k", Label: "k", Kind: "binary"},
						{Name: "v", Label: "v", Kind: "text"},
					},
					"rows": [][]any{
						{map[string]any{"$bin": "Aw==", "size": 1, "truncated": false}, "r3"},
					},
					"row_count": 1,
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
			},
		}

		job, err := mgr.StartExport(ctx, mockSiteCtx, conn, StartExportRequest{
			ConnectionID: conn.ID,
			Format:       "csv",
			TableRef:     &ExportTableRef{Table: "blob_keys"},
			Options:      &ExportOptions{PageSize: 2},
		})
		if err != nil {
			t.Fatalf("StartExport(truncated): %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 3 || final.TruncatedCells != 1 {
			t.Fatalf("truncated key export = %+v, want succeeded rows=3 truncated=1", final)
		}

		mu.Lock()
		qs := append([]string(nil), queries...)
		mu.Unlock()
		var dataQs []string
		for _, q := range qs {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(q)), "SELECT") {
				dataQs = append(dataQs, q)
			}
		}
		if len(dataQs) != 2 {
			t.Fatalf("expected 2 data queries, got %d: %v", len(dataQs), dataQs)
		}
		if strings.Contains(strings.ToUpper(dataQs[0]), "OFFSET") {
			t.Fatalf("page 1 should have started in keyset mode: %s", dataQs[0])
		}
		if !strings.Contains(dataQs[1], "LIMIT 2 OFFSET 2") {
			t.Fatalf("page 2 should have fallen back to WrapPagination at OFFSET 2: %s", dataQs[1])
		}
	})

	t.Run("sqlserver_mid_export_fallback_hoists_order_by_outside_derived_table", func(t *testing.T) {
		mssqlConn, err := mgr.CreateConnection(ctx, siteID, ConnectionConfig{
			Name:     "mssql-fb",
			Engine:   EngineSQLServer,
			Host:     "127.0.0.1",
			Port:     1433,
			Database: "appdb",
		})
		if err != nil {
			t.Fatalf("CreateConnection(sqlserver): %v", err)
		}

		var (
			mu         sync.Mutex
			queries    []string
			dataCallNo int
		)
		mockSiteCtx := &SiteContext{
			SiteID:    siteID,
			Runtime:   "php",
			VariantID: "php-test",
			PluginVer: PluginVer,
			Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
				sqlText := ntlv.ScalarString(args["q"])
				mu.Lock()
				queries = append(queries, sqlText)
				mu.Unlock()

				if strings.Contains(strings.ToUpper(sqlText), "INFORMATION_SCHEMA.COLUMNS") ||
					strings.Contains(strings.ToUpper(sqlText), "SYS.COLUMNS") {
					rj, _ := json.Marshal(map[string]any{
						"kind": "rows",
						"columns": []ColumnMeta{
							{Name: "name", Label: "name", Kind: "text"},
							{Name: "native_type", Label: "native_type", Kind: "text"},
							{Name: "is_nullable", Label: "is_nullable", Kind: "int"},
							{Name: "column_key", Label: "column_key", Kind: "text"},
						},
						"rows": [][]any{
							{"k", "varbinary(max)", "0", "PRI"},
							{"v", "nvarchar(255)", "1", ""},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}

				mu.Lock()
				dataCallNo++
				call := dataCallNo
				mu.Unlock()
				if call == 1 {
					rj, _ := json.Marshal(map[string]any{
						"kind": "rows",
						"columns": []ColumnMeta{
							{Name: "k", Label: "k", Kind: "binary"},
							{Name: "v", Label: "v", Kind: "text"},
						},
						"rows": [][]any{
							{map[string]any{"$bin": "AQ==", "size": 1, "truncated": false}, "r1"},
							{map[string]any{"$bin": "Ag==", "size": 999999, "truncated": true}, "r2"},
						},
						"row_count": 2,
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
				}
				rj, _ := json.Marshal(map[string]any{
					"kind": "rows",
					"columns": []ColumnMeta{
						{Name: "k", Label: "k", Kind: "binary"},
						{Name: "v", Label: "v", Kind: "text"},
					},
					"rows": [][]any{
						{map[string]any{"$bin": "Aw==", "size": 1, "truncated": false}, "r3"},
					},
					"row_count": 1,
				})
				return &InvokeResponse{Data: map[string]any{"ok": "1", "mode": "stateless", "rj": rj}}, nil
			},
		}

		job, err := mgr.StartExport(ctx, mockSiteCtx, mssqlConn, StartExportRequest{
			ConnectionID: mssqlConn.ID,
			Format:       "csv",
			TableRef:     &ExportTableRef{Schema: "dbo", Table: "blob_keys", Where: "active = 1"},
			Options:      &ExportOptions{PageSize: 2},
		})
		if err != nil {
			t.Fatalf("StartExport(sqlserver): %v", err)
		}
		final := waitForExportTerminal(t, mgr, siteID, job.ID)
		if final.Status != "succeeded" || final.RowsWritten != 3 || final.TruncatedCells != 1 {
			t.Fatalf("sqlserver fallback export = %+v, want succeeded rows=3 truncated=1", final)
		}

		mu.Lock()
		qs := append([]string(nil), queries...)
		mu.Unlock()
		var dataQs []string
		for _, q := range qs {
			upper := strings.ToUpper(strings.TrimSpace(q))
			if strings.HasPrefix(upper, "SELECT") && !strings.Contains(upper, "INFORMATION_SCHEMA") && !strings.Contains(upper, "SYS.COLUMNS") {
				dataQs = append(dataQs, q)
			}
		}
		if len(dataQs) != 2 {
			t.Fatalf("expected 2 SQL Server data queries, got %d: %v", len(dataQs), dataQs)
		}
		wantPage1 := "SELECT TOP 2 * FROM [dbo].[blob_keys] WHERE active = 1 ORDER BY [k]"
		if dataQs[0] != wantPage1 {
			t.Fatalf("sqlserver page 1 =\n  %s\nwant:\n  %s", dataQs[0], wantPage1)
		}
		wantPage2 := "SELECT * FROM [dbo].[blob_keys] WHERE active = 1 ORDER BY [k] OFFSET 2 ROWS FETCH NEXT 2 ROWS ONLY"
		if dataQs[1] != wantPage2 {
			t.Fatalf("sqlserver page 2 =\n  %s\nwant:\n  %s", dataQs[1], wantPage2)
		}
		if strings.Contains(strings.ToUpper(dataQs[1]), "AS _P") {
			t.Fatalf("sqlserver fallback must not wrap ORDER BY in derived table: %s", dataQs[1])
		}
	})
}

func BenchmarkExportOffsetVsKeysetSQLite50k(b *testing.B) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatalf("sql.Open: %v", err)
	}
	defer db.Close()

	if _, err := db.Exec(`CREATE TABLE bench_rows (id INTEGER PRIMARY KEY, payload TEXT NOT NULL)`); err != nil {
		b.Fatalf("create table: %v", err)
	}
	tx, err := db.Begin()
	if err != nil {
		b.Fatalf("begin: %v", err)
	}
	const totalRows = 50000
	func() {
		stmt, err := tx.Prepare(`INSERT INTO bench_rows (id, payload) VALUES (?, ?)`)
		if err != nil {
			b.Fatalf("prepare: %v", err)
		}
		defer func() { _ = stmt.Close() }()
		for i := 1; i <= totalRows; i++ {
			if _, err := stmt.Exec(i, fmt.Sprintf("row-payload-%06d", i)); err != nil {
				b.Fatalf("insert %d: %v", i, err)
			}
		}
	}()
	if err := tx.Commit(); err != nil {
		b.Fatalf("commit: %v", err)
	}

	scanPage := func(b *testing.B, q string) (int, int64) {
		b.Helper()
		rows, err := db.Query(q)
		if err != nil {
			b.Fatalf("query: %v", err)
		}
		defer func() { _ = rows.Close() }()
		pageCount := 0
		var id int64
		var payload string
		for rows.Next() {
			if err := rows.Scan(&id, &payload); err != nil {
				b.Fatalf("scan: %v", err)
			}
			pageCount++
		}
		if err := rows.Err(); err != nil {
			b.Fatalf("rows err: %v", err)
		}
		return pageCount, id
	}

	ref := &ExportTableRef{Table: "bench_rows"}
	baseSQL := buildTableSelectSQL(FamilySQLite, ref)
	keyCols := []ColumnMeta{{Name: "id", Kind: "int"}}

	b.Run("offset_200", func(b *testing.B) {
		for b.Loop() {
			offset := 0
			scanned := 0
			for {
				q := WrapPagination(FamilySQLite, "sqlite", baseSQL, DefaultMaxRows, offset)
				pageCount, _ := scanPage(b, q)
				scanned += pageCount
				if pageCount < DefaultMaxRows {
					break
				}
				offset += pageCount
			}
			if scanned != totalRows {
				b.Fatalf("offset scanned = %d, want %d", scanned, totalRows)
			}
		}
	})

	b.Run("keyset_1000", func(b *testing.B) {
		for b.Loop() {
			var lastVals []any
			scanned := 0
			for {
				q, err := BuildKeysetQuery(FamilySQLite, "sqlite", ref, keyCols, lastVals, MaxRowsLimit)
				if err != nil {
					b.Fatalf("BuildKeysetQuery: %v", err)
				}
				pageCount, id := scanPage(b, q)
				scanned += pageCount
				if pageCount < MaxRowsLimit {
					break
				}
				lastVals = []any{id}
			}
			if scanned != totalRows {
				b.Fatalf("keyset scanned = %d, want %d", scanned, totalRows)
			}
		}
	})
}
