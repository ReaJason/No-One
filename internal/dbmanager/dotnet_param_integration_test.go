package dbmanager

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDotNetMutationPlanPlaceholderAlignment(t *testing.T) {
	ops := []MutateOperation{
		{
			Op:     "insert",
			Values: map[string]any{"id": 10, "name": "alice", "role": "admin"},
		},
		{
			Op:     "update",
			Values: map[string]any{"name": "alice_v2", "role": "auditor"},
			Keys:   map[string]any{"id": 10},
		},
		{
			Op:   "delete",
			Keys: map[string]any{"id": 10, "role": "auditor"},
		},
	}

	atFamilies := []string{FamilySQLServer, FamilyPostgreSQL, FamilyMySQL, FamilySQLite}
	for _, fam := range atFamilies {
		plan, err := BuildMutationPlanForFamily("dotnet", fam, "", "users", ops)
		if err != nil {
			t.Fatalf("BuildMutationPlanForFamily(%s): %v", fam, err)
		}
		if len(plan) != 3 {
			t.Fatalf("plan len = %d, want 3", len(plan))
		}
		if !strings.Contains(plan[0].SQL, "VALUES (@p1, @p2, @p3)") {
			t.Fatalf("%s insert SQL = %q, want 1-based @p1..@p3", fam, plan[0].SQL)
		}
		if !strings.Contains(plan[1].SQL, "@p1") || !strings.Contains(plan[1].SQL, "@p2") || !strings.Contains(plan[1].SQL, "@p3") || strings.Contains(plan[1].SQL, "@p0") {
			t.Fatalf("%s update SQL = %q, want 1-based @p1..@p3 without @p0", fam, plan[1].SQL)
		}
		if !strings.Contains(plan[2].SQL, "@p1") || !strings.Contains(plan[2].SQL, "@p2") || strings.Contains(plan[2].SQL, "@p0") {
			t.Fatalf("%s delete SQL = %q, want 1-based @p1..@p2 without @p0", fam, plan[2].SQL)
		}
	}

	oraPlan, err := BuildMutationPlanForFamily("dotnet", FamilyOracle, "APP", "USERS", ops)
	if err != nil {
		t.Fatalf("BuildMutationPlanForFamily(oracle): %v", err)
	}
	if !strings.Contains(oraPlan[0].SQL, "VALUES (:p1, :p2, :p3)") {
		t.Fatalf("oracle insert SQL = %q, want 1-based :p1..:p3", oraPlan[0].SQL)
	}
	if !strings.Contains(oraPlan[1].SQL, ":p1") || !strings.Contains(oraPlan[1].SQL, ":p2") || !strings.Contains(oraPlan[1].SQL, ":p3") || strings.Contains(oraPlan[1].SQL, ":p0") {
		t.Fatalf("oracle update SQL = %q, want 1-based :p1..:p3 without :p0", oraPlan[1].SQL)
	}
	if !strings.Contains(oraPlan[2].SQL, ":p1") || !strings.Contains(oraPlan[2].SQL, ":p2") || strings.Contains(oraPlan[2].SQL, ":p0") {
		t.Fatalf("oracle delete SQL = %q, want 1-based :p1..:p2 without :p0", oraPlan[2].SQL)
	}

	pluginFiles := []string{
		filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "dotnet", "DbManagerPlugin.cs"),
		filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "dotnet", "DbManagerPluginModern.cs"),
	}
	for _, rel := range pluginFiles {
		raw, readErr := os.ReadFile(rel)
		if readErr != nil {
			t.Fatalf("read %s: %v", rel, readErr)
		}
		src := string(raw)
		for _, needle := range []string{`ContainsPlaceholder(sql, ":p1")`, `ContainsPlaceholder(sql, "@p1")`, `ContainsPlaceholder(sql, "@p0")`, `baseIndex`} {
			if !strings.Contains(src, needle) {
				t.Fatalf("%s missing expected parameter binding logic %q", rel, needle)
			}
		}
	}
}

type dotnetBridgeProcess struct {
	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
}

func startDotNetPluginBridge(t *testing.T, dotnetBin, pluginCSPath string) *dotnetBridgeProcess {
	t.Helper()
	absPlugin, err := filepath.Abs(pluginCSPath)
	if err != nil {
		t.Fatalf("abs plugin path: %v", err)
	}
	tmpDir := t.TempDir()
	projDir := filepath.Join(tmpDir, "host")
	outDir := filepath.Join(tmpDir, "out")
	objDir := filepath.Join(tmpDir, "obj") + string(filepath.Separator)
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir projDir: %v", err)
	}

	csproj := fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include=%q />
    <Compile Include="BridgeMain.cs" />
  </ItemGroup>
</Project>
`, absPlugin)
	if err := os.WriteFile(filepath.Join(projDir, "BridgeHost.csproj"), []byte(csproj), 0o644); err != nil {
		t.Fatalf("write csproj: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projDir, "BridgeMain.cs"), []byte(dotnetPluginBridgeSource), 0o644); err != nil {
		t.Fatalf("write BridgeMain.cs: %v", err)
	}

	buildCmd := exec.Command(
		dotnetBin, "build", filepath.Join(projDir, "BridgeHost.csproj"),
		"-c", "Release",
		"-o", outDir,
		"-p:BaseIntermediateOutputPath="+objDir,
		"-p:MSBuildProjectExtensionsPath="+objDir,
	)
	buildCmd.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	if out, buildErr := buildCmd.CombinedOutput(); buildErr != nil {
		t.Fatalf("dotnet build bridge for %s failed: %v\n%s", filepath.Base(pluginCSPath), buildErr, string(out))
	}

	runCmd := exec.Command(dotnetBin, filepath.Join(outDir, "BridgeHost.dll"))
	runCmd.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	stdin, err := runCmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := runCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	var stderrBuf strings.Builder
	runCmd.Stderr = &stderrBuf
	if err := runCmd.Start(); err != nil {
		t.Fatalf("start BridgeHost: %v", err)
	}

	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	bridge := &dotnetBridgeProcess{
		cmd:     runCmd,
		stdin:   stdin,
		scanner: sc,
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = runCmd.Wait()
	})
	return bridge
}

func (b *dotnetBridgeProcess) Invoke(args map[string]any) (map[string]any, []string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	line, err := json.Marshal(args)
	if err != nil {
		return nil, nil, err
	}
	if _, err := b.stdin.Write(append(line, '\n')); err != nil {
		return nil, nil, err
	}
	if !b.scanner.Scan() {
		if scanErr := b.scanner.Err(); scanErr != nil {
			return nil, nil, scanErr
		}
		return nil, nil, fmt.Errorf("unexpected EOF from dotnet plugin bridge")
	}

	var resp struct {
		Out        map[string]any `json:"out"`
		RjBase64   string         `json:"rj_b64"`
		BoundNames []string       `json:"bound_names"`
	}
	if err := json.Unmarshal(b.scanner.Bytes(), &resp); err != nil {
		return nil, nil, fmt.Errorf("unmarshal bridge response: %w", err)
	}
	if resp.Out == nil {
		resp.Out = map[string]any{}
	}
	if resp.RjBase64 != "" {
		raw, decErr := base64.StdEncoding.DecodeString(resp.RjBase64)
		if decErr != nil {
			return nil, nil, decErr
		}
		resp.Out["rj"] = raw
	}
	return resp.Out, resp.BoundNames, nil
}

func TestDotNetPluginEndToEndParameterBinding(t *testing.T) {
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet binary not available")
	}

	variants := []struct {
		name string
		path string
	}{
		{name: "net8_modern", path: filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "dotnet", "DbManagerPluginModern.cs")},
		{name: "net35_compat", path: filepath.Join("..", "..", "runtimes", "plugins", "db_manager", "dotnet", "DbManagerPlugin.cs")},
	}

	for _, variant := range variants {
		t.Run(variant.name, func(t *testing.T) {
			bridge := startDotNetPluginBridge(t, dotnetBin, variant.path)
			ctx := context.Background()
			mgr := openTestManager(t)

			var recordedParamSets [][]string
			siteCtx := &SiteContext{
				SiteID:  "site-dotnet-" + variant.name,
				Runtime: "dotnet",
				Invoke: func(_ context.Context, args map[string]any, _ InvokeOptions) (*InvokeResponse, error) {
					out, bound, invokeErr := bridge.Invoke(args)
					if invokeErr != nil {
						return nil, invokeErr
					}
					if len(bound) > 0 {
						recordedParamSets = append(recordedParamSets, bound)
					}
					return &InvokeResponse{Data: out}, nil
				},
			}

			sqlSrvConn := makeTestConn("conn-mssql-"+variant.name, siteCtx.SiteID, ConnectionConfig{
				Name:                     "mssql-test",
				Engine:                   EngineSQLServer,
				ConnectionStringOverride: "Server=inproc",
				DotNet:                   &DotNetConnectionOptions{Provider: "NoOneVerify.SqlClient"},
			})
			sqlSrvSess, err := mgr.OpenSession(ctx, siteCtx, sqlSrvConn, false)
			if err != nil {
				t.Fatalf("OpenSession(SQLServer) failed: %v", err)
			}
			recordedParamSets = nil
			for _, op := range []MutateOperation{
				{Op: "insert", Values: map[string]any{"id": 1, "name": "alice"}},
				{Op: "update", Values: map[string]any{"name": "alice_updated"}, Keys: map[string]any{"id": 1}},
				{Op: "delete", Keys: map[string]any{"id": 1}},
			} {
				singleRes, err := mgr.MutateRows(ctx, siteCtx, sqlSrvConn, MutateRequest{
					SessionID:  sqlSrvSess.SessionID,
					Table:      "users",
					Operations: []MutateOperation{op},
				})
				if err != nil {
					t.Fatalf("MutateRows(SQLServer, %s) failed: %v", op.Op, err)
				}
				if !singleRes.OK || singleRes.AffectedRows != 1 || singleRes.Applied != 1 {
					t.Fatalf("MutateRows(SQLServer, %s) = %+v, want OK=true AffectedRows=1 Applied=1", op.Op, singleRes)
				}
			}
			wantSQLServerParams := []string{"@p1,@p2", "@p1,@p2", "@p1"}
			if got := joinParamSets(recordedParamSets); got != strings.Join(wantSQLServerParams, "|") {
				t.Fatalf("SQLServer bound params = %q, want %q", got, strings.Join(wantSQLServerParams, "|"))
			}
			// Multi-row stateful mutation uses atomic batch exec end-to-end on real .NET plugins.
			mutRes, err := mgr.MutateRows(ctx, siteCtx, sqlSrvConn, MutateRequest{
				SessionID: sqlSrvSess.SessionID,
				Table:     "users",
				Operations: []MutateOperation{
					{Op: "insert", Values: map[string]any{"id": 1, "name": "alice"}},
					{Op: "update", Values: map[string]any{"name": "alice_updated"}, Keys: map[string]any{"id": 1}},
					{Op: "delete", Keys: map[string]any{"id": 1}},
				},
			})
			if err != nil {
				t.Fatalf("MutateRows(SQLServer batch) failed: %v", err)
			}
			if !mutRes.OK || mutRes.AffectedRows != 3 || mutRes.Applied != 3 {
				t.Fatalf("MutateRows(SQLServer batch) = %+v, want OK=true AffectedRows=3 Applied=3", mutRes)
			}
			_ = mgr.CloseSession(ctx, siteCtx, sqlSrvSess.SessionID)

			oracleConn := makeTestConn("conn-ora-"+variant.name, siteCtx.SiteID, ConnectionConfig{
				Name:                     "oracle-test",
				Engine:                   EngineOracle,
				ConnectionStringOverride: "Data Source=inproc",
				DotNet:                   &DotNetConnectionOptions{Provider: "NoOneVerify.Oracle.Client"},
			})
			oracleSess, err := mgr.OpenSession(ctx, siteCtx, oracleConn, false)
			if err != nil {
				t.Fatalf("OpenSession(Oracle) failed: %v", err)
			}
			recordedParamSets = nil
			for _, op := range []MutateOperation{
				{Op: "insert", Values: map[string]any{"ID": 7, "NAME": "bob"}},
				{Op: "update", Values: map[string]any{"NAME": "bob_v2"}, Keys: map[string]any{"ID": 7}},
			} {
				singleRes, err := mgr.MutateRows(ctx, siteCtx, oracleConn, MutateRequest{
					SessionID:  oracleSess.SessionID,
					Schema:     "APP",
					Table:      "USERS",
					Operations: []MutateOperation{op},
				})
				if err != nil {
					t.Fatalf("MutateRows(Oracle, %s) failed: %v", op.Op, err)
				}
				if !singleRes.OK || singleRes.AffectedRows != 1 || singleRes.Applied != 1 {
					t.Fatalf("MutateRows(Oracle, %s) = %+v, want OK=true AffectedRows=1 Applied=1", op.Op, singleRes)
				}
			}
			if got := joinParamSets(recordedParamSets); got != "p1,p2|p1,p2" {
				t.Fatalf("Oracle bound params = %q, want %q", got, "p1,p2|p1,p2")
			}
			oraRes, err := mgr.MutateRows(ctx, siteCtx, oracleConn, MutateRequest{
				SessionID: oracleSess.SessionID,
				Schema:    "APP",
				Table:     "USERS",
				Operations: []MutateOperation{
					{Op: "insert", Values: map[string]any{"ID": 7, "NAME": "bob"}},
					{Op: "update", Values: map[string]any{"NAME": "bob_v2"}, Keys: map[string]any{"ID": 7}},
				},
			})
			if err != nil {
				t.Fatalf("MutateRows(Oracle batch) failed: %v", err)
			}
			if !oraRes.OK || oraRes.AffectedRows != 2 || oraRes.Applied != 2 {
				t.Fatalf("MutateRows(Oracle batch) = %+v, want OK=true AffectedRows=2 Applied=2", oraRes)
			}
			_ = mgr.CloseSession(ctx, siteCtx, oracleSess.SessionID)

			dmConn := makeTestConn("conn-dm-"+variant.name, siteCtx.SiteID, ConnectionConfig{
				Name:                     "dm-test",
				Engine:                   EngineDM,
				ConnectionStringOverride: "Server=inproc",
				DotNet:                   &DotNetConnectionOptions{Provider: "NoOneVerify.DmClient"},
			})
			dmSess, err := mgr.OpenSession(ctx, siteCtx, dmConn, false)
			if err != nil {
				t.Fatalf("OpenSession(DM) failed: %v", err)
			}
			recordedParamSets = nil
			dmRes, err := mgr.MutateRows(ctx, siteCtx, dmConn, MutateRequest{
				SessionID: dmSess.SessionID,
				Table:     "USERS",
				Operations: []MutateOperation{
					{Op: "insert", Values: map[string]any{"ID": 9, "NAME": "carol"}},
				},
			})
			if err != nil {
				t.Fatalf("MutateRows(DM) failed: %v", err)
			}
			if !dmRes.OK || dmRes.AffectedRows != 1 || dmRes.Applied != 1 {
				t.Fatalf("MutateRows(DM) = %+v, want OK=true AffectedRows=1 Applied=1", dmRes)
			}
			if got := joinParamSets(recordedParamSets); got != ":p1,:p2" {
				t.Fatalf("DM bound params = %q, want %q", got, ":p1,:p2")
			}
			_ = mgr.CloseSession(ctx, siteCtx, dmSess.SessionID)

			zeroArgs := BuildPluginArgs(ActionParams{
				Action: "query",
				ConnSpec: &PluginConnectionSpec{
					Engine:  EngineSQLServer,
					Backend: "NoOneVerify.SqlClient",
					Driver:  "NoOneVerify.SqlClient",
					ConnStr: "Server=inproc",
				},
				SQL: "SELECT id, name FROM users WHERE id = @p0 AND name = @p1",
				Params: []BindParam{
					{Kind: "int", Value: "42"},
					{Kind: "text", Value: "manual"},
				},
			})
			zeroOut, zeroBound, err := bridge.Invoke(zeroArgs)
			if err != nil {
				t.Fatalf("0-based query invoke failed: %v", err)
			}
			decodedZero, err := DecodePluginResponse(zeroOut)
			if err != nil {
				t.Fatalf("DecodePluginResponse(0-based query): %v", err)
			}
			if decodedZero.Result == nil || decodedZero.Result.Kind != "rows" {
				t.Fatalf("0-based query result = %+v, want kind=rows", decodedZero.Result)
			}
			if got := strings.Join(zeroBound, ","); got != "@p0,@p1" {
				t.Fatalf("0-based bound params = %q, want @p0,@p1", got)
			}
		})
	}
}

func joinParamSets(sets [][]string) string {
	parts := make([]string, len(sets))
	for i, s := range sets {
		parts[i] = strings.Join(s, ",")
	}
	return strings.Join(parts, "|")
}

const dotnetPluginBridgeSource = `using System;
using System.Collections;
using System.Collections.Generic;
using System.Data;
using System.Data.Common;
using System.Globalization;
using System.Text;
using System.Text.Json;
using System.Text.RegularExpressions;

internal static class BridgeMain
{
    public static readonly List<string> LastBoundNames = new List<string>();

    public static int Main()
    {
        DbProviderFactories.RegisterFactory("NoOneVerify.SqlClient", new VerifyProviderFactory(false));
        DbProviderFactories.RegisterFactory("NoOneVerify.Oracle.Client", new VerifyProviderFactory(true));
        DbProviderFactories.RegisterFactory("NoOneVerify.DmClient", new VerifyProviderFactory(false));

        NoOnePlugin plugin = new NoOnePlugin();
        string line;
        while ((line = Console.In.ReadLine()) != null)
        {
            if (line.Trim().Length == 0) continue;
            LastBoundNames.Clear();
            using JsonDocument doc = JsonDocument.Parse(line);
            Dictionary<string, object> args = (Dictionary<string, object>)ConvertElement(doc.RootElement);
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            plugin.Equals(new object[] { "exec", args, outMap });

            string rjB64 = "";
            Dictionary<string, object> cleanOut = new Dictionary<string, object>();
            foreach (KeyValuePair<string, object> kv in outMap)
            {
                if (kv.Key == "rj" && kv.Value is byte[] rjBytes)
                {
                    rjB64 = Convert.ToBase64String(rjBytes);
                }
                else if (kv.Value is byte[] rawBytes)
                {
                    cleanOut[kv.Key] = Encoding.UTF8.GetString(rawBytes);
                }
                else
                {
                    cleanOut[kv.Key] = kv.Value;
                }
            }

            Dictionary<string, object> envelope = new Dictionary<string, object>
            {
                ["out"] = cleanOut,
                ["rj_b64"] = rjB64,
                ["bound_names"] = new List<string>(LastBoundNames)
            };
            Console.Out.WriteLine(JsonSerializer.Serialize(envelope));
            Console.Out.Flush();
        }
        plugin.Equals(new object[] { "close" });
        return 0;
    }

    private static object ConvertElement(JsonElement el)
    {
        switch (el.ValueKind)
        {
            case JsonValueKind.Object:
                Dictionary<string, object> map = new Dictionary<string, object>();
                foreach (JsonProperty prop in el.EnumerateObject())
                {
                    map[prop.Name] = ConvertElement(prop.Value);
                }
                return map;
            case JsonValueKind.Array:
                List<object> list = new List<object>();
                foreach (JsonElement item in el.EnumerateArray())
                {
                    list.Add(ConvertElement(item));
                }
                return list;
            case JsonValueKind.String:
                return el.GetString();
            case JsonValueKind.Number:
                if (el.TryGetInt64(out long l)) return l;
                return el.GetDouble();
            case JsonValueKind.True:
                return true;
            case JsonValueKind.False:
                return false;
            default:
                return null;
        }
    }
}

internal sealed class VerifyProviderFactory : DbProviderFactory
{
    private readonly bool _isOracle;
    public VerifyProviderFactory(bool isOracle) { _isOracle = isOracle; }
    public override DbConnection CreateConnection() => new VerifyConnection(_isOracle);
    public override DbCommand CreateCommand() => new VerifyCommand(_isOracle);
    public override DbParameter CreateParameter() => new VerifyParameter();
}

internal sealed class VerifyConnection : DbConnection
{
    private readonly bool _isOracle;
    private ConnectionState _state = ConnectionState.Closed;
    public VerifyConnection(bool isOracle) { _isOracle = isOracle; }
    public override string ConnectionString { get; set; } = "";
    public override string Database => "verify_db";
    public override string DataSource => "inproc";
    public override string ServerVersion => "1.0.0";
    public override ConnectionState State => _state;
    public override void ChangeDatabase(string databaseName) { }
    public override void Open() { _state = ConnectionState.Open; }
    public override void Close() { _state = ConnectionState.Closed; }
    protected override DbTransaction BeginDbTransaction(IsolationLevel isolationLevel) => new VerifyTx(this);
    protected override DbCommand CreateDbCommand() => new VerifyCommand(_isOracle) { Connection = this };
}

internal sealed class VerifyTx : DbTransaction
{
    private readonly DbConnection _conn;
    public VerifyTx(DbConnection conn) { _conn = conn; }
    public override IsolationLevel IsolationLevel => IsolationLevel.ReadCommitted;
    protected override DbConnection DbConnection => _conn;
    public override bool SupportsSavepoints => true;
    public override void Commit() { }
    public override void Rollback() { }
    public override void Save(string savepointName) { }
    public override void Rollback(string savepointName) { }
    public override void Release(string savepointName) { }
}

internal sealed class VerifyParameter : DbParameter
{
    public override DbType DbType { get; set; } = DbType.String;
    public override ParameterDirection Direction { get; set; } = ParameterDirection.Input;
    public override bool IsNullable { get; set; } = true;
    public override string ParameterName { get; set; } = "";
    public override int Size { get; set; }
    public override string SourceColumn { get; set; } = "";
    public override bool SourceColumnNullMapping { get; set; }
    public override object Value { get; set; }
    public override void ResetDbType() { DbType = DbType.String; }
}

internal sealed class VerifyParameterCollection : DbParameterCollection
{
    private readonly List<DbParameter> _items = new List<DbParameter>();
    public override int Count => _items.Count;
    public override object SyncRoot => ((ICollection)_items).SyncRoot;
    public override int Add(object value) { _items.Add((DbParameter)value); return _items.Count - 1; }
    public override void AddRange(Array values) { foreach (object v in values) Add(v); }
    public override void Clear() => _items.Clear();
    public override bool Contains(object value) => _items.Contains((DbParameter)value);
    public override bool Contains(string value) => IndexOf(value) >= 0;
    public override void CopyTo(Array array, int index) => ((ICollection)_items).CopyTo(array, index);
    public override IEnumerator GetEnumerator() => _items.GetEnumerator();
    public override int IndexOf(object value) => _items.IndexOf((DbParameter)value);
    public override int IndexOf(string parameterName) => _items.FindIndex(p => p.ParameterName == parameterName);
    public override void Insert(int index, object value) => _items.Insert(index, (DbParameter)value);
    public override void Remove(object value) => _items.Remove((DbParameter)value);
    public override void RemoveAt(int index) => _items.RemoveAt(index);
    public override void RemoveAt(string parameterName) { int i = IndexOf(parameterName); if (i >= 0) _items.RemoveAt(i); }
    protected override DbParameter GetParameter(int index) => _items[index];
    protected override DbParameter GetParameter(string parameterName) => _items[IndexOf(parameterName)];
    protected override void SetParameter(int index, DbParameter value) => _items[index] = value;
    protected override void SetParameter(string parameterName, DbParameter value) => _items[IndexOf(parameterName)] = value;
}

internal sealed class VerifyCommand : DbCommand
{
    private static readonly Regex PlaceholderRx = new Regex(@"([@:]p\d+)\b", RegexOptions.IgnoreCase | RegexOptions.Compiled);
    private readonly bool _isOracle;
    private readonly VerifyParameterCollection _params = new VerifyParameterCollection();
    public VerifyCommand(bool isOracle) { _isOracle = isOracle; }
    public override string CommandText { get; set; } = "";
    public override int CommandTimeout { get; set; } = 30;
    public override CommandType CommandType { get; set; } = CommandType.Text;
    public override bool DesignTimeVisible { get; set; }
    public override UpdateRowSource UpdatedRowSource { get; set; }
    protected override DbConnection DbConnection { get; set; }
    protected override DbParameterCollection DbParameterCollection => _params;
    protected override DbTransaction DbTransaction { get; set; }
    public override void Cancel() { }
    public override void Prepare() { }
    protected override DbParameter CreateDbParameter() => new VerifyParameter();

    public override int ExecuteNonQuery()
    {
        ValidateBindings();
        return 1;
    }

    public override object ExecuteScalar()
    {
        ValidateBindings();
        return 1;
    }

    protected override DbDataReader ExecuteDbDataReader(CommandBehavior behavior)
    {
        ValidateBindings();
        string trimmed = CommandText.TrimStart();
        if (trimmed.StartsWith("SELECT", StringComparison.OrdinalIgnoreCase))
        {
            DataTable dt = new DataTable();
            dt.Columns.Add("id", typeof(long));
            dt.Columns.Add("name", typeof(string));
            dt.Rows.Add(42L, "manual");
            return dt.CreateDataReader();
        }
        return new UpdateResultReader(1);
    }

    private void ValidateBindings()
    {
        if (_params.Count > 0)
        {
            BridgeMain.LastBoundNames.Clear();
            foreach (DbParameter p in _params) BridgeMain.LastBoundNames.Add(p.ParameterName);
        }

        MatchCollection matches = PlaceholderRx.Matches(CommandText ?? "");
        foreach (Match m in matches)
        {
            string token = m.Groups[1].Value;
            string expectedName = (_isOracle && token.StartsWith(":", StringComparison.Ordinal))
                ? token.Substring(1)
                : token;
            bool found = false;
            foreach (DbParameter p in _params)
            {
                if (string.Equals(p.ParameterName, expectedName, StringComparison.OrdinalIgnoreCase))
                {
                    found = true;
                    break;
                }
            }
            if (!found)
            {
                throw new InvalidOperationException(
                    string.Format(CultureInfo.InvariantCulture,
                        "SQL placeholder '{0}' (expected parameter '{1}') was not bound; bound=[{2}] in SQL: {3}",
                        token, expectedName, string.Join(",", BridgeMain.LastBoundNames), CommandText));
            }
        }
    }
}

internal sealed class UpdateResultReader : DbDataReader
{
    private readonly int _affected;
    private bool _closed;
    public UpdateResultReader(int affected) { _affected = affected; }
    public override int FieldCount => 0;
    public override int RecordsAffected => _affected;
    public override bool HasRows => false;
    public override bool IsClosed => _closed;
    public override int Depth => 0;
    public override object this[int ordinal] => throw new IndexOutOfRangeException();
    public override object this[string name] => throw new IndexOutOfRangeException();
    public override bool Read() => false;
    public override bool NextResult() => false;
    public override void Close() { _closed = true; }
    public override bool GetBoolean(int ordinal) => false;
    public override byte GetByte(int ordinal) => 0;
    public override long GetBytes(int ordinal, long dataOffset, byte[] buffer, int bufferOffset, int length) => 0;
    public override char GetChar(int ordinal) => '\0';
    public override long GetChars(int ordinal, long dataOffset, char[] buffer, int bufferOffset, int length) => 0;
    public override string GetDataTypeName(int ordinal) => "";
    public override DateTime GetDateTime(int ordinal) => DateTime.MinValue;
    public override decimal GetDecimal(int ordinal) => 0m;
    public override double GetDouble(int ordinal) => 0.0;
    public override Type GetFieldType(int ordinal) => typeof(object);
    public override float GetFloat(int ordinal) => 0f;
    public override Guid GetGuid(int ordinal) => Guid.Empty;
    public override short GetInt16(int ordinal) => 0;
    public override int GetInt32(int ordinal) => 0;
    public override long GetInt64(int ordinal) => 0L;
    public override string GetName(int ordinal) => "";
    public override int GetOrdinal(string name) => -1;
    public override string GetString(int ordinal) => "";
    public override object GetValue(int ordinal) => null;
    public override int GetValues(object[] values) => 0;
    public override bool IsDBNull(int ordinal) => true;
    public override IEnumerator GetEnumerator() => Array.Empty<object>().GetEnumerator();
}
`
