package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.commons.ClassRemapper;
import org.objectweb.asm.commons.SimpleRemapper;

import java.lang.reflect.Method;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

final class NoOneStreamBridgeFixture {
    static final String SERVLET = "ServletStreamBridge";
    static final String WEBFLUX = "WebFluxStreamBridge";
    static final String NETTY = "NettyStreamBridge";

    private static final AtomicInteger IDS = new AtomicInteger();
    private static volatile byte[] muxEngine;

    private NoOneStreamBridgeFixture() {
    }

    static Object stage(Object adapter, Class<?> type, String bridge, byte[] psk, byte[] siteBaseId) throws Exception {
        Object connector = NoOneBootstrapFixture.connector(adapter);
        if (connector == null) connector = NoOneBootstrapFixture.stage(adapter, psk, siteBaseId);
        if (bridge != null && bridgeInstance(type, adapter) == null) {
            stage(connector, psk, siteBaseId, bridge);
        }
        return connector;
    }

    static Object createConnector(byte[] psk, byte[] siteBaseId, int flags, Object hostHook, byte[] connectorBytes)
            throws Exception {
        Class<?> type = new ClassLoader(NoOneStreamBridgeFixture.class.getClassLoader()) {
            Class<?> define() {
                return defineClass("NoOneConnector", connectorBytes, 0, connectorBytes.length);
            }
        }.define();
        return type.getConstructor(byte[].class, byte[].class, int.class, Object.class)
                .newInstance(psk, siteBaseId, flags, hostHook);
    }

    static Object stage(Object connector, byte[] psk, byte[] siteBaseId, String bridge) throws Exception {
        return stage(connector, psk, siteBaseId, bridge, "stream.bridge." + bridge + IDS.incrementAndGet());
    }

    static Object stageMuxOnAdapter(Object adapter, byte[] psk, byte[] siteBaseId) throws Exception {
        Object connector = NoOneBootstrapFixture.stage(adapter, psk, siteBaseId);
        return stage(connector, psk, siteBaseId, null, null);
    }

    static Object stageMux(Object connector, byte[] psk, byte[] siteBaseId) throws Exception {
        return stage(connector, psk, siteBaseId, null, null);
    }

    static Object stage(Object connector, byte[] psk, byte[] siteBaseId, String bridge, String className) throws Exception {
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("op", "transport_stage");
        request.put("mux_payload", muxEngine());
        request.put("mux_sha256", MessageDigest.getInstance("SHA-256").digest(muxEngine()));
        if (bridge != null) {
            byte[] bridgeBytes = renamedBridge(bridge, className);
            request.put("bridge_class", className);
            request.put("bridge_payload", bridgeBytes);
            request.put("bridge_sha256", MessageDigest.getInstance("SHA-256").digest(bridgeBytes));
        }
        byte[][] response = new byte[1][];
        assertTrue(connector.equals(new Object[]{"frame", Nnep2TestVectors.unaryRequest(psk, siteBaseId,
                (int) (System.currentTimeMillis() / 1000L), request), response,
                (int) (System.currentTimeMillis() / 1000L)}));
        Map<String, Object> payload = Nnep2TestVectors.unpackResponse(response[0], psk, siteBaseId);
        assertEquals("ok", payload.get("status"), String.valueOf(payload));
        assertEquals(Boolean.TRUE, payload.get("stream_staged"));
        return payload;
    }

    static byte[] bridge(String name) throws Exception {
        Path path = NoOneConnectorSourceFixture.projectPath("runtimes/javagen-cli/build/stream-bridges/" + name + ".class");
        return Files.readAllBytes(path);
    }

    static byte[] renamedBridge(String originalName, String className) throws Exception {
        byte[] bytes = bridge(originalName);
        String target = className.replace('.', '/');
        ClassWriter writer = new ClassWriter(0);
        new ClassReader(bytes).accept(new ClassRemapper(writer,
                new SimpleRemapper(org.objectweb.asm.Opcodes.ASM9, Map.of(originalName, target))), 0);
        byte[] renamed = writer.toByteArray();
        assertEquals(target, new ClassReader(renamed).getClassName());
        assertNotNull(renamed);
        return renamed;
    }

    static Object bridgeInstance(Class<?> type, Object adapter) throws Exception {
        java.lang.reflect.Field field = type.getDeclaredField("streamBridge");
        field.setAccessible(true);
        return field.get(java.lang.reflect.Modifier.isStatic(field.getModifiers()) ? null : adapter);
    }

    static void unstage(Object adapter, Class<?> type, byte[] psk, byte[] siteBaseId) throws Exception {
        Method getConnector = type.getDeclaredMethod("getConnector");
        getConnector.setAccessible(true);
        Object connector = getConnector.invoke(adapter);
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("op", "transport_unstage");
        byte[][] response = new byte[1][];
        assertTrue(connector.equals(new Object[]{"frame", Nnep2TestVectors.unaryRequest(psk, siteBaseId,
                (int) (System.currentTimeMillis() / 1000L), request), response,
                (int) (System.currentTimeMillis() / 1000L)}));
        Map<String, Object> payload = Nnep2TestVectors.unpackResponse(response[0], psk, siteBaseId);
        assertEquals("ok", payload.get("status"), String.valueOf(payload));
        assertEquals(Boolean.FALSE, payload.get("stream_staged"));
    }

    static byte[] muxEngine() throws Exception {
        byte[] current = muxEngine;
        if (current != null) return current;
        Path output = Files.createTempDirectory("noone-current-mux-");
        try {
            Path source = NoOneConnectorSourceFixture.projectPath("runtimes/connectors/java/mux/NoOneMuxEngine.java");
            int result = javax.tools.ToolProvider.getSystemJavaCompiler().run(null, null, null,
                    "--release", "8", "-d", output.toString(), source.toString());
            if (result != 0) throw new AssertionError("当前 MuxEngine 编译失败: " + result);
            current = Files.readAllBytes(output.resolve("NoOneMuxEngine.class"));
            muxEngine = current;
            return current;
        } finally {
            try (var paths = Files.walk(output)) {
                for (Path path : paths.sorted(java.util.Comparator.reverseOrder()).toList()) Files.delete(path);
            }
        }
    }
}
