package com.noone.javagen.adapter;

import com.noone.javagen.ClassNameRandomizer;
import com.noone.javagen.Nnep2TestVectors;
import com.reajason.javaweb.memshell.ShellType;
import org.junit.jupiter.api.Test;

import javax.servlet.Filter;
import javax.servlet.Servlet;
import javax.servlet.ServletContextListener;
import javax.tools.ToolProvider;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.nio.file.Files;
import java.nio.file.Path;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNotSame;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneAdapterIsolationTest {
    private static final byte[] PSK = new byte[32];

    static {
        for (int index = 0; index < PSK.length; index++) PSK[index] = (byte) index;
    }

    private static final byte[] SITE_BASE_ID = siteBaseId();
    private static final AtomicInteger CLASS_SEQUENCE = new AtomicInteger();
    private static volatile FixtureBytes fixtureBytes;

    private static byte[] siteBaseId() {
        try {
            return Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    private static final class FixtureBytes {
        final byte[] connector;
        final byte[] bridge;

        FixtureBytes(byte[] connector, byte[] bridge) {
            this.connector = connector;
            this.bridge = bridge;
        }
    }

    private static FixtureBytes fixtures() throws Exception {
        FixtureBytes current = fixtureBytes;
        if (current != null) return current;
        synchronized (NoOneAdapterIsolationTest.class) {
            if (fixtureBytes != null) return fixtureBytes;
            Path dir = Files.createTempDirectory("nn-adapter-isolation-");
            try {
                Path connectorSource = dir.resolve("ProbeConnector.java");
                Files.writeString(connectorSource, "public class ProbeConnector {\n"
                        + "    public int shutdowns;\n"
                        + "    public Object hostHook;\n"
                        + "    public ProbeConnector(byte[] psk, byte[] siteBaseId, int flags, Object hook) {\n"
                        + "        this.hostHook = hook;\n"
                        + "    }\n"
                        + "    @Override public boolean equals(Object value) {\n"
                        + "        if (!(value instanceof Object[])) return false;\n"
                        + "        Object[] args = (Object[]) value;\n"
                        + "        if (args.length > 0 && \"shutdown\".equals(args[0])) {\n"
                        + "            shutdowns++;\n"
                        + "            return true;\n"
                        + "        }\n"
                        + "        return false;\n"
                        + "    }\n"
                        + "}\n");
                Path bridgeSource = dir.resolve("ProbeBridge.java");
                Files.writeString(bridgeSource, "public class ProbeBridge {\n"
                        + "    public int shutdowns;\n"
                        + "    public Object connector;\n"
                        + "    @Override public boolean equals(Object value) {\n"
                        + "        if (!(value instanceof Object[])) return false;\n"
                        + "        Object[] args = (Object[]) value;\n"
                        + "        if (args.length == 0 || !(args[0] instanceof String)) return false;\n"
                        + "        if (\"init\".equals(args[0])) {\n"
                        + "            connector = args.length > 1 ? args[1] : null;\n"
                        + "            return true;\n"
                        + "        }\n"
                        + "        if (\"shutdown\".equals(args[0])) {\n"
                        + "            shutdowns++;\n"
                        + "            return true;\n"
                        + "        }\n"
                        + "        return false;\n"
                        + "    }\n"
                        + "}\n");
                int result = ToolProvider.getSystemJavaCompiler().run(null, null, null,
                        "-d", dir.toString(), connectorSource.toString(), bridgeSource.toString());
                assertEquals(0, result, "compile adapter isolation fixtures");
                fixtureBytes = new FixtureBytes(
                        Files.readAllBytes(dir.resolve("ProbeConnector.class")),
                        Files.readAllBytes(dir.resolve("ProbeBridge.class")));
                return fixtureBytes;
            } finally {
                try (var paths = Files.walk(dir)) {
                    for (Path path : paths.sorted(Comparator.reverseOrder()).toList()) Files.delete(path);
                }
            }
        }
    }

    private static Object readField(Object target, String name) throws Exception {
        Class<?> type = target instanceof Class ? (Class<?>) target : target.getClass();
        for (Class<?> current = type; current != null; current = current.getSuperclass()) {
            try {
                Field field = current.getDeclaredField(name);
                field.setAccessible(true);
                return Modifier.isStatic(field.getModifiers()) ? field.get(null) : field.get(target);
            } catch (NoSuchFieldException ignored) {
            }
        }
        throw new NoSuchFieldException(name + " on " + type.getName());
    }

    private static Method findMethod(Class<?> type, String name) throws Exception {
        for (Class<?> current = type; current != null; current = current.getSuperclass()) {
            try {
                Method method = current.getDeclaredMethod(name);
                method.setAccessible(true);
                return method;
            } catch (NoSuchMethodException ignored) {
            }
        }
        throw new NoSuchMethodException(name + " on " + type.getName());
    }

    private static Object connectorOf(Object adapter) throws Exception {
        return findMethod(adapter.getClass(), "getConnector").invoke(adapter);
    }

    private static int shutdownsOf(Object fixture) throws Exception {
        Field field = fixture.getClass().getDeclaredField("shutdowns");
        field.setAccessible(true);
        return field.getInt(fixture);
    }

    private static byte[] challengeBoot(Object adapter) throws Exception {
        byte[] ping = Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID, NoOneBootstrapFixture.now(),
                Collections.<String, Object>singletonMap("op", "ping"));
        byte[] challenge = NoOneBootstrapFixture.invoke(adapter, ping);
        byte[] plain = NoOneBootstrapFixture.decryptResponse(challenge, PSK, SITE_BASE_ID);
        return Arrays.copyOfRange(plain, 16, 24);
    }

    private static void stageConnector(Object adapter, byte[] raw, String className, byte[] transferId) throws Exception {
        byte[] compressed = NoOneBootstrapFixture.gzip(raw);
        byte[] request = NoOneBootstrapFixture.stageFrame(
                PSK, SITE_BASE_ID, raw, className, transferId, 0, 1,
                compressed, compressed.length, true);
        byte[] acknowledgement = NoOneBootstrapFixture.invoke(adapter, request);
        Nnep2TestVectors.UnpackedResponse ack =
                Nnep2TestVectors.unpackResponseFrame(acknowledgement, PSK, SITE_BASE_ID);
        assertEquals(0x21, ack.flags);
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0}, ack.payload);
    }

    private static void shutdownAdapter(Object adapter) throws Exception {
        if (adapter instanceof Filter) {
            ((Filter) adapter).destroy();
            return;
        }
        if (adapter instanceof Servlet) {
            ((Servlet) adapter).destroy();
            return;
        }
        if (adapter instanceof ServletContextListener) {
            ((ServletContextListener) adapter).contextDestroyed(null);
            return;
        }
        throw new IllegalArgumentException("adapter has no lifecycle hook: " + adapter.getClass().getName());
    }

    private static byte[] sha256(byte[] value) throws Exception {
        return MessageDigest.getInstance("SHA-256").digest(value);
    }

    @Test
    void digestAwareHotReplacementRefreshAndShutdownCoverEveryAdapterBase() throws Exception {
        FixtureBytes fixtures = fixtures();
        List<String[]> cases = Arrays.asList(
                new String[]{"Tomcat", ShellType.FILTER},
                new String[]{"Tomcat", ShellType.SERVLET},
                new String[]{"Tomcat", ShellType.LISTENER},
                new String[]{"SpringWebFlux", ShellType.SPRING_WEBFLUX_WEB_FILTER},
                new String[]{"SpringWebFlux", ShellType.NETTY_HANDLER}
        );
        for (String[] testCase : cases) {
            String server = testCase[0];
            String shellType = testCase[1];
            String generatedName = "test.isolation.Adapter" + CLASS_SEQUENCE.incrementAndGet();
            Class<?> generatedType = NoOneServletStreamRegressionTest.generate(
                    server, shellType, generatedName, fixtures.connector);
            Object adapter = generatedType.getConstructor().newInstance();

            String connectorAName = ClassNameRandomizer.sampleConnectorClassName();
            String connectorBName = ClassNameRandomizer.sampleConnectorClassName();
            while (connectorBName.equals(connectorAName)) {
                connectorBName = ClassNameRandomizer.sampleConnectorClassName();
            }
            byte[] connectorABytes = ClassNameRandomizer.renameClass(fixtures.connector, connectorAName);
            byte[] connectorBBytes = ClassNameRandomizer.renameClass(fixtures.connector, connectorBName);
            assertFalse(Arrays.equals(connectorABytes, connectorBBytes));

            byte[] bootBefore = challengeBoot(adapter);
            stageConnector(adapter, connectorABytes, connectorAName, new byte[]{1, 2, 3, 4, 5, 6, 7, 8});
            Object connectorA = connectorOf(adapter);
            assertNotNull(connectorA, server + "/" + shellType + " connector A missing");
            assertEquals(connectorAName, connectorA.getClass().getName());
            assertArrayEquals(bootBefore, (byte[]) readField(generatedType, "BOOT_ID"),
                    "initial stage must not rotate BOOT_ID");

            byte[] compressedA = NoOneBootstrapFixture.gzip(connectorABytes);
            byte[] ackSameDigest = NoOneBootstrapFixture.stageFrame(
                    PSK, SITE_BASE_ID, connectorABytes, connectorAName,
                    new byte[]{1, 2, 3, 4, 5, 6, 7, 8}, 0, 1,
                    compressedA, compressedA.length, true);
            byte[] sameDigestResponse = NoOneBootstrapFixture.invoke(adapter, ackSameDigest);
            assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0},
                    NoOneBootstrapFixture.decryptResponse(sameDigestResponse, PSK, SITE_BASE_ID));
            assertSame(connectorA, connectorOf(adapter), "same digest must not replace connector");
            assertArrayEquals(bootBefore, (byte[]) readField(generatedType, "BOOT_ID"));
            assertEquals(0, shutdownsOf(connectorA));

            assertTrue(adapter.equals(new Object[]{"install_bridge", "ProbeBridge", fixtures.bridge, connectorA}));
            Object firstBridge = readField(generatedType, "streamBridge");
            assertNotNull(firstBridge);
            assertEquals(0, shutdownsOf(firstBridge));

            stageConnector(adapter, connectorBBytes, connectorBName, new byte[]{8, 7, 6, 5, 4, 3, 2, 1});
            Object connectorB = connectorOf(adapter);
            assertNotNull(connectorB);
            assertNotSame(connectorA, connectorB);
            assertEquals(connectorBName, connectorB.getClass().getName());
            assertArrayEquals(sha256(connectorBBytes), (byte[]) readField(generatedType, "sharedConnectorDigest"));
            assertEquals(1, shutdownsOf(connectorA), "previous connector must be shut down on hot replacement");
            assertEquals(1, shutdownsOf(firstBridge), "previous bridge must be shut down on hot replacement");
            assertNull(readField(generatedType, "streamBridge"));
            byte[] bootAfterReplacement = (byte[]) readField(generatedType, "BOOT_ID");
            assertFalse(Arrays.equals(bootBefore, bootAfterReplacement), "BOOT_ID must rotate on hot replacement");

            Object secondInstance = generatedType.getConstructor().newInstance();
            assertSame(connectorB, connectorOf(secondInstance), "sibling adapter must refresh from shared connector");
            assertSame(connectorB, readField(secondInstance, "connector"));

            assertTrue(adapter.equals(new Object[]{"install_bridge", "ProbeBridge", fixtures.bridge, connectorB}));
            Object secondBridge = readField(generatedType, "streamBridge");
            assertNotNull(secondBridge);
            assertNotSame(firstBridge, secondBridge);

            boolean lifecycleControlled = adapter instanceof Filter || adapter instanceof Servlet
                    || adapter instanceof ServletContextListener;
            if (lifecycleControlled) {
                shutdownAdapter(adapter);
                assertEquals(1, shutdownsOf(connectorB), "shutdown must close active connector");
                assertEquals(1, shutdownsOf(secondBridge), "shutdown must close active bridge");
                assertNull(readField(generatedType, "sharedConnector"));
                assertNull(readField(generatedType, "sharedConnectorDigest"));
                assertNull(readField(generatedType, "streamBridge"));
                assertNull(connectorOf(adapter));
            }
            assertNotEquals(generatedType.getClassLoader(), connectorA.getClass().getClassLoader());
        }
    }

    @Test
    void shutdownAdapterClosesConnectorAndBridgeOnEveryAdapterBase() throws Exception {
        FixtureBytes fixtures = fixtures();
        Class<?> connectorType = new ProbeLoader(fixtures).defineConnector();

        List<Object> adapters = Arrays.asList(
                new BaseShutdownProbe(),
                new WebFluxShutdownProbe(),
                new NettyShutdownProbe()
        );
        byte[] digest = sha256(fixtures.connector);
        for (Object adapter : adapters) {
            Object connector = connectorType.getConstructor(byte[].class, byte[].class, int.class, Object.class)
                    .newInstance(PSK, SITE_BASE_ID, 0, null);
            assertTrue(adapter.equals(new Object[]{"bootstrap_connector", connector, digest}));
            assertTrue(adapter.equals(new Object[]{"install_bridge", "ProbeBridge", fixtures.bridge, connector}));
            Object bridge = readField(adapter, "streamBridge");
            assertNotNull(bridge);
            findMethod(adapter.getClass(), "shutdown").invoke(adapter);
            assertEquals(1, shutdownsOf(connector), "connector shutdown on " + adapter.getClass().getName());
            assertEquals(1, shutdownsOf(bridge), "bridge shutdown on " + adapter.getClass().getName());
            assertNull(readField(adapter, "sharedConnector"));
            assertNull(readField(adapter, "sharedConnectorDigest"));
            assertNull(readField(adapter, "streamBridge"));
            assertNull(readField(adapter, "connector"));
        }
    }

    private static final class ProbeLoader extends ClassLoader {
        private final FixtureBytes fixtures;

        ProbeLoader(FixtureBytes fixtures) {
            super(NoOneAdapterIsolationTest.class.getClassLoader());
            this.fixtures = fixtures;
        }

        Class<?> defineConnector() {
            return defineClass("ProbeConnector", fixtures.connector, 0, fixtures.connector.length);
        }
    }

    private static final class BaseShutdownProbe extends NoOneAdapterBase {
        void shutdown() {
            shutdownAdapter();
        }
    }

    private static final class WebFluxShutdownProbe extends NoOneWebFluxAdapterBase {
        void shutdown() {
            shutdownAdapter();
        }
    }

    private static final class NettyShutdownProbe extends NoOneNettyAdapterBase {
        void shutdown() {
            shutdownAdapter();
        }
    }
}
