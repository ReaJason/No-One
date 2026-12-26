import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.RandomAccessFile;
import java.net.Inet4Address;
import java.net.Inet6Address;
import java.net.InetAddress;
import java.net.InetSocketAddress;
import java.nio.ByteBuffer;
import java.nio.channels.SelectionKey;
import java.nio.channels.Selector;
import java.nio.channels.SocketChannel;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.ConcurrentLinkedQueue;
import java.util.zip.CRC32;
import java.util.zip.Deflater;
import java.util.zip.GZIPInputStream;
import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/** NNEP/4.0 JDK 8+ single-class NIO Selector multiplexed stream & tunnel engine (suite 0x01 AES-128-GCM in-place + 0x02 fallback). */
@SuppressWarnings({"unchecked", "rawtypes"})
public final class NoOneMuxEngine_j8 implements Runnable {
    private static final int MUX_VERSION = 4;
    private static final int MUX_LOCAL_FLAGS = 0x001F;
    private static final int COALESCE_MAX_BYTES = 262144;
    private static final int ROLE_ENGINE = 0;
    private static final int ROLE_SESSION = 1;
    private static final int ROLE_STREAM = 2;
    private static final int ROLE_SENDER = 3;
    private static final int ROLE_SELECTOR = 4;
    private static final int ROLE_DNS = 5;
    private static final int ROLE_PLUGIN = 6;

    private static final int SUITE_AES_128_GCM = 0x01;
    private static final int SUITE_AES_128_CTR_HMAC = 0x02;
    private static final int STATELESS_FLAG_RESPONSE = 0x01;
    private static final int STATELESS_FLAG_DUPLEX = 0x40;

    private static final int SESS_FLAG_RESPONSE = 0x01;
    private static final int SESS_FLAG_FIN = 0x02;
    private static final int SESS_FLAG_ERROR = 0x04;
    private static final int SESS_FLAG_GZIP = 0x08;

    private static final int MODE_UNARY = 0;
    private static final int MODE_HANDSHAKE = 1;
    private static final int MODE_OPEN = 2;
    private static final int MODE_DATA = 3;
    private static final int MODE_WINDOW = 4;
    private static final int MODE_CLOSE = 5;
    private static final int MODE_RESET = 6;
    private static final int MODE_KEEPALIVE = 7;
    private static final int MODE_POLICY_SYNC = 8;

    private static final int ERR_PROTOCOL = 0x0001;
    private static final int ERR_INVALID_ARG = 0x0002;
    private static final int ERR_UNSUPPORTED = 0x0003;
    private static final int ERR_DENIED = 0x0004;
    private static final int ERR_DNS_FAILED = 0x0005;
    private static final int ERR_CONNECT_TIMEOUT = 0x0006;
    private static final int ERR_CONNECT_REFUSED = 0x0007;
    private static final int ERR_NET_UNREACH = 0x0008;
    private static final int ERR_HOST_UNREACH = 0x0009;
    private static final int ERR_CONNECT_FAILED = 0x000A;
    private static final int ERR_CONN_RESET = 0x000B;
    private static final int ERR_IO_FAILED = 0x000C;
    private static final int ERR_IDLE_TIMEOUT = 0x000D;
    private static final int ERR_STREAM_LIMIT = 0x000E;
    private static final int ERR_BUSY = 0x000F;
    private static final int ERR_RESOURCE_EXHAUSTED = 0x0010;
    private static final int ERR_POLICY_EPOCH = 0x0016;
    private static final int ERR_WINDOW_VIOLATION = 0x0017;

    private static final int DEFAULT_MAX_TOTAL_STREAMS = 128;
    private static final int DEFAULT_RESERVED_ADMIN = 8;
    private static final int DEFAULT_MAX_TUNNEL_STREAMS = 64;
    private static final int DEFAULT_INITIAL_WINDOW = 16777216;
    private static final int DEFAULT_MAX_WINDOW = 33554432;
    private static final int MAX_ALLOWED_WINDOW = 33554432;
    private static final int DEFAULT_SESSION_BUFFER = 1073741824;
    private static final int DEFAULT_MAX_CONNECT_CONC = 16;
    private static final int DEFAULT_MAX_CHUNK = 65536;
    private static final long MAX_SEND_WINDOW = 134217728L;
    private static final int STREAM_UP_HIGH = 8388608;
    private static final int STREAM_UP_LOW = 4194304;
    private static final int SESSION_UP_HIGH = 67108864;
    private static final int SESSION_UP_LOW = 33554432;
    private static final int MAX_DNS_THREADS = 8;
    private static final long DNS_IDLE_MS = 30000L;
    private static final long BATCH_SLICE_NS = 2000000L;
    private static final int BATCH_BYTE_CAP = 1048576;
    private static final int MAX_RESET_MSG = 8192;
    private static final int UPLOAD_RECEIVE_WINDOW = 33554432;
    private static final int UPLOAD_WINDOW_THRESHOLD = 1048576;

    private static final int POOL_BUF_CAP = 65536 + 33;
    private static final int POOL_MAX = 256;

    private static final int CMD_CONNECT = 1;
    private static final int CMD_WRITE = 2;
    private static final int CMD_SHUTDOWN_OUT = 3;
    private static final int CMD_RESUME_READ = 4;
    private static final int CMD_CLOSE = 5;

    private static final Object FIN_MARKER = new Object();

    // Role & hierarchy
    private final int role;
    private NoOneMuxEngine_j8 engine;
    private NoOneMuxEngine_j8 session;

    // Engine fields (ROLE_ENGINE)
    private Object core;
    private byte[] magic;
    private int runtimeFlags;
    private LinkedHashMap sessions;
    private LinkedHashMap duplexChannels;
    private Object engineLock;
    private ArrayDeque bufPool;

    // Session fields (ROLE_SESSION)
    private String sessionId;
    private String duplexChannelHex;
    private Object writer;
    private volatile boolean sessionClosed;
    private volatile boolean handshakeDone;
    private volatile boolean bridgeWritable;
    private boolean isWebSocket;
    private volatile boolean peerCoalesce;
    private volatile boolean peerStreamGzip;
    private int negotiatedSuite;
    private SecretKeySpec c2eEncSpec;
    private SecretKeySpec e2cEncSpec;
    private Mac c2eMac;
    private Mac e2cMac;
    private Cipher c2eCipher;
    private Cipher e2cCipher;
    private byte[] c2eIv;
    private byte[] e2cIv;
    private long c2eSeq;
    private long e2cSeq;
    private Object c2eLock;
    private Object duplexLock;
    private long duplexNextBatchSeq;
    private LinkedHashMap duplexReorder;
    private LinkedHashMap streams;
    private int tunnelStreamCount;
    private int activeConnectCount;
    private long sessionAllocatedRecvBuf;
    private int maxTotalStreams;
    private int reservedAdminStreams;
    private int maxTunnelStreams;
    private int initialWindowBytes;
    private int maxWindowBytes;
    private long sessionBufferBytes;
    private int maxConnectConcurrency;
    private int maxChunkBytes;
    private volatile Object[] policySnapshot;
    private volatile int policyEpoch;
    private Object senderLock;
    private ArrayDeque controlQueue;
    private ArrayDeque activeUpStreams;
    private long totalUpQueuedBytes;
    private volatile Selector selector;
    private ConcurrentLinkedQueue selectorCmds;
    private Object dnsLock;
    private ArrayDeque dnsQueue;
    private int dnsWorkers;
    private int dnsIdleWorkers;

    // Stream fields (ROLE_STREAM / ROLE_PLUGIN)
    private long streamId;
    private boolean isTunnel;
    private volatile boolean streamClosed;
    private boolean remoteFin;
    private boolean localFinQueued;
    private boolean targetOutShutdown;
    private boolean connected;
    private boolean countConnectSlot;
    private boolean inActiveUp;
    private long sendWindow;
    private long recvWindow;
    private long recvInFlight;
    private long peakDownQueued;
    private long consumedSinceExpand;
    private int unackedRecvBytes;
    private long upQueuedBytes;
    private ArrayDeque upQueue;
    private ArrayDeque downQueue;
    private int downOffset;
    private long lastActivityMs;
    private long connectDeadlineMs;
    private long idleTimeoutMs;
    private int targetPort;
    private int targetFamily;
    private String targetHost;
    private InetAddress[] candidateAddrs;
    private int candidateIdx;
    private SocketChannel socketChannel;
    private SelectionKey selectionKey;
    private boolean readPaused;
    private int incompStreak;
    private int skipCompressLeft;

    // Generic/plugin stream fields
    private String genericTarget;
    private Map genericArgs;
    private Object pluginInstance;
    private boolean isPluginStream;
    private long fileOffset;
    private byte[] pendingFileChunk;
    private int pendingFileAt;
    private boolean fileEof;
    private Object fileHandle;
    private File uploadTempFile;
    private boolean uploadOverwrite;
    private MessageDigest uploadDigest;
    private long uploadTotalBytes;
    private Thread downloadActiveThread;

    public NoOneMuxEngine_j8() {
        role = ROLE_ENGINE;
        sessions = new LinkedHashMap();
        duplexChannels = new LinkedHashMap();
        engineLock = new Object();
        bufPool = new ArrayDeque(POOL_MAX);
    }

    private NoOneMuxEngine_j8(NoOneMuxEngine_j8 eng, NoOneMuxEngine_j8 sess, int r) {
        role = r;
        engine = eng;
        session = sess;
    }

    private ByteBuffer rentBuf(int needed) {
        if (needed <= POOL_BUF_CAP) {
            synchronized (bufPool) {
                ByteBuffer b = (ByteBuffer) bufPool.pollFirst();
                if (b != null) { b.clear(); return b; }
            }
            return ByteBuffer.allocate(POOL_BUF_CAP);
        }
        return ByteBuffer.allocate(needed);
    }

    private void releaseBuf(ByteBuffer b) {
        if (b == null || b.capacity() != POOL_BUF_CAP) return;
        b.clear();
        synchronized (bufPool) {
            if (bufPool.size() < POOL_MAX) bufPool.addFirst(b);
        }
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length == 0) return false;
        if (role == ROLE_STREAM) return streamSinkCall(ctx);
        if (role != ROLE_ENGINE || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if (("mux_init".equals(action) || "bind".equals(action)) && ctx.length >= 2 && ctx[1] != null) {
            core = ctx[1];
            Object[] mOut = new Object[1];
            if (core.equals(new Object[]{"_magic", mOut}) && mOut[0] instanceof byte[]) magic = (byte[]) mOut[0];
            Object[] fOut = new Object[1];
            if (core.equals(new Object[]{"_runtime_flags", fOut}) && fOut[0] instanceof Number) {
                runtimeFlags = ((Number) fOut[0]).intValue();
            }
            return true;
        }
        if ("mux_open".equals(action)) return muxOpen(ctx);
        if ("mux_open_duplex".equals(action)) return muxOpenDuplex(ctx);
        if ("mux_feed".equals(action)) return muxFeed(ctx);
        if ("mux_duplex_up".equals(action)) return muxDuplexUp(ctx);
        if ("mux_writable".equals(action)) return muxWritable(ctx);
        if ("mux_close".equals(action)) return muxClose(ctx);
        if ("mux_shutdown".equals(action) || "close_all".equals(action)) {
            closeAllSessions();
            return true;
        }
        return false;
    }

    public void run() {
        if (role == ROLE_SENDER) engine.runSenderLoop(session);
        else if (role == ROLE_SELECTOR) engine.runSelectorLoop(session);
        else if (role == ROLE_DNS) engine.runDnsWorkerLoop(session);
        else if (role == ROLE_PLUGIN) runPluginStream();
    }

    private NoOneMuxEngine_j8 createSession(Object writerObj, String channelHex) {
        Object[] randOut = new Object[1];
        if (core == null || !core.equals(new Object[]{"_random", Integer.valueOf(16), randOut}) || !(randOut[0] instanceof byte[])) {
            return null;
        }
        String sid = hexEncode((byte[]) randOut[0], 0, 16);
        NoOneMuxEngine_j8 s = new NoOneMuxEngine_j8(this, null, ROLE_SESSION);
        s.sessionId = sid;
        s.writer = writerObj;
        s.bridgeWritable = true;
        s.c2eLock = new Object();
        s.duplexLock = new Object();
        s.duplexReorder = new LinkedHashMap();
        s.streams = new LinkedHashMap();
        s.senderLock = new Object();
        s.controlQueue = new ArrayDeque();
        s.activeUpStreams = new ArrayDeque();
        s.selectorCmds = new ConcurrentLinkedQueue();
        s.dnsLock = new Object();
        s.dnsQueue = new ArrayDeque();
        s.maxTotalStreams = DEFAULT_MAX_TOTAL_STREAMS;
        s.reservedAdminStreams = DEFAULT_RESERVED_ADMIN;
        s.maxTunnelStreams = DEFAULT_MAX_TUNNEL_STREAMS;
        s.initialWindowBytes = DEFAULT_INITIAL_WINDOW;
        s.maxWindowBytes = DEFAULT_MAX_WINDOW;
        s.sessionBufferBytes = DEFAULT_SESSION_BUFFER;
        s.maxConnectConcurrency = DEFAULT_MAX_CONNECT_CONC;
        s.maxChunkBytes = DEFAULT_MAX_CHUNK;
        synchronized (engineLock) {
            if (channelHex != null) {
                if (duplexChannels.containsKey(channelHex)) return null;
                s.duplexChannelHex = channelHex;
                duplexChannels.put(channelHex, s);
            }
            sessions.put(sid, s);
        }
        return s;
    }

    private boolean muxOpen(Object[] ctx) {
        if (core == null || ctx.length < 4 || !(ctx[2] instanceof Object[]) || ctx[3] == null) return false;
        String channelHex = null;
        if (ctx.length >= 5 && ctx[4] != null) {
            if (ctx[4] instanceof String && ((String) ctx[4]).length() == 32) {
                channelHex = ((String) ctx[4]).toLowerCase(Locale.ENGLISH);
            } else if (ctx[4] instanceof byte[] && ((byte[]) ctx[4]).length == 16) {
                channelHex = hexEncode((byte[]) ctx[4], 0, 16);
            }
        }
        NoOneMuxEngine_j8 s = createSession(ctx[3], channelHex);
        if (s == null) return false;
        s.isWebSocket = "websocket".equals(ctx[1]);
        ((Object[]) ctx[2])[0] = s.sessionId;
        return true;
    }

    private boolean muxOpenDuplex(Object[] ctx) {
        if (core == null || ctx.length < 6 || !(ctx[1] instanceof byte[]) || !(ctx[3] instanceof Object[])
                || ctx[4] == null || !(ctx[5] instanceof Object[])) return false;
        int now = ctx[2] instanceof Number ? ((Number) ctx[2]).intValue() : 0;
        Object[] unpackOut = new Object[1];
        if (!core.equals(new Object[]{"_unpack", ctx[1], Boolean.FALSE, Integer.valueOf(now), null, unpackOut})
                || !(unpackOut[0] instanceof Object[])) return false;
        Object[] frame = (Object[]) unpackOut[0];
        int mode = ((Integer) frame[0]).intValue();
        int flags = ((Integer) frame[1]).intValue();
        if (mode != MODE_UNARY || (flags & STATELESS_FLAG_DUPLEX) == 0) return false;
        Map req = coreDecodeMap((byte[]) frame[2]);
        if (req == null || !"duplex_open".equals(stringValue(req.get("op")))) return false;
        String channel = stringValue(req.get("channel")).toLowerCase(Locale.ENGLISH);
        if (!isValidHex32(channel)) return false;
        NoOneMuxEngine_j8 s = createSession(ctx[4], channel);
        if (s == null) return false;
        if (!completeSessionHandshake(s, frame, req, now)) {
            closeSession(s);
            return false;
        }
        ((Object[]) ctx[3])[0] = s.sessionId;
        Object[] rawOut = (Object[]) ctx[5];
        rawOut[0] = Boolean.valueOf(boolValue(req.get("raw_binary"), false));
        if (rawOut.length >= 2) rawOut[1] = channel;
        return true;
    }

    private boolean muxWritable(Object[] ctx) {
        if (ctx.length < 2 || !(ctx[1] instanceof String)) return false;
        NoOneMuxEngine_j8 s;
        synchronized (engineLock) { s = (NoOneMuxEngine_j8) sessions.get(ctx[1]); }
        if (s == null || s.sessionClosed) return false;
        boolean writable = ctx.length < 3 || !(ctx[2] instanceof Boolean) || ((Boolean) ctx[2]).booleanValue();
        synchronized (s.senderLock) {
            s.bridgeWritable = writable;
            if (writable) s.senderLock.notifyAll();
        }
        return true;
    }

    private boolean muxFeed(Object[] ctx) {
        if (core == null || ctx.length < 3 || !(ctx[1] instanceof String) || ctx[2] == null) return false;
        NoOneMuxEngine_j8 s;
        synchronized (engineLock) { s = (NoOneMuxEngine_j8) sessions.get(ctx[1]); }
        if (s == null || s.sessionClosed) return false;
        int now = ctx.length >= 4 && ctx[3] instanceof Number ? ((Number) ctx[3]).intValue() : 0;
        if (!s.handshakeDone) {
            Object[] frame;
            if (ctx[2] instanceof byte[]) {
                Object[] unpackOut = new Object[1];
                if (!core.equals(new Object[]{"_unpack", ctx[2], Boolean.FALSE, Integer.valueOf(now), "peek", unpackOut})
                        || !(unpackOut[0] instanceof Object[])) {
                    closeSession(s);
                    return false;
                }
                frame = (Object[]) unpackOut[0];
            } else if (ctx[2] instanceof Object[]) {
                frame = (Object[]) ctx[2];
            } else {
                closeSession(s);
                return false;
            }
            int mode = ((Integer) frame[0]).intValue();
            int flags = ((Integer) frame[1]).intValue();
            Map req = mode == MODE_KEEPALIVE ? new LinkedHashMap() : coreDecodeMap((byte[]) frame[2]);
            if (req == null) { closeSession(s); return false; }
            String op = stringValue(req.get("op"));
            boolean okHandshake = (mode == MODE_HANDSHAKE && "session_open".equals(op))
                    || (mode == MODE_UNARY && (flags & STATELESS_FLAG_DUPLEX) != 0 && "duplex_open".equals(op));
            if (!okHandshake) {
                if (ctx[2] instanceof byte[]
                        && (mode == MODE_HANDSHAKE || mode == MODE_KEEPALIVE || (mode == MODE_UNARY && (flags & STATELESS_FLAG_DUPLEX) == 0))) {
                    byte[][] holder = new byte[1][];
                    if (core.equals(new Object[]{"frame", ctx[2], holder, Integer.valueOf(now)}) && holder[0] != null) {
                        return muxWrite(s, holder[0]);
                    }
                }
                closeSession(s);
                return false;
            }
            if (ctx[2] instanceof byte[]) {
                Object[] replayOut = new Object[1];
                if (!core.equals(new Object[]{"_unpack", ctx[2], Boolean.FALSE, Integer.valueOf(now), null, replayOut})) {
                    closeSession(s);
                    return false;
                }
            }
            if ("duplex_open".equals(op)) {
                String channel = stringValue(req.get("channel")).toLowerCase(Locale.ENGLISH);
                if (!isValidHex32(channel)) { closeSession(s); return false; }
                synchronized (engineLock) {
                    if (s.duplexChannelHex == null) {
                        if (duplexChannels.containsKey(channel)) { closeSession(s); return false; }
                        s.duplexChannelHex = channel;
                        duplexChannels.put(channel, s);
                    }
                }
            }
            if (!completeSessionHandshake(s, frame, req, now)) {
                closeSession(s);
                return false;
            }
            return true;
        }
        if (!(ctx[2] instanceof byte[])) {
            closeSession(s);
            return false;
        }
        byte[] wire = (byte[]) ctx[2];
        if (wire.length < 25) {
            closeSession(s);
            return false;
        }
        return feedFrameBuffer(s, wire, 0, wire.length);
    }

    private boolean feedFrameBuffer(NoOneMuxEngine_j8 s, byte[] buf, int start, int end) {
        int off = start;
        while (off < end) {
            if (end - off < 25) { closeSession(s); return false; }
            int plen = readBE32(buf, off + 5);
            if (plen < 0 || plen > 1048576 || end - off < 25 + plen) { closeSession(s); return false; }
            if (!feedStatefulFrame(s, buf, off, 25 + plen)) return false;
            off += 25 + plen;
        }
        return true;
    }

    private boolean muxDuplexUp(Object[] ctx) {
        if (core == null || ctx.length < 2 || !(ctx[1] instanceof byte[])) return false;
        byte[] wire = (byte[]) ctx[1];
        if (wire.length < 24 || magic == null || wire[0] != magic[0] || wire[1] != magic[1]
                || (wire[2] & 255) != 0x3F || (wire[3] & 255) != 0x40) return false;
        String channelHex = hexEncode(wire, 0, 16);
        long batchSeq = readBE64(wire, 16);
        NoOneMuxEngine_j8 s;
        synchronized (engineLock) { s = (NoOneMuxEngine_j8) duplexChannels.get(channelHex); }
        if (s == null || s.sessionClosed || !s.handshakeDone) return false;
        if (batchSeq == -1L) {
            closeSession(s);
            return true;
        }
        int vOff = 24;
        while (vOff < wire.length) {
            if (wire.length - vOff < 25) { closeSession(s); return false; }
            int plen = readBE32(wire, vOff + 5);
            if (plen < 0 || plen > 1048576 || wire.length - vOff < 25 + plen) { closeSession(s); return false; }
            vOff += 25 + plen;
        }
        synchronized (s.duplexLock) {
            if (s.sessionClosed) return false;
            if (Long.compareUnsigned(batchSeq, s.duplexNextBatchSeq) < 0) return true;
            if (batchSeq == s.duplexNextBatchSeq) {
                s.duplexNextBatchSeq++;
                if (!feedFrameBuffer(s, wire, 24, wire.length)) return false;
            } else {
                long diff = batchSeq - s.duplexNextBatchSeq;
                if (diff < 0L || diff >= 24L) return false;
                Long bKey = Long.valueOf(batchSeq);
                if (s.duplexReorder.containsKey(bKey)) return true;
                s.duplexReorder.put(bKey, Arrays.copyOfRange(wire, 24, wire.length));
            }
            while (!s.duplexReorder.isEmpty()) {
                Long key = Long.valueOf(s.duplexNextBatchSeq);
                byte[] next = (byte[]) s.duplexReorder.remove(key);
                if (next == null) break;
                s.duplexNextBatchSeq++;
                if (!feedFrameBuffer(s, next, 0, next.length)) return false;
            }
        }
        return true;
    }

    private boolean completeSessionHandshake(NoOneMuxEngine_j8 s, Object[] inFrame, Map req, int now) {
        int chosen = selectSuite(req.get("suites"));
        if (chosen == 0) return false;
        Object csObj = req.get("client_salt");
        if (!(csObj instanceof byte[]) || ((byte[]) csObj).length != 16) return false;
        byte[] clientSalt = (byte[]) csObj;
        Object[] saltOut = new Object[1];
        if (!core.equals(new Object[]{"_random", Integer.valueOf(16), saltOut}) || !(saltOut[0] instanceof byte[])) return false;
        byte[] serverSalt = (byte[]) saltOut[0];
        Object[] keysOut = new Object[1];
        if (!core.equals(new Object[]{"_derive_session", clientSalt, serverSalt, Integer.valueOf(chosen), keysOut})
                || !(keysOut[0] instanceof Object[])) return false;
        Object[] keys = (Object[]) keysOut[0];
        try {
            s.negotiatedSuite = chosen;
            s.c2eEncSpec = new SecretKeySpec((byte[]) keys[0], "AES");
            s.c2eIv = (byte[]) keys[2];
            s.e2cEncSpec = new SecretKeySpec((byte[]) keys[3], "AES");
            s.e2cIv = (byte[]) keys[5];
            if (chosen == SUITE_AES_128_GCM) {
                s.c2eCipher = Cipher.getInstance("AES/GCM/NoPadding");
                s.e2cCipher = Cipher.getInstance("AES/GCM/NoPadding");
            } else {
                s.c2eCipher = Cipher.getInstance("AES/CTR/NoPadding");
                s.e2cCipher = Cipher.getInstance("AES/CTR/NoPadding");
                s.c2eMac = Mac.getInstance("HmacSHA256");
                s.c2eMac.init(new SecretKeySpec((byte[]) keys[1], "HmacSHA256"));
                s.e2cMac = Mac.getInstance("HmacSHA256");
                s.e2cMac.init(new SecretKeySpec((byte[]) keys[4], "HmacSHA256"));
            }
            s.c2eSeq = 0L;
            s.e2cSeq = 0L;
            s.selector = Selector.open();
        } catch (Throwable t) {
            return false;
        }
        Map resp = new LinkedHashMap();
        resp.put("status", "ok");
        resp.put("suite", Integer.valueOf(chosen));
        resp.put("server_salt", serverSalt);
        if (req.get("mux_hello") instanceof byte[]) {
            byte[] helloReply = applyMuxHello(s, (byte[]) req.get("mux_hello"));
            if (helloReply == null) return false;
            resp.put("mux_hello", helloReply);
        }
        if (req.get("policy") instanceof byte[]) {
            Object[] snap = parsePolicySync((byte[]) req.get("policy"));
            if (snap == null) return false;
            int epoch = ((Integer) snap[0]).intValue();
            s.policySnapshot = snap;
            s.policyEpoch = epoch;
            resp.put("policy_epoch", Integer.valueOf(epoch));
        }
        byte[] respNtlv = coreEncodeNTLV(resp);
        if (respNtlv == null) return false;
        byte[] nonce = coreNonce(now);
        if (nonce == null) return false;
        int reqSuite = inFrame.length >= 7 && inFrame[6] instanceof Number ? ((Number) inFrame[6]).intValue() : SUITE_AES_128_GCM;
        byte[] traceId = inFrame[3] instanceof byte[] ? (byte[]) inFrame[3] : new byte[12];
        Object[] packOut = new Object[1];
        if (!core.equals(new Object[]{"_pack", Integer.valueOf(MODE_HANDSHAKE), Integer.valueOf(STATELESS_FLAG_RESPONSE),
                Long.valueOf(0L), traceId, nonce, respNtlv, packOut, Integer.valueOf(reqSuite)}) || !(packOut[0] instanceof byte[])) {
            return false;
        }
        if (!muxWrite(s, (byte[]) packOut[0])) return false;
        s.handshakeDone = true;
        Thread senderThread = new Thread(new NoOneMuxEngine_j8(this, s, ROLE_SENDER), "nio-mux-sender-" + s.sessionId.substring(0, 8));
        senderThread.setDaemon(true);
        senderThread.start();
        Thread selectorThread = new Thread(new NoOneMuxEngine_j8(this, s, ROLE_SELECTOR), "nio-mux-selector-" + s.sessionId.substring(0, 8));
        selectorThread.setDaemon(true);
        selectorThread.start();
        return true;
    }

    private static int selectSuite(Object suitesObj) {
        if (suitesObj == null) return SUITE_AES_128_GCM;
        boolean hasGcm = false, hasCtr = false;
        if (suitesObj instanceof byte[]) {
            byte[] b = (byte[]) suitesObj;
            if (b.length == 0) return SUITE_AES_128_GCM;
            for (int i = 0; i < b.length; i++) {
                int v = b[i] & 255;
                if (v == SUITE_AES_128_GCM) hasGcm = true;
                else if (v == SUITE_AES_128_CTR_HMAC) hasCtr = true;
            }
        } else if (suitesObj instanceof List) {
            List list = (List) suitesObj;
            if (list.isEmpty()) return SUITE_AES_128_GCM;
            for (int i = 0; i < list.size(); i++) {
                if (list.get(i) instanceof Number) {
                    int v = ((Number) list.get(i)).intValue();
                    if (v == SUITE_AES_128_GCM) hasGcm = true;
                    else if (v == SUITE_AES_128_CTR_HMAC) hasCtr = true;
                }
            }
        }
        return hasGcm ? SUITE_AES_128_GCM : (hasCtr ? SUITE_AES_128_CTR_HMAC : 0);
    }

    private boolean feedStatefulFrame(NoOneMuxEngine_j8 s, byte[] wire, int off, int frameLen) {
        if (s.sessionClosed || wire == null || frameLen < 25 || wire.length - off < frameLen) {
            closeSession(s);
            return false;
        }
        int typeAndFlags = wire[off] & 255;
        int mode = (typeAndFlags >>> 4) & 15;
        int flags = typeAndFlags & 15;
        if ((flags & SESS_FLAG_RESPONSE) != 0 || mode > MODE_POLICY_SYNC) {
            closeSession(s);
            return false;
        }
        long sid = readBE32(wire, off + 1) & 0xffffffffL;
        int plen = readBE32(wire, off + 5);
        if (plen < 0 || plen > 1048576 || plen != frameLen - 25) {
            closeSession(s);
            return false;
        }
        if ((mode == MODE_CLOSE || mode == MODE_KEEPALIVE) && plen != 0) {
            closeSession(s);
            return false;
        }
        byte[] plain;
        synchronized (s.c2eLock) {
            if (s.sessionClosed) return false;
            byte[] nonce = new byte[12];
            computeNonce(s.c2eIv, s.c2eSeq, nonce);
            if (s.negotiatedSuite == SUITE_AES_128_GCM) {
                ByteBuffer work = rentBuf(Math.max(16, plen));
                try {
                    byte[] arr = work.array();
                    s.c2eCipher.init(Cipher.DECRYPT_MODE, s.c2eEncSpec, new GCMParameterSpec(128, nonce));
                    s.c2eCipher.updateAAD(wire, off, 9);
                    int written = s.c2eCipher.doFinal(ByteBuffer.wrap(wire, off + 9, plen + 16), ByteBuffer.wrap(arr, 0, plen));
                    if (written != plen) { closeSession(s); return false; }
                    plain = plen == 0 ? new byte[0] : Arrays.copyOf(arr, plen);
                } catch (Throwable t) {
                    closeSession(s);
                    return false;
                } finally {
                    releaseBuf(work);
                }
                s.c2eSeq++;
            } else {
                s.c2eMac.reset();
                s.c2eMac.update(nonce, 0, 12);
                s.c2eMac.update(wire, off, 9 + plen);
                byte[] tag = s.c2eMac.doFinal();
                if (!constantTimeEquals(tag, 0, wire, off + 9 + plen, 16)) {
                    closeSession(s);
                    return false;
                }
                s.c2eSeq++;
                plain = new byte[plen];
                if (plen > 0) {
                    try {
                        byte[] iv = new byte[16];
                        System.arraycopy(nonce, 0, iv, 0, 12);
                        iv[15] = 1;
                        s.c2eCipher.init(Cipher.DECRYPT_MODE, s.c2eEncSpec, new IvParameterSpec(iv));
                        s.c2eCipher.doFinal(wire, off + 9, plen, plain, 0);
                    } catch (Throwable t) {
                        closeSession(s);
                        return false;
                    }
                }
            }
        }
        if (sid == 0L) return handleStream0Frame(s, mode, flags, plain);
        if (mode == MODE_OPEN) {
            handleStreamOpen(s, sid, plain);
            return true;
        }
        NoOneMuxEngine_j8 st = getStream(s, sid);
        if (st == null || st.streamClosed) return true;
        if (mode == MODE_RESET) {
            abortStreamLocal(s, st, false, 0, null);
            return true;
        }
        if (mode == MODE_DATA) {
            handleStreamData(s, st, flags, plain);
            return true;
        }
        if (mode == MODE_WINDOW) {
            handleStreamWindow(s, st, plain);
            return true;
        }
        if (mode == MODE_CLOSE) {
            handleStreamCloseInbound(s, st);
            return true;
        }
        return true;
    }

    private byte[] applyMuxHello(NoOneMuxEngine_j8 s, byte[] plain) {
        if (plain == null || plain.length < 29 || readBE16(plain, 0) != MUX_VERSION) return null;
        int peerFlags = readBE16(plain, 3);
        int effFlags = MUX_LOCAL_FLAGS & peerFlags;
        s.peerCoalesce = s.isWebSocket && (effFlags & 0x0004) != 0;
        s.peerStreamGzip = (effFlags & 0x0010) != 0;
        int reqMaxTotal = readBE16(plain, 5);
        int reqReserved = readBE16(plain, 7);
        int reqMaxTunnel = readBE16(plain, 9);
        int reqInitWin = readBE32(plain, 11);
        int reqMaxWin = readBE32(plain, 15);
        long reqSessBuf = readBE32(plain, 19) & 0xffffffffL;
        int reqMaxConn = readBE16(plain, 23);
        int reqMaxChunk = readBE32(plain, 25);
        s.maxTotalStreams = clamp(reqMaxTotal == 0 ? DEFAULT_MAX_TOTAL_STREAMS : reqMaxTotal, 1, DEFAULT_MAX_TOTAL_STREAMS);
        s.reservedAdminStreams = clamp(reqReserved == 0 ? Math.min(DEFAULT_RESERVED_ADMIN, s.maxTotalStreams - 1) : reqReserved, 0, Math.max(0, s.maxTotalStreams - 1));
        int availTunnel = Math.max(1, s.maxTotalStreams - s.reservedAdminStreams);
        s.maxTunnelStreams = clamp(reqMaxTunnel == 0 ? Math.min(DEFAULT_MAX_TUNNEL_STREAMS, availTunnel) : reqMaxTunnel, 1, availTunnel);
        s.initialWindowBytes = clamp(reqInitWin == 0 ? DEFAULT_INITIAL_WINDOW : reqInitWin, 16384, MAX_ALLOWED_WINDOW);
        s.maxWindowBytes = clamp(reqMaxWin == 0 ? DEFAULT_MAX_WINDOW : reqMaxWin, s.initialWindowBytes, MAX_ALLOWED_WINDOW);
        s.sessionBufferBytes = reqSessBuf == 0L ? DEFAULT_SESSION_BUFFER : Math.max(262144L, Math.min(1073741824L, reqSessBuf));
        s.maxConnectConcurrency = clamp(reqMaxConn == 0 ? DEFAULT_MAX_CONNECT_CONC : reqMaxConn, 1, 64);
        s.maxChunkBytes = clamp(reqMaxChunk == 0 ? DEFAULT_MAX_CHUNK : reqMaxChunk, 4096, 262144);
        byte[] reply = new byte[29];
        writeBE16(reply, 0, MUX_VERSION);
        reply[2] = (byte) ((runtimeFlags & 0x0200) != 0 ? 3 : 2); // 2=java8, 3=java11+
        writeBE16(reply, 3, MUX_LOCAL_FLAGS);
        writeBE16(reply, 5, s.maxTotalStreams);
        writeBE16(reply, 7, s.reservedAdminStreams);
        writeBE16(reply, 9, s.maxTunnelStreams);
        writeBE32(reply, 11, s.initialWindowBytes);
        writeBE32(reply, 15, s.maxWindowBytes);
        writeBE32(reply, 19, (int) s.sessionBufferBytes);
        writeBE16(reply, 23, s.maxConnectConcurrency);
        writeBE32(reply, 25, s.maxChunkBytes);
        return reply;
    }

    private boolean handleStream0Frame(NoOneMuxEngine_j8 s, int mode, int flags, byte[] plain) {
        if (mode == MODE_KEEPALIVE) {
            enqueueControl(s, MODE_KEEPALIVE, SESS_FLAG_RESPONSE, 0L, new byte[0]);
            return true;
        }
        if (mode == MODE_HANDSHAKE) {
            byte[] reply = applyMuxHello(s, plain);
            if (reply == null) { closeSession(s); return false; }
            enqueueControl(s, MODE_HANDSHAKE, SESS_FLAG_RESPONSE, 0L, reply);
            return true;
        }
        if (mode == MODE_POLICY_SYNC) {
            Object[] snap = parsePolicySync(plain);
            if (snap == null) { closeSession(s); return false; }
            int epoch = ((Integer) snap[0]).intValue();
            s.policySnapshot = snap;
            s.policyEpoch = epoch;
            byte[] ack = new byte[2];
            writeBE16(ack, 0, epoch);
            enqueueControl(s, MODE_POLICY_SYNC, SESS_FLAG_RESPONSE, 0L, ack);
            return true;
        }
        if (mode == MODE_UNARY) {
            if ((flags & SESS_FLAG_GZIP) != 0) {
                plain = gunzipBounded(plain, 1048580, null);
                if (plain == null) { closeSession(s); return false; }
            }
            if (plain.length < 4) { closeSession(s); return false; }
            byte[] ntlvIn = Arrays.copyOfRange(plain, 4, plain.length);
            Object[] out = new Object[2];
            if (!core.equals(new Object[]{"_handle_stream0_rpc", ntlvIn, out}) || !(out[0] instanceof byte[])) {
                closeSession(s);
                return false;
            }
            byte[] ntlvOut = (byte[]) out[0];
            boolean isErr = out[1] instanceof Boolean && ((Boolean) out[1]).booleanValue();
            byte[] resp = new byte[4 + ntlvOut.length];
            System.arraycopy(plain, 0, resp, 0, 4);
            System.arraycopy(ntlvOut, 0, resp, 4, ntlvOut.length);
            enqueueControl(s, MODE_UNARY, SESS_FLAG_RESPONSE | (isErr ? SESS_FLAG_ERROR : 0), 0L, resp);
            return true;
        }
        return true;
    }

    private void handleStreamOpen(NoOneMuxEngine_j8 s, long sid, byte[] payload) {
        if (payload == null || payload.length < 1) {
            sendResetRaw(s, sid, ERR_PROTOCOL, "empty open payload");
            return;
        }
        int targetType = payload[0] & 255;
        if (targetType == 0x01) openTunnelStream(s, sid, payload);
        else if (targetType == 0x00) openGenericStream(s, sid, payload);
        else sendResetRaw(s, sid, ERR_PROTOCOL, "unknown target type: " + targetType);
    }

    private void openTunnelStream(NoOneMuxEngine_j8 s, long sid, byte[] p) {
        if (p.length < 16) { sendResetRaw(s, sid, ERR_PROTOCOL, "tunnel open header truncated"); return; }
        int ver = p[1] & 255;
        if (ver != 1) { sendResetRaw(s, sid, ERR_PROTOCOL, "unsupported tunnel version: " + ver); return; }
        int family = p[2] & 255;
        int port = readBE16(p, 3);
        int reqEpoch = readBE16(p, 5);
        long connectTimeoutMs = readBE32(p, 7) & 0xffffffffL;
        long idleTimeoutMs = readBE32(p, 11) & 0xffffffffL;
        int hostLen = p[15] & 255;
        if (hostLen < 1 || hostLen > 253 || p.length != 16 + hostLen) {
            sendResetRaw(s, sid, ERR_PROTOCOL, "invalid host length");
            return;
        }
        if ((family != 0 && family != 4 && family != 6) || port < 1 || port > 65535
                || connectTimeoutMs < 1000L || connectTimeoutMs > 30000L
                || (idleTimeoutMs != 0L && (idleTimeoutMs < 10000L || idleTimeoutMs > 86400000L))) {
            sendResetRaw(s, sid, ERR_INVALID_ARG, "invalid tunnel open argument");
            return;
        }
        String host = validateHostAscii(p, 16, hostLen);
        if (host == null) { sendResetRaw(s, sid, ERR_INVALID_ARG, "invalid host syntax"); return; }
        if (reqEpoch != s.policyEpoch) {
            sendResetRaw(s, sid, ERR_POLICY_EPOCH, "policy epoch mismatch");
            return;
        }
        NoOneMuxEngine_j8 st;
        synchronized (s.streams) {
            if (s.sessionClosed) return;
            if (s.streams.containsKey(Long.valueOf(sid))) { sendResetRaw(s, sid, ERR_PROTOCOL, "duplicate stream id"); return; }
            int adminCount = s.streams.size() - s.tunnelStreamCount;
            int freeForTunnel = s.maxTotalStreams - Math.max(adminCount, s.reservedAdminStreams);
            if (s.streams.size() >= s.maxTotalStreams || s.tunnelStreamCount >= s.maxTunnelStreams || s.tunnelStreamCount >= freeForTunnel) {
                sendResetRaw(s, sid, ERR_STREAM_LIMIT, "tunnel stream limit reached");
                return;
            }
            if (s.activeConnectCount >= s.maxConnectConcurrency) {
                sendResetRaw(s, sid, ERR_BUSY, "connect concurrency limit reached");
                return;
            }
            if (s.sessionAllocatedRecvBuf + s.initialWindowBytes > s.sessionBufferBytes) {
                sendResetRaw(s, sid, ERR_BUSY, "session receive buffer budget exhausted");
                return;
            }
            st = new NoOneMuxEngine_j8(this, s, ROLE_STREAM);
            st.streamId = sid;
            st.isTunnel = true;
            st.sendWindow = s.initialWindowBytes;
            st.recvWindow = s.initialWindowBytes;
            st.upQueue = new ArrayDeque();
            st.downQueue = new ArrayDeque();
            st.lastActivityMs = System.currentTimeMillis();
            st.connectDeadlineMs = st.lastActivityMs + connectTimeoutMs;
            st.idleTimeoutMs = idleTimeoutMs;
            st.targetHost = host;
            st.targetPort = port;
            st.targetFamily = family;
            st.countConnectSlot = true;
            s.streams.put(Long.valueOf(sid), st);
            s.tunnelStreamCount++;
            s.activeConnectCount++;
            s.sessionAllocatedRecvBuf += s.initialWindowBytes;
        }
        byte[] literal = parseIPLiteral(host);
        if (literal != null) {
            if ((family == 4 && literal.length != 4) || (family == 6 && literal.length != 16)) {
                abortStreamLocal(s, st, true, ERR_DNS_FAILED, "address family mismatch");
                return;
            }
            if (!checkPolicyAllowed(s.policySnapshot, host, literal, port)) {
                abortStreamLocal(s, st, true, ERR_DENIED, "target denied by policy");
                return;
            }
            try {
                st.candidateAddrs = new InetAddress[]{InetAddress.getByAddress(host, literal)};
                st.candidateIdx = 0;
                postSelectorCmd(s, CMD_CONNECT, st);
            } catch (Throwable t) {
                abortStreamLocal(s, st, true, ERR_INVALID_ARG, describeThrowable(t));
            }
            return;
        }
        enqueueDnsLookup(s, st);
    }

    private void openGenericStream(NoOneMuxEngine_j8 s, long sid, byte[] p) {
        if (p.length < 2) { sendResetRaw(s, sid, ERR_PROTOCOL, "generic open truncated"); return; }
        int tLen = p[1] & 255;
        if (tLen == 0 || p.length < 2 + tLen) { sendResetRaw(s, sid, ERR_PROTOCOL, "invalid generic target length"); return; }
        String target = new String(p, 2, tLen, StandardCharsets.UTF_8);
        Map args = p.length == 2 + tLen ? new LinkedHashMap() : coreDecodeMap(Arrays.copyOfRange(p, 2 + tLen, p.length));
        if (args == null) { sendResetRaw(s, sid, ERR_PROTOCOL, "invalid generic NTLV args"); return; }
        NoOneMuxEngine_j8 st;
        synchronized (s.streams) {
            if (s.sessionClosed) return;
            if (s.streams.containsKey(Long.valueOf(sid))) { sendResetRaw(s, sid, ERR_PROTOCOL, "duplicate stream id"); return; }
            if (s.streams.size() >= s.maxTotalStreams) {
                sendResetRaw(s, sid, ERR_STREAM_LIMIT, "max total streams reached");
                return;
            }
            st = new NoOneMuxEngine_j8(this, s, ROLE_STREAM);
            st.streamId = sid;
            st.isTunnel = false;
            st.genericTarget = target;
            st.genericArgs = args;
            st.sendWindow = s.initialWindowBytes;
            st.recvWindow = s.initialWindowBytes;
            st.upQueue = new ArrayDeque();
            st.downQueue = new ArrayDeque();
            st.lastActivityMs = System.currentTimeMillis();
            st.fileOffset = -1L;
            s.streams.put(Long.valueOf(sid), st);
        }
        if ("echo".equals(target)) return;
        Object plugin = coreStreamPlugin(target);
        if (plugin != null) {
            if ("fs.upload".equals(target)) expandUploadWindow(s, st);
            startPluginStream(s, st, plugin);
            return;
        }
        if ("cmd.exec".equals(target)) { abortStreamLocal(s, st, true, ERR_UNSUPPORTED, "cmd.exec is not staged"); return; }
        if ("fs.download".equals(target) || "log.tail".equals(target)) { streamDownload(s, st); return; }
        if ("fs.upload".equals(target)) {
            String[] val = validateUpload(st);
            if (val != null) { abortStreamLocal(s, st, true, ERR_INVALID_ARG, val[0] + ": " + val[1]); return; }
            expandUploadWindow(s, st);
            return;
        }
        abortStreamLocal(s, st, true, ERR_UNSUPPORTED, "unsupported target: " + target);
    }

    private void handleStreamData(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, int flags, byte[] data) {
        boolean fin = (flags & SESS_FLAG_FIN) != 0;
        if ((flags & SESS_FLAG_GZIP) != 0 && data.length > 0) {
            int maxAllow;
            synchronized (st) {
                if (st.streamClosed) return;
                maxAllow = (int) Math.min(1048576L, Math.max(0L, st.recvWindow - st.recvInFlight));
            }
            if (maxAllow <= 0) {
                abortStreamLocal(s, st, true, ERR_WINDOW_VIOLATION, "receive window exceeded");
                return;
            }
            int[] errOut = new int[1];
            data = gunzipBounded(data, maxAllow, errOut);
            if (data == null) {
                abortStreamLocal(s, st, true, errOut[0], "gzip decompress failed");
                return;
            }
        }
        if (st.isTunnel) {
            synchronized (st) {
                if (st.streamClosed) return;
                st.lastActivityMs = System.currentTimeMillis();
                if (st.recvInFlight + data.length > st.recvWindow) {
                    abortStreamLocal(s, st, true, ERR_WINDOW_VIOLATION, "receive window exceeded");
                    return;
                }
                st.recvInFlight += data.length;
                if (st.recvInFlight > st.peakDownQueued) st.peakDownQueued = st.recvInFlight;
                if (data.length > 0) st.downQueue.addLast(ByteBuffer.wrap(data));
                if (fin) st.remoteFin = true;
            }
            postSelectorCmd(s, CMD_WRITE, st);
            return;
        }
        try {
            synchronized (st) {
                if (st.streamClosed) return;
                if (st.recvInFlight + data.length > st.recvWindow) {
                    abortStreamLocal(s, st, true, ERR_WINDOW_VIOLATION, "receive window exceeded");
                    return;
                }
                st.recvInFlight += data.length;
                st.uploadTotalBytes += data.length;
                if (st.isPluginStream) {
                    if (data.length > 0) st.downQueue.addLast(data);
                    if (fin) st.remoteFin = true;
                    st.notifyAll();
                    return;
                }
                if ("fs.upload".equals(st.genericTarget)) {
                    if (st.uploadTempFile == null) {
                        String[] val = validateUpload(st);
                        if (val != null) { abortStreamLocal(s, st, true, ERR_INVALID_ARG, val[0] + ": " + val[1]); return; }
                        File dest = new File(stringValue(st.genericArgs.get("path"))).getAbsoluteFile();
                        File tmp = File.createTempFile(".upl-", ".tmp", dest.getParentFile());
                        st.uploadTempFile = tmp;
                        st.fileHandle = new FileOutputStream(tmp);
                        st.uploadDigest = newSha256();
                    }
                    ((FileOutputStream) st.fileHandle).write(data);
                    st.uploadDigest.update(data);
                    if (fin) st.remoteFin = true;
                } else if ("echo".equals(st.genericTarget)) {
                    st.recvInFlight = 0L;
                    enqueueStreamData(s, st, data);
                    if (fin) {
                        enqueueStreamFin(s, st);
                        removeStream(s, st.streamId, false);
                    } else if (data.length > 0) {
                        byte[] win = new byte[4];
                        writeBE32(win, 0, data.length);
                        enqueueControl(s, MODE_WINDOW, SESS_FLAG_RESPONSE, st.streamId, win);
                    }
                    return;
                }
            }
            if ("fs.upload".equals(st.genericTarget)) streamUpload(s, st);
        } catch (Throwable t) {
            abortStreamLocal(s, st, true, ERR_IO_FAILED, describeThrowable(t));
        }
    }

    private void handleStreamWindow(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, byte[] plain) {
        if (plain.length != 4) {
            abortStreamLocal(s, st, true, ERR_PROTOCOL, "invalid window update length");
            return;
        }
        long delta = readBE32(plain, 0) & 0xffffffffL;
        boolean resume = false;
        synchronized (st) {
            if (st.streamClosed) return;
            long before = st.sendWindow;
            st.sendWindow = Math.min(MAX_SEND_WINDOW, before + delta);
            resume = st.isTunnel && before <= 0L && st.sendWindow > 0L;
            if (!st.isTunnel) st.notifyAll();
        }
        if (resume) postSelectorCmd(s, CMD_RESUME_READ, st);
        else if (!st.isTunnel && !st.isPluginStream && ("fs.download".equals(st.genericTarget) || "log.tail".equals(st.genericTarget)) && st.fileOffset >= 0L) {
            streamDownload(s, st);
        }
    }

    private void handleStreamCloseInbound(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        synchronized (st) {
            if (st.streamClosed) return;
            st.remoteFin = true;
            if (!st.isTunnel) st.notifyAll();
        }
        if (st.isTunnel) { postSelectorCmd(s, CMD_SHUTDOWN_OUT, st); return; }
        if (st.isPluginStream) return;
        if ("echo".equals(st.genericTarget)) { enqueueStreamFin(s, st); removeStream(s, st.streamId, false); }
        else if ("fs.upload".equals(st.genericTarget)) { streamUpload(s, st); removeStream(s, st.streamId, false); }
        else removeStream(s, st.streamId, true);
    }

    // ==================== DNS On-Demand Pool (0..8 threads, 30s idle recycle) ====================

    private void enqueueDnsLookup(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        int maxQueue = Math.max(16, s.maxConnectConcurrency * 2);
        boolean spawn = false;
        synchronized (s.dnsLock) {
            if (s.sessionClosed) return;
            if (s.dnsQueue.size() >= maxQueue) {
                abortStreamLocal(s, st, true, ERR_BUSY, "dns lookup queue full");
                return;
            }
            s.dnsQueue.addLast(st);
            if (s.dnsIdleWorkers == 0 && s.dnsWorkers < MAX_DNS_THREADS) {
                s.dnsWorkers++;
                spawn = true;
            }
            s.dnsLock.notify();
        }
        if (spawn) {
            try {
                Thread t = new Thread(new NoOneMuxEngine_j8(this, s, ROLE_DNS), "nio-mux-resolver-" + s.sessionId.substring(0, 8));
                t.setDaemon(true);
                t.start();
            } catch (Throwable err) {
                synchronized (s.dnsLock) { s.dnsWorkers--; }
                abortStreamLocal(s, st, true, ERR_RESOURCE_EXHAUSTED, describeThrowable(err));
            }
        }
    }

    private void runDnsWorkerLoop(NoOneMuxEngine_j8 s) {
        try {
            while (!s.sessionClosed) {
                NoOneMuxEngine_j8 st;
                synchronized (s.dnsLock) {
                    if (s.dnsQueue.isEmpty()) {
                        s.dnsIdleWorkers++;
                        try { s.dnsLock.wait(DNS_IDLE_MS); } catch (InterruptedException ignored) {}
                        s.dnsIdleWorkers--;
                        if (s.dnsQueue.isEmpty()) return;
                    }
                    st = (NoOneMuxEngine_j8) s.dnsQueue.pollFirst();
                }
                if (st == null || st.streamClosed || s.sessionClosed) continue;
                if (System.currentTimeMillis() >= st.connectDeadlineMs) {
                    abortStreamLocal(s, st, true, ERR_CONNECT_TIMEOUT, "connect timeout during dns");
                    continue;
                }
                try {
                    InetAddress[] resolved = InetAddress.getAllByName(st.targetHost);
                    if (st.streamClosed || s.sessionClosed) continue;
                    if (System.currentTimeMillis() >= st.connectDeadlineMs) {
                        abortStreamLocal(s, st, true, ERR_CONNECT_TIMEOUT, "connect timeout after dns");
                        continue;
                    }
                    List matched = new ArrayList();
                    List allowed = new ArrayList();
                    Object[] policy = s.policySnapshot;
                    for (int i = 0; resolved != null && i < resolved.length; i++) {
                        InetAddress a = resolved[i];
                        if (st.targetFamily == 4 && !(a instanceof Inet4Address)) continue;
                        if (st.targetFamily == 6 && !(a instanceof Inet6Address)) continue;
                        matched.add(a);
                        if (checkPolicyAllowed(policy, st.targetHost, a.getAddress(), st.targetPort)) allowed.add(a);
                    }
                    if (matched.isEmpty()) {
                        abortStreamLocal(s, st, true, ERR_DNS_FAILED, "no matching address family for " + st.targetHost);
                        continue;
                    }
                    if (allowed.isEmpty()) {
                        abortStreamLocal(s, st, true, ERR_DENIED, "resolved target denied by policy");
                        continue;
                    }
                    st.candidateAddrs = (InetAddress[]) allowed.toArray(new InetAddress[allowed.size()]);
                    st.candidateIdx = 0;
                    postSelectorCmd(s, CMD_CONNECT, st);
                } catch (Throwable t) {
                    if (!st.streamClosed && !s.sessionClosed) {
                        abortStreamLocal(s, st, true, ERR_DNS_FAILED, describeThrowable(t));
                    }
                }
            }
        } finally {
            synchronized (s.dnsLock) { s.dnsWorkers--; }
        }
    }

    // ==================== Single-Threaded NIO Selector Loop ====================

    private void postSelectorCmd(NoOneMuxEngine_j8 s, int type, NoOneMuxEngine_j8 st) {
        if (s.sessionClosed) return;
        s.selectorCmds.add(new Object[]{Integer.valueOf(type), st});
        Selector sel = s.selector;
        if (sel != null) sel.wakeup();
    }

    private void runSelectorLoop(NoOneMuxEngine_j8 s) {
        try {
            while (!s.sessionClosed) {
                drainSelectorCmds(s);
                long now = System.currentTimeMillis();
                long waitMs = checkSelectorTimeouts(s, now);
                Selector sel = s.selector;
                if (sel == null || !sel.isOpen()) break;
                int ready = sel.select(waitMs);
                drainSelectorCmds(s);
                if (ready > 0) {
                    Iterator it = sel.selectedKeys().iterator();
                    while (it.hasNext()) {
                        SelectionKey key = (SelectionKey) it.next();
                        it.remove();
                        NoOneMuxEngine_j8 st = (NoOneMuxEngine_j8) key.attachment();
                        if (st == null || st.streamClosed || !key.isValid()) {
                            closeChannelOnSelector(st);
                            continue;
                        }
                        if (key.isConnectable()) handleFinishConnect(s, st, key);
                        if (key.isValid() && !st.streamClosed && key.isWritable()) handleChannelWrite(s, st, key);
                        if (key.isValid() && !st.streamClosed && key.isReadable()) {
                            handleChannelRead(s, st, key);
                        }
                    }
                }
            }
        } catch (Throwable ignored) {
        } finally {
            Selector sel = s.selector;
            if (sel != null) {
                try {
                    for (Iterator it = sel.keys().iterator(); it.hasNext();) {
                        SelectionKey k = (SelectionKey) it.next();
                        try { k.channel().close(); } catch (Throwable ignored) {}
                    }
                    sel.close();
                } catch (Throwable ignored) {}
            }
        }
    }

    private void drainSelectorCmds(NoOneMuxEngine_j8 s) {
        Object[] cmd;
        while ((cmd = (Object[]) s.selectorCmds.poll()) != null) {
            int type = ((Integer) cmd[0]).intValue();
            NoOneMuxEngine_j8 st = (NoOneMuxEngine_j8) cmd[1];
            if (type == CMD_CLOSE || st == null || st.streamClosed) {
                closeChannelOnSelector(st);
                continue;
            }
            if (type == CMD_CONNECT) {
                startConnectOnSelector(s, st);
            } else if (type == CMD_WRITE) {
                if (st.connected && st.selectionKey != null && st.selectionKey.isValid()) {
                    addInterestOp(st.selectionKey, SelectionKey.OP_WRITE);
                }
            } else if (type == CMD_SHUTDOWN_OUT) {
                if (st.connected && st.selectionKey != null && st.selectionKey.isValid()) {
                    boolean empty;
                    synchronized (st) { empty = st.downQueue.isEmpty(); }
                    if (empty) performTargetShutdownOut(s, st);
                    else addInterestOp(st.selectionKey, SelectionKey.OP_WRITE);
                }
            } else if (type == CMD_RESUME_READ) {
                if (st.connected && !st.localFinQueued && st.selectionKey != null && st.selectionKey.isValid()) {
                    if (canResumeRead(s, st)) {
                        st.readPaused = false;
                        addInterestOp(st.selectionKey, SelectionKey.OP_READ);
                    }
                }
            }
        }
    }

    private void startConnectOnSelector(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        if (st.streamClosed || s.sessionClosed) return;
        if (System.currentTimeMillis() >= st.connectDeadlineMs) {
            abortStreamLocal(s, st, true, ERR_CONNECT_TIMEOUT, "connect timeout");
            return;
        }
        while (st.candidateAddrs != null && st.candidateIdx < st.candidateAddrs.length) {
            InetAddress addr = st.candidateAddrs[st.candidateIdx];
            SocketChannel ch = null;
            try {
                ch = SocketChannel.open();
                ch.configureBlocking(false);
                try { ch.socket().setTcpNoDelay(true); } catch (Throwable ignored) {}
                st.socketChannel = ch;
                if (ch.connect(new InetSocketAddress(addr, st.targetPort))) {
                    st.selectionKey = ch.register(s.selector, 0, st);
                    onTunnelConnected(s, st);
                    return;
                }
                st.selectionKey = ch.register(s.selector, SelectionKey.OP_CONNECT, st);
                return;
            } catch (Throwable t) {
                closeSocketQuiet(ch);
                st.socketChannel = null;
                st.selectionKey = null;
                st.candidateIdx++;
                if (st.candidateIdx >= st.candidateAddrs.length || System.currentTimeMillis() >= st.connectDeadlineMs) {
                    abortStreamLocal(s, st, true, mapConnectError(t), describeThrowable(t));
                    return;
                }
            }
        }
        abortStreamLocal(s, st, true, ERR_CONNECT_FAILED, "no connectable address");
    }

    private void handleFinishConnect(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, SelectionKey key) {
        try {
            if (!st.socketChannel.finishConnect()) return;
            onTunnelConnected(s, st);
        } catch (Throwable t) {
            closeChannelOnSelector(st);
            st.candidateIdx++;
            if (st.candidateAddrs != null && st.candidateIdx < st.candidateAddrs.length && System.currentTimeMillis() < st.connectDeadlineMs) {
                startConnectOnSelector(s, st);
            } else {
                abortStreamLocal(s, st, true, mapConnectError(t), describeThrowable(t));
            }
        }
    }

    private void onTunnelConnected(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        releaseConnectSlot(s, st);
        st.connected = true;
        st.lastActivityMs = System.currentTimeMillis();
        enqueueControl(s, MODE_OPEN, SESS_FLAG_RESPONSE, st.streamId, new byte[0]);
        int ops = 0;
        boolean hasDown, remFin;
        synchronized (st) {
            hasDown = !st.downQueue.isEmpty();
            remFin = st.remoteFin;
            if (st.sendWindow > 0L) ops |= SelectionKey.OP_READ;
            else st.readPaused = true;
        }
        if (hasDown) ops |= SelectionKey.OP_WRITE;
        if (st.selectionKey != null && st.selectionKey.isValid()) st.selectionKey.interestOps(ops);
        if (!hasDown && remFin) performTargetShutdownOut(s, st);
    }

    private void handleChannelWrite(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, SelectionKey key) {
        int writtenTotal = 0;
        boolean queueEmpty = false, needShutdown = false;
        try {
            for (int iter = 0; iter < 16; iter++) {
                ByteBuffer buf;
                synchronized (st) {
                    if (st.downQueue.isEmpty()) {
                        queueEmpty = true;
                        needShutdown = st.remoteFin && !st.targetOutShutdown;
                        break;
                    }
                    buf = (ByteBuffer) st.downQueue.peekFirst();
                }
                int n = st.socketChannel.write(buf);
                if (n <= 0) break;
                writtenTotal += n;
                if (!buf.hasRemaining()) {
                    synchronized (st) {
                        st.downQueue.pollFirst();
                        if (st.downQueue.isEmpty()) {
                            queueEmpty = true;
                            needShutdown = st.remoteFin && !st.targetOutShutdown;
                            break;
                        }
                    }
                } else break;
            }
        } catch (Throwable t) {
            abortStreamLocal(s, st, true, mapIoError(t), describeThrowable(t));
            return;
        }
        if (writtenTotal > 0) {
            int creditToSend = 0;
            synchronized (st) {
                st.lastActivityMs = System.currentTimeMillis();
                st.recvInFlight = Math.max(0L, st.recvInFlight - writtenTotal);
                st.unackedRecvBytes += writtenTotal;
                st.consumedSinceExpand += writtenTotal;
                if (st.recvWindow < s.maxWindowBytes && st.recvInFlight <= st.recvWindow / 2L
                        && st.consumedSinceExpand >= Math.min(st.recvWindow / 2L, 524288L)) {
                    long nextWin = Math.min((long) s.maxWindowBytes, st.recvWindow * 2L);
                    long delta = nextWin - st.recvWindow;
                    if (delta > 0L && tryReserveSessionRecvBuf(s, delta)) {
                        st.recvWindow = nextWin;
                        st.consumedSinceExpand = 0L;
                        st.peakDownQueued = st.recvInFlight;
                        st.unackedRecvBytes += (int) delta;
                    }
                }
                int threshold = (int) Math.min(524288L, Math.max(65536L, st.recvWindow / 8L));
                if (!st.remoteFin && st.unackedRecvBytes >= threshold) {
                    creditToSend = st.unackedRecvBytes;
                    st.unackedRecvBytes = 0;
                }
            }
            if (creditToSend > 0) {
                byte[] win = new byte[4];
                writeBE32(win, 0, creditToSend);
                enqueueControl(s, MODE_WINDOW, SESS_FLAG_RESPONSE, st.streamId, win);
            }
        }
        if (queueEmpty && key.isValid()) {
            removeInterestOp(key, SelectionKey.OP_WRITE);
            if (needShutdown) performTargetShutdownOut(s, st);
        }
    }

    private void handleChannelRead(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, SelectionKey key) {
        int limit;
        synchronized (st) {
            if (st.sendWindow <= 0L) {
                st.readPaused = true;
                removeInterestOp(key, SelectionKey.OP_READ);
                return;
            }
            limit = (int) Math.min((long) s.maxChunkBytes, st.sendWindow);
        }
        ByteBuffer pooled = rentBuf(25 + limit);
        pooled.clear();
        pooled.position(9);
        pooled.limit(9 + limit);
        int totalRead = 0;
        int n = 0;
        try {
            for (int iter = 0; iter < 4 && pooled.hasRemaining(); iter++) {
                n = st.socketChannel.read(pooled);
                if (n <= 0) break;
                totalRead += n;
            }
        } catch (Throwable t) {
            releaseBuf(pooled);
            abortStreamLocal(s, st, true, mapIoError(t), describeThrowable(t));
            return;
        }
        if (totalRead == 0) {
            releaseBuf(pooled);
            if (n < 0) {
                removeInterestOp(key, SelectionKey.OP_READ);
                st.localFinQueued = true;
                enqueueStreamFin(s, st);
                if (st.targetOutShutdown) {
                    closeChannelOnSelector(st);
                    removeStream(s, st.streamId, false);
                }
            }
            return;
        }
        pooled.position(9);
        pooled.limit(9 + totalRead);
        boolean shouldPause;
        synchronized (st) {
            st.lastActivityMs = System.currentTimeMillis();
            st.sendWindow -= totalRead;
            shouldPause = st.sendWindow <= 0L;
        }
        long upBytes = enqueueStreamBuf(s, st, pooled, totalRead);
        if (n < 0) {
            removeInterestOp(key, SelectionKey.OP_READ);
            st.localFinQueued = true;
            enqueueStreamFin(s, st);
            if (st.targetOutShutdown) {
                closeChannelOnSelector(st);
                removeStream(s, st.streamId, false);
            }
            return;
        }
        if (shouldPause || upBytes >= STREAM_UP_HIGH || s.totalUpQueuedBytes >= SESSION_UP_HIGH) {
            st.readPaused = true;
            removeInterestOp(key, SelectionKey.OP_READ);
        }
    }

    private void performTargetShutdownOut(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        if (st.targetOutShutdown) return;
        st.targetOutShutdown = true;
        try {
            if (st.socketChannel != null) st.socketChannel.shutdownOutput();
        } catch (Throwable ignored) {}
        if (st.localFinQueued) {
            closeChannelOnSelector(st);
            removeStream(s, st.streamId, false);
        }
    }

    private boolean canResumeRead(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        synchronized (st) { if (st.sendWindow <= 0L) return false; }
        synchronized (s.senderLock) { return st.upQueuedBytes <= STREAM_UP_LOW && s.totalUpQueuedBytes <= SESSION_UP_LOW; }
    }

    private long checkSelectorTimeouts(NoOneMuxEngine_j8 s, long now) {
        long minWait = 1000L;
        List timedOutConnect = null, timedOutIdle = null;
        synchronized (s.streams) {
            for (Iterator it = s.streams.values().iterator(); it.hasNext();) {
                NoOneMuxEngine_j8 st = (NoOneMuxEngine_j8) it.next();
                if (!st.isTunnel || st.streamClosed) continue;
                if (!st.connected) {
                    long rem = st.connectDeadlineMs - now;
                    if (rem <= 0L) { if (timedOutConnect == null) timedOutConnect = new ArrayList(); timedOutConnect.add(st); }
                    else if (rem < minWait) minWait = rem;
                } else if (st.idleTimeoutMs > 0L) {
                    long rem = (st.lastActivityMs + st.idleTimeoutMs) - now;
                    if (rem <= 0L) { if (timedOutIdle == null) timedOutIdle = new ArrayList(); timedOutIdle.add(st); }
                    else if (rem < minWait) minWait = rem;
                }
            }
        }
        if (timedOutConnect != null) {
            for (int i = 0; i < timedOutConnect.size(); i++) {
                abortStreamLocal(s, (NoOneMuxEngine_j8) timedOutConnect.get(i), true, ERR_CONNECT_TIMEOUT, "connect timeout");
            }
        }
        if (timedOutIdle != null) {
            for (int i = 0; i < timedOutIdle.size(); i++) {
                abortStreamLocal(s, (NoOneMuxEngine_j8) timedOutIdle.get(i), true, ERR_IDLE_TIMEOUT, "idle timeout");
            }
        }
        return Math.max(50L, minWait);
    }

    private static void closeChannelOnSelector(NoOneMuxEngine_j8 st) {
        if (st == null) return;
        SelectionKey k = st.selectionKey;
        st.selectionKey = null;
        if (k != null) { try { k.cancel(); } catch (Throwable ignored) {} }
        SocketChannel ch = st.socketChannel;
        st.socketChannel = null;
        closeSocketQuiet(ch);
    }

    private static void closeSocketQuiet(SocketChannel ch) {
        if (ch != null) { try { ch.close(); } catch (Throwable ignored) {} }
    }

    private static void addInterestOp(SelectionKey key, int op) {
        try { int cur = key.interestOps(); if ((cur & op) == 0) key.interestOps(cur | op); } catch (Throwable ignored) {}
    }

    private static void removeInterestOp(SelectionKey key, int op) {
        try { int cur = key.interestOps(); if ((cur & op) != 0) key.interestOps(cur & ~op); } catch (Throwable ignored) {}
    }

    // ==================== Single Output Sender Pump (2-level fair scheduler + in-place GCM) ====================

    private void enqueueControl(NoOneMuxEngine_j8 s, int mode, int flags, long sid, byte[] payload) {
        if (s.sessionClosed) return;
        synchronized (s.senderLock) {
            if (s.sessionClosed) return;
            s.controlQueue.addLast(new Object[]{Integer.valueOf(mode), Integer.valueOf(flags), Long.valueOf(sid), payload});
            s.senderLock.notifyAll();
        }
    }

    private long enqueueStreamData(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, byte[] chunk) {
        if (s.sessionClosed) return 0L;
        synchronized (s.senderLock) {
            if (s.sessionClosed) return 0L;
            st.upQueue.addLast(chunk);
            st.upQueuedBytes += chunk.length;
            s.totalUpQueuedBytes += chunk.length;
            if (!st.inActiveUp) {
                st.inActiveUp = true;
                s.activeUpStreams.addLast(st);
            }
            s.senderLock.notifyAll();
            return st.upQueuedBytes;
        }
    }

    private long enqueueStreamBuf(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, ByteBuffer pooled, int plen) {
        if (s.sessionClosed) { releaseBuf(pooled); return 0L; }
        synchronized (s.senderLock) {
            if (s.sessionClosed || st.streamClosed) { releaseBuf(pooled); return 0L; }
            st.upQueue.addLast(pooled);
            st.upQueuedBytes += plen;
            s.totalUpQueuedBytes += plen;
            if (!st.inActiveUp) {
                st.inActiveUp = true;
                s.activeUpStreams.addLast(st);
            }
            s.senderLock.notifyAll();
            return st.upQueuedBytes;
        }
    }

    private void drainAndReleaseUpQueueLocked(NoOneMuxEngine_j8 st) {
        if (st == null || st.upQueue == null) return;
        Object item;
        while ((item = st.upQueue.pollFirst()) != null) {
            if (item instanceof ByteBuffer) releaseBuf((ByteBuffer) item);
        }
    }

    private void enqueueStreamFin(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        if (s.sessionClosed) return;
        synchronized (s.senderLock) {
            if (s.sessionClosed) return;
            st.upQueue.addLast(FIN_MARKER);
            if (!st.inActiveUp) {
                st.inActiveUp = true;
                s.activeUpStreams.addLast(st);
            }
            s.senderLock.notifyAll();
        }
    }

    private void runSenderLoop(NoOneMuxEngine_j8 s) {
        Deflater deflater = new Deflater(Deflater.BEST_SPEED, true);
        CRC32 crc = new CRC32();
        ByteArrayOutputStream coalesceBuf = new ByteArrayOutputStream(32768);
        try {
            while (!s.sessionClosed) {
                synchronized (s.senderLock) {
                    while (!s.sessionClosed && (!s.bridgeWritable || (s.controlQueue.isEmpty() && s.activeUpStreams.isEmpty()))) {
                        try { s.senderLock.wait(250L); } catch (InterruptedException ignored) {}
                    }
                    if (s.sessionClosed) return;
                }
                boolean coalesce = s.peerCoalesce;
                boolean deferredFlush = false;
                coalesceBuf.reset();

                // 1. Drain high-priority controlQueue first
                while (!s.sessionClosed) {
                    Object[] ctrl = null;
                    boolean hasMore;
                    synchronized (s.senderLock) {
                        if (!s.bridgeWritable || s.controlQueue.isEmpty()) break;
                        ctrl = (Object[]) s.controlQueue.pollFirst();
                        hasMore = !s.controlQueue.isEmpty() || !s.activeUpStreams.isEmpty();
                    }
                    int cmode = ((Integer) ctrl[0]).intValue();
                    int cflags = ((Integer) ctrl[1]).intValue();
                    long csid = ((Long) ctrl[2]).longValue();
                    byte[] cpay = (byte[]) ctrl[3];
                    if (cmode == MODE_UNARY && csid == 0L && s.peerStreamGzip && cpay != null && cpay.length >= 1024) {
                        byte[] gz = tryGzipFast(deflater, crc, cpay, 0, cpay.length);
                        if (gz != null) { cpay = gz; cflags |= SESS_FLAG_GZIP; }
                    }
                    if (!sealAndEmit(s, cmode, cflags, csid, cpay, null, coalesce ? coalesceBuf : null, !hasMore)) {
                        closeSession(s);
                        return;
                    }
                    if (!coalesce) deferredFlush = hasMore;
                }

                // 2. Data time-slice: up to 2ms or 512 KiB
                long startNs = System.nanoTime();
                int batchBytes = 0;
                while (!s.sessionClosed && batchBytes < BATCH_BYTE_CAP) {
                    NoOneMuxEngine_j8 st = null;
                    Object item = null;
                    boolean wakeRead = false;
                    boolean hasMore;
                    synchronized (s.senderLock) {
                        if (!s.bridgeWritable || !s.controlQueue.isEmpty() || s.activeUpStreams.isEmpty()) break;
                        st = (NoOneMuxEngine_j8) s.activeUpStreams.pollFirst();
                        if (st.upQueue.isEmpty()) { st.inActiveUp = false; continue; }
                        item = st.upQueue.pollFirst();
                        int len = 0;
                        if (item instanceof byte[]) len = ((byte[]) item).length;
                        else if (item instanceof ByteBuffer) len = ((ByteBuffer) item).remaining();
                        if (len > 0) {
                            st.upQueuedBytes = Math.max(0L, st.upQueuedBytes - len);
                            s.totalUpQueuedBytes = Math.max(0L, s.totalUpQueuedBytes - len);
                            if (st.readPaused && st.upQueuedBytes <= STREAM_UP_LOW && s.totalUpQueuedBytes <= SESSION_UP_LOW) {
                                wakeRead = true;
                            }
                        }
                        if (!st.upQueue.isEmpty()) s.activeUpStreams.addLast(st);
                        else st.inActiveUp = false;
                        hasMore = !s.controlQueue.isEmpty() || !s.activeUpStreams.isEmpty();
                    }
                    if (wakeRead) postSelectorCmd(s, CMD_RESUME_READ, st);
                    boolean ok;
                    boolean sliceContinues;
                    if (item == FIN_MARKER) {
                        sliceContinues = hasMore && batchBytes < BATCH_BYTE_CAP && (System.nanoTime() - startNs < BATCH_SLICE_NS);
                        ok = sealAndEmit(s, MODE_CLOSE, SESS_FLAG_RESPONSE | SESS_FLAG_FIN, st.streamId, new byte[0], null, coalesce ? coalesceBuf : null, !sliceContinues);
                    } else if (item instanceof ByteBuffer) {
                        ByteBuffer pooled = (ByteBuffer) item;
                        int plen = pooled.remaining();
                        batchBytes += plen;
                        sliceContinues = hasMore && batchBytes < BATCH_BYTE_CAP && (System.nanoTime() - startNs < BATCH_SLICE_NS);
                        byte[] gz = null;
                        if (s.peerStreamGzip && plen >= 1024) {
                            if (st.skipCompressLeft > 0) {
                                st.skipCompressLeft--;
                            } else {
                                gz = tryGzipFast(deflater, crc, pooled.array(), 9, plen);
                                if (gz != null) st.incompStreak = 0;
                                else if (++st.incompStreak >= 4) { st.incompStreak = 0; st.skipCompressLeft = 16; }
                            }
                        }
                        if (gz != null) {
                            releaseBuf(pooled);
                            ok = sealAndEmit(s, MODE_DATA, SESS_FLAG_RESPONSE | SESS_FLAG_GZIP, st.streamId, gz, null, coalesce ? coalesceBuf : null, !sliceContinues);
                        } else {
                            ok = sealAndEmit(s, MODE_DATA, SESS_FLAG_RESPONSE, st.streamId, null, pooled, coalesce ? coalesceBuf : null, !sliceContinues);
                        }
                    } else {
                        byte[] data = (byte[]) item;
                        batchBytes += data.length;
                        sliceContinues = hasMore && batchBytes < BATCH_BYTE_CAP && (System.nanoTime() - startNs < BATCH_SLICE_NS);
                        int dflags = SESS_FLAG_RESPONSE;
                        if (s.peerStreamGzip && data.length >= 1024) {
                            if (st.skipCompressLeft > 0) {
                                st.skipCompressLeft--;
                            } else {
                                byte[] gz = tryGzipFast(deflater, crc, data, 0, data.length);
                                if (gz != null) { data = gz; dflags |= SESS_FLAG_GZIP; st.incompStreak = 0; }
                                else if (++st.incompStreak >= 4) { st.incompStreak = 0; st.skipCompressLeft = 16; }
                            }
                        }
                        ok = sealAndEmit(s, MODE_DATA, dflags, st.streamId, data, null, coalesce ? coalesceBuf : null, !sliceContinues);
                    }
                    if (!ok) { closeSession(s); return; }
                    if (!coalesce) deferredFlush = sliceContinues;
                    if (!sliceContinues && !hasMore) break;
                    if (System.nanoTime() - startNs >= BATCH_SLICE_NS) break;
                }
                if (coalesce && coalesceBuf.size() > 0) {
                    if (!muxWrite(s, coalesceBuf.toByteArray(), true)) { closeSession(s); return; }
                    coalesceBuf.reset();
                } else if (deferredFlush) {
                    muxFlush(s);
                }
            }
        } catch (Throwable t) {
            closeSession(s);
        } finally {
            try { deflater.end(); } catch (Throwable ignored) {}
        }
    }

    private boolean sealAndEmit(NoOneMuxEngine_j8 s, int mode, int flags, long sid, byte[] plain,
                                ByteBuffer prefilledAt9, ByteArrayOutputStream coalesceBuf, boolean flushNow) {
        int plen = prefilledAt9 != null ? prefilledAt9.remaining() : (plain != null ? plain.length : 0);
        int totalLen = 25 + plen;
        byte[] nonce = new byte[12];
        computeNonce(s.e2cIv, s.e2cSeq++, nonce);
        if (s.negotiatedSuite == SUITE_AES_128_GCM) {
            ByteBuffer work = prefilledAt9 != null ? prefilledAt9 : rentBuf(totalLen);
            try {
                byte[] arr = work.array();
                arr[0] = (byte) (((mode & 15) << 4) | (flags & 15));
                writeBE32(arr, 1, (int) sid);
                writeBE32(arr, 5, plen);
                if (prefilledAt9 == null && plen > 0) System.arraycopy(plain, 0, arr, 9, plen);
                s.e2cCipher.init(Cipher.ENCRYPT_MODE, s.e2cEncSpec, new GCMParameterSpec(128, nonce));
                s.e2cCipher.updateAAD(arr, 0, 9);
                s.e2cCipher.doFinal(ByteBuffer.wrap(arr, 9, plen), ByteBuffer.wrap(arr, 9, plen + 16));
                if (coalesceBuf != null) {
                    if (coalesceBuf.size() > 0 && coalesceBuf.size() + totalLen > COALESCE_MAX_BYTES) {
                        if (!muxWrite(s, coalesceBuf.toByteArray(), true)) return false;
                        coalesceBuf.reset();
                    }
                    coalesceBuf.write(arr, 0, totalLen);
                    return true;
                }
                return muxWrite(s, Arrays.copyOf(arr, totalLen), flushNow);
            } catch (Throwable t) {
                return false;
            } finally {
                releaseBuf(work);
            }
        }
        try {
            byte[] wire = new byte[totalLen];
            wire[0] = (byte) (((mode & 15) << 4) | (flags & 15));
            writeBE32(wire, 1, (int) sid);
            writeBE32(wire, 5, plen);
            if (plen > 0) {
                byte[] iv = new byte[16];
                System.arraycopy(nonce, 0, iv, 0, 12);
                iv[15] = 1;
                s.e2cCipher.init(Cipher.ENCRYPT_MODE, s.e2cEncSpec, new IvParameterSpec(iv));
                if (prefilledAt9 != null) s.e2cCipher.doFinal(prefilledAt9.array(), 9, plen, wire, 9);
                else s.e2cCipher.doFinal(plain, 0, plen, wire, 9);
            }
            s.e2cMac.reset();
            s.e2cMac.update(nonce, 0, 12);
            s.e2cMac.update(wire, 0, 9 + plen);
            byte[] tag = s.e2cMac.doFinal();
            System.arraycopy(tag, 0, wire, 9 + plen, 16);
            if (coalesceBuf != null) {
                if (coalesceBuf.size() > 0 && coalesceBuf.size() + totalLen > COALESCE_MAX_BYTES) {
                    if (!muxWrite(s, coalesceBuf.toByteArray(), true)) return false;
                    coalesceBuf.reset();
                }
                coalesceBuf.write(wire, 0, totalLen);
                return true;
            }
            return muxWrite(s, wire, flushNow);
        } catch (Throwable t) {
            return false;
        } finally {
            if (prefilledAt9 != null) releaseBuf(prefilledAt9);
        }
    }

    private static boolean likelyCompressible(byte[] b, int off, int len) {
        if (len < 1024) return false;
        long s0 = 0L, s1 = 0L, s2 = 0L, s3 = 0L;
        int mid = off + ((len - 128) >>> 1);
        for (int i = 0; i < 256; i++) {
            int v = b[i < 128 ? off + i : mid + i - 128] & 255;
            long bit = 1L << (v & 63);
            int g = v >>> 6;
            if (g == 0) s0 |= bit;
            else if (g == 1) s1 |= bit;
            else if (g == 2) s2 |= bit;
            else s3 |= bit;
        }
        return Long.bitCount(s0) + Long.bitCount(s1) + Long.bitCount(s2) + Long.bitCount(s3) <= 136;
    }

    private static byte[] tryGzipFast(Deflater def, CRC32 crc, byte[] plain, int off, int len) {
        if (!likelyCompressible(plain, off, len)) return null;
        int maxWanted = (len * 85) / 100;
        if (maxWanted <= 18) return null;
        byte[] out = new byte[maxWanted];
        out[0] = 0x1f; out[1] = (byte) 0x8b; out[2] = 0x08; out[8] = 0x04; out[9] = (byte) 0xff;
        def.reset();
        def.setInput(plain, off, len);
        def.finish();
        int pos = 10;
        int maxDeflate = maxWanted - 8;
        while (!def.finished()) {
            if (pos >= maxDeflate) return null;
            int n = def.deflate(out, pos, maxDeflate - pos);
            if (n <= 0 && !def.finished()) return null;
            pos += n;
        }
        crc.reset();
        crc.update(plain, off, len);
        int c = (int) crc.getValue();
        out[pos++] = (byte) c; out[pos++] = (byte) (c >>> 8); out[pos++] = (byte) (c >>> 16); out[pos++] = (byte) (c >>> 24);
        out[pos++] = (byte) len; out[pos++] = (byte) (len >>> 8); out[pos++] = (byte) (len >>> 16); out[pos++] = (byte) (len >>> 24);
        return pos == out.length ? out : Arrays.copyOf(out, pos);
    }

    private static byte[] gunzipBounded(byte[] data, int maxOut, int[] errOut) {
        if (errOut != null) errOut[0] = ERR_PROTOCOL;
        try {
            GZIPInputStream gis = new GZIPInputStream(new ByteArrayInputStream(data));
            ByteArrayOutputStream out = new ByteArrayOutputStream(Math.min(Math.max(1024, data.length * 2), maxOut));
            byte[] buf = new byte[4096];
            int n, total = 0;
            while ((n = gis.read(buf)) >= 0) {
                total += n;
                if (total > maxOut) {
                    if (errOut != null) errOut[0] = ERR_WINDOW_VIOLATION;
                    gis.close();
                    return null;
                }
                out.write(buf, 0, n);
            }
            gis.close();
            return out.toByteArray();
        } catch (Throwable t) {
            return null;
        }
    }

    // ==================== Binary POLICY_SYNC & O(N) Bitmask Matcher ====================

    private static Object[] parsePolicySync(byte[] p) {
        if (p == null || p.length < 14) return null;
        int off = 0;
        int epoch = readBE16(p, off); off += 2;
        if (p.length - off < 2) return null;
        int allowV4Cnt = readBE16(p, off); off += 2;
        if (p.length - off < allowV4Cnt * 5) return null;
        int[] allowV4Nets = new int[allowV4Cnt], allowV4Masks = new int[allowV4Cnt];
        for (int i = 0; i < allowV4Cnt; i++) {
            int ip = readBE32(p, off); int pfx = p[off + 4] & 255; off += 5;
            if (pfx > 32) return null;
            int mask = pfx == 0 ? 0 : (pfx == 32 ? -1 : (~0 << (32 - pfx)));
            allowV4Masks[i] = mask; allowV4Nets[i] = ip & mask;
        }
        if (p.length - off < 2) return null;
        int denyV4Cnt = readBE16(p, off); off += 2;
        if (p.length - off < denyV4Cnt * 5) return null;
        int[] denyV4Nets = new int[denyV4Cnt], denyV4Masks = new int[denyV4Cnt];
        for (int i = 0; i < denyV4Cnt; i++) {
            int ip = readBE32(p, off); int pfx = p[off + 4] & 255; off += 5;
            if (pfx > 32) return null;
            int mask = pfx == 0 ? 0 : (pfx == 32 ? -1 : (~0 << (32 - pfx)));
            denyV4Masks[i] = mask; denyV4Nets[i] = ip & mask;
        }
        if (p.length - off < 2) return null;
        int allowV6Cnt = readBE16(p, off); off += 2;
        if (p.length - off < allowV6Cnt * 17) return null;
        long[] allowV6HiNet = new long[allowV6Cnt], allowV6LoNet = new long[allowV6Cnt];
        long[] allowV6HiMask = new long[allowV6Cnt], allowV6LoMask = new long[allowV6Cnt];
        for (int i = 0; i < allowV6Cnt; i++) {
            long hi = readBE64(p, off), lo = readBE64(p, off + 8); int pfx = p[off + 16] & 255; off += 17;
            if (pfx > 128) return null;
            long hm = pfx == 0 ? 0L : (pfx >= 64 ? -1L : (~0L << (64 - pfx)));
            long lm = pfx <= 64 ? 0L : (pfx == 128 ? -1L : (~0L << (128 - pfx)));
            allowV6HiMask[i] = hm; allowV6LoMask[i] = lm; allowV6HiNet[i] = hi & hm; allowV6LoNet[i] = lo & lm;
        }
        if (p.length - off < 2) return null;
        int denyV6Cnt = readBE16(p, off); off += 2;
        if (p.length - off < denyV6Cnt * 17) return null;
        long[] denyV6HiNet = new long[denyV6Cnt], denyV6LoNet = new long[denyV6Cnt];
        long[] denyV6HiMask = new long[denyV6Cnt], denyV6LoMask = new long[denyV6Cnt];
        for (int i = 0; i < denyV6Cnt; i++) {
            long hi = readBE64(p, off), lo = readBE64(p, off + 8); int pfx = p[off + 16] & 255; off += 17;
            if (pfx > 128) return null;
            long hm = pfx == 0 ? 0L : (pfx >= 64 ? -1L : (~0L << (64 - pfx)));
            long lm = pfx <= 64 ? 0L : (pfx == 128 ? -1L : (~0L << (128 - pfx)));
            denyV6HiMask[i] = hm; denyV6LoMask[i] = lm; denyV6HiNet[i] = hi & hm; denyV6LoNet[i] = lo & lm;
        }
        if (p.length - off < 2) return null;
        int allowPortCnt = readBE16(p, off); off += 2;
        if (p.length - off < allowPortCnt * 4) return null;
        int[] allowPortMin = new int[allowPortCnt], allowPortMax = new int[allowPortCnt];
        for (int i = 0; i < allowPortCnt; i++) {
            allowPortMin[i] = readBE16(p, off); allowPortMax[i] = readBE16(p, off + 2); off += 4;
        }
        if (p.length - off < 2) return null;
        int denyPortCnt = readBE16(p, off); off += 2;
        if (p.length - off < denyPortCnt * 4) return null;
        int[] denyPortMin = new int[denyPortCnt], denyPortMax = new int[denyPortCnt];
        for (int i = 0; i < denyPortCnt; i++) {
            denyPortMin[i] = readBE16(p, off); denyPortMax[i] = readBE16(p, off + 2); off += 4;
        }
        int policyFlags = 0;
        if (off < p.length) {
            policyFlags = p[off] & 255;
            off++;
        }
        Object[] scopedRules = null;
        if ((policyFlags & 0x04) != 0) {
            if (p.length - off < 2) return null;
            int scopedCnt = readBE16(p, off); off += 2;
            scopedRules = new Object[scopedCnt];
            for (int i = 0; i < scopedCnt; i++) {
                if (off >= p.length) return null;
                int hdr = p[off++] & 255;
                int actionAllow = hdr & 1;
                int kind = (hdr >>> 1) & 7;
                int[] scopedV4 = null;
                long[] scopedV6 = null;
                String scopedDomain = null;
                if (kind == 1) {
                    if (p.length - off < 5) return null;
                    int ip = readBE32(p, off); int pfx = p[off + 4] & 255; off += 5;
                    if (pfx > 32) return null;
                    int mask = pfx == 0 ? 0 : (pfx == 32 ? -1 : (~0 << (32 - pfx)));
                    scopedV4 = new int[]{ip & mask, mask};
                } else if (kind == 2) {
                    if (p.length - off < 17) return null;
                    long hi = readBE64(p, off), lo = readBE64(p, off + 8); int pfx = p[off + 16] & 255; off += 17;
                    if (pfx > 128) return null;
                    long hm = pfx == 0 ? 0L : (pfx >= 64 ? -1L : (~0L << (64 - pfx)));
                    long lm = pfx <= 64 ? 0L : (pfx == 128 ? -1L : (~0L << (128 - pfx)));
                    scopedV6 = new long[]{hi & hm, lo & lm, hm, lm};
                } else if (kind == 3 || kind == 4) {
                    if (off >= p.length) return null;
                    int slen = p[off++] & 255;
                    if (slen < 1 || slen > 253 || p.length - off < slen) return null;
                    char[] chars = new char[slen];
                    for (int j = 0; j < slen; j++) {
                        int c = p[off + j] & 255;
                        if (c <= 0x20 || c >= 0x7F) return null;
                        if (c >= 'A' && c <= 'Z') c += 32;
                        chars[j] = (char) c;
                    }
                    scopedDomain = new String(chars);
                    off += slen;
                } else if (kind != 0) {
                    return null;
                }
                if (p.length - off < 2) return null;
                int portCnt = readBE16(p, off); off += 2;
                if (p.length - off < portCnt * 4) return null;
                int[] portMin = new int[portCnt], portMax = new int[portCnt];
                for (int j = 0; j < portCnt; j++) {
                    portMin[j] = readBE16(p, off); portMax[j] = readBE16(p, off + 2); off += 4;
                    if (portMin[j] > portMax[j]) return null;
                }
                scopedRules[i] = new Object[]{
                    Integer.valueOf(actionAllow), Integer.valueOf(kind), scopedV4, scopedV6,
                    scopedDomain, portMin, portMax
                };
            }
        }
        if (off != p.length) return null;
        return new Object[]{
            Integer.valueOf(epoch), allowV4Nets, allowV4Masks, denyV4Nets, denyV4Masks,
            allowV6HiNet, allowV6LoNet, allowV6HiMask, allowV6LoMask,
            denyV6HiNet, denyV6LoNet, denyV6HiMask, denyV6LoMask,
            allowPortMin, allowPortMax, denyPortMin, denyPortMax, Integer.valueOf(policyFlags), scopedRules
        };
    }

    private static boolean checkPolicyAllowed(Object[] snap, String targetHost, byte[] rawIp, int port) {
        if (snap == null) return true;
        int[] allowPortMin = (int[]) snap[13], allowPortMax = (int[]) snap[14];
        int[] denyPortMin = (int[]) snap[15], denyPortMax = (int[]) snap[16];
        int policyFlags = ((Integer) snap[17]).intValue();
        Object[] scopedRules = snap.length > 18 ? (Object[]) snap[18] : null;
        if (scopedRules != null || (policyFlags & 0x04) != 0) {
            return checkScopedPolicyAllowed(scopedRules, policyFlags, targetHost, rawIp, port);
        }
        for (int i = 0; i < denyPortMin.length; i++) {
            if (port >= denyPortMin[i] && port <= denyPortMax[i]) return false;
        }
        if (allowPortMin.length > 0 || (policyFlags & 0x02) != 0) {
            boolean portOk = false;
            for (int i = 0; i < allowPortMin.length; i++) {
                if (port >= allowPortMin[i] && port <= allowPortMax[i]) { portOk = true; break; }
            }
            if (!portOk) return false;
        }
        boolean hasV4 = false, hasV6 = false;
        int ip4 = 0;
        long hi = 0L, lo = 0L;
        if (rawIp.length == 4) {
            hasV4 = true; ip4 = readBE32(rawIp, 0);
            hasV6 = true; hi = 0L; lo = 0x0000ffff00000000L | (ip4 & 0xffffffffL);
        } else if (rawIp.length == 16) {
            hasV6 = true; hi = readBE64(rawIp, 0); lo = readBE64(rawIp, 8);
            if (hi == 0L && (lo >>> 32) == 0x0000ffffL) { hasV4 = true; ip4 = (int) lo; }
        }
        int[] denyV4Nets = (int[]) snap[3], denyV4Masks = (int[]) snap[4];
        if (hasV4 && matchV4(denyV4Nets, denyV4Masks, ip4)) return false;
        long[] denyV6HiNet = (long[]) snap[9], denyV6LoNet = (long[]) snap[10];
        long[] denyV6HiMask = (long[]) snap[11], denyV6LoMask = (long[]) snap[12];
        if (hasV6 && matchV6(denyV6HiNet, denyV6LoNet, denyV6HiMask, denyV6LoMask, hi, lo)) return false;

        int[] allowV4Nets = (int[]) snap[1], allowV4Masks = (int[]) snap[2];
        long[] allowV6HiNet = (long[]) snap[5], allowV6LoNet = (long[]) snap[6];
        long[] allowV6HiMask = (long[]) snap[7], allowV6LoMask = (long[]) snap[8];
        if (allowV4Nets.length > 0 || allowV6HiNet.length > 0 || (policyFlags & 0x01) != 0) {
            boolean ok = (hasV4 && matchV4(allowV4Nets, allowV4Masks, ip4))
                    || (hasV6 && matchV6(allowV6HiNet, allowV6LoNet, allowV6HiMask, allowV6LoMask, hi, lo));
            if (!ok) return false;
        }
        return true;
    }

    private static boolean checkScopedPolicyAllowed(Object[] rules, int policyFlags, String targetHost, byte[] rawIp, int port) {
        boolean hasV4 = false, hasV6 = false;
        int ip4 = 0;
        long hi = 0L, lo = 0L;
        if (rawIp != null) {
            if (rawIp.length == 4) {
                hasV4 = true; ip4 = readBE32(rawIp, 0);
                hasV6 = true; hi = 0L; lo = 0x0000ffff00000000L | (ip4 & 0xffffffffL);
            } else if (rawIp.length == 16) {
                hasV6 = true; hi = readBE64(rawIp, 0); lo = readBE64(rawIp, 8);
                if (hi == 0L && (lo >>> 32) == 0x0000ffffL) { hasV4 = true; ip4 = (int) lo; }
            }
        }
        String hostLower = "";
        if (targetHost != null) {
            String trimmed = targetHost.trim();
            if (trimmed.length() > 0 && parseIPLiteral(trimmed) == null) {
                if (trimmed.endsWith(".")) trimmed = trimmed.substring(0, trimmed.length() - 1);
                char[] hc = new char[trimmed.length()];
                for (int i = 0; i < trimmed.length(); i++) {
                    char c = trimmed.charAt(i);
                    if (c >= 'A' && c <= 'Z') c = (char) (c + 32);
                    hc[i] = c;
                }
                hostLower = new String(hc);
            }
        }
        int count = rules == null ? 0 : rules.length;
        for (int i = 0; i < count; i++) {
            Object[] rule = (Object[]) rules[i];
            if (((Integer) rule[0]).intValue() == 0
                    && matchScopedRule(rule, hostLower, hasV4, ip4, hasV6, hi, lo, port)) return false;
        }
        if ((policyFlags & 0x08) == 0) return true;
        boolean hasTargetAllow = false, hasPortOnlyAllow = false;
        boolean targetAllowMatched = false, portOnlyAllowMatched = false;
        for (int i = 0; i < count; i++) {
            Object[] rule = (Object[]) rules[i];
            if (((Integer) rule[0]).intValue() == 0) continue;
            int kind = ((Integer) rule[1]).intValue();
            if (kind == 0) {
                hasPortOnlyAllow = true;
                if (matchScopedRule(rule, hostLower, hasV4, ip4, hasV6, hi, lo, port)) portOnlyAllowMatched = true;
                continue;
            }
            hasTargetAllow = true;
            if (matchScopedRule(rule, hostLower, hasV4, ip4, hasV6, hi, lo, port)) targetAllowMatched = true;
        }
        if (hasTargetAllow && !targetAllowMatched) return false;
        if (hasPortOnlyAllow && !portOnlyAllowMatched) return false;
        if (!hasTargetAllow && !hasPortOnlyAllow) return false;
        return true;
    }

    private static boolean matchScopedRule(Object[] rule, String hostLower, boolean hasV4, int ip4, boolean hasV6, long hi, long lo, int port) {
        int[] portMin = (int[]) rule[5], portMax = (int[]) rule[6];
        if (portMin.length > 0) {
            boolean portOk = false;
            for (int i = 0; i < portMin.length; i++) {
                if (port >= portMin[i] && port <= portMax[i]) { portOk = true; break; }
            }
            if (!portOk) return false;
        }
        int kind = ((Integer) rule[1]).intValue();
        if (kind == 0) return true;
        if (kind == 1) {
            if (!hasV4) return false;
            int[] v4 = (int[]) rule[2];
            return (ip4 & v4[1]) == v4[0];
        }
        if (kind == 2) {
            if (!hasV6) return false;
            long[] v6 = (long[]) rule[3];
            return (hi & v6[2]) == v6[0] && (lo & v6[3]) == v6[1];
        }
        if (kind == 3) {
            String domain = (String) rule[4];
            return hostLower.length() > 0 && hostLower.equals(domain);
        }
        if (kind == 4) {
            String domain = (String) rule[4];
            return hostLower.length() > 0 && (hostLower.equals(domain) || hostLower.endsWith("." + domain));
        }
        return false;
    }

    private static boolean matchV4(int[] nets, int[] masks, int ip) {
        for (int i = 0; i < nets.length; i++) if ((ip & masks[i]) == nets[i]) return true;
        return false;
    }

    private static boolean matchV6(long[] hiNets, long[] loNets, long[] hiMasks, long[] loMasks, long hi, long lo) {
        for (int i = 0; i < hiNets.length; i++) {
            if ((hi & hiMasks[i]) == hiNets[i] && (lo & loMasks[i]) == loNets[i]) return true;
        }
        return false;
    }

    // ==================== Generic / Plugin Stream Support ====================

    private String[] validateUpload(NoOneMuxEngine_j8 st) {
        Map args = st.genericArgs;
        String rawPath = stringValue(args.get("path"));
        if (rawPath.length() == 0) return new String[]{"invalid_argument", "path is required"};
        File dest = new File(rawPath).getAbsoluteFile();
        if (!isAllowed(dest, allowedRootsValue(args.get("allowed_roots")))) return new String[]{"permission_denied", "path outside allowed_roots"};
        boolean overwrite = boolValue(args.get("overwrite"), false);
        st.uploadOverwrite = overwrite;
        if (dest.isDirectory()) return new String[]{"write_failed", "destination is a directory"};
        if (dest.exists() && !overwrite) return new String[]{"already_exists", "destination exists"};
        File parent = dest.getParentFile();
        if (parent != null && !parent.isDirectory()) return new String[]{"path_not_found", "parent directory missing"};
        return null;
    }

    private void startPluginStream(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, Object plugin) {
        try {
            st.isPluginStream = true;
            st.pluginInstance = plugin;
            NoOneMuxEngine_j8 runner = new NoOneMuxEngine_j8(this, s, ROLE_PLUGIN);
            runner.pluginInstance = plugin;
            runner.genericTarget = st.genericTarget;
            runner.genericArgs = st.genericArgs;
            runner.fileHandle = st;
            Thread worker = new Thread(runner, "nio-mux-worker-" + st.streamId);
            worker.setDaemon(true);
            worker.start();
        } catch (Throwable t) {
            abortStreamLocal(s, st, true, ERR_RESOURCE_EXHAUSTED, describeThrowable(t));
        }
    }

    private void runPluginStream() {
        NoOneMuxEngine_j8 st = (NoOneMuxEngine_j8) fileHandle;
        if (st == null) return;
        boolean ok = false;
        String failure = "plugin stream rejected request";
        try { ok = pluginInstance.equals(new Object[]{"stream", genericTarget, genericArgs, st}); }
        catch (Throwable t) { failure = describeThrowable(t); }
        if (!ok) {
            if (!st.streamClosed && !session.sessionClosed) engine.abortStreamLocal(session, st, true, ERR_IO_FAILED, failure);
            return;
        }
        if (!st.streamClosed) { engine.enqueueStreamFin(session, st); engine.removeStream(session, st.streamId, false); }
    }

    private boolean streamSinkCall(Object[] ctx) {
        if (!(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("read".equals(action) && ctx.length >= 3 && ctx[1] instanceof byte[][]) {
            int limit = ctx[2] instanceof Number ? ((Number) ctx[2]).intValue() : session.maxChunkBytes;
            return pluginRead((byte[][]) ctx[1], Math.max(1, Math.min(262144, limit)));
        }
        if (("write".equals(action) || "data".equals(action) || "stdout".equals(action) || "stderr".equals(action)) && ctx.length >= 2) {
            return ctx[1] instanceof byte[] && pluginWrite((byte[]) ctx[1]);
        }
        if ("end".equals(action) || "fin".equals(action)) {
            if (!streamClosed) { engine.enqueueStreamFin(session, this); engine.removeStream(session, streamId, false); }
            return true;
        }
        return false;
    }

    private boolean pluginRead(byte[][] holder, int limit) {
        byte[] result = null;
        synchronized (this) {
            while (result == null) {
                if (!downQueue.isEmpty()) {
                    byte[] first = (byte[]) downQueue.peekFirst();
                    int count = Math.min(limit, first.length - downOffset);
                    result = Arrays.copyOfRange(first, downOffset, downOffset + count);
                    downOffset += count;
                    if (downOffset == first.length) { downQueue.pollFirst(); downOffset = 0; }
                    recvInFlight = Math.max(0L, recvInFlight - count);
                    break;
                }
                if (remoteFin) { result = new byte[0]; break; }
                if (streamClosed || session.sessionClosed) return false;
                try { wait(); } catch (InterruptedException e) { return false; }
            }
        }
        holder[0] = result;
        if (result.length == 0) return true;
        int credit = 0;
        synchronized (this) {
            unackedRecvBytes += result.length;
            long thresh = recvWindow > DEFAULT_INITIAL_WINDOW ? UPLOAD_WINDOW_THRESHOLD : 1L;
            if (unackedRecvBytes >= thresh) { credit = unackedRecvBytes; unackedRecvBytes = 0; }
        }
        if (credit > 0) {
            byte[] win = new byte[4];
            writeBE32(win, 0, credit);
            engine.enqueueControl(session, MODE_WINDOW, SESS_FLAG_RESPONSE, streamId, win);
        }
        return true;
    }

    private boolean pluginWrite(byte[] data) {
        int off = 0, maxChunk = session.maxChunkBytes;
        while (off < data.length) {
            int count;
            synchronized (this) {
                while (sendWindow <= 0L) {
                    if (streamClosed || session.sessionClosed) return false;
                    try { wait(); } catch (InterruptedException e) { return false; }
                }
                if (streamClosed || session.sessionClosed) return false;
                count = (int) Math.min(Math.min((long) maxChunk, (long) (data.length - off)), sendWindow);
                sendWindow -= count;
            }
            byte[] chunk = (off == 0 && count == data.length) ? data : Arrays.copyOfRange(data, off, off + count);
            engine.enqueueStreamData(session, this, chunk);
            off += count;
        }
        return true;
    }

    private void streamDownload(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        synchronized (st) {
            if (st.downloadActiveThread != null) return;
            st.downloadActiveThread = Thread.currentThread();
        }
        try {
            File file = new File(stringValue(st.genericArgs.get("path")));
            if (!isAllowed(file, allowedRootsValue(st.genericArgs.get("allowed_roots"))) || !file.isFile()) {
                abortStreamLocal(s, st, true, ERR_IO_FAILED, "file not readable");
                return;
            }
            if (st.fileOffset < 0L) st.fileOffset = Math.max(0L, longValue(st.genericArgs.get("offset"), 0L));
            int maxChunk = s.maxChunkBytes;
            while (true) {
                synchronized (st) { if (st.remoteFin || st.streamClosed || st.sendWindow <= 0L) return; }
                if (st.pendingFileChunk == null || st.pendingFileAt >= st.pendingFileChunk.length) {
                    if (st.fileEof) { enqueueStreamFin(s, st); removeStream(s, st.streamId, false); return; }
                    RandomAccessFile raf = (RandomAccessFile) st.fileHandle;
                    if (raf == null) { raf = new RandomAccessFile(file, "r"); raf.seek(st.fileOffset); st.fileHandle = raf; }
                    byte[] buf = new byte[maxChunk];
                    int count = raf.read(buf);
                    if (count < 0) { st.fileEof = true; st.pendingFileChunk = null; continue; }
                    st.pendingFileChunk = count == buf.length ? buf : Arrays.copyOf(buf, count);
                    st.fileEof = count < maxChunk;
                    st.pendingFileAt = 0;
                }
                byte[] chunk;
                synchronized (st) {
                    int n = (int) Math.min((long) (st.pendingFileChunk.length - st.pendingFileAt), st.sendWindow);
                    if (n <= 0) return;
                    chunk = (st.pendingFileAt == 0 && n == st.pendingFileChunk.length) ? st.pendingFileChunk : Arrays.copyOfRange(st.pendingFileChunk, st.pendingFileAt, st.pendingFileAt + n);
                    st.sendWindow -= n; st.fileOffset += n; st.pendingFileAt += n;
                    if (st.pendingFileAt == st.pendingFileChunk.length) st.pendingFileChunk = null;
                }
                enqueueStreamData(s, st, chunk);
            }
        } catch (Throwable t) {
            abortStreamLocal(s, st, true, ERR_IO_FAILED, describeThrowable(t));
        } finally {
            synchronized (st) { st.downloadActiveThread = null; }
        }
    }

    private void expandUploadWindow(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        int delta;
        synchronized (st) {
            if (st.recvWindow >= UPLOAD_RECEIVE_WINDOW) return;
            delta = UPLOAD_RECEIVE_WINDOW - (int) st.recvWindow;
            st.recvWindow = UPLOAD_RECEIVE_WINDOW;
        }
        byte[] ack = new byte[4];
        writeBE32(ack, 0, delta);
        enqueueControl(s, MODE_WINDOW, SESS_FLAG_RESPONSE, st.streamId, ack);
    }

    private void streamUpload(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        File file = new File(stringValue(st.genericArgs.get("path"))).getAbsoluteFile();
        try {
            if (!st.remoteFin) {
                int credit = 0;
                synchronized (st) {
                    long thresh = st.recvWindow > DEFAULT_INITIAL_WINDOW ? UPLOAD_WINDOW_THRESHOLD : 1L;
                    if (st.recvInFlight >= thresh) { credit = (int) st.recvInFlight; st.recvInFlight = 0L; }
                }
                if (credit > 0) {
                    byte[] ack = new byte[4]; writeBE32(ack, 0, credit);
                    enqueueControl(s, MODE_WINDOW, SESS_FLAG_RESPONSE, st.streamId, ack);
                }
                return;
            }
            if (st.fileHandle instanceof FileOutputStream) {
                ((FileOutputStream) st.fileHandle).flush(); ((FileOutputStream) st.fileHandle).close(); st.fileHandle = null;
            }
            File tmp = st.uploadTempFile;
            if (tmp == null) {
                if (file.exists() && !st.uploadOverwrite) { abortStreamLocal(s, st, true, ERR_IO_FAILED, "destination exists"); return; }
                tmp = File.createTempFile(".upl-", ".tmp", file.getParentFile());
                st.uploadDigest = newSha256();
            }
            if (file.exists() && !st.uploadOverwrite) { tmp.delete(); abortStreamLocal(s, st, true, ERR_IO_FAILED, "destination exists"); return; }
            if (file.exists() && (!file.isFile() || !file.delete())) { tmp.delete(); abortStreamLocal(s, st, true, ERR_IO_FAILED, "cannot replace destination"); return; }
            if (!tmp.renameTo(file)) { tmp.delete(); abortStreamLocal(s, st, true, ERR_IO_FAILED, "cannot commit destination"); return; }
            st.uploadTempFile = null;
            Map res = new LinkedHashMap();
            res.put("status", "ok");
            res.put("size", Long.valueOf(st.uploadTotalBytes));
            res.put("sha256", hexEncode(st.uploadDigest.digest(), 0, 32));
            byte[] encoded = coreEncodeNTLV(res);
            if (encoded != null) enqueueStreamData(s, st, encoded);
            enqueueStreamFin(s, st);
            removeStream(s, st.streamId, false);
        } catch (Throwable t) {
            abortStreamLocal(s, st, true, ERR_IO_FAILED, describeThrowable(t));
        }
    }

    // ==================== Cleanup, Reset & Helpers ====================

    private void abortStreamLocal(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st, boolean sendReset, int code, String msg) {
        if (st == null) return;
        boolean first;
        synchronized (st) {
            first = !st.streamClosed;
            st.streamClosed = true;
            st.downQueue.clear();
            st.notifyAll();
        }
        if (first && sendReset) sendResetRaw(s, st.streamId, code, msg);
        removeStream(s, st.streamId, true);
        if (st.isTunnel) postSelectorCmd(s, CMD_CLOSE, st);
    }

    private void sendResetRaw(NoOneMuxEngine_j8 s, long sid, int code, String msg) {
        byte[] mb = msg != null ? msg.getBytes(StandardCharsets.UTF_8) : new byte[0];
        if (mb.length > MAX_RESET_MSG) {
            byte[] suffix = (" (truncated from " + mb.length + "B)").getBytes(StandardCharsets.UTF_8);
            int keep = Math.max(0, MAX_RESET_MSG - suffix.length);
            byte[] out = new byte[keep + suffix.length];
            System.arraycopy(mb, 0, out, 0, keep);
            System.arraycopy(suffix, 0, out, keep, suffix.length);
            mb = out;
        }
        byte[] payload = new byte[2 + mb.length];
        writeBE16(payload, 0, code);
        if (mb.length > 0) System.arraycopy(mb, 0, payload, 2, mb.length);
        enqueueControl(s, MODE_RESET, SESS_FLAG_RESPONSE | SESS_FLAG_ERROR, sid, payload);
    }

    private NoOneMuxEngine_j8 getStream(NoOneMuxEngine_j8 s, long sid) {
        synchronized (s.streams) { return (NoOneMuxEngine_j8) s.streams.get(Long.valueOf(sid)); }
    }

    private void releaseConnectSlot(NoOneMuxEngine_j8 s, NoOneMuxEngine_j8 st) {
        synchronized (s.streams) {
            if (st.countConnectSlot) { st.countConnectSlot = false; if (s.activeConnectCount > 0) s.activeConnectCount--; }
        }
    }

    private boolean tryReserveSessionRecvBuf(NoOneMuxEngine_j8 s, long delta) {
        synchronized (s.streams) {
            if (s.sessionAllocatedRecvBuf + delta > s.sessionBufferBytes) return false;
            s.sessionAllocatedRecvBuf += delta;
            return true;
        }
    }

    private void removeStream(NoOneMuxEngine_j8 s, long sid, boolean purgeUpQueue) {
        NoOneMuxEngine_j8 st;
        synchronized (s.streams) {
            st = (NoOneMuxEngine_j8) s.streams.remove(Long.valueOf(sid));
            if (st != null && st.isTunnel) {
                if (s.tunnelStreamCount > 0) s.tunnelStreamCount--;
                if (st.countConnectSlot) { st.countConnectSlot = false; if (s.activeConnectCount > 0) s.activeConnectCount--; }
                s.sessionAllocatedRecvBuf = Math.max(0L, s.sessionAllocatedRecvBuf - st.recvWindow);
            }
        }
        if (st != null) {
            synchronized (st) { st.streamClosed = true; st.notifyAll(); }
            if (purgeUpQueue) {
                synchronized (s.senderLock) {
                    if (st.upQueuedBytes > 0L) {
                        s.totalUpQueuedBytes = Math.max(0L, s.totalUpQueuedBytes - st.upQueuedBytes);
                        st.upQueuedBytes = 0L;
                    }
                    drainAndReleaseUpQueueLocked(st);
                }
            }
            cleanupFiles(st);
        }
    }

    private static void cleanupFiles(NoOneMuxEngine_j8 st) {
        if (st.fileHandle instanceof FileOutputStream) try { ((FileOutputStream) st.fileHandle).close(); } catch (Throwable ignored) {}
        else if (st.fileHandle instanceof RandomAccessFile) try { ((RandomAccessFile) st.fileHandle).close(); } catch (Throwable ignored) {}
        st.fileHandle = null;
        if (st.uploadTempFile != null) { try { st.uploadTempFile.delete(); } catch (Throwable ignored) {} st.uploadTempFile = null; }
        st.uploadDigest = null;
    }

    private boolean muxClose(Object[] ctx) {
        if (ctx.length < 2 || !(ctx[1] instanceof String)) return false;
        NoOneMuxEngine_j8 s;
        synchronized (engineLock) { s = (NoOneMuxEngine_j8) sessions.get(ctx[1]); }
        if (s == null) return false;
        closeSession(s);
        return true;
    }

    private void closeAllSessions() {
        List all;
        synchronized (engineLock) {
            all = new ArrayList(sessions.values());
            sessions.clear();
            duplexChannels.clear();
        }
        for (int i = 0; i < all.size(); i++) closeSession((NoOneMuxEngine_j8) all.get(i));
    }

    private void closeSession(NoOneMuxEngine_j8 s) {
        if (s == null) return;
        synchronized (engineLock) {
            if (s.sessionId != null) sessions.remove(s.sessionId);
            if (s.duplexChannelHex != null) duplexChannels.remove(s.duplexChannelHex);
        }
        if (s.sessionClosed) return;
        s.sessionClosed = true;
        List closing;
        synchronized (s.streams) {
            closing = new ArrayList(s.streams.values());
            s.streams.clear();
            s.tunnelStreamCount = 0;
            s.activeConnectCount = 0;
            s.sessionAllocatedRecvBuf = 0L;
        }
        for (int i = 0; i < closing.size(); i++) {
            NoOneMuxEngine_j8 st = (NoOneMuxEngine_j8) closing.get(i);
            synchronized (st) { st.streamClosed = true; st.notifyAll(); }
            synchronized (s.senderLock) { drainAndReleaseUpQueueLocked(st); }
            cleanupFiles(st);
        }
        synchronized (s.senderLock) {
            s.controlQueue.clear();
            s.activeUpStreams.clear();
            s.totalUpQueuedBytes = 0L;
            s.senderLock.notifyAll();
        }
        synchronized (s.dnsLock) { s.dnsQueue.clear(); s.dnsLock.notifyAll(); }
        Selector sel = s.selector;
        if (sel != null) try { sel.wakeup(); } catch (Throwable ignored) {}
        try {
            if (!s.writer.equals(new Object[]{"mux_eof"})) s.writer.equals(new Object[]{"mux_eof", s.sessionId});
        } catch (Throwable ignored) {}
    }

    private boolean muxWrite(NoOneMuxEngine_j8 s, byte[] wire) {
        return muxWrite(s, wire, true);
    }

    private boolean muxWrite(NoOneMuxEngine_j8 s, byte[] wire, boolean flushNow) {
        try {
            if (s.writer.equals(new Object[]{"mux_write", wire, s.sessionId, Boolean.valueOf(flushNow)})) return true;
            if (s.writer.equals(new Object[]{"mux_write", wire, s.sessionId})) return true;
            return s.writer.equals(new Object[]{"mux_write", wire});
        } catch (Throwable t) {
            return false;
        }
    }

    private void muxFlush(NoOneMuxEngine_j8 s) {
        try {
            s.writer.equals(new Object[]{"mux_flush", s.sessionId});
        } catch (Throwable ignored) {}
    }

    private byte[] coreNonce(int now) {
        Object[] out = new Object[1];
        return (core != null && core.equals(new Object[]{"_nonce", Integer.valueOf(now), out})) ? (byte[]) out[0] : null;
    }

    private Map coreDecodeMap(byte[] raw) {
        Object[] out = new Object[1];
        return (core != null && core.equals(new Object[]{"_decode_ntlv", raw, out}) && out[0] instanceof Map) ? (Map) out[0] : null;
    }

    private byte[] coreEncodeNTLV(Map map) {
        Object[] out = new Object[1];
        return (core != null && core.equals(new Object[]{"_encode_ntlv", map, out})) ? (byte[]) out[0] : null;
    }

    private Object coreStreamPlugin(String target) {
        String id = null;
        if ("fs.download".equals(target) || "fs.upload".equals(target) || "log.tail".equals(target)) id = "fs.manager";
        else if ("cmd.exec".equals(target)) id = "cmd.exec";
        Object[] out = new Object[1];
        return (id != null && core != null && core.equals(new Object[]{"_get_cached_plugin", id, out})) ? out[0] : null;
    }

    private boolean isAllowed(File file, Object allowedRoots) {
        if (allowedRoots == null) return true;
        return core != null && core.equals(new Object[]{"_is_allowed_file", file, allowedRootsValue(allowedRoots)});
    }

    private static String validateHostAscii(byte[] b, int off, int len) {
        char[] out = new char[len];
        for (int i = 0; i < len; i++) {
            int c = b[off + i] & 255;
            if (c <= 0x20 || c >= 0x7F || c == '/' || c == '@' || c == '[' || c == ']' || c == '%') return null;
            out[i] = (char) c;
        }
        return new String(out);
    }

    private static byte[] parseIPLiteral(String host) {
        return host.indexOf(':') >= 0 ? parseIPv6Literal(host) : parseIPv4Literal(host);
    }

    private static byte[] parseIPv4Literal(String s) {
        byte[] out = new byte[4];
        int part = 0, val = 0, digits = 0;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c >= '0' && c <= '9') {
                val = val * 10 + (c - '0');
                if (val > 255 || ++digits > 3) return null;
            } else if (c == '.') {
                if (digits == 0 || part >= 3) return null;
                out[part++] = (byte) val; val = 0; digits = 0;
            } else return null;
        }
        if (digits == 0 || part != 3) return null;
        out[3] = (byte) val;
        return out;
    }

    private static byte[] parseIPv6Literal(String s) {
        int doubleColon = s.indexOf("::");
        if (doubleColon >= 0 && s.indexOf("::", doubleColon + 2) >= 0) return null;
        int[] head = new int[8], tail = new int[8];
        int headCnt = 0, tailCnt = 0;
        boolean inTail = false;
        int i = 0, n = s.length();
        if (doubleColon == 0) { inTail = true; i = 2; }
        while (i < n) {
            int nextColon = s.indexOf(':', i);
            int end = nextColon < 0 ? n : nextColon;
            String seg = s.substring(i, end);
            if (seg.indexOf('.') >= 0) {
                if (nextColon >= 0) return null;
                byte[] v4 = parseIPv4Literal(seg);
                if (v4 == null) return null;
                int g1 = ((v4[0] & 255) << 8) | (v4[1] & 255);
                int g2 = ((v4[2] & 255) << 8) | (v4[3] & 255);
                if (inTail) { if (tailCnt + 2 > 8) return null; tail[tailCnt++] = g1; tail[tailCnt++] = g2; }
                else { if (headCnt + 2 > 8) return null; head[headCnt++] = g1; head[headCnt++] = g2; }
                break;
            }
            if (seg.length() == 0 || seg.length() > 4) return null;
            int val = 0;
            for (int k = 0; k < seg.length(); k++) {
                int d = Character.digit(seg.charAt(k), 16);
                if (d < 0) return null;
                val = (val << 4) | d;
            }
            if (inTail) { if (tailCnt >= 8) return null; tail[tailCnt++] = val; }
            else { if (headCnt >= 8) return null; head[headCnt++] = val; }
            if (nextColon < 0) break;
            i = nextColon + 1;
            if (i < n && s.charAt(i) == ':') { if (inTail) return null; inTail = true; i++; }
            else if (i == n) return null;
        }
        int total = headCnt + tailCnt;
        if (doubleColon >= 0 ? total > 7 : total != 8) return null;
        byte[] out = new byte[16];
        for (int k = 0; k < headCnt; k++) writeBE16(out, k * 2, head[k]);
        int tailStart = 8 - tailCnt;
        for (int k = 0; k < tailCnt; k++) writeBE16(out, (tailStart + k) * 2, tail[k]);
        return out;
    }

    private static int mapConnectError(Throwable t) {
        String m = t.getMessage() != null ? t.getMessage().toLowerCase(Locale.ENGLISH) : "";
        if (m.indexOf("refused") >= 0) return ERR_CONNECT_REFUSED;
        if (m.indexOf("network is unreachable") >= 0 || m.indexOf("netunreach") >= 0) return ERR_NET_UNREACH;
        if (m.indexOf("no route to host") >= 0 || m.indexOf("host is unreachable") >= 0) return ERR_HOST_UNREACH;
        if (m.indexOf("timed out") >= 0 || m.indexOf("timeout") >= 0) return ERR_CONNECT_TIMEOUT;
        return ERR_CONNECT_FAILED;
    }

    private static int mapIoError(Throwable t) {
        String m = t.getMessage() != null ? t.getMessage().toLowerCase(Locale.ENGLISH) : "";
        return (m.indexOf("reset") >= 0 || m.indexOf("broken pipe") >= 0) ? ERR_CONN_RESET : ERR_IO_FAILED;
    }

    private static void computeNonce(byte[] iv12, long seq, byte[] out12) {
        out12[0] = iv12[0]; out12[1] = iv12[1]; out12[2] = iv12[2]; out12[3] = iv12[3];
        out12[4] = (byte) (iv12[4] ^ (seq >>> 56)); out12[5] = (byte) (iv12[5] ^ (seq >>> 48));
        out12[6] = (byte) (iv12[6] ^ (seq >>> 40)); out12[7] = (byte) (iv12[7] ^ (seq >>> 32));
        out12[8] = (byte) (iv12[8] ^ (seq >>> 24)); out12[9] = (byte) (iv12[9] ^ (seq >>> 16));
        out12[10] = (byte) (iv12[10] ^ (seq >>> 8)); out12[11] = (byte) (iv12[11] ^ seq);
    }

    private static int clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static boolean isValidHex32(String s) {
        if (s == null || s.length() != 32) return false;
        for (int i = 0; i < 32; i++) {
            char c = s.charAt(i);
            if (!((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))) return false;
        }
        return true;
    }

    private static boolean constantTimeEquals(byte[] a, int aOff, byte[] b, int bOff, int len) {
        if (a == null || b == null || a.length - aOff < len || b.length - bOff < len) return false;
        int diff = 0;
        for (int i = 0; i < len; i++) diff |= (a[aOff + i] ^ b[bOff + i]) & 255;
        return diff == 0;
    }

    private static String allowedRootsValue(Object value) {
        if (!(value instanceof List)) return stringValue(value);
        List list = (List) value;
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < list.size(); i++) { if (i > 0) out.append('\n'); out.append(stringValue(list.get(i))); }
        return out.toString();
    }

    private static String stringValue(Object value) {
        if (value == null) return "";
        if (value instanceof byte[]) return new String((byte[]) value, StandardCharsets.UTF_8);
        return String.valueOf(value);
    }

    private static long longValue(Object value, long fallback) {
        if (value instanceof Number) return ((Number) value).longValue();
        try { return Long.parseLong(stringValue(value)); } catch (Throwable t) { return fallback; }
    }

    private static boolean boolValue(Object value, boolean fallback) {
        if (value instanceof Boolean) return ((Boolean) value).booleanValue();
        if (value instanceof Number) return ((Number) value).longValue() != 0;
        String text = stringValue(value);
        if ("1".equals(text) || "true".equalsIgnoreCase(text)) return true;
        if ("0".equals(text) || "false".equalsIgnoreCase(text)) return false;
        return fallback;
    }

    private static String describeThrowable(Throwable t) {
        String m = t.getMessage();
        return m != null && m.length() > 0 ? t.getClass().getName() + ": " + m : t.getClass().getName();
    }

    private static MessageDigest newSha256() {
        try { return MessageDigest.getInstance("SHA-256"); }
        catch (NoSuchAlgorithmException e) { throw new IllegalStateException(e); }
    }

    private static int readBE16(byte[] b, int off) { return ((b[off] & 255) << 8) | (b[off + 1] & 255); }
    private static void writeBE16(byte[] b, int off, int v) { b[off] = (byte) (v >>> 8); b[off + 1] = (byte) v; }
    private static int readBE32(byte[] b, int off) { return ((b[off] & 255) << 24) | ((b[off + 1] & 255) << 16) | ((b[off + 2] & 255) << 8) | (b[off + 3] & 255); }
    private static long readBE64(byte[] b, int off) { return ((readBE32(b, off) & 0xffffffffL) << 32) | (readBE32(b, off + 4) & 0xffffffffL); }
    private static void writeBE32(byte[] b, int off, int v) { b[off] = (byte) (v >>> 24); b[off + 1] = (byte) (v >>> 16); b[off + 2] = (byte) (v >>> 8); b[off + 3] = (byte) v; }

    private static String hexEncode(byte[] data, int off, int len) {
        final char[] chars = "0123456789abcdef".toCharArray();
        char[] out = new char[len * 2];
        for (int i = 0; i < len; i++) {
            out[i * 2] = chars[(data[off + i] >>> 4) & 15];
            out[i * 2 + 1] = chars[data[off + i] & 15];
        }
        return new String(out);
    }
}
