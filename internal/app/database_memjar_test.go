package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/dbmanager"
)

func buildInMemoryTestJDBCDriverJAR(t *testing.T, javaHome string, markerText string) []byte {
	t.Helper()
	javacName := "javac"
	if runtime.GOOS == "windows" {
		javacName = "javac.exe"
	}
	javacBin := filepath.Join(javaHome, "bin", javacName)
	if _, err := os.Stat(javacBin); err != nil {
		t.Skipf("javac not available at %s: %v", javacBin, err)
	}

	tmpDir := t.TempDir()
	pkgDir := filepath.Join(tmpDir, "memdrv")
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		t.Fatal(err)
	}

	driverSrc := `package memdrv;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.sql.Connection;
import java.sql.DatabaseMetaData;
import java.sql.Driver;
import java.sql.DriverPropertyInfo;
import java.sql.ResultSet;
import java.sql.ResultSetMetaData;
import java.sql.SQLException;
import java.sql.SQLFeatureNotSupportedException;
import java.sql.Statement;
import java.sql.Types;
import java.util.Properties;
import java.util.logging.Logger;

public final class MemTestDriver implements Driver {
    private static final String PREFIX = "jdbc:memtest:";

    public boolean acceptsURL(String url) throws SQLException {
        return url != null && url.startsWith(PREFIX);
    }

    public Connection connect(String url, Properties info) throws SQLException {
        if (!acceptsURL(url)) {
            return null;
        }
        final String marker = readMarker();
        final ClassLoader cl = MemTestDriver.class.getClassLoader();
        final boolean[] state = new boolean[]{false, false}; // [closed, readOnly]

        final ResultSetMetaData rsmd = (ResultSetMetaData) Proxy.newProxyInstance(
            cl,
            new Class<?>[]{ResultSetMetaData.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] args) {
                    String m = method.getName();
                    if ("getColumnCount".equals(m)) return Integer.valueOf(1);
                    if ("getColumnName".equals(m) || "getColumnLabel".equals(m)) return "greeting";
                    if ("getColumnType".equals(m)) return Integer.valueOf(Types.VARCHAR);
                    if ("getColumnTypeName".equals(m)) return "VARCHAR";
                    if ("getPrecision".equals(m)) return Integer.valueOf(64);
                    if ("getScale".equals(m)) return Integer.valueOf(0);
                    if ("isNullable".equals(m)) return Integer.valueOf(ResultSetMetaData.columnNullable);
                    if ("getSchemaName".equals(m) || "getTableName".equals(m) || "getCatalogName".equals(m)) return "";
                    if ("toString".equals(m)) return "MemTestRSMD";
                    return defaultReturn(method.getReturnType());
                }
            }
        );

        final DatabaseMetaData meta = (DatabaseMetaData) Proxy.newProxyInstance(
            cl,
            new Class<?>[]{DatabaseMetaData.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] args) {
                    String m = method.getName();
                    if ("getDatabaseProductName".equals(m)) return "MemJarTestDB";
                    if ("getDatabaseProductVersion".equals(m)) return "1.0-" + marker;
                    if ("getDriverName".equals(m)) return "MemTestDriver";
                    if ("getDriverVersion".equals(m)) {
                        java.security.CodeSource cs = MemTestDriver.class.getProtectionDomain().getCodeSource();
                        return (cs == null || cs.getLocation() == null) ? "1.0.0-in-memory" : ("1.0.0-file:" + cs.getLocation());
                    }
                    if ("supportsTransactions".equals(m)) return Boolean.FALSE;
                    if ("toString".equals(m)) return "MemTestMeta";
                    return defaultReturn(method.getReturnType());
                }
            }
        );

        return (Connection) Proxy.newProxyInstance(
            cl,
            new Class<?>[]{Connection.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] args) {
                    String m = method.getName();
                    if ("getMetaData".equals(m)) return meta;
                    if ("isClosed".equals(m)) return Boolean.valueOf(state[0]);
                    if ("close".equals(m)) {
                        state[0] = true;
                        return null;
                    }
                    if ("isValid".equals(m)) return Boolean.valueOf(!state[0]);
                    if ("getAutoCommit".equals(m)) return Boolean.TRUE;
                    if ("isReadOnly".equals(m)) return Boolean.valueOf(state[1]);
                    if ("setReadOnly".equals(m)) {
                        if (args != null && args.length > 0 && args[0] instanceof Boolean) {
                            state[1] = ((Boolean) args[0]).booleanValue();
                        }
                        return null;
                    }
                    if ("createStatement".equals(m)) {
                        return newStatement(cl, rsmd, marker);
                    }
                    if ("toString".equals(m)) return "MemTestConnection";
                    return defaultReturn(method.getReturnType());
                }
            }
        );
    }

    private static Statement newStatement(final ClassLoader cl, final ResultSetMetaData rsmd, final String marker) {
        final ResultSet[] current = new ResultSet[1];
        return (Statement) Proxy.newProxyInstance(
            cl,
            new Class<?>[]{Statement.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] args) {
                    String m = method.getName();
                    if ("execute".equals(m)) {
                        current[0] = newResultSet(cl, rsmd, marker);
                        return Boolean.TRUE;
                    }
                    if ("executeQuery".equals(m)) {
                        current[0] = newResultSet(cl, rsmd, marker);
                        return current[0];
                    }
                    if ("getResultSet".equals(m)) return current[0];
                    if ("getUpdateCount".equals(m)) return Integer.valueOf(-1);
                    if ("getMoreResults".equals(m)) return Boolean.FALSE;
                    if ("toString".equals(m)) return "MemTestStatement";
                    return defaultReturn(method.getReturnType());
                }
            }
        );
    }

    private static ResultSet newResultSet(ClassLoader cl, final ResultSetMetaData rsmd, final String marker) {
        final int[] row = new int[]{0};
        final String cellVal = "hello-from-memjar:" + marker;
        return (ResultSet) Proxy.newProxyInstance(
            cl,
            new Class<?>[]{ResultSet.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] args) {
                    String m = method.getName();
                    if ("next".equals(m)) {
                        if (row[0] == 0) {
                            row[0] = 1;
                            return Boolean.TRUE;
                        }
                        return Boolean.FALSE;
                    }
                    if ("getMetaData".equals(m)) return rsmd;
                    if ("getObject".equals(m) || "getString".equals(m)) return cellVal;
                    if ("wasNull".equals(m)) return Boolean.FALSE;
                    if ("toString".equals(m)) return "MemTestResultSet";
                    return defaultReturn(method.getReturnType());
                }
            }
        );
    }

    private static String readMarker() {
        InputStream in = MemTestDriver.class.getResourceAsStream("/META-INF/memdrv-marker.txt");
        if (in == null) {
            return "missing-resource";
        }
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[256];
            int n;
            while ((n = in.read(buf)) > 0) {
                out.write(buf, 0, n);
            }
            return new String(out.toByteArray(), "UTF-8").trim();
        } catch (Throwable t) {
            return "err:" + t.getMessage();
        } finally {
            try { in.close(); } catch (Throwable ignored) {}
        }
    }

    private static Object defaultReturn(Class<?> rt) {
        if (rt == Boolean.TYPE) return Boolean.FALSE;
        if (rt == Integer.TYPE) return Integer.valueOf(0);
        if (rt == Long.TYPE) return Long.valueOf(0L);
        if (rt == Short.TYPE) return Short.valueOf((short) 0);
        if (rt == Byte.TYPE) return Byte.valueOf((byte) 0);
        if (rt == Double.TYPE) return Double.valueOf(0.0);
        if (rt == Float.TYPE) return Float.valueOf(0.0f);
        if (rt == Character.TYPE) return Character.valueOf('\0');
        return null;
    }

    public DriverPropertyInfo[] getPropertyInfo(String url, Properties info) {
        return new DriverPropertyInfo[0];
    }

    public int getMajorVersion() { return 1; }
    public int getMinorVersion() { return 0; }
    public boolean jdbcCompliant() { return false; }
    public Logger getParentLogger() throws SQLFeatureNotSupportedException {
        throw new SQLFeatureNotSupportedException();
    }
}
`
	srcFile := filepath.Join(pkgDir, "MemTestDriver.java")
	if err := os.WriteFile(srcFile, []byte(driverSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	compileCmd := exec.Command(javacBin, "-d", tmpDir, srcFile)
	if out, err := compileCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile MemTestDriver failed: %v\n%s", err, string(out))
	}

	var jarBuf bytes.Buffer
	zw := zip.NewWriter(&jarBuf)

	addEntry := func(name string, data []byte) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}

	addEntry("META-INF/MANIFEST.MF", []byte("Manifest-Version: 1.0\r\nImplementation-Version: 1.0.0-mem\r\n\r\n"))
	addEntry("META-INF/services/java.sql.Driver", []byte("memdrv.MemTestDriver\n"))
	addEntry("META-INF/memdrv-marker.txt", []byte(markerText+"\n"))

	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	classCount := 0
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".class") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(pkgDir, ent.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}
		addEntry("memdrv/"+ent.Name(), raw)
		classCount++
	}
	if classCount == 0 {
		t.Fatal("expected compiled MemTestDriver .class files")
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return jarBuf.Bytes()
}

func TestDatabaseManagerMemoryJarDriverRealJVM(t *testing.T) {
	jdkHome := resolveTestJDKHome(t)

	jarBytes := buildInMemoryTestJDBCDriverJAR(t, jdkHome, "zero-disk-ok")

	psk := bytes.Repeat([]byte{0x73}, 32)
	endpoint := startRealJavaNNEPServer(t, jdkHome, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealJavaDB-MemJar",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Mount the compiled JDBC driver JAR purely in memory via LoadJavaJAR (zero target disk write).
	loadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(jarBytes),
		Label:       "mem-jdbc-driver.jar",
	})
	if err != nil || loadEnv == nil || loadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(load_memory) failed: env=%+v err=%v", loadEnv, err)
	}
	jarID := javaExecMapString(javaExecDataMap(t, loadEnv), "jar_id")
	if !strings.HasPrefix(jarID, "jar_") {
		t.Fatalf("expected jar_* handle ID, got %q", jarID)
	}
	jarRef := "jar:" + jarID

	// 2. db.manager `drivers`: scans META-INF/services/java.sql.Driver and loads MemTestDriver from memory.
	inspRes, err := svc.InspectDatabaseDrivers(ctx, app.AdminActor(), site.ID, dbmanager.EngineGeneric, []string{jarRef})
	if err != nil {
		t.Fatalf("InspectDatabaseDrivers(%s): %v", jarRef, err)
	}
	foundJarReport := false
	for _, j := range inspRes.Jars {
		if j.Path == jarRef {
			foundJarReport = true
			if !j.Compatible || !slices.Contains(j.Services, "memdrv.MemTestDriver") || j.ManifestVersion != "1.0.0-mem" {
				t.Fatalf("unexpected memory jar report: %+v", j)
			}
		}
	}
	if !foundJarReport {
		t.Fatalf("expected jar report for %s, got jars=%+v", jarRef, inspRes.Jars)
	}
	foundCandidate := false
	for _, c := range inspRes.Candidates {
		if c.Driver == "memdrv.MemTestDriver" {
			foundCandidate = true
			if !c.Loaded || !c.Compatible || c.Source != "libs" {
				t.Fatalf("unexpected MemTestDriver candidate: %+v", c)
			}
		}
	}
	if !foundCandidate {
		t.Fatalf("expected memdrv.MemTestDriver in candidates, got %+v", inspRes.Candidates)
	}

	// 3. Create DB connection using `jar:<jar_id>` in Java.DriverLibs and run `test`.
	conn, err := svc.CreateDatabaseConnection(ctx, app.AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name:        "MemJarJDBC",
		Engine:      dbmanager.EngineGeneric,
		URLOverride: "jdbc:memtest://in-memory",
		Java: &dbmanager.JavaConnectionOptions{
			DriverClass: "memdrv.MemTestDriver",
			DriverLibs:  []string{jarRef},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection: %v", err)
	}

	// Second DB call reuses SHA-256 cached memory JAR on target (mem_jar_shas) without re-uploading bytes.
	testRes, err := svc.TestDatabaseConnection(ctx, app.AdminActor(), site.ID, conn.ID)
	if err != nil {
		t.Fatalf("TestDatabaseConnection(jar:<id>): %v", err)
	}
	if !testRes.OK || testRes.Server == nil || testRes.Server.Product != "MemJarTestDB" || testRes.Server.Version != "1.0-zero-disk-ok" || testRes.Server.DriverVersion != "1.0.0-in-memory" {
		t.Fatalf("unexpected TestDatabaseConnection result: %+v", testRes)
	}

	// 4. Open stateful session and execute a query via the in-memory JDBC driver.
	openRes, err := svc.OpenDatabaseSession(ctx, app.AdminActor(), site.ID, conn.ID, false)
	if err != nil {
		t.Fatalf("OpenDatabaseSession: %v", err)
	}
	if !openRes.OK || openRes.SessionID == "" || openRes.Server == nil || openRes.Server.Product != "MemJarTestDB" {
		t.Fatalf("unexpected OpenDatabaseSession result: %+v", openRes)
	}
	queryRes, err := svc.QueryDatabase(ctx, app.AdminActor(), site.ID, conn.ID, dbmanager.QueryRequest{
		SessionID: openRes.SessionID,
		SQL:       "SELECT 1",
	})
	if err != nil {
		t.Fatalf("QueryDatabase(memjar): %v", err)
	}
	if queryRes.RowCount != 1 || len(queryRes.Rows) != 1 || len(queryRes.Rows[0]) != 1 || queryRes.Rows[0][0] != "hello-from-memjar:zero-disk-ok" {
		t.Fatalf("unexpected QueryDatabase rows: %+v", queryRes)
	}
	if err := svc.CloseDatabaseSession(ctx, app.AdminActor(), site.ID, conn.ID, openRes.SessionID); err != nil {
		t.Fatalf("CloseDatabaseSession: %v", err)
	}

	// 5. Unload db.manager plugin so target MEM_JAR_CACHE is cleared, then test again:
	// control plane must automatically recover from mem_jar_cache_miss by re-uploading mem_jars.
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, dbmanager.PluginID); err != nil {
		t.Fatalf("UnloadSitePlugin(db.manager): %v", err)
	}
	recoveredRes, err := svc.TestDatabaseConnection(ctx, app.AdminActor(), site.ID, conn.ID)
	if err != nil {
		t.Fatalf("TestDatabaseConnection after db.manager unload (mem_jar_cache_miss recovery): %v", err)
	}
	if !recoveredRes.OK || recoveredRes.Server == nil || recoveredRes.Server.Version != "1.0-zero-disk-ok" {
		t.Fatalf("unexpected recovered TestDatabaseConnection result: %+v", recoveredRes)
	}

	// 6. Bare `jar_*` handle ID (without `jar:` prefix) is also accepted directly in driver_libs.
	bareConn, err := svc.CreateDatabaseConnection(ctx, app.AdminActor(), site.ID, dbmanager.ConnectionConfig{
		Name:        "MemJarJDBCBare",
		Engine:      dbmanager.EngineGeneric,
		URLOverride: "jdbc:memtest://bare-id",
		Java: &dbmanager.JavaConnectionOptions{
			DriverClass: "memdrv.MemTestDriver",
			DriverLibs:  []string{jarID},
		},
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection(bare jarID): %v", err)
	}
	bareRes, err := svc.TestDatabaseConnection(ctx, app.AdminActor(), site.ID, bareConn.ID)
	if err != nil {
		t.Fatalf("TestDatabaseConnection(bare jarID): %v", err)
	}
	if !bareRes.OK || bareRes.Server == nil || bareRes.Server.Product != "MemJarTestDB" {
		t.Fatalf("unexpected bare jarID TestDatabaseConnection result: %+v", bareRes)
	}

	// 7. Disk-mounted JAR handle referenced via `jar:<disk_jar_id>` resolves to its target disk path.
	diskJarPath := filepath.Join(evalRealTempDir(t), "disk-jdbc-driver.jar")
	if err := os.WriteFile(diskJarPath, jarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	diskLoadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action: "load_disk",
		Path:   diskJarPath,
	})
	if err != nil || diskLoadEnv == nil || diskLoadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(load_disk) failed: env=%+v err=%v", diskLoadEnv, err)
	}
	diskJarID := javaExecMapString(javaExecDataMap(t, diskLoadEnv), "jar_id")
	diskInsp, err := svc.InspectDatabaseDrivers(ctx, app.AdminActor(), site.ID, dbmanager.EngineGeneric, []string{"jar:" + diskJarID})
	if err != nil {
		t.Fatalf("InspectDatabaseDrivers(disk jar ref): %v", err)
	}
	foundDiskJar := false
	for _, j := range diskInsp.Jars {
		if j.Path == diskJarPath && j.Compatible && slices.Contains(j.Services, "memdrv.MemTestDriver") {
			foundDiskJar = true
			break
		}
	}
	if !foundDiskJar {
		t.Fatalf("expected jar:%s to resolve to target disk path %s, got jars=%+v", diskJarID, diskJarPath, diskInsp.Jars)
	}
}
