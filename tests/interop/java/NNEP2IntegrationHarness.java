import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.util.LinkedHashMap;
import java.util.Map;
import javax.crypto.Cipher;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;

public final class NNEP2IntegrationHarness {
    private static final int INITIAL_WINDOW = 262144;
    private static final int MODE_WINDOW = 4;
    private static final int SUITE_CTR_HMAC = 0x02;

    private static byte[] read(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }

    private static String json(String json, String key) {
        String pattern = "\"" + key + "\"";
        int colon = json.indexOf(':', json.indexOf(pattern) + pattern.length());
        int first = json.indexOf('"', colon + 1);
        int second = json.indexOf('"', first + 1);
        return json.substring(first + 1, second);
    }

    private static int number(String json, String key) {
        String pattern = "\"" + key + "\"";
        int at = json.indexOf(':', json.indexOf(pattern) + pattern.length()) + 1;
        while (!Character.isDigit(json.charAt(at))) at++;
        int start = at;
        while (Character.isDigit(json.charAt(at))) at++;
        return Integer.parseInt(json.substring(start, at));
    }

    private static byte[] hex(String text) {
        byte[] out = new byte[text.length() / 2];
        for (int i = 0; i < out.length; i++) out[i] = (byte) ((Character.digit(text.charAt(i * 2), 16) << 4) | Character.digit(text.charAt(i * 2 + 1), 16));
        return out;
    }

    public static void main(String[] args) throws Exception {
        String json = new String(read(args[0]), "UTF8");
        byte[] psk = hex(json(json, "psk_hex"));
        byte[] baseId = hex(json(json, "site_base_id_hex"));
        byte[] clientSalt = hex(json(json, "client_salt_hex"));
        NoOneConnector connector = new NoOneConnector(psk, baseId, 0);
        int now = number(json, "timestamp_unix");
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", hex(json(json, "handshake_req_wire_hex")), holder, new Integer(now)})) throw new RuntimeException("handshake rejected");
        Map capabilities = decodeStatelessResponse(holder[0], psk, baseId);
        if (!"ok".equals(capabilities.get("status")) || !(capabilities.get("runtime") instanceof Map)) throw new RuntimeException("invalid handshake");
        if (!connector.equals((Object) new Object[]{"frame", hex(json(json, "unary_echo_req_wire_hex")), holder, new Integer(now)})) throw new RuntimeException("echo rejected");
        Map response = decodeStatelessResponse(holder[0], psk, baseId);
        if (!(response.get("meta") instanceof Map)) throw new RuntimeException("nested echo response missing");
        if (connector.equals((Object) new Object[]{"mux_open", "http_duplex", new Object[1], new Sink(psk, baseId, clientSalt)})) throw new RuntimeException("stream opened before transport_stage");
        verifyTransportStage(connector, psk, baseId, now);

        String temp = new File(args[1]).getAbsolutePath();
        byte[] expected = new byte[400002];
        for (int i = 0; i < expected.length; i++) expected[i] = (byte) (i * 31);
        FileOutputStream file = new FileOutputStream(temp);
        file.write(expected);
        file.close();
        if (new File(temp).length() != expected.length) throw new RuntimeException("download fixture was not committed");

        String[] goFrames = new String(read(args[2]), "UTF8").trim().split("\\n");
        byte[] goSessionOpen = hex(goFrames[0]);

        Object[] id = new Object[1];
        Sink sink = new Sink(psk, baseId, clientSalt);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", id, sink})) throw new RuntimeException("mux_open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], goSessionOpen, new Integer(now)})) throw new RuntimeException("go session_open rejected");
        SessionCodec sc = sink.codec();
        Map openArgs = new LinkedHashMap();
        openArgs.put("path", temp);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("fs.download", openArgs)), new Integer(now)})) throw new RuntimeException("mux stream download open failed");
        pumpDownload(connector, id[0], sink, sc, 1, now);
        if (sink.dataSize() != expected.length || sink.fins != 1) throw new RuntimeException("download framing mismatch size=" + sink.dataSize() + " fins=" + sink.fins);
        byte[] actual = sink.dataBytes();
        for (int i = 0; i < expected.length; i++) if (actual[i] != expected[i]) throw new RuntimeException("download content mismatch");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("mux_close rejected");

        String upload = temp + ".upload";
        new File(upload).delete();
        if (new File(upload).exists()) throw new RuntimeException("upload fixture cleanup failed");
        Object[] uploadId = new Object[1];
        Sink uploadSink = openSession(connector, psk, baseId, now, uploadId);
        SessionCodec uploadSc = uploadSink.codec();
        Map uploadArgs = new LinkedHashMap();
        uploadArgs.put("path", upload);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], uploadSc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("fs.upload", uploadArgs)), new Integer(now)})) throw new RuntimeException("upload open rejected");
        sendUpload(connector, uploadId[0], uploadSink, uploadSc, 1, now, expected);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], uploadSc.pack(NoOneConnector.MODE_CLOSE, 0, 1, new byte[0]), new Integer(now)})) throw new RuntimeException("upload close rejected");
        waitTerminal(uploadSink, "upload");
        if (!new File(upload).isFile()) throw new RuntimeException("upload was not committed; resets=" + uploadSink.resets);
        byte[] uploaded = read(upload);
        if (!java.util.Arrays.equals(expected, uploaded)) throw new RuntimeException("upload content mismatch");
        Map uploadResult = NoOneConnector.decodeMap(uploadSink.dataBytes());
        if (((Number) uploadResult.get("size")).longValue() != expected.length) throw new RuntimeException("upload cumulative size mismatch");
        if (!encodeHex(NoOneConnector.sha256(expected)).equals(uploadResult.get("sha256"))) throw new RuntimeException("upload digest mismatch");
        if (uploadSink.lastPlain.length != 0) throw new RuntimeException("upload close carries forbidden payload");
        connector.equals((Object) new Object[]{"mux_close", uploadId[0]});

        verifyEchoAndSequence(psk, baseId, now);
        verifyControlFrames(psk, baseId, now);
        verifyUploadGuards(temp, psk, baseId, now);
        verifyHandshakeVersion(psk, baseId, now);
        verifyHostTracks(psk, baseId, now);
        verifyPluginStreams(temp, psk, baseId, now);
        verifyPtyStream(psk, baseId, now);
        System.out.println("Verified NNEP/4.0 handshake, nested RPC, window-resumed download, upload, echo, PTY and sequence guard");
    }

    private static Sink openSession(NoOneConnector connector, byte[] psk, byte[] baseId, int now, Object[] idOut) throws Exception {
        byte[] clientSalt = new byte[16];
        long seq = nextSeq();
        for (int i = 0; i < 16; i++) clientSalt[i] = (byte) (seq + i * 13);
        Sink sink = new Sink(psk, baseId, clientSalt);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", idOut, sink})) throw new RuntimeException("mux_open rejected");
        Map req = new LinkedHashMap();
        req.put("op", "session_open");
        req.put("suites", new byte[]{(byte) SUITE_CTR_HMAC});
        req.put("client_salt", clientSalt);
        byte[] wire = packStateless(psk, baseId, now, NoOneConnector.MODE_HANDSHAKE, 0, NoOneConnector.encodeNTLV(req));
        if (!connector.equals((Object) new Object[]{"mux_feed", idOut[0], wire, new Integer(now)})) throw new RuntimeException("session_open rejected");
        if (sink.codec() == null) throw new RuntimeException("session_open did not establish codec");
        return sink;
    }

    private static byte[] encodeGenericOpen(String target, Map args) throws Exception {
        byte[] t = target.getBytes("UTF-8");
        byte[] a = args != null ? NoOneConnector.encodeNTLV(args) : new byte[0];
        byte[] out = new byte[2 + t.length + a.length];
        out[0] = 0;
        out[1] = (byte) t.length;
        System.arraycopy(t, 0, out, 2, t.length);
        System.arraycopy(a, 0, out, 2 + t.length, a.length);
        return out;
    }

    private static byte[] encodeMuxHello(int flags) {
        byte[] b = new byte[29];
        b[0] = 0; b[1] = 5;
        b[2] = 0;
        b[3] = (byte) (flags >>> 8); b[4] = (byte) flags;
        b[5] = 0; b[6] = (byte) 128;
        b[7] = 0; b[8] = 8;
        b[9] = 0; b[10] = 64;
        b[11] = 0; b[12] = 8; b[13] = 0; b[14] = 0;
        b[15] = 0; b[16] = 64; b[17] = 0; b[18] = 0;
        b[19] = 4; b[20] = 0; b[21] = 0; b[22] = 0;
        b[23] = 0; b[24] = 16;
        b[25] = 0; b[26] = 1; b[27] = 0; b[28] = 0;
        return b;
    }

    private static byte[] encodePtyOpen(int cols, int rows, String shell, String cwd, String term, int flags) throws Exception {
        byte[] sh = shell.getBytes("UTF-8");
        byte[] cw = cwd.getBytes("UTF-8");
        byte[] tm = term.getBytes("UTF-8");
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        out.write(0x02);
        out.write((cols >>> 8) & 255); out.write(cols & 255);
        out.write((rows >>> 8) & 255); out.write(rows & 255);
        out.write((sh.length >>> 8) & 255); out.write(sh.length & 255);
        out.write(sh);
        out.write((cw.length >>> 8) & 255); out.write(cw.length & 255);
        out.write(cw);
        out.write(0); out.write(0); // env_cnt = 0
        out.write((tm.length >>> 8) & 255); out.write(tm.length & 255);
        out.write(tm);
        out.write(flags & 255);
        return out.toByteArray();
    }

    private static byte[] ptySubframe(int sub, byte[] payload) {
        byte[] out = new byte[1 + payload.length];
        out[0] = (byte) sub;
        if (payload.length > 0) System.arraycopy(payload, 0, out, 1, payload.length);
        return out;
    }

    private static void verifyPtyStream(byte[] psk, byte[] baseId, int now) throws Exception {
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = openSession(connector, psk, baseId, now, id);
        SessionCodec sc = sink.codec();

        int beforeHello = sink.frameCount();
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_HANDSHAKE, 0, 0, encodeMuxHello(0x00FF)), new Integer(now)})) {
            throw new RuntimeException("PTY MUX_HELLO rejected");
        }
        waitFrames(sink, beforeHello + 1, "PTY MUX_HELLO");
        byte[] helloResp = sink.lastPlain;
        if (sink.lastMode != NoOneConnector.MODE_HANDSHAKE || helloResp.length != 29) {
            throw new RuntimeException("PTY MUX_HELLO response mismatch");
        }
        int respFlags = ((helloResp[3] & 255) << 8) | (helloResp[4] & 255);
        if ((respFlags & 0x0020) == 0) {
            throw new RuntimeException("Java MUX_HELLO missing 0x0020 PTY flag: 0x" + Integer.toHexString(respFlags));
        }

        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodePtyOpen(80, 24, "", "", "xterm-256color", 1)), new Integer(now)})) {
            throw new RuntimeException("PTY open rejected");
        }
        long deadline = System.currentTimeMillis() + 10000L;
        String readyJson = null;
        while (readyJson == null && sink.resets == 0 && System.currentTimeMillis() < deadline) {
            java.util.List frames = sink.dataFramesSnapshot();
            for (int i = 0; i < frames.size(); i++) {
                byte[] f = (byte[]) frames.get(i);
                if (f.length > 0 && (f[0] & 255) == 0x00) {
                    readyJson = new String(f, 1, f.length - 1, "UTF-8");
                    break;
                }
            }
            if (readyJson == null) Thread.sleep(10L);
        }
        if (readyJson == null || readyJson.indexOf("\"pty_mode\"") < 0) {
            throw new RuntimeException("PTY ready frame missing or invalid: " + readyJson + " resets=" + sink.resets);
        }

        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_DATA, 0, 1, ptySubframe(1, "echo pty-interop-ok\r".getBytes("UTF-8"))), new Integer(now)})) {
            throw new RuntimeException("PTY echo input rejected");
        }
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_DATA, 0, 1, ptySubframe(1, "exit\r".getBytes("UTF-8"))), new Integer(now)})) {
            throw new RuntimeException("PTY exit input rejected");
        }
        waitTerminal(sink, "PTY stream");
        if (sink.resets != 0 || sink.fins != 1) {
            throw new RuntimeException("PTY stream did not close cleanly: fins=" + sink.fins + " resets=" + sink.resets);
        }
        ByteArrayOutputStream ptyOut = new ByteArrayOutputStream();
        boolean sawExit = false;
        int exitCode = -1;
        java.util.List frames = sink.dataFramesSnapshot();
        for (int i = 0; i < frames.size(); i++) {
            byte[] f = (byte[]) frames.get(i);
            if (f.length == 0) continue;
            int sub = f[0] & 255;
            if (sub == 0x01 && f.length > 1) {
                ptyOut.write(f, 1, f.length - 1);
            } else if (sub == 0x02 && f.length == 5) {
                sawExit = true;
                exitCode = ((f[1] & 255) << 24) | ((f[2] & 255) << 16) | ((f[3] & 255) << 8) | (f[4] & 255);
            }
        }
        String outText = new String(ptyOut.toByteArray(), "UTF-8");
        if (outText.indexOf("pty-interop-ok") < 0) {
            throw new RuntimeException("PTY output missing expected marker: " + outText);
        }
        if (!sawExit || exitCode != 0) {
            throw new RuntimeException("PTY exit subframe missing or non-zero: sawExit=" + sawExit + " exitCode=" + exitCode);
        }
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("PTY mux_close rejected");
    }

    private static void verifyControlFrames(byte[] psk, byte[] baseId, int now) throws Exception {
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = openSession(connector, psk, baseId, now, id);
        SessionCodec sc = sink.codec();
        int before = sink.frameCount();
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_KEEPALIVE, 0, 0, new byte[0]), new Integer(now)})) throw new RuntimeException("keepalive rejected");
        waitFrames(sink, before + 1, "keepalive");
        if (sink.lastMode != NoOneConnector.MODE_KEEPALIVE || sink.lastPlain.length != 0) throw new RuntimeException("keepalive response contract mismatch");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("echo", null)), new Integer(now)})) throw new RuntimeException("close test open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_CLOSE, 0, 1, new byte[0]), new Integer(now)})) throw new RuntimeException("close rejected");
        waitTerminal(sink, "control close");
        if (sink.lastPlain.length != 0) throw new RuntimeException("close response carries forbidden payload");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("control mux_close rejected");
    }

    private static void verifyUploadGuards(String temp, byte[] psk, byte[] baseId, int now) throws Exception {
        FileOutputStream existing = new FileOutputStream(temp + ".existing");
        existing.write(new byte[]{42});
        existing.close();
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = openSession(connector, psk, baseId, now, id);
        SessionCodec sc = sink.codec();
        Map args = new LinkedHashMap();
        args.put("path", temp + ".existing");
        args.put("overwrite", Boolean.FALSE);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("fs.upload", args)), new Integer(now)})) throw new RuntimeException("upload guard open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_DATA, 0, 1, new byte[]{7}), new Integer(now)})) throw new RuntimeException("upload guard data rejected");
        connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_CLOSE, 0, 1, new byte[0]), new Integer(now)});
        waitTerminal(sink, "upload guard");
        if (sink.resets != 1) throw new RuntimeException("overwrite=false did not reset");
        byte[] preserved = read(temp + ".existing");
        if (preserved.length != 1 || preserved[0] != 42) throw new RuntimeException("existing file content changed");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("upload guard mux_close rejected");
    }

    private static void verifyEchoAndSequence(byte[] psk, byte[] baseId, int now) throws Exception {
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = openSession(connector, psk, baseId, now, id);
        SessionCodec sc = sink.codec();
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("echo", null)), new Integer(now)})) throw new RuntimeException("echo open rejected");
        byte[] message = new byte[]{0, 1, 2, 3, (byte) 255};
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], sc.pack(NoOneConnector.MODE_DATA, 0, 1, message), new Integer(now)})) throw new RuntimeException("echo data rejected");
        byte[] close = sc.pack(NoOneConnector.MODE_CLOSE, 0, 1, new byte[0]);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], close, new Integer(now)})) throw new RuntimeException("echo close rejected");
        waitTerminal(sink, "echo");
        if (sink.fins != 1 || !java.util.Arrays.equals(message, sink.dataBytes())) throw new RuntimeException("echo content mismatch");
        if (connector.equals((Object) new Object[]{"mux_feed", id[0], close, new Integer(now)})) throw new RuntimeException("stream replay accepted");
        connector.equals((Object) new Object[]{"mux_close", id[0]});
    }

    private static long unarySequence;

    private static synchronized long nextSeq() {
        return ++unarySequence;
    }

    private static NoOneConnector stageConnector(byte[] psk, byte[] baseId, int now) throws Exception {
        NoOneConnector connector = new NoOneConnector(psk, baseId, 0);
        byte[] mux = read(System.getProperty("noone.test.mux", "internal/assets/dist/mux/NoOneMuxEngine.class"));
        Map request = new LinkedHashMap();
        request.put("op", "transport_stage");
        request.put("mux_payload", new byte[]{1});
        request.put("mux_sha256", NoOneConnector.sha256(new byte[]{1}));
        Map rejected = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        if (!"stage_failed".equals(rejected.get("error_code"))) throw new RuntimeException("invalid staged class accepted: " + rejected);
        request.put("mux_payload", mux);
        request.put("mux_sha256", NoOneConnector.sha256(mux));
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        if (!"ok".equals(response.get("status")) || !Boolean.TRUE.equals(response.get("stream_staged"))) throw new RuntimeException("transport_stage failed: " + response);
        return connector;
    }

    private static void verifyTransportStage(NoOneConnector connector, byte[] psk, byte[] baseId, int now) throws Exception {
        byte[] mux = read(System.getProperty("noone.test.mux", "internal/assets/dist/mux/NoOneMuxEngine.class"));
        Map request = new LinkedHashMap();
        request.put("op", "transport_stage");
        request.put("mux_payload", mux);
        if (!"digest_mismatch".equals(callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request).get("error_code"))) throw new RuntimeException("missing digest accepted");
        request.put("mux_sha256", new byte[32]);
        if (!"digest_mismatch".equals(callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request).get("error_code"))) throw new RuntimeException("invalid digest accepted");
        request.put("mux_sha256", NoOneConnector.sha256(mux));
        for (int i = 0; i < 2; i++) {
            Map staged = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
            if (!Boolean.TRUE.equals(staged.get("stream_staged")) || !Boolean.TRUE.equals(((Map) staged.get("capabilities")).get("stream_staged"))) throw new RuntimeException("stage idempotence failed: " + staged);
        }
        request = new LinkedHashMap();
        request.put("op", "transport_unstage");
        if (Boolean.TRUE.equals(callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request).get("stream_staged"))) throw new RuntimeException("transport_unstage did not clear state");
        if (connector.equals((Object) new Object[]{"mux_open", "http_duplex", new Object[1], new Sink(psk, baseId, new byte[16])})) throw new RuntimeException("stream remained active after unstage");
        stageConnector(connector, psk, baseId, now);
    }

    private static NoOneConnector stageConnector(NoOneConnector connector, byte[] psk, byte[] baseId, int now) throws Exception {
        byte[] mux = read(System.getProperty("noone.test.mux", "internal/assets/dist/mux/NoOneMuxEngine.class"));
        Map request = new LinkedHashMap();
        request.put("op", "transport_stage");
        request.put("mux_payload", mux);
        request.put("mux_sha256", NoOneConnector.sha256(mux));
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        if (!Boolean.TRUE.equals(response.get("stream_staged"))) throw new RuntimeException("restage failed: " + response);
        return connector;
    }

    private static Map callUnary(NoOneConnector connector, byte[] psk, byte[] baseId, int now, int mode, Map request) throws Exception {
        byte[] wire = packStateless(psk, baseId, now, mode, 0, NoOneConnector.encodeNTLV(request));
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", wire, holder, new Integer(now)})) throw new RuntimeException("unary request rejected");
        return decodeStatelessResponse(holder[0], psk, baseId);
    }

    private static void verifyHandshakeVersion(byte[] psk, byte[] baseId, int now) throws Exception {
        NoOneConnector connector = new NoOneConnector(psk, baseId, 0);
        Map request = new LinkedHashMap();
        request.put("ver", new Integer(1));
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_HANDSHAKE, request);
        if (!"error".equals(response.get("status")) || !"version_mismatch".equals(response.get("error_code"))) {
            throw new RuntimeException("handshake version was not validated: " + response);
        }
    }

    private static void verifyHostTracks(byte[] psk, byte[] baseId, int now) throws Exception {
        int[] flags = new int[]{0, 2, 4, 8, 16, 32, 64, 128};
        String[] tracks = new String[]{"", "java_servlet", "java_jakarta_servlet", "java_webflux", "java_netty", "java_raw_ws", "java_jsp", "java_jakarta_jsp"};
        for (int i = 0; i < flags.length; i++) {
            NoOneConnector connector = new NoOneConnector(psk, baseId, flags[i]);
            Map request = new LinkedHashMap();
            request.put("ver", new Integer(5));
            Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_HANDSHAKE, request);
            Map capabilities = (Map) response.get("capabilities");
            if (!tracks[i].equals(capabilities.get("host_track"))) throw new RuntimeException("host_track mismatch for flags " + flags[i] + ": " + capabilities);
            if (Boolean.TRUE.equals(capabilities.get("stream_staged"))) throw new RuntimeException("fresh connector is staged: " + capabilities);
            boolean websocket = flags[i] == 8 || flags[i] == 16 || flags[i] == 32;
            if (!Boolean.valueOf(websocket).equals(capabilities.get("websocket_upgrade"))) throw new RuntimeException("websocket capability mismatch: " + capabilities);
            boolean chunked = flags[i] != 0 && flags[i] != 32;
            if (!Boolean.valueOf(chunked).equals(capabilities.get("chunked_streaming"))) throw new RuntimeException("chunked capability mismatch: " + capabilities);
            if (flags[i] == 4 || flags[i] == 8 || flags[i] == 16 || flags[i] == 128) {
                if (!Boolean.TRUE.equals(capabilities.get("http2_trailers"))) throw new RuntimeException("HTTP/2 capability mismatch: " + capabilities);
            }
            if (flags[i] == 0 || flags[i] == 32) {
                if (!Boolean.FALSE.equals(capabilities.get("http2_trailers"))) throw new RuntimeException("unexpected HTTP/2 capability: " + capabilities);
            }
        }
    }

    private static void stagePlugin(NoOneConnector connector, byte[] psk, byte[] baseId, int now, String id, String path) throws Exception {
        Map request = new LinkedHashMap();
        request.put("op", "plugin_load");
        request.put("plugin_id", id);
        request.put("plugin_ver", "2.0.0");
        request.put("payload", read(path));
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        if (!"ok".equals(response.get("status"))) throw new RuntimeException("plugin load failed for " + id + ": " + response);
    }

    private static void verifyPluginStreams(String temp, byte[] psk, byte[] baseId, int now) throws Exception {
        File root = new File(temp + ".plugin-streams");
        if (!root.isDirectory() && !root.mkdirs()) throw new RuntimeException("cannot create plugin stream directory");
        File download = new File(root, "download.bin");
        byte[] expected = new byte[400002];
        for (int i = 0; i < expected.length; i++) expected[i] = (byte) (i * 17);
        FileOutputStream output = new FileOutputStream(download);
        output.write(expected);
        output.close();

        NoOneConnector connector = stageConnector(psk, baseId, now);
        String fsPath = System.getProperty("noone.test.fs.plugin", "internal/assets/dist/plugins/FsManagerPlugin.class");
        String cmdPath = System.getProperty("noone.test.cmd.plugin", "internal/assets/dist/plugins/CmdExecPlugin.class");
        stagePlugin(connector, psk, baseId, now, "fs.manager", fsPath);
        stagePlugin(connector, psk, baseId, now, "cmd.exec", cmdPath);
        verifyDeclarativeAPIs(connector, psk, baseId, now);

        Map exec = new LinkedHashMap();
        exec.put("op", "plugin_exec");
        exec.put("plugin_id", "fs.manager");
        exec.put("plugin_ver", "2.0.0");
        Map execArgs = new LinkedHashMap();
        execArgs.put("action", "read");
        execArgs.put("path", download.getAbsolutePath());
        execArgs.put("mode", "bytes");
        execArgs.put("limit", new Integer(128));
        execArgs.put("allowed_roots", java.util.Arrays.asList(new String[]{root.getAbsolutePath()}));
        exec.put("args", execArgs);
        Map execResponse = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, exec);
        Map execData = (Map) execResponse.get("data");
        if (!"ok".equals(execResponse.get("status")) || !(execData.get("content") instanceof byte[])) {
            throw new RuntimeException("connector list argument conversion failed: " + execResponse);
        }
        execArgs = new LinkedHashMap();
        execArgs.put("action", "write");
        execArgs.put("path", download.getAbsolutePath());
        execArgs.put("content", new byte[]{1});
        execArgs.put("overwrite", Boolean.FALSE);
        execArgs.put("allowed_roots", java.util.Arrays.asList(new String[]{root.getAbsolutePath()}));
        exec.put("args", execArgs);
        execResponse = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, exec);
        execData = (Map) execResponse.get("data");
        if (!"0".equals(stringValue(execData.get("ok"))) || !"already_exists".equals(stringValue(execData.get("error_code")))) {
            throw new RuntimeException("connector Boolean argument conversion failed: " + execResponse);
        }

        Object[] downloadId = new Object[1];
        Sink downloadSink = openSession(connector, psk, baseId, now, downloadId);
        SessionCodec dlSc = downloadSink.codec();
        Map openArgs = new LinkedHashMap();
        openArgs.put("path", download.getAbsolutePath());
        openArgs.put("allowed_roots", root.getAbsolutePath());
        if (!connector.equals((Object) new Object[]{"mux_feed", downloadId[0], dlSc.pack(NoOneConnector.MODE_OPEN, 0, 1, encodeGenericOpen("fs.download", openArgs)), new Integer(now)})) throw new RuntimeException("plugin download open rejected");
        pumpDownload(connector, downloadId[0], downloadSink, dlSc, 1, now);
        if (downloadSink.resets != 0 || !java.util.Arrays.equals(expected, downloadSink.dataBytes())) throw new RuntimeException("plugin download content mismatch");

        File upload = new File(root, "upload.bin");
        Object[] uploadId = new Object[1];
        Sink uploadSink = openSession(connector, psk, baseId, now, uploadId);
        SessionCodec ulSc = uploadSink.codec();
        openArgs = new LinkedHashMap();
        openArgs.put("path", upload.getAbsolutePath());
        openArgs.put("allowed_roots", root.getAbsolutePath());
        openArgs.put("overwrite", Boolean.TRUE);
        openArgs.put("sha256", encodeHex(NoOneConnector.sha256(expected)));
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], ulSc.pack(NoOneConnector.MODE_OPEN, 0, 3, encodeGenericOpen("fs.upload", openArgs)), new Integer(now)})) throw new RuntimeException("plugin upload open rejected");
        sendUpload(connector, uploadId[0], uploadSink, ulSc, 3, now, expected);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], ulSc.pack(NoOneConnector.MODE_CLOSE, 0, 3, new byte[0]), new Integer(now)})) throw new RuntimeException("plugin upload close rejected");
        waitTerminal(uploadSink, "plugin upload");
        if (uploadSink.resets != 0 || !java.util.Arrays.equals(expected, read(upload.getAbsolutePath()))) throw new RuntimeException("plugin upload content mismatch");
        if (uploadSink.lastPlain.length != 0) throw new RuntimeException("plugin upload close carries forbidden payload");

        Object[] commandId = new Object[1];
        Sink commandSink = openSession(connector, psk, baseId, now, commandId);
        SessionCodec cmdSc = commandSink.codec();
        openArgs = new LinkedHashMap();
        openArgs.put("cmd", "printf java-stdout; printf java-stderr >&2");
        openArgs.put("cwd", root.getAbsolutePath());
        openArgs.put("shell", "sh");
        if (!connector.equals((Object) new Object[]{"mux_feed", commandId[0], cmdSc.pack(NoOneConnector.MODE_OPEN, 0, 5, encodeGenericOpen("cmd.exec", openArgs)), new Integer(now)})) throw new RuntimeException("command stream open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", commandId[0], cmdSc.pack(NoOneConnector.MODE_CLOSE, 0, 5, new byte[0]), new Integer(now)})) throw new RuntimeException("command stream close rejected");
        waitTerminal(commandSink, "command stream");
        String commandOutput = new String(commandSink.dataBytes(), "UTF-8");
        if (commandSink.resets != 0 || commandOutput.indexOf("java-stdout") < 0 || commandOutput.indexOf("java-stderr") < 0) throw new RuntimeException("command stream output mismatch: " + commandOutput);

        Object[] deniedId = new Object[1];
        Sink deniedSink = openSession(connector, psk, baseId, now, deniedId);
        SessionCodec deniedSc = deniedSink.codec();
        openArgs = new LinkedHashMap();
        openArgs.put("path", download.getAbsolutePath());
        openArgs.put("allowed_roots", new File(root, "other-root").getAbsolutePath());
        if (!connector.equals((Object) new Object[]{"mux_feed", deniedId[0], deniedSc.pack(NoOneConnector.MODE_OPEN, 0, 7, encodeGenericOpen("fs.download", openArgs)), new Integer(now)})) throw new RuntimeException("denied stream open rejected");
        waitTerminal(deniedSink, "allowed_roots denial");
        if (deniedSink.resets != 1 || deniedSink.dataSize() != 0) throw new RuntimeException("plugin stream ignored allowed_roots");

        connector.equals((Object) new Object[]{"mux_close", downloadId[0]});
        connector.equals((Object) new Object[]{"mux_close", uploadId[0]});
        connector.equals((Object) new Object[]{"mux_close", commandId[0]});
        connector.equals((Object) new Object[]{"mux_close", deniedId[0]});
    }

    private static void pumpDownload(NoOneConnector connector, Object sessionId, Sink sink, SessionCodec sc, int streamId, int now) throws Exception {
        int credited = 0;
        long deadline = System.currentTimeMillis() + 10000L;
        while (sink.fins == 0 && sink.resets == 0 && System.currentTimeMillis() < deadline) {
            int received = sink.dataSize();
            if (received > credited) {
                int increment = received - credited;
                byte[] update = new byte[]{(byte) (increment >>> 24), (byte) (increment >>> 16), (byte) (increment >>> 8), (byte) increment};
                if (!connector.equals((Object) new Object[]{"mux_feed", sessionId, sc.pack(MODE_WINDOW, 0, streamId, update), new Integer(now)})) throw new RuntimeException("download window rejected");
                credited = received;
            } else Thread.sleep(5L);
        }
        waitTerminal(sink, "download");
    }

    private static void sendUpload(NoOneConnector connector, Object sessionId, Sink sink, SessionCodec sc, int streamId, int now, byte[] expected) throws Exception {
        int offset = 0;
        long deadline = System.currentTimeMillis() + 10000L;
        while (offset < expected.length) {
            int count = Math.min(65536, expected.length - offset);
            while (offset - sink.windowCredit() + count > INITIAL_WINDOW && sink.resets == 0 && System.currentTimeMillis() < deadline) Thread.sleep(5L);
            if (sink.resets != 0 || System.currentTimeMillis() >= deadline) throw new RuntimeException("upload flow control stalled");
            if (!connector.equals((Object) new Object[]{"mux_feed", sessionId, sc.pack(NoOneConnector.MODE_DATA, 0, streamId, slice(expected, offset, count)), new Integer(now)})) throw new RuntimeException("upload data rejected at offset " + offset);
            offset += count;
        }
    }

    private static void verifyDeclarativeAPIs(NoOneConnector connector, byte[] psk, byte[] baseId, int now) throws Exception {
        Map request = new LinkedHashMap();
        request.put("op", "api.call");
        request.put("method", "sys.env_probe");
        request.put("args", new LinkedHashMap());
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        Map data = (Map) response.get("data");
        if (!(data.get("environment") instanceof Map) || !(data.get("env") instanceof Map) || !(data.get("memory_bytes") instanceof Number) || data.get("temp_dir") == null) {
            throw new RuntimeException("sys.env_probe fields mismatch: " + response);
        }
    }

    private static void waitTerminal(Sink sink, String operation) throws Exception {
        long deadline = System.currentTimeMillis() + 10000L;
        while (sink.fins == 0 && sink.resets == 0 && System.currentTimeMillis() < deadline) Thread.sleep(5L);
        if (sink.fins == 0 && sink.resets == 0) throw new RuntimeException(operation + " timed out");
    }

    private static void waitFrames(Sink sink, int target, String operation) throws Exception {
        long deadline = System.currentTimeMillis() + 5000L;
        while (sink.frameCount() < target && System.currentTimeMillis() < deadline) Thread.sleep(5L);
        if (sink.frameCount() < target) throw new RuntimeException(operation + " timed out");
    }

    private static String stringValue(Object value) throws Exception {
        return value instanceof byte[] ? new String((byte[]) value, "UTF-8") : String.valueOf(value);
    }

    private static String encodeHex(byte[] data) {
        char[] digits = "0123456789abcdef".toCharArray();
        char[] out = new char[data.length * 2];
        for (int i = 0; i < data.length; i++) {
            out[i * 2] = digits[(data[i] >>> 4) & 15];
            out[i * 2 + 1] = digits[data[i] & 15];
        }
        return new String(out);
    }

    private static byte[] aesCtr(byte[] key16, byte[] nonce12, byte[] data) throws Exception {
        if (data.length == 0) return new byte[0];
        byte[] iv = new byte[16];
        System.arraycopy(nonce12, 0, iv, 0, 12);
        iv[15] = 1;
        Cipher cipher = Cipher.getInstance("AES/CTR/NoPadding");
        cipher.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(key16, "AES"), new IvParameterSpec(iv));
        return cipher.doFinal(data);
    }

    private static Map decodeStatelessResponse(byte[] wire, byte[] psk, byte[] baseId) throws Exception {
        return NoOneConnector.decodeMap(decryptStateless(wire, psk, baseId, true));
    }

    private static byte[] gunzipIfNeeded(byte[] plain, boolean compressed) throws Exception {
        if (!compressed || plain == null || plain.length == 0) return plain;
        java.util.zip.GZIPInputStream gis = new java.util.zip.GZIPInputStream(new java.io.ByteArrayInputStream(plain));
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = gis.read(buf)) != -1) bos.write(buf, 0, n);
        gis.close();
        return bos.toByteArray();
    }

    private static byte[] buildAAD(int domain, int dir, int suite, int bodyLen, byte[] outer) {
        byte[] aad = new byte[19];
        aad[0] = (byte) domain; aad[1] = (byte) dir; aad[2] = (byte) suite;
        aad[3] = (byte) (bodyLen >>> 24); aad[4] = (byte) (bodyLen >>> 16); aad[5] = (byte) (bodyLen >>> 8); aad[6] = (byte) bodyLen;
        System.arraycopy(outer, 0, aad, 7, 12);
        return aad;
    }

    private static byte[] decryptStateless(byte[] wire, byte[] psk, byte[] baseId, boolean inbound) throws Exception {
        byte[] prk = NoOneConnector.hmacSha256(baseId, psk);
        byte[] enc = slice(NoOneConnector.hmacSha256(prk, (inbound ? "nnep5/e2c/enc\u0001" : "nnep5/c2e/enc\u0001").getBytes("ISO-8859-1")), 0, 16);
        byte[] outer = slice(wire, 0, 12);
        byte[] encrypted = slice(wire, 12, wire.length - 28);
        byte[] inner = aesCtr(enc, outer, encrypted);
        return gunzipIfNeeded(slice(inner, 48, inner.length - 48), (inner[3] & 8) != 0);
    }

    private static byte[] packStateless(byte[] psk, byte[] baseId, int now, int mode, int flags, byte[] plain) throws Exception {
        byte[] prk = NoOneConnector.hmacSha256(baseId, psk);
        byte[] magic = NoOneConnector.hmacSha256(prk, "nnep5/magic\u0001".getBytes("ISO-8859-1"));
        byte[] enc = slice(NoOneConnector.hmacSha256(prk, "nnep5/c2e/enc\u0001".getBytes("ISO-8859-1")), 0, 16);
        byte[] mac = NoOneConnector.hmacSha256(prk, "nnep5/c2e/mac\u0001".getBytes("ISO-8859-1"));
        long seq = nextSeq();
        byte[] inner = new byte[48 + plain.length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = (byte) (0x50 | mode); inner[3] = (byte) flags; inner[4] = SUITE_CTR_HMAC;
        inner[5] = (byte) (plain.length >>> 16); inner[6] = (byte) (plain.length >>> 8); inner[7] = (byte) plain.length;
        System.arraycopy(baseId, 0, inner, 8, 12);
        inner[24] = (byte) (now >>> 24); inner[25] = (byte) (now >>> 16); inner[26] = (byte) (now >>> 8); inner[27] = (byte) now;
        inner[28] = (byte) (seq >>> 56); inner[29] = (byte) (seq >>> 48); inner[30] = (byte) (seq >>> 40); inner[31] = (byte) (seq >>> 32);
        inner[32] = (byte) (seq >>> 24); inner[33] = (byte) (seq >>> 16); inner[34] = (byte) (seq >>> 8); inner[35] = (byte) seq;
        inner[36] = 1;
        System.arraycopy(plain, 0, inner, 48, plain.length);
        byte[] outer = new byte[12];
        for (int i = 0; i < 12; i++) outer[i] = (byte) (seq * 17 + i + 3);
        byte[] encrypted = aesCtr(enc, outer, inner);
        byte[] aad = buildAAD(0x50, 0, SUITE_CTR_HMAC, encrypted.length, outer);
        byte[] macInput = new byte[aad.length + encrypted.length];
        System.arraycopy(aad, 0, macInput, 0, aad.length);
        System.arraycopy(encrypted, 0, macInput, aad.length, encrypted.length);
        byte[] tag = NoOneConnector.hmacSha256(mac, macInput);
        byte[] out = new byte[12 + encrypted.length + 16];
        System.arraycopy(outer, 0, out, 0, 12);
        System.arraycopy(encrypted, 0, out, 12, encrypted.length);
        System.arraycopy(tag, 0, out, 12 + encrypted.length, 16);
        return out;
    }

    private static byte[] expandWithSeed(byte[] prk, String label, byte[] seed) throws Exception {
        byte[] lb = label.getBytes("ISO-8859-1");
        byte[] buf = new byte[lb.length + seed.length];
        System.arraycopy(lb, 0, buf, 0, lb.length);
        System.arraycopy(seed, 0, buf, lb.length, seed.length);
        return NoOneConnector.hmacSha256(prk, buf);
    }

    private static byte[] xorNonce(byte[] iv, long seq) {
        byte[] out = new byte[12];
        System.arraycopy(iv, 0, out, 0, 12);
        for (int i = 0; i < 8; i++) {
            out[4 + i] ^= (byte) (seq >>> (56 - i * 8));
        }
        return out;
    }

    private static byte[] slice(byte[] source, int at, int len) {
        byte[] out = new byte[len];
        System.arraycopy(source, at, out, 0, len);
        return out;
    }

    private static final class SessionCodec {
        final byte[] c2eEnc, c2eMac, c2eIv, c2eHdr, c2eHdrIv;
        final byte[] e2cEnc, e2cMac, e2cIv, e2cHdr, e2cHdrIv;
        long c2eSeq;
        long e2cSeq;

        SessionCodec(byte[] psk, byte[] baseId, byte[] clientSalt, byte[] serverSalt) throws Exception {
            byte[] prk = NoOneConnector.hmacSha256(baseId, psk);
            byte[] seed = new byte[32];
            System.arraycopy(clientSalt, 0, seed, 0, 16);
            System.arraycopy(serverSalt, 0, seed, 16, 16);
            c2eEnc = slice(expandWithSeed(prk, "nnep5/sess/c2e/enc", seed), 0, 16);
            c2eMac = expandWithSeed(prk, "nnep5/sess/c2e/mac", seed);
            c2eIv = slice(expandWithSeed(prk, "nnep5/sess/c2e/iv", seed), 0, 12);
            c2eHdr = slice(expandWithSeed(prk, "nnep5/sess/c2e/hdr", seed), 0, 16);
            c2eHdrIv = slice(expandWithSeed(prk, "nnep5/sess/c2e/hiv", seed), 0, 12);
            e2cEnc = slice(expandWithSeed(prk, "nnep5/sess/e2c/enc", seed), 0, 16);
            e2cMac = expandWithSeed(prk, "nnep5/sess/e2c/mac", seed);
            e2cIv = slice(expandWithSeed(prk, "nnep5/sess/e2c/iv", seed), 0, 12);
            e2cHdr = slice(expandWithSeed(prk, "nnep5/sess/e2c/hdr", seed), 0, 16);
            e2cHdrIv = slice(expandWithSeed(prk, "nnep5/sess/e2c/hiv", seed), 0, 12);
        }

        private static byte[] headerMask(byte[] hdrKey16, byte[] hdrIv12, long seq) throws Exception {
            byte[] blk = new byte[16];
            System.arraycopy(xorNonce(hdrIv12, seq), 0, blk, 0, 12);
            blk[15] = 1;
            Cipher ecb = Cipher.getInstance("AES/ECB/NoPadding");
            ecb.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(hdrKey16, "AES"));
            return ecb.doFinal(blk);
        }

        synchronized byte[] pack(int mode, int flags, int streamId, byte[] plain) throws Exception {
            long seq = c2eSeq++;
            byte[] out = new byte[25 + plain.length];
            out[0] = (byte) ((mode << 4) | (flags & 15));
            out[1] = (byte) (streamId >>> 24); out[2] = (byte) (streamId >>> 16);
            out[3] = (byte) (streamId >>> 8); out[4] = (byte) streamId;
            out[5] = (byte) (plain.length >>> 24); out[6] = (byte) (plain.length >>> 16);
            out[7] = (byte) (plain.length >>> 8); out[8] = (byte) plain.length;
            byte[] mask = headerMask(c2eHdr, c2eHdrIv, seq);
            for (int i = 0; i < 9; i++) out[i] ^= mask[i];
            byte[] nonce = xorNonce(c2eIv, seq);
            byte[] ct = aesCtr(c2eEnc, nonce, plain);
            System.arraycopy(ct, 0, out, 9, ct.length);
            byte[] macInput = new byte[12 + 9 + ct.length];
            System.arraycopy(nonce, 0, macInput, 0, 12);
            System.arraycopy(out, 0, macInput, 12, 9 + ct.length);
            byte[] tag = NoOneConnector.hmacSha256(c2eMac, macInput);
            System.arraycopy(tag, 0, out, 9 + ct.length, 16);
            return out;
        }

        synchronized byte[] unpack(byte[] frame, int[] modeOut) throws Exception {
            long seq = e2cSeq++;
            byte[] mask = headerMask(e2cHdr, e2cHdrIv, seq);
            int firstByte = (frame[0] ^ mask[0]) & 255;
            if (modeOut != null) modeOut[0] = (firstByte >>> 4) & 15;
            byte[] nonce = xorNonce(e2cIv, seq);
            int ctLen = frame.length - 25;
            byte[] macInput = new byte[12 + 9 + ctLen];
            System.arraycopy(nonce, 0, macInput, 0, 12);
            System.arraycopy(frame, 0, macInput, 12, 9 + ctLen);
            byte[] tag = NoOneConnector.hmacSha256(e2cMac, macInput);
            for (int i = 0; i < 16; i++) {
                if (tag[i] != frame[9 + ctLen + i]) throw new RuntimeException("e2c session tag mismatch at seq " + seq);
            }
            return gunzipIfNeeded(aesCtr(e2cEnc, nonce, slice(frame, 9, ctLen)), (firstByte & 8) != 0);
        }
    }

    public static final class Sink {
        private final byte[] psk;
        private final byte[] baseId;
        private final byte[] clientSalt;
        private SessionCodec codec;
        private final ByteArrayOutputStream data = new ByteArrayOutputStream();
        private final java.util.List dataFrames = new java.util.ArrayList();
        public volatile int fins;
        public volatile int frames;
        public volatile int resets;
        public volatile int lastMode;
        public volatile byte[] lastPlain = new byte[0];
        private int credit;

        public Sink(byte[] psk, byte[] baseId, byte[] clientSalt) {
            this.psk = psk;
            this.baseId = baseId;
            this.clientSalt = clientSalt;
        }

        public synchronized SessionCodec codec() { return codec; }
        public synchronized int dataSize() { return data.size(); }
        public synchronized byte[] dataBytes() { return data.toByteArray(); }
        public synchronized java.util.List dataFramesSnapshot() { return new java.util.ArrayList(dataFrames); }
        public synchronized int frameCount() { return frames; }
        public synchronized int windowCredit() { return credit; }

        public synchronized boolean equals(Object obj) {
            if (!(obj instanceof Object[])) return false;
            Object[] call = (Object[]) obj;
            if ("mux_eof".equals(call[0])) return true;
            if (!"mux_write".equals(call[0])) return false;
            try {
                byte[] wire = (byte[]) call[1];
                if (codec == null) {
                    Map hs = decodeStatelessResponse(wire, psk, baseId);
                    if (!"ok".equals(hs.get("status"))) return false;
                    byte[] serverSalt = (byte[]) hs.get("server_salt");
                    codec = new SessionCodec(psk, baseId, clientSalt, serverSalt);
                    return true;
                }
                frames++;
                int[] modeOut = new int[1];
                byte[] plain = codec.unpack(wire, modeOut);
                int mode = modeOut[0];
                lastMode = mode;
                lastPlain = plain;
                if (mode == NoOneConnector.MODE_DATA) {
                    data.write(plain);
                    dataFrames.add(plain);
                }
                if (mode == MODE_WINDOW) {
                    credit += ((plain[0] & 255) << 24) | ((plain[1] & 255) << 16) | ((plain[2] & 255) << 8) | (plain[3] & 255);
                }
                if (mode == NoOneConnector.MODE_CLOSE) fins++;
                if (mode == NoOneConnector.MODE_RESET) resets++;
                return true;
            } catch (Exception e) {
                e.printStackTrace();
                return false;
            }
        }
    }
}
