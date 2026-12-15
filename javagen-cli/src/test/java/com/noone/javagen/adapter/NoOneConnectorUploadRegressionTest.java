package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.io.TempDir;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneConnectorUploadRegressionTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;
    private static final byte[] SALT = new byte[]{1, 2, 3, 4};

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
        assertEquals(4, exchange.writer.lastMode());
        assertTrue(closeUpload(exchange));
        assertTrue(Files.isRegularFile(destination));
        assertEquals(0, Files.size(destination));
        Map<String, Object> result = exchange.writer.responseAt(2);
        assertEquals("ok", result.get("status"));
        assertEquals(0L, ((Number) result.get("size")).longValue());
        assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", result.get("sha256"));
        assertEquals(5, exchange.writer.lastMode());
    }

    @Test
    void zeroByteOpenCloseRejectsOutsideRootAndExistingDestination() throws Exception {
        Path allowed = Files.createDirectory(temporaryDirectory.resolve("allowed"));
        Path outside = temporaryDirectory.resolve("outside.txt");
        UploadExchange denied = openUpload(outside, allowed, false);
        assertEquals(6, denied.writer.lastMode());
        assertEquals("permission_denied", denied.writer.responseAt(1).get("error_code"));
        assertTrue(closeUpload(denied));
        assertFalse(Files.exists(outside));

        Path existing = allowed.resolve("existing.txt");
        byte[] original = "original".getBytes(StandardCharsets.UTF_8);
        Files.write(existing, original);
        UploadExchange existingExchange = openUpload(existing, allowed, false);
        assertEquals(6, existingExchange.writer.lastMode());
        assertEquals("already_exists", existingExchange.writer.responseAt(1).get("error_code"));
        assertTrue(closeUpload(existingExchange));
        assertArrayEquals(original, Files.readAllBytes(existing));
    }

    @Test
    void zeroByteOpenCloseHonorsOverwrite() throws Exception {
        Path destination = temporaryDirectory.resolve("replace.txt");
        Files.write(destination, "old-content".getBytes(StandardCharsets.UTF_8));
        UploadExchange exchange = openUpload(destination, temporaryDirectory, true);
        assertEquals(4, exchange.writer.lastMode());
        assertTrue(closeUpload(exchange));
        assertEquals(0, Files.size(destination));
        assertEquals("ok", exchange.writer.responseAt(2).get("status"));
        assertEquals("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
                exchange.writer.responseAt(2).get("sha256"));
    }

    @Test
    void uploadOpenValidatesEmptyPathMissingParentDirectoryAndFilesystemRoot() throws Exception {
        UploadExchange emptyPath = openUploadRaw("", temporaryDirectory.toString(), false);
        assertEquals(6, emptyPath.writer.lastMode());
        assertEquals("invalid_argument", emptyPath.writer.responseAt(1).get("error_code"));

        Path missingParent = temporaryDirectory.resolve("no-such-dir").resolve("file.txt");
        UploadExchange missingParentExchange = openUpload(missingParent, temporaryDirectory, false);
        assertEquals(6, missingParentExchange.writer.lastMode());
        assertEquals("path_not_found", missingParentExchange.writer.responseAt(1).get("error_code"));

        Path existingDir = Files.createDirectory(temporaryDirectory.resolve("existing-dir"));
        UploadExchange directoryExchange = openUpload(existingDir, temporaryDirectory, true);
        assertEquals(6, directoryExchange.writer.lastMode());
        assertEquals("write_failed", directoryExchange.writer.responseAt(1).get("error_code"));

        Path fsRoot = temporaryDirectory.toAbsolutePath().getRoot();
        Path underRoot = temporaryDirectory.resolve("under-root.txt");
        UploadExchange rootAllowed = openUploadRaw(underRoot.toString(), fsRoot.toString(), false);
        assertEquals(4, rootAllowed.writer.lastMode());
        assertTrue(closeUpload(rootAllowed));
        assertTrue(Files.isRegularFile(underRoot));
        assertEquals(0, Files.size(underRoot));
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
        assertTrue(connector.equals(new Object[]{"mux_open", "http_duplex", id, writer, SALT}));
        Map<String, Object> args = new LinkedHashMap<>();
        args.put("path", destination);
        args.put("allowed_roots", allowedRoot);
        args.put("overwrite", overwrite);
        byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID, SALT, 1, 2, 0, 1,
                Nnep2TestVectors.streamOpenPayload("fs.upload", args));
        assertTrue(connector.equals(new Object[]{"mux_feed", id[0], open,
                Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}));
        return new UploadExchange(connector, id[0], writer);
    }

    private boolean closeUpload(UploadExchange exchange) throws Exception {
        byte[] close = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID, SALT, 2, 5, 0, 1, new byte[0]);
        return exchange.connector.equals(new Object[]{"mux_feed", exchange.id, close,
                Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
    }

    private record UploadExchange(Object connector, Object id, RecordingWriter writer) {
    }

    private static final class RecordingWriter {
        private final List<byte[]> frames = new ArrayList<>();

        @Override
        public boolean equals(Object value) {
            if (!(value instanceof Object[])) return super.equals(value);
            Object[] command = (Object[]) value;
            if (command.length == 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {
                frames.add(((byte[]) command[1]).clone());
                return true;
            }
            return command.length == 1 && "mux_eof".equals(command[0]);
        }

        int lastMode() {
            return frames.get(frames.size() - 1)[2] & 15;
        }

        Map<String, Object> responseAt(int index) throws Exception {
            return Nnep2TestVectors.unpackResponse(frames.get(index), PSK, SITE_BASE_ID);
        }
    }
}
