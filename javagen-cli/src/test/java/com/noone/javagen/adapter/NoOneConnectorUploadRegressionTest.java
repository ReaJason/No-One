package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneConnectorUploadRegressionTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;

    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) i;
        try {
            SITE_BASE_ID = Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    @TempDir
    Path temporaryDirectory;

    @Test
    void zeroByteOpenCloseCreatesEmptyFile() throws Exception {
        Path destination = temporaryDirectory.resolve("empty.txt");
        UploadExchange exchange = openUpload(destination, temporaryDirectory, false);
        try {
            Nnep2TestVectors.StatefulFrame win = exchange.nextFrame();
            assertEquals(4, win.mode);
            assertTrue(closeUpload(exchange));
            Nnep2TestVectors.StatefulFrame data = exchange.nextFrame();
            assertEquals(3, data.mode);
            Nnep2TestVectors.StatefulFrame fin = exchange.nextFrame();
            assertEquals(5, fin.mode);
            assertTrue(Files.isRegularFile(destination));
            assertEquals(0, Files.size(destination));
            @SuppressWarnings("unchecked")
            Map<String, Object> result = (Map<String, Object>) Nnep2TestVectors.decodeNtlv(data.payload);
            assertEquals("ok", result.get("status"));
            assertEquals(0L, ((Number) result.get("size")).longValue());
            assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", result.get("sha256"));
        } finally {
            exchange.close();
        }
    }

    @Test
    void zeroByteOpenCloseRejectsOutsideRootAndExistingDestination() throws Exception {
        Path allowed = Files.createDirectory(temporaryDirectory.resolve("allowed"));
        Path outside = temporaryDirectory.resolve("outside.txt");
        UploadExchange denied = openUpload(outside, allowed, false);
        try {
            Nnep2TestVectors.StatefulFrame reset = denied.nextFrame();
            assertEquals(6, reset.mode);
            assertTrue(resetMessage(reset.payload).contains("permission_denied"), resetMessage(reset.payload));
            assertTrue(closeUpload(denied));
            assertFalse(Files.exists(outside));
        } finally {
            denied.close();
        }

        Path existing = allowed.resolve("existing.txt");
        byte[] original = "original".getBytes(StandardCharsets.UTF_8);
        Files.write(existing, original);
        UploadExchange existingExchange = openUpload(existing, allowed, false);
        try {
            Nnep2TestVectors.StatefulFrame reset = existingExchange.nextFrame();
            assertEquals(6, reset.mode);
            assertTrue(resetMessage(reset.payload).contains("already_exists"), resetMessage(reset.payload));
            assertTrue(closeUpload(existingExchange));
            assertArrayEquals(original, Files.readAllBytes(existing));
        } finally {
            existingExchange.close();
        }
    }

    @Test
    void zeroByteOpenCloseHonorsOverwrite() throws Exception {
        Path destination = temporaryDirectory.resolve("replace.txt");
        Files.write(destination, "old-content".getBytes(StandardCharsets.UTF_8));
        UploadExchange exchange = openUpload(destination, temporaryDirectory, true);
        try {
            assertEquals(4, exchange.nextFrame().mode);
            assertTrue(closeUpload(exchange));
            Nnep2TestVectors.StatefulFrame data = exchange.nextFrame();
            assertEquals(3, data.mode);
            assertEquals(5, exchange.nextFrame().mode);
            assertEquals(0, Files.size(destination));
            @SuppressWarnings("unchecked")
            Map<String, Object> result = (Map<String, Object>) Nnep2TestVectors.decodeNtlv(data.payload);
            assertEquals("ok", result.get("status"));
            assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", result.get("sha256"));
        } finally {
            exchange.close();
        }
    }

    @Test
    void uploadOpenValidatesEmptyPathMissingParentDirectoryAndFilesystemRoot() throws Exception {
        UploadExchange emptyPath = openUploadRaw("", temporaryDirectory.toString(), false);
        try {
            Nnep2TestVectors.StatefulFrame reset = emptyPath.nextFrame();
            assertEquals(6, reset.mode);
            assertTrue(resetMessage(reset.payload).contains("invalid_argument"), resetMessage(reset.payload));
        } finally {
            emptyPath.close();
        }

        Path missingParent = temporaryDirectory.resolve("no-such-dir").resolve("file.txt");
        UploadExchange missingParentExchange = openUpload(missingParent, temporaryDirectory, false);
        try {
            Nnep2TestVectors.StatefulFrame reset = missingParentExchange.nextFrame();
            assertEquals(6, reset.mode);
            assertTrue(resetMessage(reset.payload).contains("path_not_found"), resetMessage(reset.payload));
        } finally {
            missingParentExchange.close();
        }

        Path existingDir = Files.createDirectory(temporaryDirectory.resolve("existing-dir"));
        UploadExchange directoryExchange = openUpload(existingDir, temporaryDirectory, true);
        try {
            Nnep2TestVectors.StatefulFrame reset = directoryExchange.nextFrame();
            assertEquals(6, reset.mode);
            assertTrue(resetMessage(reset.payload).contains("write_failed"), resetMessage(reset.payload));
        } finally {
            directoryExchange.close();
        }

        Path fsRoot = temporaryDirectory.toAbsolutePath().getRoot();
        Path underRoot = temporaryDirectory.resolve("under-root.txt");
        UploadExchange rootAllowed = openUploadRaw(underRoot.toString(), fsRoot.toString(), false);
        try {
            assertEquals(4, rootAllowed.nextFrame().mode);
            assertTrue(closeUpload(rootAllowed));
            assertEquals(3, rootAllowed.nextFrame().mode);
            assertEquals(5, rootAllowed.nextFrame().mode);
            assertTrue(Files.isRegularFile(underRoot));
            assertEquals(0, Files.size(underRoot));
        } finally {
            rootAllowed.close();
        }
    }

    private static String resetMessage(byte[] payload) {
        if (payload == null || payload.length < 2) return "";
        return new String(payload, 2, payload.length - 2, StandardCharsets.UTF_8);
    }

    private UploadExchange openUpload(Path destination, Path allowedRoot, boolean overwrite) throws Exception {
        return openUploadRaw(destination.toString(), allowedRoot.toString(), overwrite);
    }

    private UploadExchange openUploadRaw(String destination, String allowedRoot, boolean overwrite) throws Exception {
        byte[] connectorBytes = NoOneConnectorSourceFixture.compileCurrentConnector();
        Class<?> type = new ClassLoader(getClass().getClassLoader()) {
            Class<?> define() {
                return defineClass("NoOneConnector", connectorBytes, 0, connectorBytes.length);
            }
        }.define();
        Object connector = type.getConstructor(byte[].class, byte[].class, int.class, Object.class)
                .newInstance(PSK, SITE_BASE_ID, 0, null);
        NoOneStreamBridgeFixture.stageMux(connector, PSK, SITE_BASE_ID);
        RecordingWriter writer = new RecordingWriter();
        Object[] id = new Object[1];
        assertTrue(connector.equals(new Object[]{"mux_open", "http_duplex", id, writer}));
        int now = (int) (System.currentTimeMillis() / 1000L);
        byte[] clientSalt = Nnep2TestVectors.randomBytes(16);
        byte[] openSession = Nnep2TestVectors.sessionOpenRequest(PSK, SITE_BASE_ID, now, clientSalt);
        assertTrue(connector.equals(new Object[]{"mux_feed", id[0], openSession, Integer.valueOf(now)}));
        byte[] hsWire = writer.pollRaw();
        Nnep2TestVectors.SessionState session = Nnep2TestVectors.SessionState.fromHandshakeResponse(
                PSK, SITE_BASE_ID, clientSalt, hsWire);

        Map<String, Object> args = new LinkedHashMap<>();
        args.put("path", destination);
        args.put("allowed_roots", allowedRoot);
        args.put("overwrite", overwrite);
        byte[] open = session.packC2E(2, 0, 1, Nnep2TestVectors.streamOpenPayload("fs.upload", args));
        assertTrue(connector.equals(new Object[]{"mux_feed", id[0], open, Integer.valueOf(now)}));
        return new UploadExchange(connector, id[0], writer, session);
    }

    private boolean closeUpload(UploadExchange exchange) throws Exception {
        byte[] close = exchange.session.packC2E(5, 0, 1, new byte[0]);
        return exchange.connector.equals(new Object[]{"mux_feed", exchange.id, close,
                Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
    }

    private record UploadExchange(Object connector, Object id, RecordingWriter writer,
                                  Nnep2TestVectors.SessionState session) {
        Nnep2TestVectors.StatefulFrame nextFrame() throws Exception {
            return session.unpackE2C(writer.pollRaw());
        }

        void close() {
            connector.equals(new Object[]{"mux_close", id});
        }
    }

    private static final class RecordingWriter {
        private final BlockingQueue<byte[]> frames = new LinkedBlockingQueue<>();

        @Override
        public boolean equals(Object value) {
            if (!(value instanceof Object[])) return super.equals(value);
            Object[] command = (Object[]) value;
            if (command.length >= 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {
                frames.add(((byte[]) command[1]).clone());
                return true;
            }
            return command.length >= 1 && "mux_eof".equals(command[0]);
        }

        byte[] pollRaw() throws InterruptedException {
            byte[] frame = frames.poll(3, TimeUnit.SECONDS);
            assertNotNull(frame, "expected mux frame");
            return frame;
        }
    }
}
