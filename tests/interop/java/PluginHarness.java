import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.util.Vector;

/**
 * Loads single dist/NoOneConnector.class via ClassLoader.defineClass(),
 * runs all P0 plugin & diag.sys_info wire frames from plugin_fixture_java.json
 * strictly through Object#equals(Object[]), and writes plugin_out_java*.json.
 */
public final class PluginHarness extends ClassLoader {

    private static byte[] readAllBytes(String path) throws Exception {
        FileInputStream fis = new FileInputStream(path);
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = fis.read(buf)) != -1) bos.write(buf, 0, n);
        fis.close();
        return bos.toByteArray();
    }

    private static byte[] hexDecode(String s) {
        int len = s.length() / 2;
        byte[] out = new byte[len];
        for (int i = 0; i < len; i++) {
            out[i] = (byte) ((Character.digit(s.charAt(i * 2), 16) << 4) | Character.digit(s.charAt(i * 2 + 1), 16));
        }
        return out;
    }

    private static String hexEncode(byte[] b) {
        String d = "0123456789abcdef";
        StringBuffer sb = new StringBuffer(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(d.charAt(v >>> 4)).append(d.charAt(v & 0x0f));
        }
        return sb.toString();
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

    private static Vector parseSteps(String json) {
        Vector steps = new Vector();
        int arrStart = json.indexOf("\"steps\"");
        int pos = json.indexOf('[', arrStart);
        while (true) {
            int nameKey = json.indexOf("\"name\"", pos);
            if (nameKey < 0) break;
            int nq1 = json.indexOf('"', json.indexOf(':', nameKey) + 1);
            int nq2 = json.indexOf('"', nq1 + 1);
            String name = json.substring(nq1 + 1, nq2);

            int wireKey = json.indexOf("\"wire_hex\"", nq2);
            int wq1 = json.indexOf('"', json.indexOf(':', wireKey) + 1);
            int wq2 = json.indexOf('"', wq1 + 1);
            String wireHex = json.substring(wq1 + 1, wq2);
            steps.addElement(new String[]{name, wireHex});
            pos = wq2 + 1;
        }
        return steps;
    }

    private Class loadSingle(byte[] b) {
        return defineClass("NoOneConnector", b, 0, b.length);
    }

    public static void main(String[] args) throws Exception {
        String classFilePath = args[0];
        String fixturePath = args[1];
        String outPath = args[2];

        byte[] classBytes = readAllBytes(classFilePath);
        Class cls = new PluginHarness().loadSingle(classBytes);

        String json = new String(readAllBytes(fixturePath), "UTF8");
        java.util.regex.Matcher key = java.util.regex.Pattern.compile("\"psk_hex\"\\s*:\\s*\"([0-9a-fA-F]{64})\"").matcher(json);
        if (!key.find()) throw new IllegalArgumentException("missing fixture PSK");
        Object connector = cls.getConstructor(byte[].class).newInstance(new Object[]{hexDecode(key.group(1))});
        int nowUnix = extractJsonInt(json, "timestamp_unix");
        Integer nowObj = new Integer(nowUnix);
        Vector steps = parseSteps(json);

        StringBuffer out = new StringBuffer();
        String rtName = "Java " + System.getProperty("java.version", "1.5") + " (NoOneConnector.class=" + classBytes.length + "B)";
        out.append("{\n  \"runtime_name\": \"").append(rtName).append("\",\n  \"responses\": {\n");

        byte[][] holder = new byte[1][];
        for (int i = 0; i < steps.size(); i++) {
            String[] st = (String[]) steps.elementAt(i);
            byte[] reqWire = hexDecode(st[1]);
            holder[0] = null;
            boolean ok = connector.equals(new Object[]{reqWire, holder, nowObj});
            if (!ok || holder[0] == null) {
                throw new RuntimeException("Connector returned null for step " + st[0]);
            }
            if (i > 0) out.append(",\n");
            out.append("    \"").append(st[0]).append("\": \"").append(hexEncode(holder[0])).append("\"");
        }
        out.append("\n  }\n}\n");

        FileOutputStream fos = new FileOutputStream(outPath);
        fos.write(out.toString().getBytes("UTF8"));
        fos.close();
        System.out.println("Verified P0 plugin suite on " + rtName + " (" + steps.size() + " steps)");
    }
}
