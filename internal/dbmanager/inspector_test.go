package dbmanager

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"noone/internal/store"
)

func TestParseConnectionURLFormats(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		wantEngine string
		wantHost   string
		wantPort   int
		wantDB     string
		wantSchema string
		wantPath   string
		wantUser   string
		wantPass   string
		wantDriver string
		wantURLSet bool
		wantCSSet  bool
	}{
		{
			name:       "jdbc mysql with query",
			raw:        "jdbc:mysql://db.internal:3307/orders?useSSL=false&characterEncoding=utf8",
			wantEngine: EngineMySQL,
			wantHost:   "db.internal",
			wantPort:   3307,
			wantDB:     "orders",
			wantDriver: "com.mysql.cj.jdbc.Driver",
			wantURLSet: true,
		},
		{
			name:       "jdbc mariadb",
			raw:        "jdbc:mariadb://10.0.0.5/shop",
			wantEngine: EngineMariaDB,
			wantHost:   "10.0.0.5",
			wantPort:   3306,
			wantDB:     "shop",
			wantDriver: "org.mariadb.jdbc.Driver",
		},
		{
			name:       "jdbc postgresql with schema",
			raw:        "jdbc:postgresql://pg.local:5433/appdb?currentSchema=reporting&sslmode=require",
			wantEngine: EnginePostgreSQL,
			wantHost:   "pg.local",
			wantPort:   5433,
			wantDB:     "appdb",
			wantSchema: "reporting",
			wantDriver: "org.postgresql.Driver",
			wantURLSet: true,
		},
		{
			name:       "jdbc oracle service",
			raw:        "jdbc:oracle:thin:scott/tiger123@//ora.local:1521/ORCLPDB1",
			wantEngine: EngineOracle,
			wantHost:   "ora.local",
			wantPort:   1521,
			wantDB:     "ORCLPDB1",
			wantUser:   "scott",
			wantPass:   "tiger123",
			wantDriver: "oracle.jdbc.OracleDriver",
		},
		{
			name:       "jdbc oracle sid",
			raw:        "jdbc:oracle:thin:@ora.local:1522:XE",
			wantEngine: EngineOracle,
			wantHost:   "ora.local",
			wantPort:   1522,
			wantDB:     "XE",
			wantDriver: "oracle.jdbc.OracleDriver",
		},
		{
			name:       "jdbc sqlserver",
			raw:        "jdbc:sqlserver://mssql.local:1433;databaseName=erp;user=sa;password=Str0ng!Pass;encrypt=false",
			wantEngine: EngineSQLServer,
			wantHost:   "mssql.local",
			wantPort:   1433,
			wantDB:     "erp",
			wantUser:   "sa",
			wantPass:   "Str0ng!Pass",
			wantDriver: "com.microsoft.sqlserver.jdbc.SQLServerDriver",
			wantURLSet: true,
		},
		{
			name:       "jdbc sqlite",
			raw:        "jdbc:sqlite:/var/data/app.sqlite",
			wantEngine: EngineSQLite,
			wantPath:   "/var/data/app.sqlite",
			wantDB:     "/var/data/app.sqlite",
			wantDriver: "org.sqlite.JDBC",
		},
		{
			name:       "jdbc dm",
			raw:        "jdbc:dm://10.1.2.3:5236?schema=FINANCE",
			wantEngine: EngineDM,
			wantHost:   "10.1.2.3",
			wantPort:   5236,
			wantSchema: "FINANCE",
			wantDriver: "dm.jdbc.driver.DmDriver",
			wantURLSet: true,
		},
		{
			name:       "jdbc kingbase8",
			raw:        "jdbc:kingbase8://kb.local:54321/kdb",
			wantEngine: EngineKingbase,
			wantHost:   "kb.local",
			wantPort:   54321,
			wantDB:     "kdb",
			wantDriver: "com.kingbase8.Driver",
		},
		{
			name:       "jdbc kingbase",
			raw:        "jdbc:kingbase://kb.local/kdb",
			wantEngine: EngineKingbase,
			wantHost:   "kb.local",
			wantPort:   54321,
			wantDB:     "kdb",
			wantDriver: "com.kingbase.Driver",
		},
		{
			name:       "jdbc opengauss",
			raw:        "jdbc:opengauss://og.local:5432/ogdb",
			wantEngine: EngineOpenGauss,
			wantHost:   "og.local",
			wantPort:   5432,
			wantDB:     "ogdb",
			wantDriver: "org.opengauss.Driver",
		},
		{
			name:       "jdbc gaussdb",
			raw:        "jdbc:gaussdb://gdb.local:8000/gdb",
			wantEngine: EngineGaussDB,
			wantHost:   "gdb.local",
			wantPort:   8000,
			wantDB:     "gdb",
			wantDriver: "com.huawei.gaussdb.jdbc.Driver",
		},
		{
			name:       "jdbc h2 mem",
			raw:        "jdbc:h2:mem:testdb;DB_CLOSE_DELAY=-1;USER=sa;PASSWORD=h2secret",
			wantEngine: EngineGeneric,
			wantDB:     "testdb",
			wantUser:   "sa",
			wantPass:   "h2secret",
			wantDriver: "org.h2.Driver",
			wantURLSet: true,
		},
		{
			name:       "jdbc hsqldb mem",
			raw:        "jdbc:hsqldb:mem:hsqldbtest",
			wantEngine: EngineGeneric,
			wantDB:     "hsqldbtest",
			wantDriver: "org.hsqldb.jdbc.JDBCDriver",
			wantURLSet: true,
		},
		{
			name:       "jdbc derby embedded",
			raw:        "jdbc:derby:memory:derbydb;create=true",
			wantEngine: EngineGeneric,
			wantDB:     "derbydb",
			wantDriver: "org.apache.derby.jdbc.EmbeddedDriver",
			wantURLSet: true,
		},
		{
			name:       "jdbc derby client",
			raw:        "jdbc:derby://derby.local:1527/sample;create=true",
			wantEngine: EngineGeneric,
			wantHost:   "derby.local",
			wantPort:   1527,
			wantDB:     "sample",
			wantDriver: "org.apache.derby.jdbc.ClientDriver",
			wantURLSet: true,
		},
		{
			name:       "uri postgres",
			raw:        "postgres://pguser:pg%21pass@pg.internal:5432/prod?sslmode=disable",
			wantEngine: EnginePostgreSQL,
			wantHost:   "pg.internal",
			wantPort:   5432,
			wantDB:     "prod",
			wantUser:   "pguser",
			wantPass:   "pg!pass",
		},
		{
			name:       "uri mysql",
			raw:        "mysql://root:rootpass@127.0.0.1:3306/blog",
			wantEngine: EngineMySQL,
			wantHost:   "127.0.0.1",
			wantPort:   3306,
			wantDB:     "blog",
			wantUser:   "root",
			wantPass:   "rootpass",
		},
		{
			name:       "uri mssql",
			raw:        "mssql://sa:pass123@10.0.0.8/crm",
			wantEngine: EngineSQLServer,
			wantHost:   "10.0.0.8",
			wantPort:   1433,
			wantDB:     "crm",
			wantUser:   "sa",
			wantPass:   "pass123",
		},
		{
			name:       "uri sqlite",
			raw:        "sqlite:///opt/app/data.db",
			wantEngine: EngineSQLite,
			wantPath:   "/opt/app/data.db",
			wantDB:     "/opt/app/data.db",
		},
		{
			name:       "adonet sqlserver",
			raw:        "Server=10.10.1.9,1433;Initial Catalog=Billing;User ID=svc_bill;Password=PlainText#99;Encrypt=False;",
			wantEngine: EngineSQLServer,
			wantHost:   "10.10.1.9",
			wantPort:   1433,
			wantDB:     "Billing",
			wantUser:   "svc_bill",
			wantPass:   "PlainText#99",
			wantCSSet:  true,
		},
		{
			name:       "odbc mysql",
			raw:        "Driver={MySQL ODBC 8.0 Unicode Driver};Server=192.168.1.20;Port=3306;Database=legacy;Uid=admin;Pwd=secret;",
			wantEngine: EngineMySQL,
			wantHost:   "192.168.1.20",
			wantPort:   3306,
			wantDB:     "legacy",
			wantUser:   "admin",
			wantPass:   "secret",
			wantCSSet:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseConnectionURL(tc.raw)
			if got.Engine != tc.wantEngine {
				t.Errorf("engine = %q, want %q", got.Engine, tc.wantEngine)
			}
			if tc.wantHost != "" && got.Host != tc.wantHost {
				t.Errorf("host = %q, want %q", got.Host, tc.wantHost)
			}
			if tc.wantPort != 0 && got.Port != tc.wantPort {
				t.Errorf("port = %d, want %d", got.Port, tc.wantPort)
			}
			if tc.wantDB != "" && got.Database != tc.wantDB {
				t.Errorf("database = %q, want %q", got.Database, tc.wantDB)
			}
			if tc.wantSchema != "" && got.Schema != tc.wantSchema {
				t.Errorf("schema = %q, want %q", got.Schema, tc.wantSchema)
			}
			if tc.wantPath != "" && got.Path != tc.wantPath {
				t.Errorf("path = %q, want %q", got.Path, tc.wantPath)
			}
			if tc.wantUser != "" && got.Username != tc.wantUser {
				t.Errorf("username = %q, want %q", got.Username, tc.wantUser)
			}
			if tc.wantPass != "" && got.Password != tc.wantPass {
				t.Errorf("password = %q, want %q", got.Password, tc.wantPass)
			}
			if tc.wantDriver != "" && got.DriverClass != tc.wantDriver {
				t.Errorf("driver_class = %q, want %q", got.DriverClass, tc.wantDriver)
			}
			if tc.wantURLSet && got.URLOverride != tc.raw {
				t.Errorf("url_override = %q, want %q", got.URLOverride, tc.raw)
			}
			if tc.wantCSSet && got.ConnectionStringOverride != tc.raw {
				t.Errorf("connection_string_override = %q, want %q", got.ConnectionStringOverride, tc.raw)
			}
		})
	}
}

func TestNormalizeSiteInspectionDedupDriverMatchAndExistingConnection(t *testing.T) {
	raw := &SiteInspectionResult{
		Runtime: &RuntimeInfo{Language: "java", Version: "17.0.10", OS: "Linux"},
		AvailableDrivers: []DiscoveredDriverInfo{
			{DriverClass: "org.postgresql.Driver", JarPath: "/app/WEB-INF/lib/postgresql-42.7.3.jar", EngineHint: "postgresql"},
			{DriverClass: "org.h2.Driver", JarPath: "/app/WEB-INF/lib/h2-2.2.224.jar", EngineHint: "generic"},
		},
		Candidates: []DiscoveredDatabaseCandidate{
			{
				SourceType:   "config_file",
				SourceDetail: "/app/application.properties",
				Confidence:   "medium",
				URL:          "jdbc:postgresql://pg-lab:5432/noonelab",
				Username:     "noone",
				Password:     "noone_pg_pass",
			},
			{
				SourceType:   "memory_pool",
				SourceDetail: "HikariDataSource (dataSource)",
				Confidence:   "high",
				PoolType:     "HikariCP",
				URL:          "jdbc:postgresql://pg-lab:5432/noonelab",
				Username:     "noone",
				Password:     "",
			},
			{
				SourceType:   "local_db_file",
				SourceDetail: "/tmp/demo.mv.db",
				Confidence:   "low",
				Path:         "/tmp/demo.mv.db",
			},
		},
	}

	savedPGCfg := ConnectionConfig{
		Name:     "saved-pg",
		Engine:   EnginePostgreSQL,
		Host:     "pg-lab",
		Port:     5432,
		Database: "noonelab",
		Username: "noone",
	}
	existing := []Connection{
		{
			ID:               "dbconn_saved_pg",
			SiteID:           "site_1",
			ConnectionConfig: savedPGCfg,
		},
	}

	got := NormalizeSiteInspection("site_1", "java", raw, existing)
	if len(got.Candidates) != 2 {
		t.Fatalf("candidates len = %d, want 2 (deduplicated)", len(got.Candidates))
	}

	pg := got.Candidates[0]
	if pg.SourceType != "memory_pool" || pg.PoolType != "HikariCP" {
		t.Fatalf("expected memory_pool winner, got %+v", pg)
	}
	if pg.Password != "noone_pg_pass" || pg.SuggestedConfig.Password != "noone_pg_pass" {
		t.Fatalf("expected merged plaintext password from lower-priority duplicate, got %q / %q", pg.Password, pg.SuggestedConfig.Password)
	}
	if !pg.AlreadySaved || pg.MatchedConnectionID != "dbconn_saved_pg" {
		t.Fatalf("expected AlreadySaved=true matched=dbconn_saved_pg, got saved=%v id=%q", pg.AlreadySaved, pg.MatchedConnectionID)
	}
	if pg.SuggestedConfig.Java == nil || !slices.Contains(pg.SuggestedConfig.Java.DriverLibs, "/app/WEB-INF/lib/postgresql-42.7.3.jar") {
		t.Fatalf("expected auto-matched postgresql jar in DriverLibs, got %+v", pg.SuggestedConfig.Java)
	}

	h2 := got.Candidates[1]
	if h2.Engine != EngineGeneric || h2.SuggestedConfig.URLOverride != "jdbc:h2:file:/tmp/demo" {
		t.Fatalf("expected H2 local file converted to jdbc:h2:file URL, got %+v", h2.SuggestedConfig)
	}
	if h2.SuggestedConfig.Java == nil || h2.SuggestedConfig.Java.DriverClass != "org.h2.Driver" || !slices.Contains(h2.SuggestedConfig.Java.DriverLibs, "/app/WEB-INF/lib/h2-2.2.224.jar") {
		t.Fatalf("expected auto-matched H2 driver and jar, got %+v", h2.SuggestedConfig.Java)
	}
	if h2.AlreadySaved {
		t.Fatalf("expected H2 candidate AlreadySaved=false")
	}
}

func TestDecodeSiteInspectionResponseEnvelopes(t *testing.T) {
	payload := `{"kind":"site_db_inspection","runtime":{"language":"java","version":"17","os":"Linux"},"candidates":[{"source_type":"env_var","source_detail":"DATABASE_URL","confidence":"medium","url":"postgres://u:plainPass@127.0.0.1:5432/app"}]}`

	// 1. Canonical rj + z="g" + sz
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	_, _ = gw.Write([]byte(payload))
	_ = gw.Close()
	res1, err := DecodeSiteInspectionResponse(map[string]any{
		"ok": "1",
		"rj": gzBuf.Bytes(),
		"z":  "g",
		"sz": len(payload),
	})
	if err != nil || len(res1.Candidates) != 1 || res1.Candidates[0].URL != "postgres://u:plainPass@127.0.0.1:5432/app" {
		t.Fatalf("canonical rj+z=g decode failed: res=%+v err=%v", res1, err)
	}

	// 2. Fallback d raw JSON
	res2, err := DecodeSiteInspectionResponse(map[string]any{
		"ok": true,
		"d":  payload,
	})
	if err != nil || len(res2.Candidates) != 1 {
		t.Fatalf("fallback d raw JSON decode failed: res=%+v err=%v", res2, err)
	}

	// 3. Fallback d with gz64: prefix
	res3, err := DecodeSiteInspectionResponse(map[string]any{
		"ok": "1",
		"d":  "gz64:" + base64.StdEncoding.EncodeToString(gzBuf.Bytes()),
	})
	if err != nil || len(res3.Candidates) != 1 {
		t.Fatalf("fallback d gz64 decode failed: res=%+v err=%v", res3, err)
	}

	// 4. Error response
	if _, err := DecodeSiteInspectionResponse(map[string]any{
		"ok":            "0",
		"error_code":    "permission_denied",
		"error_message": "blocked",
	}); err == nil {
		t.Fatalf("expected error for ok=0 response")
	}
}

func TestManagerInspectSiteAndGenericMetaFallbackDDL(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	mgr := NewManager(st, t.TempDir())
	defer mgr.Close()

	// 1. Validate EngineGeneric requires URL/ConnStr/Host/Path
	if err := (ConnectionConfig{Name: "empty-generic", Engine: EngineGeneric}).Validate(); err == nil {
		t.Fatalf("expected empty generic connection validation error")
	}
	if err := (ConnectionConfig{Name: "h2-mem", Engine: EngineGeneric, URLOverride: "jdbc:h2:mem:testdb"}).Validate(); err != nil {
		t.Fatalf("valid generic H2 connection rejected: %v", err)
	}

	// 2. NormalizeFlavor detects H2, HSQLDB, Derby
	if got := NormalizeFlavor(EngineGeneric, &ServerInfo{Product: "H2"}); got != "h2" {
		t.Fatalf("NormalizeFlavor(H2) = %q, want h2", got)
	}
	if got := NormalizeFlavor(EngineGeneric, &ServerInfo{Product: "HSQL Database Engine"}); got != "hsqldb" {
		t.Fatalf("NormalizeFlavor(HSQLDB) = %q, want hsqldb", got)
	}
	if got := NormalizeFlavor(EngineGeneric, &ServerInfo{Product: "Apache Derby"}); got != "derby" {
		t.Fatalf("NormalizeFlavor(Derby) = %q, want derby", got)
	}

	// 3. InspectSite invokes db.inspector and normalizes candidates
	var capturedArgs map[string]any
	inspSiteCtx := &SiteContext{
		SiteID:  "site-insp",
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			capturedArgs = args
			raw, _ := json.Marshal(map[string]any{
				"kind": "site_db_inspection",
				"runtime": map[string]any{
					"language": "java",
					"version":  "17",
					"os":       "Linux",
				},
				"candidates": []map[string]any{
					{
						"source_type":   "env_var",
						"source_detail": "JDBC_URL",
						"confidence":    "medium",
						"url":           "jdbc:h2:mem:appdb;DB_CLOSE_DELAY=-1",
						"username":      "sa",
						"password":      "h2-plain-pw",
					},
				},
				"available_drivers": []map[string]any{
					{
						"driver_class": "org.h2.Driver",
						"jar_path":     "/opt/tomcat/WEB-INF/lib/h2.jar",
						"engine_hint":  "generic",
					},
				},
			})
			return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(raw)}}, nil
		},
	}
	inspRes, err := mgr.InspectSite(ctx, inspSiteCtx, SiteInspectionRequest{Roots: []string{"/opt/tomcat"}, MaxFiles: 32}, nil)
	if err != nil {
		t.Fatalf("InspectSite: %v", err)
	}
	if capturedArgs["a"] != "inspect" || capturedArgs["max_files"] != 32 {
		t.Fatalf("unexpected inspector args: %+v", capturedArgs)
	}
	if len(inspRes.Candidates) != 1 || inspRes.Candidates[0].SuggestedConfig.Password != "h2-plain-pw" {
		t.Fatalf("unexpected InspectSite result: %+v", inspRes)
	}

	// 4. Generic H2/Derby catalog seamlessly falls back to meta_fallback when SQL fails or returns empty, and synthesizes DDL.
	h2Cfg := ConnectionConfig{
		Name:        "h2-mem",
		Engine:      EngineGeneric,
		URLOverride: "jdbc:h2:mem:testdb",
		Java:        &JavaConnectionOptions{DriverClass: "org.h2.Driver"},
	}
	h2Conn := &Connection{
		ID:               "conn-h2",
		SiteID:           "site-insp",
		ConnectionConfig: h2Cfg,
	}

	var metaOps []string
	var sawEmptySchemaInTables bool
	dbSiteCtx := &SiteContext{
		SiteID:  "site-insp",
		Runtime: "java",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act, _ := args["a"].(string)
			if act == "query" {
				// Simulate Derby/H2 SQL failure or empty result for PostgreSQL-dialect catalog SQL
				return &InvokeResponse{
					Data: map[string]any{
						"ok":            "0",
						"error_code":    CodeSQLSyntaxError,
						"error_message": "Table PG_CATALOG.PG_CLASS not found",
					},
				}, nil
			}
			if act == "meta_fallback" {
				op, _ := args["op"].(string)
				metaOps = append(metaOps, op)
				cat, _ := args["cat"].(map[string]any)
				switch op {
				case "tables":
					if _, hasSchema := cat["schema"]; !hasSchema {
						sawEmptySchemaInTables = true
					}
					rj, _ := json.Marshal(QueryResult{
						Kind: "meta",
						Columns: []ColumnMeta{
							{Name: "TABLE_SCHEM", Label: "TABLE_SCHEM"},
							{Name: "TABLE_NAME", Label: "TABLE_NAME"},
							{Name: "TABLE_TYPE", Label: "TABLE_TYPE"},
						},
						Rows: [][]any{
							{"PUBLIC", "USERS", "TABLE"},
							{"INFORMATION_SCHEMA", "TABLES", "SYSTEM TABLE"},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case "columns":
					rj, _ := json.Marshal(QueryResult{
						Kind: "meta",
						Columns: []ColumnMeta{
							{Name: "COLUMN_NAME", Label: "COLUMN_NAME"},
							{Name: "DATA_TYPE", Label: "DATA_TYPE"},
							{Name: "TYPE_NAME", Label: "TYPE_NAME"},
							{Name: "IS_NULLABLE", Label: "IS_NULLABLE"},
							{Name: "COLUMN_DEF", Label: "COLUMN_DEF"},
						},
						Rows: [][]any{
							{"ID", "4", "INTEGER", "NO", ""},
							{"NAME", "12", "VARCHAR", "YES", "'anon'"},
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
							{"PRIMARY_KEY_4", "ID", "false"},
						},
					})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				case "foreign_keys":
					rj, _ := json.Marshal(QueryResult{Kind: "meta"})
					return &InvokeResponse{Data: map[string]any{"ok": "1", "rj": string(rj)}}, nil
				}
			}
			return &InvokeResponse{Data: map[string]any{"ok": "1"}}, nil
		},
	}

	objs, err := mgr.LoadCatalog(ctx, dbSiteCtx, h2Conn, CatalogRequest{Action: "objects"})
	if err != nil {
		t.Fatalf("LoadCatalog(objects): %v", err)
	}
	if objs.Source != "meta_fallback" || !sawEmptySchemaInTables {
		t.Fatalf("expected meta_fallback with omitted schema, got source=%q sawEmptySchema=%v", objs.Source, sawEmptySchemaInTables)
	}
	if len(objs.Objects) != 1 || objs.Objects[0].Name != "USERS" {
		t.Fatalf("expected only PUBLIC.USERS (filtering INFORMATION_SCHEMA), got %+v", objs.Objects)
	}

	ddl, err := mgr.LoadCatalog(ctx, dbSiteCtx, h2Conn, CatalogRequest{Action: "ddl", Schema: "PUBLIC", Table: "USERS"})
	if err != nil {
		t.Fatalf("LoadCatalog(ddl): %v", err)
	}
	if ddl.Source != "meta_fallback" {
		t.Fatalf("ddl source = %q, want meta_fallback", ddl.Source)
	}
	if !strings.Contains(ddl.DDL, `CREATE TABLE "PUBLIC"."USERS"`) ||
		!strings.Contains(ddl.DDL, `"ID" INTEGER NOT NULL`) ||
		!strings.Contains(ddl.DDL, `PRIMARY KEY ("ID")`) {
		t.Fatalf("unexpected synthesized H2 DDL:\n%s", ddl.DDL)
	}
	if !slices.Contains(metaOps, "columns") || !slices.Contains(metaOps, "indexes") {
		t.Fatalf("expected meta_fallback calls for columns and indexes, got %v", metaOps)
	}
}

func TestBuildSuggestedConfigOracleAddressMode(t *testing.T) {
	raw := &SiteInspectionResult{
		Runtime: &RuntimeInfo{Language: "java", Version: "17.0.10", OS: "Linux"},
		Candidates: []DiscoveredDatabaseCandidate{
			{
				SourceType:   "config_file",
				SourceDetail: "/app/application.properties",
				Confidence:   "medium",
				URL:          "jdbc:oracle:thin:scott/tiger123@//ora.local:1521/ORCLPDB1",
			},
			{
				SourceType:   "config_file",
				SourceDetail: "/app/legacy.properties",
				Confidence:   "medium",
				URL:          "jdbc:oracle:thin:@ora.local:1522:XE",
			},
		},
	}

	got := NormalizeSiteInspection("site-ora", "java", raw, nil)
	if len(got.Candidates) != 2 {
		t.Fatalf("candidates len = %d, want 2", len(got.Candidates))
	}

	wantModes := map[string]string{
		"ORCLPDB1": "service",
		"XE":       "sid",
	}
	for _, cand := range got.Candidates {
		cfg := cand.SuggestedConfig
		wantMode, ok := wantModes[cfg.Database]
		if !ok {
			t.Fatalf("unexpected candidate database %q", cfg.Database)
		}
		if cfg.Oracle == nil || cfg.Oracle.AddressMode != wantMode {
			t.Fatalf("db=%s cfg.Oracle = %+v, want AddressMode=%q", cfg.Database, cfg.Oracle, wantMode)
		}
		if cfg.Java != nil && cfg.Java.OracleAddressMode != "" {
			t.Fatalf("db=%s cfg.Java.OracleAddressMode = %q, want empty", cfg.Database, cfg.Java.OracleAddressMode)
		}
		addrMode, loginMode := cfg.EffectiveOracleOptions()
		if addrMode != wantMode || loginMode != "" {
			t.Fatalf("db=%s EffectiveOracleOptions() = (%q, %q), want (%q, %q)", cfg.Database, addrMode, loginMode, wantMode, "")
		}
	}

	nonJavaCfg := BuildSuggestedConfig(
		"php",
		DiscoveredDatabaseCandidate{
			URL: "oracle://scott:tiger@ora.local:1521/ORCLPDB1",
		},
		nil,
	)
	if nonJavaCfg.Java != nil {
		t.Fatalf("non-java cfg.Java = %+v, want nil", nonJavaCfg.Java)
	}
}
