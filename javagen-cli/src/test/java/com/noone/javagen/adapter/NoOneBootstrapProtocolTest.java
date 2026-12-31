package com.noone.javagen.adapter;

import com.noone.javagen.ClassNameRandomizer;
import com.noone.javagen.Nnep2TestVectors;
import com.reajason.javaweb.memshell.ShellType;
import org.junit.jupiter.api.Test;

import java.nio.ByteBuffer;
import java.util.Arrays;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneBootstrapProtocolTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;

    static {
        for (int index = 0; index < PSK.length; index++) PSK[index] = (byte) index;
        try {
            SITE_BASE_ID = Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    @Test
    void generatedServletStagesChunksAndPassesBusinessWithoutSecondReplayConsumption() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate("Tomcat", ShellType.FILTER,
                "test.bootstrap.ServletChunks");
        Object adapter = type.getConstructor().newInstance();
        byte[] initial = Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID, NoOneBootstrapFixture.now(),
                java.util.Collections.<String, Object>singletonMap("op", "ping"));
        byte[] challenge = NoOneBootstrapFixture.invoke(adapter, initial);
        NoOneBootstrapFixture.assertChallenge(challenge, PSK, SITE_BASE_ID, 2 | 0x0100);
        assertNull(NoOneBootstrapFixture.invoke(adapter, initial));

        byte[] raw = NoOneConnectorSourceFixture.compileCurrentConnector();
        String className = ClassNameRandomizer.sampleConnectorClassName();
        byte[] renamed = ClassNameRandomizer.renameClass(raw, className);
        byte[] compressed = NoOneBootstrapFixture.gzip(renamed);
        int split = compressed.length / 2;
        byte[] transferId = new byte[]{9, 8, 7, 6, 5, 4, 3, 2};
        byte[] first = NoOneBootstrapFixture.stageFrame(PSK, SITE_BASE_ID, renamed, className,
                transferId, 0, 2, Arrays.copyOf(compressed, split), compressed.length, true);
        byte[] firstResponse = NoOneBootstrapFixture.invoke(adapter, first);
        Nnep2TestVectors.UnpackedResponse firstFrame =
                Nnep2TestVectors.unpackResponseFrame(firstResponse, PSK, SITE_BASE_ID);
        assertEquals(0x21, firstFrame.flags);
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 0, 0, 1}, firstFrame.payload);
        assertNull(NoOneBootstrapFixture.connector(adapter));
        byte[] last = NoOneBootstrapFixture.stageFrame(PSK, SITE_BASE_ID, renamed, className,
                transferId, 1, 2, Arrays.copyOfRange(compressed, split, compressed.length), compressed.length, true);
        byte[] lastResponse = NoOneBootstrapFixture.invoke(adapter, last);
        Nnep2TestVectors.UnpackedResponse lastFrame =
                Nnep2TestVectors.unpackResponseFrame(lastResponse, PSK, SITE_BASE_ID);
        assertEquals(0x21, lastFrame.flags);
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0}, lastFrame.payload);
        Object connector = NoOneBootstrapFixture.connector(adapter);
        assertNotNull(connector);
        assertEquals(className, connector.getClass().getName());
        Map<String, Object> pong = NoOneBootstrapFixture.pingAfterStage(adapter, PSK, SITE_BASE_ID);
        assertEquals("1", pong.get("pong"));
        byte[] replay = NoOneBootstrapFixture.invoke(adapter, last);
        assertNull(replay);
    }

    @Test
    void digestFailureProducesStructuredErrorAndDoesNotInstallConnector() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate("Tomcat", ShellType.FILTER,
                "test.bootstrap.ServletDigestFailure");
        Object adapter = type.getConstructor().newInstance();
        byte[] raw = NoOneConnectorSourceFixture.compileCurrentConnector();
        String className = ClassNameRandomizer.sampleConnectorClassName();
        byte[] renamed = ClassNameRandomizer.renameClass(raw, className);
        byte[] compressed = NoOneBootstrapFixture.gzip(renamed);
        byte[] damaged = renamed.clone();
        damaged[damaged.length - 1] ^= 1;
        byte[] request = NoOneBootstrapFixture.stageFrame(PSK, SITE_BASE_ID, damaged, className,
                new byte[8], 0, 1, compressed, compressed.length, true);
        assertEquals("digest_mismatch", NoOneBootstrapFixture.error(
                NoOneBootstrapFixture.invoke(adapter, request), PSK, SITE_BASE_ID));
        assertNull(NoOneBootstrapFixture.connector(adapter));
    }

    @Test
    void invalidAuthenticationAndTimestampDoNotProduceBootstrapResponse() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate("Tomcat", ShellType.FILTER,
                "test.bootstrap.ServletAuthentication");
        Object adapter = type.getConstructor().newInstance();
        byte[] invalid = Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID, NoOneBootstrapFixture.now(),
                java.util.Collections.<String, Object>singletonMap("op", "ping"));
        invalid[invalid.length - 1] ^= 1;
        assertNull(NoOneBootstrapFixture.invoke(adapter, invalid));
        assertNull(NoOneBootstrapFixture.invoke(adapter,
                Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID, NoOneBootstrapFixture.now() - 121,
                        java.util.Collections.<String, Object>singletonMap("op", "ping"))));
    }

    @Test
    void inlineExecutionLoadsRandomClassAndReturnsInnerBusinessResponse() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate("Tomcat", ShellType.FILTER,
                "test.bootstrap.ServletInline");
        Object adapter = type.getConstructor().newInstance();
        byte[] renamed = ClassNameRandomizer.renameClass(NoOneConnectorSourceFixture.compileCurrentConnector(),
                ClassNameRandomizer.sampleConnectorClassName());
        byte[] compressed = NoOneBootstrapFixture.gzip(renamed);
        byte[] inner = Nnep2TestVectors.unaryRequest(PSK, SITE_BASE_ID, NoOneBootstrapFixture.now(),
                java.util.Collections.<String, Object>singletonMap("op", "ping"));
        byte[] request = NoOneBootstrapFixture.inlineFrame(PSK, SITE_BASE_ID, renamed,
                new org.objectweb.asm.ClassReader(renamed).getClassName().replace('/', '.'),
                compressed, inner, true);
        byte[] response = NoOneBootstrapFixture.invoke(adapter, request);
        assertEquals("1", Nnep2TestVectors.unpackResponse(response, PSK, SITE_BASE_ID).get("pong"));
        Nnep2TestVectors.UnpackedResponse responseFrame =
                Nnep2TestVectors.unpackResponseFrame(response, PSK, SITE_BASE_ID);
        for (int index = 0; index < 12; index++) {
            assertEquals((byte) (0x50 + index), responseFrame.header[36 + index]);
        }
        assertNull(NoOneBootstrapFixture.connector(adapter));
    }

    @Test
    void webFluxAndNettyExposeWorkingBootstrapWithoutAdapterHelperClasses() throws Exception {
        Class<?> webFluxType = NoOneServletStreamRegressionTest.generate("SpringWebFlux",
                ShellType.SPRING_WEBFLUX_WEB_FILTER, "test.bootstrap.WebFlux");
        Object webFlux = webFluxType.getConstructor().newInstance();
        Object webFluxConnector = NoOneBootstrapFixture.stage(webFlux, PSK, SITE_BASE_ID);
        assertEquals("1", NoOneBootstrapFixture.pingAfterStage(webFlux, PSK, SITE_BASE_ID).get("pong"));
        assertNotNull(webFluxConnector);

        Class<?> nettyType = NoOneServletStreamRegressionTest.generate("SpringWebFlux",
                ShellType.NETTY_HANDLER, "test.bootstrap.Netty");
        Object netty = nettyType.getConstructor().newInstance();
        Object nettyConnector = NoOneBootstrapFixture.stage(netty, PSK, SITE_BASE_ID);
        assertNotNull(nettyConnector);
        assertEquals("1", NoOneBootstrapFixture.pingAfterStage(netty, PSK, SITE_BASE_ID).get("pong"));
    }
}
