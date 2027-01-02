package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import com.reajason.javaweb.memshell.ShellType;
import org.apache.catalina.connector.Request;
import org.apache.catalina.connector.Response;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;
import org.junit.jupiter.api.io.TempDir;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

import java.io.ByteArrayOutputStream;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneServletPluginStreamRegressionTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;
    private static final byte[] CONNECTOR;
    private static final byte[] PLUGIN;

    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) i;
        try {
            SITE_BASE_ID = Nnep2TestVectors.defaultSiteBaseId(PSK);
            CONNECTOR = NoOneConnectorSourceFixture.compileCurrentConnector();
            PLUGIN = NoOneConnectorSourceFixture.projectBytes("internal/assets/dist/plugins/FsManagerPlugin.class");
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    @TempDir
    Path temporaryDirectory;

    @Test
    @Timeout(20)
    void httpDuplexPluginWorkerWritesDataAndCloseWakesDownstream() throws Exception {
        Path source = temporaryDirectory.resolve("source.txt");
        byte[] content = "http-duplex-plugin-worker".getBytes(StandardCharsets.UTF_8);
        Files.write(source, content);
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "Tomcat", ShellType.FILTER, "test.plugin.HttpDuplex", CONNECTOR);
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.SERVLET, PSK, SITE_BASE_ID);
        Object connector = stageFilePlugin(type, adapter);
        assertNotNull(connector);
        Method handle = handleMethod(type);
        byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
        String channel = Nnep2TestVectors.hex(token);
        byte[] clientSalt = Nnep2TestVectors.randomBytes(16);
        Request downRequest = NoOneServletStreamRegressionTest.request(null);
        setUpload(downRequest, Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                (int) (System.currentTimeMillis() / 1000L), channel, clientSalt, false));
        Response downResponse = NoOneServletStreamRegressionTest.response(downRequest);
        ByteArrayOutputStream downstream = new ByteArrayOutputStream();
        downResponse.getCoyoteResponse().setOutputBuffer(
                new NoOneServletStreamRegressionTest.ByteSink(downstream));
        AtomicReference<Throwable> openingError = new AtomicReference<>();
        Thread opening = invokeAsync(handle, adapter, downRequest, downResponse, openingError);
        try {
            List<byte[]> hsList = waitForSseFrames(downstream, 1);
            Nnep2TestVectors.SessionState sess = Nnep2TestVectors.SessionState.fromHandshakeResponse(
                    PSK, SITE_BASE_ID, clientSalt, hsList.get(0));
            Request upload = NoOneServletStreamRegressionTest.request(null);
            setUpload(upload, Nnep2TestVectors.duplexUpBinary(PSK, SITE_BASE_ID, token, 0L,
                    sess.packC2E(2, 0, 1, downloadOpen(source))));
            ByteArrayOutputStream ackBody = new ByteArrayOutputStream();
            assertEquals(200, invokeUpload(handle, adapter, upload, ackBody));
            assertEquals(0, ackBody.size());
            List<byte[]> frames = waitForSseFrames(downstream, 3);
            assertEquals(1, Nnep2TestVectors.unpackResponseFrame(frames.get(0), PSK, SITE_BASE_ID).mode);
            Nnep2TestVectors.StatefulFrame f1 = sess.unpackE2C(frames.get(1));
            assertEquals(3, f1.mode);
            assertArrayEquals(content, f1.payload);
            Nnep2TestVectors.StatefulFrame f2 = sess.unpackE2C(frames.get(2));
            assertEquals(5, f2.mode);

            setUpload(upload, Nnep2TestVectors.duplexUpBinary(PSK, SITE_BASE_ID, token, 1L, new byte[]{0, 0, 0, 1, 0}));
            assertEquals(403, invokeUpload(handle, adapter, upload, new ByteArrayOutputStream()));
            opening.join(2000);
            assertFalse(opening.isAlive());
            assertMuxStatesEmpty(type, adapter);
        } finally {
            if (opening.isAlive()) opening.interrupt();
            opening.join(2000);
        }
        if (openingError.get() != null) throw new AssertionError(openingError.get());
    }

    @ParameterizedTest
    @ValueSource(booleans = {false, true})
    @Timeout(20)
    void grpcPluginWorkerWritesRecordsAndEofTrailers(boolean grpcWeb) throws Exception {
        Path source = temporaryDirectory.resolve(grpcWeb ? "web.txt" : "grpc.txt");
        byte[] content = (grpcWeb ? "grpc-web-plugin-worker" : "grpc-plugin-worker").getBytes(StandardCharsets.UTF_8);
        Files.write(source, content);
        String suffix = grpcWeb ? "Web" : "Native";
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "Tomcat", ShellType.FILTER, "test.plugin.Grpc" + suffix, CONNECTOR);
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.SERVLET, PSK, SITE_BASE_ID);
        stageFilePlugin(type, adapter);
        Method handle = handleMethod(type);
        Request request = grpcRequest(grpcWeb);
        Response response = NoOneServletStreamRegressionTest.response(request);
        ByteArrayOutputStream downstream = new ByteArrayOutputStream();
        response.getCoyoteResponse().setOutputBuffer(new NoOneServletStreamRegressionTest.ByteSink(downstream));
        java.io.PipedOutputStream pipeOut = new java.io.PipedOutputStream();
        java.io.PipedInputStream pipeIn = new java.io.PipedInputStream(pipeOut, 65536);
        setStreamingContent(request, pipeIn);
        byte[] clientSalt = Nnep2TestVectors.randomBytes(16);
        byte[] sessionOpen = Nnep2TestVectors.sessionOpenRequest(PSK, SITE_BASE_ID,
                (int) (System.currentTimeMillis() / 1000L), clientSalt);
        pipeOut.write(grpcRecord(sessionOpen));
        pipeOut.flush();
        AtomicReference<Throwable> openingError = new AtomicReference<>();
        Thread opening = invokeAsync(handle, adapter, request, response, openingError);
        try {
            List<Record> hsRecords = waitForRecords(downstream, true, 1);
            assertEquals(1, Nnep2TestVectors.unpackResponseFrame(hsRecords.get(0).payload, PSK, SITE_BASE_ID).mode);
            Nnep2TestVectors.SessionState sess = Nnep2TestVectors.SessionState.fromHandshakeResponse(
                    PSK, SITE_BASE_ID, clientSalt, hsRecords.get(0).payload);
            pipeOut.write(grpcRecord(sess.packC2E(2, 0, 1, downloadOpen(source))));
            pipeOut.flush();
            List<Record> records = waitForRecords(downstream, true, 3);
            Nnep2TestVectors.StatefulFrame f1 = sess.unpackE2C(records.get(1).payload);
            assertEquals(3, f1.mode);
            assertArrayEquals(content, f1.payload);
            Nnep2TestVectors.StatefulFrame f2 = sess.unpackE2C(records.get(2).payload);
            assertEquals(5, f2.mode);
            pipeOut.close();
            opening.join(3000);
            assertFalse(opening.isAlive());
            records = readRecords(downstream.toByteArray(), true);
            assertEquals(grpcWeb ? 4 : 3, records.size());
            if (grpcWeb) {
                Record trailer = records.get(3);
                assertEquals(0x80, trailer.flag);
                assertEquals("grpc-status: 0\r\n\r\n", new String(trailer.payload, StandardCharsets.US_ASCII));
            }
            assertMuxStatesEmpty(type, adapter);
        } finally {
            try { pipeOut.close(); } catch (Exception ignored) { }
            if (opening.isAlive()) opening.interrupt();
            opening.join(2000);
        }
        if (openingError.get() != null) throw new AssertionError(openingError.get());
    }

    private Object stageFilePlugin(Class<?> type, Object adapter) throws Exception {
        Method getConnector = type.getDeclaredMethod("getConnector");
        getConnector.setAccessible(true);
        Object connector = getConnector.invoke(adapter);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("op", "plugin_load");
        request.put("plugin_id", "fs.manager");
        request.put("plugin_ver", "1.1.0");
        request.put("payload", PLUGIN);
        byte[] wire = Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID,
                (int) (System.currentTimeMillis() / 1000L), request);
        byte[][] response = new byte[1][];
        assertTrue(connector.equals(new Object[]{"frame", wire, response,
                Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}));
        assertEquals("ok", Nnep2TestVectors.unpackResponse(response[0], PSK, SITE_BASE_ID).get("status"));
        return connector;
    }

    private byte[] downloadOpen(Path source) throws Exception {
        Map<String, Object> args = new LinkedHashMap<>();
        args.put("path", source.toString());
        args.put("allowed_roots", temporaryDirectory.toString());
        return Nnep2TestVectors.streamOpenPayload("fs.download", args);
    }

    private static void setStreamingContent(Request request, java.io.InputStream in) {
        request.getCoyoteRequest().setInputBuffer(new org.apache.coyote.InputBuffer() {
            @Override
            public int doRead(org.apache.tomcat.util.net.ApplicationBufferHandler handler) throws java.io.IOException {
                byte[] buf = new byte[4096];
                int n = in.read(buf);
                if (n < 0) return -1;
                handler.setByteBuffer(ByteBuffer.wrap(buf, 0, n));
                return n;
            }

            @Override
            public int available() {
                try {
                    return in.available();
                } catch (java.io.IOException e) {
                    return 0;
                }
            }
        });
    }

    private static byte[] upgrade() throws Exception {
        return Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                (int) (System.currentTimeMillis() / 1000L));
    }

    private static Request grpcRequest(boolean grpcWeb) throws Exception {
        Request request = new Request(new org.apache.catalina.connector.Connector());
        org.apache.coyote.Request coyote = new org.apache.coyote.Request();
        coyote.method().setString("POST");
        coyote.getMimeHeaders().addValue("X-NNEP-Upgrade").setString(
                Base64.getUrlEncoder().withoutPadding().encodeToString(upgrade()));
        org.apache.tomcat.util.buf.MessageBytes contentType = org.apache.tomcat.util.buf.MessageBytes.newInstance();
        contentType.setString(grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
        coyote.setContentType(contentType);
        request.setCoyoteRequest(coyote);
        return request;
    }

    private static Method handleMethod(Class<?> type) throws Exception {
        Method handle = type.getDeclaredMethod("handleNnep", javax.servlet.http.HttpServletRequest.class,
                javax.servlet.http.HttpServletResponse.class);
        handle.setAccessible(true);
        return handle;
    }

    private static Thread invokeAsync(Method handle, Object adapter, Request request, Response response,
                                      AtomicReference<Throwable> error) {
        Thread thread = new Thread(() -> {
            try {
                handle.invoke(adapter, request, response);
            } catch (Throwable failure) {
                error.set(failure);
            }
        });
        thread.setDaemon(true);
        thread.start();
        return thread;
    }

    private static int invokeUpload(Method handle, Object adapter, Request upload,
                                    ByteArrayOutputStream responseBody) throws Exception {
        Response response = NoOneServletStreamRegressionTest.response(upload);
        response.getCoyoteResponse().setOutputBuffer(
                new NoOneServletStreamRegressionTest.ByteSink(responseBody));
        handle.invoke(adapter, upload, response);
        return response.getStatus();
    }

    private static List<byte[]> waitForSseFrames(ByteArrayOutputStream output, int count) throws Exception {
        long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(4);
        while (System.nanoTime() < deadline) {
            List<byte[]> frames = NoOneServletStreamRegressionTest.readSseFrames(output);
            if (frames.size() >= count) return frames;
            Thread.sleep(10);
        }
        throw new AssertionError("SSE 响应帧不足: " + NoOneServletStreamRegressionTest.readSseFrames(output).size());
    }

    private static void setUpload(Request request, byte[] body) {
        NoOneServletStreamRegressionTest.setContent(request, body);
    }

    private static byte[] grpcRecord(byte[] frame) {
        return ByteBuffer.allocate(frame.length + 5).put((byte) 0).putInt(frame.length).put(frame).array();
    }

    private static void setBlockingContent(Request request, byte[] content, CountDownLatch release) {
        request.getCoyoteRequest().setContentLength(-1);
        request.getCoyoteRequest().setInputBuffer(new org.apache.coyote.InputBuffer() {
            private int offset;

            @Override
            public int doRead(org.apache.tomcat.util.net.ApplicationBufferHandler handler) {
                if (offset < content.length) {
                    ByteBuffer buffer = handler.getByteBuffer();
                    buffer.clear();
                    int count = Math.min(content.length - offset, buffer.remaining());
                    buffer.put(content, offset, count);
                    buffer.flip();
                    offset += count;
                    return count;
                }
                try {
                    if (!release.await(5, TimeUnit.SECONDS)) throw new IllegalStateException("gRPC 输入释放超时");
                } catch (InterruptedException error) {
                    Thread.currentThread().interrupt();
                }
                return -1;
            }

            @Override
            public int available() {
                return content.length - offset;
            }
        });
    }

    private static List<Record> waitForRecords(ByteArrayOutputStream output, boolean grpc, int count)
            throws Exception {
        long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(4);
        while (System.nanoTime() < deadline) {
            List<Record> records = readRecords(output.toByteArray(), grpc);
            if (records.size() >= count) return records;
            Thread.sleep(10);
        }
        throw new AssertionError("流响应记录不足: " + readRecords(output.toByteArray(), grpc).size());
    }

    private static List<Record> readRecords(byte[] bytes, boolean grpc) {
        List<Record> records = new ArrayList<>();
        int offset = 0;
        int prefix = grpc ? 5 : 4;
        while (offset + prefix <= bytes.length) {
            int flag = grpc ? bytes[offset] & 255 : 0;
            int start = offset + prefix - 4;
            int length = ByteBuffer.wrap(bytes, start, 4).getInt();
            if (length < 0 || offset + prefix + length > bytes.length) break;
            records.add(new Record(flag, Arrays.copyOfRange(bytes, offset + prefix, offset + prefix + length)));
            offset += prefix + length;
        }
        return records;
    }

    private static void assertMuxStatesEmpty(Class<?> type, Object adapter) throws Exception {
        Object bridge = NoOneStreamBridgeFixture.bridgeInstance(type, adapter);
        Field field = bridge.getClass().getDeclaredField("muxWriterStates");
        field.setAccessible(true);
        Map<?, ?> states = (Map<?, ?>) field.get(bridge);
        assertNotNull(states);
        assertTrue(states.isEmpty(), "Mux 关闭后仍保留 Proxy 状态");
    }

    private record Record(int flag, byte[] payload) {
    }
}
