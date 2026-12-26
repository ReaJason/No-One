using System;
using System.Collections;
using System.Collections.Generic;
using System.Data;
using System.Data.Common;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Text;

/// <summary>
/// NoOne Database Manager Plugin (db.manager v1.0.0) for .NET Framework 3.5+ / Mono.
/// Zero external NuGet dependencies; targets C# 3.0 / CLR 2.0.
/// </summary>
public sealed class NoOnePlugin
{
    private const int MaxSessions = 16;
    private const long SessionIdleMs = 600000L;
    private const int MaxCursorsPerSession = 4;
    private const long CursorIdleMs = 180000L;
    private const int DefMaxRows = 200;
    private const int MaxMaxRows = 1000;
    private const int DefByteBudget = 524288;
    private const int MaxByteBudget = 524288;
    private const int MinByteBudget = 512;
    private const int DefPreviewBytes = 16384;
    private const int MaxPreviewBytes = 65536;
    private const int MaxTimeoutMs = 30000;
    private const int TailReserveBytes = 384;

    private static readonly object StateLock = new object();
    private static readonly Dictionary<string, DbSession> Sessions = new Dictionary<string, DbSession>(StringComparer.Ordinal);
    private static readonly Dictionary<string, bool> SearchDirs = new Dictionary<string, bool>(StringComparer.OrdinalIgnoreCase);
    private static readonly Dictionary<string, Assembly> LoadedAssemblies = new Dictionary<string, Assembly>(StringComparer.OrdinalIgnoreCase);
    private static bool _resolverRegistered;
    private static long _sessionSeq;
    private static long _cursorSeq;

    private sealed class ColMeta
    {
        public string Name;
        public string Label;
        public string Kind;
        public string NativeType;
        public int Precision;
        public int Scale;
        public bool Nullable;
        public string Schema;
        public string Table;
        public Type FieldType;
    }

    private sealed class BinCell
    {
        public byte[] Data;
        public long Size;
        public bool Truncated;
    }

    private sealed class TruncTextCell
    {
        public string Text;
    }

    private sealed class DbCursor
    {
        public string Id;
        public DbCommand Command;
        public DbDataReader Reader;
        public List<ColMeta> Columns;
        public object[] Lookahead;
        public bool Eof;
        public long LastUsedTicks;
    }

    private sealed class DbSession
    {
        public string Id;
        public DbConnection Connection;
        public DbTransaction Transaction;
        public Dictionary<string, string> Server;
        public Dictionary<string, bool> Capabilities;
        public bool ReadOnly;
        public long LastUsedTicks;
        public DbCommand ActiveCommand;
        public bool Busy;
        public bool Cancelled;
        public readonly object SyncRoot = new object();
        public readonly Dictionary<string, DbCursor> Cursors = new Dictionary<string, DbCursor>(StringComparer.Ordinal);
        public string Engine;
        public string ProviderName;
    }

    private sealed class PageResult
    {
        public List<object[]> Rows;
        public object[] Lookahead;
        public bool Eof;
        public bool HasMore;
        public bool Truncated;
        public bool BudgetExhausted;
    }

    private sealed class OpenResult
    {
        public DbConnection Connection;
        public Dictionary<string, string> Server;
        public Dictionary<string, bool> Capabilities;
        public List<string> Warnings;
        public bool ReadOnly;
        public string ProviderName;
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close")
        {
            CloseAllResources();
            return true;
        }
        if (action != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOut = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOut != null)
        {
            ExecuteSafe(nestedArgs, nestedOut, false);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            ExecuteSafe(legacyArgs, legacyOut, true);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x44424D47; }

    private static void ExecuteSafe(IDictionary args, IDictionary outMap, bool bin)
    {
        try
        {
            Dispatch(args, outMap, bin);
        }
        catch (Exception ex)
        {
            EmitError(outMap, bin, MapExceptionCode(ex, false), FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
    }

    private static void Dispatch(IDictionary args, IDictionary outMap, bool bin)
    {
        string action = ArgStr(args, "a", "").Trim().ToLowerInvariant();
        if (action.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "action (a) is required", null, null);
            return;
        }
        if (action == "hello") HandleHello(outMap, bin);
        else if (action == "drivers") HandleDrivers(args, outMap, bin);
        else if (action == "test") HandleTest(args, outMap, bin);
        else if (action == "open") HandleOpen(args, outMap, bin);
        else if (action == "ping") HandlePing(args, outMap, bin);
        else if (action == "close") HandleCloseSession(args, outMap, bin);
        else if (action == "query") HandleQuery(args, outMap, bin);
        else if (action == "exec") HandleExec(args, outMap, bin);
        else if (action == "tx") HandleTx(args, outMap, bin);
        else if (action == "fetch") HandleFetch(args, outMap, bin);
        else if (action == "close_cursor") HandleCloseCursor(args, outMap, bin);
        else if (action == "cancel") HandleCancel(args, outMap, bin);
        else if (action == "meta_fallback") HandleMetaFallback(args, outMap, bin);
        else EmitError(outMap, bin, "invalid_argument", "unsupported action: " + action, null, null);
    }

    private static void HandleHello(IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        StringBuilder sb = new StringBuilder(512);
        sb.Append("{\"kind\":\"hello\",\"runtime\":");
        AppendRuntimeJson(sb);
        sb.Append(",\"session\":{\"mode\":\"stateful\",\"transaction\":\"none\",\"read_only\":false}");
        sb.Append(",\"capabilities\":");
        AppendCapabilitiesJson(sb, DefaultCapabilities());
        sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
        EmitSuccess(outMap, bin, "", sb.ToString());
    }

    private static void HandleDrivers(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        IDictionary connSpec = ArgMap(args, "c");
        List<string> rawLibs = ArgStringList(args, "libs");
        if (rawLibs.Count == 0 && connSpec != null) rawLibs = ArgStringList(connSpec, "libs");
        string engine = connSpec != null ? ArgStr(connSpec, "engine", "").Trim().ToLowerInvariant() : "";
        string explicitDriver = connSpec != null ? ArgStr(connSpec, "driver", "").Trim() : "";
        if (explicitDriver.Length == 0 && connSpec != null) explicitDriver = ArgStr(connSpec, "backend", "").Trim();

        List<string> dllFiles = CollectDllFiles(rawLibs);
        RegisterSearchDirs(dllFiles, rawLibs);

        StringBuilder sb = new StringBuilder(1024);
        sb.Append("{\"kind\":\"drivers\",\"runtime\":");
        AppendRuntimeJson(sb);

        sb.Append(",\"providers\":[");
        int pIdx = 0;
        try
        {
            DataTable dt = DbProviderFactories.GetFactoryClasses();
            if (dt != null)
            {
                for (int i = 0; i < dt.Rows.Count; i++)
                {
                    DataRow row = dt.Rows[i];
                    if (pIdx++ > 0) sb.Append(',');
                    sb.Append("{\"invariant\":");
                    AppendJsonStr(sb, SafeRowStr(row, "InvariantName"));
                    sb.Append(",\"name\":");
                    AppendJsonStr(sb, SafeRowStr(row, "Name"));
                    sb.Append(",\"description\":");
                    AppendJsonStr(sb, SafeRowStr(row, "Description"));
                    sb.Append(",\"assembly_qualified_name\":");
                    AppendJsonStr(sb, SafeRowStr(row, "AssemblyQualifiedName"));
                    sb.Append('}');
                }
            }
        }
        catch { }
        sb.Append("],\"jars\":[");

        int jIdx = 0;
        for (int i = 0; i < rawLibs.Count; i++)
        {
            string p = rawLibs[i];
            if (!File.Exists(p) && !Directory.Exists(p))
            {
                if (jIdx++ > 0) sb.Append(',');
                sb.Append("{\"path\":");
                AppendJsonStr(sb, p);
                sb.Append(",\"size\":0,\"manifest_version\":\"\",\"services\":[],\"class_majors\":{},\"compatible\":false,\"errors\":[");
                AppendJsonStr(sb, "path does not exist: " + p);
                sb.Append("]}");
            }
        }

        List<string> discoveredFactories = new List<string>();
        for (int i = 0; i < dllFiles.Count; i++)
        {
            string dllPath = dllFiles[i];
            if (jIdx++ > 0) sb.Append(',');
            long fileSize = 0L;
            try { fileSize = new FileInfo(dllPath).Length; } catch { }
            string asmVer = "";
            List<string> services = new List<string>();
            List<string> errors = new List<string>();
            bool compat = true;
            try
            {
                Assembly asm = LoadAssemblyCached(dllPath);
                if (asm != null)
                {
                    AssemblyName an = asm.GetName();
                    if (an != null && an.Version != null) asmVer = an.Version.ToString();
                    List<Type> factoryTypes = FindFactoryTypesInAssembly(asm);
                    for (int k = 0; k < factoryTypes.Count; k++)
                    {
                        string fn = factoryTypes[k].FullName;
                        if (!services.Contains(fn)) services.Add(fn);
                        if (!discoveredFactories.Contains(fn)) discoveredFactories.Add(fn);
                    }
                }
            }
            catch (Exception ex)
            {
                compat = false;
                errors.Add(FormatException(ex));
            }
            sb.Append("{\"path\":");
            AppendJsonStr(sb, dllPath);
            sb.Append(",\"size\":").Append(fileSize.ToString(CultureInfo.InvariantCulture));
            sb.Append(",\"manifest_version\":");
            AppendJsonStr(sb, asmVer);
            sb.Append(",\"services\":");
            AppendStringListJson(sb, services);
            sb.Append(",\"class_majors\":{},\"compatible\":").Append(compat ? "true" : "false");
            sb.Append(",\"errors\":");
            AppendStringListJson(sb, errors);
            sb.Append('}');
        }

        List<string> candidates = new List<string>();
        if (explicitDriver.Length > 0) AddUnique(candidates, explicitDriver);
        for (int i = 0; i < discoveredFactories.Count; i++) AddUnique(candidates, discoveredFactories[i]);
        string[] engCands = EngineProviderCandidates(engine);
        for (int i = 0; i < engCands.Length; i++) AddUnique(candidates, engCands[i]);
        if (engine.Length == 0)
        {
            string[] allKnown = AllKnownProviders();
            for (int i = 0; i < allKnown.Length; i++) AddUnique(candidates, allKnown[i]);
        }

        sb.Append("],\"candidates\":[");
        for (int i = 0; i < candidates.Count; i++)
        {
            if (i > 0) sb.Append(',');
            string cand = candidates[i];
            string src;
            Exception loadErr;
            DbProviderFactory fac = TryResolveSingleProvider(cand, dllFiles, out src, out loadErr);
            bool loaded = fac != null;
            sb.Append("{\"driver\":");
            AppendJsonStr(sb, cand);
            sb.Append(",\"loaded\":").Append(loaded ? "true" : "false");
            sb.Append(",\"source\":");
            AppendJsonStr(sb, loaded ? src : "none");
            sb.Append(",\"compatible\":").Append(loadErr == null ? "true" : "false");
            sb.Append('}');
        }
        sb.Append("],\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
        EmitSuccess(outMap, bin, "", sb.ToString());
    }

    private static void HandleTest(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        IDictionary c = ArgMap(args, "c");
        if (c == null)
        {
            EmitError(outMap, bin, "invalid_argument", "connection spec (c) is required", null, null);
            return;
        }
        bool reqRo = ArgBool(args, "ro", ArgBool(c, "read_only", false));
        OpenResult opened = OpenConnection(c, reqRo, outMap, bin);
        if (opened == null) return;
        try
        {
            StringBuilder sb = new StringBuilder(512);
            sb.Append("{\"kind\":\"ok\",\"server\":");
            AppendStringMapJson(sb, opened.Server);
            sb.Append(",\"session\":{\"mode\":\"stateful\",\"transaction\":\"none\",\"read_only\":")
                .Append(opened.ReadOnly ? "true" : "false").Append('}');
            sb.Append(",\"capabilities\":");
            AppendCapabilitiesJson(sb, opened.Capabilities);
            if (opened.Warnings != null && opened.Warnings.Count > 0)
            {
                sb.Append(",\"warnings\":");
                AppendStringListJson(sb, opened.Warnings);
            }
            sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
            EmitSuccess(outMap, bin, "", sb.ToString());
        }
        finally
        {
            QuietCloseConn(opened.Connection);
        }
    }

    private static void HandleOpen(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        IDictionary c = ArgMap(args, "c");
        if (c == null)
        {
            EmitError(outMap, bin, "invalid_argument", "connection spec (c) is required", null, null);
            return;
        }
        bool reqRo = ArgBool(args, "ro", ArgBool(c, "read_only", false));
        OpenResult opened = OpenConnection(c, reqRo, outMap, bin);
        if (opened == null) return;

        string engine = ArgStr(c, "engine", "").Trim().ToLowerInvariant();
        string sid;
        DbSession sess = new DbSession();
        lock (StateLock)
        {
            EvictIdleSessionsLocked();
            if (Sessions.Count >= MaxSessions)
            {
                DbSession evicted = EvictOneSessionLocked();
                if (evicted != null)
                {
                    CloseSessionResources(evicted);
                }
                else
                {
                    QuietCloseConn(opened.Connection);
                    EmitError(outMap, bin, "exec_failed", "maximum active database sessions reached (" + MaxSessions.ToString(CultureInfo.InvariantCulture) + ")", null, null);
                    return;
                }
            }
            _sessionSeq++;
            sid = "s" + _sessionSeq.ToString(CultureInfo.InvariantCulture) + "_" + DateTime.UtcNow.Ticks.ToString("x", CultureInfo.InvariantCulture);
            sess.Id = sid;
            sess.Connection = opened.Connection;
            sess.Server = opened.Server;
            sess.Capabilities = opened.Capabilities;
            sess.ReadOnly = opened.ReadOnly;
            sess.LastUsedTicks = NowMs();
            sess.Engine = engine;
            sess.ProviderName = opened.ProviderName;
            Sessions[sid] = sess;
        }

        StringBuilder sb = new StringBuilder(512);
        sb.Append("{\"kind\":\"ok\",\"server\":");
        AppendStringMapJson(sb, opened.Server);
        sb.Append(",\"session\":{\"mode\":\"stateful\",\"transaction\":\"none\",\"read_only\":")
            .Append(opened.ReadOnly ? "true" : "false").Append('}');
        sb.Append(",\"capabilities\":");
        AppendCapabilitiesJson(sb, opened.Capabilities);
        if (opened.Warnings != null && opened.Warnings.Count > 0)
        {
            sb.Append(",\"warnings\":");
            AppendStringListJson(sb, opened.Warnings);
        }
        sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
        EmitSuccess(outMap, bin, sid, sb.ToString());
    }

    private static void HandlePing(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        DbSession sess = LookupSession(sid);
        if (sess == null)
        {
            EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        if (!AcquireSessionBusy(sess))
        {
            EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        try
        {
            bool alive = sess.Connection != null && sess.Connection.State == ConnectionState.Open;
            if (alive)
            {
                try
                {
                    using (DbCommand cmd = sess.Connection.CreateCommand())
                    {
                        if (sess.Transaction != null) cmd.Transaction = sess.Transaction;
                        cmd.CommandText = "SELECT 1";
                        cmd.CommandTimeout = 5;
                        cmd.ExecuteScalar();
                    }
                }
                catch
                {
                    alive = sess.Connection.State == ConnectionState.Open;
                }
            }
            if (!alive)
            {
                RemoveAndCloseSession(sid);
                EmitError(outMap, bin, "connection_lost", "database connection is closed or unreachable", null, null);
                return;
            }
            TouchSession(sess);
            StringBuilder sb = new StringBuilder(256);
            sb.Append("{\"kind\":\"ok\",\"server\":");
            AppendStringMapJson(sb, sess.Server);
            sb.Append(",\"session\":");
            AppendSessionJson(sb, sess);
            sb.Append(",\"capabilities\":");
            AppendCapabilitiesJson(sb, sess.Capabilities);
            sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
            EmitSuccess(outMap, bin, sid, sb.ToString());
        }
        finally
        {
            ReleaseSessionBusy(sess);
        }
    }

    private static void HandleCloseSession(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        if (sid.Length > 0) RemoveAndCloseSession(sid);
        EmitSuccess(outMap, bin, "", "{\"kind\":\"ok\",\"elapsed_ms\":" + sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture) + "}");
    }

    private static void HandleTx(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        string op = ArgStr(args, "op", "").Trim().ToLowerInvariant();
        if (sid.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "sid is required for tx action", null, null);
            return;
        }
        DbSession sess = LookupSession(sid);
        if (sess == null)
        {
            EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        if (!AcquireSessionBusy(sess))
        {
            EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        try
        {
            if (op == "begin")
            {
                if (sess.Transaction != null)
                {
                    EmitError(outMap, bin, "transaction_state_error", "transaction is already active", null, null);
                    return;
                }
                sess.Transaction = sess.Connection.BeginTransaction();
            }
            else if (op == "commit")
            {
                if (sess.Transaction == null)
                {
                    EmitError(outMap, bin, "transaction_state_error", "no active transaction to commit", null, null);
                    return;
                }
                CloseAllSessionCursors(sess);
                DbTransaction tx = sess.Transaction;
                sess.Transaction = null;
                try { tx.Commit(); }
                finally { try { tx.Dispose(); } catch { } }
            }
            else if (op == "rollback")
            {
                if (sess.Transaction == null)
                {
                    EmitError(outMap, bin, "transaction_state_error", "no active transaction to rollback", null, null);
                    return;
                }
                CloseAllSessionCursors(sess);
                DbTransaction tx = sess.Transaction;
                sess.Transaction = null;
                try { tx.Rollback(); }
                finally { try { tx.Dispose(); } catch { } }
            }
            else
            {
                EmitError(outMap, bin, "invalid_argument", "unsupported tx op: " + op, null, null);
                return;
            }
            TouchSession(sess);
            StringBuilder sb = new StringBuilder(256);
            sb.Append("{\"kind\":\"ok\",\"session\":");
            AppendSessionJson(sb, sess);
            sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
            EmitSuccess(outMap, bin, sid, sb.ToString());
        }
        finally
        {
            ReleaseSessionBusy(sess);
        }
    }

    private static void HandleCancel(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        if (sid.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "sid is required for cancel action", null, null);
            return;
        }
        DbSession sess = LookupSession(sid);
        if (sess == null)
        {
            EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        DbCommand active;
        lock (sess.SyncRoot)
        {
            active = sess.ActiveCommand;
            if (active != null) sess.Cancelled = true;
        }
        bool cancelled = false;
        if (active != null)
        {
            try
            {
                active.Cancel();
                cancelled = true;
            }
            catch (NotSupportedException nse)
            {
                EmitError(outMap, bin, "capability_unsupported", FormatException(nse), null, null);
                return;
            }
            catch (Exception ex)
            {
                EmitError(outMap, bin, MapExceptionCode(ex, false), FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
                return;
            }
        }
        StringBuilder sb = new StringBuilder(128);
        sb.Append("{\"kind\":\"ok\",\"cancelled\":").Append(cancelled ? "true" : "false").Append(",\"session\":");
        AppendSessionJson(sb, sess);
        sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
        EmitSuccess(outMap, bin, sid, sb.ToString());
    }

    private static void HandleQuery(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sql = ArgStr(args, "q", "");
        if (sql.Trim().Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "query SQL (q) is required", null, null);
            return;
        }
        IList paramsList = ArgList(args, "p");
        int maxRows = Clamp(ArgInt(args, "mx", DefMaxRows), 0, MaxMaxRows);
        int byteBudget = Clamp(ArgInt(args, "bb", DefByteBudget), MinByteBudget, MaxByteBudget);
        int previewBytes = Clamp(ArgInt(args, "pb", DefPreviewBytes), 64, MaxPreviewBytes);
        int timeoutMs = Clamp(ArgInt(args, "to", 0), 0, MaxTimeoutMs);

        string sid = ArgStr(args, "sid", "").Trim();
        DbSession sess = null;
        DbConnection conn = null;
        bool ephemeral = false;
        Dictionary<string, string> server = null;
        Dictionary<string, bool> caps = null;
        string providerName = "";

        if (sid.Length > 0)
        {
            sess = LookupSession(sid);
            if (sess == null)
            {
                EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!AcquireSessionBusy(sess))
            {
                EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = sess.Connection;
            server = sess.Server;
            caps = sess.Capabilities;
            providerName = sess.ProviderName;
        }
        else
        {
            IDictionary c = ArgMap(args, "c");
            if (c == null)
            {
                EmitError(outMap, bin, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            bool reqRo = ArgBool(args, "ro", ArgBool(c, "read_only", false));
            OpenResult opened = OpenConnection(c, reqRo, outMap, bin);
            if (opened == null) return;
            conn = opened.Connection;
            server = opened.Server;
            caps = opened.Capabilities;
            providerName = opened.ProviderName;
            ephemeral = true;
            if (timeoutMs <= 0) timeoutMs = Clamp(ArgInt(c, "query_timeout_ms", 0), 0, MaxTimeoutMs);
        }

        DbCommand cmd = null;
        DbDataReader reader = null;
        bool keepCursor = false;
        try
        {
            cmd = conn.CreateCommand();
            cmd.CommandText = sql;
            if (sess != null && sess.Transaction != null) cmd.Transaction = sess.Transaction;
            if (timeoutMs > 0)
            {
                try { cmd.CommandTimeout = (timeoutMs + 999) / 1000; } catch { }
            }
            if (paramsList != null && paramsList.Count > 0) BindParameters(cmd, sql, providerName, paramsList);
            if (sess != null) SetSessionActiveCommand(sess, cmd);

            reader = ExecuteReaderSafe(cmd);
            if (reader.FieldCount > 0)
            {
                List<ColMeta> cols = ReadColumnMeta(reader);
                PageResult page = ReadReaderPage(reader, cols, null, false, maxRows, byteBudget, previewBytes);
                string cursorId = "";
                if (page.HasMore && sess != null)
                {
                    cursorId = RegisterCursor(sess, cmd, reader, cols, page.Lookahead, page.Eof);
                    keepCursor = true;
                }
                string json = BuildRowsJson("rows", server, sess, caps, cols, page.Rows, page.HasMore, cursorId,
                    page.Truncated, page.BudgetExhausted, null, sw.ElapsedMilliseconds);
                if (sess != null) TouchSession(sess);
                EmitSuccess(outMap, bin, sid, json);
            }
            else
            {
                long aff = reader.RecordsAffected < 0 ? 0L : reader.RecordsAffected;
                StringBuilder sb = new StringBuilder(256);
                sb.Append("{\"kind\":\"update\",\"affected_rows\":").Append(aff.ToString(CultureInfo.InvariantCulture));
                if (sess != null)
                {
                    sb.Append(",\"session\":");
                    AppendSessionJson(sb, sess);
                    TouchSession(sess);
                }
                sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
                EmitSuccess(outMap, bin, sid, sb.ToString());
            }
        }
        catch (Exception ex)
        {
            bool wasCancelled = sess != null && IsSessionCancelled(sess);
            string code = wasCancelled ? "cancelled" : MapExceptionCode(ex, false);
            EmitError(outMap, bin, code, FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
        finally
        {
            if (sess != null)
            {
                ClearSessionActiveCommand(sess);
                ReleaseSessionBusy(sess);
            }
            if (!keepCursor)
            {
                QuietCloseReader(reader);
                QuietDisposeCmd(cmd);
            }
            if (ephemeral) QuietCloseConn(conn);
        }
    }

    private static void HandleExec(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        List<string> batchStmts = ArgStringList(args, "st");
        string singleSql = ArgStr(args, "q", "");
        if (batchStmts.Count == 0 && singleSql.Trim().Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "q or st is required for exec action", null, null);
            return;
        }
        IList paramsList = ArgList(args, "p");
        bool atomic = ArgBool(args, "atomic", false);
        bool hasMinAff = args.Contains("min_aff") && args["min_aff"] != null;
        bool hasMaxAff = args.Contains("max_aff") && args["max_aff"] != null;
        long minAff = hasMinAff ? ArgLong(args, "min_aff", 0L) : 0L;
        long maxAff = hasMaxAff ? ArgLong(args, "max_aff", long.MaxValue) : long.MaxValue;
        int maxRows = Clamp(ArgInt(args, "mx", DefMaxRows), 0, MaxMaxRows);
        int byteBudget = Clamp(ArgInt(args, "bb", DefByteBudget), MinByteBudget, MaxByteBudget);
        int previewBytes = Clamp(ArgInt(args, "pb", DefPreviewBytes), 64, MaxPreviewBytes);
        int timeoutMs = Clamp(ArgInt(args, "to", 0), 0, MaxTimeoutMs);

        string sid = ArgStr(args, "sid", "").Trim();
        DbSession sess = null;
        DbConnection conn = null;
        bool ephemeral = false;
        Dictionary<string, string> server = null;
        Dictionary<string, bool> caps = null;
        string providerName = "";

        if (sid.Length > 0)
        {
            sess = LookupSession(sid);
            if (sess == null)
            {
                EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!AcquireSessionBusy(sess))
            {
                EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = sess.Connection;
            server = sess.Server;
            caps = sess.Capabilities;
            providerName = sess.ProviderName;
        }
        else
        {
            IDictionary c = ArgMap(args, "c");
            if (c == null)
            {
                EmitError(outMap, bin, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            bool reqRo = ArgBool(args, "ro", ArgBool(c, "read_only", false));
            OpenResult opened = OpenConnection(c, reqRo, outMap, bin);
            if (opened == null) return;
            conn = opened.Connection;
            server = opened.Server;
            caps = opened.Capabilities;
            providerName = opened.ProviderName;
            ephemeral = true;
            if (timeoutMs <= 0) timeoutMs = Clamp(ArgInt(c, "query_timeout_ms", 0), 0, MaxTimeoutMs);
        }

        try
        {
            if (batchStmts.Count > 0)
            {
                IList stBounds = ArgList(args, "st_bounds");
                ExecuteBatch(conn, sess, sid, batchStmts, stBounds, atomic, maxRows, byteBudget, previewBytes, timeoutMs, sw, outMap, bin);
            }
            else
            {
                ExecuteSingleExec(conn, sess, sid, server, caps, providerName, singleSql, paramsList,
                    hasMinAff, minAff, hasMaxAff, maxAff, maxRows, byteBudget, previewBytes, timeoutMs, sw, outMap, bin);
            }
        }
        finally
        {
            if (sess != null)
            {
                ClearSessionActiveCommand(sess);
                ReleaseSessionBusy(sess);
            }
            if (ephemeral) QuietCloseConn(conn);
        }
    }

    private static void ExecuteSingleExec(
        DbConnection conn, DbSession sess, string sid,
        Dictionary<string, string> server, Dictionary<string, bool> caps, string providerName,
        string sql, IList paramsList, bool hasMinAff, long minAff, bool hasMaxAff, long maxAff,
        int maxRows, int byteBudget, int previewBytes, int timeoutMs, Stopwatch sw,
        IDictionary outMap, bool bin)
    {
        bool needGuard = hasMinAff || hasMaxAff;
        DbTransaction activeTx = sess != null ? sess.Transaction : null;
        DbTransaction tempTx = null;
        string savepointName = null;
        DbCommand cmd = null;
        DbDataReader reader = null;

        try
        {
            if (needGuard)
            {
                if (activeTx == null)
                {
                    tempTx = conn.BeginTransaction();
                    activeTx = tempTx;
                }
                else
                {
                    if (!TryTxSavepoint(activeTx, "noone_sp"))
                    {
                        EmitError(outMap, bin, "capability_unsupported",
                            "cannot enforce affected-row guard inside active transaction: provider does not support savepoints", null, null);
                        return;
                    }
                    savepointName = "noone_sp";
                }
            }

            cmd = conn.CreateCommand();
            cmd.CommandText = sql;
            if (activeTx != null) cmd.Transaction = activeTx;
            if (timeoutMs > 0)
            {
                try { cmd.CommandTimeout = (timeoutMs + 999) / 1000; } catch { }
            }
            if (paramsList != null && paramsList.Count > 0) BindParameters(cmd, sql, providerName, paramsList);
            if (sess != null) SetSessionActiveCommand(sess, cmd);

            reader = ExecuteReaderSafe(cmd);
            if (reader.FieldCount > 0)
            {
                List<ColMeta> cols = ReadColumnMeta(reader);
                PageResult page = ReadReaderPage(reader, cols, null, false, maxRows, byteBudget, previewBytes);
                QuietCloseReader(reader);
                reader = null;
                long affCheck = page.Rows.Count;
                if (needGuard && ((hasMinAff && affCheck < minAff) || (hasMaxAff && affCheck > maxAff)))
                {
                    bool rbOk = RollbackGuard(tempTx, activeTx, savepointName, sess, sid);
                    tempTx = null;
                    savepointName = null;
                    string bmsg = FormatAffBoundsErr(affCheck, hasMinAff, minAff, hasMaxAff, maxAff);
                    if (!rbOk) bmsg += "; rollback failed and session was closed";
                    EmitError(outMap, bin, "constraint_violation", bmsg, null, null);
                    return;
                }
                CommitGuard(tempTx, activeTx, savepointName);
                tempTx = null;
                savepointName = null;
                string json = BuildRowsJson("rows", server, sess, caps, cols, page.Rows, page.HasMore, "",
                    page.Truncated, page.BudgetExhausted, null, sw.ElapsedMilliseconds);
                if (sess != null) TouchSession(sess);
                EmitSuccess(outMap, bin, sid, json);
            }
            else
            {
                long aff = reader.RecordsAffected < 0 ? 0L : reader.RecordsAffected;
                QuietCloseReader(reader);
                reader = null;
                if (needGuard && ((hasMinAff && aff < minAff) || (hasMaxAff && aff > maxAff)))
                {
                    bool rbOk = RollbackGuard(tempTx, activeTx, savepointName, sess, sid);
                    tempTx = null;
                    savepointName = null;
                    string bmsg = FormatAffBoundsErr(aff, hasMinAff, minAff, hasMaxAff, maxAff);
                    if (!rbOk) bmsg += "; rollback failed and session was closed";
                    EmitError(outMap, bin, "constraint_violation", bmsg, null, null);
                    return;
                }
                CommitGuard(tempTx, activeTx, savepointName);
                tempTx = null;
                savepointName = null;

                StringBuilder sb = new StringBuilder(256);
                sb.Append("{\"kind\":\"update\",\"affected_rows\":").Append(aff.ToString(CultureInfo.InvariantCulture));
                if (sess != null)
                {
                    sb.Append(",\"session\":");
                    AppendSessionJson(sb, sess);
                    TouchSession(sess);
                }
                sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
                EmitSuccess(outMap, bin, sid, sb.ToString());
            }
        }
        catch (Exception ex)
        {
            if (tempTx != null || savepointName != null) RollbackGuard(tempTx, activeTx, savepointName, sess, sid);
            bool wasCancelled = sess != null && IsSessionCancelled(sess);
            string code = wasCancelled ? "cancelled" : MapExceptionCode(ex, false);
            EmitError(outMap, bin, code, FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
        finally
        {
            QuietCloseReader(reader);
            QuietDisposeCmd(cmd);
            if (tempTx != null) { try { tempTx.Dispose(); } catch { } }
        }
    }

    private static void ExecuteBatch(
        DbConnection conn, DbSession sess, string sid, List<string> stmts, IList stBounds, bool atomic,
        int maxRows, int byteBudget, int previewBytes, int timeoutMs, Stopwatch sw,
        IDictionary outMap, bool bin)
    {
        bool hasAnyBounds = false;
        if (stBounds != null)
        {
            for (int bi = 0; bi < stBounds.Count; bi++)
            {
                IDictionary bm = stBounds[bi] as IDictionary;
                if (bm != null && ((bm.Contains("min_aff") && bm["min_aff"] != null) || (bm.Contains("max_aff") && bm["max_aff"] != null)))
                {
                    hasAnyBounds = true;
                    break;
                }
            }
        }
        bool needAtomic = atomic || hasAnyBounds;
        DbTransaction activeTx = sess != null ? sess.Transaction : null;
        DbTransaction tempTx = null;
        string batchSp = null;
        StringBuilder resultsJson = new StringBuilder(512);
        resultsJson.Append('[');
        long totalAffected = 0L;
        int usedBytes = 128;
        int emittedResults = 0;
        bool batchTruncated = false;
        bool batchBudgetExhausted = false;

        try
        {
            if (needAtomic)
            {
                if (activeTx == null)
                {
                    tempTx = conn.BeginTransaction();
                    activeTx = tempTx;
                }
                else
                {
                    if (!TryTxSavepoint(activeTx, "noone_batch_sp"))
                    {
                        EmitError(outMap, bin, "capability_unsupported",
                            "cannot execute atomic batch inside active transaction: provider does not support savepoints", null, null);
                        return;
                    }
                    batchSp = "noone_batch_sp";
                }
            }
            for (int i = 0; i < stmts.Count; i++)
            {
                string sql = stmts[i];
                IDictionary bm = (stBounds != null && i < stBounds.Count) ? (stBounds[i] as IDictionary) : null;
                bool stHasMin = bm != null && bm.Contains("min_aff") && bm["min_aff"] != null;
                bool stHasMax = bm != null && bm.Contains("max_aff") && bm["max_aff"] != null;
                long stMin = stHasMin ? ArgLong(bm, "min_aff", 0L) : 0L;
                long stMax = stHasMax ? ArgLong(bm, "max_aff", long.MaxValue) : long.MaxValue;
                Stopwatch stSw = Stopwatch.StartNew();
                DbCommand cmd = null;
                DbDataReader reader = null;
                try
                {
                    cmd = conn.CreateCommand();
                    cmd.CommandText = sql;
                    if (activeTx != null) cmd.Transaction = activeTx;
                    if (timeoutMs > 0)
                    {
                        try { cmd.CommandTimeout = (timeoutMs + 999) / 1000; } catch { }
                    }
                    if (sess != null) SetSessionActiveCommand(sess, cmd);
                    reader = ExecuteReaderSafe(cmd);
                    StringBuilder item = new StringBuilder(128);
                    if (reader.FieldCount > 0)
                    {
                        if (batchBudgetExhausted)
                        {
                            long affCheck = 0L;
                            if (stHasMin || stHasMax)
                            {
                                while (reader.Read())
                                {
                                    affCheck++;
                                    if (!stHasMax && affCheck >= stMin) break;
                                    if (stHasMax && affCheck > stMax) break;
                                }
                            }
                            QuietCloseReader(reader);
                            reader = null;
                            if ((stHasMin && affCheck < stMin) || (stHasMax && affCheck > stMax))
                            {
                                RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
                                tempTx = null;
                                batchSp = null;
                                EmitErrorWithIndex(outMap, bin, "constraint_violation",
                                    "statement #" + i.ToString(CultureInfo.InvariantCulture) + " " + FormatAffBoundsErr(affCheck, stHasMin, stMin, stHasMax, stMax),
                                    null, null, i);
                                return;
                            }
                            continue;
                        }
                        List<ColMeta> cols = ReadColumnMeta(reader);
                        int remBudget = byteBudget - usedBytes - TailReserveBytes;
                        if (remBudget < MinByteBudget)
                        {
                            batchTruncated = true;
                            batchBudgetExhausted = true;
                            long affCheck = 0L;
                            if (stHasMin || stHasMax)
                            {
                                while (reader.Read())
                                {
                                    affCheck++;
                                    if (!stHasMax && affCheck >= stMin) break;
                                    if (stHasMax && affCheck > stMax) break;
                                }
                            }
                            QuietCloseReader(reader);
                            reader = null;
                            if ((stHasMin && affCheck < stMin) || (stHasMax && affCheck > stMax))
                            {
                                RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
                                tempTx = null;
                                batchSp = null;
                                EmitErrorWithIndex(outMap, bin, "constraint_violation",
                                    "statement #" + i.ToString(CultureInfo.InvariantCulture) + " " + FormatAffBoundsErr(affCheck, stHasMin, stMin, stHasMax, stMax),
                                    null, null, i);
                                return;
                            }
                            continue;
                        }
                        PageResult page = ReadReaderPage(reader, cols, null, false, maxRows, remBudget, previewBytes);
                        QuietCloseReader(reader);
                        reader = null;
                        if (page.Truncated) batchTruncated = true;
                        if (page.BudgetExhausted) batchBudgetExhausted = true;
                        long affCheck2 = page.Rows.Count;
                        if ((stHasMin && affCheck2 < stMin) || (stHasMax && affCheck2 > stMax))
                        {
                            RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
                            tempTx = null;
                            batchSp = null;
                            EmitErrorWithIndex(outMap, bin, "constraint_violation",
                                "statement #" + i.ToString(CultureInfo.InvariantCulture) + " " + FormatAffBoundsErr(affCheck2, stHasMin, stMin, stHasMax, stMax),
                                null, null, i);
                            return;
                        }
                        item.Append("{\"index\":").Append(i.ToString(CultureInfo.InvariantCulture))
                            .Append(",\"ok\":true,\"kind\":\"rows\",\"columns\":");
                        AppendColumnsJson(item, cols);
                        item.Append(",\"rows\":");
                        AppendRowsArrayJson(item, page.Rows);
                        item.Append(",\"row_count\":").Append(page.Rows.Count.ToString(CultureInfo.InvariantCulture));
                        item.Append(",\"has_more\":").Append(page.HasMore ? "true" : "false");
                        item.Append(",\"truncated\":").Append(page.Truncated ? "true" : "false");
                        item.Append(",\"budget_exhausted\":").Append(page.BudgetExhausted ? "true" : "false");
                        item.Append(",\"elapsed_ms\":").Append(stSw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
                    }
                    else
                    {
                        long aff = reader.RecordsAffected < 0 ? 0L : reader.RecordsAffected;
                        QuietCloseReader(reader);
                        reader = null;
                        if ((stHasMin && aff < stMin) || (stHasMax && aff > stMax))
                        {
                            RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
                            tempTx = null;
                            batchSp = null;
                            EmitErrorWithIndex(outMap, bin, "constraint_violation",
                                "statement #" + i.ToString(CultureInfo.InvariantCulture) + " " + FormatAffBoundsErr(aff, stHasMin, stMin, stHasMax, stMax),
                                null, null, i);
                            return;
                        }
                        totalAffected += aff;
                        if (batchBudgetExhausted)
                        {
                            continue;
                        }
                        item.Append("{\"index\":").Append(i.ToString(CultureInfo.InvariantCulture))
                            .Append(",\"ok\":true,\"kind\":\"update\",\"affected_rows\":")
                            .Append(aff.ToString(CultureInfo.InvariantCulture))
                            .Append(",\"elapsed_ms\":").Append(stSw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
                    }
                    string itemStr = item.ToString();
                    int itemBytes = Encoding.UTF8.GetByteCount(itemStr) + (emittedResults > 0 ? 1 : 0);
                    if (usedBytes + itemBytes + TailReserveBytes > byteBudget)
                    {
                        batchTruncated = true;
                        batchBudgetExhausted = true;
                    }
                    else
                    {
                        if (emittedResults > 0) resultsJson.Append(',');
                        resultsJson.Append(itemStr);
                        usedBytes += itemBytes;
                        emittedResults++;
                    }
                }
                catch (Exception stErr)
                {
                    if (needAtomic)
                    {
                        QuietCloseReader(reader);
                        reader = null;
                        RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
                        tempTx = null;
                        batchSp = null;
                        bool wasCancelled = sess != null && IsSessionCancelled(sess);
                        string code = wasCancelled ? "cancelled" : MapExceptionCode(stErr, false);
                        EmitErrorWithIndex(outMap, bin, code, "statement #" + i.ToString(CultureInfo.InvariantCulture) + ": " + FormatException(stErr),
                            ExtractSqlState(stErr), ExtractVendorCode(stErr), i);
                        return;
                    }
                    if (!batchBudgetExhausted)
                    {
                        StringBuilder errItem = new StringBuilder(128);
                        errItem.Append("{\"index\":").Append(i.ToString(CultureInfo.InvariantCulture))
                            .Append(",\"ok\":false,\"kind\":\"error\",\"error_code\":");
                        AppendJsonStr(errItem, MapExceptionCode(stErr, false));
                        errItem.Append(",\"error_message\":");
                        AppendJsonStr(errItem, FormatException(stErr));
                        string ss = ExtractSqlState(stErr);
                        if (!string.IsNullOrEmpty(ss))
                        {
                            errItem.Append(",\"sql_state\":");
                            AppendJsonStr(errItem, ss);
                        }
                        string vc = ExtractVendorCode(stErr);
                        if (!string.IsNullOrEmpty(vc))
                        {
                            errItem.Append(",\"vendor_code\":");
                            AppendJsonStr(errItem, vc);
                        }
                        errItem.Append(",\"elapsed_ms\":").Append(stSw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
                        string errStr = errItem.ToString();
                        int errBytes = Encoding.UTF8.GetByteCount(errStr) + (emittedResults > 0 ? 1 : 0);
                        if (usedBytes + errBytes + TailReserveBytes > byteBudget)
                        {
                            batchTruncated = true;
                            batchBudgetExhausted = true;
                        }
                        else
                        {
                            if (emittedResults > 0) resultsJson.Append(',');
                            resultsJson.Append(errStr);
                            usedBytes += errBytes;
                            emittedResults++;
                        }
                    }
                }
                finally
                {
                    QuietCloseReader(reader);
                    QuietDisposeCmd(cmd);
                }
            }
            CommitGuard(tempTx, activeTx, batchSp);
            tempTx = null;
            batchSp = null;
            resultsJson.Append(']');

            StringBuilder sb = new StringBuilder(resultsJson.Length + 256);
            sb.Append("{\"kind\":\"batch\",\"affected_rows\":").Append(totalAffected.ToString(CultureInfo.InvariantCulture));
            sb.Append(",\"results\":").Append(resultsJson.ToString());
            if (batchTruncated)
            {
                sb.Append(",\"truncated\":true");
            }
            if (batchBudgetExhausted)
            {
                sb.Append(",\"budget_exhausted\":true");
            }
            if (sess != null)
            {
                sb.Append(",\"session\":");
                AppendSessionJson(sb, sess);
                TouchSession(sess);
            }
            sb.Append(",\"elapsed_ms\":").Append(sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture)).Append('}');
            EmitSuccess(outMap, bin, sid, sb.ToString());
        }
        catch (Exception ex)
        {
            if (tempTx != null || batchSp != null)
            {
                RollbackGuard(tempTx, activeTx, batchSp, sess, sid);
            }
            EmitError(outMap, bin, MapExceptionCode(ex, false), FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
    }

    private static void HandleFetch(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        string qid = ArgStr(args, "qid", "").Trim();
        if (sid.Length == 0 || qid.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "sid and qid are required for fetch", null, null);
            return;
        }
        DbSession sess = LookupSession(sid);
        if (sess == null)
        {
            EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        int maxRows = Clamp(ArgInt(args, "mx", DefMaxRows), 1, MaxMaxRows);
        int byteBudget = Clamp(ArgInt(args, "bb", DefByteBudget), MinByteBudget, MaxByteBudget);
        int previewBytes = Clamp(ArgInt(args, "pb", DefPreviewBytes), 64, MaxPreviewBytes);

        if (!AcquireSessionBusy(sess))
        {
            EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
            return;
        }
        try
        {
            DbCursor cur;
            lock (sess.SyncRoot)
            {
                if (!sess.Cursors.TryGetValue(qid, out cur))
                {
                    EmitError(outMap, bin, "cursor_not_found", "cursor not found: " + qid, null, null);
                    return;
                }
                if (NowMs() - cur.LastUsedTicks > CursorIdleMs)
                {
                    sess.Cursors.Remove(qid);
                    CloseCursorResources(cur);
                    EmitError(outMap, bin, "cursor_expired", "cursor expired: " + qid, null, null);
                    return;
                }
            }

            if (cur.Command != null) SetSessionActiveCommand(sess, cur.Command);
            PageResult page = ReadReaderPage(cur.Reader, cur.Columns, cur.Lookahead, cur.Eof, maxRows, byteBudget, previewBytes);
            string outQid = "";
            if (page.HasMore)
            {
                cur.Lookahead = page.Lookahead;
                cur.Eof = page.Eof;
                cur.LastUsedTicks = NowMs();
                outQid = qid;
            }
            else
            {
                RemoveAndCloseCursor(sess, qid);
            }
            TouchSession(sess);
            string json = BuildRowsJson("rows", sess.Server, sess, sess.Capabilities, cur.Columns, page.Rows,
                page.HasMore, outQid, page.Truncated, page.BudgetExhausted, null, sw.ElapsedMilliseconds);
            EmitSuccess(outMap, bin, sid, json);
        }
        catch (Exception ex)
        {
            RemoveAndCloseCursor(sess, qid);
            bool wasCancelled = IsSessionCancelled(sess);
            string code = wasCancelled ? "cancelled" : MapExceptionCode(ex, false);
            EmitError(outMap, bin, code, FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
        finally
        {
            ClearSessionActiveCommand(sess);
            ReleaseSessionBusy(sess);
        }
    }

    private static void HandleCloseCursor(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string sid = ArgStr(args, "sid", "").Trim();
        string qid = ArgStr(args, "qid", "").Trim();
        if (sid.Length == 0 || qid.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "sid and qid are required for close_cursor", null, null);
            return;
        }
        DbSession sess = LookupSession(sid);
        if (sess == null)
        {
            EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
            return;
        }
        RemoveAndCloseCursor(sess, qid);
        TouchSession(sess);
        EmitSuccess(outMap, bin, sid, "{\"kind\":\"ok\",\"elapsed_ms\":" + sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture) + "}");
    }

    private static void HandleMetaFallback(IDictionary args, IDictionary outMap, bool bin)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string op = ArgStr(args, "op", "").Trim().ToLowerInvariant();
        if (op.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "op is required for meta_fallback", null, null);
            return;
        }
        IDictionary cat = ArgMap(args, "cat");
        string catalog = cat != null ? ArgStr(cat, "catalog", "").Trim() : "";
        string schema = cat != null ? ArgStr(cat, "schema", "").Trim() : "";
        string table = cat != null ? ArgStr(cat, "table", "").Trim() : "";
        int maxRows = Clamp(ArgInt(args, "mx", DefMaxRows), 1, MaxMaxRows);
        int byteBudget = Clamp(ArgInt(args, "bb", DefByteBudget), MinByteBudget, MaxByteBudget);
        int previewBytes = Clamp(ArgInt(args, "pb", DefPreviewBytes), 64, MaxPreviewBytes);

        string sid = ArgStr(args, "sid", "").Trim();
        DbSession sess = null;
        DbConnection conn = null;
        bool ephemeral = false;
        Dictionary<string, string> server = null;
        Dictionary<string, bool> caps = null;

        if (sid.Length > 0)
        {
            sess = LookupSession(sid);
            if (sess == null)
            {
                EmitError(outMap, bin, "session_not_found", "session not found: " + sid, null, null);
                return;
            }
            if (!AcquireSessionBusy(sess))
            {
                EmitError(outMap, bin, "transaction_state_error", "another statement is currently executing on this session", null, null);
                return;
            }
            conn = sess.Connection;
            server = sess.Server;
            caps = sess.Capabilities;
        }
        else
        {
            IDictionary c = ArgMap(args, "c");
            if (c == null)
            {
                EmitError(outMap, bin, "invalid_argument", "sid or connection spec (c) is required", null, null);
                return;
            }
            OpenResult opened = OpenConnection(c, true, outMap, bin);
            if (opened == null) return;
            conn = opened.Connection;
            server = opened.Server;
            caps = opened.Capabilities;
            ephemeral = true;
        }

        try
        {
            DataTable dt = FetchSchemaTable(conn, op);
            if (dt == null)
            {
                EmitError(outMap, bin, "capability_unsupported", "GetSchema collection not supported for op: " + op, null, null);
                return;
            }
            List<ColMeta> cols = ReadDataTableCols(dt);
            List<object[]> rows = new List<object[]>();
            bool hasMore = false;
            bool truncated = false;
            bool budgetExhausted = false;

            int effPreview = Math.Min(previewBytes, Math.Max(64, (byteBudget - TailReserveBytes) / 2));
            StringBuilder colBuf = new StringBuilder(256);
            AppendColumnsJson(colBuf, cols);
            int usedBytes = Encoding.UTF8.GetByteCount(colBuf.ToString()) + 160;

            for (int r = 0; r < dt.Rows.Count; r++)
            {
                DataRow dr = dt.Rows[r];
                if (!MatchesSchemaFilter(dt, dr, catalog, schema, table)) continue;
                if (rows.Count >= maxRows)
                {
                    hasMore = true;
                    break;
                }
                object[] row = new object[cols.Count];
                for (int cIdx = 0; cIdx < cols.Count; cIdx++)
                {
                    object val = dr[cIdx];
                    row[cIdx] = NormalizeObjectCell(val, effPreview);
                }
                if (RowHasTruncated(row)) truncated = true;
                int rowBytes = MeasureRowUtf8Bytes(row) + (rows.Count == 0 ? 0 : 1);
                if (usedBytes + rowBytes + TailReserveBytes > byteBudget)
                {
                    truncated = true;
                    budgetExhausted = true;
                    hasMore = true;
                    if (rows.Count == 0) rows.Add(row);
                    break;
                }
                rows.Add(row);
                usedBytes += rowBytes;
            }

            string json = BuildRowsJson("meta", server, sess, caps, cols, rows, hasMore, "",
                truncated, budgetExhausted, null, sw.ElapsedMilliseconds);
            if (sess != null) TouchSession(sess);
            EmitSuccess(outMap, bin, sid, json);
        }
        catch (Exception ex)
        {
            EmitError(outMap, bin, MapExceptionCode(ex, false), FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
        }
        finally
        {
            if (sess != null) ReleaseSessionBusy(sess);
            if (ephemeral) QuietCloseConn(conn);
        }
    }

    private static DataTable FetchSchemaTable(DbConnection conn, string op)
    {
        string[] collections;
        if (op == "databases") collections = new string[] { "Databases", "Catalogs" };
        else if (op == "schemas") collections = new string[] { "Schemas", "Users" };
        else if (op == "tables") collections = new string[] { "Tables" };
        else if (op == "columns") collections = new string[] { "Columns" };
        else if (op == "indexes") collections = new string[] { "IndexColumns", "Indexes" };
        else if (op == "foreign_keys") collections = new string[] { "ForeignKeys" };
        else return null;

        for (int i = 0; i < collections.Length; i++)
        {
            try
            {
                DataTable dt = conn.GetSchema(collections[i]);
                if (dt != null) return dt;
            }
            catch { }
        }
        return null;
    }

    private static bool MatchesSchemaFilter(DataTable dt, DataRow row, string catalog, string schema, string table)
    {
        if (catalog.Length > 0)
        {
            string val = FindFirstColValue(dt, row, new string[] { "TABLE_CATALOG", "CATALOG_NAME", "DATABASE_NAME" });
            if (val != null && !string.Equals(val, catalog, StringComparison.OrdinalIgnoreCase)) return false;
        }
        if (schema.Length > 0)
        {
            string val = FindFirstColValue(dt, row, new string[] { "TABLE_SCHEMA", "SCHEMA_NAME", "OWNER" });
            if (val != null && !string.Equals(val, schema, StringComparison.OrdinalIgnoreCase)) return false;
        }
        if (table.Length > 0)
        {
            string val = FindFirstColValue(dt, row, new string[] { "TABLE_NAME", "NAME" });
            if (val != null && !string.Equals(val, table, StringComparison.OrdinalIgnoreCase)) return false;
        }
        return true;
    }

    private static string FindFirstColValue(DataTable dt, DataRow row, string[] names)
    {
        for (int i = 0; i < names.Length; i++)
        {
            if (dt.Columns.Contains(names[i]))
            {
                object v = row[names[i]];
                if (v != null && v != DBNull.Value) return Convert.ToString(v, CultureInfo.InvariantCulture);
            }
        }
        return null;
    }

    private static OpenResult OpenConnection(IDictionary c, bool reqRo, IDictionary outMap, bool bin)
    {
        string connStr = ArgStr(c, "connstr", "").Trim();
        if (connStr.Length == 0) connStr = ArgStr(c, "dsn", "").Trim();
        if (connStr.Length == 0) connStr = ArgStr(c, "url", "").Trim();
        if (connStr.Length == 0)
        {
            EmitError(outMap, bin, "invalid_argument", "connection string (connstr) is required", null, null);
            return null;
        }

        string engine = ArgStr(c, "engine", "").Trim().ToLowerInvariant();
        string explicitDriver = ArgStr(c, "driver", "").Trim();
        if (explicitDriver.Length == 0) explicitDriver = ArgStr(c, "backend", "").Trim();
        List<string> rawLibs = ArgStringList(c, "libs");
        List<string> dllFiles = CollectDllFiles(rawLibs);
        RegisterSearchDirs(dllFiles, rawLibs);

        List<string> candidates = new List<string>();
        if (explicitDriver.Length > 0) AddUnique(candidates, explicitDriver);
        string[] engCands = EngineProviderCandidates(engine);
        for (int i = 0; i < engCands.Length; i++) AddUnique(candidates, engCands[i]);
        if (connStr.IndexOf("Driver=", StringComparison.OrdinalIgnoreCase) >= 0 ||
            connStr.IndexOf("DSN=", StringComparison.OrdinalIgnoreCase) >= 0)
        {
            AddUnique(candidates, "System.Data.Odbc");
        }

        DbProviderFactory factory = null;
        string matchedProvider = "";
        Exception loadErr = null;

        if (explicitDriver.Length > 0)
        {
            string src;
            factory = TryResolveSingleProvider(explicitDriver, dllFiles, out src, out loadErr);
            if (factory != null) matchedProvider = explicitDriver;
        }

        if (factory == null && dllFiles.Count > 0)
        {
            for (int i = 0; i < dllFiles.Count && factory == null; i++)
            {
                try
                {
                    Assembly asm = LoadAssemblyCached(dllFiles[i]);
                    List<Type> facTypes = FindFactoryTypesInAssembly(asm);
                    for (int k = 0; k < facTypes.Count; k++)
                    {
                        DbProviderFactory inst = InstantiateFactory(facTypes[k]);
                        if (inst != null)
                        {
                            factory = inst;
                            matchedProvider = facTypes[k].FullName;
                            break;
                        }
                    }
                }
                catch (Exception ex)
                {
                    if (loadErr == null) loadErr = ex;
                }
            }
        }

        if (factory == null)
        {
            for (int i = 0; i < candidates.Count && factory == null; i++)
            {
                string src;
                Exception err;
                factory = TryResolveSingleProvider(candidates[i], dllFiles, out src, out err);
                if (factory != null) matchedProvider = candidates[i];
                else if (err != null && loadErr == null) loadErr = err;
            }
        }

        if (factory == null)
        {
            if (loadErr != null)
            {
                EmitError(outMap, bin, "driver_load_failed", "failed to load ADO.NET provider: " + FormatException(loadErr), null, null);
            }
            else
            {
                EmitError(outMap, bin, "provider_missing",
                    "no ADO.NET DbProviderFactory found for engine=" + engine + " driver=" + explicitDriver, null, null);
            }
            return null;
        }

        DbConnection conn = null;
        try
        {
            conn = factory.CreateConnection();
            if (conn == null)
            {
                EmitError(outMap, bin, "driver_load_failed", "provider factory returned null DbConnection: " + matchedProvider, null, null);
                return null;
            }
            connStr = AdaptSqliteConnStrForProvider(connStr, matchedProvider);
            conn.ConnectionString = connStr;
            conn.Open();
        }
        catch (Exception ex)
        {
            QuietCloseConn(conn);
            EmitError(outMap, bin, MapExceptionCode(ex, true), FormatException(ex), ExtractSqlState(ex), ExtractVendorCode(ex));
            return null;
        }

        List<string> warnings = new List<string>();
        List<string> afterSqls = ArgStringList(c, "after");
        for (int i = 0; i < afterSqls.Count; i++)
        {
            string initSql = afterSqls[i].Trim();
            if (initSql.Length == 0) continue;
            try
            {
                using (DbCommand cmd = conn.CreateCommand())
                {
                    cmd.CommandText = initSql;
                    cmd.CommandTimeout = 10;
                    cmd.ExecuteNonQuery();
                }
            }
            catch (Exception ex)
            {
                warnings.Add("init SQL ignored (" + initSql + "): " + FormatException(ex));
            }
        }

        string family = ArgStr(c, "family", "").Trim().ToLowerInvariant();
        bool effectiveReadOnly = false;
        if (reqRo)
        {
            effectiveReadOnly = EnforceReadOnlySession(conn, engine, family, connStr, warnings);
        }

        string serverVer = "";
        try { serverVer = conn.ServerVersion ?? ""; } catch { }
        string driverVer = "";
        try
        {
            AssemblyName an = factory.GetType().Assembly.GetName();
            if (an != null && an.Version != null) driverVer = an.Version.ToString();
        }
        catch { }

        Dictionary<string, string> server = new Dictionary<string, string>(StringComparer.Ordinal);
        server["product"] = engine.Length > 0 ? engine : factory.GetType().Namespace;
        server["version"] = serverVer;
        server["driver"] = matchedProvider.Length > 0 ? matchedProvider : factory.GetType().FullName;
        server["driver_version"] = driverVer;
        server["backend"] = "adonet";

        Dictionary<string, bool> caps = DefaultCapabilities();
        caps["read_only_session"] = reqRo ? effectiveReadOnly : EngineSupportsReadOnlySession(engine, family);

        OpenResult res = new OpenResult();
        res.Connection = conn;
        res.Server = server;
        res.Capabilities = caps;
        res.Warnings = warnings;
        res.ReadOnly = effectiveReadOnly;
        res.ProviderName = server["driver"];
        return res;
    }

    private static bool ConnStrHasSqliteReadOnly(string connStr)
    {
        if (string.IsNullOrEmpty(connStr)) return false;
        string[] parts = connStr.Split(';');
        for (int i = 0; i < parts.Length; i++)
        {
            string p = parts[i].Trim();
            int eq = p.IndexOf('=');
            if (eq <= 0) continue;
            string k = p.Substring(0, eq).Trim().ToLowerInvariant();
            string v = p.Substring(eq + 1).Trim().Trim('"', '\'').ToLowerInvariant();
            if (k == "mode" && v == "readonly") return true;
            if ((k == "read only" || k == "readonly") && (v == "true" || v == "1" || v == "yes")) return true;
        }
        return false;
    }

    private static bool TryExecReadOnlySql(DbConnection conn, string sql, List<string> warnings)
    {
        try
        {
            using (DbCommand cmd = conn.CreateCommand())
            {
                cmd.CommandText = sql;
                cmd.CommandTimeout = 10;
                cmd.ExecuteNonQuery();
            }
            return true;
        }
        catch (Exception ex)
        {
            if (warnings != null) warnings.Add("read-only enforcement failed (" + sql + "): " + FormatException(ex));
            return false;
        }
    }

    private static string AdaptSqliteConnStrForProvider(string connStr, string providerName)
    {
        if (string.IsNullOrEmpty(connStr) || string.IsNullOrEmpty(providerName)) return connStr;
        if (providerName.IndexOf("System.Data.SQLite", StringComparison.OrdinalIgnoreCase) < 0) return connStr;
        string[] parts = connStr.Split(';');
        List<string> rewritten = new List<string>(parts.Length);
        for (int i = 0; i < parts.Length; i++)
        {
            string p = parts[i].Trim();
            if (p.Length == 0) continue;
            int eq = p.IndexOf('=');
            if (eq > 0)
            {
                string k = p.Substring(0, eq).Trim().ToLowerInvariant();
                string v = p.Substring(eq + 1).Trim().Trim('"', '\'').ToLowerInvariant();
                if (k == "mode" && v == "readonly")
                {
                    rewritten.Add("Read Only=True");
                    continue;
                }
            }
            rewritten.Add(p);
        }
        return string.Join(";", rewritten.ToArray());
    }

    private static bool EngineSupportsReadOnlySession(string engine, string family)
    {
        string eng = (engine ?? "").Trim().ToLowerInvariant();
        string fam = (family ?? "").Trim().ToLowerInvariant();
        return eng == "sqlite" || fam == "sqlite"
            || eng == "postgresql" || eng == "opengauss" || eng == "gaussdb" || eng == "kingbase" || fam == "postgresql"
            || eng == "mysql" || eng == "mariadb" || eng == "gaussdb_mysql" || fam == "mysql"
            || eng == "oracle" || fam == "oracle";
    }

    private static bool EnforceReadOnlySession(DbConnection conn, string engine, string family, string connStr, List<string> warnings)
    {
        string eng = (engine ?? "").Trim().ToLowerInvariant();
        string fam = (family ?? "").Trim().ToLowerInvariant();
        if (eng == "sqlite" || fam == "sqlite")
        {
            if (ConnStrHasSqliteReadOnly(connStr)) return true;
            return TryExecReadOnlySql(conn, "PRAGMA query_only = ON", warnings);
        }
        if (eng == "postgresql" || eng == "opengauss" || eng == "gaussdb" || eng == "kingbase" || fam == "postgresql")
        {
            return TryExecReadOnlySql(conn, "SET default_transaction_read_only = on", warnings);
        }
        if (eng == "mysql" || eng == "mariadb" || eng == "gaussdb_mysql" || fam == "mysql")
        {
            return TryExecReadOnlySql(conn, "SET SESSION TRANSACTION READ ONLY", warnings);
        }
        if (eng == "oracle" || fam == "oracle")
        {
            return TryExecReadOnlySql(conn, "SET TRANSACTION READ ONLY", warnings);
        }
        if (warnings != null) warnings.Add("read-only session mode unsupported on engine " + eng);
        return false;
    }

    private static DbProviderFactory TryResolveSingleProvider(string name, List<string> dllFiles, out string source, out Exception loadErr)
    {
        source = "none";
        loadErr = null;
        if (string.IsNullOrEmpty(name)) return null;

        try
        {
            DbProviderFactory f = DbProviderFactories.GetFactory(name);
            if (f != null)
            {
                source = "factory_registry";
                return f;
            }
        }
        catch { }

        for (int i = 0; i < dllFiles.Count; i++)
        {
            try
            {
                Assembly asm = LoadAssemblyCached(dllFiles[i]);
                DbProviderFactory f = FindFactoryInAssemblyByName(asm, name);
                if (f != null)
                {
                    source = "libs";
                    return f;
                }
            }
            catch (Exception ex)
            {
                if (loadErr == null) loadErr = ex;
            }
        }

        string[] typeCandidates = ExpandProviderTypeCandidates(name);
        for (int i = 0; i < typeCandidates.Length; i++)
        {
            try
            {
                Type t = Type.GetType(typeCandidates[i], false);
                if (t == null) t = SearchLoadedAssembliesForType(typeCandidates[i]);
                if (t != null && typeof(DbProviderFactory).IsAssignableFrom(t))
                {
                    DbProviderFactory f = InstantiateFactory(t);
                    if (f != null)
                    {
                        source = "runtime";
                        return f;
                    }
                }
            }
            catch (Exception ex)
            {
                if (loadErr == null) loadErr = ex;
            }
        }

        return null;
    }

    private static string[] ExpandProviderTypeCandidates(string name)
    {
        List<string> list = new List<string>();
        list.Add(name);
        if (name == "System.Data.SqlClient") list.Add("System.Data.SqlClient.SqlClientFactory, System.Data");
        else if (name == "Microsoft.Data.SqlClient") list.Add("Microsoft.Data.SqlClient.SqlClientFactory, Microsoft.Data.SqlClient");
        else if (name == "System.Data.Odbc") list.Add("System.Data.Odbc.OdbcFactory, System.Data");
        else if (name == "System.Data.OleDb") list.Add("System.Data.OleDb.OleDbFactory, System.Data");
        else if (name == "Npgsql") list.Add("Npgsql.NpgsqlFactory, Npgsql");
        else if (name == "MySqlConnector") list.Add("MySqlConnector.MySqlConnectorFactory, MySqlConnector");
        else if (name == "MySql.Data.MySqlClient") list.Add("MySql.Data.MySqlClient.MySqlClientFactory, MySql.Data");
        else if (name == "Oracle.ManagedDataAccess.Client") list.Add("Oracle.ManagedDataAccess.Client.OracleClientFactory, Oracle.ManagedDataAccess");
        else if (name == "Microsoft.Data.Sqlite") list.Add("Microsoft.Data.Sqlite.SqliteFactory, Microsoft.Data.Sqlite");
        else if (name == "System.Data.SQLite") list.Add("System.Data.SQLite.SQLiteFactory, System.Data.SQLite");
        return list.ToArray();
    }

    private static string[] EngineProviderCandidates(string engine)
    {
        if (engine == "sqlserver") return new string[] { "System.Data.SqlClient", "Microsoft.Data.SqlClient", "System.Data.Odbc" };
        if (engine == "mysql" || engine == "mariadb" || engine == "gaussdb_mysql") return new string[] { "MySqlConnector", "MySql.Data.MySqlClient", "System.Data.Odbc" };
        if (engine == "postgresql" || engine == "opengauss" || engine == "gaussdb" || engine == "kingbase") return new string[] { "Npgsql", "System.Data.Odbc" };
        if (engine == "oracle") return new string[] { "Oracle.ManagedDataAccess.Client", "Oracle.DataAccess.Client", "System.Data.OracleClient", "System.Data.Odbc" };
        if (engine == "sqlite") return new string[] { "Microsoft.Data.Sqlite", "System.Data.SQLite", "System.Data.Odbc" };
        if (engine == "dm") return new string[] { "Dm", "System.Data.Odbc" };
        return new string[] { "System.Data.Odbc" };
    }

    private static string[] AllKnownProviders()
    {
        return new string[]
        {
            "System.Data.SqlClient",
            "Microsoft.Data.SqlClient",
            "MySqlConnector",
            "MySql.Data.MySqlClient",
            "Npgsql",
            "Oracle.ManagedDataAccess.Client",
            "Microsoft.Data.Sqlite",
            "System.Data.SQLite",
            "System.Data.Odbc",
            "System.Data.OleDb"
        };
    }

    private static Type SearchLoadedAssembliesForType(string typeName)
    {
        string simpleType = typeName;
        int comma = simpleType.IndexOf(',');
        if (comma > 0) simpleType = simpleType.Substring(0, comma).Trim();
        Assembly[] asms = AppDomain.CurrentDomain.GetAssemblies();
        for (int i = 0; i < asms.Length; i++)
        {
            try
            {
                Type t = asms[i].GetType(simpleType, false);
                if (t != null) return t;
            }
            catch { }
        }
        return null;
    }

    private static DbProviderFactory FindFactoryInAssemblyByName(Assembly asm, string name)
    {
        if (asm == null) return null;
        List<Type> types = FindFactoryTypesInAssembly(asm);
        for (int i = 0; i < types.Count; i++)
        {
            Type t = types[i];
            if (string.Equals(t.FullName, name, StringComparison.OrdinalIgnoreCase) ||
                string.Equals(t.Name, name, StringComparison.OrdinalIgnoreCase) ||
                string.Equals(t.Namespace, name, StringComparison.OrdinalIgnoreCase) ||
                (t.FullName != null && t.FullName.StartsWith(name + ".", StringComparison.OrdinalIgnoreCase)))
            {
                DbProviderFactory inst = InstantiateFactory(t);
                if (inst != null) return inst;
            }
        }
        return null;
    }

    private static List<Type> FindFactoryTypesInAssembly(Assembly asm)
    {
        List<Type> result = new List<Type>();
        if (asm == null) return result;
        Type[] types;
        try
        {
            types = asm.GetTypes();
        }
        catch (ReflectionTypeLoadException rtle)
        {
            types = rtle.Types;
        }
        if (types == null) return result;
        for (int i = 0; i < types.Length; i++)
        {
            Type t = types[i];
            if (t != null && !t.IsAbstract && typeof(DbProviderFactory).IsAssignableFrom(t))
            {
                result.Add(t);
            }
        }
        return result;
    }

    private static DbProviderFactory InstantiateFactory(Type t)
    {
        if (t == null) return null;
        FieldInfo fi = t.GetField("Instance", BindingFlags.Public | BindingFlags.Static);
        if (fi != null)
        {
            DbProviderFactory f = fi.GetValue(null) as DbProviderFactory;
            if (f != null) return f;
        }
        PropertyInfo pi = t.GetProperty("Instance", BindingFlags.Public | BindingFlags.Static);
        if (pi != null)
        {
            DbProviderFactory f = pi.GetValue(null, null) as DbProviderFactory;
            if (f != null) return f;
        }
        try
        {
            return Activator.CreateInstance(t, true) as DbProviderFactory;
        }
        catch
        {
            return null;
        }
    }

    private static List<string> CollectDllFiles(List<string> rawLibs)
    {
        List<string> result = new List<string>();
        Dictionary<string, bool> seen = new Dictionary<string, bool>(StringComparer.OrdinalIgnoreCase);
        for (int i = 0; i < rawLibs.Count; i++)
        {
            string raw = rawLibs[i].Trim();
            if (raw.Length == 0) continue;
            try
            {
                if (Directory.Exists(raw))
                {
                    string[] files = Directory.GetFiles(raw, "*.dll");
                    for (int j = 0; j < files.Length; j++)
                    {
                        string full = Path.GetFullPath(files[j]);
                        if (!seen.ContainsKey(full))
                        {
                            seen[full] = true;
                            result.Add(full);
                        }
                    }
                }
                else if (File.Exists(raw) && raw.EndsWith(".dll", StringComparison.OrdinalIgnoreCase))
                {
                    string full = Path.GetFullPath(raw);
                    if (!seen.ContainsKey(full))
                    {
                        seen[full] = true;
                        result.Add(full);
                    }
                }
            }
            catch { }
        }
        result.Sort(StringComparer.OrdinalIgnoreCase);
        return result;
    }

    private static void RegisterSearchDirs(List<string> dllFiles, List<string> rawLibs)
    {
        lock (StateLock)
        {
            for (int i = 0; i < dllFiles.Count; i++)
            {
                string dir = Path.GetDirectoryName(dllFiles[i]);
                if (!string.IsNullOrEmpty(dir)) SearchDirs[dir] = true;
            }
            for (int i = 0; i < rawLibs.Count; i++)
            {
                string raw = rawLibs[i].Trim();
                if (raw.Length == 0) continue;
                try
                {
                    if (Directory.Exists(raw)) SearchDirs[Path.GetFullPath(raw)] = true;
                    else if (File.Exists(raw))
                    {
                        string dir = Path.GetDirectoryName(Path.GetFullPath(raw));
                        if (!string.IsNullOrEmpty(dir)) SearchDirs[dir] = true;
                    }
                }
                catch { }
            }
            if (!_resolverRegistered && SearchDirs.Count > 0)
            {
                AppDomain.CurrentDomain.AssemblyResolve += OnAssemblyResolve;
                _resolverRegistered = true;
            }
        }
    }

    private static Assembly OnAssemblyResolve(object sender, ResolveEventArgs args)
    {
        try
        {
            AssemblyName requested = new AssemblyName(args.Name);
            string fileName = requested.Name + ".dll";
            List<string> dirs;
            lock (StateLock)
            {
                dirs = new List<string>(SearchDirs.Keys);
            }
            for (int i = 0; i < dirs.Count; i++)
            {
                string candidate = Path.Combine(dirs[i], fileName);
                if (File.Exists(candidate)) return LoadAssemblyCached(candidate);
            }
        }
        catch { }
        return null;
    }

    private static Assembly LoadAssemblyCached(string fullPath)
    {
        lock (StateLock)
        {
            Assembly cached;
            if (LoadedAssemblies.TryGetValue(fullPath, out cached)) return cached;
        }
        Assembly asm = Assembly.LoadFrom(fullPath);
        lock (StateLock)
        {
            LoadedAssemblies[fullPath] = asm;
        }
        return asm;
    }

    private static DbDataReader ExecuteReaderSafe(DbCommand cmd)
    {
        try
        {
            return cmd.ExecuteReader(CommandBehavior.SequentialAccess);
        }
        catch (NotSupportedException)
        {
            return cmd.ExecuteReader();
        }
    }

    private static bool ContainsPlaceholder(string sql, string token)
    {
        if (string.IsNullOrEmpty(sql)) return false;
        int start = 0;
        while (start < sql.Length)
        {
            int idx = sql.IndexOf(token, start, StringComparison.OrdinalIgnoreCase);
            if (idx < 0) return false;
            int after = idx + token.Length;
            if (after >= sql.Length || !IsPlaceholderTailChar(sql[after])) return true;
            start = idx + 1;
        }
        return false;
    }

    private static bool IsPlaceholderTailChar(char c)
    {
        return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_';
    }

    private static void BindParameters(DbCommand cmd, string sql, string providerName, IList paramsList)
    {
        int count = paramsList.Count;
        string maxToken = count.ToString(CultureInfo.InvariantCulture);
        bool hasColon1 = ContainsPlaceholder(sql, ":p1");
        bool hasColon0 = ContainsPlaceholder(sql, ":p0");
        bool hasAt1 = ContainsPlaceholder(sql, "@p1");
        bool hasAt0 = ContainsPlaceholder(sql, "@p0");
        bool hasMaxOneBased = count == 1
            ? (hasAt1 || hasColon1)
            : (ContainsPlaceholder(sql, "@p" + maxToken) || ContainsPlaceholder(sql, ":p" + maxToken));
        bool isOracle = providerName != null && providerName.IndexOf("Oracle", StringComparison.OrdinalIgnoreCase) >= 0;
        bool useColon = hasColon1 || hasColon0 || (!hasAt1 && !hasAt0 && isOracle);
        int baseIndex = ((hasAt0 || hasColon0) && !hasMaxOneBased) ? 0 : 1;
        for (int i = 0; i < count; i++)
        {
            DbParameter p = cmd.CreateParameter();
            IDictionary pm = paramsList[i] as IDictionary;
            string explicitName = pm != null ? ArgStr(pm, "name", "").Trim() : "";
            string idxStr = (baseIndex + i).ToString(CultureInfo.InvariantCulture);
            if (explicitName.Length > 0) p.ParameterName = explicitName;
            else if (useColon) p.ParameterName = isOracle ? ("p" + idxStr) : (":p" + idxStr);
            else p.ParameterName = "@p" + idxStr;

            if (pm == null)
            {
                p.Value = paramsList[i] == null ? (object)DBNull.Value : ValToStr(paramsList[i]);
                cmd.Parameters.Add(p);
                continue;
            }

            string kind = ArgStr(pm, "k", "text").Trim().ToLowerInvariant();
            object val = pm.Contains("v") ? pm["v"] : null;
            if (kind == "null" || val == null)
            {
                p.Value = DBNull.Value;
            }
            else if (kind == "int")
            {
                string s = ValToStr(val).Trim();
                long lv;
                decimal dv;
                if (long.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out lv))
                {
                    p.DbType = DbType.Int64;
                    p.Value = lv;
                }
                else if (decimal.TryParse(s, NumberStyles.Number, CultureInfo.InvariantCulture, out dv))
                {
                    p.DbType = DbType.Decimal;
                    p.Value = dv;
                }
                else
                {
                    p.Value = s;
                }
            }
            else if (kind == "float")
            {
                p.DbType = DbType.Double;
                p.Value = double.Parse(ValToStr(val).Trim(), CultureInfo.InvariantCulture);
            }
            else if (kind == "decimal")
            {
                p.DbType = DbType.Decimal;
                p.Value = decimal.Parse(ValToStr(val).Trim(), CultureInfo.InvariantCulture);
            }
            else if (kind == "bool")
            {
                p.DbType = DbType.Boolean;
                p.Value = ToBool(val, false);
            }
            else if (kind == "binary")
            {
                p.DbType = DbType.Binary;
                byte[] bytes = val as byte[];
                if (bytes == null)
                {
                    IDictionary binMap = val as IDictionary;
                    if (binMap != null) bytes = Convert.FromBase64String(ArgStr(binMap, "$bin", ""));
                    else bytes = Convert.FromBase64String(ValToStr(val));
                }
                p.Value = bytes;
            }
            else if (kind == "date")
            {
                string s = ValToStr(val).Trim();
                DateTime dt;
                if (DateTime.TryParse(s, CultureInfo.InvariantCulture, DateTimeStyles.None, out dt))
                {
                    p.DbType = DbType.Date;
                    p.Value = dt.Date;
                }
                else p.Value = s;
            }
            else if (kind == "time")
            {
                string s = ValToStr(val).Trim();
                TimeSpan ts;
                if (TimeSpan.TryParse(s, out ts))
                {
                    p.DbType = DbType.Time;
                    p.Value = ts;
                }
                else p.Value = s;
            }
            else if (kind == "timestamp")
            {
                string s = ValToStr(val).Trim();
                DateTime dt;
                if (DateTime.TryParse(s, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out dt))
                {
                    p.DbType = DbType.DateTime;
                    p.Value = dt;
                }
                else p.Value = s;
            }
            else
            {
                p.DbType = DbType.String;
                p.Value = ValToStr(val);
            }
            cmd.Parameters.Add(p);
        }
    }

    private static List<ColMeta> ReadColumnMeta(DbDataReader reader)
    {
        int count = reader.FieldCount;
        DataTable schema = null;
        try { schema = reader.GetSchemaTable(); } catch { }
        List<ColMeta> cols = new List<ColMeta>(count);
        for (int i = 0; i < count; i++)
        {
            ColMeta cm = new ColMeta();
            string label = "";
            try { label = reader.GetName(i) ?? ""; } catch { }
            cm.Label = label;
            cm.Name = label;
            cm.NativeType = "";
            try { cm.NativeType = reader.GetDataTypeName(i) ?? ""; } catch { }
            try { cm.FieldType = reader.GetFieldType(i); } catch { cm.FieldType = typeof(string); }
            cm.Nullable = true;
            cm.Schema = "";
            cm.Table = "";

            if (schema != null && i < schema.Rows.Count)
            {
                DataRow sr = schema.Rows[i];
                string baseCol = SafeRowStr(sr, "BaseColumnName");
                if (baseCol.Length > 0) cm.Name = baseCol;
                cm.Schema = SafeRowStr(sr, "BaseSchemaName");
                cm.Table = SafeRowStr(sr, "BaseTableName");
                cm.Precision = SafeRowInt(sr, "NumericPrecision", 0);
                cm.Scale = SafeRowInt(sr, "NumericScale", 0);
                cm.Nullable = SafeRowBool(sr, "AllowDBNull", true);
            }
            cm.Kind = MapColumnKind(cm.FieldType, cm.NativeType);
            cols.Add(cm);
        }
        return cols;
    }

    private static List<ColMeta> ReadDataTableCols(DataTable dt)
    {
        List<ColMeta> cols = new List<ColMeta>(dt.Columns.Count);
        for (int i = 0; i < dt.Columns.Count; i++)
        {
            DataColumn dc = dt.Columns[i];
            ColMeta cm = new ColMeta();
            cm.Name = dc.ColumnName;
            cm.Label = dc.ColumnName;
            cm.FieldType = dc.DataType;
            cm.NativeType = dc.DataType != null ? dc.DataType.Name : "String";
            cm.Kind = MapColumnKind(dc.DataType, cm.NativeType);
            cm.Nullable = dc.AllowDBNull;
            cm.Schema = "";
            cm.Table = "";
            cols.Add(cm);
        }
        return cols;
    }

    private static string MapColumnKind(Type t, string nativeType)
    {
        string nt = (nativeType ?? "").ToLowerInvariant();
        if (nt.IndexOf("json") >= 0) return "json";
        if (nt.IndexOf("uuid") >= 0 || nt.IndexOf("uniqueidentifier") >= 0) return "uuid";
        if (nt.IndexOf("geom") >= 0 || nt.IndexOf("geography") >= 0) return "geometry";
        if (t == typeof(byte[])) return "binary";
        if (t == typeof(bool)) return "bool";
        if (t == typeof(sbyte) || t == typeof(byte) || t == typeof(short) || t == typeof(ushort) ||
            t == typeof(int) || t == typeof(uint) || t == typeof(long) || t == typeof(ulong)) return "int";
        if (t == typeof(float) || t == typeof(double)) return "float";
        if (t == typeof(decimal)) return "decimal";
        if (t == typeof(Guid)) return "uuid";
        if (t == typeof(DateTimeOffset)) return "timestamp_tz";
        if (t == typeof(TimeSpan)) return "time";
        if (t == typeof(DateTime))
        {
            if (nt == "date") return "date";
            return "timestamp";
        }
        if (t == typeof(string) || t == typeof(char)) return "text";
        if (nt.IndexOf("blob") >= 0 || nt.IndexOf("binary") >= 0 || nt.IndexOf("bytea") >= 0 || nt.IndexOf("image") >= 0) return "binary";
        if (nt.IndexOf("int") >= 0) return "int";
        if (nt.IndexOf("char") >= 0 || nt.IndexOf("text") >= 0 || nt.IndexOf("clob") >= 0) return "text";
        return "unknown";
    }

    private static PageResult ReadReaderPage(
        DbDataReader reader, List<ColMeta> cols, object[] initialLookahead, bool initialEof,
        int maxRows, int byteBudget, int previewBytes)
    {
        PageResult res = new PageResult();
        res.Rows = new List<object[]>();
        res.Lookahead = initialLookahead;
        res.Eof = initialEof;

        if (maxRows <= 0)
        {
            res.Eof = true;
            res.HasMore = false;
            return res;
        }

        int effPreview = Math.Min(previewBytes, Math.Max(64, (byteBudget - TailReserveBytes) / 2));
        StringBuilder colBuf = new StringBuilder(256);
        AppendColumnsJson(colBuf, cols);
        int usedBytes = Encoding.UTF8.GetByteCount(colBuf.ToString()) + 160;

        while (res.Rows.Count < maxRows)
        {
            object[] row;
            if (res.Lookahead != null)
            {
                row = res.Lookahead;
                res.Lookahead = null;
            }
            else if (res.Eof)
            {
                break;
            }
            else if (reader.Read())
            {
                row = ReadCurrentRow(reader, cols, effPreview);
            }
            else
            {
                res.Eof = true;
                break;
            }

            if (RowHasTruncated(row)) res.Truncated = true;
            int rowBytes = MeasureRowUtf8Bytes(row) + (res.Rows.Count == 0 ? 0 : 1);
            if (usedBytes + rowBytes + TailReserveBytes > byteBudget)
            {
                if (res.Rows.Count == 0)
                {
                    throw new ResultTooLargeException("single row exceeds response byte budget (" + byteBudget.ToString(CultureInfo.InvariantCulture) + " bytes)");
                }
                res.Lookahead = row;
                res.Truncated = true;
                res.BudgetExhausted = true;
                break;
            }
            res.Rows.Add(row);
            usedBytes += rowBytes;
        }

        if (!res.Eof && res.Lookahead == null && !res.BudgetExhausted)
        {
            if (reader.Read())
            {
                res.Lookahead = ReadCurrentRow(reader, cols, effPreview);
            }
            else
            {
                res.Eof = true;
            }
        }

        res.HasMore = (res.Lookahead != null) || !res.Eof;
        return res;
    }

    private static object[] ReadCurrentRow(DbDataReader reader, List<ColMeta> cols, int previewBytes)
    {
        object[] row = new object[cols.Count];
        for (int i = 0; i < cols.Count; i++)
        {
            row[i] = ReadCell(reader, i, cols[i], previewBytes);
        }
        return row;
    }

    private static object ReadCell(DbDataReader reader, int ordinal, ColMeta col, int previewBytes)
    {
        if (reader.IsDBNull(ordinal)) return null;
        if (col.Kind == "binary" || col.FieldType == typeof(byte[]))
        {
            return ReadBinaryCell(reader, ordinal, previewBytes);
        }
        if (col.Kind == "text" && col.FieldType == typeof(string))
        {
            try
            {
                char[] buf = new char[previewBytes + 1];
                long got = reader.GetChars(ordinal, 0L, buf, 0, buf.Length);
                if (got > previewBytes)
                {
                    TruncTextCell tc = new TruncTextCell();
                    tc.Text = ClipUtf8String(new string(buf, 0, previewBytes), previewBytes);
                    return tc;
                }
                return ClipTextCell(new string(buf, 0, (int)got), previewBytes);
            }
            catch
            {
                return NormalizeObjectCell(reader.GetValue(ordinal), previewBytes);
            }
        }
        return NormalizeObjectCell(reader.GetValue(ordinal), previewBytes);
    }

    private static object ReadBinaryCell(DbDataReader reader, int ordinal, int previewBytes)
    {
        try
        {
            long totalLen = -1L;
            try { totalLen = reader.GetBytes(ordinal, 0L, null, 0, 0); } catch { }
            byte[] buf = new byte[previewBytes + 1];
            long got = reader.GetBytes(ordinal, 0L, buf, 0, buf.Length);
            bool trunc = got > previewBytes || (totalLen > previewBytes);
            int take = got > previewBytes ? previewBytes : (int)got;
            byte[] sliced = new byte[take];
            Buffer.BlockCopy(buf, 0, sliced, 0, take);
            BinCell bc = new BinCell();
            bc.Data = sliced;
            bc.Size = totalLen >= 0L ? totalLen : take;
            bc.Truncated = trunc;
            return bc;
        }
        catch
        {
            object raw = reader.GetValue(ordinal);
            return NormalizeObjectCell(raw, previewBytes);
        }
    }

    private static object NormalizeObjectCell(object val, int previewBytes)
    {
        if (val == null || val == DBNull.Value) return null;
        byte[] bytes = val as byte[];
        if (bytes != null)
        {
            BinCell bc = new BinCell();
            bc.Size = bytes.Length;
            if (bytes.Length > previewBytes)
            {
                byte[] sliced = new byte[previewBytes];
                Buffer.BlockCopy(bytes, 0, sliced, 0, previewBytes);
                bc.Data = sliced;
                bc.Truncated = true;
            }
            else
            {
                bc.Data = bytes;
                bc.Truncated = false;
            }
            return bc;
        }
        if (val is bool) return ((bool)val) ? "true" : "false";
        if (val is decimal) return ((decimal)val).ToString(CultureInfo.InvariantCulture);
        if (val is DateTime) return ((DateTime)val).ToString("yyyy-MM-dd HH:mm:ss.FFFFFFF", CultureInfo.InvariantCulture).TrimEnd('.');
        if (val is DateTimeOffset) return ((DateTimeOffset)val).ToString("O", CultureInfo.InvariantCulture);
        if (val is TimeSpan) return ((TimeSpan)val).ToString();
        if (val is Guid) return ((Guid)val).ToString();
        if (val is float) return ((float)val).ToString("R", CultureInfo.InvariantCulture);
        if (val is double) return ((double)val).ToString("R", CultureInfo.InvariantCulture);
        return ClipTextCell(Convert.ToString(val, CultureInfo.InvariantCulture), previewBytes);
    }

    private static object ClipTextCell(string s, int previewBytes)
    {
        if (s == null) return null;
        if (Encoding.UTF8.GetByteCount(s) <= previewBytes) return s;
        TruncTextCell tc = new TruncTextCell();
        tc.Text = ClipUtf8String(s, previewBytes);
        return tc;
    }

    private static string ClipUtf8String(string s, int maxBytes)
    {
        StringBuilder sb = new StringBuilder(Math.Min(s.Length, maxBytes));
        int bytes = 0;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (char.IsHighSurrogate(c) && i + 1 < s.Length && char.IsLowSurrogate(s[i + 1]))
            {
                if (bytes + 4 > maxBytes) break;
                sb.Append(c).Append(s[i + 1]);
                bytes += 4;
                i++;
                continue;
            }
            int cb = c <= 0x7F ? 1 : (c <= 0x7FF ? 2 : 3);
            if (bytes + cb > maxBytes) break;
            sb.Append(c);
            bytes += cb;
        }
        return sb.ToString();
    }

    private static bool RowHasTruncated(object[] row)
    {
        for (int i = 0; i < row.Length; i++)
        {
            BinCell bc = row[i] as BinCell;
            if (bc != null && bc.Truncated) return true;
            if (row[i] is TruncTextCell) return true;
        }
        return false;
    }

    private static int MeasureRowUtf8Bytes(object[] row)
    {
        StringBuilder sb = new StringBuilder(128);
        AppendRowJson(sb, row);
        return Encoding.UTF8.GetByteCount(sb.ToString());
    }

    private static string BuildRowsJson(
        string kind, Dictionary<string, string> server, DbSession sess, Dictionary<string, bool> caps,
        List<ColMeta> cols, List<object[]> rows, bool hasMore, string cursorId,
        bool truncated, bool budgetExhausted, List<string> warnings, long elapsedMs)
    {
        StringBuilder sb = new StringBuilder(1024);
        sb.Append("{\"kind\":");
        AppendJsonStr(sb, kind);
        if (server != null)
        {
            sb.Append(",\"server\":");
            AppendStringMapJson(sb, server);
        }
        if (sess != null)
        {
            sb.Append(",\"session\":");
            AppendSessionJson(sb, sess);
        }
        sb.Append(",\"columns\":");
        AppendColumnsJson(sb, cols);
        sb.Append(",\"rows\":");
        AppendRowsArrayJson(sb, rows);
        sb.Append(",\"row_count\":").Append(rows.Count.ToString(CultureInfo.InvariantCulture));
        sb.Append(",\"has_more\":").Append(hasMore ? "true" : "false");
        if (!string.IsNullOrEmpty(cursorId))
        {
            sb.Append(",\"cursor_id\":");
            AppendJsonStr(sb, cursorId);
        }
        sb.Append(",\"truncated\":").Append(truncated ? "true" : "false");
        sb.Append(",\"budget_exhausted\":").Append(budgetExhausted ? "true" : "false");
        if (warnings != null && warnings.Count > 0)
        {
            sb.Append(",\"warnings\":");
            AppendStringListJson(sb, warnings);
        }
        if (caps != null)
        {
            sb.Append(",\"capabilities\":");
            AppendCapabilitiesJson(sb, caps);
        }
        sb.Append(",\"elapsed_ms\":").Append(elapsedMs.ToString(CultureInfo.InvariantCulture)).Append('}');
        return sb.ToString();
    }

    private static void AppendColumnsJson(StringBuilder sb, List<ColMeta> cols)
    {
        sb.Append('[');
        for (int i = 0; i < cols.Count; i++)
        {
            if (i > 0) sb.Append(',');
            ColMeta c = cols[i];
            sb.Append("{\"name\":");
            AppendJsonStr(sb, c.Name);
            sb.Append(",\"label\":");
            AppendJsonStr(sb, c.Label);
            sb.Append(",\"kind\":");
            AppendJsonStr(sb, c.Kind);
            sb.Append(",\"native_type\":");
            AppendJsonStr(sb, c.NativeType);
            sb.Append(",\"precision\":").Append(c.Precision.ToString(CultureInfo.InvariantCulture));
            sb.Append(",\"scale\":").Append(c.Scale.ToString(CultureInfo.InvariantCulture));
            sb.Append(",\"nullable\":").Append(c.Nullable ? "true" : "false");
            if (!string.IsNullOrEmpty(c.Schema))
            {
                sb.Append(",\"schema\":");
                AppendJsonStr(sb, c.Schema);
            }
            if (!string.IsNullOrEmpty(c.Table))
            {
                sb.Append(",\"table\":");
                AppendJsonStr(sb, c.Table);
            }
            sb.Append('}');
        }
        sb.Append(']');
    }

    private static void AppendRowsArrayJson(StringBuilder sb, List<object[]> rows)
    {
        sb.Append('[');
        for (int i = 0; i < rows.Count; i++)
        {
            if (i > 0) sb.Append(',');
            AppendRowJson(sb, rows[i]);
        }
        sb.Append(']');
    }

    private static void AppendRowJson(StringBuilder sb, object[] row)
    {
        sb.Append('[');
        for (int i = 0; i < row.Length; i++)
        {
            if (i > 0) sb.Append(',');
            object cell = row[i];
            if (cell == null)
            {
                sb.Append("null");
            }
            else if (cell is string)
            {
                AppendJsonStr(sb, (string)cell);
            }
            else if (cell is BinCell)
            {
                BinCell bc = (BinCell)cell;
                sb.Append("{\"$bin\":");
                AppendJsonStr(sb, Convert.ToBase64String(bc.Data ?? new byte[0]));
                sb.Append(",\"size\":").Append(bc.Size.ToString(CultureInfo.InvariantCulture));
                sb.Append(",\"truncated\":").Append(bc.Truncated ? "true" : "false").Append('}');
            }
            else if (cell is TruncTextCell)
            {
                AppendJsonStr(sb, ((TruncTextCell)cell).Text);
            }
            else
            {
                AppendJsonStr(sb, Convert.ToString(cell, CultureInfo.InvariantCulture));
            }
        }
        sb.Append(']');
    }

    private static bool TryTxSavepoint(DbTransaction tx, string name)
    {
        try
        {
            MethodInfo m = tx.GetType().GetMethod("Save", new Type[] { typeof(string) });
            if (m != null)
            {
                m.Invoke(tx, new object[] { name });
                return true;
            }
        }
        catch { }
        return false;
    }

    private sealed class ResultTooLargeException : Exception
    {
        public ResultTooLargeException(string message) : base(message) { }
    }

    private static bool RollbackGuard(DbTransaction tempTx, DbTransaction activeTx, string savepointName, DbSession sess, string sid)
    {
        if (savepointName != null && activeTx != null)
        {
            try
            {
                MethodInfo m = activeTx.GetType().GetMethod("Rollback", new Type[] { typeof(string) });
                if (m != null)
                {
                    m.Invoke(activeTx, new object[] { savepointName });
                    return true;
                }
            }
            catch { }
            if (!string.IsNullOrEmpty(sid)) RemoveAndCloseSession(sid);
            return false;
        }
        else if (tempTx != null)
        {
            bool ok = false;
            try
            {
                tempTx.Rollback();
                ok = true;
            }
            catch { }
            try { tempTx.Dispose(); } catch { }
            if (!ok && !string.IsNullOrEmpty(sid)) RemoveAndCloseSession(sid);
            return ok;
        }
        return true;
    }

    private static void CommitGuard(DbTransaction tempTx, DbTransaction activeTx, string savepointName)
    {
        if (savepointName != null && activeTx != null)
        {
            try
            {
                MethodInfo m = activeTx.GetType().GetMethod("Release", new Type[] { typeof(string) });
                if (m != null) m.Invoke(activeTx, new object[] { savepointName });
            }
            catch { }
        }
        else if (tempTx != null)
        {
            tempTx.Commit();
            tempTx.Dispose();
        }
    }

    private static string FormatAffBoundsErr(long aff, bool hasMin, long minAff, bool hasMax, long maxAff)
    {
        return "affected rows " + aff.ToString(CultureInfo.InvariantCulture) + " outside expected bounds ["
            + (hasMin ? minAff.ToString(CultureInfo.InvariantCulture) : "*") + ", "
            + (hasMax ? maxAff.ToString(CultureInfo.InvariantCulture) : "*") + "]";
    }

    private static DbSession LookupSession(string sid)
    {
        if (string.IsNullOrEmpty(sid)) return null;
        DbSession expired = null;
        DbSession found = null;
        lock (StateLock)
        {
            EvictIdleSessionsLocked();
            DbSession s;
            if (Sessions.TryGetValue(sid, out s))
            {
                if (!s.Busy && NowMs() - s.LastUsedTicks > SessionIdleMs)
                {
                    Sessions.Remove(sid);
                    expired = s;
                }
                else
                {
                    found = s;
                }
            }
        }
        if (expired != null) CloseSessionResources(expired);
        return found;
    }

    private static void TouchSession(DbSession sess)
    {
        lock (StateLock) { sess.LastUsedTicks = NowMs(); }
    }

    private static bool AcquireSessionBusy(DbSession sess)
    {
        lock (sess.SyncRoot)
        {
            if (sess.Busy) return false;
            sess.Busy = true;
            sess.Cancelled = false;
            sess.ActiveCommand = null;
            return true;
        }
    }

    private static void SetSessionActiveCommand(DbSession sess, DbCommand cmd)
    {
        lock (sess.SyncRoot) { sess.ActiveCommand = cmd; }
    }

    private static void ClearSessionActiveCommand(DbSession sess)
    {
        lock (sess.SyncRoot) { sess.ActiveCommand = null; }
    }

    private static bool IsSessionCancelled(DbSession sess)
    {
        lock (sess.SyncRoot) { return sess.Cancelled; }
    }

    private static void ReleaseSessionBusy(DbSession sess)
    {
        lock (sess.SyncRoot)
        {
            sess.ActiveCommand = null;
            sess.Busy = false;
            sess.Cancelled = false;
        }
    }

    private static string RegisterCursor(DbSession sess, DbCommand cmd, DbDataReader reader, List<ColMeta> cols, object[] lookahead, bool eof)
    {
        DbCursor evicted = null;
        string qid;
        lock (sess.SyncRoot)
        {
            EvictIdleCursorsLocked(sess.Cursors);
            if (sess.Cursors.Count >= MaxCursorsPerSession)
            {
                string oldestKey = null;
                long oldestTicks = long.MaxValue;
                foreach (KeyValuePair<string, DbCursor> kv in sess.Cursors)
                {
                    if (kv.Value.LastUsedTicks < oldestTicks)
                    {
                        oldestTicks = kv.Value.LastUsedTicks;
                        oldestKey = kv.Key;
                    }
                }
                if (oldestKey != null)
                {
                    evicted = sess.Cursors[oldestKey];
                    sess.Cursors.Remove(oldestKey);
                }
            }
            lock (StateLock)
            {
                _cursorSeq++;
                qid = "c" + _cursorSeq.ToString(CultureInfo.InvariantCulture);
            }
            DbCursor cur = new DbCursor();
            cur.Id = qid;
            cur.Command = cmd;
            cur.Reader = reader;
            cur.Columns = cols;
            cur.Lookahead = lookahead;
            cur.Eof = eof;
            cur.LastUsedTicks = NowMs();
            sess.Cursors[qid] = cur;
        }
        if (evicted != null) CloseCursorResources(evicted);
        return qid;
    }

    private static void EvictIdleCursorsLocked(Dictionary<string, DbCursor> cursors)
    {
        long now = NowMs();
        List<string> expiredKeys = new List<string>();
        foreach (KeyValuePair<string, DbCursor> kv in cursors)
        {
            if (now - kv.Value.LastUsedTicks > CursorIdleMs) expiredKeys.Add(kv.Key);
        }
        for (int i = 0; i < expiredKeys.Count; i++)
        {
            DbCursor c = cursors[expiredKeys[i]];
            cursors.Remove(expiredKeys[i]);
            CloseCursorResources(c);
        }
    }

    private static void RemoveAndCloseCursor(DbSession sess, string qid)
    {
        DbCursor cur;
        lock (sess.SyncRoot)
        {
            if (!sess.Cursors.TryGetValue(qid, out cur)) return;
            sess.Cursors.Remove(qid);
        }
        CloseCursorResources(cur);
    }

    private static void CloseAllSessionCursors(DbSession sess)
    {
        List<DbCursor> list = new List<DbCursor>();
        lock (sess.SyncRoot)
        {
            foreach (DbCursor c in sess.Cursors.Values) list.Add(c);
            sess.Cursors.Clear();
        }
        for (int i = 0; i < list.Count; i++) CloseCursorResources(list[i]);
    }

    private static void CloseCursorResources(DbCursor cur)
    {
        if (cur == null) return;
        QuietCloseReader(cur.Reader);
        QuietDisposeCmd(cur.Command);
    }

    private static void RemoveAndCloseSession(string sid)
    {
        DbSession sess;
        lock (StateLock)
        {
            if (!Sessions.TryGetValue(sid, out sess)) return;
            Sessions.Remove(sid);
        }
        CloseSessionResources(sess);
    }

    private static void EvictIdleSessionsLocked()
    {
        long now = NowMs();
        List<string> expiredKeys = new List<string>();
        foreach (KeyValuePair<string, DbSession> kv in Sessions)
        {
            if (!kv.Value.Busy && now - kv.Value.LastUsedTicks > SessionIdleMs) expiredKeys.Add(kv.Key);
        }
        for (int i = 0; i < expiredKeys.Count; i++)
        {
            DbSession s = Sessions[expiredKeys[i]];
            Sessions.Remove(expiredKeys[i]);
            CloseSessionResources(s);
        }
    }

    private static DbSession EvictOneSessionLocked()
    {
        string oldestKey = null;
        long oldestTime = long.MaxValue;
        foreach (KeyValuePair<string, DbSession> kv in Sessions)
        {
            if (kv.Value.Busy || kv.Value.Transaction != null) continue;
            if (kv.Value.LastUsedTicks < oldestTime)
            {
                oldestTime = kv.Value.LastUsedTicks;
                oldestKey = kv.Key;
            }
        }
        if (oldestKey != null)
        {
            DbSession s = Sessions[oldestKey];
            Sessions.Remove(oldestKey);
            return s;
        }
        return null;
    }

    private static void CloseSessionResources(DbSession sess)
    {
        if (sess == null) return;
        CloseAllSessionCursors(sess);
        DbCommand active;
        lock (sess.SyncRoot)
        {
            active = sess.ActiveCommand;
            sess.ActiveCommand = null;
        }
        if (active != null)
        {
            try { active.Cancel(); } catch { }
            QuietDisposeCmd(active);
        }
        if (sess.Transaction != null)
        {
            try { sess.Transaction.Rollback(); } catch { }
            try { sess.Transaction.Dispose(); } catch { }
            sess.Transaction = null;
        }
        QuietCloseConn(sess.Connection);
    }

    private static void CloseAllResources()
    {
        List<DbSession> toClose = new List<DbSession>();
        lock (StateLock)
        {
            foreach (DbSession s in Sessions.Values) toClose.Add(s);
            Sessions.Clear();
            SearchDirs.Clear();
            LoadedAssemblies.Clear();
            if (_resolverRegistered)
            {
                try { AppDomain.CurrentDomain.AssemblyResolve -= OnAssemblyResolve; } catch { }
                _resolverRegistered = false;
            }
        }
        for (int i = 0; i < toClose.Count; i++) CloseSessionResources(toClose[i]);
    }

    private static Dictionary<string, bool> DefaultCapabilities()
    {
        Dictionary<string, bool> caps = new Dictionary<string, bool>(StringComparer.Ordinal);
        caps["transactions_interactive"] = true;
        caps["transactions_batch"] = true;
        caps["cursors"] = true;
        caps["cancel"] = true;
        caps["ddl_extract"] = true;
        caps["binary_cells"] = true;
        caps["read_only_session"] = false;
        caps["structured_mutate"] = true;
        caps["meta_fallback"] = true;
        return caps;
    }

    private static void AppendRuntimeJson(StringBuilder sb)
    {
        sb.Append("{\"language\":\"dotnet\",\"version\":");
        AppendJsonStr(sb, Environment.Version.ToString());
        sb.Append(",\"is_64bit\":").Append(IntPtr.Size == 8 ? "true" : "false");
        sb.Append(",\"is_core\":false}");
    }

    private static void AppendSessionJson(StringBuilder sb, DbSession sess)
    {
        sb.Append("{\"mode\":\"stateful\",\"transaction\":\"")
            .Append(sess.Transaction != null ? "active" : "none")
            .Append("\",\"read_only\":").Append(sess.ReadOnly ? "true" : "false").Append('}');
    }

    private static void AppendCapabilitiesJson(StringBuilder sb, Dictionary<string, bool> caps)
    {
        sb.Append('{');
        int idx = 0;
        foreach (KeyValuePair<string, bool> kv in caps)
        {
            if (idx++ > 0) sb.Append(',');
            AppendJsonStr(sb, kv.Key);
            sb.Append(':').Append(kv.Value ? "true" : "false");
        }
        sb.Append('}');
    }

    private static void AppendStringMapJson(StringBuilder sb, Dictionary<string, string> map)
    {
        sb.Append('{');
        int idx = 0;
        foreach (KeyValuePair<string, string> kv in map)
        {
            if (idx++ > 0) sb.Append(',');
            AppendJsonStr(sb, kv.Key);
            sb.Append(':');
            AppendJsonStr(sb, kv.Value ?? "");
        }
        sb.Append('}');
    }

    private static void AppendStringListJson(StringBuilder sb, List<string> list)
    {
        sb.Append('[');
        if (list != null)
        {
            for (int i = 0; i < list.Count; i++)
            {
                if (i > 0) sb.Append(',');
                AppendJsonStr(sb, list[i] ?? "");
            }
        }
        sb.Append(']');
    }

    private static void AppendJsonStr(StringBuilder sb, string s)
    {
        sb.Append('"');
        if (s != null)
        {
            for (int i = 0; i < s.Length; i++)
            {
                char c = s[i];
                if (c == '"') sb.Append("\\\"");
                else if (c == '\\') sb.Append("\\\\");
                else if (c == '\b') sb.Append("\\b");
                else if (c == '\f') sb.Append("\\f");
                else if (c == '\n') sb.Append("\\n");
                else if (c == '\r') sb.Append("\\r");
                else if (c == '\t') sb.Append("\\t");
                else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                else sb.Append(c);
            }
        }
        sb.Append('"');
    }

    private static string MapExceptionCode(Exception ex, bool connecting)
    {
        if (ex is ResultTooLargeException) return "result_too_large";
        string ss = ExtractSqlState(ex);
        string vc = ExtractVendorCode(ex);
        string msg = FormatException(ex).ToLowerInvariant();
        if (ex is TimeoutException || msg.IndexOf("timeout") >= 0 || msg.IndexOf("timed out") >= 0) return "timeout";
        if (ss == "57014" || vc == "1013" || vc == "1317" || (msg.IndexOf("cancel") >= 0 && msg.IndexOf("operation") >= 0)) return "cancelled";
        if ((ss != null && ss.StartsWith("28", StringComparison.Ordinal)) || vc == "1045" || vc == "1017" || vc == "18456" ||
            msg.IndexOf("login failed") >= 0 || msg.IndexOf("access denied") >= 0 || msg.IndexOf("authentication failed") >= 0) return "auth_failed";
        if (msg.IndexOf("ssl") >= 0 || msg.IndexOf("tls") >= 0 || msg.IndexOf("certificate") >= 0) return "tls_failed";
        if (ss != null && ss.StartsWith("08", StringComparison.Ordinal)) return connecting ? "connect_failed" : "connection_lost";
        if ((ss != null && ss.StartsWith("23", StringComparison.Ordinal)) || msg.IndexOf("constraint") >= 0 || msg.IndexOf("duplicate") >= 0) return "constraint_violation";
        if ((ss != null && ss.StartsWith("40", StringComparison.Ordinal)) || vc == "1213" || vc == "1205" || msg.IndexOf("deadlock") >= 0) return "transaction_conflict";
        if (ss == "42501" || msg.IndexOf("permission") >= 0) return "permission_denied";
        if (ss == "42P01" || ss == "42S02" || vc == "1146" || vc == "942" || vc == "208" || msg.IndexOf("no such table") >= 0 || msg.IndexOf("invalid object name") >= 0) return "object_not_found";
        if ((ss != null && ss.StartsWith("42", StringComparison.Ordinal)) || vc == "1064" || msg.IndexOf("syntax error") >= 0) return "sql_syntax_error";
        return connecting ? "connect_failed" : "exec_failed";
    }

    private static string ExtractSqlState(Exception ex)
    {
        for (Exception cur = ex; cur != null; cur = cur.InnerException)
        {
            PropertyInfo pi = cur.GetType().GetProperty("SqlState");
            if (pi != null)
            {
                object v = pi.GetValue(cur, null);
                if (v != null)
                {
                    string s = Convert.ToString(v, CultureInfo.InvariantCulture);
                    if (!string.IsNullOrEmpty(s)) return s;
                }
            }
        }
        return null;
    }

    private static string ExtractVendorCode(Exception ex)
    {
        string[] propNames = new string[] { "Number", "SqliteErrorCode", "ErrorCode" };
        for (Exception cur = ex; cur != null; cur = cur.InnerException)
        {
            for (int i = 0; i < propNames.Length; i++)
            {
                PropertyInfo pi = cur.GetType().GetProperty(propNames[i]);
                if (pi != null)
                {
                    try
                    {
                        object v = pi.GetValue(cur, null);
                        if (v is int && (int)v != 0) return ((int)v).ToString(CultureInfo.InvariantCulture);
                    }
                    catch { }
                }
            }
        }
        return null;
    }

    private static string FormatException(Exception ex)
    {
        if (ex == null) return "unknown error";
        if (ex.InnerException != null && !string.IsNullOrEmpty(ex.InnerException.Message))
        {
            return ex.GetType().Name + ": " + ex.Message + " (" + ex.InnerException.Message + ")";
        }
        return ex.GetType().Name + ": " + ex.Message;
    }

    private static void EmitSuccess(IDictionary outMap, bool bin, string sid, string json)
    {
        byte[] utf8 = Encoding.UTF8.GetBytes(json);
        int origSize = utf8.Length;
        byte[] wire = utf8;
        string z = "";
        if (utf8.Length > 512)
        {
            byte[] gz = GzipBytes(utf8);
            if (gz != null && gz.Length < utf8.Length)
            {
                wire = gz;
                z = "g";
            }
        }
        PutStr(outMap, bin, "ok", "1");
        PutStr(outMap, bin, "mode", "stateful");
        PutStr(outMap, bin, "sid", sid ?? "");
        outMap["rj"] = wire;
        if (z.Length > 0) PutStr(outMap, bin, "z", z);
        PutStr(outMap, bin, "sz", origSize.ToString(CultureInfo.InvariantCulture));
    }

    private static void EmitError(IDictionary outMap, bool bin, string code, string msg, string sqlState, string vendorCode)
    {
        PutStr(outMap, bin, "ok", "0");
        PutStr(outMap, bin, "mode", "stateful");
        PutStr(outMap, bin, "error_code", string.IsNullOrEmpty(code) ? "exec_failed" : code);
        PutStr(outMap, bin, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
        if (!string.IsNullOrEmpty(sqlState)) PutStr(outMap, bin, "sql_state", sqlState);
        if (!string.IsNullOrEmpty(vendorCode)) PutStr(outMap, bin, "vendor_code", vendorCode);
    }

    private static void EmitErrorWithIndex(IDictionary outMap, bool bin, string code, string msg, string sqlState, string vendorCode, int failedIndex)
    {
        EmitError(outMap, bin, code, msg, sqlState, vendorCode);
        if (failedIndex >= 0) PutStr(outMap, bin, "failed_index", failedIndex.ToString(CultureInfo.InvariantCulture));
    }

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using (MemoryStream ms = new MemoryStream())
            {
                using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
                {
                    gz.Write(src, 0, src.Length);
                }
                return ms.ToArray();
            }
        }
        catch { return null; }
    }

    private static void AddUnique(List<string> list, string item)
    {
        if (!string.IsNullOrEmpty(item) && !list.Contains(item)) list.Add(item);
    }

    private static long NowMs() { return DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond; }
    private static int Clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static string SafeRowStr(DataRow row, string col)
    {
        if (!row.Table.Columns.Contains(col)) return "";
        object v = row[col];
        return (v == null || v == DBNull.Value) ? "" : Convert.ToString(v, CultureInfo.InvariantCulture);
    }

    private static int SafeRowInt(DataRow row, string col, int def)
    {
        if (!row.Table.Columns.Contains(col)) return def;
        object v = row[col];
        if (v == null || v == DBNull.Value) return def;
        try { return Convert.ToInt32(v, CultureInfo.InvariantCulture); } catch { return def; }
    }

    private static bool SafeRowBool(DataRow row, string col, bool def)
    {
        if (!row.Table.Columns.Contains(col)) return def;
        object v = row[col];
        if (v == null || v == DBNull.Value) return def;
        try { return Convert.ToBoolean(v, CultureInfo.InvariantCulture); } catch { return def; }
    }

    private static string ValToStr(object v)
    {
        if (v == null) return "";
        byte[] b = v as byte[];
        if (b != null) return Encoding.UTF8.GetString(b);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static string ArgStr(IDictionary args, string key, string def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        string s = ValToStr(args[key]);
        return s.Length > 0 ? s : def;
    }

    private static int ArgInt(IDictionary args, string key, int def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        object v = args[key];
        if (v is int) return (int)v;
        if (v is long) return (int)(long)v;
        int parsed;
        return int.TryParse(ValToStr(v).Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static long ArgLong(IDictionary args, string key, long def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        object v = args[key];
        if (v is long) return (long)v;
        if (v is int) return (int)v;
        long parsed;
        return long.TryParse(ValToStr(v).Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static bool ArgBool(IDictionary args, string key, bool def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        return ToBool(args[key], def);
    }

    private static bool ToBool(object v, bool def)
    {
        if (v == null) return def;
        if (v is bool) return (bool)v;
        if (v is int) return (int)v != 0;
        if (v is long) return (long)v != 0L;
        string s = ValToStr(v).Trim().ToLowerInvariant();
        if (s == "1" || s == "true" || s == "yes") return true;
        if (s == "0" || s == "false" || s == "no") return false;
        return def;
    }

    private static IDictionary ArgMap(IDictionary args, string key)
    {
        if (args == null || !args.Contains(key)) return null;
        return args[key] as IDictionary;
    }

    private static IList ArgList(IDictionary args, string key)
    {
        if (args == null || !args.Contains(key)) return null;
        return args[key] as IList;
    }

    private static List<string> ArgStringList(IDictionary args, string key)
    {
        List<string> list = new List<string>();
        if (args == null || !args.Contains(key) || args[key] == null) return list;
        object v = args[key];
        IList raw = v as IList;
        if (raw != null && !(v is byte[]))
        {
            for (int i = 0; i < raw.Count; i++)
            {
                string s = ValToStr(raw[i]);
                if (s.Length > 0) list.Add(s);
            }
        }
        else
        {
            string s = ValToStr(v).Trim();
            if (s.Length > 0) list.Add(s);
        }
        return list;
    }

    private static void PutStr(IDictionary outMap, bool bin, string key, string val)
    {
        outMap[key] = bin ? (object)Encoding.UTF8.GetBytes(val ?? "") : (val ?? "");
    }

    private static void QuietCloseReader(DbDataReader r) { if (r != null) { try { r.Close(); } catch { } try { r.Dispose(); } catch { } } }
    private static void QuietDisposeCmd(DbCommand c) { if (c != null) { try { c.Dispose(); } catch { } } }
    private static void QuietCloseConn(DbConnection c) { if (c != null) { try { c.Close(); } catch { } try { c.Dispose(); } catch { } } }
}
