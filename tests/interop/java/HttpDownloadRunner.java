import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.InputStreamReader;
import java.io.OutputStreamWriter;
import java.io.PrintWriter;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.Map;

public final class HttpDownloadRunner extends ClassLoader {
    private static byte[] readAll(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[8192];
        int n;
        while ((n = in.read(buf)) != -1) {
            out.write(buf, 0, n);
        }
        in.close();
        return out.toByteArray();
    }

    private static String b64(String value) {
        return Base64.getEncoder().encodeToString(value.getBytes(StandardCharsets.UTF_8));
    }

    private static String valueText(Object value) {
        if (value == null) return "";
        if (value instanceof byte[]) return new String((byte[]) value, StandardCharsets.UTF_8);
        return String.valueOf(value);
    }

    public static void main(String[] args) throws Exception {
        HttpDownloadRunner loader = new HttpDownloadRunner();
        byte[] pluginBytes = readAll(args[0]);
        Class<?> cls = loader.defineClass(null, pluginBytes, 0, pluginBytes.length);
        Object plugin = cls.newInstance();
        BufferedReader in = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        PrintWriter out = new PrintWriter(new OutputStreamWriter(System.out, StandardCharsets.UTF_8), true);
        Base64.Decoder dec = Base64.getDecoder();
        String line;
        while ((line = in.readLine()) != null) {
            if (line.equals("CLOSE")) {
                try {
                    plugin.equals(new Object[]{"close"});
                    out.println("RESULT\tok=" + b64("1"));
                } catch (Throwable err) {
                    out.println("RUNNER_ERROR\tmessage=" + b64(String.valueOf(err)));
                }
                continue;
            }
            if (!line.startsWith("RUN\t")) continue;
            try {
                String[] parts = line.split("\t");
                Map<String, Object> callArgs = new LinkedHashMap<String, Object>();
                for (int i = 1; i < parts.length; i++) {
                    int colon = parts[i].indexOf(':');
                    if (colon < 0) continue;
                    String key = new String(dec.decode(parts[i].substring(0, colon)), StandardCharsets.UTF_8);
                    String val = new String(dec.decode(parts[i].substring(colon + 1)), StandardCharsets.UTF_8);
                    callArgs.put(key, val);
                }
                Map<String, Object> result = new LinkedHashMap<String, Object>();
                plugin.equals(new Object[]{"exec", callArgs, result});
                StringBuilder row = new StringBuilder("RESULT");
                for (Map.Entry<String, Object> entry : result.entrySet()) {
                    row.append('\t').append(b64(entry.getKey())).append(':').append(b64(valueText(entry.getValue())));
                }
                out.println(row.toString());
            } catch (Throwable err) {
                out.println("RUNNER_ERROR\tmessage=" + b64(String.valueOf(err)));
            }
        }
    }
}
