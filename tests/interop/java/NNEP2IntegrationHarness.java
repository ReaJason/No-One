import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.util.LinkedHashMap;
import java.util.Map;

public final class NNEP2IntegrationHarness {
    private static final int INITIAL_WINDOW = 262144;
    private static final int MODE_WINDOW = 4;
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
        Class cls = Class.forName("NoOneConnector");
        String json = new String(read(args[0]), "UTF8");
        byte[] psk = hex(json(json, "psk_hex"));
        byte[] baseId = hex(json(json, "site_base_id_hex"));
        NoOneConnector connector = new NoOneConnector(psk, baseId, 0);
        int now = number(json, "timestamp_unix");
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", hex(json(json, "handshake_req_wire_hex")), holder, new Integer(now)})) throw new RuntimeException("handshake rejected");
        Map capabilities = decodeResponse(holder[0], psk, baseId);
        if (!"ok".equals(capabilities.get("status")) || !(capabilities.get("runtime") instanceof Map)) throw new RuntimeException("invalid handshake");
        if (!connector.equals((Object) new Object[]{"frame", hex(json(json, "unary_echo_req_wire_hex")), holder, new Integer(now)})) throw new RuntimeException("echo rejected");
        Map response = decodeResponse(holder[0], psk, baseId);
        if (!(response.get("meta") instanceof Map)) throw new RuntimeException("nested echo response missing");
        if (connector.equals((Object) new Object[]{"mux_open", "http_duplex", new Object[1], new Sink(psk, baseId)})) throw new RuntimeException("stream opened before transport_stage");
        verifyTransportStage(connector, psk, baseId, now);

        String temp = new File(args[1]).getAbsolutePath();
        byte[] expected = new byte[400002];
        for (int i = 0; i < expected.length; i++) expected[i] = (byte) (i * 31);
        FileOutputStream file = new FileOutputStream(temp);
        file.write(expected);
        file.close();
        if (new File(temp).length() != expected.length) throw new RuntimeException("download fixture was not committed");
        Object[] id = new Object[1];
        Sink sink = new Sink(psk, baseId);
        byte[] salt = hex(json(json, "epoch_salt_hex"));
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", id, sink})) throw new RuntimeException("mux_open rejected");
        Map open = new LinkedHashMap();
        open.put("target", "fs.download");
        Map openArgs = new LinkedHashMap();
        openArgs.put("path", temp);
        open.put("args", openArgs);
        String[] goFrames = new String(read(args[2]), "UTF8").trim().split("\\n");
        byte[] openWire = hex(goFrames[0]);
        Map framedOpen = NoOneConnector.decodeMap(decrypt(openWire, psk, baseId, false));
        String framedPath = stringValue(((Map) framedOpen.get("args")).get("path"));
        if (!temp.equals(framedPath)) throw new RuntimeException("download fixture path mismatch: " + framedPath + " != " + temp);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], openWire, new Integer(now)})) throw new RuntimeException("mux stream download failed");
        long nextSequence = 2L;
        while (sink.fins == 0) {
            int increment = expected.length - sink.data.size();
            if (increment <= 0) throw new RuntimeException("download stalled after window exhaustion");
            byte[] update = new byte[]{(byte) (increment >>> 24), (byte) (increment >>> 16), (byte) (increment >>> 8), (byte) increment};
            byte[] updateWire = hex(goFrames[(int) nextSequence - 1]);
            if (!connector.equals((Object) new Object[]{"mux_feed", id[0], updateWire, new Integer(now)})) throw new RuntimeException("window resume failed frames=" + sink.frames + " bytes=" + sink.data.size() + " fins=" + sink.fins + " resets=" + sink.resets + " detail=" + NoOneConnector.decodeMap(decrypt(sink.last, psk, baseId, true)));
        }
        if (sink.data.size() != expected.length || sink.fins != 1) throw new RuntimeException("download framing mismatch size=" + sink.data.size() + " fins=" + sink.fins);
        byte[] actual = sink.data.toByteArray();
        for (int i = 0; i < expected.length; i++) if (actual[i] != expected[i]) throw new RuntimeException("download content mismatch");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("mux_close rejected");

        String upload = temp + ".upload";
        new File(upload).delete();
        if (new File(upload).exists()) throw new RuntimeException("upload fixture cleanup failed");
        Object[] uploadId = new Object[1];
        Sink uploadSink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", uploadId, uploadSink})) throw new RuntimeException("upload mux_open rejected");
        Map uploadOpen = new LinkedHashMap();
        uploadOpen.put("target", "fs.upload");
        Map uploadArgs = new LinkedHashMap();
        uploadArgs.put("path", upload);
        uploadOpen.put("args", uploadArgs);
        Map framedUpload = NoOneConnector.decodeMap(decrypt(hex(goFrames[3]), psk, baseId, false));
        String framedUploadPath = stringValue(((Map) framedUpload.get("args")).get("path"));
        if (!upload.equals(framedUploadPath)) throw new RuntimeException("upload fixture path mismatch: " + framedUploadPath + " != " + upload);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], hex(goFrames[3]), new Integer(now)})) throw new RuntimeException("upload open rejected");
        for (int i = 4; i < goFrames.length - 1; i++) {
            if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], hex(goFrames[i]), new Integer(now)})) throw new RuntimeException("upload data rejected at frame " + i + " detail=" + NoOneConnector.decodeMap(decrypt(uploadSink.last, psk, baseId, true)));
            if (uploadSink.resets != 0) throw new RuntimeException("upload reset at data frame " + i + " detail=" + NoOneConnector.decodeMap(decrypt(uploadSink.last, psk, baseId, true)));
        }
        byte[] fin = hex(goFrames[goFrames.length - 1]);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], fin, new Integer(now)})) throw new RuntimeException("upload close rejected");
        if (!new File(upload).isFile()) throw new RuntimeException("upload was not committed; resets=" + uploadSink.resets + " detail=" + NoOneConnector.decodeMap(decrypt(uploadSink.last, psk, baseId, true)));
        byte[] uploaded = read(upload);
        if (!java.util.Arrays.equals(expected, uploaded)) throw new RuntimeException("upload content mismatch");
        Map uploadResult = NoOneConnector.decodeMap(uploadSink.data.toByteArray());
        if (((Number) uploadResult.get("size")).longValue() != expected.length) throw new RuntimeException("upload cumulative size mismatch");
        if (!encodeHex(NoOneConnector.sha256(expected)).equals(uploadResult.get("sha256"))) throw new RuntimeException("upload digest mismatch");
        if (decrypt(uploadSink.last, psk, baseId, true).length != 0) throw new RuntimeException("upload close carries forbidden payload");
        verifyEchoAndSequence(psk, baseId, salt, now);
        verifyControlFrames(psk, baseId, salt, now);
        verifyUploadGuards(temp, psk, baseId, salt, now);
        verifyHandshakeVersion(psk, baseId, now);
        verifyHostTracks(psk, baseId, now);
        verifyPluginStreams(temp, psk, baseId, now);
        System.out.println("Verified NNEP/2.0 handshake, nested RPC, window-resumed download, upload, echo and sequence guard");
    }

    private static void verifyControlFrames(byte[] psk, byte[] baseId, byte[] salt, int now) throws Exception {
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", id, sink})) throw new RuntimeException("control mux_open rejected");
        byte[] keepaliveTimestamp = new byte[]{(byte) (now >>> 24), (byte) (now >>> 16), (byte) (now >>> 8), (byte) now};
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, keepaliveTimestamp, 1, NoOneConnector.MODE_KEEPALIVE, 0, new byte[0]), new Integer(now)})) throw new RuntimeException("keepalive rejected");
        if (sink.frames < 2 || (sink.last[2] & 15) != NoOneConnector.MODE_KEEPALIVE || decrypt(sink.last, psk, baseId, true).length != 0) throw new RuntimeException("keepalive response contract mismatch");
        Map closeRequest = new LinkedHashMap();
        closeRequest.put("target", "echo");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, salt, 1, NoOneConnector.MODE_OPEN, 1, NoOneConnector.encodeNTLV(closeRequest)), new Integer(now)})) throw new RuntimeException("close test open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, salt, 2, NoOneConnector.MODE_CLOSE, 1, new byte[0]), new Integer(now)})) throw new RuntimeException("close rejected");
        if (decrypt(sink.last, psk, baseId, true).length != 0) throw new RuntimeException("close response carries forbidden payload");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("control mux_close rejected");
    }

    private static void verifyUploadGuards(String temp, byte[] psk, byte[] baseId, byte[] salt, int now) throws Exception {
        FileOutputStream existing = new FileOutputStream(temp + ".existing");
        existing.write(new byte[]{42});
        existing.close();
        NoOneConnector connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", id, sink})) throw new RuntimeException("upload guard mux_open rejected");
        Map open = new LinkedHashMap();
        open.put("target", "fs.upload");
        Map args = new LinkedHashMap();
        args.put("path", temp + ".existing");
        args.put("overwrite", Boolean.FALSE);
        open.put("args", args);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, salt, 1, NoOneConnector.MODE_OPEN, 1, NoOneConnector.encodeNTLV(open)), new Integer(now)})) throw new RuntimeException("upload guard open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, salt, 2, NoOneConnector.MODE_DATA, 1, new byte[]{7}), new Integer(now)})) throw new RuntimeException("upload guard data rejected");
        connector.equals((Object) new Object[]{"mux_feed", id[0], packRequest(psk, baseId, salt, 3, NoOneConnector.MODE_CLOSE, 1, new byte[0]), new Integer(now)});
        if ((sink.last[2] & 15) != NoOneConnector.MODE_RESET) throw new RuntimeException("overwrite=false replaced an existing file");
        byte[] preserved = read(temp + ".existing");
        if (preserved.length != 1 || preserved[0] != 42) throw new RuntimeException("existing file content changed");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("upload guard mux_close rejected");
    }

    private static void verifyEchoAndSequence(byte[] psk, byte[] baseId, byte[] salt, int now) throws Exception {
        Object connector = stageConnector(psk, baseId, now);
        Object[] id = new Object[1];
        Sink sink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", id, sink})) throw new RuntimeException("echo mux_open rejected");
        Map open = new LinkedHashMap();
        open.put("target", "echo");
        byte[] openWire = packRequest(psk, baseId, salt, 1L, NoOneConnector.MODE_OPEN, 1, NoOneConnector.encodeNTLV(open));
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], openWire, new Integer(now)})) throw new RuntimeException("echo open rejected");
        byte[] message = new byte[]{0, 1, 2, 3, (byte) 255};
        byte[] data = packRequest(psk, baseId, salt, 2L, NoOneConnector.MODE_DATA, 1, message);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], data, new Integer(now)})) throw new RuntimeException("echo data rejected");
        if (!java.util.Arrays.equals(message, sink.data.toByteArray())) throw new RuntimeException("echo content mismatch");
        byte[] close = packRequest(psk, baseId, salt, 3L, NoOneConnector.MODE_CLOSE, 1, new byte[0]);
        if (!connector.equals((Object) new Object[]{"mux_feed", id[0], close, new Integer(now)}) || sink.fins != 1) throw new RuntimeException("echo close rejected");
        if (connector.equals((Object) new Object[]{"mux_feed", id[0], close, new Integer(now)})) throw new RuntimeException("stream replay accepted");
        if (!connector.equals((Object) new Object[]{"mux_close", id[0]})) throw new RuntimeException("echo mux_close rejected");
    }

    private static long unarySequence;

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
        if (connector.equals((Object) new Object[]{"mux_open", "http_duplex", new Object[1], new Sink(psk, baseId)})) throw new RuntimeException("stream remained active after unstage");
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
        byte[] timestamp = new byte[]{(byte) (now >>> 24), (byte) (now >>> 16), (byte) (now >>> 8), (byte) now};
        long sequence;
        synchronized (NNEP2IntegrationHarness.class) { sequence = ++unarySequence; }
        byte[] wire = packRequest(psk, baseId, timestamp, sequence, mode, 0, NoOneConnector.encodeNTLV(request));
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", wire, holder, new Integer(now)})) throw new RuntimeException("unary request rejected");
        return decodeResponse(holder[0], psk, baseId);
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
            request.put("ver", new Integer(2));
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
        verifyDeclarativeAPIs(connector, psk, baseId, now, download, expected.length);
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
        byte[] peerSalt = new byte[]{9, 8, 7, 6};

        Object[] downloadId = new Object[1];
        Sink downloadSink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", downloadId, downloadSink})) throw new RuntimeException("plugin download mux_open rejected");
        Map open = new LinkedHashMap();
        open.put("target", "fs.download");
        Map openArgs = new LinkedHashMap();
        openArgs.put("path", download.getAbsolutePath());
        openArgs.put("allowed_roots", root.getAbsolutePath());
        open.put("args", openArgs);
        if (!connector.equals((Object) new Object[]{"mux_feed", downloadId[0], packRequest(psk, baseId, peerSalt, 1, NoOneConnector.MODE_OPEN, 1, NoOneConnector.encodeNTLV(open)), new Integer(now)})) throw new RuntimeException("plugin download open rejected");
        pumpPluginDownload(connector, downloadId[0], downloadSink, psk, baseId, peerSalt, now);
        if (downloadSink.resets != 0 || !java.util.Arrays.equals(expected, downloadSink.data.toByteArray())) throw new RuntimeException("plugin download content mismatch");

        File upload = new File(root, "upload.bin");
        Object[] uploadId = new Object[1];
        Sink uploadSink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", uploadId, uploadSink})) throw new RuntimeException("plugin upload mux_open rejected");
        open = new LinkedHashMap();
        open.put("target", "fs.upload");
        openArgs = new LinkedHashMap();
        openArgs.put("path", upload.getAbsolutePath());
        openArgs.put("allowed_roots", root.getAbsolutePath());
        openArgs.put("overwrite", Boolean.TRUE);
        openArgs.put("sha256", encodeHex(NoOneConnector.sha256(expected)));
        open.put("args", openArgs);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], packRequest(psk, baseId, peerSalt, 1, NoOneConnector.MODE_OPEN, 3, NoOneConnector.encodeNTLV(open)), new Integer(now)})) throw new RuntimeException("plugin upload open rejected");
        long uploadSequence = sendPluginUpload(connector, uploadId[0], uploadSink, psk, baseId, peerSalt, now, expected);
        if (!connector.equals((Object) new Object[]{"mux_feed", uploadId[0], packRequest(psk, baseId, peerSalt, uploadSequence, NoOneConnector.MODE_CLOSE, 3, new byte[0]), new Integer(now)})) throw new RuntimeException("plugin upload close rejected");
        waitTerminal(uploadSink, "plugin upload");
        if (uploadSink.resets != 0 || !java.util.Arrays.equals(expected, read(upload.getAbsolutePath()))) throw new RuntimeException("plugin upload content mismatch");
        if (decrypt(uploadSink.last, psk, baseId, true).length != 0) throw new RuntimeException("plugin upload close carries forbidden payload");

        Object[] commandId = new Object[1];
        Sink commandSink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", commandId, commandSink})) throw new RuntimeException("command mux_open rejected");
        open = new LinkedHashMap();
        open.put("target", "cmd.exec");
        openArgs = new LinkedHashMap();
        openArgs.put("cmd", "printf java-stdout; printf java-stderr >&2");
        openArgs.put("cwd", root.getAbsolutePath());
        openArgs.put("shell", "sh");
        open.put("args", openArgs);
        if (!connector.equals((Object) new Object[]{"mux_feed", commandId[0], packRequest(psk, baseId, peerSalt, 1, NoOneConnector.MODE_OPEN, 5, NoOneConnector.encodeNTLV(open)), new Integer(now)})) throw new RuntimeException("command stream open rejected");
        if (!connector.equals((Object) new Object[]{"mux_feed", commandId[0], packRequest(psk, baseId, peerSalt, 2, NoOneConnector.MODE_CLOSE, 5, new byte[0]), new Integer(now)})) throw new RuntimeException("command stream close rejected");
        waitTerminal(commandSink, "command stream");
        String commandOutput = new String(commandSink.data.toByteArray(), "UTF-8");
        if (commandSink.resets != 0 || commandOutput.indexOf("java-stdout") < 0 || commandOutput.indexOf("java-stderr") < 0) throw new RuntimeException("command stream output mismatch: " + commandOutput);

        Object[] deniedId = new Object[1];
        Sink deniedSink = new Sink(psk, baseId);
        if (!connector.equals((Object) new Object[]{"mux_open", "http_duplex", deniedId, deniedSink})) throw new RuntimeException("denied mux_open rejected");
        open = new LinkedHashMap();
        open.put("target", "fs.download");
        openArgs = new LinkedHashMap();
        openArgs.put("path", download.getAbsolutePath());
        openArgs.put("allowed_roots", new File(root, "other-root").getAbsolutePath());
        open.put("args", openArgs);
        if (!connector.equals((Object) new Object[]{"mux_feed", deniedId[0], packRequest(psk, baseId, peerSalt, 1, NoOneConnector.MODE_OPEN, 7, NoOneConnector.encodeNTLV(open)), new Integer(now)})) throw new RuntimeException("denied stream open rejected");
        waitTerminal(deniedSink, "allowed_roots denial");
        if (deniedSink.resets != 1 || deniedSink.data.size() != 0) throw new RuntimeException("plugin stream ignored allowed_roots");

        connector.equals((Object) new Object[]{"mux_close", downloadId[0]});
        connector.equals((Object) new Object[]{"mux_close", uploadId[0]});
        connector.equals((Object) new Object[]{"mux_close", commandId[0]});
        connector.equals((Object) new Object[]{"mux_close", deniedId[0]});
    }

    private static void pumpPluginDownload(NoOneConnector connector, Object sessionId, Sink sink, byte[] psk, byte[] baseId, byte[] salt, int now) throws Exception {
        long sequence = 2L;
        int credited = 0;
        long deadline = System.currentTimeMillis() + 10000L;
        while (sink.fins == 0 && sink.resets == 0 && System.currentTimeMillis() < deadline) {
            int received = sink.dataSize();
            if (received > credited) {
                int increment = received - credited;
                byte[] update = new byte[]{(byte) (increment >>> 24), (byte) (increment >>> 16), (byte) (increment >>> 8), (byte) increment};
                if (!connector.equals((Object) new Object[]{"mux_feed", sessionId, packRequest(psk, baseId, salt, sequence++, MODE_WINDOW, 1, update), new Integer(now)})) throw new RuntimeException("plugin download window rejected");
                credited = received;
            } else Thread.sleep(5L);
        }
        waitTerminal(sink, "plugin download");
    }

    private static long sendPluginUpload(NoOneConnector connector, Object sessionId, Sink sink, byte[] psk, byte[] baseId, byte[] salt, int now, byte[] expected) throws Exception {
        long sequence = 2L;
        int offset = 0;
        long deadline = System.currentTimeMillis() + 10000L;
        while (offset < expected.length) {
            int count = Math.min(65536, expected.length - offset);
            while (offset - sink.windowCredit() + count > INITIAL_WINDOW && sink.resets == 0 && System.currentTimeMillis() < deadline) Thread.sleep(5L);
            if (sink.resets != 0 || System.currentTimeMillis() >= deadline) throw new RuntimeException("plugin upload flow control stalled");
            if (!connector.equals((Object) new Object[]{"mux_feed", sessionId, packRequest(psk, baseId, salt, sequence++, NoOneConnector.MODE_DATA, 3, slice(expected, offset, count)), new Integer(now)})) throw new RuntimeException("plugin upload data rejected at offset " + offset);
            offset += count;
        }
        return sequence;
    }

    private static void verifyDeclarativeAPIs(NoOneConnector connector, byte[] psk, byte[] baseId, int now, File file, int expectedSize) throws Exception {
        Map request = new LinkedHashMap();
        request.put("op", "api.call");
        request.put("method", "fs.stat_read");
        Map args = new LinkedHashMap();
        args.put("action", "stat");
        args.put("path", file.getAbsolutePath());
        args.put("allowed_roots", java.util.Arrays.asList(new String[]{file.getParent()}));
        request.put("args", args);
        Map response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        Map data = (Map) response.get("data");
        if (!"ok".equals(response.get("status")) || ((Number) data.get("file_size")).longValue() != expectedSize || data.get("resolved_path") == null || data.containsKey("content")) {
            throw new RuntimeException("fs.stat_read stat contract mismatch: " + response);
        }
        args.put("action", "hash");
        response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        data = (Map) response.get("data");
        String sha256 = encodeHex(NoOneConnector.sha256(read(file.getAbsolutePath())));
        String md5 = encodeHex(java.security.MessageDigest.getInstance("MD5").digest(read(file.getAbsolutePath())));
        if (!sha256.equals(data.get("sha256")) || !md5.equals(data.get("md5"))) throw new RuntimeException("fs.stat_read hash contract mismatch");
        args.put("action", "read");
        args.put("limit", new Integer(128));
        args.put("hash_algorithm", "sha256");
        response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        data = (Map) response.get("data");
        if (((byte[]) data.get("content")).length != 128 || !sha256.equals(data.get("sha256"))) throw new RuntimeException("fs.stat_read read/hash contract mismatch");

        Map listArgs = new LinkedHashMap();
        listArgs.put("action", "list");
        listArgs.put("page", new Integer(1));
        listArgs.put("page_size", new Integer(5));
        request.put("args", listArgs);
        response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        data = (Map) response.get("data");
        String defaultWorkDir = new File(System.getProperty("user.dir", ".")).getAbsolutePath();
        String actualDefaultPath = String.valueOf(data.get("resolved_path"));
        if (!"ok".equals(response.get("status")) || !defaultWorkDir.equals(actualDefaultPath) || actualDefaultPath.endsWith(File.separator + ".")) {
            throw new RuntimeException("fs.stat_read default list cwd mismatch: expected=" + defaultWorkDir + " actual=" + actualDefaultPath);
        }

        request = new LinkedHashMap();
        request.put("op", "api.call");
        request.put("method", "sys.env_probe");
        request.put("args", new LinkedHashMap());
        response = callUnary(connector, psk, baseId, now, NoOneConnector.MODE_UNARY, request);
        data = (Map) response.get("data");
        if (!(data.get("environment") instanceof Map) || !(data.get("env") instanceof Map) || !(data.get("memory_bytes") instanceof Number) || data.get("temp_dir") == null) {
            throw new RuntimeException("sys.env_probe fields mismatch: " + response);
        }
    }

    private static void waitTerminal(Sink sink, String operation) throws Exception {
        long deadline = System.currentTimeMillis() + 10000L;
        while (sink.fins == 0 && sink.resets == 0 && System.currentTimeMillis() < deadline) Thread.sleep(5L);
        if (sink.fins == 0 && sink.resets == 0) throw new RuntimeException(operation + " timed out");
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

    private static Map decodeResponse(byte[] wire, byte[] psk, byte[] baseId) throws Exception {
        return NoOneConnector.decodeMap(decrypt(wire, psk, baseId, true));
    }

    private static byte[] decrypt(byte[] wire, byte[] psk, byte[] baseId, boolean inbound) throws Exception {
        byte[] prk = NoOneConnector.hmacSha256(baseId, psk);
        byte[] enc = NoOneConnector.hmacSha256(prk, (inbound ? "nnep2/e2c/enc\u0001" : "nnep2/c2e/enc\u0001").getBytes("ISO-8859-1"));
        byte[] nonce = new byte[12];
        System.arraycopy(wire, 20, nonce, 0, 12);
        byte[] encrypted = new byte[wire.length - 72];
        System.arraycopy(wire, 56, encrypted, 0, encrypted.length);
        return NoOneConnector.chacha20Xor(enc, 1, nonce, encrypted);
    }

    private static byte[] packRequest(byte[] psk, byte[] baseId, byte[] salt, long seq, int mode, int streamId, byte[] plain) throws Exception {
        byte[] prk = NoOneConnector.hmacSha256(baseId, psk);
        byte[] magic = NoOneConnector.hmacSha256(prk, "nnep2/magic\u0001".getBytes("ISO-8859-1"));
        byte[] enc = NoOneConnector.hmacSha256(prk, "nnep2/c2e/enc\u0001".getBytes("ISO-8859-1"));
        byte[] mac = NoOneConnector.hmacSha256(prk, "nnep2/c2e/mac\u0001".getBytes("ISO-8859-1"));
        byte[] out = new byte[56 + plain.length + 16];
        out[0] = magic[0]; out[1] = magic[1]; out[2] = (byte) (0x20 | mode);
        System.arraycopy(baseId, 0, out, 4, 12);
        System.arraycopy(salt, 0, out, 20, 4);
        out[24] = (byte) (seq >>> 56);
        out[25] = (byte) (seq >>> 48);
        out[26] = (byte) (seq >>> 40);
        out[27] = (byte) (seq >>> 32);
        out[28] = (byte) (seq >>> 24);
        out[29] = (byte) (seq >>> 16);
        out[30] = (byte) (seq >>> 8);
        out[31] = (byte) seq;
        out[48] = (byte) (streamId >>> 24);
        out[49] = (byte) (streamId >>> 16);
        out[50] = (byte) (streamId >>> 8);
        out[51] = (byte) streamId;
        out[52] = (byte) (plain.length >>> 24);
        out[53] = (byte) (plain.length >>> 16);
        out[54] = (byte) (plain.length >>> 8);
        out[55] = (byte) plain.length;
        byte[] encrypted = NoOneConnector.chacha20Xor(enc, 1, slice(out, 20, 12), plain);
        System.arraycopy(encrypted, 0, out, 56, encrypted.length);
        byte[] tag = NoOneConnector.hmacSha256(mac, slice(out, 0, out.length - 16));
        System.arraycopy(tag, 0, out, out.length - 16, 16);
        return out;
    }

    private static byte[] slice(byte[] source, int at, int len) {
        byte[] out = new byte[len];
        System.arraycopy(source, at, out, 0, len);
        return out;
    }

    public static final class Sink {
        private final byte[] psk;
        private final byte[] baseId;
        public final ByteArrayOutputStream data = new ByteArrayOutputStream();
        public volatile int fins;
        public volatile int frames;
        public volatile int resets;
        public volatile byte[] last;
        private int credit;

        public Sink(byte[] psk, byte[] baseId) { this.psk = psk; this.baseId = baseId; }

        public synchronized int dataSize() { return data.size(); }
        public synchronized int windowCredit() { return credit; }

        public synchronized boolean equals(Object obj) {
            if (!(obj instanceof Object[])) return false;
            Object[] call = (Object[]) obj;
            if ("mux_eof".equals(call[0])) return true;
            if (!"mux_write".equals(call[0])) return false;
            try {
                byte[] wire = (byte[]) call[1];
                frames++;
                last = wire;
                int mode = wire[2] & 15;
                if (mode == NoOneConnector.MODE_DATA) data.write(decrypt(wire, psk, baseId, true));
                if (mode == MODE_WINDOW) {
                    byte[] update = decrypt(wire, psk, baseId, true);
                    credit += ((update[0] & 255) << 24) | ((update[1] & 255) << 16) | ((update[2] & 255) << 8) | (update[3] & 255);
                }
                if (mode == NoOneConnector.MODE_CLOSE) fins++;
                if (mode == NoOneConnector.MODE_RESET) resets++;
                return true;
            } catch (Exception e) {
                return false;
            }
        }
    }
}
