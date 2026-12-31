package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Map;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
final class NoOneJsonTrafficStreamFixture {
    private NoOneJsonTrafficStreamFixture() {
    }

    static Class<?> generate(String server, String shellType, String className, byte[] psk) throws Exception {
        ShellConfig config = ShellConfig.builder().server(server).shellTool("NoOne").shellType(shellType)
                .targetJreVersion(52).jakarta(false).shrink(true).build();
        InjectorConfig injector = InjectorConfig.builder().shellClassName(className)
                .injectorClassName(className + "Injector").urlPattern("/*").build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        tool.setShellTemplateClassName("Tomcat".equals(server) ? "com.noone.javagen.adapter.NoOneFilterAdapter"
                : "com.noone.javagen.adapter.NoOneSpringWebFluxNettyHandlerAdapter");
        tool.setPskHex(hex(psk));
        tool.setSiteBaseIdHex(hex(com.noone.javagen.Nnep2TestVectors.defaultSiteBaseId(psk)));
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        tool.setRequestMethod("POST");
        tool.setRequestContentType("application/json");
        tool.setRequestCarrierType("template");
        tool.setRequestLeftAnchor("{\"meta\":{\"ts\":\"x\"},\"data\":\"");
        tool.setRequestRightAnchor("\"}");
        tool.setRequestEncoding("base64url");
        tool.setReqHeaders(new String[]{"X-Api-Channel", "sync"});
        tool.setRespCarrierType("template");
        tool.setRespTemplatePrefix("{\"code\":0,\"msg\":\"ok\",\"data\":\"");
        tool.setRespTemplateSuffix("\"}");
        tool.setRespEncoding("base64url");
        tool.setRespContentType("application/json");
        tool.setRespStatus(202);
        tool.setRespHeaders(new String[]{"X-Profile", "kept", "Content-Type", "application/octet-stream",
                "Transfer-Encoding", "identity"});
        MemShellResult result = Main.generateConnector(config, injector, tool);
        return new ClassLoader(NoOneJsonTrafficStreamFixture.class.getClassLoader()) {
            Class<?> define() {
                return defineClass(className, result.getShellBytes(), 0, result.getShellBytes().length);
            }

            @Override
            public InputStream getResourceAsStream(String name) {
                if (name.equals(className.replace('.', '/') + ".class")
                        || name.equals("/" + className.replace('.', '/') + ".class")) {
                    return new ByteArrayInputStream(result.getShellBytes());
                }
                return super.getResourceAsStream(name);
            }
        }.define();
    }

    static byte[] jsonRequest(byte[] wire) {
        String body = "{\"meta\":{\"ts\":\"x\"},\"data\":\""
                + Base64.getUrlEncoder().withoutPadding().encodeToString(wire) + "\"}";
        return body.getBytes(StandardCharsets.UTF_8);
    }

    static byte[] jsonResponse(byte[] body) {
        String text = new String(body, StandardCharsets.UTF_8);
        String prefix = "{\"code\":0,\"msg\":\"ok\",\"data\":\"";
        if (!text.startsWith(prefix) || !text.endsWith("\"}")) throw new AssertionError(text);
        return Base64.getUrlDecoder().decode(text.substring(prefix.length(), text.length() - 2));
    }

    static byte[] jsonSseWire(byte[] body) {
        String text = new String(body, StandardCharsets.UTF_8);
        while (text.startsWith(":")) {
            int split = text.indexOf("\n\n");
            if (split < 0) throw new AssertionError(text);
            text = text.substring(split + 2);
        }
        String prefix = "data: {\"code\":0,\"msg\":\"ok\",\"data\":\"";
        if (!text.startsWith(prefix) || !text.endsWith("\"}\n\n")) throw new AssertionError(text);
        String encoded = text.substring(prefix.length(), text.length() - 4);
        return Base64.getUrlDecoder().decode(encoded);
    }

    static byte[] readSseEventChunk(InputStream input) throws IOException {
        while (true) {
            byte[] chunk = readChunk(input);
            String text = new String(chunk, StandardCharsets.UTF_8);
            if (text.startsWith(":")) {
                assertTrue(text.endsWith("\n\n"), text);
                continue;
            }
            return chunk;
        }
    }

    static byte[] jsonSse(byte[] body, byte[] psk, byte[] site, int expectedMode, byte[] expectedPayload) throws Exception {
        byte[] wire = jsonSseWire(body);
        com.noone.javagen.Nnep2TestVectors.UnpackedResponse unpacked =
                com.noone.javagen.Nnep2TestVectors.unpackResponseFrame(wire, psk, site);
        assertEquals(expectedMode, unpacked.mode);
        if (expectedPayload == null) return wire;
        assertArrayEquals(expectedPayload, unpacked.payload);
        return wire;
    }

    static byte[] readHttpHeaders(InputStream input, Map<String, String> headers) throws IOException {
        ByteArrayOutputStream line = new ByteArrayOutputStream();
        int previous = -1;
        while (true) {
            int value = input.read();
            if (value < 0) throw new IOException("unexpected EOF in HTTP headers");
            if (previous == '\r' && value == '\n') {
                String text = line.toString("ISO-8859-1");
                line.reset();
                if ("\r".equals(text)) return null;
                int colon = text.indexOf(':');
                if (colon > 0) headers.put(text.substring(0, colon).toLowerCase(java.util.Locale.ENGLISH),
                        text.substring(colon + 1).trim());
            } else line.write(value);
            previous = value;
        }
    }

    static byte[] readChunk(InputStream input) throws IOException {
        ByteArrayOutputStream line = new ByteArrayOutputStream();
        int previous = -1;
        while (true) {
            int value = input.read();
            if (value < 0) throw new IOException("unexpected EOF in chunk length");
            if (previous == '\r' && value == '\n') break;
            line.write(value);
            previous = value;
        }
        String length = line.toString("ISO-8859-1").trim();
        int separator = length.indexOf(';');
        int size = Integer.parseInt(separator < 0 ? length : length.substring(0, separator), 16);
        byte[] result = input.readNBytes(size);
        assertEquals(size, result.length);
        assertEquals(13, input.read());
        assertEquals(10, input.read());
        return result;
    }

    private static String hex(byte[] value) {
        StringBuilder result = new StringBuilder(value.length * 2);
        for (byte element : value) result.append(String.format("%02x", element));
        return result.toString();
    }
}
