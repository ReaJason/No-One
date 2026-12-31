using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
#if NET8_MODERN
using System.Buffers;
using System.Runtime.Loader;
#endif

public sealed class NoOneConnector
{
    private static readonly string AllowedEnvNames = "APP_ENV\0HOSTNAME\0OS\0PATH\0HOME\0USER\0LANG\0TEMP\0TMP\0COMPUTERNAME\0PROCESSOR_ARCHITECTURE";
    private static readonly DateTime UnixEpoch = new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc);
    private const int HeaderSize = 48, TagSize = 16, MinFrameSize = 76, MaxFramePayload = 1048576;
    private const byte ProtocolVer = 5, SuiteAes128Gcm = 1, SuiteAes128CtrHmac = 2;
    private const byte ModeUnaryRPC = 0, ModeHandshake = 1, ModeKeepalive = 7, ModePolicySync = 8;
    private const byte FlagResponse = 1, FlagGzip = 8, FlagError = 16;
    private const int MaxPayloadBytes = 262144;
    private const int MaxCachedPlugins = 16;
    private const int MaxCacheBytes = 4194304;
    private const int MaxBlobBytes = 33554432;
    private const int MaxTotalBlobBytes = 67108864;
    private const int MaxActiveBlobs = 8;
    private const int DefaultBlobTtlMs = 600000;
    private const int MaxBlobTtlMs = 900000;
    private const int MaxBlobChunkBytes = 262144;
    private const int CapabilityReactive = 1;
    private const int CapabilityWebSocket = 2;
    private const int CapabilityHTTPDuplex = 4;
    private const int CapabilityWebForms = 8;
    private const int CapabilityASMX = 16;
    private const int DotNetFlagNet45 = 0x0100;
    private const int DotNetFlagNet8 = 0x0200;
    private const int MaxNTLVDepth = 16;
    private const int MaxNTLVElements = 16384;
    private const int ReplaySlots = 256;

#if !NET8_MODERN
    private static readonly Type AlcType = DetectAssemblyLoadContext();
    private static readonly MethodInfo AlcLoadFromStream = AlcType != null ? AlcType.GetMethod("LoadFromStream", new Type[] { typeof(Stream) }) : null;
    private static readonly MethodInfo AlcUnload = AlcType != null ? AlcType.GetMethod("Unload", Type.EmptyTypes) : null;
    private static readonly PropertyInfo AlcIsCollectible = AlcType != null ? AlcType.GetProperty("IsCollectible") : null;
    private static readonly MethodInfo LinkTargetMethod = typeof(FileSystemInfo).GetMethod("ResolveLinkTarget", new Type[] { typeof(bool) });
#endif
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
        public bool Pinned;
        public LinkedListNode<string> LruNode;
    }

    private sealed class BlobEntry
    {
        public string Id;
        public int TotalSize;
        public int Written;
        public byte[] Data;
        public byte[] ExpectedSha256;
        public int TtlMs;
        public long ExpiresAtTicks;
        public bool Ready;
    }

    private sealed class HostBlobBridge
    {
        private readonly NoOneConnector _conn;
        public HostBlobBridge(NoOneConnector conn) { _conn = conn; }
        public override bool Equals(object obj)
        {
            object[] args = obj as object[];
            if (args == null || args.Length < 2) return false;
            string op = args[0] as string;
            string blobId = args[1] as string;
            if (string.IsNullOrEmpty(op) || string.IsNullOrEmpty(blobId)) return false;
            if (op == "release") return _conn.BlobTakeOrRead(blobId, true, null);
            if (args.Length < 3) return false;
            object[] outHolder = args[2] as object[];
            if (outHolder == null || outHolder.Length < 1) return false;
            if (op == "take") return _conn.BlobTakeOrRead(blobId, true, outHolder);
            if (op == "read") return _conn.BlobTakeOrRead(blobId, false, outHolder);
            return false;
        }
        public override int GetHashCode() { return 0x48424231; }
    }

    private readonly byte[] _siteBaseId;
    private readonly byte[] _endpointId;
    private readonly string _bootInstanceId;
    private readonly byte[] _prk;
    private readonly byte[] _magic;
    private readonly byte[] _c2eEnc;
    private readonly byte[] _c2eMac;
    private readonly byte[] _e2cEnc;
    private readonly byte[] _e2cMac;
    private readonly object _c2eCryptoLock = new object();
    private readonly object _e2cCryptoLock = new object();
    private readonly SymmetricAlgorithm _c2eAes;
    private readonly SymmetricAlgorithm _e2cAes;
    private readonly ICryptoTransform _c2eCtr;
    private readonly ICryptoTransform _e2cCtr;
    private readonly HMACSHA256 _c2eHmac;
    private readonly HMACSHA256 _e2cHmac;
    private byte[] _c2eScratch = new byte[4096];
    private byte[] _c2eKeystream = new byte[4096];
    private byte[] _e2cScratch = new byte[4096];
    private byte[] _e2cKeystream = new byte[4096];
#if NET8_MODERN
    private readonly AesGcm _c2eGcm;
    private readonly AesGcm _e2cGcm;
#endif
    private readonly RandomNumberGenerator _rng;
    private readonly string[] _replaySlots = new string[ReplaySlots];
    private readonly object _replayLock = new object();
    private int _replayPos;
    private readonly object _cacheLock = new object();
    private readonly Dictionary<string, PluginEntry> _cache = new Dictionary<string, PluginEntry>();
    private readonly LinkedList<string> _lru = new LinkedList<string>();
    private int _cacheBytes;
    private readonly object _blobLock = new object();
    private readonly Dictionary<string, BlobEntry> _blobs = new Dictionary<string, BlobEntry>();
    private long _totalBlobBytes;
    private readonly Dictionary<string, object> _hostServices = new Dictionary<string, object>();
    private readonly HostBlobBridge _blobBridge;
    private readonly int _runtimeFlags;
    private readonly object _hostHook;
    private readonly object _transportLock = new object();
    private volatile object _muxEngine;
    private object _muxAlc;
    private byte[] _muxSha256;
    private byte[] _bridgeSha256;

    public NoOneConnector(byte[] psk) : this(psk, DefaultSiteBaseId(psk), 0, null) { }

    public NoOneConnector(byte[] psk, byte[] siteBaseId, int flags) : this(psk, siteBaseId, flags, null) { }

    public NoOneConnector(byte[] psk, byte[] siteBaseId, int flags, object hostHook)
    {
        if (psk == null || psk.Length != 32) throw new ArgumentException("bad psk", "psk");
        if (siteBaseId == null || siteBaseId.Length == 0) siteBaseId = DefaultSiteBaseId(psk);
        if (siteBaseId.Length != 12) throw new ArgumentException("bad id", "siteBaseId");
        _siteBaseId = (byte[])siteBaseId.Clone();
        _prk = HmacSha256(siteBaseId, psk, 0, psk.Length);
        byte[][] keys = new byte[5][];
        string[] labels = new string[] { "magic", "c2e/enc", "c2e/mac", "e2c/enc", "e2c/mac" };
        for (int i = 0; i < labels.Length; i++)
        {
            byte[] labelBytes = Encoding.ASCII.GetBytes("nnep5/" + labels[i] + "\u0001");
            keys[i] = HmacSha256(_prk, labelBytes, 0, labelBytes.Length);
        }
        _magic = Slice(keys[0], 0, 2);
        _c2eEnc = Slice(keys[1], 0, 16);
        _c2eMac = keys[2];
        _e2cEnc = Slice(keys[3], 0, 16);
        _e2cMac = keys[4];
        _c2eAes = CreateAesEcb(_c2eEnc);
        _e2cAes = CreateAesEcb(_e2cEnc);
        _c2eCtr = _c2eAes.CreateEncryptor();
        _e2cCtr = _e2cAes.CreateEncryptor();
        _c2eHmac = new HMACSHA256(_c2eMac);
        _e2cHmac = new HMACSHA256(_e2cMac);
#if NET8_MODERN
        _c2eGcm = new AesGcm(_c2eEnc, TagSize);
        _e2cGcm = new AesGcm(_e2cEnc, TagSize);
#endif
        _rng = RandomNumberGenerator.Create();
        _endpointId = new byte[16];
        Buffer.BlockCopy(siteBaseId, 0, _endpointId, 0, 12);
        byte[] rnd = new byte[12];
        _rng.GetBytes(rnd);
        Buffer.BlockCopy(rnd, 0, _endpointId, 12, 4);
        _bootInstanceId = HexEncode(Slice(rnd, 4, 8));
        _blobBridge = new HostBlobBridge(this);
        _runtimeFlags = flags;
        _hostHook = hostHook;
    }

    private static SymmetricAlgorithm CreateAesEcb(byte[] key16)
    {
        SymmetricAlgorithm alg;
#if NET8_MODERN
        alg = Aes.Create();
#else
        try { alg = new AesCryptoServiceProvider(); }
        catch { alg = new RijndaelManaged(); }
#endif
        alg.KeySize = 128;
        alg.BlockSize = 128;
        alg.Mode = CipherMode.ECB;
        alg.Padding = PaddingMode.None;
        alg.Key = key16;
        return alg;
    }

#if !NET8_MODERN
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
#endif

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "shutdown") { ShutdownConnector(); return true; }
        if (ctx.Length < 2) return false;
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
        if (action == "mux_open" || action == "mux_open_duplex" || action == "mux_feed" || action == "mux_close")
        {
            if (action == "mux_close" && _muxEngine == null && ctx.Length >= 2 && ctx[1] is string) return false;
            object mux = _muxEngine;
            return mux != null && mux.Equals(ctx);
        }
        if (action == "_magic" && HasLength(ctx[1], 1))
        {
            ((byte[][])ctx[1])[0] = (byte[])_magic.Clone();
            return true;
        }
        if (action == "_prk" && HasLength(ctx[1], 1))
        {
            ((byte[][])ctx[1])[0] = (byte[])_prk.Clone();
            return true;
        }
        if (action == "_runtime_flags" && HasLength(ctx[1], 1))
        {
            ((int[])ctx[1])[0] = _runtimeFlags;
            return true;
        }
        if (action == "_pack_stateless" && ctx.Length == 8 && ctx[1] is int && ctx[2] is int && ctx[3] is int && HasLength(ctx[7], 1))
        {
            ((byte[][])ctx[7])[0] = PackFrame((int)ctx[1], (int)ctx[2], (int)ctx[3], ctx[4] as byte[], ctx[6] as byte[], ctx[5] as byte[]);
            return ((byte[][])ctx[7])[0] != null;
        }
        if (action == "_unpack_stateless" && ctx.Length >= 4 && ctx[2] is int && HasLength(ctx[3], 6))
        {
            int reqFlags = (ctx.Length >= 5 && (ctx[4] as string) == "duplex") ? 64 : 0;
            byte[] plain, trace, nonce;
            int mode, flags, suite;
            if (!UnpackFrame(ctx[1] as byte[], (int)ctx[2], false, 0, reqFlags, out plain, out mode, out flags, out suite, out trace, out nonce)) return false;
            object[] o = (object[])ctx[3];
            o[0] = plain; o[1] = mode; o[2] = flags; o[3] = suite; o[4] = trace; o[5] = nonce;
            return true;
        }
        if (action == "_unpack_duplex_up" && ctx.Length == 3 && HasLength(ctx[2], 2))
        {
            string ch;
            ulong seq;
            if (!UnpackUp(ctx[1] as byte[], out ch, out seq)) return false;
            object[] o = (object[])ctx[2];
            o[0] = ch; o[1] = seq;
            return true;
        }
        if (action == "_init_len_mask" && ctx.Length == 3 && HasLength(ctx[2], 1))
        {
            byte[] cs = ctx[1] as byte[];
            if (cs == null || cs.Length != 16) return false;
            byte[] lb = Encoding.ASCII.GetBytes("nnep5/duplex/initlen");
            byte[] msg = new byte[lb.Length + 16];
            Buffer.BlockCopy(lb, 0, msg, 0, lb.Length);
            Buffer.BlockCopy(cs, 0, msg, lb.Length, 16);
            ((byte[][])ctx[2])[0] = Slice(HmacSha256(_prk, msg, 0, msg.Length), 0, 4);
            return true;
        }
        if (action == "_dispatch_rpc" && ctx.Length == 4 && HasLength(ctx[2], 1) && HasLength(ctx[3], 1))
        {
            bool isErr;
            byte[] resp = HandleRpcPayload(ctx[1] as byte[], out isErr);
            if (resp == null) return false;
            ((byte[][])ctx[2])[0] = resp;
            ((bool[])ctx[3])[0] = isErr;
            return true;
        }
        if ((action == "_encode_ntlv" || action == "_decode_ntlv") && ctx.Length == 3 && HasLength(ctx[2], 1))
        {
            if (action == "_encode_ntlv") ((object[])ctx[2])[0] = EncodeMap(ctx[1] as Dictionary<string, object>);
            else ((object[])ctx[2])[0] = DecodeMap(ctx[1] as byte[]);
            return ((object[])ctx[2])[0] != null;
        }
        if (action == "_get_cached_plugin" && ctx.Length == 3 && HasLength(ctx[2], 1))
        {
            PluginEntry found = LookupPlugin(ctx[1] as string, "");
            ((object[])ctx[2])[0] = found != null ? found.Instance : null;
            return found != null && found.Instance != null;
        }
        if (action == "_get_stream_plugin") return HandleCoreQuery(ctx);
        if (action == "_is_allowed_file" && ctx.Length >= 3) return IsAllowedPath(ctx[1] as string, ctx[2] as string);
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
        byte[] plain, trace, nonce;
        int mode, flags, suite;
        if (!UnpackFrame(wire, nowUnixSec == 0 ? CurrentUnixSec() : nowUnixSec, false, 96, 0, out plain, out mode, out flags, out suite, out trace, out nonce)) return null;
        if (mode != ModeUnaryRPC && mode != ModeHandshake && mode != ModeKeepalive) return null;
        return HandleDecodedFrame(mode, flags, suite, plain, trace);
    }

    private Dictionary<string, object> EvalDecoded(int mode, Dictionary<string, object> req)
    {
        Dictionary<string, object> resp;
        try { resp = mode == ModeHandshake ? Handshake(req) : Dispatch(req); }
        catch (Exception ex) { resp = Error("dispatch_failed", DescribeError(ex)); }
        resp["boot_instance_id"] = _bootInstanceId;
        return resp;
    }

    private byte[] HandleDecodedFrame(int mode, int flags, int suite, byte[] plain, byte[] trace)
    {
        if (mode == ModeKeepalive) return PackResponse(mode, flags | FlagResponse, suite, trace, new byte[0]);
        Dictionary<string, object> req = DecodeMap(plain);
        if (req == null) return null;
        Dictionary<string, object> resp = EvalDecoded(mode, req);
        int outFlags = FlagResponse | (GetString(resp, "status") == "error" ? FlagError : 0);
        byte[] encoded = EncodeMap(resp);
        if (mode == ModeUnaryRPC && encoded != null && encoded.Length >= 1024)
        {
            byte[] gz = TryGzip(encoded);
            if (gz != null) { encoded = gz; outFlags |= FlagGzip; }
        }
        return PackResponse(mode, outFlags, suite, trace, encoded);
    }

    private byte[] HandleRpcPayload(byte[] plain, out bool isError)
    {
        isError = false;
        Dictionary<string, object> req = DecodeMap(plain);
        if (req == null) return null;
        Dictionary<string, object> resp = EvalDecoded(ModeUnaryRPC, req);
        isError = GetString(resp, "status") == "error";
        return EncodeMap(resp);
    }

    private static bool SuiteOk(int s)
    {
#if NET8_MODERN
        return s == SuiteAes128Gcm || s == SuiteAes128CtrHmac;
#else
        return s == SuiteAes128CtrHmac;
#endif
    }

    private static byte[] Aad(byte dom, byte dir, byte s, int n, byte[] o)
    {
        byte[] a = new byte[19];
        a[0] = dom; a[1] = dir; a[2] = s;
        WriteUInt32BE(a, 3, (uint)n);
        Buffer.BlockCopy(o, 0, a, 7, 12);
        return a;
    }

    private static byte[] Hmac2(HMACSHA256 h, byte[] aad, byte[] d, int o, int l)
    {
        h.Initialize();
        h.TransformBlock(aad, 0, aad.Length, null, 0);
        h.TransformFinalBlock(d, o, l);
        return h.Hash;
    }

    private byte[] OpenEnv(byte dom, bool r, int al, byte[] w, int cl, out int ms)
    {
        ms = 0;
        byte dir = r ? (byte)1 : (byte)0;
        byte[] outer = Slice(w, 0, 12);
        lock (r ? _e2cCryptoLock : _c2eCryptoLock)
        {
#if NET8_MODERN
            byte[] a1 = Aad(dom, dir, SuiteAes128Gcm, al, outer);
            try
            {
                byte[] d1 = new byte[cl];
                (r ? _e2cGcm : _c2eGcm).Decrypt(w.AsSpan(0, 12), w.AsSpan(12, cl), w.AsSpan(12 + cl, TagSize), d1.AsSpan(), a1.AsSpan());
                ms = SuiteAes128Gcm;
                return d1;
            }
            catch { }
#endif
            byte[] a2 = Aad(dom, dir, SuiteAes128CtrHmac, al, outer);
            byte[] exp = Hmac2(r ? _e2cHmac : _c2eHmac, a2, w, 12, cl);
            int diff = 0, to = 12 + cl;
            for (int i = 0; i < TagSize; i++) diff |= w[to + i] ^ exp[i];
            if (diff != 0) return null;
            byte[] d2 = new byte[cl];
            CtrTransform(r, outer, w, 12, d2, 0, cl);
            ms = SuiteAes128CtrHmac;
            return d2;
        }
    }

    private bool UnpackUp(byte[] w, out string ch, out ulong seq)
    {
        ch = null; seq = 0;
        if (w == null || w.Length < 52 || w.Length > 5242880) return false;
        int ms;
        byte[] p = OpenEnv(0x51, false, w.Length - 52, w, 24, out ms);
        if (p == null) return false;
        ch = HexEncode(Slice(p, 0, 16));
        seq = ((ulong)ReadUInt32BE(p, 16) << 32) | ReadUInt32BE(p, 20);
        return true;
    }

    private bool UnpackFrame(byte[] wire, int now, bool response, int rejectFlags, int requireFlags, out byte[] plain, out int mode, out int flags, out int suite, out byte[] trace, out byte[] nonce)
    {
        plain = null; mode = 0; flags = 0; suite = 0; trace = null; nonce = null;
        if (wire == null || wire.Length < MinFrameSize || wire.Length > MinFrameSize + MaxFramePayload) return false;
        int ctLen = wire.Length - 28;
        int matched;
        byte[] inner = OpenEnv(0x50, response, ctLen, wire, ctLen, out matched);
        if (inner == null || inner.Length < HeaderSize) return false;
        if (inner[0] != _magic[0] || inner[1] != _magic[1] || (inner[2] >> 4) != ProtocolVer) return false;
        mode = inner[2] & 15;
        if (mode > ModePolicySync) return false;
        flags = inner[3];
        if (((flags & FlagResponse) != 0) != response) return false;
        if ((flags & rejectFlags) != 0 || (flags & requireFlags) != requireFlags) return false;
        suite = inner[4];
        if (suite != matched || !SuiteOk(suite)) return false;
        int len = (inner[5] << 16) | (inner[6] << 8) | inner[7];
        if (len > MaxFramePayload || inner.Length != HeaderSize + len) return false;
        if (!BytesMatch(inner, 8, _siteBaseId)) return false;
        if (Math.Abs((long)(uint)now - ReadUInt32BE(inner, 24)) > 120) return false;
        nonce = Slice(inner, 24, 12);
        if (!response && !RecordReplay(nonce)) return false;
        byte[] dec = Slice(inner, HeaderSize, len);
        if ((flags & FlagGzip) != 0 && dec.Length > 0)
        {
            dec = GunzipBounded(dec, MaxFramePayload);
            if (dec == null) return false;
        }
        trace = Slice(inner, 36, 12);
        plain = dec;
        return true;
    }

    private static byte[] GunzipBounded(byte[] data, int maxOut)
    {
        try
        {
            using (MemoryStream src = new MemoryStream(data, false))
            using (GZipStream gz = new GZipStream(src, CompressionMode.Decompress))
            using (MemoryStream dst = new MemoryStream())
            {
                byte[] buf = new byte[4096];
                int n, total = 0;
                while ((n = gz.Read(buf, 0, buf.Length)) > 0)
                {
                    total += n;
                    if (total > maxOut) return null;
                    dst.Write(buf, 0, n);
                }
                return dst.ToArray();
            }
        }
        catch { return null; }
    }

    private static int PopCount64(ulong v)
    {
        v = v - ((v >> 1) & 0x5555555555555555UL);
        v = (v & 0x3333333333333333UL) + ((v >> 2) & 0x3333333333333333UL);
        return (int)((((v + (v >> 4)) & 0x0F0F0F0F0F0F0F0FUL) * 0x0101010101010101UL) >> 56);
    }

    private static byte[] TryGzip(byte[] plain)
    {
        if (plain == null || plain.Length < 1024) return null;
        ulong s0 = 0, s1 = 0, s2 = 0, s3 = 0;
        int mid = (plain.Length - 128) >> 1;
        for (int i = 0; i < 256; i++)
        {
            int v = plain[i < 128 ? i : mid + i - 128];
            ulong bit = 1UL << (v & 63);
            int g = v >> 6;
            if (g == 0) s0 |= bit;
            else if (g == 1) s1 |= bit;
            else if (g == 2) s2 |= bit;
            else s3 |= bit;
        }
        if (PopCount64(s0) + PopCount64(s1) + PopCount64(s2) + PopCount64(s3) > 136) return null;
        try
        {
            using (MemoryStream dst = new MemoryStream(plain.Length >> 1))
            {
#if NET8_MODERN
                using (GZipStream gz = new GZipStream(dst, CompressionLevel.Fastest, true))
#else
                using (GZipStream gz = new GZipStream(dst, CompressionMode.Compress, true))
#endif
                {
                    gz.Write(plain, 0, plain.Length);
                }
                if (dst.Length <= (plain.Length * 85L) / 100L) return dst.ToArray();
            }
        }
        catch { }
        return null;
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

    private byte[] PackResponse(int mode, int flags, int suite, byte[] trace, byte[] plain)
    {
        if (plain.Length > MaxFramePayload) throw new InvalidOperationException("too big");
        byte[] nonce = new byte[12];
        _rng.GetBytes(nonce);
        WriteUInt32BE(nonce, 0, (uint)CurrentUnixSec());
        return PackFrame(mode, flags, suite, trace, plain, nonce);
    }

    private byte[] PackFrame(int mode, int flags, int suite, byte[] trace, byte[] plain, byte[] nonce)
    {
        if (!SuiteOk(suite)) return null;
        if (plain == null) plain = new byte[0];
        int len = plain.Length;
        if (len > MaxFramePayload || nonce == null || nonce.Length != 12) return null;
        byte[] outer = new byte[12];
        _rng.GetBytes(outer);
        byte[] inner = new byte[HeaderSize + len];
        inner[0] = _magic[0];
        inner[1] = _magic[1];
        inner[2] = (byte)((ProtocolVer << 4) | (mode & 15));
        inner[3] = (byte)flags;
        inner[4] = (byte)suite;
        inner[5] = (byte)(len >> 16);
        inner[6] = (byte)(len >> 8);
        inner[7] = (byte)len;
        Buffer.BlockCopy(_endpointId, 0, inner, 8, 16);
        Buffer.BlockCopy(nonce, 0, inner, 24, 12);
        if (trace != null && trace.Length >= 12) Buffer.BlockCopy(trace, 0, inner, 36, 12);
        if (len > 0) Buffer.BlockCopy(plain, 0, inner, HeaderSize, len);
        bool isResp = (flags & FlagResponse) != 0;
        byte[] frame = new byte[28 + inner.Length];
        Buffer.BlockCopy(outer, 0, frame, 0, 12);
        byte[] aad = Aad(0x50, isResp ? (byte)1 : (byte)0, (byte)suite, inner.Length, outer);
        lock (isResp ? _e2cCryptoLock : _c2eCryptoLock)
        {
#if NET8_MODERN
            if (suite == SuiteAes128Gcm)
                (isResp ? _e2cGcm : _c2eGcm).Encrypt(outer.AsSpan(), inner.AsSpan(), frame.AsSpan(12, inner.Length), frame.AsSpan(12 + inner.Length, TagSize), aad.AsSpan());
            else
#endif
            {
                CtrTransform(isResp, outer, inner, 0, frame, 12, inner.Length);
                Buffer.BlockCopy(Hmac2(isResp ? _e2cHmac : _c2eHmac, aad, frame, 12, inner.Length), 0, frame, 12 + inner.Length, TagSize);
            }
        }
        return frame;
    }

    private void CtrTransform(bool isResp, byte[] nonce, byte[] src, int srcOff, byte[] dst, int dstOff, int len)
    {
        if (len <= 0) return;
        if (isResp) AesCtrXor(_e2cCtr, nonce, src, srcOff, dst, dstOff, len, ref _e2cScratch, ref _e2cKeystream);
        else AesCtrXor(_c2eCtr, nonce, src, srcOff, dst, dstOff, len, ref _c2eScratch, ref _c2eKeystream);
    }

    private static void AesCtrXor(ICryptoTransform ecb, byte[] nonce12, byte[] src, int srcOff, byte[] dst, int dstOff, int len, ref byte[] ctrBuf, ref byte[] ksBuf)
    {
        int blocks = (len + 15) >> 4;
        int padded = blocks << 4;
        if (ctrBuf.Length < padded)
        {
            ctrBuf = new byte[padded];
            ksBuf = new byte[padded];
        }
        uint counter = 1;
        for (int b = 0, off = 0; b < blocks; b++, off += 16, counter++)
        {
            Buffer.BlockCopy(nonce12, 0, ctrBuf, off, 12);
            ctrBuf[off + 12] = (byte)(counter >> 24);
            ctrBuf[off + 13] = (byte)(counter >> 16);
            ctrBuf[off + 14] = (byte)(counter >> 8);
            ctrBuf[off + 15] = (byte)counter;
        }
        int done = 0;
        while (done < padded)
        {
            int n = ecb.TransformBlock(ctrBuf, done, padded - done, ksBuf, done);
            if (n <= 0) throw new CryptographicException("aes err");
            done += n;
        }
        for (int i = 0; i < len; i++) dst[dstOff + i] = (byte)(src[srcOff + i] ^ ksBuf[i]);
    }

    private Dictionary<string, object> Dispatch(Dictionary<string, object> req)
    {
        string op = GetString(req, "op");
        if (op == "handshake") return Handshake(req);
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
        if (op == "plugin_pin") return HandlePluginPin(req);
        if (op == "plugin_unload")
        {
            string pluginId = GetString(req, "plugin_id");
            bool internalCall = GetBool(req, "internal", false);
            if (IsInternalPluginId(pluginId) && !internalCall) return Error("internal_plugin", "internal");
            return Success(Map().A("unloaded", UnloadPlugins(pluginId, internalCall)));
        }
        if (op == "blob_begin") return HandleBlobBegin(req);
        if (op == "blob_append") return HandleBlobAppend(req);
        if (op == "blob_abort") return HandleBlobAbort(req);
        return Error("unknown_op", "unsupported");
    }

    private Dictionary<string, object> StageTransport(Dictionary<string, object> request)
    {
        if ((_runtimeFlags & (CapabilityReactive | CapabilityHTTPDuplex)) == 0) return Error("capability_unsupported", "unsupported");
        lock (_transportLock)
        {
            byte[] muxPayload = GetBytes(request, "mux_payload");
            byte[] muxDigest = GetBytes(request, "mux_sha256");
            byte[] bridgePayload = GetBytes(request, "bridge_payload");
            byte[] bridgeDigest = GetBytes(request, "bridge_sha256");
            if (muxPayload == null || muxPayload.Length == 0 || muxDigest == null || muxDigest.Length != 32 || !ConstantTimeEquals(Sha256(muxPayload), muxDigest))
                return Error("digest_mismatch", "mux sha256");
            if (bridgePayload != null && (bridgeDigest == null || bridgeDigest.Length != 32 || !ConstantTimeEquals(Sha256(bridgePayload), bridgeDigest)))
                return Error("digest_mismatch", "bridge sha256");
            if (bridgePayload == null && bridgeDigest != null)
                return Error("digest_mismatch", "bridge payload");
            if ((_hostHook == null && (bridgePayload != null || (_runtimeFlags & CapabilityReactive) == 0)) || (bridgePayload != null && (_runtimeFlags & CapabilityReactive) == 0))
                return Error("stage_failed", "no bridge");

            bool sameMux = _muxEngine != null && ConstantTimeEquals(_muxSha256, muxDigest);
            bool sameBridge = _bridgeSha256 == null ? bridgeDigest == null : ConstantTimeEquals(_bridgeSha256, bridgeDigest);
            if (sameMux && sameBridge) return TransportResponse(true);

            if (_muxEngine != null) ReleaseMuxEngine(_muxEngine, _muxAlc);

            object alc = null;
            object mux = null;
            try
            {
                Assembly assembly = LoadAssemblyBytes(muxPayload, out alc);
                string entry = GetString(request, "mux_class");
                if (entry.Length == 0) entry = "NoOneMuxEngine";
                mux = assembly.CreateInstance(entry);
                if (mux == null || !mux.Equals(new object[] { "mux_init", this })) throw new InvalidOperationException("mux init");
                object[] install = (_runtimeFlags & CapabilityReactive) == 0
                    ? new object[] { "install_ashx_bridge", assembly.GetType("NoOneAshxStreamBridge", true) }
                    : bridgePayload == null ? null : new object[] { "install_bridge", GetString(request, "bridge_class"), bridgePayload, this };
                if (install != null && !_hostHook.Equals(install)) throw new InvalidOperationException("bridge init");
                _muxEngine = mux;
                _muxAlc = alc;
                _muxSha256 = (byte[])muxDigest.Clone();
                _bridgeSha256 = bridgeDigest != null ? (byte[])bridgeDigest.Clone() : null;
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
        _muxSha256 = null;
        _bridgeSha256 = null;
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

    private void ShutdownConnector()
    {
        UnstageTransport();
        UnloadPlugins("*", true);
        ClearBlobs();
        lock (_c2eCryptoLock)
        {
#if NET8_MODERN
            DisposeAll(_c2eCtr, _c2eAes, _c2eHmac, _c2eGcm);
#else
            DisposeAll(_c2eCtr, _c2eAes, _c2eHmac);
#endif
        }
        lock (_e2cCryptoLock)
        {
#if NET8_MODERN
            DisposeAll(_e2cCtr, _e2cAes, _e2cHmac, _e2cGcm);
#else
            DisposeAll(_e2cCtr, _e2cAes, _e2cHmac);
#endif
        }
        DisposeAll(_rng);
    }

    private static void DisposeAll(params object[] items)
    {
        for (int i = 0; i < items.Length; i++)
        {
            IDisposable d = items[i] as IDisposable;
            if (d != null) try { d.Dispose(); } catch { }
        }
    }

    private Dictionary<string, object> TransportResponse(bool staged)
    {
        return Success(Map().A("stream_staged", staged).A("capabilities", Capabilities()));
    }

    private static Assembly LoadAssemblyBytes(byte[] payload, out object alc)
    {
        return LoadAssemblyBytes(payload, true, out alc);
    }

    private static Assembly LoadAssemblyBytes(byte[] payload, bool collectible, out object alc)
    {
#if NET8_MODERN
        AssemblyLoadContext ctx = new AssemblyLoadContext("ext-mod-" + Interlocked.Increment(ref AlcSeq), collectible);
        alc = ctx;
        return ctx.LoadFromStream(new MemoryStream(payload, false));
#else
        alc = null;
        if (AlcType != null)
        {
            alc = Activator.CreateInstance(AlcType, new object[] { "ext-mod-" + Interlocked.Increment(ref AlcSeq), collectible });
            return (Assembly)AlcLoadFromStream.Invoke(alc, new object[] { new MemoryStream(payload, false) });
        }
        return Assembly.Load(payload);
#endif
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
        if (GetInt(request, "ver", 0) != ProtocolVer) return Error("unsupported_version", "bad ver");
        SweepExpiredBlobs();
        Dictionary<string, object> result = Success(Map());
        result["runtime"] = RuntimeInfo();
        result["capabilities"] = Capabilities();
        result["limits"] = Map().A("max_payload_bytes", MaxPayloadBytes).A("max_cache_bytes", MaxCacheBytes).A("max_cached_plugins", MaxCachedPlugins);
        result["cached_plugins"] = CachedPluginList();
        result["builtin_apis"] = new List<object> { "sys.env_probe" };
        return result;
    }

    private Dictionary<string, object> Capabilities()
    {
        bool webSocket = ((_runtimeFlags & CapabilityWebSocket) != 0 || ((_runtimeFlags & CapabilityHTTPDuplex) != 0 && (_runtimeFlags & DotNetFlagNet45) != 0)) && _hostHook != null;
        bool reactive = (_runtimeFlags & CapabilityReactive) != 0 && _hostHook != null;
#if NET8_MODERN
        List<object> suites = new List<object> { 1, 2 };
#else
        List<object> suites = new List<object> { 2 };
#endif
        return Map()
            .A("memory_resident", true)
#if NET8_MODERN
            .A("local_cache_store", "collectible_alc")
#else
            .A("local_cache_store", AlcType != null ? "collectible_alc" : "appdomain_mem")
#endif
            .A("websocket_upgrade", webSocket)
            .A("http2_trailers", reactive)
            .A("chunked_streaming", (_runtimeFlags & (CapabilityHTTPDuplex | CapabilityReactive)) != 0)
            .A("reverse_outbound", false)
            .A("stream_staged", _muxEngine != null)
            .A("host_track", HostTrack())
            .A("runtime_tier", RuntimeTier())
            .A("gzip_supported", true)
            .A("cipher_suites", suites)
            .A("host_ctx", true)
            .A("blob_stage", true)
            .A("plugin_pin", true)
            .A("host_id", "host_" + _bootInstanceId);
    }

    private string RuntimeTier()
    {
#if NET8_MODERN
        return "net8";
#else
        if ((_runtimeFlags & DotNetFlagNet8) != 0) return "net8";
        if ((_runtimeFlags & DotNetFlagNet45) != 0) return "net45";
        return "net35";
#endif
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
#if NET8_MODERN
        string desc = RuntimeInformation.OSDescription;
        string os = RuntimeInformation.IsOSPlatform(OSPlatform.Windows) ? desc
            : (RuntimeInformation.IsOSPlatform(OSPlatform.OSX) ? "Darwin " + desc
            : (RuntimeInformation.IsOSPlatform(OSPlatform.Linux) ? "Linux " + desc : desc));
        Architecture pa = RuntimeInformation.ProcessArchitecture;
        string arch = pa == Architecture.X64 ? "amd64"
            : (pa == Architecture.X86 ? "x86"
            : (pa == Architecture.Arm64 ? "arm64" : pa.ToString().ToLowerInvariant()));
#else
        string os = DetectNet35Os();
        string arch = DetectNet35Arch();
#endif
        return Map()
            .A("language", "dotnet")
            .A("version", Environment.Version.ToString())
            .A("container", "dotnet")
            .A("os", os)
            .A("arch", arch)
            .A("work_dir", Environment.CurrentDirectory)
            .A("path_sep", Path.DirectorySeparatorChar.ToString())
            .A("worker_model", "resident")
            .A("reactive", (_runtimeFlags & CapabilityReactive) != 0);
    }

#if !NET8_MODERN
    private static string DetectNet35Os()
    {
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
    }

    private static string DetectNet35Arch()
    {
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
    }
#endif

    private List<object> CachedPluginList()
    {
        List<object> list = new List<object>();
        lock (_cacheLock) foreach (string key in _lru) list.Add(key);
        return list;
    }

    private Dictionary<string, object> HandleAPI(string method, Dictionary<string, object> args)
    {
        if (method == "sys.env_probe") return EnvironmentProbe();
        return Error("invalid_method", "bad api");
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
            if (drive.IsReady) { total = drive.TotalSize; free = drive.AvailableFreeSpace; }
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
                bool ready = false, denied = false;
                try { ready = drives[i].IsReady; }
                catch (UnauthorizedAccessException) { denied = true; }
                catch { continue; }
                if (!ready && !denied) continue;
                long dt = 0, df = 0;
                if (ready) { try { dt = drives[i].TotalSize; df = drives[i].AvailableFreeSpace; } catch { } }
                mounts.Add(Map().A("path", dn).A("total_bytes", dt).A("free_bytes", df));
            }
        }
        catch { }
        if (mounts.Count == 0 && !string.IsNullOrEmpty(mount)) mounts.Add(Map().A("path", mount).A("total_bytes", total).A("free_bytes", free));
        Dictionary<string, object> data = Map()
            .A("runtime", runtime)
            .A("language", runtime["language"])
            .A("version", runtime["version"])
            .A("os", runtime["os"])
            .A("arch", runtime["arch"])
            .A("work_dir", workDir)
            .A("path_sep", runtime["path_sep"])
            .A("env", env)
            .A("environment", env)
            .A("memory_bytes", GC.GetTotalMemory(false))
            .A("disk_total_bytes", total)
            .A("disk_free_bytes", free)
            .A("mounts", mounts)
            .A("temp_dir", Path.GetTempPath());
        return Success(Map().A("data", data));
    }

    private static bool IsAllowedPath(string path, string roots)
    {
        if (string.IsNullOrEmpty(roots) || roots.Trim().Length == 0) return true;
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
        string cur = Path.GetFullPath(path);
        for (int hop = 0; hop < 32; hop++)
        {
            string next = ResolveCanonicalOnce(cur);
            if (string.IsNullOrEmpty(next) || next == cur) break;
            cur = next;
        }
        return cur;
    }

    private static string ResolveCanonicalOnce(string full)
    {
        string direct = TryResolveLinkTarget(full);
        if (!string.IsNullOrEmpty(direct) && direct != full) return direct;
        List<string> tail = new List<string>();
        string current = full;
        while (true)
        {
            string parent = Path.GetDirectoryName(current);
            if (string.IsNullOrEmpty(parent) || parent == current) break;
            tail.Insert(0, Path.GetFileName(current));
            current = parent;
            string resolved = TryResolveLinkTarget(current);
            if (string.IsNullOrEmpty(resolved) || resolved == current) continue;
            for (int i = 0; i < tail.Count; i++) resolved = Path.Combine(resolved, tail[i]);
            return Path.GetFullPath(resolved);
        }
        return direct ?? full;
    }

#if NET8_MODERN
    private static string TryResolveLinkTarget(string path)
    {
        try
        {
            FileSystemInfo info = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
            FileSystemInfo target = info.ResolveLinkTarget(true);
            if (target != null) return Path.GetFullPath(target.FullName);
            string link = info.LinkTarget;
            if (!string.IsNullOrEmpty(link))
            {
                string dir = Path.GetDirectoryName(path);
                return Path.GetFullPath(Path.IsPathRooted(link) || string.IsNullOrEmpty(dir) ? link : Path.Combine(dir, link));
            }
        }
        catch { }
        return null;
    }
#else
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr CreateFileW(string path, int access, int share, IntPtr sec, int disp, int flags, IntPtr tmpl);
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandleW(IntPtr h, StringBuilder buf, uint len, uint flags);
    [DllImport("kernel32.dll")]
    private static extern bool CloseHandle(IntPtr h);

    private static string TryResolveLinkTarget(string path)
    {
        try
        {
            if (LinkTargetMethod != null)
            {
                FileSystemInfo info = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
                FileSystemInfo target = LinkTargetMethod.Invoke(info, new object[] { true }) as FileSystemInfo;
                return target == null ? null : Path.GetFullPath(target.FullName);
            }
            if (Path.DirectorySeparatorChar == '\\')
            {
                IntPtr h = CreateFileW(path, 0, 7, IntPtr.Zero, 3, 0x02000000, IntPtr.Zero);
                if (h != IntPtr.Zero && h != new IntPtr(-1))
                {
                    try
                    {
                        StringBuilder sb = new StringBuilder(260);
                        uint n = GetFinalPathNameByHandleW(h, sb, (uint)sb.Capacity, 0);
                        if (n >= sb.Capacity) { sb = new StringBuilder((int)n + 1); n = GetFinalPathNameByHandleW(h, sb, (uint)sb.Capacity, 0); }
                        if (n > 0)
                        {
                            string s = sb.ToString();
                            if (s.StartsWith(@"\\?\UNC\", StringComparison.OrdinalIgnoreCase)) s = @"\\" + s.Substring(8);
                            else if (s.StartsWith(@"\\?\", StringComparison.OrdinalIgnoreCase)) s = s.Substring(4);
                            return Path.GetFullPath(s);
                        }
                    }
                    finally { CloseHandle(h); }
                }
            }
        }
        catch { }
        return null;
    }
#endif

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

    private static bool VerifyPayloadSha(byte[] payload, Dictionary<string, object> req, out string shaHex)
    {
        byte[] sha = Sha256(payload);
        byte[] expected = GetBytes(req, "sha256");
        shaHex = HexEncode(sha);
        return expected == null || expected.Length == 0 || (expected.Length == 32 && ConstantTimeEquals(sha, expected));
    }

    private Dictionary<string, object> HandlePluginLoad(Dictionary<string, object> req)
    {
        string id = GetString(req, "plugin_id");
        string ver = GetString(req, "plugin_ver");
        if (IsInternalPluginId(id) && !GetBool(req, "internal", false))
            return Error("internal_plugin", "internal");
        byte[] payload = GetBytes(req, "payload");
        if (IsValidId(id) && IsValidIdentifier(ver, 32) && payload != null && payload.Length > 0 && payload.Length <= MaxPayloadBytes)
        {
            string shaHex;
            if (!VerifyPayloadSha(payload, req, out shaHex)) return Error("load_failed", "sha256 mismatch");
            PluginEntry existing = LookupPlugin(id, ver);
            if (existing != null && string.Equals(existing.Sha256Hex, shaHex, StringComparison.OrdinalIgnoreCase))
            {
                bool pinned;
                lock (_cacheLock)
                {
                    if (req.ContainsKey("pinned")) existing.Pinned = GetBool(req, "pinned", false);
                    pinned = existing.Pinned;
                }
                return Success(Map().A("plugin_id", existing.Id).A("plugin_ver", existing.Version).A("already_loaded", true).A("pinned", pinned));
            }
        }
        PluginEntry entry;
        string message = LoadOrFetchPlugin(req, true, out entry);
        if (message != null) return Error("load_failed", message);
        return Success(Map().A("plugin_id", entry.Id).A("plugin_ver", entry.Version).A("already_loaded", false).A("pinned", entry.Pinned));
    }

    private Dictionary<string, object> HandlePluginExec(Dictionary<string, object> req)
    {
        string id = GetString(req, "plugin_id");
        if (!IsValidId(id)) return Error("invalid_plugin_id", "bad id");
        if (IsInternalPluginId(id) && !GetBool(req, "internal", false))
            return Error("internal_plugin", "internal");
        string ver = GetString(req, "plugin_ver");
        PluginEntry entry = LookupPlugin(id, ver);
        bool ephemeral = false;
        byte[] payload = GetBytes(req, "payload");
        byte[] expectedSha = GetBytes(req, "sha256");
        bool cachePayload = GetBool(req, "cache", false);
        if (payload != null && payload.Length > 0 && !cachePayload) entry = null;
        if (payload != null && payload.Length > 0)
        {
            string actualHex;
            if (!VerifyPayloadSha(payload, req, out actualHex)) return Error("load_failed", "sha256 mismatch");
            if (entry != null && !string.Equals(entry.Sha256Hex, actualHex, StringComparison.OrdinalIgnoreCase))
                entry = null;
        }
        else if (entry != null && expectedSha != null && expectedSha.Length == 32 &&
            !string.Equals(entry.Sha256Hex, HexEncode(expectedSha), StringComparison.OrdinalIgnoreCase))
        {
            return Error("plugin_version_mismatch", "sha256 differs");
        }
        if (entry == null && payload != null && payload.Length > 0)
        {
            string failure = LoadOrFetchPlugin(req, cachePayload, out entry);
            if (failure != null) return Error("load_failed", failure);
            ephemeral = !cachePayload;
        }
        else if (entry != null && req.ContainsKey("pinned"))
        {
            bool pinFlag = GetBool(req, "pinned", false);
            lock (_cacheLock) entry.Pinned = pinFlag;
        }
        if (entry == null) return Error("plugin_not_staged", "not staged");
        Dictionary<string, object> args = GetMap(req, "args") ?? Map();
        Dictionary<string, object> o = Map();
        Stopwatch sw = Stopwatch.StartNew();
        try
        {
            bool needsHostHook = MatchId(id, "dotnet.container", true) || string.Equals(id, "dotnet.config_audit", StringComparison.OrdinalIgnoreCase);
            Dictionary<string, object> hostCtx = BuildHostCtx(id);
            object[] invocation = needsHostHook
                ? new object[] { "exec", args, o, _hostHook, hostCtx }
                : new object[] { "exec", args, o, hostCtx };
            if (!entry.Instance.Equals(invocation)) return Error("abi_mismatch", "abi mismatch");
        }
        catch (Exception ex) { return Error("exec_failed", DescribeError(ex)); }
        finally { if (ephemeral) DisposeEntry(entry); }
        if (!ephemeral) Interlocked.Increment(ref entry.Hits);
        return Success(Map().A("data", o).A("plugin_id", entry.Id).A("plugin_ver", entry.Version).A("duration_ms", sw.ElapsedMilliseconds));
    }

    private Dictionary<string, object> BuildHostCtx(string pluginId)
    {
        return Map()
            .A("host_id", "host_" + _bootInstanceId)
            .A("plugin_id", pluginId)
            .A("services", _hostServices)
            .A("blob", _blobBridge);
    }

    private Dictionary<string, object> HandlePluginPin(Dictionary<string, object> req)
    {
        SweepExpiredBlobs();
        string pluginId = GetString(req, "plugin_id");
        if (!IsValidId(pluginId)) return Error("invalid_plugin_id", "bad id");
        bool pinned = GetBool(req, "pinned", false);
        PluginEntry matched = null;
        lock (_cacheLock)
        {
            foreach (PluginEntry candidate in _cache.Values)
            {
                if (candidate.Id == pluginId || (candidate.Id + "@" + candidate.Version) == pluginId)
                {
                    candidate.Pinned = pinned;
                    if (candidate.LruNode != null) TouchEntry(candidate);
                    matched = candidate;
                }
            }
        }
        if (matched == null) return Error("plugin_not_staged", "not staged");
        return Success(Map().A("plugin_id", matched.Id).A("pinned", pinned));
    }

    private Dictionary<string, object> HandlePluginList()
    {
        SweepExpiredBlobs();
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
                        .A("hits", Interlocked.Read(ref item.Hits))
                        .A("sha256", item.Sha256Hex ?? "")
                        .A("pinned", item.Pinned));
                }
            }
        }
        return Success(Map()
            .A("runtime", "dotnet " + Environment.Version)
#if NET8_MODERN
            .A("cache_mode", "collectible_alc")
#else
            .A("cache_mode", AlcType != null ? "collectible_alc" : "appdomain_mem")
#endif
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
        if (!IsValidId(id) || !IsValidIdentifier(ver, 32)) return "bad id";
        byte[] payload = GetBytes(req, "payload");
        if (payload == null || payload.Length == 0 || payload.Length > MaxPayloadBytes) return "bad payload";
        string shaHex;
        if (!VerifyPayloadSha(payload, req, out shaHex)) return "sha256 mismatch";
        try { entry = InstantiatePlugin(id, ver, payload, GetString(req, "entry")); }
        catch (Exception ex) { return DescribeError(ex); }
        entry.Sha256Hex = shaHex;
        if (!cache) return null;
        entry.Pinned = GetBool(req, "pinned", false);
        List<PluginEntry> dispose = new List<PluginEntry>();
        bool stored;
        lock (_cacheLock) stored = PutPlugin(entry, dispose);
        if (!stored) { DisposeEntry(entry); return "cache full"; }
        DisposeEntries(dispose);
        return null;
    }

    private int UnloadPlugins(string id, bool includeInternal)
    {
        List<PluginEntry> dispose = new List<PluginEntry>();
        lock (_cacheLock)
        {
            List<string> keys = new List<string>(_cache.Keys);
            foreach (string key in keys)
            {
                PluginEntry removed = _cache[key];
                if (id == "*")
                {
                    if (!includeInternal && removed != null && (removed.Pinned || IsInternalPluginId(removed.Id) || IsPersistentNativePluginId(removed.Id))) continue;
                    dispose.Add(removed);
                    RemoveEntry(key, removed);
                }
                else if (key == id || key.StartsWith(id + "@"))
                {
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
        _lru.AddLast(entry.LruNode);
    }

    private void RemoveEntry(string key, PluginEntry entry)
    {
        _cache.Remove(key);
        if (entry.LruNode != null) { _lru.Remove(entry.LruNode); entry.LruNode = null; }
        _cacheBytes -= entry.SizeBytes;
    }

    private bool PutPlugin(PluginEntry entry, List<PluginEntry> dispose)
    {
        string key = entry.Id + "@" + entry.Version;
        bool isInternal = IsInternalPluginId(entry.Id);
        int usedCount = 0, usedBytes = 0;
        List<string> evictions = new List<string>();
        foreach (string k in _lru)
        {
            PluginEntry item = _cache[k];
            if (k == key || (isInternal && string.Equals(item.Id, entry.Id, StringComparison.OrdinalIgnoreCase)))
            {
                evictions.Add(k);
                continue;
            }
            if (IsInternalPluginId(item.Id)) continue;
            usedCount++;
            usedBytes += item.SizeBytes;
        }
        if (!isInternal)
        {
            foreach (string k in _lru)
            {
                if (usedCount + 1 <= MaxCachedPlugins && usedBytes + entry.SizeBytes <= MaxCacheBytes) break;
                PluginEntry item = _cache[k];
                if (k == key || item.Pinned || IsInternalPluginId(item.Id) || IsPersistentNativePluginId(item.Id)) continue;
                evictions.Add(k);
                usedCount--;
                usedBytes -= item.SizeBytes;
            }
            if (usedCount + 1 > MaxCachedPlugins || usedBytes + entry.SizeBytes > MaxCacheBytes) return false;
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

    private void ClearBlobs()
    {
        lock (_blobLock)
        {
            _blobs.Clear();
            _totalBlobBytes = 0;
        }
    }

    private void SweepExpiredBlobs()
    {
        long nowTicks = DateTime.UtcNow.Ticks;
        lock (_blobLock) SweepExpiredBlobsLocked(nowTicks);
    }

    private void SweepExpiredBlobsLocked(long nowTicks)
    {
        if (_blobs.Count == 0) return;
        List<string> expired = null;
        foreach (KeyValuePair<string, BlobEntry> kv in _blobs)
        {
            if (kv.Value.ExpiresAtTicks <= nowTicks)
            {
                if (expired == null) expired = new List<string>();
                expired.Add(kv.Key);
            }
        }
        if (expired == null) return;
        for (int i = 0; i < expired.Count; i++) RemoveBlobLocked(expired[i]);
    }

    private bool RemoveBlobLocked(string blobId)
    {
        BlobEntry removed;
        if (!_blobs.TryGetValue(blobId, out removed)) return false;
        _blobs.Remove(blobId);
        _totalBlobBytes -= removed.TotalSize;
        if (_totalBlobBytes < 0) _totalBlobBytes = 0;
        return true;
    }

    private bool BlobTakeOrRead(string blobId, bool remove, object[] outHolder)
    {
        long nowTicks = DateTime.UtcNow.Ticks;
        lock (_blobLock)
        {
            SweepExpiredBlobsLocked(nowTicks);
            BlobEntry entry;
            if (!_blobs.TryGetValue(blobId, out entry)) return false;
            if (outHolder != null)
            {
                if (!entry.Ready) return false;
                outHolder[0] = entry.Data;
            }
            if (remove) RemoveBlobLocked(blobId);
            return true;
        }
    }

    private Dictionary<string, object> HandleBlobBegin(Dictionary<string, object> req)
    {
        long totalSize = GetLong(req, "total_size", -1);
        if (totalSize <= 0) return Error("invalid_argument", "total_size must be positive");
        if (totalSize > MaxBlobBytes) return Error("blob_quota_exceeded", "blob exceeds max size");
        byte[] expectedSha;
        if (!TryParseOptionalSha256(req, out expectedSha)) return Error("invalid_argument", "invalid sha256");
        int ttlMs = DefaultBlobTtlMs;
        if (req.ContainsKey("ttl_ms"))
        {
            long reqTtl = GetLong(req, "ttl_ms", -1);
            if (reqTtl <= 0) return Error("invalid_argument", "ttl_ms must be positive");
            ttlMs = reqTtl > MaxBlobTtlMs ? MaxBlobTtlMs : (int)reqTtl;
        }
        byte[] rnd = new byte[8];
        _rng.GetBytes(rnd);
        string blobId = "blob_" + HexEncode(rnd);
        long nowTicks = DateTime.UtcNow.Ticks;
        lock (_blobLock)
        {
            SweepExpiredBlobsLocked(nowTicks);
            if (_blobs.Count >= MaxActiveBlobs) return Error("too_many_blobs", "too many active blobs");
            if (_totalBlobBytes + totalSize > MaxTotalBlobBytes) return Error("blob_quota_exceeded", "total blob quota exceeded");
            BlobEntry entry = new BlobEntry();
            entry.Id = blobId;
            entry.TotalSize = (int)totalSize;
            entry.Data = new byte[(int)totalSize];
            entry.ExpectedSha256 = expectedSha;
            entry.TtlMs = ttlMs;
            entry.ExpiresAtTicks = nowTicks + (long)ttlMs * TimeSpan.TicksPerMillisecond;
            _blobs[blobId] = entry;
            _totalBlobBytes += totalSize;
        }
        return Success(Map().A("blob_id", blobId).A("max_chunk_bytes", MaxBlobChunkBytes));
    }

    private Dictionary<string, object> HandleBlobAppend(Dictionary<string, object> req)
    {
        string blobId = GetString(req, "blob_id");
        if (blobId.Length == 0) return Error("invalid_argument", "missing blob_id");
        long offset = GetLong(req, "offset", -1);
        if (offset < 0) return Error("invalid_argument", "invalid offset");
        byte[] chunk = GetBytes(req, "chunk");
        if (chunk == null || chunk.Length == 0) return Error("invalid_argument", "empty chunk");
        if (chunk.Length > MaxBlobChunkBytes) return Error("invalid_argument", "chunk exceeds max_chunk_bytes");
        long nowTicks = DateTime.UtcNow.Ticks;
        int written;
        bool ready;
        lock (_blobLock)
        {
            SweepExpiredBlobsLocked(nowTicks);
            BlobEntry entry;
            if (!_blobs.TryGetValue(blobId, out entry)) return Error("blob_not_found", "blob not found");
            if (entry.Ready) return Error("invalid_argument", "blob already finalized");
            if (offset != entry.Written || (long)entry.Written + chunk.Length > entry.TotalSize)
                return Error("invalid_argument", "offset or size mismatch");
            Buffer.BlockCopy(chunk, 0, entry.Data, entry.Written, chunk.Length);
            entry.Written += chunk.Length;
            entry.ExpiresAtTicks = nowTicks + (long)entry.TtlMs * TimeSpan.TicksPerMillisecond;
            if (entry.Written == entry.TotalSize)
            {
                if (entry.ExpectedSha256 != null && !ConstantTimeEquals(Sha256(entry.Data), entry.ExpectedSha256))
                {
                    RemoveBlobLocked(blobId);
                    return Error("digest_mismatch", "blob sha256 mismatch");
                }
                entry.Ready = true;
            }
            written = entry.Written;
            ready = entry.Ready;
        }
        return Success(Map().A("blob_id", blobId).A("received_bytes", written).A("ready", ready));
    }

    private Dictionary<string, object> HandleBlobAbort(Dictionary<string, object> req)
    {
        string blobId = GetString(req, "blob_id");
        if (blobId.Length == 0) return Error("invalid_argument", "missing blob_id");
        bool removed;
        long nowTicks = DateTime.UtcNow.Ticks;
        lock (_blobLock)
        {
            SweepExpiredBlobsLocked(nowTicks);
            removed = RemoveBlobLocked(blobId);
        }
        return Success(Map().A("aborted", removed));
    }

    private static bool TryParseOptionalSha256(Dictionary<string, object> req, out byte[] digest)
    {
        digest = null;
        object val;
        if (req == null || !req.TryGetValue("sha256", out val) || val == null) return true;
        if (val is byte[])
        {
            byte[] raw = (byte[])val;
            if (raw.Length == 0) return true;
            if (raw.Length != 32) return false;
            digest = (byte[])raw.Clone();
            return true;
        }
        if (val is string)
        {
            string s = ((string)val).Trim();
            if (s.Length == 0) return true;
            if (s.Length != 64) return false;
            byte[] buf = new byte[32];
            for (int i = 0; i < 32; i++)
            {
                int hi = HexNibble(s[i * 2]);
                int lo = HexNibble(s[i * 2 + 1]);
                if (hi < 0 || lo < 0) return false;
                buf[i] = (byte)((hi << 4) | lo);
            }
            digest = buf;
            return true;
        }
        return false;
    }

    private static int HexNibble(char c)
    {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static PluginEntry InstantiatePlugin(string id, string ver, byte[] payload, string entryName)
    {
        object alc;
        // Native ADO.NET providers and persistent sessions must stay in a non-collectible ALC to avoid native library unload crashes.
        Assembly asm = LoadAssemblyBytes(payload, !IsPersistentNativePluginId(id), out alc);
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
            if (instance == null) throw new InvalidOperationException("no entry");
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
    private static void UnloadAlc(object alc)
    {
#if NET8_MODERN
        AssemblyLoadContext ctx = alc as AssemblyLoadContext;
        if (ctx != null && ctx.IsCollectible) try { ctx.Unload(); } catch { }
#else
        if (alc != null && AlcUnload != null)
        {
            bool canUnload = true;
            if (AlcIsCollectible != null)
            {
                try { canUnload = (bool)AlcIsCollectible.GetValue(alc, null); } catch { }
            }
            if (canUnload) try { AlcUnload.Invoke(alc, null); } catch { }
        }
#endif
    }

    private static Dictionary<string, object> Success(Dictionary<string, object> data) { data["status"] = "ok"; return data; }
    private static Dictionary<string, object> Error(string code, string message) { return Map().A("status", "error").A("error_code", code).A("error", message).A("error_detail", message); }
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
    private static int GetInt(Dictionary<string, object> map, string key, int fallback) { return (int)GetLong(map, key, fallback); }
    private static long GetLong(Dictionary<string, object> map, string key, long fallback)
    { object v; if (map != null && map.TryGetValue(key, out v) && v != null) try { return Convert.ToInt64(v, CultureInfo.InvariantCulture); } catch { } return fallback; }
    private static bool GetBool(Dictionary<string, object> map, string key, bool fallback)
    { object v; if (map == null || !map.TryGetValue(key, out v) || v == null) return fallback; if (v is bool) return (bool)v; string s = GetString(map, key); return s == "1" || s == "true"; }
    private static bool IsValidId(string s) { return IsValidIdentifier(s, 64); }
    private static bool MatchId(string id, string p, bool dot)
    {
        return id != null && (string.Equals(id, p, StringComparison.OrdinalIgnoreCase)
            || id.StartsWith(p + "@", StringComparison.OrdinalIgnoreCase)
            || (dot && id.StartsWith(p + ".", StringComparison.OrdinalIgnoreCase)));
    }
    private static bool IsPersistentNativePluginId(string id) { return MatchId(id, "db.manager", false); }
    private static bool IsInternalPluginId(string id) { return MatchId(id, "priv.core", false) || MatchId(id, "dotnet.container", true); }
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
        private static Exception Invalid() { return new InvalidDataException("ntlv"); }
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
        if (psk == null || psk.Length != 32) throw new ArgumentException("bad psk", "psk");
        byte[] i = new byte[8 + psk.Length]; Buffer.BlockCopy(Encoding.ASCII.GetBytes("NNEP2-EP"), 0, i, 0, 8); Buffer.BlockCopy(psk, 0, i, 8, psk.Length);
        return Slice(Sha256(i), 0, 12);
    }
#if NET8_MODERN
    private static byte[] Sha256(byte[] data) { return SHA256.HashData(data); }
    private static byte[] HmacSha256(byte[] key, byte[] data, int offset, int count) { return HMACSHA256.HashData(key, new ReadOnlySpan<byte>(data, offset, count)); }
#else
    private static byte[] Sha256(byte[] data) { using (SHA256 sha = SHA256.Create()) return sha.ComputeHash(data); }
    private static byte[] HmacSha256(byte[] key, byte[] data, int offset, int count) { using (HMACSHA256 hmac = new HMACSHA256(key)) return hmac.ComputeHash(data, offset, count); }
#endif
    private static uint ReadUInt32BE(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }
    private static void WriteUInt32BE(byte[] b, int o, uint v) { b[o] = (byte)(v >> 24); b[o + 1] = (byte)(v >> 16); b[o + 2] = (byte)(v >> 8); b[o + 3] = (byte)v; }
#if NET8_MODERN
    public static string HexEncode(byte[] b) { return Convert.ToHexString(b).ToLowerInvariant(); }
#else
    public static string HexEncode(byte[] b) { StringBuilder sb = new StringBuilder(b.Length * 2); foreach (byte v in b) sb.Append(v.ToString("x2")); return sb.ToString(); }
#endif
}
