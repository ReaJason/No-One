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
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	tcnetwork "github.com/testcontainers/testcontainers-go/network"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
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

type dbLabStack struct {
	netw  *testcontainers.DockerNetwork
	pg    *testcontainers.DockerContainer
	mysql *testcontainers.DockerContainer
}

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

func startDatabaseLabStack(t *testing.T, ctx context.Context) *dbLabStack {
	t.Helper()

	netw, err := tcnetwork.New(ctx)
	if err != nil {
		t.Fatalf("create shared docker bridge network: %v", err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		_ = netw.Remove(cleanCtx)
	})

	root := repoRoot(t)
	pgInitPath := filepath.Join(root, "tests", "labs", "database", "postgres-init.sql")
	mysqlInitPath := filepath.Join(root, "tests", "labs", "database", "mysql-init.sql")
	pgInitRaw, err := os.ReadFile(pgInitPath)
	if err != nil {
		t.Fatalf("read postgres init sql: %v", err)
	}
	mysqlInitRaw, err := os.ReadFile(mysqlInitPath)
	if err != nil {
		t.Fatalf("read mysql init sql: %v", err)
	}

	pgCtr, err := testcontainers.Run(ctx, dbLabPGImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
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
	testcontainers.CleanupContainer(t, pgCtr)
	if err != nil {
		t.Fatalf("start postgres (%s): %v\n%s", dbLabPGImage, err, readContainerLogs(pgCtr))
	}

	mysqlCtr, err := testcontainers.Run(ctx, dbLabMySQLImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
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
	testcontainers.CleanupContainer(t, mysqlCtr)
	if err != nil {
		t.Fatalf("start mysql (%s): %v\n%s", dbLabMySQLImage, err, readContainerLogs(mysqlCtr))
	}

	// Verify MySQL init script finished accepting client queries before app tests run.
	mysqlDeadline := time.Now().Add(60 * time.Second)
	for {
		code, _, execErr := mysqlCtr.Exec(ctx, []string{
			"mysql", "-u" + dbLabMySQLUser, "-p" + dbLabMySQLPass, dbLabMySQLDB,
			"-e", "SELECT COUNT(*) FROM paging_items",
		})
		if execErr == nil && code == 0 {
			break
		}
		if time.Now().After(mysqlDeadline) {
			t.Fatalf("mysql init check timed out\n%s", readContainerLogs(mysqlCtr))
		}
		time.Sleep(time.Second)
	}

	return &dbLabStack{
		netw:  netw,
		pg:    pgCtr,
		mysql: mysqlCtr,
	}
}

func dbLabLoopbackPortBinding(ctx context.Context, portSpec string) testcontainers.ContainerCustomizer {
	return testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
		daemonHost, err := resolveDockerDaemonHost(ctx)
		if err != nil || !isLoopbackDockerHost(daemonHost) {
			return
		}
		if hc.PortBindings == nil {
			hc.PortBindings = network.PortMap{}
		}
		hc.PortBindings[network.MustParsePort(portSpec)] = []network.PortBinding{
			{HostIP: netip.MustParseAddr("127.0.0.1")},
		}
	})
}

func dbLabContainerBaseURL(t *testing.T, ctx context.Context, ctr *testcontainers.DockerContainer, portSpec string) string {
	t.Helper()
	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve container host: %v", err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	mapped, err := ctr.MappedPort(ctx, portSpec)
	if err != nil {
		t.Fatalf("resolve container mapped port %s: %v", portSpec, err)
	}
	return "http://" + net.JoinHostPort(host, mapped.Port())
}

type jdbcArtifactSpec struct {
	filename    string
	localGlobs  []string
	mavenPaths  []string
	driverClass string
}

func ensureJDBCJar(t *testing.T, spec jdbcArtifactSpec) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	cacheDir := strings.TrimSpace(os.Getenv("NOONE_DB_LAB_JAR_DIR"))
	if cacheDir == "" && home != "" {
		cacheDir = filepath.Join(home, ".cache", "noone", "db-lab-jars")
	}
	if cacheDir == "" {
		cacheDir = t.TempDir()
	}

	cachedPath := filepath.Join(cacheDir, spec.filename)
	if info, err := os.Stat(cachedPath); err == nil && info.Size() > 1024 {
		return cachedPath
	}

	if home != "" {
		for _, relGlob := range spec.localGlobs {
			matches, _ := filepath.Glob(filepath.Join(home, relGlob))
			for _, match := range slices.Backward(matches) {
				if info, err := os.Stat(match); err == nil && info.Size() > 1024 {
					return match
				}
			}
		}
	}

	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("mkdir jar cache %s: %v", cacheDir, err)
	}

	repos := []string{}
	if custom := strings.TrimSpace(os.Getenv("NOONE_SPRING_MATRIX_MAVEN_REPO")); custom != "" {
		repos = append(repos, strings.TrimRight(custom, "/"))
	}
	repos = append(repos,
		"https://repo1.maven.org/maven2",
		"https://maven-central.storage-download.googleapis.com/maven2",
	)

	cli := &http.Client{Timeout: 90 * time.Second}
	var lastErr error
	for _, repo := range repos {
		for _, relPath := range spec.mavenPaths {
			url := repo + "/" + strings.TrimLeft(relPath, "/")
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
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
				lastErr = fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
				continue
			}
			tmpPath := cachedPath + fmt.Sprintf(".tmp.%d", time.Now().UnixNano())
			out, err := os.Create(tmpPath)
			if err != nil {
				_ = resp.Body.Close()
				t.Fatalf("create tmp jar %s: %v", tmpPath, err)
			}
			n, copyErr := io.Copy(out, resp.Body)
			_ = resp.Body.Close()
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil || n < 1024 {
				_ = os.Remove(tmpPath)
				lastErr = fmt.Errorf("download %s: bytes=%d copy=%w close=%w", url, n, copyErr, closeErr)
				continue
			}
			if err := os.Rename(tmpPath, cachedPath); err != nil {
				_ = os.Remove(tmpPath)
				t.Fatalf("rename downloaded jar: %v", err)
			}
			return cachedPath
		}
	}
	t.Fatalf("unable to locate or download JDBC jar %s: %v", spec.filename, lastErr)
	return ""
}

func buildSyntheticJDK17DriverJar(t *testing.T, driverClass string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	serviceEntry, err := zw.Create("META-INF/services/java.sql.Driver")
	if err != nil {
		t.Fatalf("create service entry: %v", err)
	}
	if _, err := serviceEntry.Write([]byte(driverClass + "\n")); err != nil {
		t.Fatalf("write service entry: %v", err)
	}

	classPath := strings.ReplaceAll(driverClass, ".", "/") + ".class"
	classEntry, err := zw.Create(classPath)
	if err != nil {
		t.Fatalf("create class entry: %v", err)
	}
	// Minimal class header carrying Java 17 class file major version 61 (0x003D).
	classBytes := []byte{
		0xCA, 0xFE, 0xBA, 0xBE, // magic
		0x00, 0x00, // minor_version = 0
		0x00, 0x3D, // major_version = 61 (JDK 17)
		0x00, 0x01, // constant_pool_count = 1
	}
	if _, err := classEntry.Write(classBytes); err != nil {
		t.Fatalf("write class entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close synthetic jar: %v", err)
	}
	return buf.Bytes()
}

func startTomcatDBContainer(t *testing.T, ctx context.Context, image string, netw *testcontainers.DockerNetwork) (*testcontainers.DockerContainer, string) {
	t.Helper()
	webXML := `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="https://jakarta.ee/xml/ns/jakartaee" version="6.0"></web-app>
`
	if strings.Contains(image, "jdk8") || strings.Contains(image, "jre8") {
		webXML = `<?xml version="1.0" encoding="UTF-8"?>
<web-app xmlns="http://xmlns.jcp.org/xml/ns/javaee" version="3.1"></web-app>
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
		dbLabLoopbackPortBinding(ctx, "8080/tcp"),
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
	return ctr, dbLabContainerBaseURL(t, ctx, ctr, "8080/tcp")
}

func deployJavaScriptToTomcat(t *testing.T, ctx context.Context, env *testEnv, siteID string, ctr *testcontainers.DockerContainer, baseURL, filename string) string {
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
	return gen.Content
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
	_ = deployJavaScriptToTomcat(t, ctx, env, site17.ID, tomcat17Ctr, tomcat17URL, "noone.jsp")

	// Upload real PostgreSQL / MySQL / SQLite JDBC JARs through fs.manager.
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

	// Verify drivers inspection on uploaded JARs.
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

	// Low-version JVM (Tomcat JDK 8) compatibility check with synthetic major_version=61 JAR.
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

	// Create PostgreSQL and MySQL connections on Tomcat JDK 17.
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

	// Verify auth_failed on wrong credentials for both PG and MySQL.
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

	// Full suite against PG and MySQL over Java JDBC.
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

			// Catalog inspection: databases, schemas (PG), objects, columns, indexes, constraints, ddl.
			assertFullCatalogSuite(t, ctx, env, actor, site17.ID, tc.conn, sessRes.SessionID, tc.schema)

			// Type fidelity: NULL vs "NULL", BigInt, NUMERIC(38,10), BLOB preview/truncation, Unicode.
			assertTypeFidelityQuery(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID)

			// Interactive transaction: begin -> insert -> rollback -> verify absent; begin -> insert -> commit -> verify & cleanup.
			assertInteractiveTransaction(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, 8001)

			// Cursor pagination over paging_items (25 rows, page size 5).
			assertCursorPagination(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, 25, 5)

			// Concurrent ForceUnary cancel on slow sleep query.
			assertConcurrentCancel(t, ctx, env, actor, site17.ID, tc.conn.ID, tc.sleepSQL)

			// Atomic /mutate batch: unique constraint conflict rollback + failed_index=1, then valid insert/update/delete.
			assertAtomicMutateBatch(t, ctx, env, actor, site17.ID, tc.conn.ID, sessRes.SessionID, tc.schema, 9001)
		})
	}

	// Verify JDBC DatabaseMetaData automatic meta_fallback when SQL catalog queries fail on target dialect.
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

	// Background exports (CSV, JSON, JSONL, SQL) and artifact verification on PG.
	t.Run("background_exports_csv_json_jsonl_sql", func(t *testing.T) {
		assertBackgroundExports(t, ctx, env, actor, site17.ID, pgConn.ID)
	})

	// MCP 4 tools end-to-end verification (real mcpserver + real Tomcat JDK 17 + real PG + SQLite allowed_roots).
	t.Run("mcp_four_tools_and_guardrails", func(t *testing.T) {
		assertMCPDatabaseToolsEndToEnd(t, ctx, env, actor, site17.ID, pgConn, remoteSQLiteJar)
	})

	// Worker affinity lost: touch WEB-INF/web.xml to trigger Tomcat ROOT context reload (new ServletContext & EndpointID/BootInstanceID).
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
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			_, driftErr = env.svc.QueryDatabase(ctx, actor, site17.ID, pgConn.ID, dbmanager.QueryRequest{
				SessionID:   affSess.SessionID,
				SQL:         "SELECT 1",
				SkipHistory: true,
			})
			var dbErr *dbmanager.Error
			if errors.As(driftErr, &dbErr) && dbErr.Code == dbmanager.CodeWorkerAffinityLost {
				break
			}
			time.Sleep(1500 * time.Millisecond)
		}
		assertDBErrorCode(t, driftErr, dbmanager.CodeWorkerAffinityLost, "tomcat context reload worker drift")
	})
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
		if err != nil || !containsString(schemas.Schemas, "public") {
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

	// NULL vs literal "NULL".
	if row1[2] != nil {
		t.Fatalf("row1 label expected nil (SQL NULL), got %#v", row1[2])
	}
	if row2[2] != "NULL" {
		t.Fatalf("row2 label expected literal \"NULL\", got %#v", row2[2])
	}

	// BigInt precision (> 2^53).
	if fmt.Sprint(row1[3]) != "9007199254740993" {
		t.Fatalf("row1 big_id = %#v, want 9007199254740993", row1[3])
	}

	// High-precision NUMERIC(38,10).
	if fmt.Sprint(row1[4]) != "1234567890123456789012345678.1234567890" {
		t.Fatalf("row1 amount = %#v, want 1234567890123456789012345678.1234567890", row1[4])
	}

	// Small binary cell exact bytes.
	bin1, ok := row1[5].(map[string]any)
	if !ok {
		t.Fatalf("row1 payload expected $bin map, got %T (%#v)", row1[5], row1[5])
	}
	raw1, err := base64.StdEncoding.DecodeString(fmt.Sprint(bin1["$bin"]))
	if err != nil || !bytes.Equal(raw1, []byte{0x00, 0x01, 0x02, 0xfe, 0xff}) {
		t.Fatalf("row1 payload bytes mismatch: decoded=%x err=%v cell=%#v", raw1, err, bin1)
	}

	// Large binary cell (20000 bytes) truncated at preview_bytes=1024.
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

	// Unicode preservation.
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
	// 1. Begin -> Insert -> Rollback -> Verify absent.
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

	// 2. Begin -> Insert -> Commit -> Verify persisted -> Cleanup.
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
	siteID, connID, sleepSQL string,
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

	time.Sleep(1200 * time.Millisecond)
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
	// 1. Conflicting batch: op 0 valid insert, op 1 violates unique index uq_users_email -> rollback + failed_index=1.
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
					"email":  "alice@lab.local", // duplicates unique email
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

	// 2. Valid atomic insert + update + delete.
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
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := env.svc.GetDatabaseExport(ctx, siteID, job.ID)
			if err != nil {
				t.Fatalf("GetDatabaseExport(%s): %v", format, err)
			}
			if cur.Status == "succeeded" {
				job = cur
				break
			}
			if cur.Status == "failed" || cur.Status == "cancelled" {
				t.Fatalf("export job (%s) ended with status=%s err=%s: %s", format, cur.Status, cur.ErrorCode, cur.ErrorMessage)
			}
			time.Sleep(250 * time.Millisecond)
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

	client := mcp.NewClient(&mcp.Implementation{Name: "db-lab-mcp-test", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: st.URL,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &bearerHeaderTransport{
				token: issued.Token,
				base:  http.DefaultTransport,
			},
		},
	}
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("mcp client connect: %v", err)
	}
	defer func() { _ = sess.Close() }()

	callMCP := func(name string, args map[string]any) (*mcp.CallToolResult, string) {
		res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if callErr != nil {
			t.Fatalf("MCP CallTool(%s): %v", name, callErr)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return res, b.String()
	}

	// 1. db_list_connections includes full plaintext password.
	listRes, listText := callMCP("db_list_connections", map[string]any{"site_id": siteID})
	if listRes.IsError || !strings.Contains(listText, dbLabPGPass) || !strings.Contains(listText, pgConn.ID) {
		t.Fatalf("db_list_connections unexpected result (isError=%v): %s", listRes.IsError, listText)
	}

	// 2. db_inspect returns users table on PG.
	inspRes, inspText := callMCP("db_inspect", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"action":        "objects",
		"schema":        "public",
	})
	if inspRes.IsError || !strings.Contains(inspText, "users") {
		t.Fatalf("db_inspect(pg) unexpected result (isError=%v): %s", inspRes.IsError, inspText)
	}

	// 3. db_query executes read-only SELECT and rejects write SQL + side-effect functions.
	qRes, qText := callMCP("db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "SELECT id, email FROM users ORDER BY id",
	})
	if qRes.IsError || !strings.Contains(qText, "alice@lab.local") {
		t.Fatalf("db_query(SELECT) unexpected result (isError=%v): %s", qRes.IsError, qText)
	}

	writeBlockRes, writeBlockText := callMCP("db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "DELETE FROM users WHERE id = 1",
	})
	if !writeBlockRes.IsError || !strings.Contains(writeBlockText, "read_only_violation") {
		t.Fatalf("db_query must reject DELETE with read_only_violation (isError=%v): %s", writeBlockRes.IsError, writeBlockText)
	}

	sideEffectRes, sideEffectText := callMCP("db_query", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"sql":           "SELECT pg_terminate_backend(1)",
	})
	if !sideEffectRes.IsError || !strings.Contains(sideEffectText, "read_only_violation") {
		t.Fatalf("db_query must reject side-effect function pg_terminate_backend (isError=%v): %s", sideEffectRes.IsError, sideEffectText)
	}

	// 4. db_execute performs authorized write and cleanup.
	execRes, execText := callMCP("db_execute", map[string]any{
		"site_id":       siteID,
		"connection_id": pgConn.ID,
		"statements": []string{
			"INSERT INTO users (id, email, name, label, big_id, amount, note) VALUES (9501, 'mcp@lab.local', 'MCPUser', NULL, 777, 1.0, 'mcp')",
			"DELETE FROM users WHERE id = 9501",
		},
		"atomic": true,
	})
	if execRes.IsError {
		t.Fatalf("db_execute failed: %s", execText)
	}

	// 5. allowed_roots boundary rejection on forbidden SQLite path across inspect/query/execute.
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"db_inspect", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "action": "objects"}},
		{"db_query", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "sql": "SELECT 1"}},
		{"db_execute", map[string]any{"site_id": siteID, "connection_id": forbiddenSQLite.ID, "sql": "CREATE TABLE x(id INT)"}},
	} {
		denyRes, denyText := callMCP(tc.tool, tc.args)
		if !denyRes.IsError || !strings.Contains(denyText, "path_outside_allowed_roots") {
			t.Fatalf("%s must reject SQLite outside allowed_roots (isError=%v): %s", tc.tool, denyRes.IsError, denyText)
		}
	}
}

type bearerHeaderTransport struct {
	token string
	base  http.RoundTripper
}

func (t *bearerHeaderTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(cloned)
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

	const hostServerJS = `'use strict';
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
	nodeCtr, err := testcontainers.Run(ctx, dbLabNodeImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		tcnetwork.WithNetwork(nil, stack.netw),
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(gen.Content),
				ContainerFilePath: "/opt/noone/noone-middleware.cjs",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(hostServerJS),
				ContainerFilePath: "/opt/noone/server.cjs",
				FileMode:          0o644,
			},
		),
		testcontainers.WithCmd("node", "/opt/noone/server.cjs"),
		dbLabLoopbackPortBinding(ctx, "8080/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health").
				WithPort("8080/tcp").
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithStartupTimeout(90*time.Second),
		),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
	)
	testcontainers.CleanupContainer(t, nodeCtr)
	if err != nil {
		t.Fatalf("start node container (%s): %v\n%s", dbLabNodeImage, err, readContainerLogs(nodeCtr))
	}

	endpoint := dbLabContainerBaseURL(t, ctx, nodeCtr, "8080/tcp") + "/noone"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(nodejs): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(nodejs): %v\n%s", err, readContainerLogs(nodeCtr))
	}

	// 1. PostgreSQL Wire v3: SCRAM-SHA-256, Extended Query $1..$n, Portal cursor, CancelRequest.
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

		// Parameterized Extended Query ($1..$n).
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
		assertConcurrentCancel(t, ctx, env, actor, site.ID, pgConn.ID, "SELECT pg_sleep(10)")
		assertAtomicMutateBatch(t, ctx, env, actor, site.ID, pgConn.ID, sessRes.SessionID, "public", 9101)
	})

	// 2. MySQL Wire v10: caching_sha2_password, COM_STMT_*, KILL QUERY.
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

		// Parameterized COM_STMT_PREPARE / COM_STMT_EXECUTE.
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
		assertConcurrentCancel(t, ctx, env, actor, site.ID, mysqlConn.ID, "SELECT SLEEP(10)")
	})

	// 3. node:22-bookworm-slim lacks sqlite3 CLI -> must return cli_missing.
	t.Run("sqlite_cli_missing", func(t *testing.T) {
		sqliteConn, err := env.svc.CreateDatabaseConnection(ctx, actor, site.ID, dbmanager.ConnectionConfig{
			Name:   "node-sqlite-missing",
			Engine: dbmanager.EngineSQLite,
			Path:   "/tmp/noone-node.sqlite",
		})
		if err != nil {
			t.Fatalf("CreateDatabaseConnection(node-sqlite): %v", err)
		}
		_, testErr := env.svc.TestDatabaseConnection(ctx, actor, site.ID, sqliteConn.ID)
		assertDBErrorCode(t, testErr, dbmanager.CodeCLIMissing, "node:22-bookworm-slim without sqlite3 CLI")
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
		dbLabLoopbackPortBinding(ctx, "80/tcp"),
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

	endpoint := dbLabContainerBaseURL(t, ctx, phpCtr, "80/tcp") + "/noone.php"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(php): %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(php): %v\n%s", err, readContainerLogs(phpCtr))
	}

	// 1. Drivers capability probe.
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

	// 2. Stateless SQLite CRUD, parameterized writes, NULL vs "NULL", BigInt, $bin, Unicode, atomic st rollback.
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

	// Atomic batch rollback on unique email conflict.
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

	// 3. Check PG & MySQL extensions: verify live query if present, or accurate missing-driver error if absent.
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
		dbLabLoopbackPortBinding(ctx, dotnetMatrixPort),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start dotnet 8 container: %v\n%s", err, readContainerLogs(ctr))
	}
	baseURL := dbLabContainerBaseURL(t, ctx, ctr, dotnetMatrixPort)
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

	// 1. Missing managed ADO.NET provider must return provider_missing.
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

	// 2. Download/cache Npgsql.dll on the test host, upload via fs.manager, and load dynamically via AssemblyLoadContext.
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

func ensureNpgsqlNet8Dll(t *testing.T) string {
	t.Helper()
	home, _ := os.UserHomeDir()
	cacheDir := strings.TrimSpace(os.Getenv("NOONE_DB_LAB_JAR_DIR"))
	if cacheDir == "" && home != "" {
		cacheDir = filepath.Join(home, ".cache", "noone", "db-lab-jars")
	}
	if cacheDir == "" {
		cacheDir = t.TempDir()
	}
	dllPath := filepath.Join(cacheDir, "Npgsql-8.0.5-net8.0.dll")
	if info, err := os.Stat(dllPath); err == nil && info.Size() > 100*1024 {
		return dllPath
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatalf("mkdir cache dir %s: %v", cacheDir, err)
	}
	nupkgPath := filepath.Join(cacheDir, "npgsql.8.0.5.nupkg")
	if info, err := os.Stat(nupkgPath); err != nil || info.Size() < 100*1024 {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://api.nuget.org/v3-flatcontainer/npgsql/8.0.5/npgsql.8.0.5.nupkg", http.NoBody)
		if err != nil {
			t.Fatalf("new npgsql request: %v", err)
		}
		resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("download npgsql nupkg: %v", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("download npgsql nupkg status = %d", resp.StatusCode)
		}
		tmpPkg := nupkgPath + fmt.Sprintf(".tmp.%d", time.Now().UnixNano())
		out, err := os.Create(tmpPkg)
		if err != nil {
			t.Fatalf("create tmp nupkg: %v", err)
		}
		if _, err := io.Copy(out, resp.Body); err != nil {
			_ = out.Close()
			_ = os.Remove(tmpPkg)
			t.Fatalf("write tmp nupkg: %v", err)
		}
		if err := out.Close(); err != nil {
			_ = os.Remove(tmpPkg)
			t.Fatalf("close tmp nupkg: %v", err)
		}
		if err := os.Rename(tmpPkg, nupkgPath); err != nil {
			_ = os.Remove(tmpPkg)
			t.Fatalf("rename nupkg: %v", err)
		}
	}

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

	const hostServerJS = `'use strict';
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
server.listen(8080, '0.0.0.0', () => console.log('NODE_DB_INSPECTOR_LAB_READY'));
`
	pgURL := fmt.Sprintf("postgres://%s:%s@%s:5432/%s?sslmode=disable", dbLabPGUser, dbLabPGPass, dbLabPGHost, dbLabPGDB)
	envFileContent := fmt.Sprintf("MYSQL_URL=mysql://%s:%s@%s:3306/%s\n", dbLabMySQLUser, dbLabMySQLPass, dbLabMySQLHost, dbLabMySQLDB)

	nodeCtr, err := testcontainers.Run(ctx, dbLabNodeImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		tcnetwork.WithNetwork(nil, stack.netw),
		testcontainers.WithExposedPorts("8080/tcp"),
		testcontainers.WithEnv(map[string]string{
			"DATABASE_URL": pgURL,
		}),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(gen.Content),
				ContainerFilePath: "/opt/noone/noone-middleware.cjs",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(hostServerJS),
				ContainerFilePath: "/opt/noone/server.cjs",
				FileMode:          0o644,
			},
			testcontainers.ContainerFile{
				Reader:            strings.NewReader(envFileContent),
				ContainerFilePath: "/opt/noone/.env",
				FileMode:          0o644,
			},
		),
		testcontainers.WithCmd("sh", "-c", "cd /opt/noone && exec node /opt/noone/server.cjs"),
		dbLabLoopbackPortBinding(ctx, "8080/tcp"),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/health").
				WithPort("8080/tcp").
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithStartupTimeout(90*time.Second),
		),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "database-integration"}),
	)
	testcontainers.CleanupContainer(t, nodeCtr)
	if err != nil {
		t.Fatalf("start inspector node container (%s): %v\n%s", dbLabNodeImage, err, readContainerLogs(nodeCtr))
	}

	endpoint := dbLabContainerBaseURL(t, ctx, nodeCtr, "8080/tcp") + "/noone"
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

	// Re-scan and confirm AlreadySaved + MatchedConnectionID.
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

	// Query through the connection created directly from SuggestedConfig.
	qr, err := env.svc.QueryDatabase(ctx, actor, site.ID, created.ID, dbmanager.QueryRequest{
		SQL: "SELECT COUNT(*) AS cnt FROM paging_items",
	})
	if err != nil || qr == nil || len(qr.Rows) != 1 || fmt.Sprint(qr.Rows[0][0]) == "0" {
		t.Fatalf("QueryDatabase on discovered connection failed: qr=%+v err=%v", qr, err)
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

func containsString(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}
