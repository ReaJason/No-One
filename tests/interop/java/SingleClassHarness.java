import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.util.Map;

public final class SingleClassHarness extends ClassLoader {
    private static byte[] readAllBytes(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }

    private static byte[] hexDecode(String s) {
        byte[] out = new byte[s.length() / 2];
        for (int i = 0; i < out.length; i++) out[i] = (byte) ((Character.digit(s.charAt(i * 2), 16) << 4) | Character.digit(s.charAt(i * 2 + 1), 16));
        return out;
    }

    private static String hexEncode(byte[] b) {
        String digits = "0123456789abcdef";
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < b.length; i++) out.append(digits.charAt((b[i] & 255) >>> 4)).append(digits.charAt(b[i] & 15));
        return out.toString();
    }

    private static String extractJsonString(String json, String key) {
        String pattern = "\"" + key + "\"";
        int index = json.indexOf(pattern);
        int colon = json.indexOf(':', index + pattern.length());
        int first = json.indexOf('"', colon + 1);
        int second = json.indexOf('"', first + 1);
        return json.substring(first + 1, second);
    }

    private static int extractJsonInt(String json, String key) {
        String pattern = "\"" + key + "\"";
        int index = json.indexOf(pattern);
        int at = json.indexOf(':', index + pattern.length()) + 1;
        while (at < json.length() && !Character.isDigit(json.charAt(at))) at++;
        int start = at;
        while (at < json.length() && Character.isDigit(json.charAt(at))) at++;
        return (int) Long.parseLong(json.substring(start, at));
    }

    private Class loadSingleClassFile(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }

    public static void main(String[] args) throws Exception {
        byte[] classBytes = readAllBytes(args[0]);
        Class connectorClass = new SingleClassHarness().loadSingleClassFile(classBytes);
        String json = new String(readAllBytes(args[1]), "UTF8");
        byte[] psk = hexDecode(extractJsonString(json, "psk_hex"));
        byte[] baseId = hexDecode(extractJsonString(json, "site_base_id_hex"));
        Object connector = connectorClass.getConstructor(new Class[]{byte[].class, byte[].class, Integer.TYPE}).newInstance(new Object[]{psk, baseId, new Integer(0)});
        int now = extractJsonInt(json, "timestamp_unix");
        Integer nowObj = new Integer(now);
        byte[] handshake = hexDecode(extractJsonString(json, "handshake_req_wire_hex"));
        byte[] echo = hexDecode(extractJsonString(json, "unary_echo_req_wire_hex"));
        byte[][] holder = new byte[1][];
        boolean passThrough = !connector.equals((Object)new Object[]{"frame", "ordinary http".getBytes("UTF8"), holder, nowObj}) && holder[0] == null;
        boolean handshakeOK = connector.equals((Object)new Object[]{"frame", handshake, holder, nowObj});
        byte[] handshakeResp = holder[0];
        boolean echoOK = connector.equals((Object)new Object[]{echo, holder, nowObj});
        byte[] echoResp = holder[0];
        boolean replay = !connector.equals((Object)new Object[]{"frame", echo, holder, nowObj});
        byte[] tampered = (byte[]) echo.clone();
        tampered[32] ^= 1;
        boolean tamper = !connector.equals((Object)new Object[]{"frame", tampered, holder, nowObj});
        boolean expired = !connector.equals((Object)new Object[]{"frame", echo, holder, new Integer(now + 121)});
        boolean protocolOK = handshakeOK && echoOK;
        if ((handshakeResp[3] & NoOneConnector.FLAG_RESPONSE) == 0 || (echoResp[3] & NoOneConnector.FLAG_RESPONSE) == 0) {
            throw new RuntimeException("response direction flag missing");
        }
        if (!protocolOK) {
            try {
                connectorClass.getMethod("handleInboundFrame", new Class[]{byte[].class, Integer.TYPE}).invoke(connector, new Object[]{handshake, nowObj});
            } catch (java.lang.reflect.InvocationTargetException error) {
                error.getTargetException().printStackTrace();
            }
            throw new RuntimeException("NNEP/3.0 unary/handshake exchange failed handshake=" + handshakeOK + " echo=" + echoOK);
        }

        long started = System.currentTimeMillis();
        for (int i = 0; i < 20; i++) {
            byte[] unique = (byte[]) echo.clone();
            unique[28] ^= (byte) (i + 1);
            connector.equals((Object)new Object[]{"frame", unique, holder, nowObj});
        }
        long avgMicros = (System.currentTimeMillis() - started) * 1000L / 20L;
        StringBuffer out = new StringBuffer();
        out.append("{\n  \"runtime_name\": \"Java ").append(System.getProperty("java.version", "1.5"))
                .append(" (NNEP/3.0, major 49.0)\",\n")
                .append("  \"pass_through_rejected\": ").append(passThrough).append(",\n")
                .append("  \"tamper_rejected\": ").append(tamper).append(",\n")
                .append("  \"replay_rejected\": ").append(replay && expired).append(",\n")
                .append("  \"handshake_resp_wire_hex\": \"").append(hexEncode(handshakeResp)).append("\",\n")
                .append("  \"echo_resp_wire_hex\": \"").append(hexEncode(echoResp)).append("\",\n")
                .append("  \"avg_op_micros\": ").append(avgMicros).append("\n}\n");
        FileOutputStream file = new FileOutputStream(args[2]);
        file.write(out.toString().getBytes("UTF8"));
        file.close();
        System.out.println("Verified NNEP/3.0 single class: " + classBytes.length + " bytes");
    }
}
