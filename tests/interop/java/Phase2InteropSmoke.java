import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.security.MessageDigest;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.jar.JarEntry;
import java.util.jar.JarOutputStream;
import java.util.zip.GZIPInputStream;

public final class Phase2InteropSmoke {

    private static final class IsolatedPluginLoader extends ClassLoader {
        IsolatedPluginLoader(ClassLoader parent) {
            super(parent);
        }

        Object instantiate(byte[] classBytes) throws Exception {
            Class cls = defineClass(null, classBytes, 0, classBytes.length);
            return cls.getConstructor(new Class[0]).newInstance(new Object[0]);
        }
    }

    private static byte[] readAllBytes(File file) throws Exception {
        FileInputStream in = new FileInputStream(file);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) {
            out.write(buf, 0, n);
        }
        in.close();
        return out.toByteArray();
    }

    private static byte[] sha256(byte[] data) throws Exception {
        return MessageDigest.getInstance("SHA-256").digest(data);
    }

    private static String asStr(Object v) {
        return v == null ? "" : String.valueOf(v);
    }

    private static void check(boolean cond, String msg) {
        if (!cond) {
            throw new RuntimeException("Phase2InteropSmoke failed: " + msg);
        }
    }

    private static Map execPlugin(Object plugin, Map args) {
        Map out = new LinkedHashMap();
        check(plugin.equals(new Object[]{"exec", args, out}), "plugin ABI rejected exec: " + plugin);
        return out;
    }

    private static Map execLayer(Object host, String layerId, byte[] payload, Map layerArgs) throws Exception {
        Map args = new LinkedHashMap();
        args.put("action", "layer_exec");
        args.put("layer_id", layerId);
        if (payload != null) {
            args.put("layer_payload", payload);
            args.put("layer_sha256", sha256(payload));
        }
        args.put("layer_args", layerArgs);
        return execPlugin(host, args);
    }

    private static String decodeJsonPayload(Map out) throws Exception {
        check("1".equals(asStr(out.get("ok"))), "expected ok=1, got: " + out);
        byte[] raw = (byte[]) out.get("d");
        check(raw != null && raw.length > 0, "missing d bytes in output: " + out);
        if ("g".equals(asStr(out.get("z")))) {
            GZIPInputStream gz = new GZIPInputStream(new ByteArrayInputStream(raw));
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            byte[] tmp = new byte[4096];
            int n;
            while ((n = gz.read(tmp)) != -1) {
                buf.write(tmp, 0, n);
            }
            gz.close();
            return new String(buf.toByteArray(), "UTF-8");
        }
        return new String(raw, "UTF-8");
    }

    private static byte[] buildSpiTestJar() throws Exception {
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        JarOutputStream jos = new JarOutputStream(bos);
        JarEntry manifest = new JarEntry("META-INF/MANIFEST.MF");
        jos.putNextEntry(manifest);
        jos.write("Manifest-Version: 1.0\r\n\r\n".getBytes("UTF-8"));
        jos.closeEntry();

        JarEntry spi = new JarEntry("META-INF/services/noone.smoke.SpiContract");
        jos.putNextEntry(spi);
        jos.write("java.lang.String\n".getBytes("UTF-8"));
        jos.closeEntry();
        jos.close();
        return bos.toByteArray();
    }

    public static void main(String[] args) throws Exception {
        File distDir = new File(args.length > 0 ? args[0] : "internal/assets/dist");
        File codeExecDir = new File(distDir, "codeexec");
        File pluginsDir = new File(distDir, "plugins");

        ClassLoader baseParent = Phase2InteropSmoke.class.getClassLoader();
        Object host = new IsolatedPluginLoader(baseParent).instantiate(
                readAllBytes(new File(codeExecDir, "JavaCodeExecHostPlugin.class")));

        Map probeArgs = new LinkedHashMap();
        probeArgs.put("action", "probe");
        Map probeOut = execPlugin(host, probeArgs);
        check("1".equals(asStr(probeOut.get("ok"))), "host probe failed: " + probeOut);

        // 1. Instrument layer: status + jpms_open
        byte[] instrumentBytes = readAllBytes(new File(codeExecDir, "JavaCodeExecInstrumentPlugin.class"));
        Map statusArgs = new LinkedHashMap();
        statusArgs.put("action", "status");
        Map statusOut = execLayer(host, "java.code_exec.instrument", instrumentBytes, statusArgs);
        check("1".equals(asStr(statusOut.get("ok"))), "instrument status failed: " + statusOut);

        Map jpmsArgs = new LinkedHashMap();
        jpmsArgs.put("action", "jpms_open");
        jpmsArgs.put("module", "java.base");
        jpmsArgs.put("package", "java.lang");
        Map jpmsOut = execLayer(host, "java.code_exec.instrument", null, jpmsArgs);
        check("1".equals(asStr(jpmsOut.get("ok"))), "instrument jpms_open failed: " + jpmsOut);

        // 2. Secrets layer: scan + redis_read read-only enforcement
        byte[] secretsBytes = readAllBytes(new File(codeExecDir, "JavaCodeExecSecretsPlugin.class"));
        Map scanArgs = new LinkedHashMap();
        scanArgs.put("action", "scan");
        scanArgs.put("categories", "env,redis");
        scanArgs.put("max_items", "50");
        Map scanOut = execLayer(host, "java.code_exec.secrets", secretsBytes, scanArgs);
        check("1".equals(asStr(scanOut.get("ok"))), "secrets scan failed: " + scanOut);
        check(scanOut.get("counts") instanceof Map, "secrets scan missing counts map: " + scanOut);

        Map redisWriteAttempt = new LinkedHashMap();
        redisWriteAttempt.put("action", "redis_read");
        redisWriteAttempt.put("command", "SET");
        redisWriteAttempt.put("args", "smoke_key smoke_val");
        Map redisWriteOut = execLayer(host, "java.code_exec.secrets", null, redisWriteAttempt);
        check("0".equals(asStr(redisWriteOut.get("ok")))
                && "read_only_violation".equals(asStr(redisWriteOut.get("error_code"))),
                "redis_read must reject SET with read_only_violation: " + redisWriteOut);

        // 3. JAR host layer: memory JAR load + unload lifecycle
        byte[] jarHostBytes = readAllBytes(new File(codeExecDir, "JavaCodeExecJarHostPlugin.class"));
        Map loadJarArgs = new LinkedHashMap();
        loadJarArgs.put("action", "load_memory");
        loadJarArgs.put("jar_bytes", buildSpiTestJar());
        loadJarArgs.put("label", "phase2-spi-smoke");
        Map loadJarOut = execLayer(host, "java.code_exec.jar.host", jarHostBytes, loadJarArgs);
        check("1".equals(asStr(loadJarOut.get("ok"))), "jar host load_memory failed: " + loadJarOut);
        String jarId = asStr(loadJarOut.get("jar_id"));
        check(jarId.length() > 0, "jar host missing jar_id: " + loadJarOut);

        Map unloadJarArgs = new LinkedHashMap();
        unloadJarArgs.put("action", "unload");
        unloadJarArgs.put("jar_id", jarId);
        unloadJarArgs.put("force", "1");
        Map unloadJarOut = execLayer(host, "java.code_exec.jar.host", null, unloadJarArgs);
        check("1".equals(asStr(unloadJarOut.get("ok"))), "jar host unload failed: " + unloadJarOut);

        // 4. JavaInspectorClassesPlugin bound via host_bind: stub_metadata + tamper_check
        Object classesPlugin = new IsolatedPluginLoader(baseParent).instantiate(
                readAllBytes(new File(pluginsDir, "JavaInspectorClassesPlugin.class")));
        check(classesPlugin.equals(new Object[]{"host_bind", host}), "classes plugin host_bind failed");

        Map stubArgs = new LinkedHashMap();
        stubArgs.put("action", "stub_metadata");
        stubArgs.put("class_name", "java.util.LinkedHashMap");
        stubArgs.put("max_depth", "0");
        String stubJson = decodeJsonPayload(execPlugin(classesPlugin, stubArgs));
        check(stubJson.indexOf("java.util.LinkedHashMap") >= 0 && stubJson.indexOf("\"methods\"") >= 0,
                "stub_metadata missing expected LinkedHashMap schema: " + stubJson);

        Map tamperArgs = new LinkedHashMap();
        tamperArgs.put("action", "tamper_check");
        tamperArgs.put("class_name", "java.lang.String");
        String tamperJson = decodeJsonPayload(execPlugin(classesPlugin, tamperArgs));
        check(tamperJson.indexOf("java.lang.String") >= 0 && tamperJson.indexOf("disk_sha256") >= 0,
                "tamper_check missing expected String metadata: " + tamperJson);
        check(classesPlugin.equals(new Object[]{"close"}), "classes plugin close failed");

        // 5. JavaAgentContainerPlugin layer list smoke
        Object agentContainer = new IsolatedPluginLoader(baseParent).instantiate(
                readAllBytes(new File(pluginsDir, "JavaAgentContainerPlugin.class")));
        Map agentListArgs = new LinkedHashMap();
        agentListArgs.put("action", "list");
        agentListArgs.put("layer", "1");
        String agentJson = decodeJsonPayload(execPlugin(agentContainer, agentListArgs));
        check(agentJson.indexOf("[") >= 0, "agent container layer list invalid: " + agentJson);
        check(agentContainer.equals(new Object[]{"close"}), "agent container close failed");

        check(host.equals(new Object[]{"close"}), "host close failed");
        System.out.println("Phase2InteropSmoke passed on Java " + System.getProperty("java.version"));
    }
}
