import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.RandomAccessFile;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.LinkedList;
import java.util.List;
import java.util.Map;

/** NNEP/2.0 Java 5 single-class dynamic EnvelopeMux engine staged on demand. */
public final class NoOneMuxEngine implements Runnable {
    private static final int FLAG_RESPONSE = 0x01;
    private static final int FLAG_FIN = 0x02;
    private static final int FLAG_ERROR = 0x10;
    private static final int MODE_UNARY = 0;
    private static final int MODE_HANDSHAKE = 1;
    private static final int MODE_OPEN = 2;
    private static final int MODE_DATA = 3;
    private static final int MODE_WINDOW = 4;
    private static final int MODE_CLOSE = 5;
    private static final int MODE_RESET = 6;
    private static final int MODE_KEEPALIVE = 7;
    private static final int INITIAL_WINDOW = 262144;
    private static final int UPLOAD_RECEIVE_WINDOW = 2097152;
    private static final int UPLOAD_WINDOW_THRESHOLD = 524288;
    private static final long MAX_SEND_WINDOW = 16777216L;
    private static final int MAX_STREAM_CHUNK = 262144;
    private static final int MAX_ERROR_DETAIL = 512;
    private static final int S_WRITER = 1;
    private static final int S_STREAMS = 6;
    private static final int S_CLOSED = 7;
    private static final int S_ID = 10;

    private Object core;
    private byte[] epochSalt;
    private final LinkedHashMap muxSessions;
    private final Object muxLock;

    private Object[] bridgeSession;
    private Object[] bridgeStream;
    private NoOneMuxEngine bridgeOwner;
    private Object bridgePlugin;
    private String bridgeTarget;
    private Map bridgeArgs;

    public NoOneMuxEngine() {
        muxSessions = new LinkedHashMap();
        muxLock = new Object();
    }

    private NoOneMuxEngine(NoOneMuxEngine owner) {
        muxSessions = null;
        muxLock = null;
        bridgeOwner = owner;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length == 0) return false;
        if (bridgeStream != null) return streamSinkCall(ctx);
        if (!(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if (("mux_init".equals(action) || "bind".equals(action)) && ctx.length >= 2 && ctx[1] != null) {
            core = ctx[1];
            if (ctx.length >= 3 && ctx[2] instanceof byte[] && ((byte[]) ctx[2]).length == 4) {
                epochSalt = (byte[]) ((byte[]) ctx[2]).clone();
                return true;
            }
            Object[] out = new Object[1];
            if (core.equals(new Object[]{"_epoch", out}) && out[0] != null && ((byte[]) out[0]).length == 4) {
                epochSalt = (byte[]) out[0];
            } else {
                epochSalt = new byte[4];
            }
            return true;
        }
        if ("mux_open".equals(action)) return muxOpen(ctx);
        if ("mux_feed".equals(action)) return muxFeed(ctx);
        if ("mux_close".equals(action)) return muxClose(ctx);
        if ("mux_shutdown".equals(action) || "close_all".equals(action)) {
            closeAllSessions();
            return true;
        }
        return false;
    }

    private void closeAllSessions() {
        List all;
        synchronized (muxLock) {
            all = new ArrayList(muxSessions.values());
            muxSessions.clear();
        }
        for (Iterator it = all.iterator(); it.hasNext();) {
            muxCloseSession((Object[]) it.next());
        }
    }

    private boolean muxOpen(Object[] ctx) {
        if (core == null || ctx.length < 4 || !(ctx[1] instanceof String) || !(ctx[2] instanceof Object[]) || ctx[3] == null) {
            return false;
        }
        Object[] randOut = new Object[1];
        if (!core.equals(new Object[]{"_random", new Integer(16), randOut}) || randOut[0] == null) return false;
        String sessionId = hexEncode((byte[]) randOut[0]);
        Object[] session = new Object[]{
            ctx[1], ctx[3], new byte[4], new Long(0), new Long(0), new Long(0),
            new LinkedHashMap(), Boolean.FALSE, new byte[4], Boolean.FALSE, sessionId
        };
        System.arraycopy(epochSalt, 0, session[8], 0, 4);
        if (ctx.length >= 5 && ctx[4] instanceof byte[] && ((byte[]) ctx[4]).length == 4) {
            System.arraycopy(ctx[4], 0, session[2], 0, 4);
            session[9] = Boolean.TRUE;
        }
        synchronized (muxLock) { muxSessions.put(sessionId, session); }
        ((Object[]) ctx[2])[0] = sessionId;
        Object[] hsOut = new Object[1];
        if (!core.equals(new Object[]{"_handshake_wire", hsOut}) || hsOut[0] == null) {
            synchronized (muxLock) { muxSessions.remove(sessionId); }
            return false;
        }
        muxWrite(session, (byte[]) hsOut[0]);
        return true;
    }

    private boolean muxFeed(Object[] ctx) {
        if (core == null || ctx.length < 3 || !(ctx[1] instanceof String) || !(ctx[2] instanceof byte[])) return false;
        Object[] session;
        synchronized (muxLock) { session = (Object[]) muxSessions.get(ctx[1]); }
        if (session == null || ((Boolean) session[7]).booleanValue()) return false;
        int now = ctx.length >= 4 && ctx[3] instanceof Integer ? ((Integer) ctx[3]).intValue() : 0;
        Object[] unpackOut = new Object[1];
        if (!core.equals(new Object[]{"_unpack", ctx[2], Boolean.FALSE, new Integer(now), session, unpackOut})
                || !(unpackOut[0] instanceof Object[])) {
            muxCloseSession(session);
            return false;
        }
        Object[] frame = (Object[]) unpackOut[0];
        long streamId = ((Long) frame[4]).longValue();
        int mode = ((Integer) frame[0]).intValue();
        int flags = ((Integer) frame[1]).intValue();
        byte[] traceId = (byte[]) frame[3];
        if (streamId == 0) {
            if (mode != MODE_UNARY && mode != MODE_HANDSHAKE && mode != MODE_KEEPALIVE) return false;
            Object[] wireOut = new Object[1];
            if (!core.equals(new Object[]{"_handle_stream0", new Integer(mode), frame[2], traceId, new Integer(now), wireOut})
                    || wireOut[0] == null) return false;
            return muxWrite(session, (byte[]) wireOut[0]);
        }
        if (mode == MODE_OPEN) return streamOpen(session, streamId, traceId, (byte[]) frame[2]);
        Object[] stream = streamFor(session, streamId);
        if (stream == null) return mode == MODE_DATA || mode == MODE_WINDOW || mode == MODE_CLOSE || mode == MODE_RESET;
        if (mode == MODE_RESET) {
            abortUpload(stream);
            streamRemove(session, streamId);
            return true;
        }
        if (mode == MODE_DATA) {
            try {
                byte[] data = (byte[]) frame[2];
                synchronized (stream) {
                    long pending = ((Long) stream[4]).longValue() + data.length;
                    long maxWin = ((Long) stream[23]).longValue();
                    if (pending > maxWin) return streamReset(session, stream, "window_violation", "receive window exceeded");
                    stream[4] = new Long(pending);
                    stream[21] = new Long(((Long) stream[21]).longValue() + data.length);
                    if (stream[18] != null) {
                        if (stream[19] == null) stream[19] = new LinkedList();
                        if (data.length > 0) ((LinkedList) stream[19]).add(data);
                        if ((flags & FLAG_FIN) != 0) stream[6] = Boolean.TRUE;
                        stream.notifyAll();
                    } else if ("fs.upload".equals(stringValue(stream[8]))) {
                        if (stream[15] == null) {
                            Object[] validation = validateUpload(stream);
                            if (validation != null) return streamReset(session, stream, (String) validation[0], (String) validation[1]);
                            Map uploadArgs = (Map) stream[9];
                            File destination = new File(stringValue(uploadArgs.get("path"))).getAbsoluteFile();
                            File temporary = File.createTempFile(".noone-upload-", ".tmp", destination.getParentFile());
                            stream[15] = temporary;
                            stream[16] = new FileOutputStream(temporary);
                            stream[20] = newSha256();
                        }
                        ((FileOutputStream) stream[16]).write(data);
                        ((MessageDigest) stream[20]).update(data);
                        if ((flags & FLAG_FIN) != 0) stream[6] = Boolean.TRUE;
                    } else {
                        if (stream[5] == null) stream[5] = new ByteArrayOutputStream();
                        ((ByteArrayOutputStream) stream[5]).write(data, 0, data.length);
                        if ((flags & FLAG_FIN) != 0) stream[6] = Boolean.TRUE;
                    }
                }
                if (stream[18] != null) return true;
                if ("fs.upload".equals(stringValue(stream[8]))) return streamUpload(session, stream);
                if ("echo".equals(stringValue(stream[8]))) {
                    stream[4] = new Long(0);
                    byte[] dataWire = corePack(MODE_DATA, FLAG_RESPONSE | flags, streamId, traceId, nextNonce(session), data);
                    if (dataWire == null || !muxWrite(session, dataWire)) return false;
                    if ((flags & FLAG_FIN) != 0) return streamClose(session, stream);
                    byte[] update = new byte[4];
                    writeBE32(update, 0, data.length);
                    byte[] winWire = corePack(MODE_WINDOW, FLAG_RESPONSE, streamId, traceId, nextNonce(session), update);
                    return winWire != null && muxWrite(session, winWire);
                }
                return true;
            } catch (Throwable t) {
                return streamReset(session, stream, "write_failed", describeThrowable(t));
            }
        }
        if (mode == MODE_WINDOW) {
            if (((byte[]) frame[2]).length != 4) return false;
            synchronized (stream) {
                stream[3] = new Long(Math.min(MAX_SEND_WINDOW, ((Long) stream[3]).longValue() + (readBE32((byte[]) frame[2], 0) & 0xffffffffL)));
                stream.notifyAll();
            }
            if (stream[18] == null && ("fs.download".equals(stringValue(stream[8])) || "log.tail".equals(stringValue(stream[8])))
                    && ((Long) stream[10]).longValue() >= 0L) {
                return streamDownload(session, stream);
            }
            return true;
        }
        if (mode == MODE_CLOSE) {
            synchronized (stream) {
                stream[6] = Boolean.TRUE;
                stream.notifyAll();
            }
            if (stream[18] != null) return true;
            if ("echo".equals(stringValue(stream[8]))) {
                streamRemove(session, streamId);
                stream[7] = Boolean.TRUE;
                byte[] closeWire = corePack(MODE_CLOSE, FLAG_RESPONSE | FLAG_FIN, streamId, traceId, nextNonce(session), new byte[0]);
                return closeWire != null && muxWrite(session, closeWire);
            }
            if ("fs.upload".equals(stringValue(stream[8]))) {
                boolean ok = streamUpload(session, stream);
                streamRemove(session, streamId);
                return ok;
            }
            streamRemove(session, streamId);
            return true;
        }
        return false;
    }

    private boolean streamOpen(Object[] session, long id, byte[] traceId, byte[] raw) {
        Map req = coreDecodeMap(raw);
        if (req == null) return false;
        Map streams = (Map) session[6];
        synchronized (streams) {
            if (streams.size() >= 16 || streams.containsKey(new Long(id))) return false;
            Object[] stream = new Object[]{
                new Long(id), traceId, new Object[0], new Long(INITIAL_WINDOW), new Long(0), null,
                Boolean.FALSE, Boolean.FALSE, req.get("target"), mapValue(req.get("args")),
                new Long(-1), null, null, new Integer(0), Boolean.FALSE, null, null, Boolean.FALSE,
                null, null, null, new Long(0), new Integer(0), new Long(INITIAL_WINDOW), new Long(0)
            };
            streams.put(new Long(id), stream);
        }
        Object[] stream = streamFor(session, id);
        String target = stringValue(stream[8]);
        if ("echo".equals(target)) return true;
        Object pluginInstance = coreStreamPlugin(target);
        if (pluginInstance != null) {
            if ("fs.upload".equals(target) && !expandUploadWindow(session, stream)) return false;
            return startPluginStream(session, stream, pluginInstance);
        }
        if ("cmd.exec".equals(target)) return streamReset(session, stream, "plugin_not_staged", "cmd.exec is not staged");
        if ("fs.download".equals(target) || "log.tail".equals(target)) return streamDownload(session, stream);
        if ("fs.upload".equals(target)) {
            Object[] validation = validateUpload(stream);
            if (validation != null) return streamReset(session, stream, (String) validation[0], (String) validation[1]);
            return expandUploadWindow(session, stream);
        }
        return streamReset(session, stream, "unsupported_stream", "unsupported target: " + target);
    }

    private Object[] validateUpload(Object[] stream) {
        Map args = (Map) stream[9];
        String rawPath = stringValue(args.get("path"));
        if (rawPath.length() == 0) return new Object[]{"invalid_argument", "path is required"};
        File destination = new File(rawPath).getAbsoluteFile();
        if (!isAllowed(destination, allowedRootsValue(args.get("allowed_roots")))) {
            return new Object[]{"permission_denied", "path outside allowed_roots"};
        }
        boolean overwrite = boolValue(args.get("overwrite"), false);
        stream[17] = Boolean.valueOf(overwrite);
        if (destination.isDirectory()) return new Object[]{"write_failed", "destination is a directory"};
        if (destination.exists() && !overwrite) return new Object[]{"already_exists", "destination exists"};
        File parent = destination.getParentFile();
        if (parent != null && !parent.isDirectory()) return new Object[]{"path_not_found", "parent directory missing"};
        return null;
    }

    private boolean startPluginStream(Object[] session, Object[] stream, Object pluginInstance) {
        try {
            NoOneMuxEngine bridge = new NoOneMuxEngine(this);
            bridge.bridgeSession = session;
            bridge.bridgeStream = stream;
            bridge.bridgePlugin = pluginInstance;
            bridge.bridgeTarget = stringValue(stream[8]);
            bridge.bridgeArgs = (Map) stream[9];
            stream[18] = bridge;
            Thread worker = new Thread(bridge, "NoOne-NNEP-Stream-" + stringValue(stream[0]));
            worker.setDaemon(true);
            worker.start();
            return true;
        } catch (Throwable t) {
            return streamReset(session, stream, "stream_start_failed", describeThrowable(t));
        }
    }

    public void run() {
        if (bridgeStream == null) return;
        boolean ok = false;
        String failure = "plugin stream rejected request";
        try {
            ok = bridgePlugin.equals(new Object[]{"stream", bridgeTarget, bridgeArgs, this});
        } catch (Throwable t) {
            failure = describeThrowable(t);
        }
        if (!ok) {
            if (!((Boolean) bridgeStream[7]).booleanValue() && !((Boolean) bridgeSession[7]).booleanValue()) {
                bridgeOwner.streamReset(bridgeSession, bridgeStream, "stream_failed", failure);
            }
            return;
        }
        if (!((Boolean) bridgeStream[7]).booleanValue()) bridgeOwner.streamClose(bridgeSession, bridgeStream);
    }

    private boolean streamSinkCall(Object[] ctx) {
        if (!(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("read".equals(action) && ctx.length >= 3 && ctx[1] instanceof byte[][]) {
            int limit = ctx[2] instanceof Number ? ((Number) ctx[2]).intValue() : MAX_STREAM_CHUNK;
            return bridgeRead((byte[][]) ctx[1], Math.max(1, Math.min(MAX_STREAM_CHUNK, limit)));
        }
        if (("write".equals(action) || "data".equals(action) || "stdout".equals(action) || "stderr".equals(action)) && ctx.length >= 2) {
            byte[] data = ctx[1] instanceof byte[] ? (byte[]) ctx[1] : null;
            return data != null && bridgeWrite(data);
        }
        if ("end".equals(action) || "fin".equals(action)) return bridgeOwner.streamClose(bridgeSession, bridgeStream);
        return false;
    }

    private boolean bridgeRead(byte[][] holder, int limit) {
        byte[] result = null;
        synchronized (bridgeStream) {
            while (result == null) {
                LinkedList queue = (LinkedList) bridgeStream[19];
                if (queue != null && !queue.isEmpty()) {
                    byte[] first = (byte[]) queue.getFirst();
                    int at = ((Integer) bridgeStream[22]).intValue();
                    int count = Math.min(limit, first.length - at);
                    result = slice(first, at, count);
                    at += count;
                    if (at == first.length) {
                        queue.removeFirst();
                        bridgeStream[22] = new Integer(0);
                    } else bridgeStream[22] = new Integer(at);
                    bridgeStream[4] = new Long(((Long) bridgeStream[4]).longValue() - count);
                    break;
                }
                if (((Boolean) bridgeStream[6]).booleanValue()) {
                    result = new byte[0];
                    break;
                }
                if (((Boolean) bridgeStream[7]).booleanValue() || ((Boolean) bridgeSession[7]).booleanValue()) return false;
                try { bridgeStream.wait(); } catch (InterruptedException e) { return false; }
            }
        }
        holder[0] = result;
        if (result.length == 0) return true;
        int credit = 0;
        synchronized (bridgeStream) {
            long unacked = ((Long) bridgeStream[24]).longValue() + result.length;
            long maxWin = ((Long) bridgeStream[23]).longValue();
            long threshold = maxWin > INITIAL_WINDOW ? UPLOAD_WINDOW_THRESHOLD : 1L;
            if (unacked >= threshold) {
                credit = (int) unacked;
                bridgeStream[24] = new Long(0);
            } else {
                bridgeStream[24] = new Long(unacked);
            }
        }
        if (credit == 0) return true;
        byte[] update = new byte[4];
        writeBE32(update, 0, credit);
        byte[] winWire = bridgeOwner.corePack(MODE_WINDOW, FLAG_RESPONSE, ((Long) bridgeStream[0]).longValue(),
                (byte[]) bridgeStream[1], bridgeOwner.nextNonce(bridgeSession), update);
        return winWire != null && bridgeOwner.muxWrite(bridgeSession, winWire);
    }

    private boolean bridgeWrite(byte[] data) {
        int offset = 0;
        while (offset < data.length) {
            int count;
            synchronized (bridgeStream) {
                while (((Long) bridgeStream[3]).longValue() <= 0L) {
                    if (((Boolean) bridgeStream[7]).booleanValue() || ((Boolean) bridgeSession[7]).booleanValue()) return false;
                    try { bridgeStream.wait(); } catch (InterruptedException e) { return false; }
                }
                if (((Boolean) bridgeStream[7]).booleanValue() || ((Boolean) bridgeSession[7]).booleanValue()) return false;
                count = (int) Math.min(Math.min((long) MAX_STREAM_CHUNK, (long) (data.length - offset)), ((Long) bridgeStream[3]).longValue());
                bridgeStream[3] = new Long(((Long) bridgeStream[3]).longValue() - count);
            }
            byte[] chunkData = (offset == 0 && count == data.length) ? data : slice(data, offset, count);
            byte[] dataWire = bridgeOwner.corePack(MODE_DATA, FLAG_RESPONSE, ((Long) bridgeStream[0]).longValue(),
                    (byte[]) bridgeStream[1], bridgeOwner.nextNonce(bridgeSession), chunkData);
            if (dataWire == null || !bridgeOwner.muxWrite(bridgeSession, dataWire)) return false;
            offset += count;
        }
        return true;
    }

    private boolean streamDownload(Object[] session, Object[] stream) {
        synchronized (stream) {
            if (stream[11] != null) return true;
            stream[11] = Thread.currentThread();
        }
        try {
            Map args = (Map) stream[9];
            File file = new File(stringValue(args.get("path")));
            if (!isAllowed(file, allowedRootsValue(args.get("allowed_roots"))) || !file.isFile()) {
                return streamReset(session, stream, "path_not_found", "file not readable");
            }
            if (((Long) stream[10]).longValue() < 0) stream[10] = new Long(Math.max(0L, longValue(args.get("offset"), 0L)));
            while (true) {
                synchronized (stream) {
                    if (((Boolean) stream[6]).booleanValue()) return true;
                    if (((Long) stream[3]).longValue() <= 0) return true;
                }
                byte[] pending = (byte[]) stream[12];
                int pendingAt = ((Integer) stream[13]).intValue();
                if (pending == null || pendingAt >= pending.length) {
                    long offset = ((Long) stream[10]).longValue();
                    if (((Boolean) stream[14]).booleanValue()) return streamClose(session, stream);
                    RandomAccessFile input = (RandomAccessFile) stream[15];
                    if (input == null) {
                        input = new RandomAccessFile(file, "r");
                        input.seek(offset);
                        stream[15] = input;
                    }
                    pending = new byte[MAX_STREAM_CHUNK];
                    int count = input.read(pending);
                    if (count < 0) {
                        stream[14] = Boolean.TRUE;
                        pending = null;
                        continue;
                    }
                    if (count != pending.length) pending = slice(pending, 0, count);
                    stream[14] = Boolean.valueOf(count < MAX_STREAM_CHUNK);
                    pendingAt = 0;
                }
                int chunk;
                synchronized (stream) {
                    chunk = (int) Math.min(pending.length - pendingAt, ((Long) stream[3]).longValue());
                    if (chunk <= 0) return true;
                    byte[] chunkData = (pendingAt == 0 && chunk == pending.length) ? pending : slice(pending, pendingAt, chunk);
                    byte[] dataWire = corePack(MODE_DATA, FLAG_RESPONSE, ((Long) stream[0]).longValue(),
                            (byte[]) stream[1], nextNonce(session), chunkData);
                    if (dataWire == null || !muxWrite(session, dataWire)) return false;
                    stream[3] = new Long(((Long) stream[3]).longValue() - chunk);
                    stream[10] = new Long(((Long) stream[10]).longValue() + chunk);
                    pendingAt += chunk;
                    stream[12] = pendingAt == pending.length ? null : pending;
                    stream[13] = new Integer(pendingAt);
                }
            }
        } catch (Throwable t) {
            return streamReset(session, stream, "read_failed", describeThrowable(t));
        } finally {
            synchronized (stream) { stream[11] = null; }
        }
    }

    private boolean expandUploadWindow(Object[] session, Object[] stream) {
        synchronized (stream) {
            stream[23] = new Long(UPLOAD_RECEIVE_WINDOW);
        }
        byte[] ack = new byte[4];
        writeBE32(ack, 0, UPLOAD_RECEIVE_WINDOW - INITIAL_WINDOW);
        byte[] winWire = corePack(MODE_WINDOW, FLAG_RESPONSE, ((Long) stream[0]).longValue(),
                (byte[]) stream[1], nextNonce(session), ack);
        return winWire != null && muxWrite(session, winWire);
    }

    private boolean streamUpload(Object[] session, Object[] stream) {
        Map args = (Map) stream[9];
        File file = new File(stringValue(args.get("path"))).getAbsoluteFile();
        try {
            if (!((Boolean) stream[6]).booleanValue()) {
                int credit = 0;
                synchronized (stream) {
                    long unacked = ((Long) stream[4]).longValue();
                    long maxWin = ((Long) stream[23]).longValue();
                    long threshold = maxWin > INITIAL_WINDOW ? UPLOAD_WINDOW_THRESHOLD : 1L;
                    if (unacked >= threshold) {
                        credit = (int) unacked;
                    }
                }
                if (credit == 0) return true;
                byte[] ack = new byte[4];
                writeBE32(ack, 0, credit);
                byte[] winWire = corePack(MODE_WINDOW, FLAG_RESPONSE, ((Long) stream[0]).longValue(),
                        (byte[]) stream[1], nextNonce(session), ack);
                if (winWire == null || !muxWrite(session, winWire)) return false;
                synchronized (stream) {
                    stream[4] = new Long(Math.max(0L, ((Long) stream[4]).longValue() - credit));
                }
                return true;
            }
            FileOutputStream output = (FileOutputStream) stream[16];
            if (output != null) {
                output.flush();
                output.close();
                stream[16] = null;
            }
            File temporary = (File) stream[15];
            if (temporary == null) {
                if (file.exists() && !((Boolean) stream[17]).booleanValue()) {
                    return streamReset(session, stream, "already_exists", "destination exists");
                }
                temporary = File.createTempFile(".noone-upload-", ".tmp", file.getParentFile());
                stream[20] = newSha256();
            }
            if (file.exists() && !((Boolean) stream[17]).booleanValue()) {
                temporary.delete();
                return streamReset(session, stream, "already_exists", "destination exists");
            }
            if (file.exists() && (!file.isFile() || !file.delete())) {
                temporary.delete();
                return streamReset(session, stream, "write_failed", "cannot replace destination");
            }
            if (!temporary.renameTo(file)) {
                temporary.delete();
                return streamReset(session, stream, "write_failed", "cannot commit destination");
            }
            stream[15] = null;
            Map result = new LinkedHashMap();
            result.put("status", "ok");
            result.put("size", new Long(((Long) stream[21]).longValue()));
            result.put("sha256", hexEncode(((MessageDigest) stream[20]).digest()));
            byte[] encoded = coreEncodeNTLV(result);
            if (encoded == null) return false;
            byte[] dataWire = corePack(MODE_DATA, FLAG_RESPONSE, ((Long) stream[0]).longValue(),
                    (byte[]) stream[1], nextNonce(session), encoded);
            if (dataWire == null || !muxWrite(session, dataWire)) return false;
            return streamClose(session, stream);
        } catch (Throwable t) {
            return streamReset(session, stream, "write_failed", describeThrowable(t));
        }
    }

    private static void abortUpload(Object[] stream) {
        if (stream == null || stream.length < 18) return;
        try {
            if (stream[16] instanceof FileOutputStream) ((FileOutputStream) stream[16]).close();
            else if (stream[16] instanceof RandomAccessFile) ((RandomAccessFile) stream[16]).close();
        } catch (Throwable ignored) {}
        stream[16] = null;
        try {
            if (stream[15] instanceof File) ((File) stream[15]).delete();
            else if (stream[15] instanceof RandomAccessFile) ((RandomAccessFile) stream[15]).close();
        } catch (Throwable ignored) {}
        stream[15] = null;
        stream[20] = null;
        synchronized (stream) { stream.notifyAll(); }
    }

    private boolean streamClose(Object[] session, Object[] stream) {
        if (((Boolean) stream[7]).booleanValue()) return true;
        stream[7] = Boolean.TRUE;
        long id = ((Long) stream[0]).longValue();
        byte[] wire = corePack(MODE_CLOSE, FLAG_RESPONSE | FLAG_FIN, id, (byte[]) stream[1], nextNonce(session), new byte[0]);
        boolean ok = wire != null && muxWrite(session, wire);
        streamRemove(session, id);
        return ok;
    }

    private boolean streamReset(Object[] session, Object[] stream, String code, String message) {
        abortUpload(stream);
        Map reset = new LinkedHashMap();
        reset.put("status", "error");
        reset.put("error_code", code);
        reset.put("error", code);
        if (message != null && message.length() > 0) {
            if (message.length() > MAX_ERROR_DETAIL) message = message.substring(0, MAX_ERROR_DETAIL);
            reset.put("error_detail", message);
        }
        long id = ((Long) stream[0]).longValue();
        streamRemove(session, id);
        byte[] encoded = coreEncodeNTLV(reset);
        if (encoded == null) return false;
        byte[] wire = corePack(MODE_RESET, FLAG_RESPONSE | FLAG_ERROR, id, (byte[]) stream[1], nextNonce(session), encoded);
        return wire != null && muxWrite(session, wire);
    }

    private Object[] streamFor(Object[] session, long id) {
        Map streams = (Map) session[6];
        synchronized (streams) { return (Object[]) streams.get(new Long(id)); }
    }

    private void streamRemove(Object[] session, long id) {
        Object[] stream = streamFor(session, id);
        if (stream != null) {
            synchronized (stream) {
                stream[7] = Boolean.TRUE;
                stream.notifyAll();
            }
            abortUpload(stream);
        }
        Map streams = (Map) session[6];
        synchronized (streams) { streams.remove(new Long(id)); }
    }

    private byte[] nextNonce(Object[] session) {
        synchronized (session) {
            long seq = ((Long) session[5]).longValue() + 1L;
            session[5] = new Long(seq);
            byte[] nonce = new byte[12];
            System.arraycopy(session[8], 0, nonce, 0, 4);
            writeBE64(nonce, 4, seq);
            return nonce;
        }
    }

    private boolean muxWrite(Object[] session, byte[] wire) {
        try {
            Object writer = session[S_WRITER];
            if (writer.equals(new Object[]{"mux_write", wire})) return true;
            return writer.equals(new Object[]{"mux_write", wire, session[S_ID]});
        } catch (Throwable t) {
            muxCloseSession(session);
            return false;
        }
    }

    private boolean muxClose(Object[] ctx) {
        if (ctx.length < 2 || !(ctx[1] instanceof String)) return false;
        Object[] session;
        synchronized (muxLock) { session = (Object[]) muxSessions.remove(ctx[1]); }
        if (session == null) return false;
        muxCloseSession(session);
        return true;
    }

    private void muxCloseSession(Object[] session) {
        session[7] = Boolean.TRUE;
        Map streams = (Map) session[6];
        List closing;
        synchronized (streams) {
            closing = new ArrayList(streams.values());
            streams.clear();
        }
        for (Iterator it = closing.iterator(); it.hasNext();) {
            Object[] stream = (Object[]) it.next();
            synchronized (stream) {
                stream[7] = Boolean.TRUE;
                stream.notifyAll();
            }
            abortUpload(stream);
        }
        try {
            if (!session[S_WRITER].equals(new Object[]{"mux_eof"})) {
                session[S_WRITER].equals(new Object[]{"mux_eof", session[S_ID]});
            }
        } catch (Throwable ignored) {}
    }

    private byte[] corePack(int mode, int flags, long streamId, byte[] traceId, byte[] nonce, byte[] plain) {
        Object[] out = new Object[1];
        if (core != null && core.equals(new Object[]{"_pack", new Integer(mode), new Integer(flags), new Long(streamId), traceId, nonce, plain, out})) {
            return (byte[]) out[0];
        }
        return null;
    }

    private byte[] coreNonce(int now) {
        Object[] out = new Object[1];
        if (core != null && core.equals(new Object[]{"_nonce", new Integer(now), out})) return (byte[]) out[0];
        return null;
    }

    private Map coreDecodeMap(byte[] raw) {
        Object[] out = new Object[1];
        if (core != null && core.equals(new Object[]{"_decode_ntlv", raw, out}) && out[0] instanceof Map) {
            return (Map) out[0];
        }
        return null;
    }

    private byte[] coreEncodeNTLV(Map map) {
        Object[] out = new Object[1];
        if (core != null && core.equals(new Object[]{"_encode_ntlv", map, out})) return (byte[]) out[0];
        return null;
    }

    private Object coreStreamPlugin(String target) {
        String id = null;
        if ("fs.download".equals(target) || "fs.upload".equals(target) || "log.tail".equals(target)) id = "fs.manager";
        else if ("cmd.exec".equals(target)) id = "cmd.exec";
        Object[] out = new Object[1];
        if (id != null && core != null && core.equals(new Object[]{"_get_cached_plugin", id, out})) return out[0];
        return null;
    }

    private boolean isAllowed(File file, Object allowedRoots) {
        if (allowedRoots == null) return true;
        return core != null && core.equals(new Object[]{"_is_allowed_file", file, allowedRootsValue(allowedRoots)});
    }

    private static String allowedRootsValue(Object value) {
        if (!(value instanceof List)) return stringValue(value);
        List list = (List) value;
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) out.append('\n');
            out.append(stringValue(list.get(i)));
        }
        return out.toString();
    }

    private static Map mapValue(Object value) { return value instanceof Map ? (Map) value : new LinkedHashMap(); }

    private static String stringValue(Object value) {
        if (value == null) return "";
        if (value instanceof byte[]) {
            try { return new String((byte[]) value, "UTF-8"); } catch (Exception e) { return new String((byte[]) value); }
        }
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
        String message = t.getMessage();
        return message != null && message.length() > 0 ? t.getClass().getName() + ": " + message : t.getClass().getName();
    }

    private static byte[] slice(byte[] data, int offset, int length) {
        byte[] out = new byte[length];
        System.arraycopy(data, offset, out, 0, length);
        return out;
    }

    private static MessageDigest newSha256() {
        try { return MessageDigest.getInstance("SHA-256"); }
        catch (NoSuchAlgorithmException e) { throw new IllegalStateException(e); }
    }

    private static int readBE32(byte[] b, int off) {
        return ((b[off] & 255) << 24) | ((b[off + 1] & 255) << 16) | ((b[off + 2] & 255) << 8) | (b[off + 3] & 255);
    }

    private static void writeBE32(byte[] b, int off, int value) {
        b[off] = (byte) (value >>> 24); b[off + 1] = (byte) (value >>> 16); b[off + 2] = (byte) (value >>> 8); b[off + 3] = (byte) value;
    }

    private static void writeBE64(byte[] b, int off, long value) {
        writeBE32(b, off, (int) (value >>> 32)); writeBE32(b, off + 4, (int) value);
    }

    private static String hexEncode(byte[] data) {
        final char[] chars = "0123456789abcdef".toCharArray();
        char[] out = new char[data.length * 2];
        for (int i = 0; i < data.length; i++) {
            out[i * 2] = chars[(data[i] >>> 4) & 15];
            out[i * 2 + 1] = chars[data[i] & 15];
        }
        return new String(out);
    }
}
