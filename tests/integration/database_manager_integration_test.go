package integration_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
)

func TestDatabaseManagerDockerIntegration(t *testing.T) {
	javaMatrixRequireDocker(t)
	requireContainerMatrixTimeoutBudget(t, 15*time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 28*time.Minute)
	defer cancel()

	stack := startDatabaseLabStack(t, ctx)

	t.Run("java_tomcat_jdk17_and_jdk8", func(t *testing.T) {
		runDatabaseLabJavaSuite(t, ctx, stack)
	})
	t.Run("node_wire_pg_mysql_and_sqlite_cli_missing", func(t *testing.T) {
		runDatabaseLabNodeSuite(t, ctx, stack)
	})
	t.Run("php_apache_sqlite_and_drivers", func(t *testing.T) {
		runDatabaseLabPHPSuite(t, ctx, stack)
	})
	t.Run("dotnet_sdk8_provider_missing_and_dynamic_alc", func(t *testing.T) {
		runDatabaseLabDotNetSuite(t, ctx, stack)
	})
	t.Run("optional_commercial_and_xinchuang_hooks", func(t *testing.T) {
		runDatabaseLabOptionalCommercialHooks(t, ctx, stack)
	})
	t.Run("db_inspector_discover_and_query", func(t *testing.T) {
		runDatabaseLabInspectorSuite(t, ctx, stack)
	})
}

func runDatabaseLabJavaSuite(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	pgJar := ensureJDBCJar(t, jdbcArtifactSpec{
		filename: "postgresql-42.7.4.jar",
		localGlobs: []string{
			".m2/repository/org/postgresql/postgresql/42.*/postgresql-42.*.jar",
			".m2/repository/repository-bak/org/postgresql/postgresql/42.*/postgresql-42.*.jar",
		},
		mavenPaths: []string{
			"org/postgresql/postgresql/42.7.4/postgresql-42.7.4.jar",
		},
		driverClass: "org.postgresql.Driver",
	})
	mysqlJar := ensureJDBCJar(t, jdbcArtifactSpec{
		filename: "mysql-connector-j-8.4.0.jar",
		localGlobs: []string{
			".m2/repository/com/mysql/mysql-connector-j/8.*/mysql-connector-j-8.*.jar",
			".m2/repository/repository-bak/com/mysql/mysql-connector-j/8.*/mysql-connector-j-8.*.jar",
		},
		mavenPaths: []string{
			"com/mysql/mysql-connector-j/8.4.0/mysql-connector-j-8.4.0.jar",
		},
		driverClass: "com.mysql.cj.jdbc.Driver",
	})
	sqliteJar := ensureJDBCJar(t, jdbcArtifactSpec{
		filename: "sqlite-jdbc-3.46.1.3.jar",
		localGlobs: []string{
			".m2/repository/org/xerial/sqlite-jdbc/3.*/sqlite-jdbc-3.*.jar",
			".m2/repository/repository-bak/org/xerial/sqlite-jdbc/3.*/sqlite-jdbc-3.*.jar",
		},
		mavenPaths: []string{
			"org/xerial/sqlite-jdbc/3.46.1.3/sqlite-jdbc-3.46.1.3.jar",
		},
		driverClass: "org.sqlite.JDBC",
	})

	tomcat17Ctr, tomcat17URL := startTomcatDBContainer(t, ctx, dbLabTomcat17Image, stack.netw)
	site17, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-Tomcat-JDK17", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(tomcat17): %v", err)
	}
	deployJavaScriptToTomcat(t, ctx, env, site17.ID, tomcat17Ctr, tomcat17URL, "noone.jsp")

	remotePGJar := "/tmp/noone-jdbc/postgresql.jar"
	remoteMySQLJar := "/tmp/noone-jdbc/mysql.jar"
	remoteSQLiteJar := "/tmp/noone-jdbc/sqlite.jar"
	for _, up := range []struct {
		local  string
		remote string
	}{
		{pgJar, remotePGJar},
		{mysqlJar, remoteMySQLJar},
		{sqliteJar, remoteSQLiteJar},
	} {
		if _, err := env.svc.FileUploadLocal(ctx, actor, site17.ID, up.remote, up.local, true, 128*1024, nil); err != nil {
			t.Fatalf("FileUploadLocal(%s -> %s): %v", up.local, up.remote, err)
		}
	}

	pgInsp, err := env.svc.InspectDatabaseDrivers(ctx, actor, site17.ID, dbmanager.EnginePostgreSQL, []string{remotePGJar, remoteMySQLJar, remoteSQLiteJar})
	if err != nil {
		t.Fatalf("InspectDatabaseDrivers(tomcat17): %v", err)
	}
	if pgInsp.Runtime.Language != "java" || pgInsp.Runtime.ClassMajor < 61 {
		t.Fatalf("unexpected Java 17 driver runtime info: %+v", pgInsp.Runtime)
	}
	if len(pgInsp.Jars) != 3 {
		t.Fatalf("expected 3 inspected JARs, got %d: %+v", len(pgInsp.Jars), pgInsp.Jars)
	}
	for _, j := range pgInsp.Jars {
		if !j.Compatible || j.Size <= 1024 {
			t.Fatalf("expected compatible uploaded JAR %s: %+v", j.Path, j)
		}
	}

	t.Run("jdk8_driver_jvm_incompatible", func(t *testing.T) {
		tomcat8Ctr, tomcat8URL := startTomcatDBContainer(t, ctx, dbLabTomcat8Image, stack.netw)
		site8, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-Tomcat-JDK8", Runtime: "java"})
		if err != nil {
			t.Fatalf("CreateSite(tomcat8): %v", err)
		}
		deployJavaScriptToTomcat(t, ctx, env, site8.ID, tomcat8Ctr, tomcat8URL, "noone.jsp")

		fakeDriver := "com.noone.test.FakeJdk17Driver"
		fakeJarPath := "/tmp/noone-jdbc/fake-jdk17.jar"
		if _, err := env.svc.FileMkdir(ctx, actor, site8.ID, fsmanager.MkdirRequest{Path: "/tmp/noone-jdbc", CreateParents: true}); err != nil {
			t.Fatalf("FileMkdir(/tmp/noone-jdbc): %v", err)
		}
		if _, err := env.svc.FileWrite(ctx, actor, site8.ID, fsmanager.WriteRequest{
			Path:      fakeJarPath,
			Content:   buildSyntheticJDK17DriverJar(t, fakeDriver),
			Overwrite: true,
		}); err != nil {
			t.Fatalf("FileWrite(fake-jdk17.jar): %v", err)
		}

		insp8, err := env.svc.InspectDatabaseDrivers(ctx, actor, site8.ID, dbmanager.EnginePostgreSQL, []string{fakeJarPath})
		if err != nil {
			t.Fatalf("InspectDatabaseDrivers(jdk8): %v", err)
		}
		if insp8.Runtime.ClassMajor != 52 {
			t.Fatalf("expected JDK 8 class_major=52, got %+v", insp8.Runtime)
		}
		if len(insp8.Jars) != 1 || insp8.Jars[0].Compatible || insp8.Jars[0].ClassMajors[fakeDriver] != 61 {
			t.Fatalf("expected incompatible JDK 17 synthetic jar report on JDK 8, got %+v", insp8.Jars)
		}

		incompatConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site8.ID, dbmanager.ConnectionConfig{
			Name:     "jdk8-incompat-pg",
			Engine:   dbmanager.EnginePostgreSQL,
			Host:     dbLabPGHost,
			Port:     5432,
			Database: dbLabPGDB,
			Username: dbLabPGUser,
			Password: dbLabPGPass,
			SSLMode:  "disable",
			Java: &dbmanager.JavaConnectionOptions{
				DriverClass: fakeDriver,
				DriverLibs:  []string{fakeJarPath},
			},
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(incompat): %v", err)
		}
		_, testErr := env.svc.TestDatabaseConnection(ctx, actor, site8.ID, incompatConn.ID)
		assertDBErrorCode(t, testErr, dbmanager.CodeDriverJVMIncompatible, "jdk8 synthetic major=61 jar")
	})

	pgConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site17.ID, dbmanager.ConnectionConfig{
		Name:     "java-pg16",
		Engine:   dbmanager.EnginePostgreSQL,
		Host:     dbLabPGHost,
		Port:     5432,
		Database: dbLabPGDB,
		Schema:   "public",
		Username: dbLabPGUser,
		Password: dbLabPGPass,
		SSLMode:  "disable",
		Java: &dbmanager.JavaConnectionOptions{
			DriverClass: "org.postgresql.Driver",
			DriverLibs:  []string{remotePGJar},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(java-pg): %v", err)
	}
	mysqlConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site17.ID, dbmanager.ConnectionConfig{
		Name:     "java-mysql84",
		Engine:   dbmanager.EngineMySQL,
		Host:     dbLabMySQLHost,
		Port:     3306,
		Database: dbLabMySQLDB,
		Username: dbLabMySQLUser,
		Password: dbLabMySQLPass,
		SSLMode:  "disabled",
		Properties: map[string]string{
			"allowPublicKeyRetrieval": "true",
		},
		Java: &dbmanager.JavaConnectionOptions{
			DriverClass: "com.mysql.cj.jdbc.Driver",
			DriverLibs:  []string{remoteMySQLJar},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(java-mysql): %v", err)
	}

	badPG, err := env.svc.CreateDatabaseConnection(ctx, actor, site17.ID, dbmanager.ConnectionConfig{
		Name:     "java-pg-bad-auth",
		Engine:   dbmanager.EnginePostgreSQL,
		Host:     dbLabPGHost,
		Port:     5432,
		Database: dbLabPGDB,
		Username: dbLabPGUser,
		Password: "wrong-password-123",
		SSLMode:  "disable",
		Java:     &dbmanager.JavaConnectionOptions{DriverClass: "org.postgresql.Driver", DriverLibs: []string{remotePGJar}},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(bad-pg): %v", err)
	}
	_, badPGErr := env.svc.TestDatabaseConnection(ctx, actor, site17.ID, badPG.ID)
	assertDBErrorCode(t, badPGErr, dbmanager.CodeAuthFailed, "java pg wrong password")

	badMySQL, err := env.svc.CreateDatabaseConnection(ctx, actor, site17.ID, dbmanager.ConnectionConfig{
		Name:       "java-mysql-bad-auth",
		Engine:     dbmanager.EngineMySQL,
		Host:       dbLabMySQLHost,
		Port:       3306,
		Database:   dbLabMySQLDB,
		Username:   dbLabMySQLUser,
		Password:   "wrong-password-123",
		SSLMode:    "disabled",
		Properties: map[string]string{"allowPublicKeyRetrieval": "true"},
		Java:       &dbmanager.JavaConnectionOptions{DriverClass: "com.mysql.cj.jdbc.Driver", DriverLibs: []string{remoteMySQLJar}},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(bad-mysql): %v", err)
	}
	_, badMySQLErr := env.svc.TestDatabaseConnection(ctx, actor, site17.ID, badMySQL.ID)
	assertDBErrorCode(t, badMySQLErr, dbmanager.CodeAuthFailed, "java mysql wrong password")

	for _, tc := range []struct {
		name     string
		conn     *dbmanager.Connection
		schema   string
		sleepSQL string
	}{
		{name: "postgresql", conn: pgConn, schema: "public", sleepSQL: "SELECT pg_sleep(10)"},
		{name: "mysql", conn: mysqlConn, schema: dbLabMySQLDB, sleepSQL: "SELECT SLEEP(10)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testRes, err := env.svc.TestDatabaseConnection(ctx, actor, site17.ID, tc.conn.ID)
			if err != nil || !testRes.OK {
				t.Fatalf("TestDatabaseConnection(%s): res=%+v err=%v", tc.name, testRes, err)
			}

			sessRes, err := env.svc.OpenDatabaseSession(ctx, actor, site17.ID, tc.conn.ID, false)
			if err != nil || sessRes.SessionID == "" {
				t.Fatalf("OpenDatabaseSession(%s): res=%+v err=%v", tc.name, sessRes, err)
			}
			defer func() { _ = env.svc.CloseDatabaseSession(ctx, actor, site17.ID, tc.conn.ID, sessRes.SessionID) }()

			assertFullCatalogSuite(t, ctx, env, actor, site17.ID, tc.conn, sessRes.SessionID, tc.schema)
			assertTypeFidelityQuery(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID)
			assertInteractiveTransaction(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, 8001)
			assertCursorPagination(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, 25, 5)
			assertConcurrentCancel(t, ctx, env, actor, stack, site17.ID, tc.conn.ID, tc.conn.Engine, tc.sleepSQL)
			assertAtomicMutateBatch(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, tc.schema, 9001)
		})
	}

	t.Run("meta_fallback", func(t *testing.T) {
		fbConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site17.ID, dbmanager.ConnectionConfig{
			Name:        "java-pg-meta-fallback",
			Engine:      dbmanager.EngineOracle,
			URLOverride: fmt.Sprintf("jdbc:postgresql://%s:5432/%s?sslmode=disable", dbLabPGHost, dbLabPGDB),
			Username:    dbLabPGUser,
			Password:    dbLabPGPass,
			Java: &dbmanager.JavaConnectionOptions{
				DriverClass: "org.postgresql.Driver",
				DriverLibs:  []string{remotePGJar},
			},
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(meta-fallback): %v", err)
		}
		fbRes, err := env.svc.LoadDatabaseCatalog(ctx, actor, site17.ID, fbConn.ID, dbmanager.CatalogRequest{
			Action:  "objects",
			Schema:  "public",
			Refresh: true,
		})
		if err != nil {
			t.Fatalf("LoadDatabaseCatalog(meta_fallback): %v", err)
		}
		if fbRes.Source != "meta_fallback" {
			t.Fatalf("meta_fallback expected source=meta_fallback, got %+v", fbRes)
		}
		foundUsers := false
		for _, item := range fbRes.Objects {
			if strings.EqualFold(item.Name, "users") {
				foundUsers = true
				break
			}
		}
		if !foundUsers {
			t.Fatalf("meta_fallback objects missing users table: %+v", fbRes.Objects)
		}
	})

	t.Run("background_exports_csv_json_jsonl_sql", func(t *testing.T) {
		assertBackgroundExports(t, ctx, env, actor, site17.ID, pgConn.ID)
	})

	t.Run("mcp_four_tools_and_guardrails", func(t *testing.T) {
		assertMCPDatabaseToolsEndToEnd(t, ctx, env, actor, site17.ID, pgConn, remoteSQLiteJar)
	})

	// Touching WEB-INF/web.xml triggers a Tomcat ROOT context reload so EndpointID/BootInstanceID drift.
	t.Run("worker_affinity_lost", func(t *testing.T) {
		affSess, err := env.svc.OpenDatabaseSession(ctx, actor, site17.ID, pgConn.ID, false)
		if err != nil || affSess.SessionID == "" {
			t.Fatalf("OpenDatabaseSession(affinity): res=%+v err=%v", affSess, err)
		}
		if _, err := env.svc.QueryDatabase(ctx, actor, site17.ID, pgConn.ID, dbmanager.QueryRequest{
			SessionID:   affSess.SessionID,
			SQL:         "SELECT 1",
			SkipHistory: true,
		}); err != nil {
			t.Fatalf("initial query on affinity session failed: %v", err)
		}

		reloadedWebXML := fmt.Sprintf(
			"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<web-app xmlns=\"https://jakarta.ee/xml/ns/jakartaee\" version=\"6.0\"><!-- reload-%d --></web-app>\n",
			time.Now().UnixNano(),
		)
		if err := tomcat17Ctr.CopyToContainer(ctx, []byte(reloadedWebXML), tomcatWebappsRoot+"/WEB-INF/web.xml", 0o644); err != nil {
			t.Fatalf("rewrite WEB-INF/web.xml for context reload: %v", err)
		}
		_, _, _ = tomcat17Ctr.Exec(ctx, []string{"sh", "-c", "touch -d '+10 seconds' " + tomcatWebappsRoot + "/WEB-INF/web.xml || touch " + tomcatWebappsRoot + "/WEB-INF/web.xml"})

		var driftErr error
		_ = pollUntil(ctx, 1500*time.Millisecond, 30*time.Second, func() (bool, error) {
			_, driftErr = env.svc.QueryDatabase(ctx, actor, site17.ID, pgConn.ID, dbmanager.QueryRequest{
				SessionID:   affSess.SessionID,
				SQL:         "SELECT 1",
				SkipHistory: true,
			})
			var dbErr *dbmanager.Error
			return errors.As(driftErr, &dbErr) && dbErr.Code == dbmanager.CodeWorkerAffinityLost, nil
		})
		assertDBErrorCode(t, driftErr, dbmanager.CodeWorkerAffinityLost, "tomcat context reload worker drift")
	})
}

func runDatabaseLabNodeSuite(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-Node22", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite(nodejs): %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "cjs"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(nodejs, cjs): %v", err)
	}

	nodeCtr, baseURL := startNodeDBLabContainer(t, ctx, stack, gen.Content, nil, nil, nil)
	endpoint := baseURL + "/noone"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(nodejs): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(nodejs): %v\n%s", err, readContainerLogs(nodeCtr))
	}

	t.Run("pg_wire_v3", func(t *testing.T) {
		pgConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
			Name:     "node-pg-wire",
			Engine:   dbmanager.EnginePostgreSQL,
			Host:     dbLabPGHost,
			Port:     5432,
			Database: dbLabPGDB,
			Schema:   "public",
			Username: dbLabPGUser,
			Password: dbLabPGPass,
			SSLMode:  "disable",
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(node-pg): %v", err)
		}
		testRes, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, pgConn.ID)
		if err != nil || !testRes.OK {
			t.Fatalf("TestDatabaseConnection(node-pg): res=%+v err=%v", testRes, err)
		}

		sessRes, err := env.svc.OpenDatabaseSession(ctx, actor, site.ID, pgConn.ID, false)
		if err != nil || sessRes.SessionID == "" {
			t.Fatalf("OpenDatabaseSession(node-pg): res=%+v err=%v", sessRes, err)
		}
		defer func() { _ = env.svc.CloseDatabaseSession(ctx, actor, site.ID, pgConn.ID, sessRes.SessionID) }()

		paramRes, err := env.svc.QueryDatabase(ctx, actor, site.ID, pgConn.ID, dbmanager.QueryRequest{
			SessionID: sessRes.SessionID,
			SQL:       "SELECT id, email, label, big_id, note FROM users WHERE id = $1 AND name = $2",
			Params: []dbmanager.BindParam{
				{Kind: "int", Value: "1"},
				{Kind: "string", Value: "Alice"},
			},
		})
		if err != nil || len(paramRes.Rows) != 1 || paramRes.Rows[0][2] != nil || fmt.Sprint(paramRes.Rows[0][3]) != "9007199254740993" {
			t.Fatalf("node pg extended query mismatch: res=%+v err=%v", paramRes, err)
		}

		assertTypeFidelityQuery(t, ctx, env, actor, site.ID, pgConn.ID, sessRes.SessionID)
		assertCursorPagination(t, ctx, env, actor, site.ID, pgConn.ID, sessRes.SessionID, 25, 5)
		assertConcurrentCancel(t, ctx, env, actor, stack, site.ID, pgConn.ID, dbmanager.EnginePostgreSQL, "SELECT pg_sleep(10)")
		assertAtomicMutateBatch(t, ctx, env, actor, site.ID, pgConn.ID, sessRes.SessionID, "public", 9101)
	})

	t.Run("mysql_wire_v10", func(t *testing.T) {
		mysqlConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
			Name:     "node-mysql-wire",
			Engine:   dbmanager.EngineMySQL,
			Host:     dbLabMySQLHost,
			Port:     3306,
			Database: dbLabMySQLDB,
			Username: dbLabMySQLUser,
			Password: dbLabMySQLPass,
			SSLMode:  "disabled",
			NodeJS: &dbmanager.NodeJSConnectionOptions{
				AllowPublicKeyRetrieval: true,
			},
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(node-mysql): %v", err)
		}
		testRes, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, mysqlConn.ID)
		if err != nil || !testRes.OK {
			t.Fatalf("TestDatabaseConnection(node-mysql): res=%+v err=%v", testRes, err)
		}

		sessRes, err := env.svc.OpenDatabaseSession(ctx, actor, site.ID, mysqlConn.ID, false)
		if err != nil || sessRes.SessionID == "" {
			t.Fatalf("OpenDatabaseSession(node-mysql): res=%+v err=%v", sessRes, err)
		}
		defer func() { _ = env.svc.CloseDatabaseSession(ctx, actor, site.ID, mysqlConn.ID, sessRes.SessionID) }()

		paramRes, err := env.svc.QueryDatabase(ctx, actor, site.ID, mysqlConn.ID, dbmanager.QueryRequest{
			SessionID: sessRes.SessionID,
			SQL:       "SELECT id, email, label, big_id, note FROM users WHERE id = ? AND name = ?",
			Params: []dbmanager.BindParam{
				{Kind: "int", Value: "1"},
				{Kind: "string", Value: "Alice"},
			},
		})
		if err != nil || len(paramRes.Rows) != 1 || paramRes.Rows[0][2] != nil || fmt.Sprint(paramRes.Rows[0][3]) != "9007199254740993" {
			t.Fatalf("node mysql COM_STMT query mismatch: res=%+v err=%v", paramRes, err)
		}

		assertTypeFidelityQuery(t, ctx, env, actor, site.ID, mysqlConn.ID, sessRes.SessionID)
		assertConcurrentCancel(t, ctx, env, actor, stack, site.ID, mysqlConn.ID, dbmanager.EngineMySQL, "SELECT SLEEP(10)")
	})

	t.Run("sqlite_cli_missing", func(t *testing.T) {
		builtinConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
			Name:   "node-sqlite-builtin",
			Engine: dbmanager.EngineSQLite,
			Path:   "/tmp/noone-node-builtin.sqlite",
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(node-sqlite-builtin): %v", err)
		}
		builtinRes, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, builtinConn.ID)
		if err != nil || !builtinRes.OK {
			t.Fatalf("TestDatabaseConnection(node-sqlite-builtin): res=%+v err=%v", builtinRes, err)
		}

		sqliteConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
			Name:   "node-sqlite-missing",
			Engine: dbmanager.EngineSQLite,
			Path:   "/tmp/noone-node.sqlite",
			NodeJS: &dbmanager.NodeJSConnectionOptions{
				Backend: "sqlite_cli",
			},
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(node-sqlite): %v", err)
		}
		_, testErr := env.svc.TestDatabaseConnection(ctx, actor, site.ID, sqliteConn.ID)
		assertDBErrorCode(t, testErr, dbmanager.CodeCLIMissing, "node:22-bookworm-slim with explicit sqlite_cli backend and without sqlite3 CLI")
	})
}

func runDatabaseLabPHPSuite(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-PHP84", Runtime: "php"})
	if err != nil {
		t.Fatalf("CreateSite(php): %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "standalone"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(php): %v", err)
	}

	phpCtr, err := testcontainers.Run(ctx, dbLabPHPImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		tcnetwork.WithNetwork(nil, stack.netw),
		testcontainers.WithExposedPorts("80/tcp"),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(phpMatrixBusinessPage),
				ContainerFilePath: "/var/www/html/health.php",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(gen.Content),
				ContainerFilePath: "/var/www/html/noone.php",
				FileMode:          0o644,
			},
		),
		withLoopbackPortBindings("80/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health.php").
				WithPort("80/tcp").
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithStartupTimeout(90*time.Second),
		),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
	)
	testcontainers.CleanupContainer(t, phpCtr)
	if err != nil {
		t.Fatalf("start php container (%s): %v\n%s", dbLabPHPImage, err, readContainerLogs(phpCtr))
	}

	endpoint := containerHTTPBaseURL(t, ctx, phpCtr, "80/tcp") + "/noone.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(php): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(php): %v\n%s", err, readContainerLogs(phpCtr))
	}

	insp, err := env.svc.InspectDatabaseDrivers(ctx, actor, site.ID, dbmanager.EngineSQLite, nil)
	if err != nil || insp.Runtime.Language != "php" {
		t.Fatalf("InspectDatabaseDrivers(php): insp=%+v err=%v", insp, err)
	}
	hasSQLite, hasPG, hasMySQL := false, false, false
	for _, b := range insp.Backends {
		if !b.Available {
			continue
		}
		if slices.Contains(b.Engines, dbmanager.EngineSQLite) {
			hasSQLite = true
		}
		if slices.Contains(b.Engines, dbmanager.EnginePostgreSQL) {
			hasPG = true
		}
		if slices.Contains(b.Engines, dbmanager.EngineMySQL) {
			hasMySQL = true
		}
	}
	if !hasSQLite {
		t.Fatalf("php:8.4-apache expected pdo_sqlite or sqlite3 available, got backends=%+v", insp.Backends)
	}

	sqliteConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
		Name:   "php-sqlite",
		Engine: dbmanager.EngineSQLite,
		Path:   "/tmp/noone-php-lab.sqlite",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(php-sqlite): %v", err)
	}
	if res, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, sqliteConn.ID); err != nil || !res.OK {
		t.Fatalf("TestDatabaseConnection(php-sqlite): res=%+v err=%v", res, err)
	}

	if _, err := env.svc.ExecuteDatabase(ctx, actor, site.ID, sqliteConn.ID, dbmanager.ExecuteRequest{
		Atomic: true,
		Statements: []string{
			"CREATE TABLE items (id INTEGER PRIMARY KEY, email TEXT UNIQUE NOT NULL, label TEXT, big_id TEXT, payload BLOB, note TEXT)",
			"INSERT INTO items (id, email, label, big_id, payload, note) VALUES (1, 'alice@php.local', NULL, '9007199254740993', X'000102FEFF', '中文🚀')",
		},
	}); err != nil {
		t.Fatalf("php sqlite setup failed: %v", err)
	}

	if _, err := env.svc.QueryDatabase(ctx, actor, site.ID, sqliteConn.ID, dbmanager.QueryRequest{
		SQL: "INSERT INTO items (id, email, label, big_id, payload, note) VALUES (?, ?, ?, ?, ?, ?)",
		Params: []dbmanager.BindParam{
			{Kind: "int", Value: "2"},
			{Kind: "string", Value: "bob@php.local"},
			{Kind: "string", Value: "NULL"},
			{Kind: "string", Value: "9007199254740993"},
			{Kind: "binary", Value: base64.StdEncoding.EncodeToString([]byte{0x00, 0x01, 0x02, 0xfe, 0xff})},
			{Kind: "string", Value: "literal NULL check"},
		},
		SkipHistory: true,
	}); err != nil {
		t.Fatalf("php sqlite parameterized insert failed: %v", err)
	}

	qRes, err := env.svc.QueryDatabase(ctx, actor, site.ID, sqliteConn.ID, dbmanager.QueryRequest{
		SQL: "SELECT id, label, big_id, payload, note FROM items ORDER BY id",
	})
	if err != nil || len(qRes.Rows) != 2 {
		t.Fatalf("php sqlite query failed: res=%+v err=%v", qRes, err)
	}
	if qRes.Rows[0][1] != nil || qRes.Rows[1][1] != "NULL" || fmt.Sprint(qRes.Rows[0][2]) != "9007199254740993" || fmt.Sprint(qRes.Rows[0][4]) != "中文🚀" {
		t.Fatalf("php sqlite fidelity mismatch: rows=%+v", qRes.Rows)
	}
	binCell, ok := qRes.Rows[1][3].(map[string]any)
	if !ok {
		t.Fatalf("php sqlite expected $bin cell, got %#v", qRes.Rows[1][3])
	}
	decBin, err := base64.StdEncoding.DecodeString(fmt.Sprint(binCell["$bin"]))
	if err != nil || !bytes.Equal(decBin, []byte{0x00, 0x01, 0x02, 0xfe, 0xff}) {
		t.Fatalf("php sqlite binary mismatch: %x err=%v", decBin, err)
	}

	_, batchErr := env.svc.ExecuteDatabase(ctx, actor, site.ID, sqliteConn.ID, dbmanager.ExecuteRequest{
		Atomic: true,
		Statements: []string{
			"INSERT INTO items (id, email, label, big_id, note) VALUES (3, 'temp@php.local', 'ok', '1', 'rollback')",
			"INSERT INTO items (id, email, label, big_id, note) VALUES (4, 'alice@php.local', 'dup', '2', 'conflict')",
		},
	})
	assertDBErrorCode(t, batchErr, dbmanager.CodeConstraintViolation, "php sqlite atomic batch conflict")
	rbChk, err := env.svc.QueryDatabase(ctx, actor, site.ID, sqliteConn.ID, dbmanager.QueryRequest{
		SQL:         "SELECT id FROM items WHERE id = 3",
		SkipHistory: true,
	})
	if err != nil || len(rbChk.Rows) != 0 {
		t.Fatalf("php sqlite atomic batch did not roll back row 3: res=%+v err=%v", rbChk, err)
	}

	pgConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
		Name:     "php-pg",
		Engine:   dbmanager.EnginePostgreSQL,
		Host:     dbLabPGHost,
		Port:     5432,
		Database: dbLabPGDB,
		Username: dbLabPGUser,
		Password: dbLabPGPass,
		SSLMode:  "disable",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(php-pg): %v", err)
	}
	if hasPG {
		if res, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, pgConn.ID); err != nil || !res.OK {
			t.Fatalf("php PG connection failed despite available extension: res=%+v err=%v", res, err)
		}
	} else {
		_, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, pgConn.ID)
		assertDBErrorCode(t, err, dbmanager.CodeDriverMissing, "php:8.4-apache without pdo_pgsql/pgsql")
	}

	mysqlConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
		Name:     "php-mysql",
		Engine:   dbmanager.EngineMySQL,
		Host:     dbLabMySQLHost,
		Port:     3306,
		Database: dbLabMySQLDB,
		Username: dbLabMySQLUser,
		Password: dbLabMySQLPass,
		SSLMode:  "disabled",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(php-mysql): %v", err)
	}
	if hasMySQL {
		if res, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, mysqlConn.ID); err != nil || !res.OK {
			t.Fatalf("php MySQL connection failed despite available extension: res=%+v err=%v", res, err)
		}
	} else {
		_, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, mysqlConn.ID)
		assertDBErrorCode(t, err, dbmanager.CodeDriverMissing, "php:8.4-apache without pdo_mysql/mysqli")
	}
}

func runDatabaseLabDotNetSuite(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	root := dotnetMatrixTestdataDir(t)
	dfRaw := string(dotnetReadTestdataFile(t, root, "aspnetcore.Dockerfile"))
	df := strings.ReplaceAll(dfRaw, "${SDK_IMAGE}", dbLabDotNet8Image)
	df = strings.ReplaceAll(df, "${TFM}", "net8.0")

	archive, tag := dotnetBuildContextArchive(t, df, map[string][]byte{
		"Host.csproj":       dotnetReadTestdataFile(t, root, "Host.csproj"),
		"Middleware.csproj": dotnetReadTestdataFile(t, root, "Middleware.csproj"),
		"Program.cs":        dotnetReadTestdataFile(t, root, "Program.cs"),
	})

	req := testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			ContextArchive: archive,
			Dockerfile:     "Dockerfile",
			Repo:           "noone-dotnet-aspnetcore-matrix",
			Tag:            tag,
			KeepImage:      true,
			BuildLogWriter: os.Stderr,
		},
		Networks:     []string{stack.netw.Name},
		ExposedPorts: []string{dotnetMatrixPort},
		Env: map[string]string{
			"SERVICE_NAME": "dotnet-db-lab-net8",
		},
		WaitingFor: wait.ForHTTP(dotnetMatrixBusinessPath).
			WithPort(dotnetMatrixPort).
			WithForcedIPv4LocalHost().
			WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
			WithResponseMatcher(javaMatrixBusinessResponseOK).
			WithPollInterval(time.Second).
			WithStartupTimeout(dotnetMatrixStartWait),
		Labels: map[string]string{"org.noone.test.scope": "database-integration"},
	}

	ctr, err := testcontainers.Run(ctx, "",
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.CustomizeRequest(testcontainers.GenericContainerRequest{ContainerRequest: req}),
		withLoopbackPortBindings(dotnetMatrixPort),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start dotnet 8 container: %v\n%s", err, readContainerLogs(ctr))
	}
	baseURL := containerHTTPBaseURL(t, ctx, ctr, dotnetMatrixPort)
	dnCtr := &dotnetAspNetCoreContainer{ctr: ctr, baseURL: baseURL}

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-DotNet8", Runtime: "dotnet"})
	if err != nil {
		t.Fatalf("CreateSite(dotnet): %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "aspnet-core"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(dotnet): %v", err)
	}
	dnCtr.deployMiddleware(t, ctx, gen.Content)

	endpoint := baseURL + "/noone"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(dotnet): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(dotnet): %v\n%s", err, readContainerLogs(ctr))
	}

	missingConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
		Name:     "dotnet-pg-missing",
		Engine:   dbmanager.EnginePostgreSQL,
		Host:     dbLabPGHost,
		Port:     5432,
		Database: dbLabPGDB,
		Username: dbLabPGUser,
		Password: dbLabPGPass,
		SSLMode:  "disable",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(dotnet-pg-missing): %v", err)
	}
	_, missingErr := env.svc.TestDatabaseConnection(ctx, actor, site.ID, missingConn.ID)
	assertDBErrorCode(t, missingErr, dbmanager.CodeProviderMissing, "dotnet 8 without Npgsql provider")

	localNpgsqlDll := ensureNpgsqlNet8Dll(t)
	npgsqlDll := "/tmp/noone-dotnet-providers/Npgsql.dll"
	if _, err := env.svc.FileUploadLocal(ctx, actor, site.ID, npgsqlDll, localNpgsqlDll, true, 128*1024, nil); err != nil {
		t.Fatalf("FileUploadLocal(Npgsql.dll -> %s): %v", npgsqlDll, err)
	}

	insp, err := env.svc.InspectDatabaseDrivers(ctx, actor, site.ID, dbmanager.EnginePostgreSQL, []string{npgsqlDll})
	if err != nil || insp.Runtime.Language != "dotnet" {
		t.Fatalf("InspectDatabaseDrivers(dotnet+Npgsql): insp=%+v err=%v", insp, err)
	}

	pgConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
		Name:     "dotnet-pg-npgsql",
		Engine:   dbmanager.EnginePostgreSQL,
		Host:     dbLabPGHost,
		Port:     5432,
		Database: dbLabPGDB,
		Schema:   "public",
		Username: dbLabPGUser,
		Password: dbLabPGPass,
		SSLMode:  "disable",
		DotNet: &dbmanager.DotNetConnectionOptions{
			Provider:      "Npgsql",
			ProviderPaths: []string{npgsqlDll},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(dotnet-pg-npgsql): %v", err)
	}
	testRes, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, pgConn.ID)
	if err != nil || !testRes.OK {
		t.Fatalf("TestDatabaseConnection(dotnet-pg-npgsql): res=%+v err=%v", testRes, err)
	}
	qRes, err := env.svc.QueryDatabase(ctx, actor, site.ID, pgConn.ID, dbmanager.QueryRequest{
		SQL: "SELECT id, email, label, big_id, note FROM users ORDER BY id",
	})
	if err != nil || len(qRes.Rows) < 3 {
		t.Fatalf("dotnet Npgsql query failed: res=%+v err=%v", qRes, err)
	}
	if qRes.Rows[0][2] != nil || qRes.Rows[1][2] != "NULL" || fmt.Sprint(qRes.Rows[0][3]) != "9007199254740993" || fmt.Sprint(qRes.Rows[0][4]) != "中文🚀 café 日本語" {
		t.Fatalf("dotnet Npgsql fidelity mismatch: rows=%+v", qRes.Rows)
	}
}

func runDatabaseLabOptionalCommercialHooks(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	hooks := []struct {
		name   string
		engine string
		envKey string
		urlEnv string
		jarEnv string
	}{
		{name: "oracle", engine: dbmanager.EngineOracle, envKey: "NOONE_DB_LAB_ORACLE_IMAGE", urlEnv: "NOONE_DB_LAB_ORACLE_URL", jarEnv: "NOONE_DB_LAB_ORACLE_JAR"},
		{name: "opengauss", engine: dbmanager.EngineOpenGauss, envKey: "NOONE_DB_LAB_OPENGAUSS_IMAGE", urlEnv: "NOONE_DB_LAB_OPENGAUSS_URL", jarEnv: "NOONE_DB_LAB_OPENGAUSS_JAR"},
		{name: "dm", engine: dbmanager.EngineDM, envKey: "NOONE_DB_LAB_DM_IMAGE", urlEnv: "NOONE_DB_LAB_DM_URL", jarEnv: "NOONE_DB_LAB_DM_JAR"},
		{name: "kingbase", engine: dbmanager.EngineKingbase, envKey: "NOONE_DB_LAB_KINGBASE_IMAGE", urlEnv: "NOONE_DB_LAB_KINGBASE_URL", jarEnv: "NOONE_DB_LAB_KINGBASE_JAR"},
		{name: "gaussdb", engine: dbmanager.EngineGaussDB, envKey: "NOONE_DB_LAB_GAUSSDB_IMAGE", urlEnv: "NOONE_DB_LAB_GAUSSDB_URL", jarEnv: "NOONE_DB_LAB_GAUSSDB_JAR"},
		{name: "mssql", engine: dbmanager.EngineSQLServer, envKey: "NOONE_DB_LAB_MSSQL_IMAGE", urlEnv: "NOONE_DB_LAB_MSSQL_URL", jarEnv: "NOONE_DB_LAB_MSSQL_JAR"},
	}
	for _, h := range hooks {
		t.Run(h.name, func(t *testing.T) {
			image := strings.TrimSpace(os.Getenv(h.envKey))
			jdbcURL := strings.TrimSpace(os.Getenv(h.urlEnv))
			jarPath := strings.TrimSpace(os.Getenv(h.jarEnv))
			if image == "" && jdbcURL == "" {
				t.Skipf("optional %s lab hook not configured (set %s or %s + %s)", h.name, h.envKey, h.urlEnv, h.jarEnv)
			}
			if jdbcURL == "" || jarPath == "" {
				t.Skipf("optional %s lab hook requires %s and %s when enabled", h.name, h.urlEnv, h.jarEnv)
			}
			env := newTestEnv(t)
			actor := app.AdminActor()
			tomcatCtr, tomcatURL := startTomcatDBContainer(t, ctx, dbLabTomcat17Image, stack.netw)
			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-Optional-" + h.name, Runtime: "java"})
			if err != nil {
				t.Fatalf("CreateSite(%s): %v", h.name, err)
			}
			deployJavaScriptToTomcat(t, ctx, env, site.ID, tomcatCtr, tomcatURL, "noone.jsp")
			remoteJar := "/tmp/noone-jdbc/" + filepath.Base(jarPath)
			if _, err := env.svc.FileUploadLocal(ctx, actor, site.ID, remoteJar, jarPath, true, 128*1024, nil); err != nil {
				t.Fatalf("upload %s jar: %v", h.name, err)
			}
			conn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
				Name:        "optional-" + h.name,
				Engine:      h.engine,
				URLOverride: jdbcURL,
				Username:    strings.TrimSpace(os.Getenv("NOONE_DB_LAB_" + strings.ToUpper(h.name) + "_USER")),
				Password:    os.Getenv("NOONE_DB_LAB_" + strings.ToUpper(h.name) + "_PASS"),
				Java:        &dbmanager.JavaConnectionOptions{DriverLibs: []string{remoteJar}},
			})
			if err != nil {
				t.Fatalf("CreateDatabaseConnection(%s): %v", h.name, err)
			}
			res, err := env.svc.TestDatabaseConnection(ctx, actor, site.ID, conn.ID)
			if err != nil || !res.OK {
				t.Fatalf("TestDatabaseConnection(%s): res=%+v err=%v", h.name, res, err)
			}
		})
	}
}

func runDatabaseLabInspectorSuite(t *testing.T, ctx context.Context, stack *dbLabStack) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{Name: "DB-Lab-Inspector-Node", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite(inspector-nodejs): %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "cjs"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(inspector-nodejs, cjs): %v", err)
	}

	pgURL := fmt.Sprintf("postgres://%s:%s@%s:5432/%s?sslmode=disable", dbLabPGUser, dbLabPGPass, dbLabPGHost, dbLabPGDB)
	envFileContent := fmt.Sprintf("MYSQL_URL=mysql://%s:%s@%s:3306/%s\n", dbLabMySQLUser, dbLabMySQLPass, dbLabMySQLHost, dbLabMySQLDB)

	nodeCtr, baseURL := startNodeDBLabContainer(
		t,
		ctx,
		stack,
		gen.Content,
		map[string]string{"DATABASE_URL": pgURL},
		[]testcontainers.ContainerFile{{
			Reader:            strings.NewReader(envFileContent),
			ContainerFilePath: "/opt/noone/.env",
			FileMode:          0o644,
		}},
		[]string{"sh", "-c", "cd /opt/noone && exec node /opt/noone/server.cjs"},
	)

	endpoint := baseURL + "/noone"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(inspector-nodejs): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(inspector-nodejs): %v\n%s", err, readContainerLogs(nodeCtr))
	}

	inspRes, err := env.svc.InspectSiteDatabases(ctx, actor, site.ID, dbmanager.SiteInspectionRequest{
		Roots: []string{"/opt/noone"},
	})
	if err != nil {
		t.Fatalf("InspectSiteDatabases: %v", err)
	}
	var pgCand *dbmanager.DiscoveredDatabaseCandidate
	for i := range inspRes.Candidates {
		c := &inspRes.Candidates[i]
		if c.Engine == dbmanager.EnginePostgreSQL && c.Host == dbLabPGHost && c.Database == dbLabPGDB {
			pgCand = c
			break
		}
	}
	if pgCand == nil {
		t.Fatalf("db.inspector did not discover PostgreSQL candidate (%s/%s): %+v", dbLabPGHost, dbLabPGDB, inspRes.Candidates)
	}
	if pgCand.Password != dbLabPGPass || pgCand.SuggestedConfig.Password != dbLabPGPass {
		t.Fatalf("db.inspector omitted plaintext password: cand=%q suggested=%q", pgCand.Password, pgCand.SuggestedConfig.Password)
	}
	if pgCand.AlreadySaved {
		t.Fatalf("expected newly discovered PostgreSQL candidate AlreadySaved=false")
	}

	created, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, pgCand.SuggestedConfig)
	if err != nil {
		t.Fatalf("CreateDatabaseConnection from SuggestedConfig: %v", err)
	}

	rescan, err := env.svc.InspectSiteDatabases(ctx, actor, site.ID, dbmanager.SiteInspectionRequest{
		Roots: []string{"/opt/noone"},
	})
	if err != nil {
		t.Fatalf("InspectSiteDatabases(rescan): %v", err)
	}
	matched := false
	for _, c := range rescan.Candidates {
		if c.Engine == dbmanager.EnginePostgreSQL && c.Host == dbLabPGHost && c.AlreadySaved && c.MatchedConnectionID == created.ID {
			matched = true
			break
		}
	}
	if !matched {
		t.Fatalf("rescan did not mark discovered connection %s as AlreadySaved: %+v", created.ID, rescan.Candidates)
	}

	qr, err := env.svc.QueryDatabase(ctx, actor, site.ID, created.ID, dbmanager.QueryRequest{
		SQL: "SELECT COUNT(*) AS cnt FROM paging_items",
	})
	if err != nil || qr == nil || len(qr.Rows) != 1 || fmt.Sprint(qr.Rows[0][0]) == "0" {
		t.Fatalf("QueryDatabase on discovered connection failed: qr=%+v err=%v", qr, err)
	}
}
