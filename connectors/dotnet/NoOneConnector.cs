using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;

public sealed class NoOneConnector
{
    private static readonly string AllowedEnvNames = "APP_ENV\0HOSTNAME\0OS\0PATH\0HOME\0USER\0LANG\0TEMP\0TMP\0COMPUTERNAME\0PROCESSOR_ARCHITECTURE";
    private static readonly DateTime UnixEpoch = new DateTime(1970, 1, 1);
    private const int HeaderSize = 56;
    private const int TagSize = 16;
    private const int MinFrameSize = 72;
    private const byte ProtocolVer = 2;
    private const byte ModeUnaryRPC = 0;
    private const byte ModeHandshake = 1;
    private const byte ModeKeepalive = 7;
    private const byte FlagResponse = 1;
    private const byte FlagError = 16;
    private const int MaxPayloadBytes = 262144;
    private const int MaxCachedPlugins = 16;
    private const int MaxCacheBytes = 2097152;
    private const int CapabilityReactive = 1;
    private const int CapabilityWebSocket = 2;
    private const int CapabilityHTTPDuplex = 4;
    private const int CapabilityWebForms = 8;
    private const int CapabilityASMX = 16;
    private const int MaxNTLVDepth = 16;
    private const int MaxNTLVElements = 16384;
    private const int ReplaySlots = 256;

    private static readonly Type AlcType = DetectAssemblyLoadContext();
    private static readonly MethodInfo AlcLoadFromStream = AlcType != null ? AlcType.GetMethod("LoadFromStream", new Type[] { typeof(Stream) }) : null;
    private static readonly MethodInfo AlcUnload = AlcType != null ? AlcType.GetMethod("Unload", Type.EmptyTypes) : null;
    private static int AlcSeq;

    private sealed class PluginEntry
    {
        public string Id;
        public string Version;
        public object Instance;
        public object LoadContext;
        public int SizeBytes;
        public string Sha256Hex;
        public long Hits;
        public LinkedListNode<string> LruNode;
    }

    private readonly byte[] _siteBaseId;
    private readonly byte[] _endpointId;
    private readonly string _bootInstanceId;
    private readonly byte[] _magic;
    private readonly byte[] _c2eEnc;
    private readonly byte[] _c2eMac;
    private readonly byte[] _e2cEnc;
    private readonly byte[] _e2cMac;
    private readonly RandomNumberGenerator _rng;
    private readonly string[] _replaySlots = new string[ReplaySlots];
    private readonly object _replayLock = new object();
    private int _replayPos;
    private readonly object _cacheLock = new object();
    private readonly Dictionary<string, PluginEntry> _cache = new Dictionary<string, PluginEntry>();
    private readonly LinkedList<string> _lru = new LinkedList<string>();
    private int _cacheBytes;
    private readonly int _runtimeFlags;
    private readonly object _hostHook;
    private readonly object _transportLock = new object();
    private volatile object _muxEngine;
    private object _muxAlc;

    public NoOneConnector(byte[] psk) : this(psk, DefaultSiteBaseId(psk), 0, null) { }

    public NoOneConnector(byte[] psk, byte[] siteBaseId, int flags) : this(psk, siteBaseId, flags, null) { }

    public NoOneConnector(byte[] psk, byte[] siteBaseId, int flags, object hostHook)
    {
        if (psk == null || psk.Length != 32) throw new ArgumentException("PSK must be 32 bytes.", "psk");
        if (siteBaseId == null || siteBaseId.Length == 0) siteBaseId = DefaultSiteBaseId(psk);
        if (siteBaseId.Length != 12) throw new ArgumentException("SiteBaseID must be 12 bytes.", "siteBaseId");
        _siteBaseId = (byte[])siteBaseId.Clone();
        byte[] prk = HmacSha256(siteBaseId, psk, 0, psk.Length);
        byte[][] keys = new byte[5][];
        string[] labels = new string[] { "magic", "c2e/enc", "c2e/mac", "e2c/enc", "e2c/mac" };
        for (int i = 0; i < labels.Length; i++) keys[i] = HmacSha256(prk, Encoding.ASCII.GetBytes("nnep2/" + labels[i] + "\u0001"), 0, 7 + labels[i].Length);
        _magic = Slice(keys[0], 0, 2);
        _c2eEnc = keys[1];
        _c2eMac = keys[2];
        _e2cEnc = keys[3];
        _e2cMac = keys[4];
        _rng = RandomNumberGenerator.Create();
        _endpointId = new byte[16];
        Buffer.BlockCopy(siteBaseId, 0, _endpointId, 0, 12);
        byte[] rnd = new byte[12];
        _rng.GetBytes(rnd);
        Buffer.BlockCopy(rnd, 0, _endpointId, 12, 4);
        _bootInstanceId = HexEncode(Slice(rnd, 4, 8));
        _runtimeFlags = flags;
        _hostHook = hostHook;
    }

    private static Type DetectAssemblyLoadContext()
    {
        try
        {
            Type t = Type.GetType("System.Runtime.Loader.AssemblyLoadContext") ?? Type.GetType("System.Runtime.Loader.AssemblyLoadContext, System.Runtime.Loader");
            if (t != null && t.GetConstructor(new Type[] { typeof(string), typeof(bool) }) != null) return t;
        }
        catch { }
        return null;
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 2) return false;
        string action = ctx[0] as string;
        if (action == null)
        {
            byte[][] holder = ctx[1] as byte[][];
            byte[] wire = ctx[0] as byte[];
            if (wire == null || holder == null || holder.Length < 1) return false;
            int now = ctx.Length > 2 && ctx[2] is int ? (int)ctx[2] : CurrentUnixSec();
            return InvokeFrame(wire, holder, now);
        }
        if (action == "frame" && ctx.Length >= 4)
        {
            return InvokeFrame(ctx[1] as byte[], ctx[2] as byte[][], ctx[3] is int ? (int)ctx[3] : CurrentUnixSec());
        }
        if (action == "mux_open" || action == "mux_feed" || action == "mux_close")
        {
            if (action == "mux_close" && _muxEngine == null && ctx.Length >= 2 && ctx[1] is string) return false;
            object mux = _muxEngine;
            return mux != null && mux.Equals(ctx);
        }
        if (action == "_pack" && ctx.Length == 8 && ctx[1] is int && ctx[2] is int && ctx[3] is uint && HasLength(ctx[7], 1))
        {
            ((byte[][])ctx[7])[0] = PackFrame((int)ctx[1], (int)ctx[2], (uint)ctx[3], ctx[4] as byte[], ctx[6] as byte[], ctx[5] as byte[]);
            return ((byte[][])ctx[7])[0] != null;
        }
        if (action == "_unpack") return HandleCorePack(ctx);
        if (action == "_handle_stream0" && ctx.Length == 6 && ctx[1] is int && HasLength(ctx[5], 1))
        {
            ((byte[][])ctx[5])[0] = HandleDecodedFrame((int)ctx[1], 0, ctx[2] as byte[], ctx[3] as byte[]);
            return ((byte[][])ctx[5])[0] != null;
        }
        if ((action == "_encode_ntlv" || action == "_decode_ntlv") && ctx.Length == 3 && HasLength(ctx[2], 1))
        {
            if (action == "_encode_ntlv") ((object[])ctx[2])[0] = EncodeMap(ctx[1] as Dictionary<string, object>);
            else ((object[])ctx[2])[0] = DecodeMap(ctx[1] as byte[]);
            return ((object[])ctx[2])[0] != null;
        }
        if (action == "_get_stream_plugin") return HandleCoreQuery(ctx);
        if (action == "_file_read" && ctx.Length == 3 && HasLength(ctx[2], 1))
        {
            ((object[])ctx[2])[0] = HandleFileAPI("fs.stat_read", ctx[1] as Dictionary<string, object>);
            return ((object[])ctx[2])[0] != null;
        }
        if (action == "_is_allowed_file") return IsAllowedPath(ctx[1] as string, ctx[2] as string);
        if (action == "_random" && ctx.Length == 2 && ctx[1] is byte[]) { _rng.GetBytes((byte[])ctx[1]); return true; }
        return false;
    }

    private bool InvokeFrame(byte[] wire, byte[][] holder, int now)
    {
        if (wire == null || holder == null || holder.Length < 1) return false;
        holder[0] = HandleInboundFrame(wire, now);
        return holder[0] != null;
    }

    public override int GetHashCode() { return (_magic[0] << 8) | _magic[1]; }
    private static int CurrentUnixSec() { return (int)(DateTime.UtcNow - UnixEpoch).TotalSeconds; }

    public byte[] HandleInboundFrame(byte[] wire, int nowUnixSec)
    {
        byte[] plain;
        int mode;
        int flags;
        uint streamId;
        byte[] trace;
        byte[] nonce;
        if (!UnpackFrame(wire, nowUnixSec == 0 ? CurrentUnixSec() : nowUnixSec, false, out plain, out mode, out flags, out streamId, out trace, out nonce)) return null;
        if (streamId != 0 || (mode != ModeUnaryRPC && mode != ModeHandshake && mode != ModeKeepalive)) return null;
        return HandleDecodedFrame(mode, flags, plain, trace);
    }

    private byte[] HandleDecodedFrame(int mode, int flags, byte[] plain, byte[] trace)
    {
        if (mode == ModeKeepalive) return PackResponse(mode, flags | FlagResponse, 0, trace, new byte[0]);
        Dictionary<string, object> req = DecodeMap(plain);
        if (req == null) return null;
        Dictionary<string, object> resp;
        try
        {
            resp = mode == ModeHandshake ? Handshake(req) : Dispatch(req);
        }
        catch (Exception ex)
        {
            resp = Error("dispatch_failed", DescribeError(ex));
        }
        resp["boot_instance_id"] = _bootInstanceId;
        int outFlags = FlagResponse;
        if (GetString(resp, "status") == "error") outFlags |= FlagError;
        return PackResponse(mode, outFlags, 0, trace, EncodeMap(resp));
    }

    private bool UnpackFrame(byte[] wire, int now, bool response, out byte[] plain, out int mode, out int flags, out uint streamId, out byte[] trace, out byte[] nonce)
    {
        plain = null; mode = 0; flags = 0; streamId = 0; trace = null; nonce = null;
        if (wire == null || wire.Length < MinFrameSize || wire.Length > MinFrameSize + 1048576) return false;
        if (wire[0] != _magic[0] || wire[1] != _magic[1] || (wire[2] >> 4) != ProtocolVer) return false;
        mode = wire[2] & 15;
        if (mode > ModeKeepalive) return false;
        flags = wire[3];
        if (((flags & FlagResponse) != 0) != response || !BytesMatch(wire, 4, _siteBaseId)) return false;
        streamId = ReadUInt32BE(wire, 48);
        uint len = ReadUInt32BE(wire, 52);
        if (len > 1048576 || (long)wire.Length != 72L + len) return false;
        if (streamId == 0 && Math.Abs((long)(uint)now - ReadUInt32BE(wire, 20)) > 120) return false;
        byte[] mac = response ? _e2cMac : _c2eMac;
        byte[] expected = HmacSha256(mac, wire, 0, wire.Length - TagSize);
        int diff = 0;
        for (int i = 0; i < TagSize; i++) diff |= wire[wire.Length - TagSize + i] ^ expected[i];
        if (diff != 0) return false;
        nonce = Slice(wire, 20, 12);
        if (streamId == 0 && !RecordReplay(nonce)) return false;
        trace = Slice(wire, 32, 16);
        byte[] enc = response ? _e2cEnc : _c2eEnc;
        plain = ChaCha20Xor(enc, 1, nonce, Slice(wire, HeaderSize, (int)len));
        return true;
    }

    private bool RecordReplay(byte[] nonce)
    {
        string key = HexEncode(nonce);
        lock (_replayLock)
        {
            for (int i = 0; i < _replaySlots.Length; i++) if (_replaySlots[i] == key) return false;
            _replaySlots[_replayPos] = key;
            _replayPos = (_replayPos + 1) % _replaySlots.Length;
            return true;
        }
    }

    private byte[] PackResponse(int mode, int flags, uint streamId, byte[] trace, byte[] plain)
    {
        if (plain.Length > 1048576) throw new InvalidOperationException("frame payload exceeds 1 MiB");
        byte[] nonce = new byte[12];
        WriteUInt32BE(nonce, 0, (uint)CurrentUnixSec());
        byte[] rnd = new byte[8]; _rng.GetBytes(rnd); Buffer.BlockCopy(rnd, 0, nonce, 4, 8);
        return PackFrame(mode, flags, streamId, trace, plain, nonce);
    }

    private byte[] PackFrame(int mode, int flags, uint streamId, byte[] trace, byte[] plain, byte[] nonce)
    {
        byte[] frame = new byte[HeaderSize + plain.Length + TagSize];
        frame[0] = _magic[0]; frame[1] = _magic[1];
        frame[2] = (byte)((ProtocolVer << 4) | mode); frame[3] = (byte)flags;
        Buffer.BlockCopy(_endpointId, 0, frame, 4, 16);
        Buffer.BlockCopy(nonce, 0, frame, 20, 12);
        Buffer.BlockCopy(trace ?? new byte[16], 0, frame, 32, 16);
        WriteUInt32BE(frame, 48, streamId); WriteUInt32BE(frame, 52, (uint)plain.Length);
        byte[] enc = (flags & FlagResponse) != 0 ? _e2cEnc : _c2eEnc;
        byte[] ct = ChaCha20Xor(enc, 1, nonce, plain); Buffer.BlockCopy(ct, 0, frame, HeaderSize, ct.Length);
        byte[] mac = (flags & FlagResponse) != 0 ? _e2cMac : _c2eMac;
        byte[] tag = HmacSha256(mac, frame, 0, HeaderSize + plain.Length);
        Buffer.BlockCopy(tag, 0, frame, HeaderSize + plain.Length, TagSize);
        return frame;
    }

    private Dictionary<string, object> Dispatch(Dictionary<string, object> req)
    {
        string op = GetString(req, "op");
        if (op == "ping") return Success(Map().A("pong", "1").A("runtime", "dotnet " + Environment.Version));
        if (op == "echo")
        {
            Dictionary<string, object> data = new Dictionary<string, object>(req);
            data.Remove("op");
            return Success(data);
        }
        if (op == "api.call") return HandleAPI(GetString(req, "method"), GetMap(req, "args"));
        if (op == "transport_stage") return StageTransport(req);
        if (op == "transport_unstage") return UnstageTransport();
        if (op == "plugin_load") return HandlePluginLoad(req);
        if (op == "plugin_exec") return HandlePluginExec(req);
        if (op == "plugin_list") return HandlePluginList();
        if (op == "plugin_unload")
        {
            string pluginId = GetString(req, "plugin_id");
            if (IsInternalPluginId(pluginId)) return Error("internal_plugin", "priv.core cannot be unloaded through generic plugin APIs");
            return Success(Map().A("unloaded", UnloadPlugins(pluginId)));
        }
        return Error("unknown_op", "unsupported");
    }

    private Dictionary<string, object> StageTransport(Dictionary<string, object> request)
    {
        if ((_runtimeFlags & (CapabilityReactive | CapabilityHTTPDuplex)) == 0) return Error("capability_unsupported", "streams unsupported");
        lock (_transportLock)
        {
            if (_muxEngine != null) return TransportResponse(true);
            byte[] muxPayload = GetBytes(request, "mux_payload");
            byte[] muxDigest = GetBytes(request, "mux_sha256");
            byte[] bridgePayload = GetBytes(request, "bridge_payload");
            byte[] bridgeDigest = GetBytes(request, "bridge_sha256");
            if (muxPayload == null || muxPayload.Length == 0 || muxDigest == null || muxDigest.Length != 32 || !ConstantTimeEquals(Sha256(muxPayload), muxDigest)) return Error("digest_mismatch", "mux payload sha256 mismatch");
            if (bridgePayload != null && (bridgeDigest == null || bridgeDigest.Length != 32 || !ConstantTimeEquals(Sha256(bridgePayload), bridgeDigest))) return Error("digest_mismatch", "bridge payload sha256 mismatch");
            if (bridgePayload == null && bridgeDigest != null) return Error("digest_mismatch", "bridge digest requires payload");
            if ((_hostHook == null && (bridgePayload != null || (_runtimeFlags & CapabilityReactive) == 0)) || (bridgePayload != null && (_runtimeFlags & CapabilityReactive) == 0)) return Error("stage_failed", "host bridge is unavailable");
            object alc = null;
            object mux = null;
            try
            {
                Assembly assembly = LoadAssemblyBytes(muxPayload, out alc);
                string entry = GetString(request, "mux_class");
                if (entry.Length == 0) entry = "NoOneMuxEngine";
                mux = assembly.CreateInstance(entry);
                if (mux == null || !mux.Equals(new object[] { "mux_init", this })) throw new InvalidOperationException("mux initialization failed");
                object[] install = (_runtimeFlags & CapabilityReactive) == 0
                    ? new object[] { "install_ashx_bridge", assembly.GetType("NoOneAshxStreamBridge", true) }
                    : bridgePayload == null ? null : new object[] { "install_bridge", GetString(request, "bridge_class"), bridgePayload, this };
                if (install != null && !_hostHook.Equals(install)) throw new InvalidOperationException("bridge initialization failed");
                _muxEngine = mux;
                _muxAlc = alc;
                return TransportResponse(true);
            }
            catch (Exception ex)
            {
                ReleaseMuxEngine(mux, alc);
                return Error("stage_failed", DescribeError(ex));
            }
        }
    }

    private void ReleaseMuxEngine(object mux, object alc)
    {
        if (mux != null)
        {
            try { if (_hostHook != null) _hostHook.Equals(new object[] { "uninstall_bridge" }); } catch { }
            try { mux.Equals(new object[] { "mux_shutdown" }); } catch { }
        }
        _muxEngine = null;
        _muxAlc = null;
        UnloadAlc(alc);
    }

    private Dictionary<string, object> UnstageTransport()
    {
        lock (_transportLock)
        {
            object mux = _muxEngine;
            object alc = _muxAlc;
            _muxEngine = null;
            ReleaseMuxEngine(mux, alc);
        }
        return TransportResponse(false);
    }

    private Dictionary<string, object> TransportResponse(bool staged)
    {
        return Success(Map().A("stream_staged", staged).A("capabilities", Capabilities()));
    }

    private static Assembly LoadAssemblyBytes(byte[] payload, out object alc)
    {
        alc = null;
        if (AlcType != null)
        {
            alc = Activator.CreateInstance(AlcType, new object[] { "noone-ext-" + Interlocked.Increment(ref AlcSeq), true });
            return (Assembly)AlcLoadFromStream.Invoke(alc, new object[] { new MemoryStream(payload, false) });
        }
        return Assembly.Load(payload);
    }

    private bool HandleCorePack(object[] args)
    {
        if (args.Length != 5 || !(args[2] is int)) return false;
        object[] sequence = args[3] as object[];
        object[] output = args[4] as object[];
        if (!HasLength(sequence, 2) || !HasLength(output, 7)) return false;
        byte[] plain, trace, nonce;
        int mode, flags;
        uint stream;
        if (!UnpackFrame(args[1] as byte[], (int)args[2], false, out plain, out mode, out flags, out stream, out trace, out nonce)) return false;
        if (stream != 0)
        {
            byte[] salt = sequence[0] as byte[];
            if (salt == null || salt.Length != 4 || !(sequence[1] is ulong)) return false;
            ulong received = ((ulong)ReadUInt32BE(nonce, 4) << 32) | ReadUInt32BE(nonce, 8);
            ulong previous = (ulong)sequence[1];
            if (previous != 0)
            {
                if (!BytesMatch(nonce, 0, salt) || received != previous + 1) return false;
            }
            else Buffer.BlockCopy(nonce, 0, salt, 0, 4);
            sequence[1] = received;
        }
        output[0] = plain; output[1] = mode; output[2] = flags; output[3] = stream; output[4] = trace; output[5] = nonce; output[6] = true;
        return true;
    }

    private bool HandleCoreQuery(object[] args)
    {
        if (args.Length != 4) return false;
        object[] o = args[3] as object[];
        if (!HasLength(o, 1)) return false;
        string target = args[1] as string;
        Dictionary<string, object> map = args[2] as Dictionary<string, object>;
        string id = target != null && target.StartsWith("fs.") ? "fs.manager" : (target != null && target.StartsWith("cmd.") ? "cmd.exec" : "");
        if (id.Length == 0 || map == null || _muxEngine == null) return false;
        PluginEntry entry = LookupPlugin(id, "");
        if (entry == null)
        {
            byte[] payload = GetBytes(map, "payload");
            if (payload == null) return false;
            Dictionary<string, object> load = Map().A("plugin_id", id).A("plugin_ver", GetString(map, "plugin_ver")).A("payload", payload).A("cache", true);
            if (LoadOrFetchPlugin(load, true, out entry) != null) return false;
        }
        o[0] = entry.Instance;
        return true;
    }

    private static bool HasLength(object value, int length)
    {
        Array array = value as Array;
        return array != null && array.Length >= length;
    }

    private sealed class M : Dictionary<string, object>
    {
        public M A(string key, object value) { this[key] = value; return this; }
    }
    private static M Map() { return new M(); }

    private Dictionary<string, object> Handshake(Dictionary<string, object> request)
    {
        if (GetInt(request, "ver", 0) != ProtocolVer) return Error("unsupported_version", "handshake ver must be 2");
        Dictionary<string, object> result = Success(Map());
        result["runtime"] = RuntimeInfo();
        result["capabilities"] = Capabilities();
        result["limits"] = Map().A("max_payload_bytes", MaxPayloadBytes).A("max_cache_bytes", MaxCacheBytes).A("max_cached_plugins", MaxCachedPlugins);
        result["cached_plugins"] = CachedPluginList();
        result["builtin_apis"] = new List<object> { "sys.env_probe", "fs.stat_read", "log.tail" };
        return result;
    }

    private Dictionary<string, object> Capabilities()
    {
        bool webSocket = (_runtimeFlags & CapabilityWebSocket) != 0 && _hostHook != null;
        return Map().A("memory_resident", true).A("local_cache_store", AlcType != null ? "collectible_alc" : "appdomain_mem").A("websocket_upgrade", webSocket).A("http2_trailers", webSocket).A("chunked_streaming", (_runtimeFlags & CapabilityHTTPDuplex) != 0).A("reverse_outbound", false).A("stream_staged", _muxEngine != null).A("host_track", HostTrack());
    }

    private string HostTrack()
    {
        if ((_runtimeFlags & CapabilityReactive) != 0) return "dotnet_aspnetcore";
        if ((_runtimeFlags & CapabilityHTTPDuplex) != 0) return "dotnet_ashx";
        if ((_runtimeFlags & CapabilityWebForms) != 0) return "dotnet_webforms";
        if ((_runtimeFlags & CapabilityASMX) != 0) return "dotnet_asmx";
        return "";
    }

    private Dictionary<string, object> RuntimeInfo()
    {
        return Map().A("language", "dotnet").A("version", Environment.Version.ToString()).A("container", "dotnet").A("os", Environment.OSVersion.ToString()).A("arch", IntPtr.Size == 8 ? "amd64" : "386").A("work_dir", Environment.CurrentDirectory).A("path_sep", Path.DirectorySeparatorChar.ToString()).A("worker_model", "resident").A("reactive", (_runtimeFlags & CapabilityReactive) != 0);
    }

    private List<object> CachedPluginList()
    {
        List<object> list = new List<object>();
        lock (_cacheLock) foreach (string key in _lru) list.Add(key);
        return list;
    }

    private Dictionary<string, object> HandleAPI(string method, Dictionary<string, object> args)
    {
        if (method == "sys.env_probe") return EnvironmentProbe();
        if (method != "fs.stat_read" && method != "log.tail") return Error("invalid_method", "unknown builtin API");
        return HandleFileAPI(method, args ?? Map());
    }

    private Dictionary<string, object> EnvironmentProbe()
    {
        Dictionary<string, object> runtime = RuntimeInfo();
        Dictionary<string, object> env = Map();
        string[] names = AllowedEnvNames.Split('\0');
        foreach (string name in names)
        {
            string value = Environment.GetEnvironmentVariable(name);
            if (value != null) env[name] = value;
        }
        string workDir = Environment.CurrentDirectory;
        string mount = Path.GetPathRoot(Path.GetFullPath(workDir));
        long total = 0;
        long free = 0;
        try
        {
            DriveInfo drive = new DriveInfo(mount);
            if (drive.IsReady)
            {
                total = drive.TotalSize;
                free = drive.AvailableFreeSpace;
            }
        }
        catch { }
        List<object> mounts = new List<object>();
        bool isUnix = Path.DirectorySeparatorChar == '/';
        try
        {
            DriveInfo[] drives = DriveInfo.GetDrives();
            for (int i = 0; i < drives.Length; i++)
            {
                string dn = "";
                try { dn = drives[i].Name ?? ""; } catch { continue; }
                if (dn.Length == 0) continue;
                if (isUnix && (dn == "/proc" || dn.StartsWith("/proc/")
                    || dn == "/sys" || dn.StartsWith("/sys/")
                    || dn == "/dev" || dn.StartsWith("/dev/")
                    || dn == "/run" || dn.StartsWith("/run/")
                    || dn.StartsWith("/etc/"))) continue;
                bool ready = false;
                bool denied = false;
                try { ready = drives[i].IsReady; }
                catch (UnauthorizedAccessException) { denied = true; }
                catch { continue; }
                if (!ready && !denied) continue;
                long dt = 0, df = 0;
                if (ready)
                {
                    try { dt = drives[i].TotalSize; df = drives[i].AvailableFreeSpace; } catch { }
                }
                mounts.Add(Map().A("path", dn).A("total_bytes", dt).A("free_bytes", df));
            }
        }
        catch { }
        if (mounts.Count == 0 && !isUnix)
        {
            try
            {
                string[] logical = Environment.GetLogicalDrives();
                for (int i = 0; i < logical.Length; i++)
                {
                    if (!string.IsNullOrEmpty(logical[i])) mounts.Add(Map().A("path", logical[i]).A("total_bytes", 0L).A("free_bytes", 0L));
                }
            }
            catch { }
        }
        if (mounts.Count == 0 && !string.IsNullOrEmpty(mount))
        {
            mounts.Add(Map().A("path", mount).A("total_bytes", total).A("free_bytes", free));
        }
        Dictionary<string, object> data = Map().A("runtime", runtime).A("language", runtime["language"]).A("version", runtime["version"]).A("os", runtime["os"]).A("arch", runtime["arch"]).A("work_dir", workDir).A("path_sep", runtime["path_sep"]).A("env", env).A("environment", env).A("memory_bytes", GC.GetTotalMemory(false)).A("disk_total_bytes", total).A("disk_free_bytes", free).A("mounts", mounts).A("temp_dir", Path.GetTempPath());
        return Success(Map().A("data", data));
    }

    private Dictionary<string, object> HandleFileAPI(string method, Dictionary<string, object> args)
    {
        string action = GetString(args, "action");
        if (action.Length == 0) action = "read";
        string path = GetString(args, "path");
        if (path.Length == 0 && method == "fs.stat_read" && action == "list") path = Environment.CurrentDirectory;
        if (path.Length == 0) return Error("invalid_argument", "path is required");
        if (!IsAllowedPath(path, GetString(args, "allowed_roots"))) return Error("permission_denied", "path outside allowed_roots");
        try
        {
            path = Path.GetFullPath(path);
            if (method == "fs.stat_read" && (action == "stat" || action == "hash"))
            {
                FileSystemInfo statInfo = FileSystemEntry(path);
                if (!statInfo.Exists) return Error("path_not_found", "path not found");
                Dictionary<string, object> stat = FileStat(statInfo);
                stat["path"] = path;
                stat["file_size"] = stat["size"];
                if (action == "hash")
                {
                    if (statInfo is DirectoryInfo) return Error("not_a_file", "path is a directory");
                    stat["sha256"] = HashFile(path, false);
                    stat["md5"] = HashFile(path, true);
                }
                return Success(stat);
            }
            if (Directory.Exists(path))
            {
                if (method != "fs.stat_read") return Error("not_a_file", "path is a directory");
                bool paged = action == "list";
                int page = Math.Max(1, GetInt(args, "page", 1));
                int pageSize = Math.Max(1, Math.Min(500, GetInt(args, "page_size", 100)));
                int offset = paged ? (page - 1) * pageSize : GetInt(args, "offset", 0);
                if (offset < 0) return Error("invalid_argument", "negative offset");
                int limit = paged ? pageSize : Math.Max(1, Math.Min(500, GetInt(args, "limit", 100)));
                List<object> e = new List<object>();
                List<string> items = new List<string>(Directory.GetDirectories(path));
                items.AddRange(Directory.GetFiles(path));
                items.Sort(StringComparer.Ordinal);
                for (int i = offset; i < items.Count && e.Count < limit; i++)
                {
                    FileSystemInfo item = FileSystemEntry(items[i]);
                    Dictionary<string, object> entry = paged ? FileStat(item) : Map().A("type", FileTypeLabel(item));
                    entry["name"] = item.Name; entry["path"] = item.FullName;
                    if (paged) { entry["readable"] = true; entry["writable"] = true; }
                    e.Add(entry);
                }
                Dictionary<string, object> result = paged
                    ? Map().A("resolved_path", path).A("page", page).A("page_size", pageSize).A("has_more", (long)page * pageSize < items.Count)
                    : Map().A("path", path).A("next_offset", Math.Min(items.Count, offset + e.Count));
                result["entries"] = e; result["total"] = items.Count;
                return Success(result);
            }
            FileInfo info = new FileInfo(path);
            if (!info.Exists) return Error("path_not_found", "path not found");
            long offsetLong = GetLong(args, "offset", 0);
            if (offsetLong < 0) return Error("invalid_argument", "negative offset");
            if (offsetLong > info.Length) return Error("invalid_range", "out of range");
            int length = Math.Max(1, Math.Min(MaxPayloadBytes / 2, GetInt(args, "length", GetInt(args, "limit", 65536))));
            using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                fs.Seek(offsetLong, SeekOrigin.Begin);
                byte[] buf = new byte[(int)Math.Min(length, fs.Length - fs.Position)];
                int got = 0;
                while (got < buf.Length) { int n = fs.Read(buf, got, buf.Length - got); if (n == 0) break; got += n; }
                if (got != buf.Length) Array.Resize(ref buf, got);
                Dictionary<string, object> data = FileStat(info);
                data["path"] = path; data["file_size"] = info.Length; data["content"] = buf;
                data["offset"] = offsetLong; data["next_offset"] = offsetLong + got; data["eof"] = offsetLong + got >= info.Length;
                string algorithm = GetString(args, "hash_algorithm").ToLowerInvariant();
                if (algorithm.Length == 0 && GetBool(args, "hash", false)) algorithm = "sha256";
                if (algorithm.Length > 0)
                {
                    if (algorithm != "sha256" && algorithm != "md5") return Error("invalid_argument", "hash_algorithm must be sha256 or md5");
                    data[algorithm] = HashFile(path, algorithm == "md5");
                }
                return Success(data);
            }
        }
        catch (Exception ex) { return Error("io_error", ex.Message); }
    }

    private static string HashFile(string path, bool md5)
    {
        using (HashAlgorithm hash = md5 ? (HashAlgorithm)MD5.Create() : (HashAlgorithm)SHA256.Create())
        using (FileStream input = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
            return HexEncode(hash.ComputeHash(input));
    }

    private static FileSystemInfo FileSystemEntry(string path)
    {
        return Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
    }

    private static string FileTypeLabel(FileSystemInfo info) { return info is FileInfo ? "file" : "dir"; }

    private static Dictionary<string, object> FileStat(FileSystemInfo info)
    {
        return Map().A("size", info is FileInfo ? ((FileInfo)info).Length : 0L).A("mtime", (long)(info.LastWriteTimeUtc - UnixEpoch).TotalSeconds).A("type", FileTypeLabel(info));
    }

    private static bool IsAllowedPath(string path, string roots)
    {
        if (roots.Trim().Length == 0) return true;
        string full = ResolveCanonicalPath(path);
        string[] split = roots.Split(new char[] { '\n', ',', ';' }, StringSplitOptions.RemoveEmptyEntries);
        if (split.Length == 0) return true;
        StringComparison comparison = Path.DirectorySeparatorChar == '\\' ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        for (int i = 0; i < split.Length; i++)
        {
            string root = TrimTrailingSeparator(ResolveCanonicalPath(split[i].Trim()));
            string target = TrimTrailingSeparator(full);
            if (target.Equals(root, comparison) || target.StartsWith(root + Path.DirectorySeparatorChar, comparison)) return true;
        }
        return false;
    }

    private static string ResolveCanonicalPath(string path)
    {
        string full = Path.GetFullPath(path);
        string direct = TryResolveLinkTarget(full);
        if (!string.IsNullOrEmpty(direct)) return direct;
        List<string> tail = new List<string>();
        string current = full;
        while (true)
        {
            string parent = Path.GetDirectoryName(current);
            if (string.IsNullOrEmpty(parent) || parent == current) break;
            tail.Insert(0, Path.GetFileName(current));
            current = parent;
            if (!Directory.Exists(current) && !File.Exists(current)) continue;
            string resolved = TryResolveLinkTarget(current);
            if (string.IsNullOrEmpty(resolved)) continue;
            for (int i = 0; i < tail.Count; i++) resolved = Path.Combine(resolved, tail[i]);
            return Path.GetFullPath(resolved);
        }
        return full;
    }

    private static string TryResolveLinkTarget(string path)
    {
        try
        {
            FileSystemInfo info = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
            MethodInfo resolve = info.GetType().GetMethod("ResolveLinkTarget", new Type[] { typeof(bool) });
            if (resolve == null) return null;
            FileSystemInfo target = resolve.Invoke(info, new object[] { true }) as FileSystemInfo;
            return target == null ? null : Path.GetFullPath(target.FullName);
        }
        catch { return null; }
    }

    private static string TrimTrailingSeparator(string path)
    {
        if (path.Length > 1 && !(path.Length == 3 && path[1] == ':')) return path.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);
        return path;
    }

    private PluginEntry LookupPlugin(string id, string ver)
    {
        lock (_cacheLock)
        {
            PluginEntry entry = null;
            if (ver.Length > 0) _cache.TryGetValue(id + "@" + ver, out entry);
            else foreach (PluginEntry candidate in _cache.Values) if (candidate.Id == id) { entry = candidate; break; }
            if (entry != null) TouchEntry(entry);
            return entry;
        }
    }

    private Dictionary<string, object> HandlePluginLoad(Dictionary<string, object> req)
    {
        string id = GetString(req, "plugin_id");
        string ver = GetString(req, "plugin_ver");
        if (IsInternalPluginId(id) && !GetBool(req, "internal", false))
            return Error("internal_plugin", "priv.core cannot be loaded through generic plugin APIs");
        byte[] payload = GetBytes(req, "payload");
        if (IsValidId(id) && IsValidIdentifier(ver, 32) && payload != null && payload.Length > 0 && payload.Length <= MaxPayloadBytes)
        {
            byte[] sha = Sha256(payload);
            byte[] expected = GetBytes(req, "sha256");
            if (expected != null && expected.Length > 0 && (expected.Length != 32 || !ConstantTimeEquals(sha, expected)))
                return Error("load_failed", "payload sha256 mismatch");
            PluginEntry existing = LookupPlugin(id, ver);
            if (existing != null && string.Equals(existing.Sha256Hex, HexEncode(sha), StringComparison.OrdinalIgnoreCase))
                return Success(Map().A("plugin_id", existing.Id).A("plugin_ver", existing.Version).A("already_loaded", true));
        }
        PluginEntry entry;
        string message = LoadOrFetchPlugin(req, true, out entry);
        if (message != null) return Error("load_failed", message);
        return Success(Map().A("plugin_id", entry.Id).A("plugin_ver", entry.Version).A("already_loaded", false));
    }

    private Dictionary<string, object> HandlePluginExec(Dictionary<string, object> req)
    {
        string id = GetString(req, "plugin_id");
        if (!IsValidId(id)) return Error("invalid_plugin_id", "invalid plugin_id");
        if (IsInternalPluginId(id) && !GetBool(req, "internal", false))
            return Error("internal_plugin", "priv.core cannot be invoked through generic plugin APIs");
        string ver = GetString(req, "plugin_ver");
        PluginEntry entry = LookupPlugin(id, ver);
        bool ephemeral = false;
        byte[] payload = GetBytes(req, "payload");
        byte[] expectedSha = GetBytes(req, "sha256");
        if (payload != null && payload.Length > 0)
        {
            byte[] actualSha = Sha256(payload);
            if (expectedSha != null && expectedSha.Length > 0 && (expectedSha.Length != 32 || !ConstantTimeEquals(actualSha, expectedSha)))
                return Error("load_failed", "payload sha256 mismatch");
            if (entry != null && !string.Equals(entry.Sha256Hex, HexEncode(actualSha), StringComparison.OrdinalIgnoreCase))
                entry = null;
        }
        else if (entry != null && expectedSha != null && expectedSha.Length == 32 &&
            !string.Equals(entry.Sha256Hex, HexEncode(expectedSha), StringComparison.OrdinalIgnoreCase))
        {
            return Error("plugin_version_mismatch", "cached plugin digest differs");
        }
        if (entry == null && payload != null && payload.Length > 0)
        {
            bool cachePayload = GetBool(req, "cache", false);
            string failure = LoadOrFetchPlugin(req, cachePayload, out entry);
            if (failure != null) return Error("load_failed", failure);
            ephemeral = !cachePayload;
        }
        if (entry == null) return Error("plugin_not_staged", "plugin not staged");
        Dictionary<string, object> args = GetMap(req, "args") ?? Map();
        Dictionary<string, object> o = Map();
        Stopwatch sw = Stopwatch.StartNew();
        try
        {
            if (!entry.Instance.Equals(new object[] { "exec", args, o })) return Error("abi_mismatch", "plugin rejected nested NTLV ABI");
        }
        catch (Exception ex) { return Error("exec_failed", DescribeError(ex)); }
        finally { if (ephemeral) DisposeEntry(entry); }
        if (!ephemeral) System.Threading.Interlocked.Increment(ref entry.Hits);
        return Success(Map().A("data", o).A("plugin_id", entry.Id).A("plugin_ver", entry.Version).A("duration_ms", sw.ElapsedMilliseconds));
    }

    private Dictionary<string, object> HandlePluginList()
    {
        List<object> ids = new List<object>();
        List<object> details = new List<object>();
        int totalBytes;
        lock (_cacheLock)
        {
            totalBytes = _cacheBytes;
            foreach (string key in _lru)
            {
                ids.Add(key);
                PluginEntry item;
                if (_cache.TryGetValue(key, out item))
                {
                    details.Add(Map()
                        .A("plugin_id", item.Id)
                        .A("plugin_ver", item.Version)
                        .A("size", item.SizeBytes)
                        .A("hits", System.Threading.Interlocked.Read(ref item.Hits))
                        .A("sha256", item.Sha256Hex ?? ""));
                }
            }
        }
        return Success(Map()
            .A("runtime", "dotnet " + Environment.Version)
            .A("cache_mode", AlcType != null ? "collectible_alc" : "appdomain_mem")
            .A("cache_count", details.Count)
            .A("cache_cap", MaxCachedPlugins)
            .A("cache_bytes", totalBytes)
            .A("cache_max_bytes", MaxCacheBytes)
            .A("max_payload_bytes", MaxPayloadBytes)
            .A("plugins", ids)
            .A("plugin_details", details));
    }

    private string LoadOrFetchPlugin(Dictionary<string, object> req, bool cache, out PluginEntry entry)
    {
        entry = null;
        string id = GetString(req, "plugin_id"); string ver = GetString(req, "plugin_ver");
        if (!IsValidId(id) || !IsValidIdentifier(ver, 32)) return "invalid plugin identity";
        byte[] payload = GetBytes(req, "payload");
        if (payload == null || payload.Length == 0 || payload.Length > MaxPayloadBytes) return "invalid payload";
        byte[] sha = Sha256(payload);
        byte[] expected = GetBytes(req, "sha256");
        if (expected != null && expected.Length > 0 && (expected.Length != 32 || !ConstantTimeEquals(sha, expected))) return "payload sha256 mismatch";
        try { entry = InstantiatePlugin(id, ver, payload, GetString(req, "entry")); }
        catch (Exception ex) { return DescribeError(ex); }
        entry.Sha256Hex = HexEncode(sha);
        if (!cache) return null;
        List<PluginEntry> dispose = new List<PluginEntry>();
        bool stored;
        lock (_cacheLock) stored = PutPlugin(entry, dispose);
        if (!stored)
        {
            DisposeEntry(entry);
            return "plugin cache is full";
        }
        DisposeEntries(dispose);
        return null;
    }

    private int UnloadPlugins(string id)
    {
        List<PluginEntry> dispose = new List<PluginEntry>();
        lock (_cacheLock)
        {
            if (id == "*")
            {
                List<string> keys = new List<string>(_cache.Keys);
                foreach (string key in keys)
                {
                    PluginEntry removed = _cache[key];
                    if (removed != null && string.Equals(removed.Id, "priv.core", StringComparison.OrdinalIgnoreCase)) continue;
                    dispose.Add(removed);
                    RemoveEntry(key, removed);
                }
            }
            else
            {
                List<string> keys = new List<string>(_cache.Keys);
                foreach (string key in keys)
                {
                    if (key != id && !key.StartsWith(id + "@")) continue;
                    PluginEntry removed = _cache[key];
                    dispose.Add(removed);
                    RemoveEntry(key, removed);
                }
            }
        }
        DisposeEntries(dispose);
        return dispose.Count;
    }

    private void TouchEntry(PluginEntry entry)
    {
        if (entry.LruNode == null) return;
        _lru.Remove(entry.LruNode);
        entry.LruNode = _lru.AddLast(entry.Id + "@" + entry.Version);
    }

    private void RemoveEntry(string key, PluginEntry entry)
    {
        _cache.Remove(key);
        if (entry.LruNode != null)
        {
            _lru.Remove(entry.LruNode);
            entry.LruNode = null;
        }
        _cacheBytes -= entry.SizeBytes;
    }

    private bool PutPlugin(PluginEntry entry, List<PluginEntry> dispose)
    {
        string key = entry.Id + "@" + entry.Version;
        PluginEntry previous;
        bool replacing = _cache.TryGetValue(key, out previous);
        int projectedCount = _cache.Count - (replacing ? 1 : 0);
        int projectedBytes = _cacheBytes - (replacing ? previous.SizeBytes : 0);
        List<string> evictions = new List<string>();
        foreach (string candidate in _lru)
        {
            if (candidate == key) continue;
            PluginEntry removed;
            if (!_cache.TryGetValue(candidate, out removed) || IsInternalPluginId(removed.Id)) continue;
            if (projectedCount + 1 <= MaxCachedPlugins && projectedBytes + entry.SizeBytes <= MaxCacheBytes) break;
            evictions.Add(candidate);
            projectedCount--;
            projectedBytes -= removed.SizeBytes;
        }
        if (projectedCount + 1 > MaxCachedPlugins || projectedBytes + entry.SizeBytes > MaxCacheBytes) return false;
        if (replacing)
        {
            RemoveEntry(key, previous);
            dispose.Add(previous);
        }
        for (int i = 0; i < evictions.Count; i++)
        {
            PluginEntry removed = _cache[evictions[i]];
            RemoveEntry(evictions[i], removed);
            dispose.Add(removed);
        }
        entry.LruNode = _lru.AddLast(key); _cache[key] = entry; _cacheBytes += entry.SizeBytes;
        return true;
    }

    private static PluginEntry InstantiatePlugin(string id, string ver, byte[] payload, string entryName)
    {
        object alc;
        Assembly asm = LoadAssemblyBytes(payload, out alc);
        object instance = null;
        try
        {
            if (!string.IsNullOrEmpty(entryName)) instance = asm.CreateInstance(entryName);
            if (instance == null) instance = asm.CreateInstance("NoOnePlugin");
            if (instance == null)
            {
                Type[] types = asm.GetExportedTypes();
                foreach (Type t in types)
                {
                    if (t.IsAbstract || !t.IsClass || t.GetConstructor(Type.EmptyTypes) == null) continue;
                    MethodInfo eq = t.GetMethod("Equals", new Type[] { typeof(object) });
                    if (eq != null && eq.DeclaringType == t) { instance = Activator.CreateInstance(t); break; }
                }
            }
            if (instance == null) throw new InvalidOperationException("no valid plugin entry class found");
        }
        catch { UnloadAlc(alc); throw; }
        return new PluginEntry { Id = id, Version = ver, Instance = instance, LoadContext = alc, SizeBytes = payload.Length };
    }

    private static void DisposeEntries(List<PluginEntry> e) { foreach (PluginEntry entry in e) DisposeEntry(entry); }
    private static void DisposeEntry(PluginEntry entry)
    {
        if (entry == null) return;
        try { if (entry.Instance != null) entry.Instance.Equals(new object[] { "close" }); } catch { }
        UnloadAlc(entry.LoadContext); entry.Instance = null; entry.LoadContext = null;
    }
    private static void UnloadAlc(object alc) { if (alc != null && AlcUnload != null) try { AlcUnload.Invoke(alc, null); } catch { } }

    private static Dictionary<string, object> Success(Dictionary<string, object> data)
    {
        data["status"] = "ok"; return data;
    }
    private static Dictionary<string, object> Error(string code, string message)
    {
        return Map().A("status", "error").A("error_code", code).A("error", message).A("error_detail", message);
    }
    private static string DescribeError(Exception ex) { if (ex is TargetInvocationException && ex.InnerException != null) ex = ex.InnerException; return ex.GetType().Name + ": " + ex.Message; }
    private static string GetString(Dictionary<string, object> map, string key)
    {
        if (map == null) return "";
        object value; if (!map.TryGetValue(key, out value) || value == null) return "";
        if (value is byte[]) return Encoding.UTF8.GetString((byte[])value);
        List<object> list = value as List<object>;
        if (list != null)
        {
            StringBuilder sb = new StringBuilder();
            for (int i = 0; i < list.Count; i++)
            {
                if (i > 0) sb.Append('\n');
                object item = list[i];
                if (item != null) sb.Append(item is byte[] ? Encoding.UTF8.GetString((byte[])item) : Convert.ToString(item, CultureInfo.InvariantCulture));
            }
            return sb.ToString();
        }
        return Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
    }
    private static byte[] GetBytes(Dictionary<string, object> map, string key)
    {
        if (map == null) return null;
        object value; if (!map.TryGetValue(key, out value)) return null;
        if (value is byte[]) return (byte[])value;
        if (value is string) return Encoding.UTF8.GetBytes((string)value);
        return null;
    }
    private static Dictionary<string, object> GetMap(Dictionary<string, object> map, string key)
    { object value; return map != null && map.TryGetValue(key, out value) ? value as Dictionary<string, object> : null; }
    private static int GetInt(Dictionary<string, object> map, string key, int fallback)
    { return (int)GetLong(map, key, fallback); }
    private static long GetLong(Dictionary<string, object> map, string key, long fallback)
    { object v; if (map.TryGetValue(key, out v) && v != null) try { return Convert.ToInt64(v, CultureInfo.InvariantCulture); } catch { } return fallback; }
    private static bool GetBool(Dictionary<string, object> map, string key, bool fallback)
    { object v; if (!map.TryGetValue(key, out v) || v == null) return fallback; if (v is bool) return (bool)v; string s = GetString(map, key); return s == "1" || s == "true"; }
    private static bool IsValidId(string s) { return IsValidIdentifier(s, 64); }
    private static bool IsInternalPluginId(string id)
    {
        return string.Equals(id, "priv.core", StringComparison.OrdinalIgnoreCase)
            || (id != null && id.StartsWith("priv.core@", StringComparison.OrdinalIgnoreCase));
    }
    private static bool IsValidIdentifier(string s, int max)
    {
        if (string.IsNullOrEmpty(s) || s.Length > max) return false;
        foreach (char c in s) if (!char.IsLetterOrDigit(c) && c != '.' && c != '_' && c != '-' && (max == 64 || c != '+')) return false;
        return true;
    }
    private static bool ConstantTimeEquals(byte[] a, byte[] b) { if (a == null || b == null || a.Length != b.Length) return false; int d = 0; for (int i = 0; i < a.Length; i++) d |= a[i] ^ b[i]; return d == 0; }
    private static byte[] Slice(byte[] a, int offset, int len) { byte[] b = new byte[len]; Buffer.BlockCopy(a, offset, b, 0, len); return b; }
    private static bool BytesMatch(byte[] a, int offset, byte[] b) { for (int i = 0; i < b.Length; i++) if (a[offset + i] != b[i]) return false; return true; }

    public static byte[] EncodeMap(Dictionary<string, object> map)
    {
        NtlvStream writer = new NtlvStream(); writer.WriteValue(map, 0); return writer.ToArray();
    }

    public static Dictionary<string, object> DecodeMap(byte[] bytes)
    {
        try { NtlvStream reader = new NtlvStream(bytes); object value = reader.ReadValue(0); return reader.Position == reader.Length ? value as Dictionary<string, object> : null; }
        catch { return null; }
    }

    private sealed class NtlvStream : MemoryStream
    {
        private int _elements;
        public NtlvStream() { }
        public NtlvStream(byte[] bytes) : base(bytes, false) { }
        private static Exception Invalid() { return new InvalidDataException("invalid NTLV"); }
        private void Check(int depth) { if (depth > MaxNTLVDepth || ++_elements > MaxNTLVElements) throw Invalid(); }
        private uint ReadU32() { if (Length - Position < 4) throw Invalid(); byte[] b = new byte[4]; Read(b, 0, 4); return ReadUInt32BE(b, 0); }
        private void WriteU32(uint value) { byte[] b = new byte[4]; WriteUInt32BE(b, 0, value); Write(b, 0, 4); }
        public object ReadValue(int depth)
        {
            Check(depth);
            int tag = ReadByte();
            if (tag == 0) return null;
            if (tag == 1) { int b = ReadByte(); if (b > 1) throw Invalid(); return b == 1; }
            if (tag == 2) return unchecked((int)ReadU32());
            if (tag == 3) { ulong n = ((ulong)ReadU32() << 32) | ReadU32(); return unchecked((long)n); }
            if (tag == 4 || tag == 5)
            {
                int n = (int)ReadU32(); if (n > Length - Position) throw Invalid(); byte[] b = new byte[n]; Read(b, 0, n);
                return tag == 4 ? (object)Encoding.UTF8.GetString(b) : b;
            }
            if (tag == 6)
            {
                int n = (int)ReadU32(); if (n > Length - Position) throw Invalid();
                List<object> list = new List<object>(n); for (int i = 0; i < n; i++) list.Add(ReadValue(depth + 1)); return list;
            }
            if (tag == 7)
            {
                int n = (int)ReadU32(); if (n > (Length - Position) / 3) throw Invalid();
                Dictionary<string, object> map = Map();
                for (int i = 0; i < n; i++)
                {
                    int length = (ReadByte() << 8) | ReadByte();
                    if (length > Length - Position) throw Invalid();
                    byte[] key = new byte[length]; Read(key, 0, length); map[Encoding.UTF8.GetString(key)] = ReadValue(depth + 1);
                }
                return map;
            }
            throw Invalid();
        }
        public void WriteValue(object value, int depth)
        {
            Check(depth);
            if (value == null) { WriteByte(0); return; }
            if (value is bool) { WriteByte(1); WriteByte((byte)((bool)value ? 1 : 0)); return; }
            if (value is byte || value is short || value is int || value is uint || value is long || value is ulong)
            {
                long number = value is ulong ? unchecked((long)(ulong)value) : Convert.ToInt64(value);
                if (number >= int.MinValue && number <= int.MaxValue) { WriteByte(2); WriteU32(unchecked((uint)(int)number)); }
                else { WriteByte(3); WriteU32(unchecked((uint)(number >> 32))); WriteU32(unchecked((uint)number)); }
                return;
            }
            if (value is string || value is byte[])
            {
                byte[] data = value is string ? Encoding.UTF8.GetBytes((string)value) : (byte[])value;
                WriteByte((byte)(value is string ? 4 : 5)); WriteU32((uint)data.Length); Write(data, 0, data.Length); return;
            }
            if (value is List<object>)
            {
                List<object> list = (List<object>)value; WriteByte(6); WriteU32((uint)list.Count);
                foreach (object item in list) WriteValue(item, depth + 1); return;
            }
            if (value is Dictionary<string, object>)
            {
                Dictionary<string, object> map = (Dictionary<string, object>)value;
                List<string> keys = new List<string>(map.Keys); keys.Sort(StringComparer.Ordinal);
                WriteByte(7); WriteU32((uint)keys.Count);
                foreach (string key in keys)
                {
                    byte[] kb = Encoding.UTF8.GetBytes(key); if (kb.Length > 65535) throw Invalid();
                    WriteByte((byte)(kb.Length >> 8)); WriteByte((byte)kb.Length); Write(kb, 0, kb.Length); WriteValue(map[key], depth + 1);
                }
                return;
            }
            throw Invalid();
        }
    }

    private static byte[] DefaultSiteBaseId(byte[] psk)
    {
        if (psk == null || psk.Length != 32) throw new ArgumentException("PSK must be 32 bytes.", "psk");
        byte[] i = new byte[8 + psk.Length]; Buffer.BlockCopy(Encoding.ASCII.GetBytes("NNEP2-EP"), 0, i, 0, 8); Buffer.BlockCopy(psk, 0, i, 8, psk.Length);
        return Slice(Sha256(i), 0, 12);
    }
    private static byte[] Sha256(byte[] data) { using (SHA256 sha = SHA256.Create()) return sha.ComputeHash(data); }
    private static byte[] HmacSha256(byte[] key, byte[] data, int offset, int count) { using (HMACSHA256 hmac = new HMACSHA256(key)) return hmac.ComputeHash(data, offset, count); }

    public static byte[] ChaCha20Xor(byte[] key, uint counter, byte[] nonce, byte[] src)
    {
        uint[] s = new uint[16]; uint[] w = new uint[16];
        s[0] = 0x61707865; s[1] = 0x3320646e; s[2] = 0x79622d32; s[3] = 0x6b206574;
        for (int i = 0; i < 8; i++) s[4 + i] = ReadUInt32LE(key, i * 4);
        s[13] = ReadUInt32LE(nonce, 0); s[14] = ReadUInt32LE(nonce, 4); s[15] = ReadUInt32LE(nonce, 8);
        byte[] dst = new byte[src.Length]; byte[] block = new byte[64];
        for (int off = 0; off < src.Length; off += 64)
        {
            s[12] = counter++; Array.Copy(s, w, 16);
            for (int r = 0; r < 10; r++)
            {
                QR(w, 0, 4, 8, 12); QR(w, 1, 5, 9, 13); QR(w, 2, 6, 10, 14); QR(w, 3, 7, 11, 15);
                QR(w, 0, 5, 10, 15); QR(w, 1, 6, 11, 12); QR(w, 2, 7, 8, 13); QR(w, 3, 4, 9, 14);
            }
            for (int i = 0; i < 16; i++) Buffer.BlockCopy(BitConverter.GetBytes(unchecked(w[i] + s[i])), 0, block, i * 4, 4);
            int n = Math.Min(64, src.Length - off); for (int i = 0; i < n; i++) dst[off + i] = (byte)(src[off + i] ^ block[i]);
        }
        return dst;
    }
    private static uint ReadUInt32LE(byte[] b, int o)
    {
        uint value = BitConverter.ToUInt32(b, o);
        return BitConverter.IsLittleEndian ? value : (value >> 24) | ((value >> 8) & 0xff00) | ((value << 8) & 0xff0000) | (value << 24);
    }
    private static void QR(uint[] w, int a, int b, int c, int d)
    {
        unchecked { w[a] += w[b]; w[d] = RotateLeft(w[d] ^ w[a], 16); w[c] += w[d]; w[b] = RotateLeft(w[b] ^ w[c], 12); w[a] += w[b]; w[d] = RotateLeft(w[d] ^ w[a], 8); w[c] += w[d]; w[b] = RotateLeft(w[b] ^ w[c], 7); }
    }
    private static uint RotateLeft(uint x, int n) { return (x << n) | (x >> (32 - n)); }
    private static uint ReadUInt32BE(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }
    private static void WriteUInt32BE(byte[] b, int o, uint v) { b[o] = (byte)(v >> 24); b[o + 1] = (byte)(v >> 16); b[o + 2] = (byte)(v >> 8); b[o + 3] = (byte)v; }
    public static string HexEncode(byte[] b) { StringBuilder sb = new StringBuilder(b.Length * 2); foreach (byte v in b) sb.Append(v.ToString("x2")); return sb.ToString(); }
}
