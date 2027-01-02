using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Reflection.Emit;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;

public sealed class NoOnePlugin
{
    private const int MaxArgs = 16;
    private const int MaxSingleAllocBytes = 16 * 1024 * 1024;
    private const long MaxTotalAllocBytes = 64L * 1024L * 1024L;
    private const int MaxReadBytes = 160 * 1024;
    private const int MaxCachedInvokers = 256;
    private const int RtldNow = 2;
    private const uint LoadLibrarySearchSystem32 = 0x00000800u;

    private delegate object CalliInvoker(IntPtr fnPtr, object[] args);
    private delegate object CalliInvokerWithError(IntPtr fnPtr, object[] args, out int lastError);

    private sealed class LibEntry
    {
        public string LibId;
        public string Name;
        public string ResolvedPath;
        public bool ExplicitPath;
        public IntPtr Handle;
        public int LeaseCount;
        public long LoadedAtMs;
    }

    private sealed class MemEntry
    {
        public string MemId;
        public IntPtr Ptr;
        public int Size;
        public string Label;
        public bool Wide;
        public long AllocatedAtMs;
    }

    private sealed class LeaseEntry
    {
        public string LeaseId;
        public string LibId;
        public string Library;
        public string ConsumerId;
        public long CreatedAtMs;
    }

    private sealed class InteropBridge
    {
        private readonly NoOnePlugin _owner;

        public InteropBridge(NoOnePlugin owner)
        {
            _owner = owner;
        }

        public override int GetHashCode() { return 0x49544F50; }

        public override bool Equals(object obj)
        {
            object[] msg = obj as object[];
            if (msg == null || msg.Length < 1) return false;
            string op = (msg[0] as string ?? "").Trim().ToLowerInvariant();
            if (op.Length == 0) return false;
            return _owner.HandleBridgeCall(op, msg);
        }
    }

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern IntPtr LoadLibraryW(string lpLibFileName);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern IntPtr LoadLibraryExW(string lpLibFileName, IntPtr hFile, uint dwFlags);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Ansi, ExactSpelling = true)]
    private static extern IntPtr GetProcAddress(IntPtr hModule, string lpProcName);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool FreeLibrary(IntPtr hModule);

    [DllImport("kernel32.dll", EntryPoint = "GetLastError")]
    private static extern int Win32GetLastError();

    [DllImport("libSystem.B.dylib", EntryPoint = "dlopen", CharSet = CharSet.Ansi)]
    private static extern IntPtr DarwinDlopen(string filename, int flags);

    [DllImport("libSystem.B.dylib", EntryPoint = "dlsym", CharSet = CharSet.Ansi)]
    private static extern IntPtr DarwinDlsym(IntPtr handle, string symbol);

    [DllImport("libSystem.B.dylib", EntryPoint = "dlclose")]
    private static extern int DarwinDlclose(IntPtr handle);

    [DllImport("libSystem.B.dylib", EntryPoint = "dlerror")]
    private static extern IntPtr DarwinDlerror();

    [DllImport("libSystem.B.dylib", EntryPoint = "__error")]
    private static extern IntPtr DarwinErrnoPtr();

    [DllImport("libdl", EntryPoint = "dlopen", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibDlOpen(string filename, int flags);

    [DllImport("libdl", EntryPoint = "dlsym", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibDlSym(IntPtr handle, string symbol);

    [DllImport("libdl", EntryPoint = "dlclose")]
    private static extern int LibDlClose(IntPtr handle);

    [DllImport("libdl", EntryPoint = "dlerror")]
    private static extern IntPtr LibDlError();

    [DllImport("libdl.so.2", EntryPoint = "dlopen", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibDl2Open(string filename, int flags);

    [DllImport("libdl.so.2", EntryPoint = "dlsym", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibDl2Sym(IntPtr handle, string symbol);

    [DllImport("libdl.so.2", EntryPoint = "dlclose")]
    private static extern int LibDl2Close(IntPtr handle);

    [DllImport("libdl.so.2", EntryPoint = "dlerror")]
    private static extern IntPtr LibDl2Error();

    [DllImport("libc", EntryPoint = "dlopen", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibcDlopen(string filename, int flags);

    [DllImport("libc", EntryPoint = "dlsym", CharSet = CharSet.Ansi)]
    private static extern IntPtr LibcDlsym(IntPtr handle, string symbol);

    [DllImport("libc", EntryPoint = "dlclose")]
    private static extern int LibcDlclose(IntPtr handle);

    [DllImport("libc", EntryPoint = "dlerror")]
    private static extern IntPtr LibcDlerror();

    [DllImport("libc", EntryPoint = "__errno_location")]
    private static extern IntPtr LinuxErrnoPtr();

    private static int _dynamicCodeSupportedCache = -1;

    private readonly object _sync = new object();
    private readonly Dictionary<string, LibEntry> _libs = new Dictionary<string, LibEntry>(StringComparer.Ordinal);
    private readonly Dictionary<string, MemEntry> _mems = new Dictionary<string, MemEntry>(StringComparer.Ordinal);
    private readonly Dictionary<string, LeaseEntry> _leases = new Dictionary<string, LeaseEntry>(StringComparer.Ordinal);
    private readonly Dictionary<string, CalliInvoker> _invokers = new Dictionary<string, CalliInvoker>(StringComparer.Ordinal);
    private readonly Dictionary<string, CalliInvokerWithError> _invokersWithError = new Dictionary<string, CalliInvokerWithError>(StringComparer.Ordinal);
    private readonly InteropBridge _bridge;
    private Dictionary<string, object> _hostCtx;
    private long _totalAllocBytes;
    private int _lastCapturedError;
    private int _dlBackend; // 0=unknown, 1=libSystem, 2=libdl, 3=libdl.so.2, 4=libc
    private bool _disposed;

    public NoOnePlugin()
    {
        _bridge = new InteropBridge(this);
    }

    public override int GetHashCode() { return 0x444E4950; }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string cmd = ctx[0] as string;
        if (cmd == "close")
        {
            DisposeAllForce();
            return true;
        }
        if (cmd != "exec" || ctx.Length < 3) return false;

        if (ctx.Length >= 4 && ctx[3] is Dictionary<string, object>)
        {
            EnsureBridgeRegistered((Dictionary<string, object>)ctx[3]);
        }

        Dictionary<string, object> objArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> objOut = ctx[2] as Dictionary<string, object>;
        if (objArgs != null && objOut != null)
        {
            RunExec(objArgs, objOut);
            return true;
        }
        Dictionary<string, byte[]> binArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> binOut = ctx[2] as Dictionary<string, byte[]>;
        if (binArgs != null && binOut != null)
        {
            Dictionary<string, object> tmpArgs = new Dictionary<string, object>();
            foreach (KeyValuePair<string, byte[]> kv in binArgs) tmpArgs[kv.Key] = kv.Value;
            Dictionary<string, object> tmpOut = new Dictionary<string, object>();
            RunExec(tmpArgs, tmpOut);
            foreach (KeyValuePair<string, object> kv in tmpOut)
            {
                if (kv.Value is byte[]) binOut[kv.Key] = (byte[])kv.Value;
                else if (kv.Value != null) binOut[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture));
            }
            return true;
        }
        return false;
    }

    private void EnsureBridgeRegistered(Dictionary<string, object> hostCtx)
    {
        if (hostCtx == null) return;
        object svcObj;
        if (!hostCtx.TryGetValue("services", out svcObj)) return;
        Dictionary<string, object> services = svcObj as Dictionary<string, object>;
        if (services == null) return;
        lock (_sync)
        {
            _hostCtx = hostCtx;
            _disposed = false;
        }
        lock (services)
        {
            services["tools:interop"] = _bridge;
        }
    }

    private void DisposeAllForce()
    {
        Dictionary<string, object> hostCtx;
        lock (_sync)
        {
            _disposed = true;
            hostCtx = _hostCtx;
            _hostCtx = null;
            CleanupLocked(true);
        }
        if (hostCtx != null)
        {
            object svcObj;
            if (hostCtx.TryGetValue("services", out svcObj))
            {
                Dictionary<string, object> services = svcObj as Dictionary<string, object>;
                if (services != null)
                {
                    lock (services)
                    {
                        object cur;
                        if (services.TryGetValue("tools:interop", out cur) && object.ReferenceEquals(cur, _bridge))
                        {
                            services.Remove("tools:interop");
                        }
                    }
                }
            }
        }
    }

    private void RunExec(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        Stopwatch sw = Stopwatch.StartNew();
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        string hostId = hostCtx != null ? ArgString(hostCtx, "host_id", "") : "";
        if (hostId.Length > 0) output["host_id"] = hostId;
        try
        {
            string action = ArgString(args, "action", "status").Trim().ToLowerInvariant();
            if (action == "status")
            {
                HandleStatus(args, output);
                return;
            }
            if (action == "bridge_status")
            {
                HandleBridgeStatus(output);
                return;
            }
            if (action == "bridge_release")
            {
                HandleBridgeRelease(args, output);
                return;
            }
            if (action == "list_handles")
            {
                HandleListHandles(args, output);
                return;
            }
            if (action == "list_leases")
            {
                HandleListLeases(output);
                return;
            }
            if (action == "load_library")
            {
                HandleLoadLibrary(args, output);
                return;
            }
            if (action == "get_export")
            {
                HandleGetExport(args, output);
                return;
            }
            if (action == "release_library" || action == "unload_library" || action == "release_handle")
            {
                HandleReleaseHandle(args, output);
                return;
            }
            if (action == "cleanup")
            {
                HandleCleanup(args, output);
                return;
            }
            if (action == "call" || action == "invoke")
            {
                HandleCall(args, output);
                return;
            }
            if (action == "alloc")
            {
                HandleAlloc(args, output);
                return;
            }
            if (action == "free")
            {
                HandleFree(args, output);
                return;
            }
            if (action == "alloc_string")
            {
                HandleAllocString(args, output);
                return;
            }
            if (action == "read_memory")
            {
                HandleReadMemory(args, output);
                return;
            }
            if (action == "write_memory")
            {
                HandleWriteMemory(args, output);
                return;
            }
            if (action == "read_string" || action == "read_cstring")
            {
                HandleReadString(args, output, action == "read_cstring");
                return;
            }
            if (action == "write_string" || action == "write_cstring")
            {
                HandleWriteString(args, output, action == "write_cstring");
                return;
            }
            if (action == "get_last_error")
            {
                HandleGetLastError(output);
                return;
            }
            SetErr(output, "invalid_action", "unsupported dotnet.interop action: " + action);
        }
        catch (Exception ex)
        {
            SetErr(output, "interop_error", ex.GetType().Name + ": " + ex.Message);
        }
        finally
        {
            DotNetExecCommon.ReleaseOrphanBlobs(args, hostCtx);
            if (!output.ContainsKey("duration_ms"))
            {
                output["duration_ms"] = sw.ElapsedMilliseconds;
            }
        }
    }

    // ==================== Cross-Plugin tools:interop Bridge ====================

    private bool HandleBridgeCall(string op, object[] msg)
    {
        lock (_sync)
        {
            if (_disposed) return false;
        }
        if (op == "has")
        {
            string libFilter = (msg.Length >= 2 && msg[1] is string) ? ((string)msg[1]).Trim() : "";
            bool result = true;
            if (libFilter.Length > 0)
            {
                lock (_sync)
                {
                    result = FindLibByIdOrNameLocked(libFilter) != null;
                }
            }
            if (msg.Length >= 3 && msg[2] is object[])
            {
                ((object[])msg[2])[0] = result;
            }
            else if (msg.Length >= 2 && msg[1] is object[])
            {
                ((object[])msg[1])[0] = result;
            }
            else if (msg.Length >= 2 && msg[1] is Dictionary<string, object>)
            {
                ((Dictionary<string, object>)msg[1])["available"] = result;
            }
            return result;
        }

        if (op == "status")
        {
            Dictionary<string, object> tmp = new Dictionary<string, object>();
            HandleBridgeStatus(tmp);
            DeliverBridgeOutput(msg, 1, tmp);
            return true;
        }

        if (op == "describe")
        {
            Dictionary<string, object> req = msg.Length >= 2 ? (msg[1] as Dictionary<string, object>) : null;
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            outMap["ok"] = "1";
            outMap["service"] = "tools:interop";
            outMap["dynamic_code_supported"] = IsDynamicCodeSupported();
            outMap["max_args"] = MaxArgs;
            List<object> ops = new List<object>();
            ops.Add("has"); ops.Add("describe"); ops.Add("acquire"); ops.Add("invoke"); ops.Add("release"); ops.Add("status");
            outMap["bridge_ops"] = ops;
            outMap["supported_types"] = SupportedTypesList();
            string libFilter = req != null ? ArgString(req, "library", ArgString(req, "lib_id", "")).Trim() : (msg.Length >= 2 && msg[1] is string ? ((string)msg[1]).Trim() : "");
            if (libFilter.Length > 0)
            {
                lock (_sync)
                {
                    LibEntry lib = FindLibByIdOrNameLocked(libFilter);
                    outMap["library_loaded"] = lib != null;
                    if (lib != null)
                    {
                        outMap["lib_id"] = lib.LibId;
                        outMap["library"] = lib.Name;
                        outMap["address"] = PtrHex(lib.Handle);
                        outMap["lease_count"] = lib.LeaseCount;
                    }
                }
            }
            else
            {
                lock (_sync)
                {
                    outMap["handles"] = BuildHandlesListLocked();
                    outMap["leases"] = BuildLeasesListLocked();
                }
            }
            DeliverBridgeOutput(msg, 2, outMap);
            return true;
        }

        if (op == "acquire")
        {
            Dictionary<string, object> req = msg.Length >= 2 ? (msg[1] as Dictionary<string, object>) : null;
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            if (req == null)
            {
                SetErr(outMap, "invalid_argument", "acquire requires request dictionary");
                DeliverBridgeOutput(msg, 2, outMap);
                return false;
            }
            string libInput = ArgString(req, "lib_id", "").Trim();
            string libName = ArgString(req, "library", "").Trim();
            string consumerId = ArgString(req, "consumer_id", "bridge").Trim();
            if (consumerId.Length == 0) consumerId = "bridge";

            LibEntry target = null;
            lock (_sync)
            {
                if (libInput.Length > 0) _libs.TryGetValue(libInput, out target);
                if (target == null && libName.Length > 0) target = FindLibByIdOrNameLocked(libName);
            }
            if (target == null)
            {
                if (libName.Length == 0)
                {
                    SetErr(outMap, "invalid_argument", "library or loaded lib_id required");
                    DeliverBridgeOutput(msg, 2, outMap);
                    return false;
                }
                Dictionary<string, object> loadOut = new Dictionary<string, object>();
                HandleLoadLibrary(req, loadOut);
                if (ArgString(loadOut, "ok", "0") != "1")
                {
                    DeliverBridgeOutput(msg, 2, loadOut);
                    return false;
                }
                string loadedId = ArgString(loadOut, "lib_id", "");
                lock (_sync) { _libs.TryGetValue(loadedId, out target); }
            }
            if (target == null)
            {
                SetErr(outMap, "handle_not_found", "library handle not found");
                DeliverBridgeOutput(msg, 2, outMap);
                return false;
            }

            string leaseId = "lease_" + RandomHex(6);
            lock (_sync)
            {
                target.LeaseCount++;
                LeaseEntry lease = new LeaseEntry();
                lease.LeaseId = leaseId;
                lease.LibId = target.LibId;
                lease.Library = target.Name;
                lease.ConsumerId = consumerId;
                lease.CreatedAtMs = NowMs();
                _leases[leaseId] = lease;
            }
            outMap["ok"] = "1";
            outMap["lease_id"] = leaseId;
            outMap["lib_id"] = target.LibId;
            outMap["handle_id"] = target.LibId;
            outMap["library"] = target.Name;
            outMap["address"] = PtrHex(target.Handle);
            outMap["consumer_id"] = consumerId;
            DeliverBridgeOutput(msg, 2, outMap);
            return true;
        }

        if (op == "invoke")
        {
            Dictionary<string, object> req = msg.Length >= 2 ? (msg[1] as Dictionary<string, object>) : null;
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            if (req == null)
            {
                SetErr(outMap, "invalid_argument", "invoke requires request dictionary");
                DeliverBridgeOutput(msg, 2, outMap);
                return false;
            }
            Dictionary<string, object> callArgs = new Dictionary<string, object>(req, StringComparer.Ordinal);
            string leaseId = ArgString(callArgs, "lease_id", "").Trim();
            if (leaseId.Length > 0)
            {
                LeaseEntry lease;
                lock (_sync)
                {
                    if (!_leases.TryGetValue(leaseId, out lease))
                    {
                        SetErr(outMap, "handle_not_found", "lease not found: " + leaseId);
                        DeliverBridgeOutput(msg, 2, outMap);
                        return false;
                    }
                    if (!callArgs.ContainsKey("lib_id")) callArgs["lib_id"] = lease.LibId;
                }
            }
            HandleCall(callArgs, outMap);
            DeliverBridgeOutput(msg, 2, outMap);
            return ArgString(outMap, "ok", "0") == "1";
        }

        if (op == "release")
        {
            string leaseId = "";
            if (msg.Length >= 2 && msg[1] is string) leaseId = ((string)msg[1]).Trim();
            else if (msg.Length >= 2 && msg[1] is Dictionary<string, object>)
            {
                Dictionary<string, object> req = (Dictionary<string, object>)msg[1];
                leaseId = ArgString(req, "lease_id", ArgString(req, "handle_id", "")).Trim();
            }
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            bool released = ReleaseLeaseById(leaseId);
            outMap["ok"] = released ? "1" : "0";
            outMap["released"] = released;
            outMap["lease_id"] = leaseId;
            if (!released)
            {
                outMap["error_code"] = "handle_not_found";
                outMap["error_message"] = "lease not found: " + leaseId;
            }
            DeliverBridgeOutput(msg, 2, outMap);
            return released;
        }

        return false;
    }

    private static void DeliverBridgeOutput(object[] msg, int preferredIdx, Dictionary<string, object> result)
    {
        for (int idx = preferredIdx; idx < msg.Length; idx++)
        {
            if (msg[idx] is Dictionary<string, object>)
            {
                Dictionary<string, object> dst = (Dictionary<string, object>)msg[idx];
                foreach (KeyValuePair<string, object> kv in result) dst[kv.Key] = kv.Value;
                return;
            }
            if (msg[idx] is object[])
            {
                object[] holder = (object[])msg[idx];
                if (holder.Length > 0)
                {
                    holder[0] = result;
                    return;
                }
            }
        }
        if (preferredIdx == 1 && msg.Length >= 2 && msg[1] is Dictionary<string, object>)
        {
            Dictionary<string, object> dst = (Dictionary<string, object>)msg[1];
            foreach (KeyValuePair<string, object> kv in result) dst[kv.Key] = kv.Value;
        }
    }

    // ==================== Status & Handle Management ====================

    private void HandleStatus(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        bool bridgeRegistered = IsBridgeRegistered();
        string allowedRootsRaw = ExtractAllowedRoots(args);
        lock (_sync)
        {
            output["ok"] = "1";
            output["dynamic_code_supported"] = IsDynamicCodeSupported();
            output["bridge_registered"] = bridgeRegistered;
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
            output["total_allocated_bytes"] = _totalAllocBytes;
            output["os_name"] = DetectOsDescription();
            output["os_arch"] = DetectProcessArch();
            output["pointer_size"] = IntPtr.Size;
            output["last_error"] = _lastCapturedError;
            output["handles"] = BuildHandlesListLocked(allowedRootsRaw);
            output["leases"] = BuildLeasesListLocked();
        }
    }

    private void HandleBridgeStatus(Dictionary<string, object> output)
    {
        bool bridgeRegistered = IsBridgeRegistered();
        lock (_sync)
        {
            output["ok"] = "1";
            output["service_key"] = "tools:interop";
            output["bridge_registered"] = bridgeRegistered;
            output["dynamic_code_supported"] = IsDynamicCodeSupported();
            output["active_libraries"] = _libs.Count;
            output["active_leases"] = _leases.Count;
            output["handles"] = BuildHandlesListLocked("");
            output["leases"] = BuildLeasesListLocked();
        }
    }

    private void HandleBridgeRelease(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string leaseId = ArgString(args, "lease_id", ArgString(args, "handle_id", "")).Trim();
        if (leaseId.Length == 0)
        {
            SetErr(output, "invalid_argument", "lease_id is required");
            return;
        }
        bool released = ReleaseLeaseById(leaseId);
        if (!released)
        {
            SetErr(output, "handle_not_found", "lease not found: " + leaseId);
            return;
        }
        int activeLeases;
        lock (_sync) { activeLeases = _leases.Count; }
        output["ok"] = "1";
        output["released"] = true;
        output["lease_id"] = leaseId;
        output["active_leases"] = activeLeases;
    }

    private void HandleListHandles(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string allowedRootsRaw = ExtractAllowedRoots(args);
        lock (_sync)
        {
            output["ok"] = "1";
            output["handles"] = BuildHandlesListLocked(allowedRootsRaw);
            output["leases"] = BuildLeasesListLocked();
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
            output["total_allocated_bytes"] = _totalAllocBytes;
        }
    }

    private void HandleListLeases(Dictionary<string, object> output)
    {
        lock (_sync)
        {
            output["ok"] = "1";
            output["leases"] = BuildLeasesListLocked();
            output["active_leases"] = _leases.Count;
        }
    }

    private List<object> BuildHandlesListLocked()
    {
        return BuildHandlesListLocked("");
    }

    private List<object> BuildHandlesListLocked(string allowedRootsRaw)
    {
        bool restricted = HasAllowedRoots(allowedRootsRaw);
        List<object> list = new List<object>();
        foreach (LibEntry lib in _libs.Values)
        {
            if (restricted && !IsLibAllowedForRoots(lib, allowedRootsRaw)) continue;
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["handle_id"] = lib.LibId;
            item["kind"] = "library";
            item["label"] = lib.Name;
            item["resolved_path"] = lib.ResolvedPath ?? "";
            item["address"] = PtrHex(lib.Handle);
            item["lease_count"] = lib.LeaseCount;
            list.Add(item);
        }
        foreach (MemEntry mem in _mems.Values)
        {
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["handle_id"] = mem.MemId;
            item["kind"] = "memory";
            item["label"] = mem.Label ?? "";
            item["address"] = PtrHex(mem.Ptr);
            item["size"] = mem.Size;
            list.Add(item);
        }
        foreach (LeaseEntry lease in _leases.Values)
        {
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["handle_id"] = lease.LeaseId;
            item["kind"] = "lease";
            item["label"] = lease.Library;
            item["lib_id"] = lease.LibId;
            item["consumer_id"] = lease.ConsumerId;
            list.Add(item);
        }
        return list;
    }

    private List<object> BuildLeasesListLocked()
    {
        List<object> list = new List<object>();
        foreach (LeaseEntry lease in _leases.Values)
        {
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["lease_id"] = lease.LeaseId;
            item["lib_id"] = lease.LibId;
            item["library"] = lease.Library;
            item["consumer_id"] = lease.ConsumerId;
            item["created_at_ms"] = lease.CreatedAtMs;
            list.Add(item);
        }
        return list;
    }

    private bool IsBridgeRegistered()
    {
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        if (hostCtx == null) return false;
        object svcObj;
        if (!hostCtx.TryGetValue("services", out svcObj)) return false;
        Dictionary<string, object> services = svcObj as Dictionary<string, object>;
        if (services == null) return false;
        lock (services)
        {
            object cur;
            return services.TryGetValue("tools:interop", out cur) && object.ReferenceEquals(cur, _bridge);
        }
    }

    private bool ReleaseLeaseById(string leaseId)
    {
        if (string.IsNullOrEmpty(leaseId)) return false;
        lock (_sync)
        {
            LeaseEntry lease;
            if (!_leases.TryGetValue(leaseId, out lease)) return false;
            _leases.Remove(leaseId);
            LibEntry lib;
            if (_libs.TryGetValue(lease.LibId, out lib) && lib.LeaseCount > 0)
            {
                lib.LeaseCount--;
            }
            return true;
        }
    }

    // ==================== Native Library Loading ====================

    private static bool IsBareLibraryWithExtension(string s)
    {
        if (string.IsNullOrEmpty(s) || HasPathSyntax(s)) return false;
        string lower = s.ToLowerInvariant();
        return lower.EndsWith(".dll", StringComparison.Ordinal)
            || lower.EndsWith(".so", StringComparison.Ordinal)
            || lower.EndsWith(".dylib", StringComparison.Ordinal)
            || lower.IndexOf(".so.", StringComparison.Ordinal) >= 0;
    }

    private static bool IsLibAllowedForRoots(LibEntry lib, string allowedRootsRaw)
    {
        if (lib == null) return false;
        if (!HasAllowedRoots(allowedRootsRaw)) return true;
        if (!lib.ExplicitPath && !HasPathSyntax(lib.ResolvedPath ?? "")) return true;
        return !string.IsNullOrEmpty(lib.ResolvedPath) && CanonicalizeWithinAllowedRoots(lib.ResolvedPath, allowedRootsRaw) != null;
    }

    private static bool UnixBareLibResolvesLocallyOutsideRoots(string bareName, string allowedRootsRaw)
    {
        List<string> probeDirs = new List<string>();
        try { string cwd = Directory.GetCurrentDirectory(); if (!string.IsNullOrEmpty(cwd)) probeDirs.Add(cwd); } catch { }
        try { string baseDir = AppDomain.CurrentDomain.BaseDirectory; if (!string.IsNullOrEmpty(baseDir)) probeDirs.Add(baseDir); } catch { }
        try
        {
            string asmLoc = typeof(NoOnePlugin).Assembly.Location;
            if (!string.IsNullOrEmpty(asmLoc))
            {
                string d = Path.GetDirectoryName(asmLoc);
                if (!string.IsNullOrEmpty(d)) probeDirs.Add(d);
            }
        }
        catch { }
        string[] envVars = new string[] { "LD_LIBRARY_PATH", "DYLD_LIBRARY_PATH", "DYLD_FALLBACK_LIBRARY_PATH" };
        for (int e = 0; e < envVars.Length; e++)
        {
            string val = null;
            try { val = Environment.GetEnvironmentVariable(envVars[e]); } catch { }
            if (string.IsNullOrEmpty(val)) continue;
            string[] parts = val.Split(':');
            for (int p = 0; p < parts.Length; p++)
            {
                string d = parts[p].Trim();
                if (d.Length > 0) probeDirs.Add(d);
            }
        }
        for (int i = 0; i < probeDirs.Count; i++)
        {
            string cand = Path.Combine(probeDirs[i], bareName);
            if (File.Exists(cand))
            {
                if (CanonicalizeWithinAllowedRoots(cand, allowedRootsRaw) == null) return true;
            }
        }
        return false;
    }

    private void HandleLoadLibrary(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string rawLib = ArgString(args, "library", ArgString(args, "path", "")).Trim();
        if (rawLib.Length == 0 || HasControlChar(rawLib))
        {
            SetErr(output, "invalid_argument", "valid library name or path is required");
            return;
        }

        string allowedRootsRaw = ExtractAllowedRoots(args);
        bool restricted = HasAllowedRoots(allowedRootsRaw);
        bool explicitPath = HasPathSyntax(rawLib);
        bool system32Only = false;
        string loadTarget = rawLib;

        if (explicitPath)
        {
            if (restricted)
            {
                string canon = CanonicalizeWithinAllowedRoots(rawLib, allowedRootsRaw);
                if (canon == null)
                {
                    SetErr(output, "path_not_allowed", "library path outside allowed_roots: " + rawLib);
                    return;
                }
                loadTarget = canon;
            }
            else
            {
                string canon = CanonicalizePath(rawLib);
                if (canon != null) loadTarget = canon;
            }
        }
        else if (restricted && IsBareLibraryWithExtension(rawLib))
        {
            if (Path.DirectorySeparatorChar == '\\')
            {
                system32Only = true;
            }
            else if (UnixBareLibResolvesLocallyOutsideRoots(rawLib, allowedRootsRaw))
            {
                SetErr(output, "path_not_allowed", "local relative library outside allowed_roots: " + rawLib);
                return;
            }
        }

        lock (_sync)
        {
            foreach (LibEntry existing in _libs.Values)
            {
                if (string.Equals(existing.ResolvedPath, loadTarget, StringComparison.Ordinal)
                    || string.Equals(existing.Name, rawLib, StringComparison.Ordinal))
                {
                    if (restricted && !IsLibAllowedForRoots(existing, allowedRootsRaw))
                    {
                        SetErr(output, "path_not_allowed", "cached library path outside allowed_roots: " + existing.LibId);
                        return;
                    }
                    output["ok"] = "1";
                    output["lib_id"] = existing.LibId;
                    output["handle_id"] = existing.LibId;
                    output["library"] = existing.Name;
                    output["resolved_path"] = existing.ResolvedPath;
                    output["address"] = PtrHex(existing.Handle);
                    output["reused"] = true;
                    output["active_libraries"] = _libs.Count;
                    output["active_memories"] = _mems.Count;
                    output["active_leases"] = _leases.Count;
                    return;
                }
            }
        }

        string loadErr;
        IntPtr handle = NativeLoad(loadTarget, system32Only, out loadErr);
        if (handle == IntPtr.Zero)
        {
            SetErr(output, "load_library_failed", "failed to load native library " + loadTarget + (loadErr.Length > 0 ? ": " + loadErr : ""));
            return;
        }

        LibEntry entry = new LibEntry();
        entry.LibId = "lib_" + RandomHex(6);
        entry.Name = rawLib;
        entry.ResolvedPath = loadTarget;
        entry.ExplicitPath = explicitPath;
        entry.Handle = handle;
        entry.LoadedAtMs = NowMs();

        lock (_sync)
        {
            _libs[entry.LibId] = entry;
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
        }

        output["ok"] = "1";
        output["lib_id"] = entry.LibId;
        output["handle_id"] = entry.LibId;
        output["library"] = entry.Name;
        output["resolved_path"] = entry.ResolvedPath;
        output["address"] = PtrHex(entry.Handle);
        output["reused"] = false;
    }

    private void HandleGetExport(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string symbol = ArgString(args, "symbol", "").Trim();
        if (symbol.Length == 0 || HasControlChar(symbol))
        {
            SetErr(output, "invalid_argument", "valid symbol name is required");
            return;
        }
        LibEntry lib = ResolveOrLoadLibrary(args, output);
        if (lib == null) return;

        string expErr;
        IntPtr fnPtr = NativeExport(lib.Handle, symbol, out expErr);
        if (fnPtr == IntPtr.Zero)
        {
            SetErr(output, "export_not_found", "symbol not found: " + symbol + (expErr.Length > 0 ? " (" + expErr + ")" : ""));
            return;
        }

        output["ok"] = "1";
        output["lib_id"] = lib.LibId;
        output["library"] = lib.Name;
        output["symbol"] = symbol;
        output["fn_ptr"] = PtrHex(fnPtr);
        output["address"] = PtrHex(fnPtr);
    }

    private void HandleReleaseHandle(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string id = ArgString(args, "lib_id", ArgString(args, "handle_id", ArgString(args, "mem_id", ArgString(args, "lease_id", "")))).Trim();
        bool force = ArgBool(args, "force", false);
        if (id.Length == 0)
        {
            SetErr(output, "invalid_argument", "lib_id or handle_id is required");
            return;
        }

        if (id.StartsWith("lease_", StringComparison.Ordinal))
        {
            if (!ReleaseLeaseById(id))
            {
                SetErr(output, "handle_not_found", "lease not found: " + id);
                return;
            }
            output["ok"] = "1";
            output["released"] = true;
            output["handle_id"] = id;
            PopulateActiveCounts(output);
            return;
        }

        if (id.StartsWith("mem_", StringComparison.Ordinal))
        {
            if (!FreeMemById(id))
            {
                SetErr(output, "handle_not_found", "memory handle not found: " + id);
                return;
            }
            output["ok"] = "1";
            output["released"] = true;
            output["handle_id"] = id;
            PopulateActiveCounts(output);
            return;
        }

        string allowedRootsRaw = ExtractAllowedRoots(args);
        bool restricted = HasAllowedRoots(allowedRootsRaw);
        LibEntry removed = null;
        lock (_sync)
        {
            LibEntry lib;
            if (!_libs.TryGetValue(id, out lib))
            {
                SetErr(output, "handle_not_found", "handle not found: " + id);
                return;
            }
            if (restricted && !IsLibAllowedForRoots(lib, allowedRootsRaw))
            {
                SetErr(output, "path_not_allowed", "library handle path outside allowed_roots: " + id);
                return;
            }
            if (lib.LeaseCount > 0 && !force)
            {
                SetErr(output, "handle_in_use", "library handle " + id + " has " + lib.LeaseCount.ToString(CultureInfo.InvariantCulture) + " active lease(s); pass force=true to release");
                return;
            }
            if (force && lib.LeaseCount > 0)
            {
                RemoveLeasesForLibLocked(lib.LibId);
            }
            _libs.Remove(id);
            removed = lib;
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
        }

        if (removed != null && removed.Handle != IntPtr.Zero)
        {
            NativeFree(removed.Handle);
        }
        output["ok"] = "1";
        output["released"] = true;
        output["handle_id"] = id;
        output["lib_id"] = id;
    }

    private void PopulateActiveCounts(Dictionary<string, object> output)
    {
        lock (_sync)
        {
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
        }
    }

    private void HandleCleanup(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        bool force = ArgBool(args, "force", false);
        int libCount;
        int memCount;
        int leaseCount;
        lock (_sync)
        {
            if (_leases.Count > 0 && !force)
            {
                SetErr(output, "handle_in_use", "cannot cleanup while " + _leases.Count.ToString(CultureInfo.InvariantCulture) + " active lease(s) exist; pass force=true");
                return;
            }
            libCount = _libs.Count;
            memCount = _mems.Count;
            leaseCount = _leases.Count;
            CleanupLocked(force);
        }
        output["ok"] = "1";
        output["freed_libraries"] = libCount;
        output["freed_memories"] = memCount;
        output["released_leases"] = leaseCount;
    }

    private void CleanupLocked(bool force)
    {
        if (force) _leases.Clear();
        foreach (LibEntry lib in _libs.Values)
        {
            if (lib.Handle != IntPtr.Zero)
            {
                try { NativeFree(lib.Handle); } catch { }
            }
        }
        _libs.Clear();
        foreach (MemEntry mem in _mems.Values)
        {
            if (mem.Ptr != IntPtr.Zero)
            {
                try { Marshal.FreeHGlobal(mem.Ptr); } catch { }
            }
        }
        _mems.Clear();
        _invokers.Clear();
        _invokersWithError.Clear();
        _totalAllocBytes = 0L;
    }

    private void RemoveLeasesForLibLocked(string libId)
    {
        List<string> toRemove = new List<string>();
        foreach (KeyValuePair<string, LeaseEntry> kv in _leases)
        {
            if (string.Equals(kv.Value.LibId, libId, StringComparison.Ordinal)) toRemove.Add(kv.Key);
        }
        for (int i = 0; i < toRemove.Count; i++) _leases.Remove(toRemove[i]);
    }

    private LibEntry FindLibByIdOrNameLocked(string idOrName)
    {
        LibEntry byId;
        if (_libs.TryGetValue(idOrName, out byId)) return byId;
        foreach (LibEntry lib in _libs.Values)
        {
            if (string.Equals(lib.Name, idOrName, StringComparison.Ordinal) ||
                string.Equals(lib.ResolvedPath, idOrName, StringComparison.Ordinal))
            {
                return lib;
            }
        }
        return null;
    }

    private LibEntry ResolveOrLoadLibrary(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string allowedRootsRaw = ExtractAllowedRoots(args);
        bool restricted = HasAllowedRoots(allowedRootsRaw);
        string libId = ArgString(args, "lib_id", "").Trim();
        if (libId.Length > 0)
        {
            LibEntry found = null;
            lock (_sync)
            {
                _libs.TryGetValue(libId, out found);
            }
            if (found == null)
            {
                SetErr(output, "handle_not_found", "lib_id not found: " + libId);
                return null;
            }
            if (restricted && !IsLibAllowedForRoots(found, allowedRootsRaw))
            {
                SetErr(output, "path_not_allowed", "library handle path outside allowed_roots: " + libId);
                return null;
            }
            return found;
        }
        string libName = ArgString(args, "library", "").Trim();
        if (libName.Length == 0)
        {
            SetErr(output, "invalid_argument", "lib_id or library is required");
            return null;
        }
        Dictionary<string, object> loadOut = new Dictionary<string, object>();
        HandleLoadLibrary(args, loadOut);
        if (ArgString(loadOut, "ok", "0") != "1")
        {
            CopyErr(loadOut, output);
            return null;
        }
        string resolvedId = ArgString(loadOut, "lib_id", "");
        lock (_sync)
        {
            LibEntry found;
            _libs.TryGetValue(resolvedId, out found);
            return found;
        }
    }

    // ==================== DynamicMethod + ILGenerator.EmitCalli ====================

    private void HandleCall(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        if (!IsDynamicCodeSupported())
        {
            SetErr(output, "dynamic_code_unsupported", "runtime does not support DynamicMethod/EmitCalli");
            return;
        }

        IntPtr fnPtr = IntPtr.Zero;
        string rawFnPtr = ArgString(args, "fn_ptr", "").Trim();
        if (rawFnPtr.Length > 0)
        {
            if (!TryParseIntPtr(rawFnPtr, out fnPtr) || fnPtr == IntPtr.Zero)
            {
                SetErr(output, "invalid_argument", "invalid fn_ptr: " + rawFnPtr);
                return;
            }
        }
        else
        {
            string symbol = ArgString(args, "symbol", "").Trim();
            if (symbol.Length == 0 || HasControlChar(symbol))
            {
                SetErr(output, "invalid_argument", "fn_ptr or (library/lib_id + symbol) is required");
                return;
            }
            LibEntry lib = ResolveOrLoadLibrary(args, output);
            if (lib == null) return;
            string expErr;
            fnPtr = NativeExport(lib.Handle, symbol, out expErr);
            if (fnPtr == IntPtr.Zero)
            {
                SetErr(output, "export_not_found", "symbol not found: " + symbol + (expErr.Length > 0 ? " (" + expErr + ")" : ""));
                return;
            }
        }

        string convStr = ArgString(args, "calling_conv", "").Trim().ToLowerInvariant();
        if (convStr.Length == 0) convStr = ArgString(args, "calling_convention", "cdecl").Trim().ToLowerInvariant();
        if (convStr.Length == 0) convStr = "cdecl";
        CallingConvention callConv;
        if (convStr == "cdecl")
        {
            callConv = CallingConvention.Cdecl;
        }
        else if (convStr == "stdcall")
        {
            bool isWinX86 = (Path.DirectorySeparatorChar == '\\') && (IntPtr.Size == 4);
            callConv = isWinX86 ? CallingConvention.StdCall : CallingConvention.Cdecl;
        }
        else
        {
            SetErr(output, "unsupported_signature", "unsupported calling_conv: " + convStr);
            return;
        }

        string retSpec = NormalizeTypeSpec(ArgString(args, "return_type", "intptr"));
        if (retSpec.Length == 0) retSpec = "intptr";
        Type nativeRetType;
        if (!TryMapReturnType(retSpec, out nativeRetType))
        {
            SetErr(output, "unsupported_signature", "unsupported return_type: " + retSpec);
            return;
        }

        List<object> argSpecs = ArgList(args, "args");
        if (argSpecs.Count > MaxArgs)
        {
            SetErr(output, "unsupported_signature", "argument count " + argSpecs.Count.ToString(CultureInfo.InvariantCulture) + " exceeds max " + MaxArgs.ToString(CultureInfo.InvariantCulture));
            return;
        }

        string[] paramTypeNames = new string[argSpecs.Count];
        Type[] nativeParamTypes = new Type[argSpecs.Count];
        object[] rawValues = new object[argSpecs.Count];
        for (int i = 0; i < argSpecs.Count; i++)
        {
            Dictionary<string, object> specMap = argSpecs[i] as Dictionary<string, object>;
            if (specMap == null)
            {
                SetErr(output, "invalid_argument", "args[" + i.ToString(CultureInfo.InvariantCulture) + "] must be an object {type, value}");
                return;
            }
            string typeSpec = NormalizeTypeSpec(ArgString(specMap, "type", ""));
            Type nativeType;
            if (!TryMapArgType(typeSpec, out nativeType))
            {
                SetErr(output, "unsupported_signature", "unsupported argument type at index " + i.ToString(CultureInfo.InvariantCulture) + ": " + typeSpec);
                return;
            }
            paramTypeNames[i] = typeSpec;
            nativeParamTypes[i] = nativeType;
            object valObj;
            specMap.TryGetValue("value", out valObj);
            rawValues[i] = valObj;
        }

        bool captureLastError = ArgBool(args, "capture_last_error", false);
        string sigKey = BuildSignatureKey(callConv, captureLastError, retSpec, paramTypeNames);

        object[] marshaledArgs = new object[argSpecs.Count];
        List<IntPtr> tempAllocs = new List<IntPtr>();
        long tempAllocBytes = 0L;
        try
        {
            for (int i = 0; i < argSpecs.Count; i++)
            {
                string errCode;
                string errMsg;
                object converted;
                if (!MarshalArgValue(paramTypeNames[i], rawValues[i], tempAllocs, ref tempAllocBytes, out converted, out errCode, out errMsg))
                {
                    SetErr(output, string.IsNullOrEmpty(errCode) ? "invalid_argument" : errCode, "arg[" + i.ToString(CultureInfo.InvariantCulture) + "]: " + errMsg);
                    return;
                }
                marshaledArgs[i] = converted;
            }

            object rawRet = null;
            int capturedErr = 0;
            if (captureLastError)
            {
                CalliInvokerWithError inv = GetOrBuildInvokerWithError(sigKey, callConv, nativeRetType, nativeParamTypes);
                if (inv == null)
                {
                    SetErr(output, "dynamic_code_unsupported", "failed to compile EmitCalli trampoline");
                    return;
                }
                rawRet = inv(fnPtr, marshaledArgs, out capturedErr);
                lock (_sync) { _lastCapturedError = capturedErr; }
            }
            else
            {
                CalliInvoker inv = GetOrBuildInvoker(sigKey, callConv, nativeRetType, nativeParamTypes);
                if (inv == null)
                {
                    SetErr(output, "dynamic_code_unsupported", "failed to compile EmitCalli trampoline");
                    return;
                }
                rawRet = inv(fnPtr, marshaledArgs);
            }

            output["ok"] = "1";
            output["fn_ptr"] = PtrHex(fnPtr);
            output["calling_conv"] = convStr;
            output["return_type"] = retSpec;
            output["result_type"] = retSpec;
            FormatReturnValue(retSpec, rawRet, output);
            if (captureLastError)
            {
                output["last_error"] = capturedErr;
            }
        }
        finally
        {
            for (int i = 0; i < tempAllocs.Count; i++)
            {
                if (tempAllocs[i] != IntPtr.Zero)
                {
                    try { Marshal.FreeHGlobal(tempAllocs[i]); } catch { }
                }
            }
        }
    }

    private static string BuildSignatureKey(CallingConvention conv, bool captureErr, string retSpec, string[] argSpecs)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append(conv == CallingConvention.StdCall ? "stdcall|" : "cdecl|");
        sb.Append(captureErr ? "err1|" : "err0|");
        sb.Append(retSpec);
        for (int i = 0; i < argSpecs.Length; i++)
        {
            sb.Append('|').Append(argSpecs[i]);
        }
        return sb.ToString();
    }

    private CalliInvoker GetOrBuildInvoker(string sigKey, CallingConvention conv, Type nativeRetType, Type[] nativeParamTypes)
    {
        lock (_sync)
        {
            CalliInvoker cached;
            if (_invokers.TryGetValue(sigKey, out cached)) return cached;
        }
        CalliInvoker compiled;
        try
        {
            DynamicMethod dm = BuildDynamicCalliMethod("Calli_" + sigKey.GetHashCode().ToString("x8", CultureInfo.InvariantCulture), false, conv, nativeRetType, nativeParamTypes);
            if (dm == null) return null;
            compiled = (CalliInvoker)dm.CreateDelegate(typeof(CalliInvoker));
        }
        catch
        {
            return null;
        }
        lock (_sync)
        {
            if (_invokers.Count >= MaxCachedInvokers) _invokers.Clear();
            _invokers[sigKey] = compiled;
        }
        return compiled;
    }

    private CalliInvokerWithError GetOrBuildInvokerWithError(string sigKey, CallingConvention conv, Type nativeRetType, Type[] nativeParamTypes)
    {
        lock (_sync)
        {
            CalliInvokerWithError cached;
            if (_invokersWithError.TryGetValue(sigKey, out cached)) return cached;
        }
        CalliInvokerWithError compiled;
        try
        {
            MethodInfo errMethod = GetCaptureLastErrorMethod();
            if (errMethod != null)
            {
                try { Marshal.Prelink(errMethod); } catch { }
            }
            DynamicMethod dm = BuildDynamicCalliMethod("CalliErr_" + sigKey.GetHashCode().ToString("x8", CultureInfo.InvariantCulture), true, conv, nativeRetType, nativeParamTypes);
            if (dm == null) return null;
            compiled = (CalliInvokerWithError)dm.CreateDelegate(typeof(CalliInvokerWithError));
        }
        catch
        {
            return null;
        }
        lock (_sync)
        {
            if (_invokersWithError.Count >= MaxCachedInvokers) _invokersWithError.Clear();
            _invokersWithError[sigKey] = compiled;
        }
        return compiled;
    }

    private static DynamicMethod BuildDynamicCalliMethod(
        string name,
        bool captureLastError,
        CallingConvention conv,
        Type nativeRetType,
        Type[] nativeParamTypes)
    {
        Type[] dmParams = captureLastError
            ? new Type[] { typeof(IntPtr), typeof(object[]), typeof(int).MakeByRefType() }
            : new Type[] { typeof(IntPtr), typeof(object[]) };
        DynamicMethod dm = new DynamicMethod(name, typeof(object), dmParams, typeof(NoOnePlugin).Module, true);
        ILGenerator il = dm.GetILGenerator();

        for (int i = 0; i < nativeParamTypes.Length; i++)
        {
            il.Emit(OpCodes.Ldarg_1);
            il.Emit(OpCodes.Ldc_I4, i);
            il.Emit(OpCodes.Ldelem_Ref);
            il.Emit(OpCodes.Unbox_Any, nativeParamTypes[i]);
        }
        il.Emit(OpCodes.Ldarg_0);
        il.EmitCalli(OpCodes.Calli, conv, nativeRetType, nativeParamTypes);

        if (captureLastError)
        {
            LocalBuilder retLocal = null;
            if (nativeRetType != typeof(void))
            {
                retLocal = il.DeclareLocal(nativeRetType);
                il.Emit(OpCodes.Stloc, retLocal);
            }
            il.Emit(OpCodes.Ldarg_2);
            EmitCaptureLastErrorIL(il);
            il.Emit(OpCodes.Stind_I4);
            if (retLocal != null)
            {
                il.Emit(OpCodes.Ldloc, retLocal);
            }
        }

        if (nativeRetType == typeof(void))
        {
            il.Emit(OpCodes.Ldnull);
        }
        else
        {
            il.Emit(OpCodes.Box, nativeRetType);
        }
        il.Emit(OpCodes.Ret);
        return dm;
    }

    private static MethodInfo GetCaptureLastErrorMethod()
    {
        if (Path.DirectorySeparatorChar == '\\')
        {
            return typeof(NoOnePlugin).GetMethod("Win32GetLastError", BindingFlags.Static | BindingFlags.NonPublic);
        }
        if (IsMacOS())
        {
            return typeof(NoOnePlugin).GetMethod("DarwinErrnoPtr", BindingFlags.Static | BindingFlags.NonPublic);
        }
        return typeof(NoOnePlugin).GetMethod("LinuxErrnoPtr", BindingFlags.Static | BindingFlags.NonPublic);
    }

    private static void EmitCaptureLastErrorIL(ILGenerator il)
    {
        MethodInfo errMethod = GetCaptureLastErrorMethod();
        il.Emit(OpCodes.Call, errMethod);
        if (Path.DirectorySeparatorChar != '\\')
        {
            il.Emit(OpCodes.Ldind_I4);
        }
    }

    private static string NormalizeTypeSpec(string raw)
    {
        string s = (raw ?? "").Trim().ToLowerInvariant();
        if (s == "i8" || s == "sbyte") return "int8";
        if (s == "u8" || s == "byte") return "uint8";
        if (s == "i16" || s == "short") return "int16";
        if (s == "u16" || s == "ushort") return "uint16";
        if (s == "i32" || s == "int") return "int32";
        if (s == "u32" || s == "uint") return "uint32";
        if (s == "i64" || s == "long") return "int64";
        if (s == "u64" || s == "ulong") return "uint64";
        if (s == "f32" || s == "single") return "float";
        if (s == "f64") return "double";
        if (s == "boolean") return "bool";
        if (s == "winbool") return "bool32";
        if (s == "wstring" || s == "utf16") return "wide_string";
        if (s == "ptr" || s == "intptr" || s == "void*") return "pointer";
        return s;
    }

    private static bool TryMapReturnType(string norm, out Type t)
    {
        t = null;
        if (norm == "void") { t = typeof(void); return true; }
        if (norm == "int8") { t = typeof(sbyte); return true; }
        if (norm == "uint8") { t = typeof(byte); return true; }
        if (norm == "int16") { t = typeof(short); return true; }
        if (norm == "uint16") { t = typeof(ushort); return true; }
        if (norm == "int32") { t = typeof(int); return true; }
        if (norm == "uint32") { t = typeof(uint); return true; }
        if (norm == "int64") { t = typeof(long); return true; }
        if (norm == "uint64") { t = typeof(ulong); return true; }
        if (norm == "float") { t = typeof(float); return true; }
        if (norm == "double") { t = typeof(double); return true; }
        if (norm == "bool") { t = typeof(byte); return true; }
        if (norm == "bool32") { t = typeof(int); return true; }
        if (norm == "cstring" || norm == "wide_string" || norm == "pointer") { t = typeof(IntPtr); return true; }
        return false;
    }

    private static bool TryMapArgType(string norm, out Type t)
    {
        t = null;
        if (norm == "int8") { t = typeof(sbyte); return true; }
        if (norm == "uint8") { t = typeof(byte); return true; }
        if (norm == "int16") { t = typeof(short); return true; }
        if (norm == "uint16") { t = typeof(ushort); return true; }
        if (norm == "int32") { t = typeof(int); return true; }
        if (norm == "uint32") { t = typeof(uint); return true; }
        if (norm == "int64") { t = typeof(long); return true; }
        if (norm == "uint64") { t = typeof(ulong); return true; }
        if (norm == "float") { t = typeof(float); return true; }
        if (norm == "double") { t = typeof(double); return true; }
        if (norm == "bool") { t = typeof(byte); return true; }
        if (norm == "bool32") { t = typeof(int); return true; }
        if (norm == "cstring" || norm == "wide_string" || norm == "bytes" || norm == "pointer") { t = typeof(IntPtr); return true; }
        return false;
    }

    private bool ReserveTempAlloc(long allocBytes, ref long tempAllocBytes, out string errCode, out string errMsg)
    {
        errCode = "";
        errMsg = "";
        if (allocBytes > MaxSingleAllocBytes)
        {
            errCode = "memory_quota_exceeded";
            errMsg = "temporary argument buffer exceeds 16 MiB single allocation limit";
            return false;
        }
        lock (_sync)
        {
            if (_totalAllocBytes + tempAllocBytes + allocBytes > MaxTotalAllocBytes)
            {
                errCode = "memory_quota_exceeded";
                errMsg = "temporary argument buffer exceeds 64 MiB total allocation quota";
                return false;
            }
        }
        tempAllocBytes += allocBytes;
        return true;
    }

    private bool MarshalArgValue(string norm, object rawVal, List<IntPtr> tempAllocs, ref long tempAllocBytes, out object converted, out string errCode, out string errMsg)
    {
        converted = null;
        errCode = "invalid_argument";
        errMsg = "";
        try
        {
            if (norm == "cstring")
            {
                if (rawVal == null) { converted = IntPtr.Zero; return true; }
                string text = rawVal is byte[] ? Encoding.UTF8.GetString((byte[])rawVal) : Convert.ToString(rawVal, CultureInfo.InvariantCulture);
                byte[] utf8 = Encoding.UTF8.GetBytes(text ?? "");
                long allocLen = (long)utf8.Length + 1L;
                if (!ReserveTempAlloc(allocLen, ref tempAllocBytes, out errCode, out errMsg)) return false;
                IntPtr ptr = Marshal.AllocHGlobal((int)allocLen);
                tempAllocs.Add(ptr);
                if (utf8.Length > 0) Marshal.Copy(utf8, 0, ptr, utf8.Length);
                Marshal.WriteByte(ptr, utf8.Length, 0);
                converted = ptr;
                return true;
            }
            if (norm == "wide_string")
            {
                if (rawVal == null) { converted = IntPtr.Zero; return true; }
                string text = rawVal is byte[] ? Encoding.UTF8.GetString((byte[])rawVal) : Convert.ToString(rawVal, CultureInfo.InvariantCulture);
                byte[] utf16 = Encoding.Unicode.GetBytes(text ?? "");
                long allocLen = (long)utf16.Length + 2L;
                if (!ReserveTempAlloc(allocLen, ref tempAllocBytes, out errCode, out errMsg)) return false;
                IntPtr ptr = Marshal.AllocHGlobal((int)allocLen);
                tempAllocs.Add(ptr);
                if (utf16.Length > 0) Marshal.Copy(utf16, 0, ptr, utf16.Length);
                Marshal.WriteInt16(ptr, utf16.Length, 0);
                converted = ptr;
                return true;
            }
            if (norm == "bytes")
            {
                if (rawVal == null) { converted = IntPtr.Zero; return true; }
                byte[] data = DecodeBytesObject(rawVal);
                if (data == null)
                {
                    errMsg = "bytes argument must be byte[], base64, or hex";
                    return false;
                }
                long allocLen = Math.Max(1L, (long)data.Length);
                if (!ReserveTempAlloc(allocLen, ref tempAllocBytes, out errCode, out errMsg)) return false;
                IntPtr ptr = Marshal.AllocHGlobal((int)allocLen);
                tempAllocs.Add(ptr);
                if (data.Length > 0) Marshal.Copy(data, 0, ptr, data.Length);
                else Marshal.WriteByte(ptr, 0);
                converted = ptr;
                return true;
            }
            if (norm == "pointer")
            {
                if (rawVal == null) { converted = IntPtr.Zero; return true; }
                if (rawVal is IntPtr) { converted = rawVal; return true; }
                string s = rawVal is byte[] ? Encoding.UTF8.GetString((byte[])rawVal) : Convert.ToString(rawVal, CultureInfo.InvariantCulture);
                s = (s ?? "").Trim();
                if (s.Length == 0 || s == "null") { converted = IntPtr.Zero; return true; }
                if (s.StartsWith("mem_", StringComparison.Ordinal))
                {
                    lock (_sync)
                    {
                        MemEntry mem;
                        if (_mems.TryGetValue(s, out mem))
                        {
                            converted = mem.Ptr;
                            return true;
                        }
                    }
                    errCode = "handle_not_found";
                    errMsg = "unknown mem_id: " + s;
                    return false;
                }
                IntPtr parsed;
                if (!TryParseIntPtr(s, out parsed))
                {
                    errMsg = "invalid pointer value: " + s;
                    return false;
                }
                converted = parsed;
                return true;
            }
            if (norm == "bool")
            {
                bool b = ConvertToBool(rawVal);
                converted = (byte)(b ? 1 : 0);
                return true;
            }
            if (norm == "bool32")
            {
                bool b = ConvertToBool(rawVal);
                converted = b ? 1 : 0;
                return true;
            }
            if (norm == "int8") { converted = Convert.ToSByte(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "uint8") { converted = Convert.ToByte(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "int16") { converted = Convert.ToInt16(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "uint16") { converted = Convert.ToUInt16(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "int32") { converted = Convert.ToInt32(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "uint32") { converted = Convert.ToUInt32(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "int64") { converted = Convert.ToInt64(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "uint64") { converted = Convert.ToUInt64(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "float") { converted = Convert.ToSingle(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            if (norm == "double") { converted = Convert.ToDouble(ScalarFromObj(rawVal), CultureInfo.InvariantCulture); return true; }
            errMsg = "unsupported type " + norm;
            return false;
        }
        catch (Exception ex)
        {
            errMsg = ex.Message;
            return false;
        }
    }

    private static object ScalarFromObj(object v)
    {
        if (v == null) return 0;
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return v;
    }

    private static void FormatReturnValue(string retSpec, object rawRet, Dictionary<string, object> output)
    {
        if (retSpec == "void" || rawRet == null)
        {
            output["result"] = null;
            return;
        }
        if (retSpec == "bool")
        {
            bool b = ((byte)rawRet) != 0;
            output["result"] = b;
            return;
        }
        if (retSpec == "bool32")
        {
            bool b = ((int)rawRet) != 0;
            output["result"] = b;
            return;
        }
        if (retSpec == "int8") { output["result"] = (int)(sbyte)rawRet; return; }
        if (retSpec == "uint8") { output["result"] = (int)(byte)rawRet; return; }
        if (retSpec == "int16") { output["result"] = (int)(short)rawRet; return; }
        if (retSpec == "uint16") { output["result"] = (int)(ushort)rawRet; return; }
        if (retSpec == "int32") { output["result"] = (int)rawRet; return; }
        if (retSpec == "uint32") { output["result"] = (long)(uint)rawRet; return; }
        if (retSpec == "int64") { output["result"] = (long)rawRet; return; }
        if (retSpec == "uint64") { output["result"] = ((ulong)rawRet).ToString(CultureInfo.InvariantCulture); return; }
        if (retSpec == "float") { output["result"] = ((float)rawRet).ToString("R", CultureInfo.InvariantCulture); return; }
        if (retSpec == "double") { output["result"] = ((double)rawRet).ToString("R", CultureInfo.InvariantCulture); return; }
        if (retSpec == "pointer")
        {
            IntPtr p = (IntPtr)rawRet;
            string hex = PtrHex(p);
            output["result"] = hex;
            output["address"] = hex;
            return;
        }
        if (retSpec == "cstring")
        {
            IntPtr p = (IntPtr)rawRet;
            output["result_ptr"] = PtrHex(p);
            output["result"] = p == IntPtr.Zero ? "" : ReadUtf8CString(p, MaxReadBytes);
            return;
        }
        if (retSpec == "wide_string")
        {
            IntPtr p = (IntPtr)rawRet;
            output["result_ptr"] = PtrHex(p);
            output["result"] = p == IntPtr.Zero ? "" : ReadUtf16String(p, MaxReadBytes);
            return;
        }
        output["result"] = Convert.ToString(rawRet, CultureInfo.InvariantCulture);
    }

    private static List<object> SupportedTypesList()
    {
        List<object> list = new List<object>();
        list.Add("void"); list.Add("int8"); list.Add("uint8"); list.Add("int16"); list.Add("uint16");
        list.Add("int32"); list.Add("uint32"); list.Add("int64"); list.Add("uint64");
        list.Add("float"); list.Add("double"); list.Add("bool"); list.Add("bool32");
        list.Add("cstring"); list.Add("wide_string"); list.Add("bytes"); list.Add("pointer");
        return list;
    }

    // ==================== Memory Operations ====================

    private void HandleAlloc(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        long reqSize = ArgLong(args, "size", -1);
        if (reqSize <= 0 || reqSize > MaxSingleAllocBytes)
        {
            SetErr(output, "invalid_argument", "alloc size must be between 1 and " + MaxSingleAllocBytes.ToString(CultureInfo.InvariantCulture) + " bytes");
            return;
        }
        int size = (int)reqSize;
        lock (_sync)
        {
            if (_totalAllocBytes + size > MaxTotalAllocBytes)
            {
                SetErr(output, "memory_quota_exceeded", "total active allocations exceed " + MaxTotalAllocBytes.ToString(CultureInfo.InvariantCulture) + " bytes");
                return;
            }
        }
        IntPtr ptr = Marshal.AllocHGlobal(size);
        ZeroMemory(ptr, size);
        MemEntry entry = new MemEntry();
        entry.MemId = "mem_" + RandomHex(6);
        entry.Ptr = ptr;
        entry.Size = size;
        entry.Label = ArgString(args, "label", "buffer");
        entry.AllocatedAtMs = NowMs();

        lock (_sync)
        {
            if (_totalAllocBytes + size > MaxTotalAllocBytes)
            {
                Marshal.FreeHGlobal(ptr);
                SetErr(output, "memory_quota_exceeded", "total active allocations exceed 64 MiB");
                return;
            }
            _mems[entry.MemId] = entry;
            _totalAllocBytes += size;
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
        }

        output["ok"] = "1";
        output["mem_id"] = entry.MemId;
        output["handle_id"] = entry.MemId;
        output["address"] = PtrHex(ptr);
        output["size"] = size;
    }

    private void HandleFree(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string memId = ArgString(args, "mem_id", ArgString(args, "handle_id", "")).Trim();
        if (memId.Length == 0)
        {
            SetErr(output, "invalid_argument", "mem_id or handle_id is required");
            return;
        }
        if (!FreeMemById(memId))
        {
            SetErr(output, "handle_not_found", "memory handle not found: " + memId);
            return;
        }
        output["ok"] = "1";
        output["freed"] = true;
        output["mem_id"] = memId;
        PopulateActiveCounts(output);
    }

    private bool FreeMemById(string memId)
    {
        MemEntry entry;
        lock (_sync)
        {
            if (!_mems.TryGetValue(memId, out entry)) return false;
            _mems.Remove(memId);
            _totalAllocBytes -= entry.Size;
            if (_totalAllocBytes < 0) _totalAllocBytes = 0;
        }
        if (entry.Ptr != IntPtr.Zero)
        {
            Marshal.FreeHGlobal(entry.Ptr);
        }
        return true;
    }

    private void HandleAllocString(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string value = ArgString(args, "value", "");
        bool wide = ArgBool(args, "wide", false);
        byte[] encoded = wide ? Encoding.Unicode.GetBytes(value) : Encoding.UTF8.GetBytes(value);
        int nulBytes = wide ? 2 : 1;
        long totalSizeLong = (long)encoded.Length + nulBytes;
        if (totalSizeLong > MaxSingleAllocBytes)
        {
            SetErr(output, "invalid_argument", "string allocation exceeds 16 MiB limit");
            return;
        }
        int totalSize = (int)totalSizeLong;
        lock (_sync)
        {
            if (_totalAllocBytes + totalSize > MaxTotalAllocBytes)
            {
                SetErr(output, "memory_quota_exceeded", "total active allocations exceed 64 MiB");
                return;
            }
        }
        IntPtr ptr = Marshal.AllocHGlobal(totalSize);
        if (encoded.Length > 0) Marshal.Copy(encoded, 0, ptr, encoded.Length);
        if (wide) Marshal.WriteInt16(ptr, encoded.Length, 0);
        else Marshal.WriteByte(ptr, encoded.Length, 0);

        MemEntry entry = new MemEntry();
        entry.MemId = "mem_" + RandomHex(6);
        entry.Ptr = ptr;
        entry.Size = totalSize;
        entry.Label = wide ? "wide_string" : "cstring";
        entry.Wide = wide;
        entry.AllocatedAtMs = NowMs();

        lock (_sync)
        {
            if (_totalAllocBytes + totalSize > MaxTotalAllocBytes)
            {
                Marshal.FreeHGlobal(ptr);
                SetErr(output, "memory_quota_exceeded", "total active allocations exceed 64 MiB");
                return;
            }
            _mems[entry.MemId] = entry;
            _totalAllocBytes += totalSize;
            output["active_libraries"] = _libs.Count;
            output["active_memories"] = _mems.Count;
            output["active_leases"] = _leases.Count;
        }

        output["ok"] = "1";
        output["mem_id"] = entry.MemId;
        output["handle_id"] = entry.MemId;
        output["address"] = PtrHex(ptr);
        output["size"] = totalSize;
        output["wide"] = wide;
    }

    private void HandleReadMemory(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        long lengthLong = ArgLong(args, "length", -1);
        if (lengthLong <= 0 || lengthLong > MaxReadBytes)
        {
            SetErr(output, "invalid_argument", "read_memory length must be between 1 and " + MaxReadBytes.ToString(CultureInfo.InvariantCulture));
            return;
        }
        int length = (int)lengthLong;
        long offset = ArgLong(args, "offset", 0);
        if (offset < 0)
        {
            SetErr(output, "invalid_argument", "offset must be non-negative");
            return;
        }

        IntPtr basePtr;
        MemEntry memEntry;
        if (!ResolveTargetMemory(args, output, out basePtr, out memEntry)) return;
        if (memEntry != null && offset + length > memEntry.Size)
        {
            SetErr(output, "out_of_bounds", "read range exceeds allocated memory size");
            return;
        }

        IntPtr targetPtr = new IntPtr(basePtr.ToInt64() + offset);
        byte[] buf = new byte[length];
        Marshal.Copy(targetPtr, buf, 0, length);

        output["ok"] = "1";
        output["address"] = PtrHex(targetPtr);
        output["length"] = length;
        output["data_b64"] = Convert.ToBase64String(buf);
        output["hex"] = HexEncode(buf);
    }

    private void HandleWriteMemory(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        byte[] data = ExtractWriteData(args);
        if (data == null || data.Length == 0)
        {
            SetErr(output, "invalid_argument", "data_b64, hex, or payload bytes required");
            return;
        }
        long offset = ArgLong(args, "offset", 0);
        if (offset < 0)
        {
            SetErr(output, "invalid_argument", "offset must be non-negative");
            return;
        }

        IntPtr basePtr;
        MemEntry memEntry;
        if (!ResolveTargetMemory(args, output, out basePtr, out memEntry)) return;
        if (memEntry != null && offset + data.Length > memEntry.Size)
        {
            SetErr(output, "out_of_bounds", "write range exceeds allocated memory size");
            return;
        }

        IntPtr targetPtr = new IntPtr(basePtr.ToInt64() + offset);
        Marshal.Copy(data, 0, targetPtr, data.Length);

        output["ok"] = "1";
        output["address"] = PtrHex(targetPtr);
        output["written"] = data.Length;
    }

    private void HandleReadString(Dictionary<string, object> args, Dictionary<string, object> output, bool forceCString)
    {
        long offset = ArgLong(args, "offset", 0);
        if (offset < 0)
        {
            SetErr(output, "invalid_argument", "offset must be non-negative");
            return;
        }
        IntPtr basePtr;
        MemEntry memEntry;
        if (!ResolveTargetMemory(args, output, out basePtr, out memEntry)) return;

        bool wide = forceCString ? false : ArgBool(args, "wide", memEntry != null ? memEntry.Wide : false);
        int maxScan = MaxReadBytes;
        if (memEntry != null)
        {
            if (offset >= memEntry.Size)
            {
                SetErr(output, "out_of_bounds", "offset exceeds allocated memory size");
                return;
            }
            long rem = memEntry.Size - offset;
            if (rem < maxScan) maxScan = (int)rem;
        }

        IntPtr targetPtr = new IntPtr(basePtr.ToInt64() + offset);
        string text = wide ? ReadUtf16String(targetPtr, maxScan) : ReadUtf8CString(targetPtr, maxScan);
        output["ok"] = "1";
        output["address"] = PtrHex(targetPtr);
        output["wide"] = wide;
        output["value"] = text;
        output["length"] = text.Length;
    }

    private void HandleWriteString(Dictionary<string, object> args, Dictionary<string, object> output, bool forceCString)
    {
        long offset = ArgLong(args, "offset", 0);
        if (offset < 0)
        {
            SetErr(output, "invalid_argument", "offset must be non-negative");
            return;
        }
        IntPtr basePtr;
        MemEntry memEntry;
        if (!ResolveTargetMemory(args, output, out basePtr, out memEntry)) return;

        bool wide = forceCString ? false : ArgBool(args, "wide", memEntry != null ? memEntry.Wide : false);
        string value = ArgString(args, "value", "");
        byte[] encoded = wide ? Encoding.Unicode.GetBytes(value) : Encoding.UTF8.GetBytes(value);
        int nulBytes = wide ? 2 : 1;
        long totalNeeded = offset + encoded.Length + nulBytes;
        if (memEntry != null && totalNeeded > memEntry.Size)
        {
            SetErr(output, "out_of_bounds", "write_string exceeds allocated memory size");
            return;
        }

        IntPtr targetPtr = new IntPtr(basePtr.ToInt64() + offset);
        if (encoded.Length > 0) Marshal.Copy(encoded, 0, targetPtr, encoded.Length);
        if (wide) Marshal.WriteInt16(targetPtr, encoded.Length, 0);
        else Marshal.WriteByte(targetPtr, encoded.Length, 0);

        output["ok"] = "1";
        output["address"] = PtrHex(targetPtr);
        output["wide"] = wide;
        output["written"] = encoded.Length + nulBytes;
    }

    private void HandleGetLastError(Dictionary<string, object> output)
    {
        int captured;
        lock (_sync) { captured = _lastCapturedError; }
        int current = ReadNativeLastError();
        output["ok"] = "1";
        output["last_error"] = captured;
        output["native_last_error"] = current;
    }

    private bool ResolveTargetMemory(Dictionary<string, object> args, Dictionary<string, object> output, out IntPtr ptr, out MemEntry memEntry)
    {
        ptr = IntPtr.Zero;
        memEntry = null;
        string memId = ArgString(args, "mem_id", ArgString(args, "handle_id", "")).Trim();
        if (memId.Length > 0)
        {
            lock (_sync)
            {
                if (_mems.TryGetValue(memId, out memEntry))
                {
                    ptr = memEntry.Ptr;
                    return true;
                }
            }
            SetErr(output, "handle_not_found", "memory handle not found: " + memId);
            return false;
        }
        string rawAddr = ArgString(args, "address", "").Trim();
        if (rawAddr.Length == 0 || !TryParseIntPtr(rawAddr, out ptr) || ptr == IntPtr.Zero)
        {
            SetErr(output, "invalid_argument", "valid mem_id or non-zero address is required");
            return false;
        }
        return true;
    }

    // ==================== Platform Native Loader & Last Error ====================

    private IntPtr NativeLoad(string pathOrName, bool system32Only, out string err)
    {
        err = "";
        if (Path.DirectorySeparatorChar == '\\' && system32Only)
        {
            IntPtr wh = LoadLibraryExW(pathOrName, IntPtr.Zero, LoadLibrarySearchSystem32);
            if (wh == IntPtr.Zero) err = "Win32 error " + Win32GetLastError().ToString(CultureInfo.InvariantCulture);
            return wh;
        }
#if NET8_MODERN
        try
        {
            return NativeLibrary.Load(pathOrName);
        }
        catch (Exception ex)
        {
            err = ex.Message;
            return IntPtr.Zero;
        }
#else
        if (Path.DirectorySeparatorChar == '\\')
        {
            IntPtr h = LoadLibraryW(pathOrName);
            if (h == IntPtr.Zero) err = "Win32 error " + Win32GetLastError().ToString(CultureInfo.InvariantCulture);
            return h;
        }
        IntPtr uh = PosixDlopen(pathOrName, out err);
        return uh;
#endif
    }

    private IntPtr NativeExport(IntPtr handle, string symbol, out string err)
    {
        err = "";
#if NET8_MODERN
        IntPtr ptr;
        if (NativeLibrary.TryGetExport(handle, symbol, out ptr)) return ptr;
        err = "export not found";
        return IntPtr.Zero;
#else
        if (Path.DirectorySeparatorChar == '\\')
        {
            IntPtr p = GetProcAddress(handle, symbol);
            if (p == IntPtr.Zero) err = "Win32 error " + Win32GetLastError().ToString(CultureInfo.InvariantCulture);
            return p;
        }
        return PosixDlsym(handle, symbol, out err);
#endif
    }

    private void NativeFree(IntPtr handle)
    {
#if NET8_MODERN
        try { NativeLibrary.Free(handle); } catch { }
#else
        if (Path.DirectorySeparatorChar == '\\')
        {
            try { FreeLibrary(handle); } catch { }
        }
        else
        {
            try { PosixDlclose(handle); } catch { }
        }
#endif
    }

    private IntPtr PosixDlopen(string filename, out string err)
    {
        err = "";
        int b = EnsurePosixDlBackend();
        IntPtr h = IntPtr.Zero;
        if (b == 1) h = DarwinDlopen(filename, RtldNow);
        else if (b == 2) h = LibDlOpen(filename, RtldNow);
        else if (b == 3) h = LibDl2Open(filename, RtldNow);
        else if (b == 4) h = LibcDlopen(filename, RtldNow);
        if (h == IntPtr.Zero) err = ReadDlError(b);
        return h;
    }

    private IntPtr PosixDlsym(IntPtr handle, string symbol, out string err)
    {
        err = "";
        int b = EnsurePosixDlBackend();
        IntPtr p = IntPtr.Zero;
        if (b == 1) p = DarwinDlsym(handle, symbol);
        else if (b == 2) p = LibDlSym(handle, symbol);
        else if (b == 3) p = LibDl2Sym(handle, symbol);
        else if (b == 4) p = LibcDlsym(handle, symbol);
        if (p == IntPtr.Zero) err = ReadDlError(b);
        return p;
    }

    private void PosixDlclose(IntPtr handle)
    {
        int b = EnsurePosixDlBackend();
        if (b == 1) DarwinDlclose(handle);
        else if (b == 2) LibDlClose(handle);
        else if (b == 3) LibDl2Close(handle);
        else if (b == 4) LibcDlclose(handle);
    }

    private int EnsurePosixDlBackend()
    {
        if (_dlBackend != 0) return _dlBackend;
        if (IsMacOS())
        {
            _dlBackend = 1;
            return _dlBackend;
        }
        try { LibDlError(); _dlBackend = 2; return _dlBackend; } catch { }
        try { LibDl2Error(); _dlBackend = 3; return _dlBackend; } catch { }
        try { LibcDlerror(); _dlBackend = 4; return _dlBackend; } catch { }
        _dlBackend = 2;
        return _dlBackend;
    }

    private static string ReadDlError(int backend)
    {
        try
        {
            IntPtr p = IntPtr.Zero;
            if (backend == 1) p = DarwinDlerror();
            else if (backend == 2) p = LibDlError();
            else if (backend == 3) p = LibDl2Error();
            else if (backend == 4) p = LibcDlerror();
            return p != IntPtr.Zero ? (Marshal.PtrToStringAnsi(p) ?? "") : "";
        }
        catch
        {
            return "";
        }
    }

    private static int ReadNativeLastError()
    {
        try
        {
            if (Path.DirectorySeparatorChar == '\\') return Win32GetLastError();
            if (IsMacOS())
            {
                IntPtr p = DarwinErrnoPtr();
                return p != IntPtr.Zero ? Marshal.ReadInt32(p) : 0;
            }
            IntPtr lp = LinuxErrnoPtr();
            return lp != IntPtr.Zero ? Marshal.ReadInt32(lp) : 0;
        }
        catch
        {
            return 0;
        }
    }

    private static bool IsDynamicCodeSupported()
    {
        int cached = _dynamicCodeSupportedCache;
        if (cached >= 0) return cached == 1;
        bool supported = ProbeDynamicCodeSupported();
        _dynamicCodeSupportedCache = supported ? 1 : 0;
        return supported;
    }

    private static bool ProbeDynamicCodeSupported()
    {
#if NET8_MODERN
        try
        {
            Type rf = typeof(System.Runtime.CompilerServices.RuntimeFeature);
            PropertyInfo prop = rf.GetProperty("IsDynamicCodeSupported", BindingFlags.Public | BindingFlags.Static);
            if (prop != null)
            {
                object v = prop.GetValue(null, null);
                if (v is bool && !(bool)v) return false;
            }
        }
        catch { }
#endif
        try
        {
            DynamicMethod probe = new DynamicMethod("ProbeDyn", typeof(int), new Type[0], typeof(NoOnePlugin).Module, true);
            ILGenerator il = probe.GetILGenerator();
            il.Emit(OpCodes.Ldc_I4_1);
            il.Emit(OpCodes.Ret);
            probe.Invoke(null, null);
            return true;
        }
        catch
        {
            return false;
        }
    }

    // ==================== Canonical Path & Allowed Roots ====================

    private static bool HasPathSyntax(string s)
    {
        return s.IndexOf('/') >= 0 || s.IndexOf('\\') >= 0 || s.IndexOf(':') >= 0 || s.IndexOf("..", StringComparison.Ordinal) >= 0;
    }

    private static string ExtractAllowedRoots(Dictionary<string, object> args)
    {
        if (args == null) return "";
        object v;
        if (!args.TryGetValue("allowed_roots", out v) || v == null) return "";
        List<object> list = v as List<object>;
        if (list != null)
        {
            StringBuilder sb = new StringBuilder();
            for (int i = 0; i < list.Count; i++)
            {
                object item = list[i];
                if (item == null) continue;
                if (sb.Length > 0) sb.Append('\n');
                sb.Append(item is byte[] ? Encoding.UTF8.GetString((byte[])item) : Convert.ToString(item, CultureInfo.InvariantCulture));
            }
            return sb.ToString();
        }
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static List<string> SplitAllowedRoots(string allowedRootsRaw)
    {
        return DotNetExecCommon.SplitAllowedRoots(allowedRootsRaw);
    }

    private static bool HasAllowedRoots(string allowedRootsRaw)
    {
        return DotNetExecCommon.HasAllowedRoots(allowedRootsRaw);
    }

    private static bool HasControlChar(string s)
    {
        return DotNetExecCommon.HasControlChar(s);
    }

    private static bool IsExplicitAbsolutePath(string p)
    {
        return DotNetExecCommon.IsExplicitAbsolutePath(p);
    }

    private static string CanonicalizePath(string rawPath)
    {
        return DotNetExecCommon.CanonicalizePath(rawPath);
    }

    private static string TrimTrailingPathSep(string p)
    {
        return DotNetExecCommon.TrimTrailingPathSep(p);
    }

    private static bool PathWithinRoot(string canonTarget, string canonRoot)
    {
        return DotNetExecCommon.PathWithinRoot(canonTarget, canonRoot);
    }

    private static string CanonicalizeWithinAllowedRoots(string rawPath, string allowedRootsRaw)
    {
        return DotNetExecCommon.CanonicalizeWithinAllowedRoots(rawPath, allowedRootsRaw);
    }

    // ==================== Utilities ====================

    private static void ZeroMemory(IntPtr ptr, int size)
    {
        byte[] zeros = new byte[Math.Min(size, 4096)];
        int off = 0;
        while (off < size)
        {
            int chunk = Math.Min(zeros.Length, size - off);
            Marshal.Copy(zeros, 0, new IntPtr(ptr.ToInt64() + off), chunk);
            off += chunk;
        }
    }

    private static string ReadUtf8CString(IntPtr ptr, int maxBytes)
    {
        if (ptr == IntPtr.Zero || maxBytes <= 0) return "";
        int len = 0;
        while (len < maxBytes && Marshal.ReadByte(ptr, len) != 0) len++;
        if (len == 0) return "";
        byte[] buf = new byte[len];
        Marshal.Copy(ptr, buf, 0, len);
        return Encoding.UTF8.GetString(buf);
    }

    private static string ReadUtf16String(IntPtr ptr, int maxBytes)
    {
        if (ptr == IntPtr.Zero || maxBytes < 2) return "";
        MemoryStream ms = new MemoryStream();
        int off = 0;
        while (off + 1 < maxBytes)
        {
            byte b0 = Marshal.ReadByte(ptr, off);
            byte b1 = Marshal.ReadByte(ptr, off + 1);
            if (b0 == 0 && b1 == 0) break;
            ms.WriteByte(b0);
            ms.WriteByte(b1);
            off += 2;
        }
        return Encoding.Unicode.GetString(ms.ToArray());
    }

    private static bool TryParseIntPtr(string raw, out IntPtr ptr)
    {
        ptr = IntPtr.Zero;
        if (string.IsNullOrEmpty(raw)) return false;
        string s = raw.Trim();
        if (s.StartsWith("0x", StringComparison.OrdinalIgnoreCase))
        {
            ulong u;
            if (!ulong.TryParse(s.Substring(2), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out u)) return false;
            ptr = new IntPtr(unchecked((long)u));
            return true;
        }
        long v;
        if (!long.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) return false;
        ptr = new IntPtr(v);
        return true;
    }

    private static string PtrHex(IntPtr p)
    {
        if (IntPtr.Size == 8) return "0x" + p.ToInt64().ToString("x", CultureInfo.InvariantCulture);
        return "0x" + unchecked((uint)p.ToInt32()).ToString("x", CultureInfo.InvariantCulture);
    }

    private static byte[] ExtractWriteData(Dictionary<string, object> args)
    {
        byte[] raw = ArgBytes(args, "payload");
        if (raw != null && raw.Length > 0) return raw;
        string b64 = ArgString(args, "data_b64", "").Trim();
        if (b64.Length > 0)
        {
            try { return Convert.FromBase64String(b64); } catch { return null; }
        }
        string hex = ArgString(args, "hex", "").Trim();
        if (hex.Length > 0) return DecodeHex(hex);
        return null;
    }

    private static byte[] DecodeBytesObject(object raw)
    {
        if (raw == null) return null;
        if (raw is byte[]) return (byte[])raw;
        string s = Convert.ToString(raw, CultureInfo.InvariantCulture) ?? "";
        s = s.Trim();
        if (s.Length == 0) return new byte[0];
        if (s.StartsWith("hex:", StringComparison.OrdinalIgnoreCase)) return DecodeHex(s.Substring(4));
        if (s.StartsWith("b64:", StringComparison.OrdinalIgnoreCase))
        {
            try { return Convert.FromBase64String(s.Substring(4)); } catch { return null; }
        }
        if (s.StartsWith("0x", StringComparison.OrdinalIgnoreCase)) return DecodeHex(s.Substring(2));
        try { return Convert.FromBase64String(s); }
        catch
        {
            return null;
        }
    }

    private static byte[] DecodeHex(string hex)
    {
        if (string.IsNullOrEmpty(hex)) return null;
        string clean = hex.Trim();
        if (clean.StartsWith("0x", StringComparison.OrdinalIgnoreCase)) clean = clean.Substring(2);
        if (clean.Length % 2 != 0) return null;
        byte[] outBytes = new byte[clean.Length / 2];
        for (int i = 0; i < outBytes.Length; i++)
        {
            byte b;
            if (!byte.TryParse(clean.Substring(i * 2, 2), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out b)) return null;
            outBytes[i] = b;
        }
        return outBytes;
    }

    private static bool IsMacOS()
    {
        if (Path.DirectorySeparatorChar == '\\') return false;
#if NET8_MODERN
        return RuntimeInformation.IsOSPlatform(OSPlatform.OSX);
#else
        try { return File.Exists("/System/Library/CoreServices/SystemVersion.plist"); }
        catch { return false; }
#endif
    }

    private static string DetectOsDescription()
    {
#if NET8_MODERN
        string desc = RuntimeInformation.OSDescription;
        if (RuntimeInformation.IsOSPlatform(OSPlatform.Windows)) return desc;
        if (RuntimeInformation.IsOSPlatform(OSPlatform.OSX)) return "Darwin " + desc;
        if (RuntimeInformation.IsOSPlatform(OSPlatform.Linux)) return "Linux " + desc;
        return desc;
#else
        string v = Environment.OSVersion.Version.ToString();
        if (Path.DirectorySeparatorChar == '\\') return "Windows " + v;
        try
        {
            if (File.Exists("/proc/sys/kernel/ostype") && File.ReadAllText("/proc/sys/kernel/ostype").IndexOf("Linux", StringComparison.OrdinalIgnoreCase) >= 0)
                return "Linux " + v;
        }
        catch { }
        try
        {
            if (File.Exists("/System/Library/CoreServices/SystemVersion.plist")) return "Darwin " + v;
        }
        catch { }
        return Environment.OSVersion.ToString();
#endif
    }

    private static string DetectProcessArch()
    {
#if NET8_MODERN
        Architecture pa = RuntimeInformation.ProcessArchitecture;
        if (pa == Architecture.X64) return "amd64";
        if (pa == Architecture.X86) return "x86";
        if (pa == Architecture.Arm64) return "arm64";
        return pa.ToString().ToLowerInvariant();
#else
        try
        {
            Type ri = Type.GetType("System.Runtime.InteropServices.RuntimeInformation")
                ?? Type.GetType("System.Runtime.InteropServices.RuntimeInformation, System.Runtime.InteropServices.RuntimeInformation");
            if (ri != null)
            {
                PropertyInfo p = ri.GetProperty("ProcessArchitecture");
                if (p != null)
                {
                    string a = Convert.ToString(p.GetValue(null, null), CultureInfo.InvariantCulture);
                    if (a == "X64") return "amd64";
                    if (a == "X86") return "x86";
                    if (a == "Arm64") return "arm64";
                    if (!string.IsNullOrEmpty(a)) return a.ToLowerInvariant();
                }
            }
        }
        catch { }
        return IntPtr.Size == 8 ? "amd64" : "x86";
#endif
    }

    private static long NowMs()
    {
        return (DateTime.UtcNow.Ticks - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc).Ticks) / TimeSpan.TicksPerMillisecond;
    }

    private static string RandomHex(int byteLen)
    {
        return DotNetExecCommon.RandomHex(byteLen);
    }

    private static string HexEncode(byte[] b)
    {
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static string ArgString(Dictionary<string, object> args, string key, string def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? def;
    }

    private static bool ArgBool(Dictionary<string, object> args, string key, bool def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        return ConvertToBool(v);
    }

    private static bool ConvertToBool(object v)
    {
        if (v == null) return false;
        if (v is bool) return (bool)v;
        if (v is byte[])
        {
            string s = Encoding.UTF8.GetString((byte[])v).Trim();
            return s == "1" || string.Equals(s, "true", StringComparison.OrdinalIgnoreCase);
        }
        if (v is string)
        {
            string s = ((string)v).Trim();
            return s == "1" || string.Equals(s, "true", StringComparison.OrdinalIgnoreCase);
        }
        try { return Convert.ToInt64(v, CultureInfo.InvariantCulture) != 0; }
        catch { return false; }
    }

    private static long ArgLong(Dictionary<string, object> args, string key, long def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is byte[])
        {
            long p;
            return long.TryParse(Encoding.UTF8.GetString((byte[])v).Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out p) ? p : def;
        }
        if (v is string)
        {
            long p;
            return long.TryParse(((string)v).Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out p) ? p : def;
        }
        try { return Convert.ToInt64(v, CultureInfo.InvariantCulture); }
        catch { return def; }
    }

    private static byte[] ArgBytes(Dictionary<string, object> args, string key)
    {
        if (args == null) return null;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return null;
        if (v is byte[]) return (byte[])v;
        if (v is string) return Encoding.UTF8.GetBytes((string)v);
        return null;
    }

    private static List<object> ArgList(Dictionary<string, object> args, string key)
    {
        List<object> result = new List<object>();
        if (args == null) return result;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return result;
        List<object> list = v as List<object>;
        if (list != null) return list;
        object[] arr = v as object[];
        if (arr != null)
        {
            for (int i = 0; i < arr.Length; i++) result.Add(arr[i]);
            return result;
        }
        IEnumerable en = v as IEnumerable;
        if (en != null && !(v is string) && !(v is byte[]))
        {
            foreach (object item in en) result.Add(item);
        }
        return result;
    }

    private static void SetErr(Dictionary<string, object> output, string code, string msg)
    {
        output["ok"] = "0";
        output["error_code"] = code;
        output["error_message"] = string.IsNullOrEmpty(msg) ? code : msg;
    }

    private static void CopyErr(Dictionary<string, object> src, Dictionary<string, object> dst)
    {
        dst["ok"] = "0";
        dst["error_code"] = ArgString(src, "error_code", "interop_error");
        dst["error_message"] = ArgString(src, "error_message", "interop error");
    }
}
