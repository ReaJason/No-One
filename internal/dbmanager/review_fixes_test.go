package dbmanager

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/store"
)

func openTestManager(t *testing.T) *Manager {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewManager(st, t.TempDir())
}

func makeTestConn(id, siteID string, cfg ConnectionConfig) *Connection {
	return &Connection{
		ID:               id,
		SiteID:           siteID,
		ConnectionConfig: cfg,
	}
}

func makePluginOKResponse(res map[string]any) *InvokeResponse {
	raw, _ := json.Marshal(res)
	return &InvokeResponse{
		Data: map[string]any{
			"ok":     true,
			"result": raw,
		},
	}
}

func TestReadOnlyEnforcementOnExecuteAndMutateRows(t *testing.T) {
	ctx := context.Background()
	mgr := openTestManager(t)

	var invokedActions []string
	var lastReadOnlyArg any
	siteCtx := &SiteContext{
		SiteID:  "site-ro",
		Runtime: "php",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			act, _ := args["a"].(string)
			invokedActions = append(invokedActions, act)
			lastReadOnlyArg = args["ro"]
			return makePluginOKResponse(map[string]any{
				"kind": "rows",
				"rows": [][]any{{1}},
			}), nil
		},
	}

	roConn := makeTestConn("conn-ro", "site-ro", ConnectionConfig{
		Name:     "ro-sqlserver",
		Engine:   EngineSQLServer,
		Host:     "127.0.0.1",
		Database: "app",
		ReadOnly: true,
	})

	// Execute rejects multi-statement scripts containing write statements on read-only connections.
	if _, err := mgr.Execute(ctx, siteCtx, roConn, ExecuteRequest{
		SQL: "SELECT 1; DELETE FROM users WHERE id = 1;",
	}); err == nil {
		t.Fatal("expected read-only Execute to reject write statement")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("Execute error = %v, want read_only_violation", err)
	}
	if len(invokedActions) != 0 {
		t.Fatalf("plugin must not be invoked for rejected read-only Execute, got %v", invokedActions)
	}

	// Execute allows pure read-only batch and forwards ro=true to plugin.
	if _, err := mgr.Execute(ctx, siteCtx, roConn, ExecuteRequest{
		SQL: "SELECT 1; SELECT 2;",
	}); err != nil {
		t.Fatalf("read-only Execute with SELECT statements failed: %v", err)
	}
	if len(invokedActions) != 1 || lastReadOnlyArg != true {
		t.Fatalf("expected single exec invocation with ro=true, got actions=%v ro=%v", invokedActions, lastReadOnlyArg)
	}

	// MutateRows rejects execution on read-only connections, while PreviewSQL remains allowed.
	previewRes, err := mgr.MutateRows(ctx, siteCtx, roConn, MutateRequest{
		Table:      "users",
		PreviewSQL: true,
		Operations: []MutateOperation{{Op: "delete", Keys: map[string]any{"id": 1}}},
	})
	if err != nil || !previewRes.OK || len(previewRes.PreviewSQL) != 1 {
		t.Fatalf("MutateRows preview on read-only conn = %+v, err=%v", previewRes, err)
	}
	if _, err := mgr.MutateRows(ctx, siteCtx, roConn, MutateRequest{
		Table:      "users",
		Operations: []MutateOperation{{Op: "delete", Keys: map[string]any{"id": 1}}},
	}); err == nil {
		t.Fatal("expected MutateRows on read-only connection to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("MutateRows error = %v, want read_only_violation", err)
	}

	// Writable connection with an active TxReadOnly session also rejects Execute writes and MutateRows.
	rwConn := makeTestConn("conn-rw", "site-ro", ConnectionConfig{
		Name:     "rw-pg",
		Engine:   EnginePostgreSQL,
		Host:     "127.0.0.1",
		Database: "app",
		ReadOnly: false,
	})
	sess := &ActiveSession{
		SessionID:    "sess-tx-ro",
		SiteID:       "site-ro",
		ConnectionID: "conn-rw",
		ConfigHash:   rwConn.ConfigHash(),
		RemoteSID:    "remote-1",
		Mode:         "stateful",
		Transaction:  "active",
		TxReadOnly:   true,
		Capabilities: Capabilities{ReadOnlySession: true},
		Cursors:      map[string]time.Time{},
		execSem:      make(chan struct{}, 1),
		closedCh:     make(chan struct{}),
	}
	mgr.mu.Lock()
	mgr.sessions[sess.SessionID] = sess
	mgr.mu.Unlock()

	if _, err := mgr.Execute(ctx, siteCtx, rwConn, ExecuteRequest{
		SessionID: sess.SessionID,
		SQL:       "UPDATE users SET name = 'x' WHERE id = 1",
	}); err == nil {
		t.Fatal("expected Execute inside TxReadOnly session to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("TxReadOnly Execute error = %v, want read_only_violation", err)
	}
	if _, err := mgr.MutateRows(ctx, siteCtx, rwConn, MutateRequest{
		SessionID:  sess.SessionID,
		Table:      "users",
		Operations: []MutateOperation{{Op: "insert", Values: map[string]any{"name": "x"}}},
	}); err == nil {
		t.Fatal("expected MutateRows inside TxReadOnly session to fail")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeReadOnlyViolation {
		t.Fatalf("TxReadOnly MutateRows error = %v, want read_only_violation", err)
	}
}

func TestNodeAndMultiRuntimeTLSOracleCharsetAndAliasMapping(t *testing.T) {
	// 1. Engine aliases normalize consistently.
	for alias, want := range map[string]string{
		"mssql":     EngineSQLServer,
		"sqlsrv":    EngineSQLServer,
		"postgres":  EnginePostgreSQL,
		"pgsql":     EnginePostgreSQL,
		"sqlite3":   EngineSQLite,
		"kingbase8": EngineKingbase,
		"dameng":    EngineDM,
	} {
		if got := NormalizeEngineID(alias); got != want {
			t.Errorf("NormalizeEngineID(%q) = %q, want %q", alias, got, want)
		}
		cfg := ConnectionConfig{Name: "n", Engine: alias, Host: "127.0.0.1", Path: "/tmp/a.db"}
		if err := cfg.Validate(); err != nil {
			t.Errorf("Validate alias %q failed: %v", alias, err)
		}
		if cfg.Normalized().Engine != want {
			t.Errorf("Normalized().Engine for %q = %q, want %q", alias, cfg.Normalized().Engine, want)
		}
	}

	// 2. Oracle/DM reject unsupported require SSLMode.
	for _, eng := range []string{EngineOracle, EngineDM} {
		cfg := ConnectionConfig{Name: "bad-ssl", Engine: eng, Host: "127.0.0.1", SSLMode: "require"}
		if err := cfg.Validate(); err == nil {
			t.Errorf("expected Validate(%s, ssl_mode=require) to fail", eng)
		}
	}

	// 3. Node GaussDB / Kingbase default to pg_wire; URLOverride populates structured fields & TLS keys match.
	for _, eng := range []string{EngineGaussDB, EngineKingbase} {
		spec, err := BuildConnectionSpec("nodejs", ConnectionConfig{
			Name: "n-" + eng, Engine: eng, Host: "10.0.0.9", Database: "app",
		})
		if err != nil {
			t.Fatalf("BuildConnectionSpec(nodejs, %s): %v", eng, err)
		}
		if spec.Backend != "pg_wire" {
			t.Fatalf("nodejs %s default backend = %q, want pg_wire", eng, spec.Backend)
		}
	}

	nodeOverrideSpec, err := BuildConnectionSpec("nodejs", ConnectionConfig{
		Name:        "node-url",
		Engine:      EnginePostgreSQL,
		URLOverride: "postgresql://alice:pw@10.9.8.7:5439/prod?sslmode=verify-full&sslrootcert=/etc/ssl/ca.pem&client_encoding=GBK",
		NodeJS: &NodeJSConnectionOptions{
			CLIArgs: []string{"-h", "10.9.8.7"},
		},
	})
	if err != nil {
		t.Fatalf("BuildConnectionSpec node override: %v", err)
	}
	if nodeOverrideSpec.Host != "10.9.8.7" || nodeOverrideSpec.Port != 5439 || nodeOverrideSpec.Database != "prod" || nodeOverrideSpec.User != "alice" || nodeOverrideSpec.Pass != "pw" {
		t.Fatalf("node override failed to populate host/port/db/user: %+v", nodeOverrideSpec)
	}
	if nodeOverrideSpec.URL == "" || nodeOverrideSpec.Props["sslmode"] != "verify-full" || nodeOverrideSpec.Props["ssl_mode"] != "verify-full" || nodeOverrideSpec.Props["ca_cert_path"] != "/etc/ssl/ca.pem" || nodeOverrideSpec.Props["charset"] != "GBK" || nodeOverrideSpec.Props["cli_args"] != "-h 10.9.8.7" {
		t.Fatalf("node override props mismatch: %+v", nodeOverrideSpec.Props)
	}

	// 4. SQL Server trust & verify-full across Java, .NET, ASP, PHP.
	sqlTrustCfg := ConnectionConfig{Name: "ms-trust", Engine: EngineSQLServer, Host: "10.0.0.5", Database: "corp", SSLMode: "trust"}
	sqlVerifyCfg := ConnectionConfig{Name: "ms-verify", Engine: EngineSQLServer, Host: "10.0.0.5", Database: "corp", SSLMode: "verify-full"}

	if spec, _ := BuildConnectionSpec("java", sqlTrustCfg); !strings.Contains(spec.URL, "encrypt=true;trustServerCertificate=true") {
		t.Fatalf("java sqlserver trust URL = %q", spec.URL)
	}
	if spec, _ := BuildConnectionSpec("java", sqlVerifyCfg); !strings.Contains(spec.URL, "encrypt=true;trustServerCertificate=false") {
		t.Fatalf("java sqlserver verify-full URL = %q", spec.URL)
	}
	if spec, _ := BuildConnectionSpec("dotnet", sqlTrustCfg); !strings.Contains(spec.ConnStr, "Encrypt=True;TrustServerCertificate=True") {
		t.Fatalf("dotnet sqlserver trust ConnStr = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("dotnet", sqlVerifyCfg); !strings.Contains(spec.ConnStr, "Encrypt=True;TrustServerCertificate=False") {
		t.Fatalf("dotnet sqlserver verify-full ConnStr = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("asp", sqlTrustCfg); !strings.Contains(spec.ConnStr, "Encrypt=yes;TrustServerCertificate=yes") {
		t.Fatalf("asp sqlserver trust ConnStr = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("asp", sqlVerifyCfg); !strings.Contains(spec.ConnStr, "Encrypt=yes;TrustServerCertificate=no") {
		t.Fatalf("asp sqlserver verify-full ConnStr = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("php", sqlVerifyCfg); !strings.Contains(spec.DSN, "Encrypt=1;TrustServerCertificate=0") || spec.Props["encrypt"] != "true" || spec.Props["TrustServerCertificate"] != "false" {
		t.Fatalf("php sqlserver verify-full spec = %+v", spec)
	}

	// 5. Oracle engine-level options apply across Java, .NET, PHP, ASP without requiring cfg.Java.
	oraCfg := ConnectionConfig{
		Name:     "ora-sid",
		Engine:   EngineOracle,
		Host:     "10.1.2.3",
		Port:     1521,
		Database: "XE",
		Charset:  "ZHS16GBK",
		Username: "sys",
		Password: "pw",
		Oracle: &OracleConnectionOptions{
			AddressMode: "sid",
			LoginMode:   "sysdba",
		},
	}
	if spec, _ := BuildConnectionSpec("java", oraCfg); spec.URL != "jdbc:oracle:thin:@10.1.2.3:1521:XE" || spec.Props["internal_logon"] != "sysdba" {
		t.Fatalf("java oracle spec = %+v", spec)
	}
	if spec, _ := BuildConnectionSpec("dotnet", oraCfg); !strings.Contains(spec.ConnStr, "(SID=XE)") || !strings.Contains(spec.ConnStr, "DBA Privilege=SYSDBA") {
		t.Fatalf("dotnet oracle spec = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("php", oraCfg); !strings.Contains(spec.DSN, "(SID=XE)") || !strings.Contains(spec.DSN, "charset=ZHS16GBK") || spec.Props["internal_logon"] != "sysdba" {
		t.Fatalf("php oracle spec = %+v", spec)
	}
	if spec, _ := BuildConnectionSpec("asp", oraCfg); !strings.Contains(spec.ConnStr, "10.1.2.3:1521:XE") || !strings.Contains(spec.ConnStr, "DBA Privilege=SYSDBA") {
		t.Fatalf("asp oracle spec = %q", spec.ConnStr)
	}

	// 6. .NET CA cert and System.Data.SQLite read-only mode.
	if spec, _ := BuildConnectionSpec("dotnet", ConnectionConfig{
		Name: "dn-pg", Engine: EnginePostgreSQL, Host: "10.0.0.1", Database: "app", SSLMode: "verify-full", CACertPath: "/ca/root.crt",
	}); !strings.Contains(spec.ConnStr, "Root Certificate=/ca/root.crt") {
		t.Fatalf("dotnet pg CA ConnStr = %q", spec.ConnStr)
	}
	if spec, _ := BuildConnectionSpec("dotnet", ConnectionConfig{
		Name: "dn-sq", Engine: EngineSQLite, Path: "/tmp/a.db", ReadOnly: true,
		DotNet: &DotNetConnectionOptions{Provider: "System.Data.SQLite"},
	}); !strings.Contains(spec.ConnStr, "Read Only=True") {
		t.Fatalf("dotnet System.Data.SQLite ConnStr = %q", spec.ConnStr)
	}
}

func TestGenericDialectResolutionAndOracleVersionFlavor(t *testing.T) {
	ctx := context.Background()
	mgr := openTestManager(t)

	// Oracle 10g & 9i must normalize to oracle11 and paginate with ROWNUM, not OFFSET/FETCH.
	for _, ver := range []string{"10.2.0.5.0", "Oracle Database 10g Enterprise Edition Release 10.2.0.1.0", "9.2.0.8", "11.2.0.4"} {
		if fl := NormalizeFlavor(EngineOracle, &ServerInfo{Product: "Oracle", Version: ver}); fl != "oracle11" {
			t.Fatalf("NormalizeFlavor(oracle, %q) = %q, want oracle11", ver, fl)
		}
		paged := WrapPagination(FamilyOracle, NormalizeFlavor(EngineOracle, &ServerInfo{Product: "Oracle", Version: ver}), "SELECT id FROM t", 10, 0)
		if !strings.Contains(paged, "ROWNUM") {
			t.Fatalf("Oracle %q pagination = %q, want ROWNUM", ver, paged)
		}
	}
	if fl := NormalizeFlavor(EngineOracle, &ServerInfo{Product: "Oracle", Version: "19.3.0.0"}); fl != "oracle12" {
		t.Fatalf("NormalizeFlavor(oracle, 19.3) = %q, want oracle12", fl)
	}

	// Generic connection with explicit DialectFamily=mysql generates MySQL quotes, ? placeholders, and MySQL catalog SQL.
	var executedSQL string
	phpSiteCtx := &SiteContext{
		SiteID:  "site-gen",
		Runtime: "php",
		Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
			executedSQL, _ = args["q"].(string)
			return makePluginOKResponse(map[string]any{
				"kind":    "rows",
				"columns": []map[string]any{{"name": "name", "label": "name", "kind": "text"}},
				"rows":    [][]any{{"users"}},
			}), nil
		},
	}

	genMySQL := makeTestConn("conn-gen-my", "site-gen", ConnectionConfig{
		Name:          "gen-my",
		Engine:        EngineGeneric,
		DialectFamily: FamilyMySQL,
		Host:          "127.0.0.1",
		Database:      "shop",
	})
	plan, err := BuildMutationPlanForFamily("nodejs", mgr.ResolveConnectionFamily(genMySQL, ""), "", "users", []MutateOperation{
		{Op: "insert", Values: map[string]any{"name": "alice"}},
	})
	if err != nil {
		t.Fatalf("BuildMutationPlanForFamily: %v", err)
	}
	if !strings.Contains(plan[0].SQL, "`users`") || !strings.Contains(plan[0].SQL, "VALUES (?)") {
		t.Fatalf("generic mysql mutation SQL = %q, want backticks and ?", plan[0].SQL)
	}

	if _, err := mgr.LoadCatalog(ctx, phpSiteCtx, genMySQL, CatalogRequest{Action: "databases", Refresh: true}); err != nil {
		t.Fatalf("LoadCatalog generic mysql: %v", err)
	}
	if !strings.Contains(executedSQL, "information_schema.SCHEMATA") {
		t.Fatalf("generic mysql catalog SQL = %q, want MySQL information_schema.SCHEMATA", executedSQL)
	}

	// Generic connection with unknown dialect on PHP must fail cleanly instead of issuing pg_catalog queries.
	genUnknown := makeTestConn("conn-gen-unk", "site-gen", ConnectionConfig{
		Name:   "gen-unk",
		Engine: EngineGeneric,
		Host:   "127.0.0.1",
	})
	if _, err := mgr.LoadCatalog(ctx, phpSiteCtx, genUnknown, CatalogRequest{Action: "databases", Refresh: true}); err == nil {
		t.Fatal("expected unknown generic catalog on PHP to fail with capability_unsupported")
	} else if dbErr, ok := errors.AsType[*Error](err); !ok || dbErr.Code != CodeCapabilityUnsupported {
		t.Fatalf("unknown generic catalog err = %v, want capability_unsupported", err)
	}
}

func TestNodePluginIntegrationWireOverrideAndTLSCA(t *testing.T) {
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	pluginPath, err := filepath.Abs(filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "node", "db_manager.js"))
	if err != nil {
		t.Fatalf("abs plugin path: %v", err)
	}

	// Start a real local TCP listener speaking minimal PostgreSQL SSLRequest ('N') + StartupMessage capture.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	receivedStartup := make(chan string, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 512)
		n, _ := conn.Read(buf)
		if n >= 8 {
			// Reply 'N' (no SSL) if client sent SSLRequest (80877103 = 0x04d2162f)
			if buf[4] == 0x04 && buf[5] == 0xd2 && buf[6] == 0x16 && buf[7] == 0x2f {
				_, _ = conn.Write([]byte{'N'})
				n, _ = conn.Read(buf)
			}
		}
		receivedStartup <- string(buf[:n])
		// Send ErrorResponse ('E') so plugin terminates immediately.
		errPayload := []byte("SERROR\x00C28P01\x00Mauth failed\x00\x00")
		msg := make([]byte, 5+len(errPayload))
		msg[0] = 'E'
		msgLen := 4 + len(errPayload)
		msg[1] = byte(msgLen >> 24)
		msg[2] = byte(msgLen >> 16)
		msg[3] = byte(msgLen >> 8)
		msg[4] = byte(msgLen)
		copy(msg[5:], errPayload)
		_, _ = conn.Write(msg)
	}()

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected listener addr type: %T", ln.Addr())
	}
	script := `
const plugin = require(process.argv[1]);
const decode = (res) => {
  if (!res) return {};
  const errBuf = res.error;
  if (Buffer.isBuffer(errBuf)) {
    try { return { ok: res.ok, error: JSON.parse(errBuf.toString('utf8')) }; } catch (_) { return { ok: res.ok, error: errBuf.toString('utf8') }; }
  }
  return res;
};
(async () => {
  // 1. Verify URL override + charset + ssl_mode=disable reaches listener with client_encoding=GBK.
  const out1 = await plugin.exec({
    a: 'test',
    c: {
      engine: 'postgresql',
      backend: 'pg_wire',
      url: 'postgresql://bob:pw@127.0.0.1:' + process.argv[2] + '/sales?ssl_mode=disable&charset=GBK',
      connect_timeout_ms: 3000,
    }
  });
  // 2. Verify missing ca_cert_path fails with tls_failed rather than silently ignoring CA.
  const out2 = await plugin.exec({
    a: 'test',
    c: {
      engine: 'postgresql',
      backend: 'pg_wire',
      host: '127.0.0.1',
      port: Number(process.argv[2]),
      props: { ssl_mode: 'verify-full', ca_cert_path: '/nonexistent/noone-ca-test.pem' },
      connect_timeout_ms: 3000,
    }
  });
  console.log(JSON.stringify({ out1: decode(out1), out2: decode(out2) }));
  plugin.close();
})().catch((e) => { console.error(e); process.exit(1); });
`
	cmd := exec.Command(nodeBin, "-e", script, pluginPath, strings.Split(addr.String(), ":")[1])
	outBytes, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("node plugin execution failed: %v\noutput: %s", runErr, string(outBytes))
	}

	select {
	case startup := <-receivedStartup:
		if !strings.Contains(startup, "sales") || !strings.Contains(startup, "client_encoding\x00GBK") {
			t.Fatalf("unexpected PostgreSQL startup packet: %q", startup)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Node plugin TCP connection via url override")
	}
	if !strings.Contains(string(outBytes), `"code":"tls_failed"`) && !strings.Contains(string(outBytes), "failed to read CA certificate") {
		t.Fatalf("expected missing CA file to produce tls_failed error, got: %s", string(outBytes))
	}
}
