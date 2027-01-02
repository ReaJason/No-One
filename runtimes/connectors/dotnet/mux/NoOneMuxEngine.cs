using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
#if NET8_MODERN
using System.Buffers;
using System.Threading.Tasks;
#endif

public sealed class NoOneMuxEngine
{
    private const int ProtocolVer = 5;
    private const byte SuiteAes128Gcm = 1;
    private const byte SuiteAes128CtrHmac = 2;

    private const int ModeUnaryRPC = 0;
    private const int ModeHandshake = 1;
    private const int ModeStreamOpen = 2;
    private const int ModeStreamData = 3;
    private const int ModeStreamWindow = 4;
    private const int ModeStreamClose = 5;
    private const int ModeStreamReset = 6;
    private const int ModeKeepalive = 7;
    private const int ModePolicySync = 8;

    private const int SessFlagResponse = 0x01;
    private const int SessFlagFIN = 0x02;
    private const int SessFlagError = 0x04;
    private const int SessFlagGzip = 0x08;

    private const int StatelessFlagResponse = 0x01;

    private const int SessionHeaderSize = 9;
    private const int TagSize = 16;
    private const int MinSessionFrameSize = 25;
    private const int MaxFramePayload = 1048576;
    private const ulong MaxSessionSeq = 1UL << 48;

    private const int DefaultMaxTotalStreams = 128;
    private const int DefaultReservedAdminStreams = 8;
    private const int DefaultMaxTunnelStreams = 64;
    private const int DefaultInitialWindow = 16777216;
    private const int DefaultMaxWindow = 33554432;
    private const int HardMaxWindow = 33554432;
    private const int DefaultSessionBuffer = 1073741824;
    private const int DefaultMaxConnectConc = 16;
    private const int DefaultMaxChunk = 65536;
    private const int MaxCoalesceBytes = 262144;

    private const int UplinkHighWater = 8388608;
    private const int UplinkLowWater = 4194304;
    private const int MaxBufferedNonTunnelBytes = 1048576;
    private const long UploadReceiveWindow = 33554432;
    private const long UploadWindowThreshold = 524288;
    private const long MaxSendWindow = 134217728;
    private const int BatchMaxBytes = 1048576;
    private const long BatchMaxTicks = 2 * TimeSpan.TicksPerMillisecond;
    private const int MaxResetMsgBytes = 8192;

    private const ushort ErrProtocolError = 0x0001;
    private const ushort ErrInvalidArgument = 0x0002;
    private const ushort ErrUnsupported = 0x0003;
    private const ushort ErrDenied = 0x0004;
    private const ushort ErrDnsFailed = 0x0005;
    private const ushort ErrConnectTimeout = 0x0006;
    private const ushort ErrConnectRefused = 0x0007;
    private const ushort ErrNetworkUnreachable = 0x0008;
    private const ushort ErrHostUnreachable = 0x0009;
    private const ushort ErrConnectFailed = 0x000A;
    private const ushort ErrConnectionReset = 0x000B;
    private const ushort ErrIoFailed = 0x000C;
    private const ushort ErrIdleTimeout = 0x000D;
    private const ushort ErrStreamLimit = 0x000E;
    private const ushort ErrBusy = 0x000F;
    private const ushort ErrResourceExhausted = 0x0010;
    private const ushort ErrClosed = 0x0013;
    private const ushort ErrPolicyEpochMismatch = 0x0016;
    private const ushort ErrWindowViolation = 0x0017;

    private const byte StreamTargetPty = 0x02;
    private const byte PtySubReady = 0x00;
    private const byte PtySubInput = 0x01;
    private const byte PtySubOutput = 0x01;
    private const byte PtySubResize = 0x02;
    private const byte PtySubExit = 0x02;
    private const byte PtySubSignal = 0x03;
    private const byte PtyFlagAllowPipeFallback = 0x01;
    private const byte HlpModePty = 5;

    private sealed class CidrRule
    {
        public byte[] Network;
        public int PrefixLen;
    }

    private sealed class PortRange
    {
        public ushort Start;
        public ushort End;
    }

    private sealed class ScopedRule
    {
        public bool Allow;
        public int TargetKind;
        public CidrRule Cidr;
        public string DomainSuffix;
        public PortRange[] Ports;
    }

    private sealed class TunnelPolicy
    {
        public ushort Epoch;
        public CidrRule[] AllowV4;
        public CidrRule[] DenyV4;
        public CidrRule[] AllowV6;
        public CidrRule[] DenyV6;
        public PortRange[] AllowPorts;
        public PortRange[] DenyPorts;
        public byte Flags;
        public ScopedRule[] ScopedRules;

        public bool IsAllowed(string host, IPAddress ip, ushort port)
        {
            if ((Flags & 0x04) != 0 || ScopedRules != null)
                return IsScopedAllowed(host, ip, port);
            if (DenyPorts != null)
            {
                for (int i = 0; i < DenyPorts.Length; i++)
                    if (port >= DenyPorts[i].Start && port <= DenyPorts[i].End) return false;
            }
            bool strictPort = (Flags & 0x02) != 0 || (AllowPorts != null && AllowPorts.Length > 0);
            if (strictPort)
            {
                bool portOk = false;
                if (AllowPorts != null)
                {
                    for (int i = 0; i < AllowPorts.Length; i++)
                        if (port >= AllowPorts[i].Start && port <= AllowPorts[i].End) { portOk = true; break; }
                }
                if (!portOk) return false;
            }

            byte[] v4 = null;
            byte[] v6 = null;
            if (ip.AddressFamily == AddressFamily.InterNetwork)
            {
                v4 = ip.GetAddressBytes();
                v6 = new byte[16];
                v6[10] = 0xFF;
                v6[11] = 0xFF;
                Buffer.BlockCopy(v4, 0, v6, 12, 4);
            }
            else if (ip.AddressFamily == AddressFamily.InterNetworkV6)
            {
                v6 = ip.GetAddressBytes();
                if (IsIPv4Mapped(v6))
                {
                    v4 = new byte[4];
                    Buffer.BlockCopy(v6, 12, v4, 0, 4);
                }
            }
            else
            {
                return false;
            }

            if (v4 != null && MatchAny(v4, DenyV4)) return false;
            if (v6 != null && MatchAny(v6, DenyV6)) return false;

            if ((Flags & 0x01) != 0
                || (AllowV4 != null && AllowV4.Length > 0)
                || (AllowV6 != null && AllowV6.Length > 0))
            {
                bool ipMatched = (v4 != null && AllowV4 != null && AllowV4.Length > 0 && MatchAny(v4, AllowV4))
                    || (v6 != null && AllowV6 != null && AllowV6.Length > 0 && MatchAny(v6, AllowV6));
                if (!ipMatched) return false;
            }
            return true;
        }

        private bool IsScopedAllowed(string host, IPAddress ip, ushort port)
        {
            byte[] v4 = null;
            byte[] v6 = null;
            if (ip.AddressFamily == AddressFamily.InterNetwork)
            {
                v4 = ip.GetAddressBytes();
                v6 = new byte[16];
                v6[10] = 0xFF;
                v6[11] = 0xFF;
                Buffer.BlockCopy(v4, 0, v6, 12, 4);
            }
            else if (ip.AddressFamily == AddressFamily.InterNetworkV6)
            {
                v6 = ip.GetAddressBytes();
                if (IsIPv4Mapped(v6))
                {
                    v4 = new byte[4];
                    Buffer.BlockCopy(v6, 12, v4, 0, 4);
                }
            }
            else
            {
                return false;
            }

            string hostLower = "";
            if (!string.IsNullOrEmpty(host))
            {
                string trimmed = host.Trim();
                IPAddress literal;
                if (trimmed.Length > 0 && !IPAddress.TryParse(trimmed, out literal))
                {
                    if (trimmed.EndsWith(".")) trimmed = trimmed.Substring(0, trimmed.Length - 1);
                    hostLower = trimmed.ToLowerInvariant();
                }
            }

            int count = ScopedRules == null ? 0 : ScopedRules.Length;
            for (int i = 0; i < count; i++)
            {
                ScopedRule rule = ScopedRules[i];
                if (!rule.Allow && MatchScopedRule(rule, hostLower, v4, v6, port)) return false;
            }
            if ((Flags & 0x08) == 0) return true;

            bool hasTargetAllow = false;
            bool hasPortOnlyAllow = false;
            bool targetAllowMatched = false;
            bool portOnlyAllowMatched = false;
            for (int i = 0; i < count; i++)
            {
                ScopedRule rule = ScopedRules[i];
                if (!rule.Allow) continue;
                if (rule.TargetKind == 0)
                {
                    hasPortOnlyAllow = true;
                    if (MatchScopedRule(rule, hostLower, v4, v6, port)) portOnlyAllowMatched = true;
                    continue;
                }
                hasTargetAllow = true;
                if (MatchScopedRule(rule, hostLower, v4, v6, port)) targetAllowMatched = true;
            }
            if (hasTargetAllow && !targetAllowMatched) return false;
            if (hasPortOnlyAllow && !portOnlyAllowMatched) return false;
            return hasTargetAllow || hasPortOnlyAllow;
        }

        private static bool MatchScopedRule(ScopedRule rule, string hostLower, byte[] v4, byte[] v6, ushort port)
        {
            if (rule.Ports != null && rule.Ports.Length > 0)
            {
                bool portOk = false;
                for (int i = 0; i < rule.Ports.Length; i++)
                    if (port >= rule.Ports[i].Start && port <= rule.Ports[i].End) { portOk = true; break; }
                if (!portOk) return false;
            }
            if (rule.TargetKind == 0) return true;
            if (rule.TargetKind == 1)
                return v4 != null && rule.Cidr != null && MatchPrefix(v4, rule.Cidr.Network, rule.Cidr.PrefixLen);
            if (rule.TargetKind == 2)
                return v6 != null && rule.Cidr != null && MatchPrefix(v6, rule.Cidr.Network, rule.Cidr.PrefixLen);
            if (rule.TargetKind == 3)
                return hostLower.Length > 0 && hostLower == rule.DomainSuffix;
            if (rule.TargetKind == 4)
            {
                string suffix = rule.DomainSuffix;
                return hostLower.Length > 0 && (hostLower == suffix || hostLower.EndsWith("." + suffix));
            }
            return false;
        }

        private static bool IsIPv4Mapped(byte[] v6)
        {
            if (v6 == null || v6.Length != 16) return false;
            for (int i = 0; i < 10; i++) if (v6[i] != 0) return false;
            return v6[10] == 0xFF && v6[11] == 0xFF;
        }

        private static bool MatchAny(byte[] addr, CidrRule[] rules)
        {
            if (rules == null) return false;
            for (int i = 0; i < rules.Length; i++)
            {
                if (MatchPrefix(addr, rules[i].Network, rules[i].PrefixLen)) return true;
            }
            return false;
        }

        private static bool MatchPrefix(byte[] ip, byte[] net, int prefixLen)
        {
            int fullBytes = prefixLen >> 3;
            for (int i = 0; i < fullBytes; i++) if (ip[i] != net[i]) return false;
            int remBits = prefixLen & 7;
            if (remBits > 0)
            {
                byte mask = (byte)(0xFF << (8 - remBits));
                if ((ip[fullBytes] & mask) != (net[fullBytes] & mask)) return false;
            }
            return true;
        }
    }

    private sealed class OutboundControl
    {
        public int Mode;
        public int Flags;
        public uint StreamId;
        public byte[] Payload;
    }

    private sealed class PendingChunk
    {
        public byte[] Data;
        public int Offset;
        public int Length;
        public uint ReceiveCredit;
#if NET8_MODERN
        public bool Pooled;
#endif
    }

    private sealed class LogicalStream
    {
        public uint Id;
        public bool IsTunnel;
        public string Target;
        public Dictionary<string, object> Args;
        public string Path;
        public long Offset;
        public long SendWindow;
        public long ReceiveWindow;
        public long ReceiveBytes;
        public long PeakQueued;
        public long ConsumedUnacked;
        public long ConsumedSinceExpand;
        public bool RemoteClosed;
        public bool LocalClosed;
        public bool Closed;
        public bool ReadEnd;
        public bool Streaming;
        public bool PumpRequested;
        public byte[] PendingData;
        public int PendingOffset;
        public bool PendingEnd;
        public readonly Queue<PendingChunk> PendingChunks = new Queue<PendingChunk>();
        public int PendingBytes;
        public bool InReadyQueue;
        public bool CloseAfterPending;
        public int IncompStreak;
        public int SkipGzipLeft;
        public FileStream Upload;
        public FileStream DownloadFile;
        public string TemporaryPath;

        // Tunnel-specific decoupled state
        public readonly object TunnelLock = new object();
        public Socket Socket;
        public bool SocketConnected;
        public readonly Queue<byte[]> DownlinkQueue = new Queue<byte[]>();
        public int DownlinkQueuedBytes;
        public bool DownlinkWriting;
        public bool DownlinkShutdownSent;
        public bool UplinkReading;
        public bool UplinkPaused;
        public bool UplinkEof;
        public uint IdleTimeoutMs;
        public long LastActivityTicks;
        public bool ConnectSlotHeld;
#if NET8_MODERN
        public CancellationTokenSource ConnectCts;
#else
        public SocketAsyncEventArgs RecvArgs;
        public SocketAsyncEventArgs SendArgs;
        public byte[] RecvBuf;
#endif

        // PTY-specific state
        public bool IsPty;
        public byte[] PtyMetaPayload;
        public int PtyCols;
        public int PtyRows;
        public string PtyShell;
        public string PtyCwd;
        public Dictionary<string, string> PtyEnv;
        public string PtyTerm;
        public bool PtyAllowPipe;
        public Process PtyProc;
        public Stream PtyStdin;
        public bool PtyHelperMode;
        public bool PtyPipeWindows;
        public bool PtyLastCr;
        public bool PtyStarted;
        public readonly object PtyInputLock = new object();
    }

    private sealed class MuxSession
    {
        public string Id;
        public object Sink;
        public bool IsWebSocket;
        public bool PeerCoalesce;
        public bool PeerStreamGzip;
        public bool Established;
        public bool Closed;
        public byte Suite;
        public byte[] C2eEnc;
        public byte[] C2eMac;
        public byte[] C2eIv;
        public byte[] C2eHdrIv;
        public byte[] E2cEnc;
        public byte[] E2cMac;
        public byte[] E2cIv;
        public byte[] E2cHdrIv;
        public ulong RecvSeq;
        public ulong SendSeq;

        public readonly object RecvCryptoLock = new object();
        public readonly object SendLock = new object();
        public readonly object StateLock = new object();

        public SymmetricAlgorithm C2eAes;
        public SymmetricAlgorithm E2cAes;
        public ICryptoTransform C2eCtr;
        public ICryptoTransform E2cCtr;
        public SymmetricAlgorithm C2eHdrAes;
        public SymmetricAlgorithm E2cHdrAes;
        public ICryptoTransform C2eHdrEcb;
        public ICryptoTransform E2cHdrEcb;
        public HMACSHA256 C2eHmac;
        public HMACSHA256 E2cHmac;
        public byte[] C2eScratch = new byte[4096];
        public byte[] C2eKs = new byte[4096];
        public byte[] E2cScratch = new byte[4096];
        public byte[] E2cKs = new byte[4096];
#if NET8_MODERN
        public AesGcm C2eGcm;
        public AesGcm E2cGcm;
#endif

        public int MaxTotalStreams = DefaultMaxTotalStreams;
        public int ReservedAdminStreams = DefaultReservedAdminStreams;
        public int MaxTunnelStreams = DefaultMaxTunnelStreams;
        public int InitialWindowBytes = DefaultInitialWindow;
        public int MaxWindowBytes = DefaultMaxWindow;
        public int SessionBufferBytes = DefaultSessionBuffer;
        public int MaxConnectConcurrency = DefaultMaxConnectConc;
        public int MaxChunkBytes = DefaultMaxChunk;

        public int TunnelStreamCount;
        public int ActiveConnects;
        public long SessionReceiveUsed;
        public volatile TunnelPolicy Policy;
        public ushort PolicyEpoch;

        public readonly Dictionary<uint, LogicalStream> Streams = new Dictionary<uint, LogicalStream>();
        public readonly Queue<OutboundControl> ControlQueue = new Queue<OutboundControl>();
        public readonly Queue<LogicalStream> ReadyStreams = new Queue<LogicalStream>();
        public bool Pumping;
        public bool PumpRequested;
        public Timer IdleTimer;
        public bool BackpressureHooked;
    }

    private object _owner;
    private byte[] _prk;
    private int _runtimeFlags;
    private readonly object _sync = new object();
    private readonly Dictionary<string, MuxSession> _sessions = new Dictionary<string, MuxSession>(StringComparer.Ordinal);
#if !NET8_MODERN
    private readonly object _bufPoolLock = new object();
    private readonly Stack<byte[]> _bufPool = new Stack<byte[]>();
    private const int MaxPooledBuffers = 64;
#endif

    public override bool Equals(object value)
    {
        if (object.ReferenceEquals(this, value)) return true;
        object[] args = value as object[];
        if (args == null || args.Length == 0) return false;
        string action = args[0] as string;
        if (action == "mux_init" && args.Length == 2 && _owner == null)
        {
            if (args[1] == null) return false;
            _owner = args[1];
            byte[][] prkOut = new byte[1][];
            if (!_owner.Equals(new object[] { "_prk", prkOut }) || prkOut[0] == null || prkOut[0].Length != 32) { _owner = null; return false; }
            _prk = prkOut[0];
            int[] rfOut = new int[1];
            if (_owner.Equals(new object[] { "_runtime_flags", rfOut })) _runtimeFlags = rfOut[0];
            return true;
        }
        if (action == "mux_shutdown") { Shutdown(); return true; }
        if (_owner == null) return false;
        if (action == "mux_open" && args.Length >= 4) return OpenMux(args[1] as string, args[2] as object[], args[3]);
        if (action == "mux_open_duplex" && args.Length >= 9)
        {
            Dictionary<string, object> reqMap = args.Length >= 10 ? args[9] as Dictionary<string, object> : null;
            return OpenDuplexMux(args[1] as string, args[2] as object[], args[3], args[4], args[5] as byte[], args[6] is int ? (int)args[6] : SuiteAes128CtrHmac, args[7] as byte[], args[8] as byte[][], reqMap);
        }
        if (action == "mux_feed" && args.Length >= 3) return FeedMux(args[1] as string, args[2] as byte[], args.Length > 3 && args[3] is int ? (int)args[3] : 0);
        if (action == "mux_close" && args.Length >= 2) return CloseMux(args[1] as string);
        return false;
    }

    public override int GetHashCode() { return _sessions.Count; }

    private bool Call(object[] args) { return _owner.Equals(args); }
    private void Random(byte[] bytes) { Call(new object[] { "_random", bytes }); }
    private static string Hex(byte[] bytes) { StringBuilder text = new StringBuilder(bytes.Length * 2); foreach (byte b in bytes) text.Append(b.ToString("x2")); return text.ToString(); }
    private Dictionary<string, object> DecodeMap(byte[] data) { object[] output = new object[1]; return Call(new object[] { "_decode_ntlv", data, output }) ? output[0] as Dictionary<string, object> : null; }
    private byte[] EncodeMap(Dictionary<string, object> map) { object[] output = new object[1]; return Call(new object[] { "_encode_ntlv", map, output }) ? output[0] as byte[] : null; }
    private bool WithinRoots(string path, string roots) { return Call(new object[] { "_is_allowed_file", path, roots }); }
    private object FindStreamPlugin(string target, Dictionary<string, object> args) { object[] result = new object[1]; return Call(new object[] { "_get_stream_plugin", target, args, result }) ? result[0] : null; }

    private bool UnpackStateless(byte[] wire, int now, out byte[] plain, out int mode, out int flags, out int suite, out byte[] trace, out byte[] nonce)
    {
        object[] o = new object[6];
        if (!Call(new object[] { "_unpack_stateless", wire, now, o }))
        {
            plain = null; mode = 0; flags = 0; suite = 0; trace = null; nonce = null;
            return false;
        }
        plain = (byte[])o[0]; mode = (int)o[1]; flags = (int)o[2]; suite = (int)o[3]; trace = (byte[])o[4]; nonce = (byte[])o[5];
        return true;
    }

    private byte[] PackStateless(int mode, int flags, int suite, byte[] trace, byte[] plain)
    {
        byte[] nonce = new byte[12];
        Random(nonce);
        uint now = (uint)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
        WriteBE32(nonce, 0, now);
        byte[][] outWire = new byte[1][];
        return Call(new object[] { "_pack_stateless", mode, flags, suite, trace, nonce, plain, outWire }) ? outWire[0] : null;
    }

    private bool DispatchRpc(byte[] ntlvBytes, out byte[] respBytes, out bool isErr)
    {
        byte[][] outResp = new byte[1][];
        bool[] outErr = new bool[1];
        if (!Call(new object[] { "_dispatch_rpc", ntlvBytes, outResp, outErr }) || outResp[0] == null)
        {
            respBytes = null; isErr = true; return false;
        }
        respBytes = outResp[0]; isErr = outErr[0];
        return true;
    }

    private static bool IsSuiteSupported(byte suite)
    {
#if NET8_MODERN
        return suite == SuiteAes128Gcm || suite == SuiteAes128CtrHmac;
#else
        return suite == SuiteAes128CtrHmac;
#endif
    }

    private static byte NegotiateSuite(object rawSuites)
    {
        byte[] arr = rawSuites as byte[];
        if (arr != null && arr.Length > 0)
        {
            for (int i = 0; i < arr.Length; i++) if (IsSuiteSupported(arr[i])) return arr[i];
            return 0;
        }
        List<object> list = rawSuites as List<object>;
        if (list != null && list.Count > 0)
        {
            for (int i = 0; i < list.Count; i++)
            {
                if (list[i] == null) continue;
                int v = Convert.ToInt32(list[i], CultureInfo.InvariantCulture);
                if (v < 0 || v > 255) continue;
                byte s = (byte)v;
                if (IsSuiteSupported(s)) return s;
            }
            return 0;
        }
#if NET8_MODERN
        return SuiteAes128Gcm;
#else
        return SuiteAes128CtrHmac;
#endif
    }

    private byte[] DeriveSessionMaterial(string label, byte[] seed)
    {
        byte[] prefix = Encoding.ASCII.GetBytes(label);
        byte[] msg = new byte[prefix.Length + seed.Length];
        Buffer.BlockCopy(prefix, 0, msg, 0, prefix.Length);
        Buffer.BlockCopy(seed, 0, msg, prefix.Length, seed.Length);
        using (HMACSHA256 hmac = new HMACSHA256(_prk)) return hmac.ComputeHash(msg);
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

    private byte[] EstablishSession(MuxSession entry, object rawSuites, byte[] clientSalt, int reqSuite, byte[] trace, Dictionary<string, object> reqMap)
    {
        if (clientSalt == null || clientSalt.Length != 16) return null;
        byte chosen = NegotiateSuite(rawSuites);
        if (chosen == 0) return null;
        byte[] serverSalt = new byte[16];
        Random(serverSalt);
        byte[] seed = new byte[32];
        Buffer.BlockCopy(clientSalt, 0, seed, 0, 16);
        Buffer.BlockCopy(serverSalt, 0, seed, 16, 16);

        byte[] c2eEnc = Slice(DeriveSessionMaterial("nnep5/sess/c2e/enc", seed), 0, 16);
        byte[] c2eMac = DeriveSessionMaterial("nnep5/sess/c2e/mac", seed);
        byte[] c2eIv = Slice(DeriveSessionMaterial("nnep5/sess/c2e/iv", seed), 0, 12);
        byte[] c2eHdr = Slice(DeriveSessionMaterial("nnep5/sess/c2e/hdr", seed), 0, 16);
        byte[] c2eHdrIv = Slice(DeriveSessionMaterial("nnep5/sess/c2e/hiv", seed), 0, 12);
        byte[] e2cEnc = Slice(DeriveSessionMaterial("nnep5/sess/e2c/enc", seed), 0, 16);
        byte[] e2cMac = DeriveSessionMaterial("nnep5/sess/e2c/mac", seed);
        byte[] e2cIv = Slice(DeriveSessionMaterial("nnep5/sess/e2c/iv", seed), 0, 12);
        byte[] e2cHdr = Slice(DeriveSessionMaterial("nnep5/sess/e2c/hdr", seed), 0, 16);
        byte[] e2cHdrIv = Slice(DeriveSessionMaterial("nnep5/sess/e2c/hiv", seed), 0, 12);

        entry.Suite = chosen;
        entry.C2eEnc = c2eEnc;
        entry.C2eMac = c2eMac;
        entry.C2eIv = c2eIv;
        entry.C2eHdrIv = c2eHdrIv;
        entry.E2cEnc = e2cEnc;
        entry.E2cMac = e2cMac;
        entry.E2cIv = e2cIv;
        entry.E2cHdrIv = e2cHdrIv;
        entry.RecvSeq = 0;
        entry.SendSeq = 0;
        entry.C2eHdrAes = CreateAesEcb(c2eHdr);
        entry.E2cHdrAes = CreateAesEcb(e2cHdr);
        entry.C2eHdrEcb = entry.C2eHdrAes.CreateEncryptor();
        entry.E2cHdrEcb = entry.E2cHdrAes.CreateEncryptor();
#if NET8_MODERN
        if (chosen == SuiteAes128Gcm)
        {
            entry.C2eGcm = new AesGcm(c2eEnc, TagSize);
            entry.E2cGcm = new AesGcm(e2cEnc, TagSize);
        }
        else
#endif
        {
            entry.C2eAes = CreateAesEcb(c2eEnc);
            entry.E2cAes = CreateAesEcb(e2cEnc);
            entry.C2eCtr = entry.C2eAes.CreateEncryptor();
            entry.E2cCtr = entry.E2cAes.CreateEncryptor();
            entry.C2eHmac = new HMACSHA256(c2eMac);
            entry.E2cHmac = new HMACSHA256(e2cMac);
        }

        Dictionary<string, object> resp = new Dictionary<string, object>();
        resp["status"] = "ok";
        resp["suite"] = (int)chosen;
        resp["server_salt"] = serverSalt;
        if (reqMap != null)
        {
            byte[] inlineHello = GetBytes(reqMap, "mux_hello");
            if (inlineHello != null)
            {
                byte[] helloResp = ApplyMuxHello(entry, inlineHello);
                if (helloResp == null) return null;
                resp["mux_hello"] = helloResp;
            }
            byte[] inlinePolicy = GetBytes(reqMap, "policy");
            if (inlinePolicy != null)
            {
                TunnelPolicy pol = ParsePolicySync(inlinePolicy);
                if (pol == null) return null;
                lock (entry.StateLock)
                {
                    entry.Policy = pol;
                    entry.PolicyEpoch = pol.Epoch;
                }
                resp["policy_epoch"] = (int)pol.Epoch;
            }
        }
        entry.Established = true;
        byte[] respPlain = EncodeMap(resp);
        if (respPlain == null) return null;
        byte[] respWire = PackStateless(ModeHandshake, StatelessFlagResponse, reqSuite, trace, respPlain);
        if (respWire == null) return null;
        if (reqMap != null && GetBool(reqMap, "raw_binary", false))
        {
            byte[][] maskOut = new byte[1][];
            if (!Call(new object[] { "_init_len_mask", clientSalt, maskOut }) || maskOut[0] == null || maskOut[0].Length != 4) return null;
            byte[] framed = new byte[4 + respWire.Length];
            WriteBE32(framed, 0, (uint)respWire.Length);
            for (int i = 0; i < 4; i++) framed[i] ^= maskOut[0][i];
            Buffer.BlockCopy(respWire, 0, framed, 4, respWire.Length);
            return framed;
        }
        return respWire;
    }

    private static void ComputeSessionNonce(byte[] iv12, ulong seq, byte[] dst12)
    {
        dst12[0] = iv12[0];
        dst12[1] = iv12[1];
        dst12[2] = iv12[2];
        dst12[3] = iv12[3];
        dst12[4] = (byte)(iv12[4] ^ (byte)(seq >> 56));
        dst12[5] = (byte)(iv12[5] ^ (byte)(seq >> 48));
        dst12[6] = (byte)(iv12[6] ^ (byte)(seq >> 40));
        dst12[7] = (byte)(iv12[7] ^ (byte)(seq >> 32));
        dst12[8] = (byte)(iv12[8] ^ (byte)(seq >> 24));
        dst12[9] = (byte)(iv12[9] ^ (byte)(seq >> 16));
        dst12[10] = (byte)(iv12[10] ^ (byte)(seq >> 8));
        dst12[11] = (byte)(iv12[11] ^ (byte)seq);
    }

    private static void AesCtrXor(ICryptoTransform ecb, byte[] nonce12, byte[] src, int srcOff, byte[] dst, int dstOff, int len, ref byte[] ctrBuf, ref byte[] ksBuf)
    {
        if (len <= 0) return;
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
            if (n <= 0) throw new CryptographicException("AES ECB transform failed");
            done += n;
        }
        for (int i = 0; i < len; i++) dst[dstOff + i] = (byte)(src[srcOff + i] ^ ksBuf[i]);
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

    private static byte[] TryGzipSlice(byte[] src, int off, int len)
    {
        if (src == null || len < 1024) return null;
        ulong s0 = 0, s1 = 0, s2 = 0, s3 = 0;
        int mid = off + ((len - 128) >> 1);
        for (int i = 0; i < 256; i++)
        {
            int v = src[i < 128 ? (off + i) : (mid + i - 128)];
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
            using (MemoryStream dst = new MemoryStream(len >> 1))
            {
#if NET8_MODERN
                using (GZipStream gz = new GZipStream(dst, CompressionLevel.Fastest, true))
#else
                using (GZipStream gz = new GZipStream(dst, CompressionMode.Compress, true))
#endif
                {
                    gz.Write(src, off, len);
                }
                if (dst.Length <= (len * 85L) / 100L) return dst.ToArray();
            }
        }
        catch { }
        return null;
    }

    private static void ComputeHeaderMask(ICryptoTransform hdrEcb, byte[] hdrIv12, ulong seq, byte[] mask16)
    {
        byte[] ctr = new byte[16];
        ComputeSessionNonce(hdrIv12, seq, ctr);
        ctr[12] = 0;
        ctr[13] = 0;
        ctr[14] = 0;
        ctr[15] = 1;
        int n = hdrEcb.TransformBlock(ctr, 0, 16, mask16, 0);
        if (n != 16) throw new CryptographicException("AES ECB header mask failed");
    }

    private bool UnpackSessionFrameAt(MuxSession session, byte[] wire, int off, int availLen, out int mode, out int flags, out uint streamId, out byte[] plain, out int consumed)
    {
        mode = 0; flags = 0; streamId = 0; plain = null; consumed = 0;
        if (wire == null || availLen < MinSessionFrameSize || off < 0 || off + availLen > wire.Length) return false;
        byte[] output;

        lock (session.RecvCryptoLock)
        {
            if (session.Closed || session.RecvSeq >= MaxSessionSeq) return false;
            ulong seq = session.RecvSeq;
            byte[] mask = new byte[16];
            ComputeHeaderMask(session.C2eHdrEcb, session.C2eHdrIv, seq, mask);
            byte[] plainHdr = new byte[SessionHeaderSize];
            for (int i = 0; i < SessionHeaderSize; i++) plainHdr[i] = (byte)(wire[off + i] ^ mask[i]);
            byte tf = plainHdr[0];
            mode = (tf >> 4) & 0x0F;
            flags = tf & 0x0F;
            if (mode > ModePolicySync || (flags & SessFlagResponse) != 0) return false;
            streamId = ReadBE32(plainHdr, 1);
            uint payloadLen = ReadBE32(plainHdr, 5);
            if (payloadLen > MaxFramePayload || MinSessionFrameSize + (long)payloadLen > availLen) return false;
            int len = (int)payloadLen;
            output = new byte[len];
            byte[] nonce = new byte[12];
            ComputeSessionNonce(session.C2eIv, seq, nonce);
#if NET8_MODERN
            if (session.Suite == SuiteAes128Gcm)
            {
                try
                {
                    session.C2eGcm.Decrypt(nonce.AsSpan(), wire.AsSpan(off + SessionHeaderSize, len), wire.AsSpan(off + SessionHeaderSize + len, TagSize), output.AsSpan(), wire.AsSpan(off, SessionHeaderSize));
                }
                catch { return false; }
            }
            else
#endif
            {
                session.C2eHmac.Initialize();
                session.C2eHmac.TransformBlock(nonce, 0, 12, null, 0);
                session.C2eHmac.TransformFinalBlock(wire, off, SessionHeaderSize + len);
                byte[] expected = session.C2eHmac.Hash;
                int diff = 0;
                int tagOff = off + SessionHeaderSize + len;
                for (int i = 0; i < TagSize; i++) diff |= wire[tagOff + i] ^ expected[i];
                if (diff != 0) return false;
                if (len > 0) AesCtrXor(session.C2eCtr, nonce, wire, off + SessionHeaderSize, output, 0, len, ref session.C2eScratch, ref session.C2eKs);
            }
            session.RecvSeq = seq + 1;
            consumed = MinSessionFrameSize + len;
        }
        if ((flags & SessFlagGzip) != 0 && output.Length > 0)
        {
            output = GunzipBounded(output, MaxFramePayload);
            if (output == null) return false;
        }
        plain = output;
        return true;
    }

    private byte[] PackSessionFrameLocked(MuxSession session, int mode, int flags, uint streamId, byte[] plain, int plainOff, int plainLen)
    {
        if (session.Closed || session.SendSeq >= MaxSessionSeq) return null;
        if (plainLen > MaxFramePayload) return null;
        byte[] frame = new byte[SessionHeaderSize + plainLen + TagSize];
        frame[0] = (byte)(((mode & 0x0F) << 4) | (flags & 0x0F));
        WriteBE32(frame, 1, streamId);
        WriteBE32(frame, 5, (uint)plainLen);
        ulong seq = session.SendSeq++;
        byte[] mask = new byte[16];
        ComputeHeaderMask(session.E2cHdrEcb, session.E2cHdrIv, seq, mask);
        for (int i = 0; i < SessionHeaderSize; i++) frame[i] ^= mask[i];
        byte[] nonce = new byte[12];
        ComputeSessionNonce(session.E2cIv, seq, nonce);
#if NET8_MODERN
        if (session.Suite == SuiteAes128Gcm)
        {
            ReadOnlySpan<byte> pt = plainLen > 0 ? plain.AsSpan(plainOff, plainLen) : ReadOnlySpan<byte>.Empty;
            session.E2cGcm.Encrypt(nonce.AsSpan(), pt, frame.AsSpan(SessionHeaderSize, plainLen), frame.AsSpan(SessionHeaderSize + plainLen, TagSize), frame.AsSpan(0, SessionHeaderSize));
        }
        else
#endif
        {
            if (plainLen > 0) AesCtrXor(session.E2cCtr, nonce, plain, plainOff, frame, SessionHeaderSize, plainLen, ref session.E2cScratch, ref session.E2cKs);
            session.E2cHmac.Initialize();
            session.E2cHmac.TransformBlock(nonce, 0, 12, null, 0);
            session.E2cHmac.TransformFinalBlock(frame, 0, SessionHeaderSize + plainLen);
            byte[] tag = session.E2cHmac.Hash;
            Buffer.BlockCopy(tag, 0, frame, SessionHeaderSize + plainLen, TagSize);
        }
        return frame;
    }

    private void Shutdown()
    {
        string[] ids;
        lock (_sync) { ids = new List<string>(_sessions.Keys).ToArray(); }
        for (int i = 0; i < ids.Length; i++) CloseMux(ids[i]);
    }

    private bool OpenMux(string transport, object[] idOut, object sink)
    {
        if (transport == null || idOut == null || idOut.Length < 1 || sink == null) return false;
        MuxSession entry = CreateSession(transport, sink);
        lock (_sync) _sessions[entry.Id] = entry;
        idOut[0] = entry.Id;
        return true;
    }

    private bool OpenDuplexMux(string transport, object[] idOut, object sink, object rawSuites, byte[] clientSalt, int reqSuite, byte[] trace, byte[][] responseOut, Dictionary<string, object> reqMap)
    {
        if (transport == null || idOut == null || idOut.Length < 1 || sink == null || responseOut == null || responseOut.Length < 1) return false;
        MuxSession entry = CreateSession(transport, sink);
        byte[] resp = EstablishSession(entry, rawSuites, clientSalt, reqSuite, trace, reqMap);
        if (resp == null)
        {
            DisposeSessionCrypto(entry);
            return false;
        }
        lock (_sync) _sessions[entry.Id] = entry;
        idOut[0] = entry.Id;
        responseOut[0] = resp;
        return true;
    }

    private MuxSession CreateSession(string transport, object sink)
    {
        byte[] channel = new byte[16];
        Random(channel);
        MuxSession entry = new MuxSession();
        entry.Id = Hex(channel);
        entry.Sink = sink;
        entry.IsWebSocket = (transport == "websocket");
        HookBackpressure(entry);
        return entry;
    }

    private void HookBackpressure(MuxSession session)
    {
        try
        {
            Action onWritable = delegate() { DrainOutbound(session); };
            session.BackpressureHooked = session.Sink.Equals(new object[] { "mux_on_writable", onWritable });
        }
        catch { session.BackpressureHooked = false; }
    }

    private bool IsSinkWritable(MuxSession session)
    {
        if (!session.BackpressureHooked) return true;
        try { return session.Sink.Equals(new object[] { "mux_is_writable" }); }
        catch { return true; }
    }

    private bool FeedMux(string id, byte[] wire, int now)
    {
        MuxSession entry;
        lock (_sync) if (!_sessions.TryGetValue(id, out entry)) return false;
        if (!entry.Established)
        {
            byte[] plain, trace, nonce;
            int mode, flags, suite;
            if (!UnpackStateless(wire, now, out plain, out mode, out flags, out suite, out trace, out nonce)) { CloseMux(id); return false; }
            if (mode != ModeHandshake || (flags & StatelessFlagResponse) != 0) { CloseMux(id); return false; }
            Dictionary<string, object> req = DecodeMap(plain);
            if (req == null || GetString(req, "op") != "session_open") { CloseMux(id); return false; }
            object suitesObj;
            req.TryGetValue("suites", out suitesObj);
            byte[] clientSalt = GetBytes(req, "client_salt");
            byte[] respWire = EstablishSession(entry, suitesObj, clientSalt, suite, trace, req);
            if (respWire == null) { CloseMux(id); return false; }
            if (!WriteRawToSink(entry, respWire)) { CloseMux(id); return false; }
            return true;
        }

        if (wire == null || wire.Length < MinSessionFrameSize)
        {
            CloseMux(id);
            return false;
        }
        int off = 0;
        while (off < wire.Length)
        {
            int sMode, sFlags, consumed;
            uint streamId;
            byte[] sPlain;
            if (!UnpackSessionFrameAt(entry, wire, off, wire.Length - off, out sMode, out sFlags, out streamId, out sPlain, out consumed))
            {
                CloseMux(id);
                return false;
            }
            if (!DispatchSessionFrame(entry, sMode, sFlags, streamId, sPlain))
            {
                CloseMux(id);
                return false;
            }
            off += consumed;
        }
        return true;
    }

    private bool DispatchSessionFrame(MuxSession entry, int sMode, int sFlags, uint streamId, byte[] sPlain)
    {
        if (streamId == 0) return HandleStream0(entry, sMode, sFlags, sPlain);
        if (sMode == ModeStreamOpen) return HandleStreamOpen(entry, streamId, sPlain);

        LogicalStream current;
        lock (entry.StateLock)
        {
            if (!entry.Streams.TryGetValue(streamId, out current))
            {
                return sMode == ModeStreamClose || sMode == ModeStreamReset || sMode == ModeStreamWindow;
            }
        }

        if (sMode == ModeStreamData)
        {
            bool fin = (sFlags & SessFlagFIN) != 0;
            if (current.IsTunnel) return HandleTunnelData(entry, current, sPlain, fin);
            if (current.IsPty) return HandlePtyInput(entry, current, sPlain, fin);
            if (current.Target == "fs.upload") return ReceiveUpload(entry, current, sPlain, fin);
            if (current.Target == "echo")
            {
                if (current.ReceiveBytes + sPlain.Length > current.ReceiveWindow)
                    return SendReset(entry, streamId, ErrWindowViolation, "stream receive window exceeded");
                current.ReceiveBytes += sPlain.Length;
                if (!QueueUplinkData(entry, current, sPlain, 0, sPlain.Length, true))
                    return SendReset(entry, streamId, ErrBusy, "stream pending output exceeded limit");
                if (fin) return CloseStream(entry, current);
                return true;
            }
            return SendReset(entry, streamId, ErrUnsupported, "stream does not accept input");
        }
        if (sMode == ModeStreamWindow)
        {
            if (sPlain.Length != 4) return SendReset(entry, streamId, ErrProtocolError, "invalid window frame");
            uint credit = ReadBE32(sPlain, 0);
            bool resumeTunnel = false;
            lock (entry.StateLock)
            {
                current.SendWindow = Math.Min(MaxSendWindow, current.SendWindow + credit);
                if (current.PendingChunks.Count > 0 && !current.InReadyQueue)
                {
                    current.InReadyQueue = true;
                    entry.ReadyStreams.Enqueue(current);
                }
                if (current.IsTunnel && current.UplinkPaused && current.SendWindow > 0 && current.PendingBytes <= UplinkLowWater)
                    resumeTunnel = true;
            }
            if (!DrainOutbound(entry)) return false;
            if (resumeTunnel) KickTunnelUplinkRead(entry, current);
            if (!current.IsTunnel && (current.Target == "fs.download" || current.Target == "log.tail")) return PumpDownload(entry, current);
            return true;
        }
        if (sMode == ModeStreamClose)
        {
            if (current.IsTunnel)
            {
                lock (current.TunnelLock) { current.RemoteClosed = true; }
                KickTunnelDownlinkWrite(entry, current);
                return true;
            }
            if (current.IsPty)
            {
                ClosePtyProcess(current);
                lock (entry.StateLock) { current.RemoteClosed = true; }
                return CloseStream(entry, current);
            }
            if (current.Target == "fs.upload") return ReceiveUpload(entry, current, null, true);
            lock (entry.StateLock) { current.RemoteClosed = true; }
            return CloseStream(entry, current);
        }
        if (sMode == ModeStreamReset)
        {
            RemoveStream(entry, current, true);
            return true;
        }
        return SendReset(entry, streamId, ErrProtocolError, "unexpected stream mode");
    }

    private byte[] ApplyMuxHello(MuxSession entry, byte[] plain)
    {
        if (plain == null || plain.Length < 29) return null;
        int ver = ReadBE16(plain, 0);
        if (ver != ProtocolVer) return null;
        ushort peerFlags = ReadBE16(plain, 3);
        ushort localFlags = (ushort)(0x0001 | 0x0002 | 0x0008 | 0x0010 | 0x0020 | (entry.IsWebSocket ? 0x0004 : 0));
        ushort effFlags = (ushort)(localFlags & peerFlags);
        int reqMaxTotal = ReadBE16(plain, 5);
        int reqReserved = ReadBE16(plain, 7);
        int reqMaxTunnel = ReadBE16(plain, 9);
        int reqInitWin = (int)ReadBE32(plain, 11);
        int reqMaxWin = (int)ReadBE32(plain, 15);
        uint reqSessBuf = ReadBE32(plain, 19);
        int reqConnConc = ReadBE16(plain, 23);
        int reqMaxChunk = (int)ReadBE32(plain, 25);

        int maxTotal = reqMaxTotal > 0 ? Math.Min(reqMaxTotal, DefaultMaxTotalStreams) : DefaultMaxTotalStreams;
        int reserved = reqReserved > 0 ? Math.Min(reqReserved, Math.Max(1, maxTotal - 1)) : Math.Min(DefaultReservedAdminStreams, Math.Max(1, maxTotal - 1));
        int maxTunnelCap = Math.Max(1, maxTotal - reserved);
        int maxTunnel = reqMaxTunnel > 0 ? Math.Min(reqMaxTunnel, maxTunnelCap) : Math.Min(DefaultMaxTunnelStreams, maxTunnelCap);
        int initWin = reqInitWin > 0 ? Math.Max(65536, Math.Min(reqInitWin, HardMaxWindow)) : DefaultInitialWindow;
        int maxWin = reqMaxWin > 0 ? Math.Max(initWin, Math.Min(reqMaxWin, HardMaxWindow)) : Math.Max(initWin, DefaultMaxWindow);
        int sessBuf = reqSessBuf > 0 ? (int)Math.Max(1048576U, Math.Min(reqSessBuf, (uint)DefaultSessionBuffer)) : DefaultSessionBuffer;
        int connConc = reqConnConc > 0 ? Math.Max(1, Math.Min(reqConnConc, 64)) : DefaultMaxConnectConc;
        int maxChunk = reqMaxChunk > 0 ? Math.Max(4096, Math.Min(reqMaxChunk, 262144)) : DefaultMaxChunk;

        lock (entry.StateLock)
        {
            entry.PeerCoalesce = entry.IsWebSocket && ((effFlags & 0x0004) != 0);
            entry.PeerStreamGzip = (effFlags & 0x0010) != 0;
            entry.MaxTotalStreams = maxTotal;
            entry.ReservedAdminStreams = reserved;
            entry.MaxTunnelStreams = maxTunnel;
            entry.InitialWindowBytes = initWin;
            entry.MaxWindowBytes = maxWin;
            entry.SessionBufferBytes = sessBuf;
            entry.MaxConnectConcurrency = connConc;
            entry.MaxChunkBytes = maxChunk;
        }

        byte[] resp = new byte[29];
        WriteBE16(resp, 0, ProtocolVer);
        resp[2] = RuntimeTierCode();
        WriteBE16(resp, 3, localFlags);
        WriteBE16(resp, 5, (ushort)maxTotal);
        WriteBE16(resp, 7, (ushort)reserved);
        WriteBE16(resp, 9, (ushort)maxTunnel);
        WriteBE32(resp, 11, (uint)initWin);
        WriteBE32(resp, 15, (uint)maxWin);
        WriteBE32(resp, 19, (uint)sessBuf);
        WriteBE16(resp, 23, (ushort)connConc);
        WriteBE32(resp, 25, (uint)maxChunk);
        return resp;
    }

    private bool HandleStream0(MuxSession entry, int mode, int flags, byte[] plain)
    {
        if (mode == ModeKeepalive)
        {
            return EnqueueControlAndDrain(entry, ModeKeepalive, SessFlagResponse, 0, new byte[0]);
        }
        if (mode == ModeHandshake)
        {
            byte[] resp = ApplyMuxHello(entry, plain);
            if (resp == null) return false;
            return EnqueueControlAndDrain(entry, ModeHandshake, SessFlagResponse, 0, resp);
        }
        if (mode == ModePolicySync)
        {
            TunnelPolicy policy = ParsePolicySync(plain);
            if (policy == null) return false;
            lock (entry.StateLock)
            {
                entry.Policy = policy;
                entry.PolicyEpoch = policy.Epoch;
            }
            byte[] ack = new byte[2];
            WriteBE16(ack, 0, policy.Epoch);
            return EnqueueControlAndDrain(entry, ModePolicySync, SessFlagResponse, 0, ack);
        }
        if (mode == ModeUnaryRPC)
        {
            if (plain.Length < 4) return false;
            byte[] ntlvBytes = Slice(plain, 4, plain.Length - 4);
            byte[] respBytes;
            bool isErr;
            if (!DispatchRpc(ntlvBytes, out respBytes, out isErr)) return false;
            byte[] outPayload = new byte[4 + respBytes.Length];
            Buffer.BlockCopy(plain, 0, outPayload, 0, 4);
            Buffer.BlockCopy(respBytes, 0, outPayload, 4, respBytes.Length);
            int outFlags = SessFlagResponse | (isErr ? SessFlagError : 0);
            if (entry.PeerStreamGzip && outPayload.Length >= 1024)
            {
                byte[] gz = TryGzipSlice(outPayload, 0, outPayload.Length);
                if (gz != null) { outPayload = gz; outFlags |= SessFlagGzip; }
            }
            return EnqueueControlAndDrain(entry, ModeUnaryRPC, outFlags, 0, outPayload);
        }
        return false;
    }

    private byte RuntimeTierCode()
    {
#if NET8_MODERN
        return 6;
#else
        if ((_runtimeFlags & 0x0200) != 0) return 6;
        if ((_runtimeFlags & 0x0100) != 0) return 5;
        return 4;
#endif
    }

    private static TunnelPolicy ParsePolicySync(byte[] data)
    {
        if (data == null || data.Length < 14) return null;
        int pos = 0;
        TunnelPolicy p = new TunnelPolicy();
        p.Epoch = ReadBE16(data, pos); pos += 2;
        if (!ReadCidrList(data, ref pos, 4, 32, out p.AllowV4)) return null;
        if (!ReadCidrList(data, ref pos, 4, 32, out p.DenyV4)) return null;
        if (!ReadCidrList(data, ref pos, 16, 128, out p.AllowV6)) return null;
        if (!ReadCidrList(data, ref pos, 16, 128, out p.DenyV6)) return null;
        if (!ReadPortList(data, ref pos, out p.AllowPorts)) return null;
        if (!ReadPortList(data, ref pos, out p.DenyPorts)) return null;
        if (pos < data.Length) p.Flags = data[pos++];
        if ((p.Flags & 0x04) != 0)
        {
            if (pos + 2 > data.Length) return null;
            int ruleCount = ReadBE16(data, pos); pos += 2;
            p.ScopedRules = new ScopedRule[ruleCount];
            for (int i = 0; i < ruleCount; i++)
            {
                if (pos >= data.Length) return null;
                byte hdr = data[pos++];
                bool allow = (hdr & 0x01) != 0;
                int kind = (hdr >> 1) & 0x07;
                CidrRule cidr = null;
                string domain = null;
                if (kind == 1)
                {
                    if (pos + 5 > data.Length) return null;
                    byte[] net = new byte[4];
                    Buffer.BlockCopy(data, pos, net, 0, 4);
                    int prefix = data[pos + 4];
                    pos += 5;
                    if (prefix > 32) return null;
                    cidr = new CidrRule { Network = net, PrefixLen = prefix };
                }
                else if (kind == 2)
                {
                    if (pos + 17 > data.Length) return null;
                    byte[] net = new byte[16];
                    Buffer.BlockCopy(data, pos, net, 0, 16);
                    int prefix = data[pos + 16];
                    pos += 17;
                    if (prefix > 128) return null;
                    cidr = new CidrRule { Network = net, PrefixLen = prefix };
                }
                else if (kind == 3 || kind == 4)
                {
                    if (pos >= data.Length) return null;
                    int slen = data[pos++];
                    if (slen < 1 || slen > 253 || pos + slen > data.Length) return null;
                    for (int j = 0; j < slen; j++)
                    {
                        byte c = data[pos + j];
                        if (c <= 0x20 || c >= 0x7F) return null;
                    }
                    domain = Encoding.ASCII.GetString(data, pos, slen).ToLowerInvariant();
                    pos += slen;
                }
                else if (kind != 0)
                {
                    return null;
                }
                if (pos + 2 > data.Length) return null;
                int portCount = ReadBE16(data, pos); pos += 2;
                if (pos + portCount * 4 > data.Length) return null;
                PortRange[] ports = new PortRange[portCount];
                for (int j = 0; j < portCount; j++)
                {
                    ushort start = ReadBE16(data, pos);
                    ushort end = ReadBE16(data, pos + 2);
                    pos += 4;
                    if (start > end) return null;
                    ports[j] = new PortRange { Start = start, End = end };
                }
                p.ScopedRules[i] = new ScopedRule
                {
                    Allow = allow,
                    TargetKind = kind,
                    Cidr = cidr,
                    DomainSuffix = domain,
                    Ports = ports
                };
            }
        }
        if (pos != data.Length) return null;
        return p;
    }

    private static bool ReadCidrList(byte[] data, ref int pos, int ipLen, int maxPrefix, out CidrRule[] list)
    {
        list = null;
        if (pos + 2 > data.Length) return false;
        int count = ReadBE16(data, pos); pos += 2;
        int itemSize = ipLen + 1;
        if (pos + count * itemSize > data.Length) return false;
        list = new CidrRule[count];
        for (int i = 0; i < count; i++)
        {
            byte[] net = new byte[ipLen];
            Buffer.BlockCopy(data, pos, net, 0, ipLen);
            int prefix = data[pos + ipLen];
            if (prefix > maxPrefix) return false;
            list[i] = new CidrRule { Network = net, PrefixLen = prefix };
            pos += itemSize;
        }
        return true;
    }

    private static bool ReadPortList(byte[] data, ref int pos, out PortRange[] list)
    {
        list = null;
        if (pos + 2 > data.Length) return false;
        int count = ReadBE16(data, pos); pos += 2;
        if (pos + count * 4 > data.Length) return false;
        list = new PortRange[count];
        for (int i = 0; i < count; i++)
        {
            ushort s = ReadBE16(data, pos);
            ushort e = ReadBE16(data, pos + 2);
            if (s > e) return false;
            list[i] = new PortRange { Start = s, End = e };
            pos += 4;
        }
        return true;
    }

    private bool HandleStreamOpen(MuxSession entry, uint streamId, byte[] plain)
    {
        if (plain == null || plain.Length < 1) return SendReset(entry, streamId, ErrProtocolError, "empty stream open");
        byte targetType = plain[0];
        if (targetType == 0x01) return HandleTunnelStreamOpen(entry, streamId, plain);
        if (targetType == StreamTargetPty) return HandlePtyStreamOpen(entry, streamId, plain);
        if (targetType == 0x00) return HandleGenericStreamOpen(entry, streamId, plain);
        return SendReset(entry, streamId, ErrProtocolError, "unknown stream target type");
    }

    private bool HandlePtyStreamOpen(MuxSession entry, uint streamId, byte[] plain)
    {
        if ((streamId & 1U) == 0)
            return SendReset(entry, streamId, ErrProtocolError, "client stream id must be odd");
        if (plain == null || plain.Length < 14)
            return SendReset(entry, streamId, ErrProtocolError, "PTY open payload truncated");

        int off = 1;
        int cols = ReadBE16(plain, off);
        int rows = ReadBE16(plain, off + 2);
        off += 4;
        if (cols <= 0) cols = 80;
        if (rows <= 0) rows = 24;

        if (plain.Length - off < 2) return SendReset(entry, streamId, ErrProtocolError, "PTY shell len truncated");
        int shellLen = ReadBE16(plain, off); off += 2;
        if (plain.Length - off < shellLen + 2) return SendReset(entry, streamId, ErrProtocolError, "PTY shell truncated");
        string shell = shellLen > 0 ? Encoding.UTF8.GetString(plain, off, shellLen) : "";
        off += shellLen;

        int cwdLen = ReadBE16(plain, off); off += 2;
        if (plain.Length - off < cwdLen + 2) return SendReset(entry, streamId, ErrProtocolError, "PTY cwd truncated");
        string cwd = cwdLen > 0 ? Encoding.UTF8.GetString(plain, off, cwdLen) : "";
        off += cwdLen;

        int envCnt = ReadBE16(plain, off); off += 2;
        Dictionary<string, string> envMap = new Dictionary<string, string>(StringComparer.Ordinal);
        for (int i = 0; i < envCnt; i++)
        {
            if (plain.Length - off < 2) return SendReset(entry, streamId, ErrProtocolError, "PTY env key len truncated");
            int kLen = ReadBE16(plain, off); off += 2;
            if (plain.Length - off < kLen + 2) return SendReset(entry, streamId, ErrProtocolError, "PTY env key truncated");
            string k = Encoding.UTF8.GetString(plain, off, kLen); off += kLen;
            int vLen = ReadBE16(plain, off); off += 2;
            if (plain.Length - off < vLen) return SendReset(entry, streamId, ErrProtocolError, "PTY env val truncated");
            string v = Encoding.UTF8.GetString(plain, off, vLen); off += vLen;
            envMap[k] = v;
        }

        if (plain.Length - off < 2) return SendReset(entry, streamId, ErrProtocolError, "PTY term len truncated");
        int termLen = ReadBE16(plain, off); off += 2;
        if (plain.Length - off != termLen + 1) return SendReset(entry, streamId, ErrProtocolError, "PTY term/flags length mismatch");
        string term = termLen > 0 ? Encoding.UTF8.GetString(plain, off, termLen) : "xterm-256color";
        off += termLen;
        byte ptyFlags = plain[off];
        bool allowPipe = (ptyFlags & PtyFlagAllowPipeFallback) != 0;

        LogicalStream logical;
        lock (entry.StateLock)
        {
            if (entry.Closed) return false;
            if (entry.Streams.ContainsKey(streamId))
                return SendReset(entry, streamId, ErrProtocolError, "duplicate stream id");
            if (entry.Streams.Count >= entry.MaxTotalStreams)
                return SendReset(entry, streamId, ErrStreamLimit, "max total streams exceeded");
            logical = new LogicalStream
            {
                Id = streamId,
                IsTunnel = false,
                IsPty = true,
                Target = "cmd.pty",
                SendWindow = entry.InitialWindowBytes,
                ReceiveWindow = entry.InitialWindowBytes,
                PtyMetaPayload = Slice(plain, 1, plain.Length - 1),
                PtyCols = cols,
                PtyRows = rows,
                PtyShell = shell,
                PtyCwd = cwd,
                PtyEnv = envMap,
                PtyTerm = term,
                PtyAllowPipe = allowPipe
            };
            entry.Streams[streamId] = logical;
        }

        try
        {
            Thread worker = new Thread(delegate() { RunPtyStream(entry, logical); });
            worker.IsBackground = true;
            worker.Start();
            return true;
        }
        catch (Exception ex)
        {
            return SendReset(entry, streamId, ErrResourceExhausted, ex.Message);
        }
    }

    private string ResolveStagedHelperPath()
    {
        object[] holder = new object[1];
        if (!Call(new object[] { "_get_cached_plugin", "dotnet.native_loader.helper", holder }) || holder[0] == null)
            return null;
        try
        {
            Dictionary<string, object> args = new Dictionary<string, object>();
            args["action"] = "native_status";
            Dictionary<string, object> outMap = new Dictionary<string, object>();
            if (holder[0].Equals(new object[] { "exec", args, outMap }) && GetString(outMap, "helper_staged") == "1")
            {
                string hp = GetString(outMap, "helper_path");
                if (hp.Length > 0 && File.Exists(hp)) return hp;
            }
        }
        catch { }
        return null;
    }

    private void RunPtyStream(MuxSession entry, LogicalStream stream)
    {
        if (entry == null || stream == null) return;
        string helperPath = ResolveStagedHelperPath();
        bool startedNative = false;
        if (!string.IsNullOrEmpty(helperPath))
        {
            Process proc = null;
            try
            {
                ProcessStartInfo psi = new ProcessStartInfo(helperPath);
                psi.UseShellExecute = false;
                psi.CreateNoWindow = true;
                psi.RedirectStandardInput = true;
                psi.RedirectStandardOutput = true;
                psi.RedirectStandardError = true;
                proc = Process.Start(psi);
                if (proc != null)
                {
                    Stream errStream = proc.StandardError.BaseStream;
                    Thread errDrain = new Thread(delegate() { DrainStreamQuiet(errStream); });
                    errDrain.IsBackground = true;
                    errDrain.Start();

                    Stream stdin = proc.StandardInput.BaseStream;
                    byte[] hdr = new byte[20];
                    hdr[0] = (byte)'R'; hdr[1] = (byte)'T'; hdr[2] = (byte)'H'; hdr[3] = (byte)'P';
                    hdr[4] = 1;
                    hdr[5] = HlpModePty;
                    WriteBE32(hdr, 12, (uint)stream.PtyMetaPayload.Length);
                    stdin.Write(hdr, 0, hdr.Length);
                    stdin.Write(stream.PtyMetaPayload, 0, stream.PtyMetaPayload.Length);
                    stdin.Flush();

                    Stream stdout = proc.StandardOutput.BaseStream;
                    byte[] firstHdr = new byte[5];
                    if (ReadFullyStream(stdout, firstHdr, 0, 5) && firstHdr[0] == PtySubReady)
                    {
                        uint rLenU = ReadBE32(firstHdr, 1);
                        if (rLenU <= MaxFramePayload)
                        {
                            int rLen = (int)rLenU;
                            byte[] readyPay = new byte[rLen];
                            if (rLen == 0 || ReadFullyStream(stdout, readyPay, 0, rLen))
                            {
                                startedNative = true;
                                bool abortedEarly = false;
                                lock (stream.PtyInputLock)
                                {
                                    if (stream.Closed || entry.Closed)
                                    {
                                        abortedEarly = true;
                                    }
                                    else
                                    {
                                        stream.PtyProc = proc;
                                        stream.PtyStdin = stdin;
                                        stream.PtyHelperMode = true;
                                        stream.PtyStarted = true;
                                    }
                                    Monitor.PulseAll(stream.PtyInputLock);
                                }
                                if (abortedEarly)
                                {
                                    TryKillProcess(proc);
                                    return;
                                }
                                SendPtySubframe(entry, stream, PtySubReady, readyPay, 0, readyPay.Length);

                                bool sentExit = false;
                                byte[] fHdr = new byte[5];
                                while (!stream.Closed && !entry.Closed && ReadFullyStream(stdout, fHdr, 0, 5))
                                {
                                    byte sub = fHdr[0];
                                    uint lenU = ReadBE32(fHdr, 1);
                                    if (lenU > MaxFramePayload) break;
                                    int len = (int)lenU;
                                    byte[] pay = new byte[len];
                                    if (len > 0 && !ReadFullyStream(stdout, pay, 0, len)) break;
                                    SendPtySubframe(entry, stream, sub, pay, 0, pay.Length);
                                    if (sub == PtySubExit)
                                    {
                                        sentExit = true;
                                        break;
                                    }
                                }
                                if (!sentExit && !stream.Closed && !entry.Closed)
                                {
                                    int ec = 0;
                                    try { proc.WaitForExit(5000); if (proc.HasExited) ec = proc.ExitCode; } catch { }
                                    byte[] exitPay = new byte[4];
                                    WriteBE32(exitPay, 0, (uint)ec);
                                    SendPtySubframe(entry, stream, PtySubExit, exitPay, 0, 4);
                                }
                                if (!stream.Closed && !entry.Closed)
                                {
                                    CloseStream(entry, stream);
                                }
                                return;
                            }
                        }
                    }
                }
            }
            catch { }
            finally
            {
                if (!startedNative && proc != null) TryKillProcess(proc);
            }
        }

        if (!stream.PtyAllowPipe)
        {
            lock (stream.PtyInputLock)
            {
                stream.PtyStarted = true;
                Monitor.PulseAll(stream.PtyInputLock);
            }
            SendReset(entry, stream.Id, ErrUnsupported, "native PTY helper unavailable and pipe fallback disabled");
            return;
        }

        Process pipeProc = null;
        try
        {
            bool isWin = Path.DirectorySeparatorChar == '\\';
            string shell = stream.PtyShell;
            if (string.IsNullOrEmpty(shell))
            {
                shell = isWin ? "cmd.exe" : "/bin/sh";
            }
            else if (!isWin)
            {
                if (shell == "sh" && File.Exists("/bin/sh")) shell = "/bin/sh";
                else if (shell == "bash" && File.Exists("/bin/bash")) shell = "/bin/bash";
            }
            ProcessStartInfo psi = new ProcessStartInfo(shell);
            psi.UseShellExecute = false;
            psi.CreateNoWindow = true;
            psi.RedirectStandardInput = true;
            psi.RedirectStandardOutput = true;
            psi.RedirectStandardError = true;
            if (!string.IsNullOrEmpty(stream.PtyCwd) && Directory.Exists(stream.PtyCwd))
                psi.WorkingDirectory = stream.PtyCwd;
            if (stream.PtyEnv != null)
            {
                foreach (KeyValuePair<string, string> kv in stream.PtyEnv)
                    psi.EnvironmentVariables[kv.Key] = kv.Value;
            }
            if (!string.IsNullOrEmpty(stream.PtyTerm))
                psi.EnvironmentVariables["TERM"] = stream.PtyTerm;
            psi.EnvironmentVariables["COLUMNS"] = stream.PtyCols.ToString(CultureInfo.InvariantCulture);
            psi.EnvironmentVariables["LINES"] = stream.PtyRows.ToString(CultureInfo.InvariantCulture);

            pipeProc = Process.Start(psi);
            if (pipeProc == null) throw new InvalidOperationException("failed to start shell process");
            Stream stdin = pipeProc.StandardInput.BaseStream;
            bool abortedEarly = false;
            lock (stream.PtyInputLock)
            {
                if (stream.Closed || entry.Closed)
                {
                    abortedEarly = true;
                }
                else
                {
                    stream.PtyProc = pipeProc;
                    stream.PtyStdin = stdin;
                    stream.PtyHelperMode = false;
                    stream.PtyPipeWindows = isWin;
                    stream.PtyLastCr = false;
                    stream.PtyStarted = true;
                }
                Monitor.PulseAll(stream.PtyInputLock);
            }
            if (abortedEarly)
            {
                TryKillProcess(pipeProc);
                return;
            }

            int pid = 0;
            try { pid = pipeProc.Id; } catch { }
            string readyJson = "{\"pty_mode\":\"pipe\",\"pid\":" + pid.ToString(CultureInfo.InvariantCulture)
                + ",\"shell\":\"" + JsonEscape(shell)
                + "\",\"cols\":" + stream.PtyCols.ToString(CultureInfo.InvariantCulture)
                + ",\"rows\":" + stream.PtyRows.ToString(CultureInfo.InvariantCulture) + "}";
            byte[] readyBytes = Encoding.UTF8.GetBytes(readyJson);
            SendPtySubframe(entry, stream, PtySubReady, readyBytes, 0, readyBytes.Length);

            Stream stderrStream = pipeProc.StandardError.BaseStream;
            Thread stderrThread = new Thread(delegate() { PumpPtyPipeStream(entry, stream, stderrStream); });
            stderrThread.IsBackground = true;
            stderrThread.Start();

            PumpPtyPipeStream(entry, stream, pipeProc.StandardOutput.BaseStream);
            try { stderrThread.Join(2000); } catch { }

            int ec = 0;
            try { pipeProc.WaitForExit(); ec = pipeProc.ExitCode; } catch { }
            if (!stream.Closed && !entry.Closed)
            {
                byte[] exitPay = new byte[4];
                WriteBE32(exitPay, 0, (uint)ec);
                SendPtySubframe(entry, stream, PtySubExit, exitPay, 0, 4);
                CloseStream(entry, stream);
            }
        }
        catch (Exception ex)
        {
            lock (stream.PtyInputLock)
            {
                stream.PtyStarted = true;
                Monitor.PulseAll(stream.PtyInputLock);
            }
            if (pipeProc != null) TryKillProcess(pipeProc);
            if (!stream.Closed && !entry.Closed)
                SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
    }

    private void PumpPtyPipeStream(MuxSession entry, LogicalStream stream, Stream src)
    {
        try
        {
            int chunkMax = Math.Max(256, Math.Min(32768, entry.MaxChunkBytes - 1));
            byte[] buf = new byte[chunkMax];
            int n;
            while (!stream.Closed && !entry.Closed && (n = src.Read(buf, 0, buf.Length)) > 0)
            {
                if (!SendPtySubframe(entry, stream, PtySubOutput, buf, 0, n)) break;
            }
        }
        catch { }
    }

    private static void DrainStreamQuiet(Stream src)
    {
        try
        {
            byte[] buf = new byte[1024];
            while (src.Read(buf, 0, buf.Length) > 0) { }
        }
        catch { }
    }

    private bool HandlePtyInput(MuxSession entry, LogicalStream stream, byte[] data, bool fin)
    {
        int len = data != null ? data.Length : 0;
        uint creditToSend = 0;
        lock (entry.StateLock)
        {
            if (stream.Closed) return true;
            if (stream.ReceiveBytes + len > stream.ReceiveWindow)
                return SendReset(entry, stream.Id, ErrWindowViolation, "stream receive window exceeded");
            stream.ReceiveBytes += len;
            stream.ConsumedUnacked += len;
            if (stream.ConsumedUnacked >= 65536)
            {
                creditToSend = (uint)stream.ConsumedUnacked;
                stream.ReceiveBytes = Math.Max(0, stream.ReceiveBytes - creditToSend);
                stream.ConsumedUnacked = 0;
            }
        }
        if (creditToSend > 0) SendWindow(entry, stream, creditToSend);

        lock (stream.PtyInputLock)
        {
            if (!stream.PtyStarted && !stream.Closed && !entry.Closed)
                Monitor.Wait(stream.PtyInputLock, 5000);
            if (stream.Closed || entry.Closed) return true;
            Stream stdin = stream.PtyStdin;
            if (stdin != null && len >= 1)
            {
                byte sub = data[0];
                try
                {
                    if (stream.PtyHelperMode)
                    {
                        int plen = len - 1;
                        byte[] hdr = new byte[5];
                        hdr[0] = sub;
                        WriteBE32(hdr, 1, (uint)plen);
                        stdin.Write(hdr, 0, 5);
                        if (plen > 0) stdin.Write(data, 1, plen);
                        stdin.Flush();
                    }
                    else
                    {
                        if (sub == PtySubInput && len > 1)
                        {
                            byte[] norm = NormalizePtyPipeInput(stream, data, 1, len - 1);
                            if (norm.Length > 0)
                            {
                                stdin.Write(norm, 0, norm.Length);
                                stdin.Flush();
                            }
                        }
                        else if (sub == PtySubSignal && len >= 2)
                        {
                            byte sig = data[1];
                            if (sig == 9 || sig == 15)
                            {
                                TryKillProcess(stream.PtyProc);
                            }
                            else if (sig == 2)
                            {
                                try { stdin.WriteByte(0x03); stdin.Flush(); }
                                catch { TryKillProcess(stream.PtyProc); }
                            }
                        }
                    }
                }
                catch { }
            }
            if (fin && stdin != null)
            {
                try { stdin.Close(); } catch { }
                stream.PtyStdin = null;
            }
        }
        if (fin)
        {
            lock (entry.StateLock) { stream.RemoteClosed = true; }
        }
        return true;
    }

    private static byte[] NormalizePtyPipeInput(LogicalStream stream, byte[] frame, int off, int len)
    {
        using (MemoryStream ms = new MemoryStream(len + (stream.PtyPipeWindows ? 8 : 0)))
        {
            bool lastCr = stream.PtyLastCr;
            int end = off + len;
            for (int i = off; i < end; i++)
            {
                byte b = frame[i];
                if (b == (byte)'\r')
                {
                    if (stream.PtyPipeWindows)
                    {
                        ms.WriteByte((byte)'\r');
                        ms.WriteByte((byte)'\n');
                    }
                    else
                    {
                        ms.WriteByte((byte)'\n');
                    }
                    lastCr = true;
                }
                else if (b == (byte)'\n')
                {
                    if (lastCr)
                    {
                        lastCr = false;
                    }
                    else
                    {
                        if (stream.PtyPipeWindows) ms.WriteByte((byte)'\r');
                        ms.WriteByte((byte)'\n');
                    }
                }
                else
                {
                    lastCr = false;
                    ms.WriteByte(b);
                }
            }
            stream.PtyLastCr = lastCr;
            return ms.ToArray();
        }
    }

    private bool SendPtySubframe(MuxSession entry, LogicalStream stream, byte subType, byte[] data, int off, int len)
    {
        int maxPart = Math.Max(256, Math.Min(32768, entry.MaxChunkBytes - 1));
        if (subType != PtySubOutput || len <= maxPart)
        {
            byte[] framed = new byte[1 + len];
            framed[0] = subType;
            if (len > 0) Buffer.BlockCopy(data, off, framed, 1, len);
            return WaitAndQueuePtyData(entry, stream, framed);
        }
        int pos = 0;
        while (pos < len && !stream.Closed && !stream.LocalClosed && !entry.Closed)
        {
            int n = Math.Min(maxPart, len - pos);
            byte[] framed = new byte[1 + n];
            framed[0] = subType;
            Buffer.BlockCopy(data, off + pos, framed, 1, n);
            if (!WaitAndQueuePtyData(entry, stream, framed)) return false;
            pos += n;
        }
        return true;
    }

    private bool WaitAndQueuePtyData(MuxSession entry, LogicalStream stream, byte[] framed)
    {
        while (true)
        {
            lock (entry.StateLock)
            {
                if (stream.Closed || stream.LocalClosed || entry.Closed || !entry.Streams.ContainsKey(stream.Id))
                    return false;
                if (stream.PendingBytes + framed.Length <= MaxBufferedNonTunnelBytes)
                {
                    stream.PendingChunks.Enqueue(new PendingChunk { Data = framed, Offset = 0, Length = framed.Length, ReceiveCredit = 0 });
                    stream.PendingBytes += framed.Length;
                    if (!stream.InReadyQueue)
                    {
                        stream.InReadyQueue = true;
                        entry.ReadyStreams.Enqueue(stream);
                    }
                    break;
                }
            }
            Thread.Sleep(5);
        }
        return DrainOutbound(entry);
    }

    private static void ClosePtyProcess(LogicalStream stream)
    {
        Stream stdin = null;
        Process proc = null;
        lock (stream.PtyInputLock)
        {
            stdin = stream.PtyStdin;
            stream.PtyStdin = null;
            proc = stream.PtyProc;
            stream.PtyProc = null;
            Monitor.PulseAll(stream.PtyInputLock);
        }
        if (stdin != null) { try { stdin.Close(); } catch { } }
        if (proc != null) TryKillProcess(proc);
    }

    private static void TryKillProcess(Process proc)
    {
        if (proc == null) return;
        try { if (!proc.HasExited) proc.Kill(); } catch { }
        try { proc.Dispose(); } catch { }
    }

    private static bool ReadFullyStream(Stream src, byte[] dst, int off, int len)
    {
        int pos = off;
        while (pos < off + len)
        {
            int n = src.Read(dst, pos, off + len - pos);
            if (n <= 0) return false;
            pos += n;
        }
        return true;
    }

    private static string JsonEscape(string s)
    {
        if (string.IsNullOrEmpty(s)) return "";
        StringBuilder sb = new StringBuilder(s.Length);
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c == '\\' || c == '"') { sb.Append('\\').Append(c); }
            else if (c >= 0x20) sb.Append(c);
        }
        return sb.ToString();
    }

    private bool HandleTunnelStreamOpen(MuxSession entry, uint streamId, byte[] plain)
    {
        if (plain.Length < 16) return SendReset(entry, streamId, ErrProtocolError, "truncated tunnel open");
        if (plain[1] != 1) return SendReset(entry, streamId, ErrProtocolError, "unsupported tunnel open version");
        byte family = plain[2];
        if (family != 0 && family != 4 && family != 6) return SendReset(entry, streamId, ErrInvalidArgument, "invalid address family");
        ushort port = ReadBE16(plain, 3);
        if (port == 0) return SendReset(entry, streamId, ErrInvalidArgument, "invalid port");
        ushort reqEpoch = ReadBE16(plain, 5);
        uint connectTimeoutMs = ReadBE32(plain, 7);
        uint idleTimeoutMs = ReadBE32(plain, 11);
        if (connectTimeoutMs < 1000 || connectTimeoutMs > 120000) return SendReset(entry, streamId, ErrInvalidArgument, "invalid connect_timeout_ms");
        if (idleTimeoutMs != 0 && (idleTimeoutMs < 10000 || idleTimeoutMs > 86400000)) return SendReset(entry, streamId, ErrInvalidArgument, "invalid idle_timeout_ms");
        int hostLen = plain[15];
        if (hostLen < 1 || hostLen > 253 || plain.Length != 16 + hostLen) return SendReset(entry, streamId, ErrInvalidArgument, "invalid host length");
        string host = ValidateAsciiHost(plain, 16, hostLen);
        if (host == null) return SendReset(entry, streamId, ErrInvalidArgument, "invalid host");

        TunnelPolicy policySnapshot;
        LogicalStream logical;
        lock (entry.StateLock)
        {
            if (entry.Closed) return false;
            if (reqEpoch != entry.PolicyEpoch)
                return SendReset(entry, streamId, ErrPolicyEpochMismatch, "policy epoch mismatch");
            if (entry.Streams.ContainsKey(streamId))
                return SendReset(entry, streamId, ErrProtocolError, "duplicate stream id");
            int allowedTunnels = Math.Min(entry.MaxTunnelStreams, Math.Max(0, entry.MaxTotalStreams - entry.ReservedAdminStreams));
            if (entry.TunnelStreamCount >= allowedTunnels || entry.Streams.Count >= entry.MaxTotalStreams - entry.ReservedAdminStreams)
                return SendReset(entry, streamId, ErrStreamLimit, "tunnel stream limit exceeded");
            if (entry.ActiveConnects >= entry.MaxConnectConcurrency)
                return SendReset(entry, streamId, ErrBusy, "connect concurrency limit exceeded");
            policySnapshot = entry.Policy;
            logical = new LogicalStream
            {
                Id = streamId,
                IsTunnel = true,
                SendWindow = entry.InitialWindowBytes,
                ReceiveWindow = entry.InitialWindowBytes,
                IdleTimeoutMs = idleTimeoutMs,
                LastActivityTicks = DateTime.UtcNow.Ticks,
                ConnectSlotHeld = true
            };
            entry.Streams[streamId] = logical;
            entry.TunnelStreamCount++;
            entry.ActiveConnects++;
            EnsureIdleTimerLocked(entry);
        }

        StartTunnelConnect(entry, logical, host, port, family, (int)connectTimeoutMs, policySnapshot);
        return true;
    }

    private static string ValidateAsciiHost(byte[] buf, int off, int len)
    {
        for (int i = 0; i < len; i++)
        {
            byte b = buf[off + i];
            if (b <= 0x20 || b >= 0x7F || b == '/' || b == '@' || b == '[' || b == ']' || b == '%') return null;
        }
        return Encoding.ASCII.GetString(buf, off, len);
    }

    private void EnsureIdleTimerLocked(MuxSession entry)
    {
        if (entry.IdleTimer != null) return;
        entry.IdleTimer = new Timer(CheckIdleStreams, entry, 5000, 5000);
    }

    private void CheckIdleStreams(object state)
    {
        MuxSession entry = (MuxSession)state;
        List<LogicalStream> expired = null;
        long nowTicks = DateTime.UtcNow.Ticks;
        lock (entry.StateLock)
        {
            if (entry.Closed) return;
            foreach (LogicalStream s in entry.Streams.Values)
            {
                if (!s.IsTunnel || s.IdleTimeoutMs == 0 || !s.SocketConnected || s.Closed) continue;
                long elapsedMs = (nowTicks - Interlocked.Read(ref s.LastActivityTicks)) / TimeSpan.TicksPerMillisecond;
                if (elapsedMs >= s.IdleTimeoutMs)
                {
                    if (expired == null) expired = new List<LogicalStream>();
                    expired.Add(s);
                }
            }
        }
        if (expired != null)
        {
            for (int i = 0; i < expired.Count; i++) SendReset(entry, expired[i].Id, ErrIdleTimeout, "tunnel idle timeout");
        }
    }

    private void ReleaseConnectSlot(MuxSession entry, LogicalStream stream)
    {
        lock (entry.StateLock)
        {
            if (stream.ConnectSlotHeld)
            {
                stream.ConnectSlotHeld = false;
                if (entry.ActiveConnects > 0) entry.ActiveConnects--;
            }
        }
    }

    private void StartTunnelConnect(MuxSession entry, LogicalStream stream, string host, ushort port, byte family, int timeoutMs, TunnelPolicy policy)
    {
#if NET8_MODERN
        Task.Run(() => ConnectTunnelModernAsync(entry, stream, host, port, family, timeoutMs, policy));
#else
        ThreadPool.QueueUserWorkItem(delegate(object _) { ConnectTunnelLegacy(entry, stream, host, port, family, timeoutMs, policy); });
#endif
    }

    private static List<IPAddress> FilterAddresses(IPAddress[] addrs, byte family)
    {
        List<IPAddress> list = new List<IPAddress>();
        if (addrs == null) return list;
        for (int i = 0; i < addrs.Length; i++)
        {
            IPAddress ip = addrs[i];
            if (family == 4 && ip.AddressFamily != AddressFamily.InterNetwork) continue;
            if (family == 6 && ip.AddressFamily != AddressFamily.InterNetworkV6) continue;
            if (ip.AddressFamily != AddressFamily.InterNetwork && ip.AddressFamily != AddressFamily.InterNetworkV6) continue;
            list.Add(ip);
        }
        return list;
    }

    private static ushort MapSocketError(SocketError err)
    {
        switch (err)
        {
            case SocketError.ConnectionRefused: return ErrConnectRefused;
            case SocketError.NetworkUnreachable: return ErrNetworkUnreachable;
            case SocketError.HostUnreachable: return ErrHostUnreachable;
            case SocketError.TimedOut: return ErrConnectTimeout;
            case SocketError.ConnectionReset: return ErrConnectionReset;
            default: return ErrConnectFailed;
        }
    }

#if NET8_MODERN
    private async Task ConnectTunnelModernAsync(MuxSession entry, LogicalStream stream, string host, ushort port, byte family, int timeoutMs, TunnelPolicy policy)
    {
        CancellationTokenSource cts = new CancellationTokenSource(timeoutMs);
        lock (stream.TunnelLock) { stream.ConnectCts = cts; }
        try
        {
            IPAddress[] resolved;
            if (IPAddress.TryParse(host, out IPAddress literal))
            {
                resolved = new IPAddress[] { literal };
            }
            else
            {
                try { resolved = await Dns.GetHostAddressesAsync(host, cts.Token).ConfigureAwait(false); }
                catch (OperationCanceledException) { SendReset(entry, stream.Id, ErrConnectTimeout, "dns lookup timeout"); return; }
                catch (Exception ex) { SendReset(entry, stream.Id, ErrDnsFailed, ex.Message); return; }
            }
            List<IPAddress> candidates = FilterAddresses(resolved, family);
            if (candidates.Count == 0) { SendReset(entry, stream.Id, ErrDnsFailed, "no matching address family"); return; }

            List<IPAddress> allowed = new List<IPAddress>();
            for (int i = 0; i < candidates.Count; i++)
            {
                if (policy == null || policy.IsAllowed(host, candidates[i], port)) allowed.Add(candidates[i]);
            }
            if (allowed.Count == 0) { SendReset(entry, stream.Id, ErrDenied, "target denied by tunnel policy"); return; }

            ushort lastErr = ErrConnectFailed;
            string lastMsg = "connect failed";
            Socket connected = null;
            for (int i = 0; i < allowed.Count; i++)
            {
                if (stream.Closed || entry.Closed) return;
                Socket sock = new Socket(allowed[i].AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                sock.NoDelay = true;
                try
                {
                    await sock.ConnectAsync(new IPEndPoint(allowed[i], port), cts.Token).ConfigureAwait(false);
                    connected = sock;
                    break;
                }
                catch (OperationCanceledException)
                {
                    try { sock.Dispose(); } catch { }
                    SendReset(entry, stream.Id, ErrConnectTimeout, "connect timeout");
                    return;
                }
                catch (SocketException sex)
                {
                    lastErr = MapSocketError(sex.SocketErrorCode);
                    lastMsg = sex.Message;
                    try { sock.Dispose(); } catch { }
                }
                catch (Exception ex)
                {
                    lastErr = ErrConnectFailed;
                    lastMsg = ex.Message;
                    try { sock.Dispose(); } catch { }
                }
            }
            if (connected == null) { SendReset(entry, stream.Id, lastErr, lastMsg); return; }

            bool alive;
            lock (stream.TunnelLock)
            {
                alive = !stream.Closed && !entry.Closed;
                if (alive)
                {
                    stream.Socket = connected;
                    stream.SocketConnected = true;
                    Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
                }
            }
            if (!alive) { try { connected.Dispose(); } catch { } return; }
            ReleaseConnectSlot(entry, stream);

            // Write 4B success prologue [0x01, 0x00, 0x00, 0x00]
            if (!EnqueueControlAndDrain(entry, ModeStreamOpen, SessFlagResponse, stream.Id, new byte[0]))
            {
                SendReset(entry, stream.Id, ErrIoFailed, "failed to enqueue tunnel open ack");
                return;
            }
            // Start BOTH independent up/down loops
            KickTunnelDownlinkWrite(entry, stream);
            KickTunnelUplinkRead(entry, stream);
        }
        finally
        {
            ReleaseConnectSlot(entry, stream);
            lock (stream.TunnelLock) { stream.ConnectCts = null; }
            cts.Dispose();
        }
    }
#else
    private void ConnectTunnelLegacy(MuxSession entry, LogicalStream stream, string host, ushort port, byte family, int timeoutMs, TunnelPolicy policy)
    {
        try
        {
            long deadline = DateTime.UtcNow.Ticks + timeoutMs * TimeSpan.TicksPerMillisecond;
            IPAddress[] resolved;
            IPAddress literal;
            if (IPAddress.TryParse(host, out literal))
            {
                resolved = new IPAddress[] { literal };
            }
            else
            {
                try
                {
                    IAsyncResult ar = Dns.BeginGetHostAddresses(host, null, null);
                    int rem = (int)Math.Max(1, (deadline - DateTime.UtcNow.Ticks) / TimeSpan.TicksPerMillisecond);
                    if (!ar.AsyncWaitHandle.WaitOne(rem, false)) { SendReset(entry, stream.Id, ErrConnectTimeout, "dns lookup timeout"); return; }
                    resolved = Dns.EndGetHostAddresses(ar);
                }
                catch (Exception ex) { SendReset(entry, stream.Id, ErrDnsFailed, ex.Message); return; }
            }
            List<IPAddress> candidates = FilterAddresses(resolved, family);
            if (candidates.Count == 0) { SendReset(entry, stream.Id, ErrDnsFailed, "no matching address family"); return; }

            List<IPAddress> allowed = new List<IPAddress>();
            for (int i = 0; i < candidates.Count; i++)
                if (policy == null || policy.IsAllowed(host, candidates[i], port)) allowed.Add(candidates[i]);
            if (allowed.Count == 0) { SendReset(entry, stream.Id, ErrDenied, "target denied by tunnel policy"); return; }

            ushort lastErr = ErrConnectFailed;
            string lastMsg = "connect failed";
            Socket connected = null;
            for (int i = 0; i < allowed.Count; i++)
            {
                if (stream.Closed || entry.Closed) return;
                int rem = (int)((deadline - DateTime.UtcNow.Ticks) / TimeSpan.TicksPerMillisecond);
                if (rem <= 0) { SendReset(entry, stream.Id, ErrConnectTimeout, "connect timeout"); return; }
                Socket sock = new Socket(allowed[i].AddressFamily, SocketType.Stream, ProtocolType.Tcp);
                sock.NoDelay = true;
                try
                {
                    IAsyncResult ar = sock.BeginConnect(new IPEndPoint(allowed[i], port), null, null);
                    if (!ar.AsyncWaitHandle.WaitOne(rem, false))
                    {
                        try { sock.Close(); } catch { }
                        SendReset(entry, stream.Id, ErrConnectTimeout, "connect timeout");
                        return;
                    }
                    sock.EndConnect(ar);
                    connected = sock;
                    break;
                }
                catch (SocketException sex)
                {
                    lastErr = MapSocketError(sex.SocketErrorCode);
                    lastMsg = sex.Message;
                    try { sock.Close(); } catch { }
                }
                catch (Exception ex)
                {
                    lastErr = ErrConnectFailed;
                    lastMsg = ex.Message;
                    try { sock.Close(); } catch { }
                }
            }
            if (connected == null) { SendReset(entry, stream.Id, lastErr, lastMsg); return; }

            bool alive;
            lock (stream.TunnelLock)
            {
                alive = !stream.Closed && !entry.Closed;
                if (alive)
                {
                    stream.Socket = connected;
                    stream.SocketConnected = true;
                    Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
                }
            }
            if (!alive) { try { connected.Close(); } catch { } return; }
            ReleaseConnectSlot(entry, stream);

            if (!EnqueueControlAndDrain(entry, ModeStreamOpen, SessFlagResponse, stream.Id, new byte[0]))
            {
                SendReset(entry, stream.Id, ErrIoFailed, "failed to enqueue tunnel open ack");
                return;
            }
            KickTunnelDownlinkWrite(entry, stream);
            KickTunnelUplinkRead(entry, stream);
        }
        finally
        {
            ReleaseConnectSlot(entry, stream);
        }
    }
#endif

    private bool HandleTunnelData(MuxSession entry, LogicalStream stream, byte[] data, bool fin)
    {
        int len = data != null ? data.Length : 0;
        lock (entry.StateLock)
        {
            if (stream.Closed) return true;
            if (stream.ReceiveBytes + len > stream.ReceiveWindow)
                return SendReset(entry, stream.Id, ErrWindowViolation, "stream receive window exceeded");
            if (entry.SessionReceiveUsed + len > entry.SessionBufferBytes)
                return SendReset(entry, stream.Id, ErrBusy, "session receive buffer budget exceeded");
            stream.ReceiveBytes += len;
            if (stream.ReceiveBytes > stream.PeakQueued) stream.PeakQueued = stream.ReceiveBytes;
            entry.SessionReceiveUsed += len;
        }
        if (len > 0) Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
        bool connected;
        lock (stream.TunnelLock)
        {
            if (stream.Closed) return true;
            if (len > 0)
            {
                stream.DownlinkQueue.Enqueue(data);
                stream.DownlinkQueuedBytes += len;
            }
            if (fin) stream.RemoteClosed = true;
            connected = stream.SocketConnected;
        }
        if (connected) KickTunnelDownlinkWrite(entry, stream);
        return true;
    }

    // Decoupled Downlink Writer: driven SOLELY by non-empty DownlinkQueue + !DownlinkWriting.
    // Completely independent from uplink mux SendWindow!
    private void KickTunnelDownlinkWrite(MuxSession entry, LogicalStream stream)
    {
        Socket sock;
        byte[] next = null;
        bool doShutdown = false;
        bool removeNow = false;
        lock (stream.TunnelLock)
        {
            if (stream.Closed || !stream.SocketConnected || stream.DownlinkWriting) return;
            sock = stream.Socket;
            if (sock == null) return;
            if (stream.DownlinkQueue.Count > 0)
            {
                next = stream.DownlinkQueue.Dequeue();
                stream.DownlinkQueuedBytes -= next.Length;
                stream.DownlinkWriting = true;
            }
            else if (stream.RemoteClosed && !stream.DownlinkShutdownSent)
            {
                stream.DownlinkShutdownSent = true;
                doShutdown = true;
                removeNow = stream.LocalClosed;
            }
            else
            {
                return;
            }
        }
        if (doShutdown)
        {
            try { sock.Shutdown(SocketShutdown.Send); } catch { }
            if (removeNow) RemoveStream(entry, stream, false);
            return;
        }
#if NET8_MODERN
        _ = WriteTunnelSocketModernAsync(entry, stream, sock, next);
#else
        StartLegacySocketSend(entry, stream, sock, next);
#endif
    }

    private void OnDownlinkChunkSent(MuxSession entry, LogicalStream stream, int written)
    {
        Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
        uint creditToSend = 0;
        lock (entry.StateLock)
        {
            if (!stream.Closed)
            {
                stream.ReceiveBytes = Math.Max(0, stream.ReceiveBytes - written);
                entry.SessionReceiveUsed = Math.Max(0, entry.SessionReceiveUsed - written);
                stream.ConsumedUnacked += written;
                stream.ConsumedSinceExpand += written;

                long win = stream.ReceiveWindow;
                if (win < entry.MaxWindowBytes && stream.ReceiveBytes <= win / 2 && stream.ConsumedSinceExpand >= Math.Min(win / 2, 524288L))
                {
                    long nextWin = Math.Min(entry.MaxWindowBytes, win * 2);
                    long expand = nextWin - win;
                    if (entry.SessionReceiveUsed + expand <= entry.SessionBufferBytes)
                    {
                        stream.ReceiveWindow = nextWin;
                        stream.ConsumedSinceExpand = 0;
                        stream.PeakQueued = stream.ReceiveBytes;
                        creditToSend += (uint)expand;
                    }
                }
                long threshold = Math.Min(524288L, Math.Max(65536L, stream.ReceiveWindow / 8));
                if (stream.ConsumedUnacked >= threshold)
                {
                    creditToSend += (uint)stream.ConsumedUnacked;
                    stream.ConsumedUnacked = 0;
                }
            }
        }
        if (creditToSend > 0) SendWindow(entry, stream, creditToSend);
        lock (stream.TunnelLock) { stream.DownlinkWriting = false; }
        KickTunnelDownlinkWrite(entry, stream);
    }

#if NET8_MODERN
    private async Task WriteTunnelSocketModernAsync(MuxSession entry, LogicalStream stream, Socket sock, byte[] data)
    {
        try
        {
            int off = 0;
            while (off < data.Length)
            {
                int sent = await sock.SendAsync(data.AsMemory(off, data.Length - off), SocketFlags.None).ConfigureAwait(false);
                if (sent <= 0) throw new IOException("target socket send returned 0");
                off += sent;
            }
            OnDownlinkChunkSent(entry, stream, data.Length);
        }
        catch (SocketException sex)
        {
            SendReset(entry, stream.Id, sex.SocketErrorCode == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, sex.Message);
        }
        catch (Exception ex)
        {
            if (!stream.Closed) SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
    }
#else
    private void StartLegacySocketSend(MuxSession entry, LogicalStream stream, Socket sock, byte[] data)
    {
        try
        {
            SocketAsyncEventArgs saea = stream.SendArgs;
            if (saea == null)
            {
                saea = new SocketAsyncEventArgs();
                saea.Completed += delegate(object s, SocketAsyncEventArgs e) { OnLegacySendCompleted(entry, stream, e); };
                stream.SendArgs = saea;
            }
            saea.UserToken = data;
            saea.SetBuffer(data, 0, data.Length);
            if (!sock.SendAsync(saea)) OnLegacySendCompleted(entry, stream, saea);
        }
        catch (SocketException sex)
        {
            SendReset(entry, stream.Id, sex.SocketErrorCode == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, sex.Message);
        }
        catch (Exception ex)
        {
            if (!stream.Closed) SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
    }

    private void OnLegacySendCompleted(MuxSession entry, LogicalStream stream, SocketAsyncEventArgs e)
    {
        if (e.SocketError != SocketError.Success || e.BytesTransferred <= 0)
        {
            if (!stream.Closed)
                SendReset(entry, stream.Id, e.SocketError == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, e.SocketError.ToString());
            return;
        }
        byte[] data = (byte[])e.UserToken;
        int nextOff = e.Offset + e.BytesTransferred;
        if (nextOff < data.Length)
        {
            try
            {
                e.SetBuffer(data, nextOff, data.Length - nextOff);
                if (!stream.Socket.SendAsync(e)) OnLegacySendCompleted(entry, stream, e);
            }
            catch (Exception ex)
            {
                if (!stream.Closed) SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
            }
            return;
        }
        OnDownlinkChunkSent(entry, stream, data.Length);
    }
#endif

    // Decoupled Uplink Reader: gated ONLY by uplink mux SendWindow & 512KiB/256KiB hysteresis.
    private void KickTunnelUplinkRead(MuxSession entry, LogicalStream stream)
    {
        Socket sock;
        lock (entry.StateLock)
        {
            if (stream.Closed || !stream.SocketConnected || stream.UplinkReading || stream.UplinkEof || stream.LocalClosed) return;
            if (stream.SendWindow <= 0 || stream.PendingBytes >= UplinkHighWater)
            {
                stream.UplinkPaused = true;
                return;
            }
            stream.UplinkReading = true;
            stream.UplinkPaused = false;
            sock = stream.Socket;
        }
        if (sock == null) return;
#if NET8_MODERN
        _ = ReadTunnelSocketModernAsync(entry, stream, sock);
#else
        StartLegacySocketRecv(entry, stream, sock);
#endif
    }

#if NET8_MODERN
    private async Task ReadTunnelSocketModernAsync(MuxSession entry, LogicalStream stream, Socket sock)
    {
        int bufSize = Math.Min(65536, entry.MaxChunkBytes);
        byte[] rented = ArrayPool<byte>.Shared.Rent(bufSize);
        try
        {
            int n = await sock.ReceiveAsync(rented.AsMemory(0, bufSize), SocketFlags.None).ConfigureAwait(false);
            if (n == 0)
            {
                ArrayPool<byte>.Shared.Return(rented);
                rented = null;
                lock (entry.StateLock) { stream.UplinkReading = false; stream.UplinkEof = true; }
                CloseStream(entry, stream);
                return;
            }
            Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
            byte[] handed = rented;
            rented = null;
            lock (entry.StateLock)
            {
                stream.UplinkReading = false;
                if (stream.Closed || stream.LocalClosed || !entry.Streams.ContainsKey(stream.Id))
                {
                    ArrayPool<byte>.Shared.Return(handed);
                    return;
                }
                stream.PendingChunks.Enqueue(new PendingChunk { Data = handed, Offset = 0, Length = n, Pooled = true });
                stream.PendingBytes += n;
                if (!stream.InReadyQueue)
                {
                    stream.InReadyQueue = true;
                    entry.ReadyStreams.Enqueue(stream);
                }
            }
            DrainOutbound(entry);
            KickTunnelUplinkRead(entry, stream);
        }
        catch (SocketException sex)
        {
            if (rented != null) ArrayPool<byte>.Shared.Return(rented);
            lock (entry.StateLock) { stream.UplinkReading = false; }
            if (!stream.Closed)
                SendReset(entry, stream.Id, sex.SocketErrorCode == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, sex.Message);
        }
        catch (Exception ex)
        {
            if (rented != null) ArrayPool<byte>.Shared.Return(rented);
            lock (entry.StateLock) { stream.UplinkReading = false; }
            if (!stream.Closed) SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
    }
#else
    private byte[] RentLegacyBuf()
    {
        lock (_bufPoolLock) { if (_bufPool.Count > 0) return _bufPool.Pop(); }
        return new byte[65536];
    }

    private void ReturnLegacyBuf(byte[] buf)
    {
        if (buf == null || buf.Length != 65536) return;
        lock (_bufPoolLock) { if (_bufPool.Count < MaxPooledBuffers) _bufPool.Push(buf); }
    }

    private void StartLegacySocketRecv(MuxSession entry, LogicalStream stream, Socket sock)
    {
        try
        {
            SocketAsyncEventArgs saea = stream.RecvArgs;
            if (saea == null)
            {
                saea = new SocketAsyncEventArgs();
                stream.RecvBuf = RentLegacyBuf();
                saea.Completed += delegate(object s, SocketAsyncEventArgs e) { OnLegacyRecvCompleted(entry, stream, e); };
                stream.RecvArgs = saea;
            }
            int readLen = Math.Min(stream.RecvBuf.Length, entry.MaxChunkBytes);
            saea.SetBuffer(stream.RecvBuf, 0, readLen);
            if (!sock.ReceiveAsync(saea)) OnLegacyRecvCompleted(entry, stream, saea);
        }
        catch (SocketException sex)
        {
            lock (entry.StateLock) { stream.UplinkReading = false; }
            if (!stream.Closed) SendReset(entry, stream.Id, sex.SocketErrorCode == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, sex.Message);
        }
        catch (Exception ex)
        {
            lock (entry.StateLock) { stream.UplinkReading = false; }
            if (!stream.Closed) SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
    }

    private void OnLegacyRecvCompleted(MuxSession entry, LogicalStream stream, SocketAsyncEventArgs e)
    {
        if (e.SocketError != SocketError.Success)
        {
            lock (entry.StateLock) { stream.UplinkReading = false; }
            if (!stream.Closed) SendReset(entry, stream.Id, e.SocketError == SocketError.ConnectionReset ? ErrConnectionReset : ErrIoFailed, e.SocketError.ToString());
            return;
        }
        int n = e.BytesTransferred;
        if (n == 0)
        {
            lock (entry.StateLock) { stream.UplinkReading = false; stream.UplinkEof = true; }
            CloseStream(entry, stream);
            return;
        }
        Interlocked.Exchange(ref stream.LastActivityTicks, DateTime.UtcNow.Ticks);
        byte[] copy = new byte[n];
        Buffer.BlockCopy(e.Buffer, e.Offset, copy, 0, n);
        lock (entry.StateLock)
        {
            stream.UplinkReading = false;
            if (stream.Closed || stream.LocalClosed || !entry.Streams.ContainsKey(stream.Id)) return;
            stream.PendingChunks.Enqueue(new PendingChunk { Data = copy, Offset = 0, Length = n });
            stream.PendingBytes += n;
            if (!stream.InReadyQueue)
            {
                stream.InReadyQueue = true;
                entry.ReadyStreams.Enqueue(stream);
            }
        }
        DrainOutbound(entry);
        KickTunnelUplinkRead(entry, stream);
    }
#endif

    private bool HandleGenericStreamOpen(MuxSession entry, uint streamId, byte[] plain)
    {
        if (plain.Length < 2) return SendReset(entry, streamId, ErrProtocolError, "truncated generic open");
        int targetLen = plain[1];
        if (targetLen < 1 || plain.Length < 2 + targetLen) return SendReset(entry, streamId, ErrProtocolError, "invalid target length");
        string target = Encoding.UTF8.GetString(plain, 2, targetLen);
        Dictionary<string, object> args = plain.Length > 2 + targetLen
            ? DecodeMap(Slice(plain, 2 + targetLen, plain.Length - 2 - targetLen))
            : new Dictionary<string, object>();
        if (args == null) return SendReset(entry, streamId, ErrProtocolError, "invalid generic args NTLV");

        LogicalStream logical;
        lock (entry.StateLock)
        {
            if (entry.Closed) return false;
            if (entry.Streams.ContainsKey(streamId)) return SendReset(entry, streamId, ErrProtocolError, "duplicate stream id");
            if (entry.Streams.Count >= entry.MaxTotalStreams) return SendReset(entry, streamId, ErrStreamLimit, "max total streams exceeded");
            logical = new LogicalStream
            {
                Id = streamId,
                IsTunnel = false,
                Target = target,
                Args = args,
                SendWindow = entry.InitialWindowBytes,
                ReceiveWindow = entry.InitialWindowBytes
            };
            entry.Streams[streamId] = logical;
        }

        if (logical.Target == "fs.download" || logical.Target == "log.tail")
        {
            logical.Path = GetString(logical.Args, "path");
            logical.Offset = GetLong(logical.Args, "offset", 0);
            if (logical.Path.Length == 0 || logical.Offset < 0) return SendReset(entry, streamId, ErrInvalidArgument, "path and nonnegative offset are required");
            if (!WithinRoots(logical.Path, GetString(logical.Args, "allowed_roots"))) return SendReset(entry, streamId, ErrDenied, "path outside allowed_roots");
            return PumpDownload(entry, logical);
        }
        if (logical.Target == "fs.upload") return ReceiveUpload(entry, logical, null, false);
        if (logical.Target == "echo") return true;
        object plugin = FindStreamPlugin(logical.Target, logical.Args);
        if (plugin == null) return SendReset(entry, streamId, ErrUnsupported, "stream plugin not staged");
        StreamPluginSink sink = new StreamPluginSink(this, entry, logical);
        if (!plugin.Equals(new object[] { "stream", logical.Target, logical.Args, sink }))
            return SendReset(entry, streamId, ErrIoFailed, "plugin stream execution failed");
        return sink.Finish();
    }

    private void KickDownloadPumpAsync(MuxSession entry, LogicalStream stream)
    {
        lock (entry.StateLock)
        {
            if (entry.Closed || stream.LocalClosed || stream.RemoteClosed || stream.Closed || stream.ReadEnd || stream.CloseAfterPending || (stream.Target != "fs.download" && stream.Target != "log.tail")) return;
            stream.UplinkPaused = false;
            if (stream.Streaming)
            {
                stream.PumpRequested = true;
                return;
            }
            stream.Streaming = true;
            stream.PumpRequested = false;
        }
#if NET8_MODERN
        Task.Run(() =>
        {
            if (!RunDownloadPumpLoop(entry, stream)) CloseMux(entry.Id);
        });
#else
        ThreadPool.QueueUserWorkItem(delegate(object _)
        {
            if (!RunDownloadPumpLoop(entry, stream)) CloseMux(entry.Id);
        });
#endif
    }

    private bool PumpDownload(MuxSession entry, LogicalStream stream)
    {
        lock (entry.StateLock)
        {
            if (entry.Closed || stream.LocalClosed || stream.RemoteClosed || stream.Closed || stream.ReadEnd || stream.CloseAfterPending || (stream.Target != "fs.download" && stream.Target != "log.tail")) return true;
            if (stream.Streaming)
            {
                stream.PumpRequested = true;
                return true;
            }
            stream.Streaming = true;
            stream.PumpRequested = false;
        }
        return RunDownloadPumpLoop(entry, stream);
    }

    private bool RunDownloadPumpLoop(MuxSession entry, LogicalStream stream)
    {
        bool ownsStreaming = true;
        try
        {
            if (stream.DownloadFile == null)
            {
                string full = Path.GetFullPath(stream.Path);
                if (Directory.Exists(full)) return SendReset(entry, stream.Id, ErrInvalidArgument, "path is a directory");
                if (!File.Exists(full)) return SendReset(entry, stream.Id, ErrIoFailed, "path not found");
                FileStream fs = new FileStream(full, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
                if (stream.Offset > fs.Length) { fs.Dispose(); return SendReset(entry, stream.Id, ErrInvalidArgument, "offset out of range"); }
                fs.Seek(stream.Offset, SeekOrigin.Begin);
                stream.DownloadFile = fs;
            }
            while (true)
            {
                bool sinkWritable = IsSinkWritable(entry);
                int count;
                bool needRead = false;
                bool paused = false;
                lock (entry.StateLock)
                {
                    if (entry.Closed || stream.LocalClosed || stream.RemoteClosed || stream.Closed || !entry.Streams.ContainsKey(stream.Id))
                    {
                        stream.Streaming = false;
                        stream.PumpRequested = false;
                        ownsStreaming = false;
                        return true;
                    }
                    count = (int)Math.Min(entry.MaxChunkBytes, stream.SendWindow);
                    if (count <= 0)
                    {
                        if (stream.PumpRequested)
                        {
                            stream.PumpRequested = false;
                            continue;
                        }
                        stream.Streaming = false;
                        ownsStreaming = false;
                        return true;
                    }
                    if (!sinkWritable || stream.PendingBytes + entry.MaxChunkBytes > MaxBufferedNonTunnelBytes)
                    {
                        if (stream.PumpRequested)
                        {
                            stream.PumpRequested = false;
                            continue;
                        }
                        stream.UplinkPaused = true;
                        stream.Streaming = false;
                        ownsStreaming = false;
                        paused = true;
                    }
                    else
                    {
                        stream.UplinkPaused = false;
                        needRead = stream.PendingData == null;
                    }
                }
                if (paused)
                {
                    if (IsSinkWritable(entry)) DrainOutbound(entry);
                    return true;
                }
                if (needRead)
                {
                    byte[] buf = new byte[Math.Min(entry.MaxChunkBytes, 262144)];
                    int read = stream.DownloadFile.Read(buf, 0, buf.Length);
                    bool eof = read == 0 || stream.DownloadFile.Position >= stream.DownloadFile.Length;
                    if (read < buf.Length) Array.Resize(ref buf, read);
                    lock (entry.StateLock)
                    {
                        stream.PendingData = buf;
                        stream.PendingOffset = 0;
                        stream.PendingEnd = eof;
                    }
                }
                byte[] data;
                int off;
                bool close = false;
                bool retryPause = false;
                lock (entry.StateLock)
                {
                    if (entry.Closed || stream.LocalClosed || stream.RemoteClosed || stream.Closed || !entry.Streams.ContainsKey(stream.Id))
                    {
                        stream.Streaming = false;
                        stream.PumpRequested = false;
                        ownsStreaming = false;
                        return true;
                    }
                    data = stream.PendingData;
                    off = stream.PendingOffset;
                    if (data.Length == off)
                    {
                        stream.PendingData = null;
                        stream.PendingOffset = 0;
                        stream.ReadEnd = stream.PendingEnd;
                        if (!stream.ReadEnd) continue;
                        close = true;
                    }
                    else
                    {
                        count = Math.Min(count, Math.Min((int)Math.Min(entry.MaxChunkBytes, stream.SendWindow), data.Length - off));
                        if (count <= 0)
                        {
                            if (stream.PumpRequested)
                            {
                                stream.PumpRequested = false;
                                continue;
                            }
                            stream.Streaming = false;
                            ownsStreaming = false;
                            return true;
                        }
                        if (stream.PendingBytes + count > MaxBufferedNonTunnelBytes)
                        {
                            retryPause = true;
                        }
                        else
                        {
                            stream.PendingOffset += count;
                            if (stream.PendingOffset == data.Length)
                            {
                                stream.PendingData = null;
                                stream.PendingOffset = 0;
                                stream.ReadEnd = stream.PendingEnd;
                            }
                        }
                    }
                }
                if (retryPause) continue;
                if (close)
                {
                    if (stream.DownloadFile != null) { try { stream.DownloadFile.Dispose(); } catch { } stream.DownloadFile = null; }
                    return CloseStream(entry, stream);
                }
                if (!QueueUplinkData(entry, stream, data, off, count, false)) return false;
                if (stream.ReadEnd)
                {
                    if (stream.DownloadFile != null) { try { stream.DownloadFile.Dispose(); } catch { } stream.DownloadFile = null; }
                    return CloseStream(entry, stream);
                }
            }
        }
        catch (Exception ex)
        {
            return SendReset(entry, stream.Id, ErrIoFailed, ex.Message);
        }
        finally
        {
            if (ownsStreaming)
            {
                lock (entry.StateLock)
                {
                    stream.Streaming = false;
                    stream.PumpRequested = false;
                }
            }
        }
    }

    private bool ReceiveUpload(MuxSession entry, LogicalStream stream, byte[] data, bool final)
    {
        if (stream.RemoteClosed || stream.ReceiveBytes + (data == null ? 0 : data.Length) > stream.ReceiveWindow)
            return SendReset(entry, stream.Id, ErrWindowViolation, "stream receive window exceeded");
        stream.ReceiveBytes += data == null ? 0 : data.Length;
        try
        {
            long expandDelta = 0;
            if (stream.Upload == null)
            {
                string path = GetString(stream.Args, "path");
                if (path.Length == 0 || !WithinRoots(path, GetString(stream.Args, "allowed_roots")))
                    return SendReset(entry, stream.Id, ErrDenied, "path outside allowed_roots");
                path = Path.GetFullPath(path);
                if (!GetBool(stream.Args, "overwrite", false) && File.Exists(path))
                    return SendReset(entry, stream.Id, ErrInvalidArgument, "upload target already exists");
                if (Directory.Exists(path))
                    return SendReset(entry, stream.Id, ErrInvalidArgument, "upload target is a directory");
                string parent = Path.GetDirectoryName(path);
                if (string.IsNullOrEmpty(parent) || !Directory.Exists(parent))
                    return SendReset(entry, stream.Id, ErrIoFailed, "parent directory does not exist");
                stream.TemporaryPath = Path.Combine(parent, ".upl-" + Guid.NewGuid().ToString("N") + ".tmp");
                stream.Upload = new FileStream(stream.TemporaryPath, FileMode.CreateNew, FileAccess.Write, FileShare.None);
                stream.Path = path;
                if (!final && stream.ReceiveWindow < UploadReceiveWindow)
                {
                    expandDelta = UploadReceiveWindow - stream.ReceiveWindow;
                    stream.ReceiveWindow = UploadReceiveWindow;
                }
            }
            if (expandDelta > 0 && !SendWindow(entry, stream, (uint)expandDelta)) return false;
            if (data != null && data.Length > 0) stream.Upload.Write(data, 0, data.Length);
            if (final)
            {
                stream.Upload.Dispose();
                stream.Upload = null;
                stream.RemoteClosed = true;
                if (File.Exists(stream.Path)) File.Delete(stream.Path);
                File.Move(stream.TemporaryPath, stream.Path);
                stream.TemporaryPath = null;
                return CloseStream(entry, stream);
            }
            long consumed = data == null ? 0 : data.Length;
            if (consumed == 0) return true;
            stream.ConsumedUnacked += consumed;
            if (stream.ConsumedUnacked < UploadWindowThreshold) return true;
            uint credit = (uint)stream.ConsumedUnacked;
            bool sent = SendWindow(entry, stream, credit);
            if (sent)
            {
                stream.ReceiveBytes -= credit;
                stream.ConsumedUnacked = 0;
            }
            return sent;
        }
        catch (Exception ex)
        {
            return SendReset(entry, stream.Id, ErrIoFailed, ex.GetType().Name + ": " + ex.Message);
        }
    }

    private bool SendWindow(MuxSession entry, LogicalStream stream, uint credit)
    {
        if (credit == 0) return true;
        byte[] payload = new byte[4];
        WriteBE32(payload, 0, credit);
        return EnqueueControlAndDrain(entry, ModeStreamWindow, SessFlagResponse, stream.Id, payload);
    }

    private bool QueueUplinkData(MuxSession entry, LogicalStream stream, byte[] data, int offset, int length, bool creditOnSend)
    {
        if (data == null) return false;
        if (length == 0) return true;
        byte[] copy = new byte[length];
        Buffer.BlockCopy(data, offset, copy, 0, length);
        lock (entry.StateLock)
        {
            if (stream.LocalClosed || stream.Closed || !entry.Streams.ContainsKey(stream.Id)) return false;
            if (!stream.IsTunnel && stream.PendingBytes + length > MaxBufferedNonTunnelBytes) return false;
            stream.PendingChunks.Enqueue(new PendingChunk { Data = copy, Offset = 0, Length = length, ReceiveCredit = creditOnSend ? (uint)length : 0 });
            stream.PendingBytes += length;
            if (!stream.InReadyQueue)
            {
                stream.InReadyQueue = true;
                entry.ReadyStreams.Enqueue(stream);
            }
        }
        return DrainOutbound(entry);
    }

    private bool CloseStream(MuxSession entry, LogicalStream stream)
    {
        bool sendFinNow = false;
        bool removeNow = false;
        lock (entry.StateLock)
        {
            if (stream.LocalClosed || stream.Closed) return true;
            if (!stream.IsTunnel && !stream.IsPty && stream.RemoteClosed)
            {
                ClearPendingChunks(stream);
                stream.CloseAfterPending = false;
            }
            else if (stream.PendingBytes > 0)
            {
                stream.CloseAfterPending = true;
                if (!stream.InReadyQueue)
                {
                    stream.InReadyQueue = true;
                    entry.ReadyStreams.Enqueue(stream);
                }
            }
            if (!stream.CloseAfterPending)
            {
                stream.LocalClosed = true;
                sendFinNow = true;
                removeNow = (stream.RemoteClosed && (!stream.IsTunnel || stream.DownlinkShutdownSent)) || stream.Target == "fs.upload" || stream.IsPty;
            }
        }
        if (sendFinNow)
        {
            bool ok = EnqueueControlAndDrain(entry, ModeStreamClose, SessFlagResponse | SessFlagFIN, stream.Id, new byte[0]);
            if (removeNow) RemoveStream(entry, stream, false);
            return ok;
        }
        return DrainOutbound(entry);
    }

    private bool SendReset(MuxSession entry, uint streamId, ushort errorCode, string message)
    {
        LogicalStream current = null;
        lock (entry.StateLock)
        {
            if (entry.Streams.TryGetValue(streamId, out current))
            {
                current.LocalClosed = true;
                current.RemoteClosed = true;
            }
        }
        if (current != null) RemoveStream(entry, current, true);

        byte[] msgBytes = string.IsNullOrEmpty(message) ? new byte[0] : Encoding.UTF8.GetBytes(message);
        if (msgBytes.Length > MaxResetMsgBytes)
        {
            string suffix = "...(truncated " + msgBytes.Length + "B)";
            byte[] sufBytes = Encoding.UTF8.GetBytes(suffix);
            int keep = Math.Max(0, MaxResetMsgBytes - sufBytes.Length);
            byte[] trimmed = new byte[keep + sufBytes.Length];
            Buffer.BlockCopy(msgBytes, 0, trimmed, 0, keep);
            Buffer.BlockCopy(sufBytes, 0, trimmed, keep, sufBytes.Length);
            msgBytes = trimmed;
        }
        byte[] payload = new byte[2 + msgBytes.Length];
        WriteBE16(payload, 0, errorCode);
        if (msgBytes.Length > 0) Buffer.BlockCopy(msgBytes, 0, payload, 2, msgBytes.Length);
        return EnqueueControlAndDrain(entry, ModeStreamReset, SessFlagResponse | SessFlagError, streamId, payload);
    }

    private bool EnqueueControlAndDrain(MuxSession entry, int mode, int flags, uint streamId, byte[] payload)
    {
        lock (entry.StateLock)
        {
            if (entry.Closed) return false;
            entry.ControlQueue.Enqueue(new OutboundControl { Mode = mode, Flags = flags, StreamId = streamId, Payload = payload });
        }
        return DrainOutbound(entry);
    }

    private static bool HasSendableReadyStream(MuxSession entry)
    {
        if (entry.ReadyStreams.Count == 0) return false;
        foreach (LogicalStream cand in entry.ReadyStreams)
        {
            if (cand.Closed || !entry.Streams.ContainsKey(cand.Id)) continue;
            if (cand.PendingChunks.Count > 0)
            {
                if (cand.IsPty)
                {
                    if (cand.SendWindow >= cand.PendingChunks.Peek().Length) return true;
                }
                else if (cand.SendWindow > 0) return true;
            }
            else if (cand.CloseAfterPending && !cand.LocalClosed)
            {
                return true;
            }
        }
        return false;
    }

    // Two-level fair scheduler + single outbound pump:
    // Priority 1: Control frames (RESET, FIN, WINDOW, KEEPALIVE, MUX_HELLO, POLICY_SYNC, Stream0 RPC)
    // Priority 2: Round-robin active data streams bounded by 2ms / 512KiB slice
    private bool DrainOutbound(MuxSession entry)
    {
        lock (entry.StateLock)
        {
            if (entry.Closed) return true;
            if (entry.Pumping)
            {
                entry.PumpRequested = true;
                return true;
            }
            entry.Pumping = true;
            entry.PumpRequested = false;
        }
        bool ok = true;
        bool ownsPumping = true;
        List<LogicalStream> toResume = null;
        List<LogicalStream> toResumeDownload = null;
        MemoryStream coalesceBuf = null;
        try
        {
            while (true)
            {
                long sliceStart = DateTime.UtcNow.Ticks;
                int sliceBytes = 0;
                while (true)
                {
                    if (!IsSinkWritable(entry)) break;

                    OutboundControl ctrl = null;
                    LogicalStream dataStream = null;
                    byte[] chunkData = null;
                    int chunkOff = 0;
                    int chunkLen = 0;
                    uint creditToAck = 0;
                    bool emitFin = false;
                    bool removeAfterFin = false;
                    bool tryStreamGzip = false;
#if NET8_MODERN
                    byte[] returnPooled = null;
#endif

                    lock (entry.StateLock)
                    {
                        if (entry.Closed) { ok = false; break; }
                        if (entry.ControlQueue.Count > 0)
                        {
                            ctrl = entry.ControlQueue.Dequeue();
                        }
                        else if (entry.ReadyStreams.Count > 0)
                        {
                            int scanned = entry.ReadyStreams.Count;
                            for (int i = 0; i < scanned; i++)
                            {
                                LogicalStream cand = entry.ReadyStreams.Dequeue();
                                if (cand.Closed || !entry.Streams.ContainsKey(cand.Id)) { cand.InReadyQueue = false; continue; }
                                if (cand.PendingChunks.Count == 0)
                                {
                                    cand.InReadyQueue = false;
                                    if (cand.CloseAfterPending && !cand.LocalClosed)
                                    {
                                        cand.CloseAfterPending = false;
                                        cand.LocalClosed = true;
                                        dataStream = cand;
                                        emitFin = true;
                                        removeAfterFin = (cand.RemoteClosed && (!cand.IsTunnel || cand.DownlinkShutdownSent)) || cand.Target == "fs.upload" || cand.IsPty;
                                        break;
                                    }
                                    continue;
                                }
                                if (cand.SendWindow <= 0)
                                {
                                    cand.InReadyQueue = false;
                                    continue;
                                }
                                PendingChunk pc = cand.PendingChunks.Peek();
                                int avail = pc.Length - pc.Offset;
                                if (cand.IsPty && cand.SendWindow < avail)
                                {
                                    cand.InReadyQueue = false;
                                    continue;
                                }
                                int sendLen = cand.IsPty ? avail : (int)Math.Min(entry.MaxChunkBytes, Math.Min(cand.SendWindow, avail));
                                chunkData = pc.Data;
                                chunkOff = pc.Offset;
                                chunkLen = sendLen;
                                pc.Offset += sendLen;
                                cand.PendingBytes -= sendLen;
                                cand.SendWindow -= sendLen;
                                if (pc.Offset == pc.Length)
                                {
                                    cand.PendingChunks.Dequeue();
                                    creditToAck = pc.ReceiveCredit;
#if NET8_MODERN
                                    if (pc.Pooled) returnPooled = pc.Data;
#endif
                                }
                                if (cand.PendingChunks.Count > 0 || cand.CloseAfterPending)
                                {
                                    entry.ReadyStreams.Enqueue(cand);
                                }
                                else
                                {
                                    cand.InReadyQueue = false;
                                }
                                if (cand.IsTunnel && cand.UplinkPaused && cand.SendWindow > 0 && cand.PendingBytes <= UplinkLowWater)
                                {
                                    if (toResume == null) toResume = new List<LogicalStream>();
                                    if (!toResume.Contains(cand)) toResume.Add(cand);
                                }
                                else if (!cand.IsTunnel && cand.UplinkPaused && cand.SendWindow > 0 && cand.PendingBytes <= MaxBufferedNonTunnelBytes / 2 && (cand.Target == "fs.download" || cand.Target == "log.tail"))
                                {
                                    cand.UplinkPaused = false;
                                    if (toResumeDownload == null) toResumeDownload = new List<LogicalStream>();
                                    if (!toResumeDownload.Contains(cand)) toResumeDownload.Add(cand);
                                }
                                if (entry.PeerStreamGzip && sendLen >= 1024)
                                {
                                    if (cand.SkipGzipLeft > 0) cand.SkipGzipLeft--;
                                    else tryStreamGzip = true;
                                }
                                dataStream = cand;
                                break;
                            }
                            if (dataStream == null) break;
                        }
                        else
                        {
                            break;
                        }
                    }

                    if (ctrl != null)
                    {
                        if (!SendOrCoalesceSessionFrame(entry, ref coalesceBuf, ctrl.Mode, ctrl.Flags, ctrl.StreamId, ctrl.Payload, 0, ctrl.Payload.Length))
                        {
                            ok = false;
                            break;
                        }
                        continue;
                    }

                    if (emitFin)
                    {
                        if (!SendOrCoalesceSessionFrame(entry, ref coalesceBuf, ModeStreamClose, SessFlagResponse | SessFlagFIN, dataStream.Id, new byte[0], 0, 0))
                        {
                            ok = false;
                            break;
                        }
                        if (removeAfterFin) RemoveStream(entry, dataStream, false);
                        continue;
                    }

                    bool sentOk;
                    try
                    {
                        int dataFlags = SessFlagResponse;
                        byte[] sendBuf = chunkData;
                        int sendOff = chunkOff;
                        int sendLen = chunkLen;
                        if (tryStreamGzip)
                        {
                            byte[] gz = TryGzipSlice(chunkData, chunkOff, chunkLen);
                            if (gz != null)
                            {
                                sendBuf = gz;
                                sendOff = 0;
                                sendLen = gz.Length;
                                dataFlags |= SessFlagGzip;
                                lock (entry.StateLock) { dataStream.IncompStreak = 0; }
                            }
                            else
                            {
                                lock (entry.StateLock)
                                {
                                    dataStream.IncompStreak++;
                                    if (dataStream.IncompStreak >= 4)
                                    {
                                        dataStream.SkipGzipLeft = 16;
                                        dataStream.IncompStreak = 0;
                                    }
                                }
                            }
                        }
                        sentOk = SendOrCoalesceSessionFrame(entry, ref coalesceBuf, ModeStreamData, dataFlags, dataStream.Id, sendBuf, sendOff, sendLen);
                    }
                    finally
                    {
#if NET8_MODERN
                        if (returnPooled != null) ArrayPool<byte>.Shared.Return(returnPooled);
#endif
                    }
                    if (!sentOk) { ok = false; break; }

                    if (creditToAck > 0)
                    {
                        lock (entry.StateLock) { dataStream.ReceiveBytes = Math.Max(0, dataStream.ReceiveBytes - creditToAck); }
                        byte[] credBuf = new byte[4];
                        WriteBE32(credBuf, 0, creditToAck);
                        if (!SendOrCoalesceSessionFrame(entry, ref coalesceBuf, ModeStreamWindow, SessFlagResponse, dataStream.Id, credBuf, 0, 4))
                        {
                            ok = false;
                            break;
                        }
                    }

                    sliceBytes += chunkLen;
                    if (sliceBytes >= BatchMaxBytes || (DateTime.UtcNow.Ticks - sliceStart) >= BatchMaxTicks)
                    {
                        if (!FlushCoalescedBuffer(entry, ref coalesceBuf)) { ok = false; break; }
                        sliceStart = DateTime.UtcNow.Ticks;
                        sliceBytes = 0;
                    }
                }
                if (ok && !FlushCoalescedBuffer(entry, ref coalesceBuf)) ok = false;

                bool sinkWritable = ok && IsSinkWritable(entry);
                lock (entry.StateLock)
                {
                    if (ok && !entry.Closed)
                    {
                        if (entry.PumpRequested)
                        {
                            entry.PumpRequested = false;
                            continue;
                        }
                        if (sinkWritable && (entry.ControlQueue.Count > 0 || HasSendableReadyStream(entry)))
                        {
                            continue;
                        }
                        if (sinkWritable)
                        {
                            foreach (LogicalStream cand in entry.Streams.Values)
                            {
                                if (!cand.Closed && !cand.LocalClosed && !cand.RemoteClosed && !cand.IsTunnel && cand.UplinkPaused && cand.SendWindow > 0 && cand.PendingBytes <= MaxBufferedNonTunnelBytes / 2 && (cand.Target == "fs.download" || cand.Target == "log.tail"))
                                {
                                    cand.UplinkPaused = false;
                                    if (toResumeDownload == null) toResumeDownload = new List<LogicalStream>();
                                    if (!toResumeDownload.Contains(cand)) toResumeDownload.Add(cand);
                                }
                            }
                        }
                    }
                    entry.Pumping = false;
                    entry.PumpRequested = false;
                    ownsPumping = false;
                    break;
                }
            }
        }
        finally
        {
            if (coalesceBuf != null) coalesceBuf.Dispose();
            if (ownsPumping)
            {
                lock (entry.StateLock)
                {
                    entry.Pumping = false;
                    entry.PumpRequested = false;
                }
            }
        }
        if (toResume != null)
        {
            for (int i = 0; i < toResume.Count; i++) KickTunnelUplinkRead(entry, toResume[i]);
        }
        if (toResumeDownload != null)
        {
            for (int i = 0; i < toResumeDownload.Count; i++) KickDownloadPumpAsync(entry, toResumeDownload[i]);
        }
        return ok;
    }

    private bool SendOrCoalesceSessionFrame(MuxSession entry, ref MemoryStream coalesceBuf, int mode, int flags, uint streamId, byte[] plain, int offset, int length)
    {
        if (!entry.PeerCoalesce) return SendSessionFrame(entry, mode, flags, streamId, plain, offset, length);
        lock (entry.SendLock)
        {
            byte[] wire = PackSessionFrameLocked(entry, mode, flags, streamId, plain, offset, length);
            if (wire == null) return false;
            if (coalesceBuf != null && coalesceBuf.Length > 0 && coalesceBuf.Length + wire.Length > MaxCoalesceBytes)
            {
                byte[] batch = coalesceBuf.ToArray();
                coalesceBuf.SetLength(0);
                if (!WriteRawToSinkLocked(entry, batch)) return false;
            }
            if (wire.Length >= MaxCoalesceBytes)
            {
                return WriteRawToSinkLocked(entry, wire);
            }
            if (coalesceBuf == null) coalesceBuf = new MemoryStream(Math.Max(wire.Length, 4096));
            coalesceBuf.Write(wire, 0, wire.Length);
            return true;
        }
    }

    private static bool FlushCoalescedBuffer(MuxSession entry, ref MemoryStream coalesceBuf)
    {
        if (coalesceBuf == null || coalesceBuf.Length == 0) return true;
        byte[] batch = coalesceBuf.ToArray();
        coalesceBuf.SetLength(0);
        return WriteRawToSink(entry, batch);
    }

    private bool SendSessionFrame(MuxSession entry, int mode, int flags, uint streamId, byte[] plain, int offset, int length)
    {
        lock (entry.SendLock)
        {
            byte[] wire = PackSessionFrameLocked(entry, mode, flags, streamId, plain, offset, length);
            if (wire == null) return false;
            return WriteRawToSinkLocked(entry, wire);
        }
    }

    private static bool WriteRawToSink(MuxSession entry, byte[] wire)
    {
        lock (entry.SendLock) return WriteRawToSinkLocked(entry, wire);
    }

    private static bool WriteRawToSinkLocked(MuxSession entry, byte[] wire)
    {
        try { return entry.Sink.Equals(new object[] { "mux_write", wire }); }
        catch { return false; }
    }

    private static void ClearPendingChunks(LogicalStream stream)
    {
#if NET8_MODERN
        while (stream.PendingChunks.Count > 0)
        {
            PendingChunk pc = stream.PendingChunks.Dequeue();
            if (pc.Pooled && pc.Data != null) ArrayPool<byte>.Shared.Return(pc.Data);
        }
#else
        stream.PendingChunks.Clear();
#endif
        stream.PendingBytes = 0;
    }

    private void RemoveStream(MuxSession entry, LogicalStream stream, bool deleteUpload)
    {
        Socket sockToClose = null;
#if NET8_MODERN
        CancellationTokenSource ctsToCancel = null;
#else
        SocketAsyncEventArgs recvArgs = null;
        SocketAsyncEventArgs sendArgs = null;
        byte[] recvBuf = null;
#endif
        lock (entry.StateLock)
        {
            if (stream.Closed) return;
            stream.Closed = true;
            if (entry.Streams.Remove(stream.Id) && stream.IsTunnel && entry.TunnelStreamCount > 0)
                entry.TunnelStreamCount--;
            if (stream.ConnectSlotHeld)
            {
                stream.ConnectSlotHeld = false;
                if (entry.ActiveConnects > 0) entry.ActiveConnects--;
            }
            if (stream.IsTunnel && stream.ReceiveBytes > 0)
            {
                entry.SessionReceiveUsed = Math.Max(0, entry.SessionReceiveUsed - stream.ReceiveBytes);
                stream.ReceiveBytes = 0;
            }
            ClearPendingChunks(stream);
        }
        lock (stream.TunnelLock)
        {
            stream.DownlinkQueue.Clear();
            stream.DownlinkQueuedBytes = 0;
            sockToClose = stream.Socket;
            stream.Socket = null;
            stream.SocketConnected = false;
#if NET8_MODERN
            ctsToCancel = stream.ConnectCts;
            stream.ConnectCts = null;
#else
            recvArgs = stream.RecvArgs; stream.RecvArgs = null;
            sendArgs = stream.SendArgs; stream.SendArgs = null;
            recvBuf = stream.RecvBuf; stream.RecvBuf = null;
#endif
        }
#if NET8_MODERN
        if (ctsToCancel != null) { try { ctsToCancel.Cancel(); } catch { } }
#endif
        if (sockToClose != null)
        {
            try { sockToClose.Close(); } catch { }
        }
#if !NET8_MODERN
        if (recvArgs != null) { try { recvArgs.Dispose(); } catch { } }
        if (sendArgs != null) { try { sendArgs.Dispose(); } catch { } }
        if (recvBuf != null) ReturnLegacyBuf(recvBuf);
#endif
        if (stream.IsPty) ClosePtyProcess(stream);
        if (stream.DownloadFile != null) { try { stream.DownloadFile.Dispose(); } catch { } stream.DownloadFile = null; }
        if (stream.Upload != null) { try { stream.Upload.Dispose(); } catch { } stream.Upload = null; }
        if (deleteUpload && stream.TemporaryPath != null && File.Exists(stream.TemporaryPath))
        {
            try { File.Delete(stream.TemporaryPath); } catch { }
        }
        stream.TemporaryPath = null;
    }

    private bool CloseMux(string id)
    {
        MuxSession entry;
        lock (_sync)
        {
            if (!_sessions.TryGetValue(id, out entry)) return false;
            _sessions.Remove(id);
        }
        LogicalStream[] streams;
        Timer timer;
        lock (entry.StateLock)
        {
            entry.Closed = true;
            streams = new List<LogicalStream>(entry.Streams.Values).ToArray();
            entry.ControlQueue.Clear();
            entry.ReadyStreams.Clear();
            timer = entry.IdleTimer;
            entry.IdleTimer = null;
        }
        if (timer != null) { try { timer.Dispose(); } catch { } }
        for (int i = 0; i < streams.Length; i++) RemoveStream(entry, streams[i], true);
        lock (entry.SendLock)
        {
            try { entry.Sink.Equals(new object[] { "mux_eof" }); } catch { }
            DisposeSessionCrypto(entry);
        }
        return true;
    }

    private static void DisposeSessionCrypto(MuxSession entry)
    {
        try { if (entry.C2eCtr != null) entry.C2eCtr.Dispose(); } catch { }
        try { if (entry.E2cCtr != null) entry.E2cCtr.Dispose(); } catch { }
        try { if (entry.C2eAes != null) ((IDisposable)entry.C2eAes).Dispose(); } catch { }
        try { if (entry.E2cAes != null) ((IDisposable)entry.E2cAes).Dispose(); } catch { }
        try { if (entry.C2eHdrEcb != null) entry.C2eHdrEcb.Dispose(); } catch { }
        try { if (entry.E2cHdrEcb != null) entry.E2cHdrEcb.Dispose(); } catch { }
        try { if (entry.C2eHdrAes != null) ((IDisposable)entry.C2eHdrAes).Dispose(); } catch { }
        try { if (entry.E2cHdrAes != null) ((IDisposable)entry.E2cHdrAes).Dispose(); } catch { }
        try { if (entry.C2eHmac != null) ((IDisposable)entry.C2eHmac).Dispose(); } catch { }
        try { if (entry.E2cHmac != null) ((IDisposable)entry.E2cHmac).Dispose(); } catch { }
#if NET8_MODERN
        try { if (entry.C2eGcm != null) entry.C2eGcm.Dispose(); } catch { }
        try { if (entry.E2cGcm != null) entry.E2cGcm.Dispose(); } catch { }
#endif
    }

    private sealed class StreamPluginSink
    {
        private readonly NoOneMuxEngine owner;
        private readonly MuxSession entry;
        private readonly LogicalStream stream;
        private bool finished;
        public StreamPluginSink(NoOneMuxEngine owner, MuxSession session, LogicalStream logical) { this.owner = owner; entry = session; stream = logical; }
        public bool Finish()
        {
            if (finished) return true;
            finished = true;
            return owner.CloseStream(entry, stream);
        }
        public override bool Equals(object value)
        {
            object[] args = value as object[];
            if (args == null || args.Length < 2) return false;
            string action = args[0] as string;
            if (action == "fin")
            {
                long exitCode = 0;
                if (args.Length > 1 && args[1] != null)
                {
                    object exitValue = args[1];
                    if (exitValue is byte[]) exitValue = Encoding.UTF8.GetString((byte[])exitValue);
                    try { exitCode = Convert.ToInt64(exitValue, CultureInfo.InvariantCulture); }
                    catch { exitCode = -1; }
                }
                if (exitCode == 0) return Finish();
                if (finished) return true;
                finished = true;
                return owner.SendReset(entry, stream.Id, ErrIoFailed, "plugin exited with code " + exitCode.ToString(CultureInfo.InvariantCulture));
            }
            if (action != "data" && action != "stdout" && action != "stderr") return false;
            byte[] data = args[1] as byte[];
            if (data == null && args[1] is Dictionary<string, object>)
            {
                Dictionary<string, object> output = (Dictionary<string, object>)args[1];
                data = GetBytes(output, "chunk") ?? GetBytes(output, "content");
                if (data == null && output.ContainsKey("stdout")) data = Encoding.UTF8.GetBytes(GetString(output, "stdout"));
                if (data == null) return false;
            }
            if (data == null && args[1] is string) data = Encoding.UTF8.GetBytes((string)args[1]);
            return data != null && owner.QueueUplinkData(entry, stream, data, 0, data.Length, false);
        }
        public override int GetHashCode() { return (int)stream.Id; }
    }

    private static byte[] Slice(byte[] src, int off, int len)
    {
        byte[] dst = new byte[len];
        if (len > 0) Buffer.BlockCopy(src, off, dst, 0, len);
        return dst;
    }
    private static string GetString(Dictionary<string, object> map, string key)
    {
        if (map == null) return "";
        object value; if (!map.TryGetValue(key, out value) || value == null) return "";
        if (value is byte[]) return Encoding.UTF8.GetString((byte[])value);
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
    private static long GetLong(Dictionary<string, object> map, string key, long fallback)
    { object v; if (map != null && map.TryGetValue(key, out v) && v != null) try { return Convert.ToInt64(v, CultureInfo.InvariantCulture); } catch { } return fallback; }
    private static bool GetBool(Dictionary<string, object> map, string key, bool fallback)
    { object v; if (map == null || !map.TryGetValue(key, out v) || v == null) return fallback; if (v is bool) return (bool)v; return GetString(map, key) == "1" || GetString(map, key) == "true"; }
    private static ushort ReadBE16(byte[] b, int o) { return (ushort)((b[o] << 8) | b[o + 1]); }
    private static void WriteBE16(byte[] b, int o, ushort v) { b[o] = (byte)(v >> 8); b[o + 1] = (byte)v; }
    private static uint ReadBE32(byte[] b, int o) { return ((uint)b[o] << 24) | ((uint)b[o + 1] << 16) | ((uint)b[o + 2] << 8) | b[o + 3]; }
    private static void WriteBE32(byte[] b, int o, uint v) { b[o] = (byte)(v >> 24); b[o + 1] = (byte)(v >> 16); b[o + 2] = (byte)(v >> 8); b[o + 3] = (byte)v; }
}
