package fixture.support;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.net.HttpURLConnection;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.Arrays;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.Map;

public final class PluginRuntime {

    public interface KeyReader {
        byte[] encryption() throws Exception;

        byte[] decryption() throws Exception;
    }

    private static final class PluginClassLoader extends ClassLoader {
        PluginClassLoader(ClassLoader parent) {
            super(parent);
        }

        Class<?> define(byte[] bytes) {
            return defineClass(null, bytes, 0, bytes.length);
        }
    }

    private PluginRuntime() {
    }

    public static Object loadPlugin(String path) throws Exception {
        byte[] bytes = Files.readAllBytes(new File(path).toPath());
        Class<?> type = new PluginClassLoader(PluginRuntime.class.getClassLoader()).define(bytes);
        return type.newInstance();
    }

    public static Map exec(Object plugin, Map args) {
        Map out = new LinkedHashMap();
        Object[] payload = new Object[]{"exec", args, out};
        require(Boolean.TRUE.equals(plugin.equals(payload)), "plugin exec ABI rejected payload");
        return out;
    }

    public static Map args(Object... pairs) {
        require((pairs.length % 2) == 0, "argument pairs must have even length");
        Map args = new LinkedHashMap();
        for (int i = 0; i < pairs.length; i += 2) {
            args.put(String.valueOf(pairs[i]), String.valueOf(pairs[i + 1]));
        }
        return args;
    }

    public static void runKeyScenario(Object plugin, KeyReader reader) throws Exception {
        byte[] initial = pattern(0x10, 16);
        byte[] key16 = pattern(0x20, 16);
        byte[] key24 = pattern(0x40, 24);
        byte[] key32 = pattern(0x60, 32);

        Map defaultShow = exec(plugin, new LinkedHashMap());
        assertKeyReport(defaultShow, initial, false);
        assertBackend(reader, initial);

        Map show = exec(plugin, args("action", "show"));
        assertKeyReport(show, initial, false);

        Map setHex = exec(plugin, args("action", "set", "key", hex(key16)));
        assertKeyReport(setHex, key16, true);
        assertBackend(reader, key16);

        Map showHex = exec(plugin, args("action", "show"));
        assertKeyReport(showHex, key16, false);

        Map setBase64 = exec(plugin, args(
            "action", "set",
            "new_key", Base64.getEncoder().encodeToString(key24)));
        assertKeyReport(setBase64, key24, true);
        assertBackend(reader, key24);

        Map setHex32 = exec(plugin, args("action", "set", "key", hex(key32)));
        assertKeyReport(setHex32, key32, true);
        assertBackend(reader, key32);

        assertError(exec(plugin, args("action", "bogus")), "invalid_action");
        assertError(exec(plugin, args("action", "set")), "invalid_argument");
        assertError(exec(plugin, args("action", "set", "key", "AB==")), "invalid_argument");
        assertError(exec(plugin, args(
            "action", "set",
            "key", Base64.getEncoder().encodeToString(new byte[15]))), "invalid_argument");
        assertError(exec(plugin, args("action", "set", "new_key", "not-base64!")), "invalid_argument");
        assertBackend(reader, key32);
    }

    public static void assertBackend(KeyReader reader, byte[] expected) throws Exception {
        byte[] encryption = reader.encryption();
        byte[] decryption = reader.decryption();
        require(Arrays.equals(expected, encryption),
            "Shiro encryption cipher key readback mismatch: expected=" + hex(expected)
                + ", actual=" + hex(encryption));
        require(Arrays.equals(expected, decryption),
            "Shiro decryption cipher key readback mismatch: expected=" + hex(expected)
                + ", actual=" + hex(decryption));
    }

    public static void assertKeyReport(Map out, byte[] key, boolean modified) {
        String expectedHex = hex(key);
        String expectedBase64 = Base64.getEncoder().encodeToString(key);
        require("1".equals(String.valueOf(out.get("ok"))), "plugin result is not ok: " + out);
        require(expectedHex.equals(String.valueOf(out.get("key_hex"))),
            "key_hex mismatch: " + out);
        require(expectedBase64.equals(String.valueOf(out.get("key_base64"))),
            "key_base64 mismatch: " + out);
        require(String.valueOf(key.length).equals(String.valueOf(out.get("key_length"))),
            "key_length mismatch: " + out);
        require(expectedHex.equals(String.valueOf(out.get("encryption_key_hex"))),
            "encryption_key_hex mismatch: " + out);
        require(expectedHex.equals(String.valueOf(out.get("decryption_key_hex"))),
            "decryption_key_hex mismatch: " + out);
        require(String.valueOf(out.get("manager_class")).indexOf("CookieRememberMeManager") >= 0,
            "manager_class mismatch: " + out);
        require(String.valueOf(out.get("security_manager_class")).indexOf("DefaultWebSecurityManager") >= 0,
            "security_manager_class mismatch: " + out);
        require(String.valueOf(out.get("key_source")).length() > 0,
            "key_source is empty: " + out);
        require("1".equals(String.valueOf(out.get("in_memory"))),
            "in_memory mismatch: " + out);
        String notes = String.valueOf(out.get("notes"));
        require(notes.indexOf("Spring WebApplicationContext") >= 0,
            "notes must describe Spring WebApplicationContext support: " + notes);
        require(notes.indexOf("Tomcat") >= 0,
            "notes must describe Tomcat context support: " + notes);
        require(notes.indexOf("object graph") >= 0,
            "notes must describe object graph support: " + notes);
        require(notes.indexOf("does not scan Spring contexts") < 0,
            "notes contain obsolete Spring exclusion: " + notes);
        if (modified) {
            require("1".equals(String.valueOf(out.get("modified"))),
                "modified mismatch: " + out);
            String writeSource = String.valueOf(out.get("write_source"));
            require(writeSource.indexOf("setEncryptionCipherKey") >= 0
                    && writeSource.indexOf("setDecryptionCipherKey") >= 0,
                "write_source must include both setters: " + writeSource);
        } else {
            require(!"1".equals(String.valueOf(out.get("modified"))),
                "show unexpectedly reported modified: " + out);
        }
    }

    public static void assertError(Map out, String expectedCode) {
        require("0".equals(String.valueOf(out.get("ok"))), "expected error " + expectedCode + ": " + out);
        require(expectedCode.equals(String.valueOf(out.get("error_code"))),
            "expected error_code=" + expectedCode + ", got " + out);
        require(out.get("error_message") != null, "missing error_message: " + out);
    }

    public static void assertClassMissing(String className) {
        try {
            Class.forName(className, false, PluginRuntime.class.getClassLoader());
            throw new IllegalStateException("parent classpath unexpectedly contains " + className);
        } catch (ClassNotFoundException expected) {
        }
    }

    public static byte[] pattern(int start, int length) {
        byte[] result = new byte[length];
        for (int i = 0; i < length; i++) {
            result[i] = (byte) ((start + i) & 0xff);
        }
        return result;
    }

    public static String hex(byte[] data) {
        char[] digits = "0123456789abcdef".toCharArray();
        StringBuilder result = new StringBuilder(data.length * 2);
        for (int i = 0; i < data.length; i++) {
            int value = data[i] & 0xff;
            result.append(digits[value >>> 4]);
            result.append(digits[value & 0x0f]);
        }
        return result.toString();
    }

    public static String httpGet(String url, int timeoutMillis) throws IOException {
        HttpURLConnection connection = (HttpURLConnection) new URL(url).openConnection();
        connection.setConnectTimeout(timeoutMillis);
        connection.setReadTimeout(timeoutMillis);
        connection.setRequestMethod("GET");
        try {
            int status = connection.getResponseCode();
            InputStream input = status >= 200 && status < 400
                ? connection.getInputStream() : connection.getErrorStream();
            String body = input == null ? "" : readString(input);
            if (status < 200 || status >= 300) {
                throw new IOException("HTTP " + status + " for " + url + ": " + body);
            }
            return body;
        } finally {
            connection.disconnect();
        }
    }

    public static String waitForHttp(String url, long timeoutMillis) throws Exception {
        long deadline = System.currentTimeMillis() + timeoutMillis;
        Throwable lastFailure = null;
        while (System.currentTimeMillis() < deadline) {
            try {
                return httpGet(url, 2000);
            } catch (Throwable failure) {
                lastFailure = failure;
                Thread.sleep(100L);
            }
        }
        throw new IllegalStateException("HTTP endpoint did not become ready: " + url, lastFailure);
    }

    public static String describe(Throwable failure) {
        StringWriter buffer = new StringWriter();
        failure.printStackTrace(new PrintWriter(buffer));
        return buffer.toString();
    }

    public static void require(boolean condition, String message) {
        if (!condition) {
            throw new AssertionError(message);
        }
    }

    private static String readString(InputStream input) throws IOException {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        byte[] buffer = new byte[4096];
        int read;
        try {
            while ((read = input.read(buffer)) != -1) {
                output.write(buffer, 0, read);
            }
        } finally {
            input.close();
        }
        return new String(output.toByteArray(), StandardCharsets.UTF_8);
    }
}
