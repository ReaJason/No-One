import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.util.Map;

public final class VectorsHarness extends ClassLoader {
    private static byte[] readAllBytes(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }

    private static String get(String json, String key) {
        String pattern = "\"" + key + "\"";
        int index = json.indexOf(pattern);
        int at = json.indexOf(':', index + pattern.length());
        int first = json.indexOf('"', at + 1);
        int second = json.indexOf('"', first + 1);
        return json.substring(first + 1, second);
    }

    private static byte[] hex(String value) {
        byte[] out = new byte[value.length() / 2];
        for (int i = 0; i < out.length; i++) out[i] = (byte) ((Character.digit(value.charAt(i * 2), 16) << 4) | Character.digit(value.charAt(i * 2 + 1), 16));
        return out;
    }

    private static String hex(byte[] value) {
        StringBuffer out = new StringBuffer();
        String digits = "0123456789abcdef";
        for (int i = 0; i < value.length; i++) out.append(digits.charAt((value[i] & 255) >>> 4)).append(digits.charAt(value[i] & 15));
        return out.toString();
    }

    private Class load(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }

    public static void main(String[] args) throws Exception {
        Class cls = new VectorsHarness().load(readAllBytes(args[0]));
        String json = new String(readAllBytes(args[1]), "UTF8");
        String[] names = new String[]{"empty_map_hex", "all_tags_hex", "int_boundaries_hex", "nested_handshake_hex"};
        for (int i = 0; i < names.length; i++) {
            byte[] expected = hex(get(json, names[i]));
            java.lang.reflect.Method decode = cls.getMethod("decodeMap", new Class[]{byte[].class});
            Map value = (Map) decode.invoke(null, new Object[]{expected});
            if (value == null) throw new RuntimeException("cannot decode " + names[i]);
            java.lang.reflect.Method encode = cls.getMethod("encodeNTLV", new Class[]{Map.class});
            byte[] actual = (byte[]) encode.invoke(null, new Object[]{value});
            if (!hex(expected).equals(hex(actual))) throw new RuntimeException("non-deterministic NTLV: " + names[i]);
        }
        byte[][] invalid = new byte[][]{
            {7, 0, 1, 0, 1, 'a', 1, 2},
            {7, 0, 1, 0, 1, 'a', 2, 0},
            {7, 0, 1, 0, 1, 'a', 4, 0, 0, 0, 4, 'x'},
            {7, 0, 1, 0, 1, 'a', 8},
            {7, 0, 1, 0, 1, 'a', 6, 0, 0, 0, 1, 8},
            {7, 0, 1, 0, 1, 'a', 6, 0, 0, 0, 1, 2, 0},
            {7, 0, 1, 0, 1, 'a', 7, 0, 0, 0, 1, 0, 1, 'b', 8},
            {7, 0, 1, 0, 1, 'a', 3, 0},
            {7, 0, 1, 0, 1, 'a', 4, 0}
        };
        java.lang.reflect.Method decode = cls.getMethod("decodeMap", new Class[]{byte[].class});
        for (int i = 0; i < invalid.length; i++) {
            if (decode.invoke(null, new Object[]{invalid[i]}) != null) throw new RuntimeException("accepted malformed NTLV case " + i);
        }
        Map boundaries = new java.util.LinkedHashMap();
        boundaries.put("negative32", new Integer(-2147483648));
        boundaries.put("negative64", new Long(-9223372036854775808L));
        boundaries.put("nil", null);
        java.lang.reflect.Method encode = cls.getMethod("encodeNTLV", new Class[]{Map.class});
        Map roundTrip = (Map) decode.invoke(null, new Object[]{encode.invoke(null, new Object[]{boundaries})});
        if (!boundaries.equals(roundTrip)) throw new RuntimeException("negative/null NTLV roundtrip mismatch");
        System.out.println("Verified Go NTLV golden vectors and negative integer/null/malformed cases");
    }
}
