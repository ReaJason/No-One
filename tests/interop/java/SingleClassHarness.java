import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.FileOutputStream;

/**
 * Loads the single NoOneConnector.class file via ClassLoader.defineClass(),
 * instantiates it via newInstance(), and invokes it solely through Object#equals(Object[]).
 */
public final class SingleClassHarness extends ClassLoader {

    private static byte[] readAllBytes(String path) throws Exception {
        FileInputStream fis = new FileInputStream(path);
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = fis.read(buf)) != -1) {
            bos.write(buf, 0, n);
        }
        fis.close();
        return bos.toByteArray();
    }

    private static byte[] hexDecode(String s) {
        int len = s.length() / 2;
        byte[] out = new byte[len];
        for (int i = 0; i < len; i++) {
            int hi = Character.digit(s.charAt(i * 2), 16);
            int lo = Character.digit(s.charAt(i * 2 + 1), 16);
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static String hexEncode(byte[] b) {
        String digits = "0123456789abcdef";
        StringBuffer sb = new StringBuffer(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(digits.charAt(v >>> 4));
            sb.append(digits.charAt(v & 0x0f));
        }
        return sb.toString();
    }

    private static String extractJsonString(String json, String key) {
        String pat = "\"" + key + "\"";
        int idx = json.indexOf(pat);
        int colon = json.indexOf(':', idx + pat.length());
        int q1 = json.indexOf('"', colon + 1);
        int q2 = json.indexOf('"', q1 + 1);
        return json.substring(q1 + 1, q2);
    }

    private static int extractJsonInt(String json, String key) {
        String pat = "\"" + key + "\"";
        int idx = json.indexOf(pat);
        int colon = json.indexOf(':', idx + pat.length());
        int i = colon + 1;
        while (i < json.length() && !Character.isDigit(json.charAt(i))) i++;
        int start = i;
        while (i < json.length() && Character.isDigit(json.charAt(i))) i++;
        return (int) Long.parseLong(json.substring(start, i));
    }

    private Class loadSingleClassFile(byte[] classBytes) {
        return defineClass("NoOneConnector", classBytes, 0, classBytes.length);
    }

    public static void main(String[] args) throws Exception {
        String classFilePath = args[0];
        String fixturePath = args[1];
        String outPath = args[2];

        byte[] singleClassBytes = readAllBytes(classFilePath);
        Class connectorClass = new SingleClassHarness().loadSingleClassFile(singleClassBytes);

        String json = new String(readAllBytes(fixturePath), "UTF8");
        Object connector = connectorClass.getConstructor(byte[].class).newInstance(new Object[]{hexDecode(extractJsonString(json, "psk_hex"))});
        int nowUnix = extractJsonInt(json, "timestamp_unix");
        Integer nowObj = new Integer(nowUnix);

        byte[] pingReq = hexDecode(extractJsonString(json, "ping_req_wire_hex"));
        byte[] echoReq = hexDecode(extractJsonString(json, "echo_req_wire_hex"));
        byte[] relayReq = hexDecode(extractJsonString(json, "relay_req_wire_hex"));
        byte[][] holder = new byte[1][];

        // 1. Non-NNEP pass-through
        boolean matchedNormal = connector.equals(new Object[]{"hello standard http".getBytes("UTF8"), holder, nowObj});
        boolean passThroughOk = (!matchedNormal && holder[0] == null);

        // 2. ping / echo / relay round-trips
        connector.equals(new Object[]{pingReq, holder, nowObj});
        byte[] pingResp = holder[0];

        connector.equals(new Object[]{echoReq, holder, nowObj});
        byte[] echoResp = holder[0];

        connector.equals(new Object[]{relayReq, holder, nowObj});
        byte[] relayResp = holder[0];

        // 3. Header/ciphertext tamper & replay window checks
        byte[] tampered = new byte[echoReq.length];
        System.arraycopy(echoReq, 0, tampered, 0, echoReq.length);
        tampered[16] ^= 0x01;
        boolean tamperOk = !connector.equals(new Object[]{tampered, holder, nowObj});
        boolean replayOk = !connector.equals(new Object[]{echoReq, holder, new Integer(nowUnix + 600)});

        // 4. Micro-benchmark (200 full authenticated request/response cycles)
        long t0 = System.currentTimeMillis();
        int loops = 200;
        for (int i = 0; i < loops; i++) {
            connector.equals(new Object[]{echoReq, holder, nowObj});
        }
        long avgMicros = ((System.currentTimeMillis() - t0) * 1000L) / loops;

        String runtimeName = "Java " + System.getProperty("java.version", "1.5")
                + " (Single NoOneConnector.class=" + singleClassBytes.length + "B, major 49.0)";
        StringBuffer out = new StringBuffer();
        out.append("{\n");
        out.append("  \"runtime_name\": \"").append(runtimeName).append("\",\n");
        out.append("  \"pass_through_rejected\": ").append(passThroughOk).append(",\n");
        out.append("  \"tamper_rejected\": ").append(tamperOk).append(",\n");
        out.append("  \"replay_rejected\": ").append(replayOk).append(",\n");
        out.append("  \"ping_resp_wire_hex\": \"").append(hexEncode(pingResp)).append("\",\n");
        out.append("  \"echo_resp_wire_hex\": \"").append(hexEncode(echoResp)).append("\",\n");
        out.append("  \"relay_resp_wire_hex\": \"").append(hexEncode(relayResp)).append("\",\n");
        out.append("  \"avg_op_micros\": ").append(avgMicros).append("\n");
        out.append("}\n");

        FileOutputStream fos = new FileOutputStream(outPath);
        fos.write(out.toString().getBytes("UTF8"));
        fos.close();
        System.out.println("Verified SINGLE .class (" + singleClassBytes.length + " bytes) on " + runtimeName);
    }
}
