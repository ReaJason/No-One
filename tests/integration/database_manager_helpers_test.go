package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/dbmanager"
	"noone/internal/mcpserver"
)

const (
	dbLabPGImage       = "postgres:16-alpine"
	dbLabMySQLImage    = "mysql:8.4"
	dbLabTomcat17Image = "tomcat:11.0-jdk17-temurin"
	dbLabTomcat8Image  = "tomcat:9.0.21-jdk8"
	dbLabNodeImage     = "node:22-bookworm-slim"
	dbLabPHPImage      = "php:8.4-apache"
	dbLabDotNet8Image  = "mcr.microsoft.com/dotnet/sdk:8.0"

	dbLabPGHost     = "pg-lab"
	dbLabPGDB       = "noonelab"
	dbLabPGUser     = "noone"
	dbLabPGPass     = "noone_pg_pass"
	dbLabMySQLHost  = "mysql-lab"
	dbLabMySQLDB    = "noonelab"
	dbLabMySQLUser  = "noone"
	dbLabMySQLPass  = "noone_mysql_pass"
	dbLabMySQLRootP = "noone_root_pass"
)

const dbLabNodeHostServerJS = `'use strict';
const http = require('http');
const mw = require('/opt/noone/noone-middleware.cjs');
const server = http.createServer((req, res) => {
  if (req.url === '/health') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end('{"ok":true}');
    return;
  }
  mw(req, res, () => {
    res.writeHead(404);
    res.end('not found');
  });
});
server.listen(8080, '0.0.0.0', () => console.log('NODE_DB_LAB_READY'));
`

type dbLabStack struct {
	netw  *testcontainers.DockerNetwork
	pg    *testcontainers.DockerContainer
	mysql *testcontainers.DockerContainer
}

func startDatabaseLabStack(t *testing.T, ctx context.Context) *dbLabStack {
	t.Helper()

	netw, err := tcnetwork.New(ctx)
	if err != nil {
		t.Fatalf("create shared docker bridge network: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
		defer cleanCancel()
		_ = netw.Remove(cleanCtx)
	})

	root := repoRoot(t)
	pgInitRaw, err := os.ReadFile(filepath.Join(root, "tests", "labs", "database", "postgres-init.sql"))
	if err != nil {
		t.Fatalf("read postgres init sql: %v", err)
	}
	mysqlInitRaw, err := os.ReadFile(filepath.Join(root, "tests", "labs", "database", "mysql-init.sql"))
	if err != nil {
		t.Fatalf("read mysql init sql: %v", err)
	}

	logger := tclog.TestLogger(t)
	var (
		pgCtr, mysqlCtr *testcontainers.DockerContainer
		pgErr, mysqlErr error
		wg              sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		pgCtr, pgErr = testcontainers.Run(ctx, dbLabPGImage,
			testcontainers.WithLogger(logger),
			tcnetwork.WithNetwork([]string{dbLabPGHost}, netw),
			testcontainers.WithEnv(map[string]string{
				"POSTGRES_DB":          dbLabPGDB,
				"POSTGRES_USER":        dbLabPGUser,
				"POSTGRES_PASSWORD":    dbLabPGPass,
				"POSTGRES_INITDB_ARGS": "--auth-host=scram-sha-256 --nosync",
			}),
			testcontainers.WithCmd("postgres", "-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"),
			testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
				hc.Tmpfs = map[string]string{"/var/lib/postgresql/data": "rw,size=256m"}
			}),
			testcontainers.WithFiles(testcontainers.ContainerFile{
				Reader:            bytes.NewReader(pgInitRaw),
				ContainerFilePath: "/docker-entrypoint-initdb.d/01-init.sql",
				FileMode:          0o644,
			}),
			testcontainers.WithExposedPorts("5432/tcp"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("database system is ready to accept connections").
					WithOccurrence(2).
					WithPollInterval(time.Second).
					WithStartupTimeout(120*time.Second),
			),
			testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
		)
	}()
	go func() {
		defer wg.Done()
		mysqlCtr, mysqlErr = testcontainers.Run(ctx, dbLabMySQLImage,
			testcontainers.WithLogger(logger),
			tcnetwork.WithNetwork([]string{dbLabMySQLHost}, netw),
			testcontainers.WithEnv(map[string]string{
				"MYSQL_DATABASE":           dbLabMySQLDB,
				"MYSQL_USER":               dbLabMySQLUser,
				"MYSQL_PASSWORD":           dbLabMySQLPass,
				"MYSQL_ROOT_PASSWORD":      dbLabMySQLRootP,
				"MYSQL_INITDB_SKIP_TZINFO": "1",
			}),
			testcontainers.WithCmd("--skip-log-bin", "--innodb-flush-log-at-trx-commit=2", "--innodb-doublewrite=0", "--mysqlx=0"),
			testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
				hc.Tmpfs = map[string]string{"/var/lib/mysql": "rw,size=512m"}
			}),
			testcontainers.WithFiles(testcontainers.ContainerFile{
				Reader:            bytes.NewReader(mysqlInitRaw),
				ContainerFilePath: "/docker-entrypoint-initdb.d/01-init.sql",
				FileMode:          0o644,
			}),
			testcontainers.WithExposedPorts("3306/tcp"),
			testcontainers.WithWaitStrategy(
				wait.ForLog("port: 3306  MySQL Community Server").
					WithPollInterval(time.Second).
					WithStartupTimeout(180*time.Second),
			),
			testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
		)
	}()
	wg.Wait()

	testcontainers.CleanupContainer(t, pgCtr)
	testcontainers.CleanupContainer(t, mysqlCtr)
	if pgErr != nil {
		t.Fatalf("start postgres (%s): %v\n%s", dbLabPGImage, pgErr, readContainerLogs(pgCtr))
	}
	if mysqlErr != nil {
		t.Fatalf("start mysql (%s): %v\n%s", dbLabMySQLImage, mysqlErr, readContainerLogs(mysqlCtr))
	}

	if err := pollUntil(ctx, time.Second, 60*time.Second, func() (bool, error) {
		code, _, execErr := mysqlCtr.Exec(ctx, []string{
			"env", "MYSQL_PWD=" + dbLabMySQLPass,
			"mysql", "-u" + dbLabMySQLUser, dbLabMySQLDB,
			"-e", "SELECT COUNT(*) FROM paging_items",
		})
		return execErr == nil && code == 0, nil
	}); err != nil {
		t.Fatalf("mysql init check failed: %v\n%s", err, readContainerLogs(mysqlCtr))
	}

	return &dbLabStack{
		netw:  netw,
		pg:    pgCtr,
		mysql: mysqlCtr,
	}
}

func dbLabCacheDir(t *testing.T) string {
	t.Helper()
	if cacheDir := strings.TrimSpace(os.Getenv("NOONE_DB_LAB_JAR_DIR")); cacheDir != "" {
		return cacheDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".cache", "noone", "db-lab-jars")
	}
	return t.TempDir()
}

func downloadCachedLabArtifact(t *testing.T, cacheDir, filename string, urls []string, minBytes int64) string {
	t.Helper()
	cachedPath := filepath.Join(cacheDir, filename)
	if info, err := os.Stat(cachedPath); err == nil && info.Size() >= minBytes {
		return cachedPath
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("mkdir lab artifact cache %s: %v", cacheDir, err)
	}
	cli := &http.Client{Timeout: 90 * time.Second}
	var lastErr error
	for _, targetURL := range urls {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, targetURL, http.NoBody)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := cli.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			_ = resp.Body.Close()
			lastErr = fmt.Errorf("GET %s: status %d", targetURL, resp.StatusCode)
			continue
		}
		tmpPath := cachedPath + fmt.Sprintf(".tmp.%d", time.Now().UnixNano())
		out, err := os.Create(tmpPath)
		if err != nil {
			_ = resp.Body.Close()
			t.Fatalf("create tmp artifact %s: %v", tmpPath, err)
		}
		n, copyErr := io.Copy(out, resp.Body)
		_ = resp.Body.Close()
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil || n < minBytes {
			_ = os.Remove(tmpPath)
			lastErr = fmt.Errorf("download %s: bytes=%d copy=%w close=%w", targetURL, n, copyErr, closeErr)
			continue
		}
		if err := os.Rename(tmpPath, cachedPath); err != nil {
			_ = os.Remove(tmpPath)
			t.Fatalf("rename downloaded artifact %s: %v", filename, err)
		}
		return cachedPath
	}
	t.Fatalf("unable to download lab artifact %s: %v", filename, lastErr)
	return ""
}

type jdbcArtifactSpec struct {
	filename    string
	localGlobs  []string
	mavenPaths  []string
	driverClass string
}

func ensureJDBCJar(t *testing.T, spec jdbcArtifactSpec) string {
	t.Helper()
	cacheDir := dbLabCacheDir(t)
	cachedPath := filepath.Join(cacheDir, spec.filename)
	if info, err := os.Stat(cachedPath); err == nil && info.Size() > 1024 {
		return cachedPath
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, relGlob := range spec.localGlobs {
			matches, _ := filepath.Glob(filepath.Join(home, relGlob))
			for _, match := range slices.Backward(matches) {
				if info, err := os.Stat(match); err == nil && info.Size() > 1024 {
					return match
				}
			}
		}
	}

	var repos []string
	if custom := strings.TrimSpace(os.Getenv("NOONE_SPRING_MATRIX_MAVEN_REPO")); custom != "" {
		repos = append(repos, strings.TrimRight(custom, "/"))
	}
	repos = append(repos,
		"https://repo1.maven.org/maven2",
		"https://maven-central.storage-download.googleapis.com/maven2",
	)
	var urls []string
	for _, repo := range repos {
		for _, relPath := range spec.mavenPaths {
			urls = append(urls, repo+"/"+strings.TrimLeft(relPath, "/"))
		}
	}
	return downloadCachedLabArtifact(t, cacheDir, spec.filename, urls, 1024)
}

func ensureNpgsqlNet8Dll(t *testing.T) string {
	t.Helper()
	cacheDir := dbLabCacheDir(t)
	dllPath := filepath.Join(cacheDir, "Npgsql-8.0.5-net8.0.dll")
	if info, err := os.Stat(dllPath); err == nil && info.Size() > 100*1024 {
		return dllPath
	}
	nupkgPath := downloadCachedLabArtifact(
		t,
		cacheDir,
		"npgsql.8.0.5.nupkg",
		[]string{"https://api.nuget.org/v3-flatcontainer/npgsql/8.0.5/npgsql.8.0.5.nupkg"},
		100*1024,
	)

	zr, err := zip.OpenReader(nupkgPath)
	if err != nil {
		t.Fatalf("open npgsql nupkg: %v", err)
	}
	defer func() { _ = zr.Close() }()
	for _, f := range zr.File {
		if f.Name != "lib/net8.0/Npgsql.dll" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open Npgsql.dll in nupkg: %v", err)
		}
		tmpDll := dllPath + fmt.Sprintf(".tmp.%d", time.Now().UnixNano())
		out, err := os.Create(tmpDll)
		if err != nil {
			_ = rc.Close()
			t.Fatalf("create tmp Npgsql.dll: %v", err)
		}
		_, copyErr := io.Copy(out, rc)
		_ = rc.Close()
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmpDll)
			t.Fatalf("extract Npgsql.dll: copy=%v close=%v", copyErr, closeErr)
		}
		if err := os.Rename(tmpDll, dllPath); err != nil {
			_ = os.Remove(tmpDll)
			t.Fatalf("rename Npgsql.dll: %v", err)
		}
		return dllPath
	}
	t.Fatalf("lib/net8.0/Npgsql.dll not found in %s", nupkgPath)
	return ""
}

func buildSyntheticJDK17DriverJar(t *testing.T, driverClass string) []byte {
	t.Helper()
	// Minimal class header carrying Java 17 class file major version 61 (0x003D).
	classBytes := []byte{
		0xCA, 0xFE, 0xBA, 0xBE,
		0x00, 0x00,
		0x00, 0x3D,
		0x00, 0x01,
	}
	return buildInMemoryZip(t, map[string][]byte{
		"META-INF/services/java.sql.Driver":                  []byte(driverClass + "\n"),
		strings.ReplaceAll(driverClass, ".", "/") + ".class": classBytes,
	})
}

func startTomcatDBContainer(t *testing.T, ctx context.Context, image string, netw *testcontainers.DockerNetwork) (*testcontainers.DockerContainer, string) {
	t.Helper()
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="https://jakarta.ee/xml/ns/jakartaee" version="6.0"></web-app>
`
	if strings.Contains(image, "jdk8") || strings.Contains(image, "jre8") {
		webXML = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://xmlns.jcp.org/xml/javaee" version="3.1"></web-app>
`
	}
	ctr, err := testcontainers.Run(ctx, image,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		tcnetwork.WithNetwork(nil, netw),
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(javaMatrixBusinessPage),
				ContainerFilePath: tomcatWebappsRoot + "/" + javaMatrixBusinessName,
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(webXML),
				ContainerFilePath: tomcatWebappsRoot + "/WEB-INF/web.xml",
				FileMode:          0o644,
			},
		),
		withLoopbackPortBindings("8080/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/"+javaMatrixBusinessName).
				WithPort("8080/tcp").
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(javaMatrixBusinessResponseOK).
				WithPollInterval(time.Second).
				WithStartupTimeout(180*time.Second),
		),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start tomcat (%s): %v\n%s", image, err, readContainerLogs(ctr))
	}
	return ctr, containerHTTPBaseURL(t, ctx, ctr, "8080/tcp")
}

func deployJavaScriptToTomcat(t *testing.T, ctx context.Context, env *testEnv, siteID string, ctr *testcontainers.DockerContainer, baseURL, filename string) {
	t.Helper()
	gen, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), siteID, app.GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(java): %v", err)
	}
	if err := ctr.CopyToContainer(ctx, []byte(gen.Content), tomcatWebappsRoot+"/"+filename, 0o644); err != nil {
		t.Fatalf("copy %s to tomcat: %v", filename, err)
	}
	endpoint := baseURL + "/" + filename
	if _, err := env.svc.UpdateSite(ctx, siteID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(%s): %v", siteID, err)
	}
	if _, err := env.svc.ConnectSite(ctx, app.AdminActor(), siteID); err != nil {
		t.Fatalf("ConnectSite(%s) %s: %v\n%s", siteID, endpoint, err, readContainerLogs(ctr))
	}
}

func startNodeDBLabContainer(
	t *testing.T,
	ctx context.Context,
	stack *dbLabStack,
	middlewareContent string,
	extraEnv map[string]string,
	extraFiles []testcontainers.ContainerFile,
	cmd []string,
) (*testcontainers.DockerContainer, string) {
	t.Helper()
	files := []testcontainers.ContainerFile{
		{
			Reader:            strings.NewReader(middlewareContent),
			ContainerFilePath: "/opt/noone/noone-middleware.cjs",
			FileMode:          0o644,
		},
		{
			Reader:            strings.NewReader(dbLabNodeHostServerJS),
			ContainerFilePath: "/opt/noone/server.cjs",
			FileMode:          0o644,
		},
	}
	files = append(files, extraFiles...)
	if len(cmd) == 0 {
		cmd = []string{"node", "/opt/noone/server.cjs"}
	}
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithLogger(tclog.TestLogger(t)),
		tcnetwork.WithNetwork(nil, stack.netw),
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithFiles(files...),
		testcontainers.WithCmd(cmd...),
		withLoopbackPortBindings("8080/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health").
				WithPort("8080/tcp").
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithStartupTimeout(90 * time.Second),
		),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
	}
	if len(extraEnv) > 0 {
		opts = append(opts, testcontainers.WithEnv(extraEnv))
	}
	ctr, err := testcontainers.Run(ctx, dbLabNodeImage, opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start node container (%s): %v\n%s", dbLabNodeImage, err, readContainerLogs(ctr))
	}
	return ctr, containerHTTPBaseURL(t, ctx, ctr, "8080/tcp")
}

func dbLabQueryActive(ctx context.Context, stack *dbLabStack, engine string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var (
		ctr *testcontainers.DockerContainer
		cmd []string
	)
	switch engine {
	case dbmanager.EnginePostgreSQL:
		ctr = stack.pg
		cmd = []string{
			"env", "PGPASSWORD=" + dbLabPGPass,
			"psql", "-U", dbLabPGUser, "-d", dbLabPGDB, "-tAc",
			"SELECT COUNT(*) FROM pg_stat_activity WHERE pid <> pg_backend_pid() AND state = 'active' AND query LIKE '%pg_sleep%'",
		}
	case dbmanager.EngineMySQL:
		ctr = stack.mysql
		cmd = []string{
			"env", "MYSQL_PWD=" + dbLabMySQLPass,
			"mysql", "-u" + dbLabMySQLUser, dbLabMySQLDB, "-Nse",
			"SELECT COUNT(*) FROM information_schema.processlist WHERE ID <> CONNECTION_ID() AND COMMAND = 'Query' AND INFO LIKE '%SLEEP%'",
		}
	default:
		return false
	}

	code, out, err := ctr.Exec(probeCtx, cmd, tcexec.Multiplexed())
	if err != nil || code != 0 || out == nil {
		return false
	}
	raw, err := io.ReadAll(out)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(raw)) {
		if n, parseErr := strconv.Atoi(strings.TrimSpace(line)); parseErr == nil && n > 0 {
			return true
		}
	}
	return false
}

func assertFullCatalogSuite(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	conn *dbmanager.Connection,
	sessionID string,
	schema string,
) {
	t.Helper()
	dbs, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "databases",
		Refresh:   true,
	})
	if err != nil || len(dbs.Databases) == 0 {
		t.Fatalf("catalog databases(%s): res=%+v err=%v", conn.Engine, dbs, err)
	}

	if conn.Engine == dbmanager.EnginePostgreSQL {
		schemas, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
			SessionID: sessionID,
			Action:    "schemas",
			Database:  conn.Database,
			Refresh:   true,
		})
		if err != nil || !slices.Contains(schemas.Schemas, "public") {
			t.Fatalf("catalog schemas(pg): res=%+v err=%v", schemas, err)
		}
	}

	objs, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "objects",
		Database:  conn.Database,
		Schema:    schema,
		Refresh:   true,
	})
	if err != nil {
		t.Fatalf("catalog objects(%s): %v", conn.Engine, err)
	}
	foundUsers, foundOrders, foundView := false, false, false
	for _, item := range objs.Objects {
		switch strings.ToLower(item.Name) {
		case "users":
			foundUsers = true
		case "orders":
			foundOrders = true
		case "v_user_orders":
			foundView = true
		}
	}
	if !foundUsers || !foundOrders || !foundView {
		t.Fatalf("catalog objects(%s) missing expected objects (users=%v orders=%v view=%v): %+v",
			conn.Engine, foundUsers, foundOrders, foundView, objs.Objects)
	}

	cols, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "columns",
		Database:  conn.Database,
		Schema:    schema,
		Table:     "users",
		Refresh:   true,
	})
	if err != nil || len(cols.Columns) < 8 {
		t.Fatalf("catalog columns(%s): res=%+v err=%v", conn.Engine, cols, err)
	}

	idxs, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "indexes",
		Database:  conn.Database,
		Schema:    schema,
		Table:     "users",
		Refresh:   true,
	})
	if err != nil || len(idxs.Indexes) < 2 {
		t.Fatalf("catalog indexes(%s): res=%+v err=%v", conn.Engine, idxs, err)
	}

	cons, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "constraints",
		Database:  conn.Database,
		Schema:    schema,
		Table:     "orders",
		Refresh:   true,
	})
	if err != nil || (len(cons.Constraints) == 0 && len(cons.ForeignKeys) == 0) {
		t.Fatalf("catalog constraints(%s): res=%+v err=%v", conn.Engine, cons, err)
	}

	ddl, err := env.svc.LoadDatabaseCatalog(ctx, actor, siteID, conn.ID, dbmanager.CatalogRequest{
		SessionID: sessionID,
		Action:    "ddl",
		Database:  conn.Database,
		Schema:    schema,
		Table:     "users",
		Refresh:   true,
	})
	if err != nil || !strings.Contains(strings.ToLower(ddl.DDL), "users") {
		t.Fatalf("catalog ddl(%s): res=%+v err=%v", conn.Engine, ddl, err)
	}
}

func assertTypeFidelityQuery(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID, connID, sessionID string,
) {
	t.Helper()
	res, err := env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
		SessionID:    sessionID,
		SQL:          "SELECT id, email, label, big_id, amount, payload, note FROM users ORDER BY id",
		MaxRows:      20,
		PreviewBytes: 1024,
	})
	if err != nil {
		t.Fatalf("type fidelity query failed: %v", err)
	}
	if len(res.Rows) < 3 {
		t.Fatalf("expected >= 3 rows in users, got %d", len(res.Rows))
	}
	row1 := res.Rows[0]
	row2 := res.Rows[1]

	if row1[2] != nil {
		t.Fatalf("row1 label expected nil (SQL NULL), got %#v", row1[2])
	}
	if row2[2] != "NULL" {
		t.Fatalf("row2 label expected literal \"NULL\", got %#v", row2[2])
	}
	if fmt.Sprint(row1[3]) != "9007199254740993" {
		t.Fatalf("row1 big_id = %#v, want 9007199254740993", row1[3])
	}
	if fmt.Sprint(row1[4]) != "1234567890123456789012345678.1234567890" {
		t.Fatalf("row1 amount = %#v, want 1234567890123456789012345678.1234567890", row1[4])
	}

	bin1, ok := row1[5].(map[string]any)
	if !ok {
		t.Fatalf("row1 payload expected $bin map, got %T (%#v)", row1[5], row1[5])
	}
	raw1, err := base64.StdEncoding.DecodeString(fmt.Sprint(bin1["$bin"]))
	if err != nil || !bytes.Equal(raw1, []byte{0x00, 0x01, 0x02, 0xfe, 0xff}) {
		t.Fatalf("row1 payload bytes mismatch: decoded=%x err=%v cell=%#v", raw1, err, bin1)
	}

	bin2, ok := row2[5].(map[string]any)
	if !ok {
		t.Fatalf("row2 payload expected $bin map, got %T (%#v)", row2[5], row2[5])
	}
	trunc, _ := bin2["truncated"].(bool)
	if !trunc {
		t.Fatalf("row2 20000B payload expected truncated=true at preview_bytes=1024, got %#v", bin2)
	}
	raw2, err := base64.StdEncoding.DecodeString(fmt.Sprint(bin2["$bin"]))
	if err != nil || len(raw2) != 1024 {
		t.Fatalf("row2 truncated payload length = %d err=%v, want 1024", len(raw2), err)
	}
	if fmt.Sprint(row1[6]) != "中文🚀 café 日本語" {
		t.Fatalf("row1 unicode note = %q, want %q", fmt.Sprint(row1[6]), "中文🚀 café 日本語")
	}
}

func assertInteractiveTransaction(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID, connID, sessionID string,
	tempID int,
) {
	t.Helper()
	if st, err := env.svc.DatabaseTransaction(ctx, actor, siteID, connID, dbmanager.TransactionRequest{
		SessionID: sessionID, Op: "begin",
	}); err != nil || st.Transaction != "active" {
		t.Fatalf("tx begin (rollback): st=%+v err=%v", st, err)
	}
	insertSQL := fmt.Sprintf(
		"INSERT INTO users (id, email, name, label, big_id, amount, note) VALUES (%d, 'tx-%d@lab.local', 'TxTemp', NULL, 1, 1.0, 'rollback')",
		tempID, tempID,
	)
	if _, err := env.svc.ExecuteDatabase(ctx, actor, siteID, connID, dbmanager.ExecuteRequest{
		SessionID: sessionID, SQL: insertSQL,
	}); err != nil {
		t.Fatalf("tx insert before rollback: %v", err)
	}
	if st, err := env.svc.DatabaseTransaction(ctx, actor, siteID, connID, dbmanager.TransactionRequest{
		SessionID: sessionID, Op: "rollback",
	}); err != nil || st.Transaction != "none" {
		t.Fatalf("tx rollback: st=%+v err=%v", st, err)
	}
	chk, err := env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
		SessionID:   sessionID,
		SQL:         fmt.Sprintf("SELECT id FROM users WHERE id = %d", tempID),
		SkipHistory: true,
	})
	if err != nil || len(chk.Rows) != 0 {
		t.Fatalf("rolled back row still visible: rows=%+v err=%v", chk, err)
	}

	if _, err := env.svc.DatabaseTransaction(ctx, actor, siteID, connID, dbmanager.TransactionRequest{
		SessionID: sessionID, Op: "begin",
	}); err != nil {
		t.Fatalf("tx begin (commit): %v", err)
	}
	if _, err := env.svc.ExecuteDatabase(ctx, actor, siteID, connID, dbmanager.ExecuteRequest{
		SessionID: sessionID, SQL: insertSQL,
	}); err != nil {
		t.Fatalf("tx insert before commit: %v", err)
	}
	if st, err := env.svc.DatabaseTransaction(ctx, actor, siteID, connID, dbmanager.TransactionRequest{
		SessionID: sessionID, Op: "commit",
	}); err != nil || st.Transaction != "none" {
		t.Fatalf("tx commit: st=%+v err=%v", st, err)
	}
	chk, err = env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
		SessionID:   sessionID,
		SQL:         fmt.Sprintf("SELECT id FROM users WHERE id = %d", tempID),
		SkipHistory: true,
	})
	if err != nil || len(chk.Rows) != 1 {
		t.Fatalf("committed row missing: rows=%+v err=%v", chk, err)
	}
	if _, err := env.svc.ExecuteDatabase(ctx, actor, siteID, connID, dbmanager.ExecuteRequest{
		SessionID: sessionID,
		SQL:       fmt.Sprintf("DELETE FROM users WHERE id = %d", tempID),
	}); err != nil {
		t.Fatalf("cleanup committed temp row: %v", err)
	}
}

func assertCursorPagination(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID, connID, sessionID string,
	totalRows, pageSize int,
) {
	t.Helper()
	page, err := env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
		SessionID:   sessionID,
		SQL:         "SELECT id, code, description FROM paging_items ORDER BY id",
		MaxRows:     pageSize,
		SkipHistory: true,
	})
	if err != nil {
		t.Fatalf("cursor initial query failed: %v", err)
	}
	if len(page.Rows) != pageSize || !page.HasMore || page.CursorID == "" {
		t.Fatalf("expected initial cursor page rows=%d has_more=true cursor_id!=empty, got rows=%d has_more=%v cursor_id=%q",
			pageSize, len(page.Rows), page.HasMore, page.CursorID)
	}
	cursorID := page.CursorID
	defer func() { _ = env.svc.CloseDatabaseCursor(ctx, siteID, connID, sessionID, cursorID) }()

	collected := len(page.Rows)
	pages := 1
	for page.HasMore {
		next, err := env.svc.FetchDatabaseCursor(ctx, actor, siteID, connID, dbmanager.FetchRequest{
			SessionID: sessionID,
			CursorID:  cursorID,
			MaxRows:   pageSize,
		})
		if err != nil {
			t.Fatalf("FetchDatabaseCursor page %d failed: %v", pages+1, err)
		}
		collected += len(next.Rows)
		pages++
		page = next
		if pages > 20 {
			t.Fatalf("cursor pagination exceeded safety limit (collected=%d)", collected)
		}
	}
	if collected != totalRows {
		t.Fatalf("cursor pagination total rows = %d, want %d", collected, totalRows)
	}
}

func assertConcurrentCancel(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	stack *dbLabStack,
	siteID, connID, engine, sleepSQL string,
) {
	t.Helper()
	cancelSess, err := env.svc.OpenDatabaseSession(ctx, actor, siteID, connID, false)
	if err != nil || cancelSess.SessionID == "" {
		t.Fatalf("OpenDatabaseSession(cancel): res=%+v err=%v", cancelSess, err)
	}
	defer func() { _ = env.svc.CloseDatabaseSession(ctx, actor, siteID, connID, cancelSess.SessionID) }()

	errCh := make(chan error, 1)
	started := time.Now()
	go func() {
		_, qErr := env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
			SessionID:   cancelSess.SessionID,
			SQL:         sleepSQL,
			TimeoutMS:   20000,
			SkipHistory: true,
		})
		errCh <- qErr
	}()

	if pollErr := pollUntil(ctx, 100*time.Millisecond, 8*time.Second, func() (bool, error) {
		if len(errCh) > 0 {
			return true, nil
		}
		return dbLabQueryActive(ctx, stack, engine), nil
	}); pollErr != nil {
		t.Fatalf("sleep query did not become active before cancel (%s): %v", engine, pollErr)
	}

	cancelled, cancelErr := env.svc.CancelDatabaseQuery(ctx, actor, siteID, connID, cancelSess.SessionID)
	if cancelErr != nil {
		t.Fatalf("CancelDatabaseQuery failed: %v", cancelErr)
	}
	qErr := <-errCh
	elapsed := time.Since(started)
	if elapsed >= 8*time.Second {
		t.Fatalf("cancelled sleep query took %s (expected < 8s); cancelled=%v err=%v", elapsed, cancelled, qErr)
	}
	// PostgreSQL raises SQLSTATE 57014 (cancelled); MySQL SLEEP(10) returns 1 or error 1317 (cancelled).
	if qErr != nil {
		var dbErr *dbmanager.Error
		if errors.As(qErr, &dbErr) && dbErr.Code != dbmanager.CodeCancelled && dbErr.Code != dbmanager.CodeExecFailed {
			t.Fatalf("unexpected cancel query error code %q: %v", dbErr.Code, qErr)
		}
	}
}

func assertAtomicMutateBatch(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID, connID, sessionID, schema string,
	baseID int,
) {
	t.Helper()
	badRes, badErr := env.svc.MutateDatabaseRows(ctx, actor, siteID, connID, dbmanager.MutateRequest{
		SessionID: sessionID,
		Schema:    schema,
		Table:     "users",
		Operations: []dbmanager.MutateOperation{
			{
				Op: "insert",
				Values: map[string]any{
					"id":     baseID,
					"email":  fmt.Sprintf("mutate-%d@lab.local", baseID),
					"name":   "MutateFirst",
					"big_id": 100,
					"amount": 12,
				},
			},
			{
				Op: "insert",
				Values: map[string]any{
					"id":     baseID + 1,
					"email":  "alice@lab.local",
					"name":   "MutateDup",
					"big_id": 101,
					"amount": 56,
				},
			},
		},
	})
	assertDBErrorCode(t, badErr, dbmanager.CodeConstraintViolation, "mutate unique constraint conflict")
	if badRes == nil || badRes.FailedIndex == nil || *badRes.FailedIndex != 1 {
		t.Fatalf("mutate conflict expected failed_index=1, got %+v", badRes)
	}
	chk, err := env.svc.QueryDatabase(ctx, actor, siteID, connID, dbmanager.QueryRequest{
		SessionID:   sessionID,
		SQL:         fmt.Sprintf("SELECT id FROM users WHERE id = %d", baseID),
		SkipHistory: true,
	})
	if err != nil || len(chk.Rows) != 0 {
		t.Fatalf("atomic mutate batch did not roll back op 0: res=%+v err=%v", chk, err)
	}

	okRes, okErr := env.svc.MutateDatabaseRows(ctx, actor, siteID, connID, dbmanager.MutateRequest{
		SessionID: sessionID,
		Schema:    schema,
		Table:     "users",
		Operations: []dbmanager.MutateOperation{
			{
				Op: "insert",
				Values: map[string]any{
					"id":     baseID,
					"email":  fmt.Sprintf("mutate-%d@lab.local", baseID),
					"name":   "MutateOK",
					"big_id": 200,
					"amount": 99,
				},
			},
			{
				Op:     "update",
				Keys:   map[string]any{"id": baseID},
				Values: map[string]any{"name": "MutateUpdated"},
			},
			{
				Op:   "delete",
				Keys: map[string]any{"id": baseID},
			},
		},
	})
	if okErr != nil || okRes == nil || !okRes.OK || okRes.Applied != 3 {
		t.Fatalf("valid atomic mutate batch failed: res=%+v err=%v", okRes, okErr)
	}
}

func assertBackgroundExports(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID, connID string,
) {
	t.Helper()
	for _, format := range []string{"csv", "json", "jsonl", "sql"} {
		job, err := env.svc.StartDatabaseExport(ctx, actor, siteID, dbmanager.StartExportRequest{
			ConnectionID: connID,
			Format:       format,
			SourceSQL:    "SELECT id, email, name, label, big_id, note FROM users ORDER BY id",
			Schema:       "public",
			Table:        "users",
		})
		if err != nil {
			t.Fatalf("StartDatabaseExport(%s): %v", format, err)
		}
		if err := pollUntil(ctx, 250*time.Millisecond, 45*time.Second, func() (bool, error) {
			cur, getErr := env.svc.GetDatabaseExport(ctx, siteID, job.ID)
			if getErr != nil {
				return false, getErr
			}
			if cur.Status == "succeeded" {
				job = cur
				return true, nil
			}
			if cur.Status == "failed" || cur.Status == "cancelled" {
				return false, fmt.Errorf("export job (%s) ended with status=%s err=%s: %s", format, cur.Status, cur.ErrorCode, cur.ErrorMessage)
			}
			return false, nil
		}); err != nil {
			t.Fatalf("poll export job (%s): %v", format, err)
		}
		if job.Status != "succeeded" || job.RowsWritten < 3 {
			t.Fatalf("export job (%s) did not succeed: %+v", format, job)
		}
		art, err := env.svc.GetDatabaseExportArtifact(ctx, actor, siteID, job.ID, false)
		if err != nil {
			t.Fatalf("GetDatabaseExportArtifact(%s): %v", format, err)
		}
		raw, err := os.ReadFile(art.Path)
		if err != nil {
			t.Fatalf("read export artifact %s: %v", art.Path, err)
		}
		text := string(raw)
		switch format {
		case "csv":
			recs, err := csv.NewReader(strings.NewReader(text)).ReadAll()
			if err != nil || len(recs) < 4 || !strings.Contains(text, "alice@lab.local") {
				t.Fatalf("invalid csv export artifact: err=%v rows=%d content=%s", err, len(recs), text)
			}
		case "json":
			var doc struct {
				Columns []map[string]any `json:"columns"`
				Rows    [][]any          `json:"rows"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Columns) < 6 || len(doc.Rows) < 3 || !strings.Contains(text, "alice@lab.local") {
				t.Fatalf("invalid json export artifact: err=%v content=%s", err, text)
			}
		case "jsonl":
			lines := strings.Split(strings.TrimSpace(text), "\n")
			if len(lines) < 3 {
				t.Fatalf("invalid jsonl export line count=%d content=%s", len(lines), text)
			}
			for _, ln := range lines {
				var obj map[string]any
				if err := json.Unmarshal([]byte(ln), &obj); err != nil {
					t.Fatalf("invalid jsonl line %q: %v", ln, err)
				}
			}
		case "sql":
			if !strings.Contains(strings.ToUpper(text), "INSERT INTO") || !strings.Contains(text, "alice@lab.local") {
				t.Fatalf("invalid sql export artifact: %s", text)
			}
		}
		if err := env.svc.DeleteDatabaseExport(ctx, actor, siteID, job.ID); err != nil {
			t.Fatalf("DeleteDatabaseExport(%s): %v", format, err)
		}
	}
}

func assertMCPDatabaseToolsEndToEnd(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	pgConn *dbmanager.Connection,
	remoteSQLiteJar string,
) {
	t.Helper()
	issued, err := env.svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	if _, err := env.svc.SetMCPSitePermission(ctx, siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeDBRead, app.ScopeDBWrite},
		AllowedRoots: []string{"/tmp/noone-allowed", "/tmp/noone-jdbc"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	forbiddenSQLite, err := env.svc.CreateDatabaseConnection(ctx, actor, siteID, dbmanager.ConnectionConfig{
		Name:   "forbidden-sqlite",
		Engine: dbmanager.EngineSQLite,
		Path:   "/tmp/noone-forbidden/secret.sqlite",
		Java:   &dbmanager.JavaConnectionOptions{DriverClass: "org.sqlite.JDBC", DriverLibs: []string{remoteSQLiteJar}},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(forbidden-sqlite): %v", err)
	}

	mcpSrv := mcpserver.New(env.svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectTestMCP(t, st.URL, issued.Token)

	listText, listErr := callTestMCPTool(t, ctx, sess, "db_list_connections", map[string]any{"site_id": siteID})
	if listErr || !strings.Contains(listText, dbLabPGPass) || !strings.Contains(listText, pgConn.ID) {
		t.Fatalf("db_list_connections unexpected result (isError=%v): %s", listErr, listText)
	}

	inspText, inspErr := callTestMCPTool(t, ctx, sess, "db_inspect", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"action":        "objects",
		"schema":        "public",
	})
	if inspErr || !strings.Contains(inspText, "users") {
		t.Fatalf("db_inspect(pg) unexpected result (isError=%v): %s", inspErr, inspText)
	}

	qText, qErr := callTestMCPTool(t, ctx, sess, "db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "SELECT id, email FROM users ORDER BY id",
	})
	if qErr || !strings.Contains(qText, "alice@lab.local") {
		t.Fatalf("db_query(SELECT) unexpected result (isError=%v): %s", qErr, qText)
	}

	writeBlockText, writeBlockErr := callTestMCPTool(t, ctx, sess, "db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "DELETE FROM users WHERE id = 1",
	})
	if !writeBlockErr || !strings.Contains(writeBlockText, "read_only_violation") {
		t.Fatalf("db_query must reject DELETE with read_only_violation (isError=%v): %s", writeBlockErr, writeBlockText)
	}

	sideEffectText, sideEffectErr := callTestMCPTool(t, ctx, sess, "db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "SELECT pg_terminate_backend(1)",
	})
	if !sideEffectErr || !strings.Contains(sideEffectText, "read_only_violation") {
		t.Fatalf("db_query must reject side-effect function pg_terminate_backend (isError=%v): %s", sideEffectErr, sideEffectText)
	}

	execText, execErr := callTestMCPTool(t, ctx, sess, "db_execute", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"statements": []string{
			"INSERT INTO users (id, email, name, label, big_id, amount, note) VALUES (9501, 'mcp@lab.local', 'MCPUser', NULL, 777, 1.0, 'mcp')",
			"DELETE FROM users WHERE id = 9501",
		},
		"atomic": true,
	})
	if execErr {
		t.Fatalf("db_execute failed: %s", execText)
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"db_inspect", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "action": "objects"}},
		{"db_query", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "sql": "SELECT 1"}},
		{"db_execute", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "sql": "CREATE TABLE x(id INT)"}},
	} {
		denyText, denyErr := callTestMCPTool(t, ctx, sess, tc.tool, tc.args)
		if !denyErr || !strings.Contains(denyText, "path_outside_allowed_roots") {
			t.Fatalf("%s must reject SQLite outside allowed_roots (isError=%v): %s", tc.tool, denyErr, denyText)
		}
	}
}

func assertDBErrorCode(t *testing.T, err error, wantCode, label string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: expected error code %q, got nil", label, wantCode)
	}
	var dbErr *dbmanager.Error
	if !errors.As(err, &dbErr) || dbErr.Code != wantCode {
		t.Fatalf("%s: error = %v, want *dbmanager.Error{Code: %q}", label, err, wantCode)
	}
}
