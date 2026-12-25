import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Map;

public final class PluginHarness extends ClassLoader {
    private static byte[] readAllBytes(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }

    private Class loadSingle(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }

    private Object loadAnonymousPlugin(String path) throws Exception {
        byte[] bytes = readAllBytes(path);
        Class cls = defineClass(null, bytes, 0, bytes.length);
        return cls.newInstance();
    }

    private static int requestSequence;

    private static byte[] aesCtr(byte[] encKey, byte[] nonce12, byte[] data) throws Exception {
        byte[] iv = new byte[16];
        System.arraycopy(nonce12, 0, iv, 0, 12);
        iv[15] = 1;
        javax.crypto.Cipher cipher = javax.crypto.Cipher.getInstance("AES/CTR/NoPadding");
        cipher.init(javax.crypto.Cipher.ENCRYPT_MODE, new javax.crypto.spec.SecretKeySpec(encKey, "AES"), new javax.crypto.spec.IvParameterSpec(iv));
        return cipher.doFinal(data);
    }

    private static byte[] pack(byte[] enc, byte[] mac, byte[] endpoint, byte[] magic, byte[] plain) throws Exception {
        byte[] wire = new byte[64 + plain.length];
        wire[0] = magic[0]; wire[1] = magic[1]; wire[2] = 0x40; wire[3] = 0; wire[4] = 0x02;
        wire[5] = (byte) (plain.length >>> 16); wire[6] = (byte) (plain.length >>> 8); wire[7] = (byte) plain.length;
        System.arraycopy(endpoint, 0, wire, 8, 16);
        long now = System.currentTimeMillis() / 1000L;
        wire[24] = (byte) (now >>> 24); wire[25] = (byte) (now >>> 16); wire[26] = (byte) (now >>> 8); wire[27] = (byte) now;
        for (int i = 28; i < 36; i++) wire[i] = (byte) (i * 7 + ++requestSequence);
        wire[36] = 1;
        byte[] nonce = new byte[12]; System.arraycopy(wire, 24, nonce, 0, 12);
        byte[] encrypted = aesCtr(enc, nonce, plain);
        System.arraycopy(encrypted, 0, wire, 48, encrypted.length);
        byte[] signed = new byte[wire.length - 16]; System.arraycopy(wire, 0, signed, 0, signed.length);
        byte[] tag = NoOneConnector.hmacSha256(mac, signed);
        System.arraycopy(tag, 0, wire, wire.length - 16, 16);
        return wire;
    }

    private static byte[] slice(byte[] data, int offset, int length) {
        byte[] result = new byte[length];
        System.arraycopy(data, offset, result, 0, length);
        return result;
    }

    private static byte[] decrypt(byte[] enc, byte[] wire) throws Exception {
        byte[] nonce = new byte[12]; System.arraycopy(wire, 24, nonce, 0, 12);
        byte[] encrypted = new byte[wire.length - 64]; System.arraycopy(wire, 48, encrypted, 0, encrypted.length);
        byte[] plain = aesCtr(enc, nonce, encrypted);
        if ((wire[3] & 8) != 0 && plain.length > 0) {
            java.util.zip.GZIPInputStream gis = new java.util.zip.GZIPInputStream(new java.io.ByteArrayInputStream(plain));
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            int n;
            while ((n = gis.read(buf)) != -1) bos.write(buf, 0, n);
            gis.close();
            plain = bos.toByteArray();
        }
        return plain;
    }

    public static void main(String[] args) throws Exception {
        Class cls = new PluginHarness().loadSingle(readAllBytes(args[0]));
        Object connector = cls.getConstructor(new Class[]{byte[].class}).newInstance(new Object[]{new byte[32]});
        byte[] plugin = readAllBytes(args[1]);
        Map request = new java.util.LinkedHashMap();
        request.put("op", "plugin_exec");
        request.put("plugin_id", "test.kv_echo");
        request.put("plugin_ver", "1.0");
        request.put("payload", plugin);
        request.put("cache", Boolean.TRUE);
        Map arguments = new java.util.LinkedHashMap();
        arguments.put("msg", new byte[]{0, 1, 2, (byte) 255});
        arguments.put("nested", new java.util.LinkedHashMap());
        request.put("args", arguments);
        java.lang.reflect.Method encode = cls.getMethod("encodeNTLV", new Class[]{Map.class});
        byte[] plain = (byte[]) encode.invoke(null, new Object[]{request});
        if (plain.length > 262144) throw new RuntimeException("unexpected fixture size");
        Map decoded = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{plain});
        if (!(decoded.get("args") instanceof Map)) throw new RuntimeException("nested plugin args lost");
        java.lang.reflect.Field c2eEncF = cls.getDeclaredField("c2eEncSpec");
        java.lang.reflect.Field e2cEncF = cls.getDeclaredField("e2cEncSpec");
        java.lang.reflect.Field c2eMacF = cls.getDeclaredField("c2eMacSpec");
        java.lang.reflect.Field endpoint = cls.getDeclaredField("endpointId");
        java.lang.reflect.Field magic = cls.getDeclaredField("magic");
        c2eEncF.setAccessible(true);
        e2cEncF.setAccessible(true);
        c2eMacF.setAccessible(true);
        endpoint.setAccessible(true);
        magic.setAccessible(true);
        byte[] c2eEncKey = ((javax.crypto.spec.SecretKeySpec) c2eEncF.get(connector)).getEncoded();
        byte[] e2cEncKey = ((javax.crypto.spec.SecretKeySpec) e2cEncF.get(connector)).getEncoded();
        byte[] c2eMacKey = ((javax.crypto.spec.SecretKeySpec) c2eMacF.get(connector)).getEncoded();
        byte[] wire = pack(c2eEncKey, c2eMacKey, (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), plain);
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", wire, holder, new Integer(0)})) throw new RuntimeException("plugin_exec rejected");
        byte[] responsePlain = decrypt(e2cEncKey, holder[0]);
        Map response = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{responsePlain});
        if (!"ok".equals(response.get("status")) || !(response.get("data") instanceof Map)) throw new RuntimeException("dynamic plugin load/exec failed: " + response);
        Map result = (Map) response.get("data");
        if (!java.util.Arrays.equals(new byte[]{0, 1, 2, (byte) 255}, (byte[]) result.get("echo_msg"))) throw new RuntimeException("plugin argument mismatch");
        Map listCall = new java.util.LinkedHashMap();
        listCall.put("op", "plugin_list");
        byte[] listPlain = (byte[]) encode.invoke(null, new Object[]{listCall});
        byte[] listWire = pack(c2eEncKey, c2eMacKey, (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), listPlain);
        if (!connector.equals((Object) new Object[]{"frame", listWire, holder, new Integer(0)})) throw new RuntimeException("plugin_list rejected");
        Map listResp = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt(e2cEncKey, holder[0])});
        if (!"ok".equals(listResp.get("status"))
                || !((Number) listResp.get("cache_count")).equals(new Integer(1))
                || !((Number) listResp.get("cache_cap")).equals(new Integer(16))
                || ((Number) listResp.get("cache_bytes")).intValue() != plugin.length
                || ((Number) listResp.get("cache_max_bytes")).intValue() != 2097152
                || ((Number) listResp.get("max_payload_bytes")).intValue() != 262144
                || listResp.get("runtime") == null
                || !(listResp.get("plugin_details") instanceof java.util.List)) {
            throw new RuntimeException("plugin_list metadata mismatch: " + listResp);
        }
        java.util.List details = (java.util.List) listResp.get("plugin_details");
        if (details.size() != 1) throw new RuntimeException("plugin_list details size mismatch: " + details);
        Map detail = (Map) details.get(0);
        if (!"test.kv_echo".equals(detail.get("plugin_id"))
                || !"1.0".equals(detail.get("plugin_ver"))
                || ((Number) detail.get("size")).intValue() != plugin.length
                || ((Number) detail.get("hits")).longValue() != 1L
                || String.valueOf(detail.get("sha256")).length() != 64) {
            throw new RuntimeException("plugin_list detail entry mismatch: " + detail);
        }
        Map cachedFalseReq = new java.util.LinkedHashMap();
        cachedFalseReq.put("op", "plugin_exec");
        cachedFalseReq.put("plugin_id", "test.kv_echo");
        cachedFalseReq.put("plugin_ver", "1.0");
        cachedFalseReq.put("cache", Boolean.FALSE);
        cachedFalseReq.put("args", arguments);
        byte[] cachedFalsePlain = (byte[]) encode.invoke(null, new Object[]{cachedFalseReq});
        byte[] cachedFalseWire = pack(c2eEncKey, c2eMacKey, (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), cachedFalsePlain);
        if (!connector.equals((Object) new Object[]{"frame", cachedFalseWire, holder, new Integer(0)})) throw new RuntimeException("cached plugin_exec with cache=false rejected");
        Map cachedFalseResp = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt(e2cEncKey, holder[0])});
        if (!"ok".equals(cachedFalseResp.get("status"))
                || !Boolean.TRUE.equals(cachedFalseResp.get("cache_hit"))
                || !(cachedFalseResp.get("data") instanceof Map)
                || !java.util.Arrays.equals(new byte[]{0, 1, 2, (byte) 255}, (byte[]) ((Map) cachedFalseResp.get("data")).get("echo_msg"))) {
            throw new RuntimeException("cached plugin_exec with cache=false failed: " + cachedFalseResp);
        }
        System.out.println("Verified dynamic single-class plugin loading and nested plugin NTLV ABI");
        Map invalidCall = new java.util.LinkedHashMap();
        invalidCall.put("op", "invalid.test");
        byte[] invalidWire = pack(c2eEncKey, c2eMacKey, (byte[]) endpoint.get(connector), (byte[]) magic.get(connector),
                (byte[]) encode.invoke(null, new Object[]{invalidCall}));
        if (!connector.equals((Object) new Object[]{"frame", invalidWire, holder, new Integer(0)})) throw new RuntimeException("error response rejected");
        if ((holder[0][3] & NoOneConnector.FLAG_RESPONSE) == 0 || (holder[0][3] & NoOneConnector.FLAG_ERROR) == 0) {
            throw new RuntimeException("error response flags missing");
        }
        Map error = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt(e2cEncKey, holder[0])});
        if (!"error".equals(error.get("status")) || !"unknown_op".equals(error.get("error_code"))) throw new RuntimeException("unexpected error response: " + error);
        System.out.println("Verified encrypted error response direction and error flags");
        String[] methods = new String[]{"sys.env_probe"};
        for (int i = 0; i < methods.length; i++) {
            Map call = new java.util.LinkedHashMap();
            call.put("op", "api.call");
            call.put("method", methods[i]);
            Map apiArgs = new java.util.LinkedHashMap();
            call.put("args", apiArgs);
            byte[] callPlain = (byte[]) encode.invoke(null, new Object[]{call});
            byte[] callWire = pack(c2eEncKey, c2eMacKey, (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), callPlain);
            if (!connector.equals((Object) new Object[]{"frame", callWire, holder, new Integer(0)})) throw new RuntimeException(methods[i] + " rejected");
            Map apiResponse = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt(e2cEncKey, holder[0])});
            if (!"ok".equals(apiResponse.get("status")) || !(apiResponse.get("data") instanceof Map)) throw new RuntimeException(methods[i] + " failed: " + apiResponse);
        }
        System.out.println("Verified built-in declarative API through encrypted request");
        if (args.length >= 6) {
            String portScanPath = args.length >= 7 ? args[6] : null;
            String procNetPath = args.length >= 8 ? args[7] : null;
            String httpRepPath = args.length >= 9 ? args[8] : null;
            String javaContainerPath = args.length >= 10 ? args[9] : null;
            String[] toolkitPaths = args.length >= 14
                ? new String[]{args[10], args[11], args[12], args[13]}
                : null;
            String dbManagerPath = args.length >= 15 ? args[14] : null;
            String dbInspectorPath = args.length >= 16 ? args[15] : null;
            String reconPath = args.length >= 17 ? args[16] : null;
            String desktopScreenshotPath = args.length >= 18 ? args[17] : null;
            verifyOfficialPluginMapAbi(args[2], args[3], args[4], args[5], portScanPath, procNetPath, httpRepPath, javaContainerPath, toolkitPaths, dbManagerPath, dbInspectorPath, reconPath, desktopScreenshotPath);
        }
    }

    private static byte[] gunzip(byte[] data) throws Exception {
        java.util.zip.GZIPInputStream gis = new java.util.zip.GZIPInputStream(new java.io.ByteArrayInputStream(data));
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = gis.read(buf)) != -1) out.write(buf, 0, n);
        gis.close();
        return out.toByteArray();
    }

    private static String decodeDbResultJson(Map out) throws Exception {
        Object rjObj = out.get("rj");
        if (rjObj != null) {
            byte[] raw = rjObj instanceof byte[] ? (byte[]) rjObj : String.valueOf(rjObj).getBytes("UTF-8");
            String z = out.get("z") instanceof byte[] ? new String((byte[]) out.get("z"), "UTF-8") : String.valueOf(out.get("z") != null ? out.get("z") : "");
            if ("g".equals(z)) {
                raw = gunzip(raw);
            }
            Object szObj = out.get("sz");
            if (szObj != null) {
                int expected = Integer.parseInt(szObj instanceof byte[] ? new String((byte[]) szObj, "UTF-8") : String.valueOf(szObj));
                if (raw.length != expected) {
                    throw new RuntimeException("db.manager sz mismatch: decoded=" + raw.length + " sz=" + expected);
                }
            }
            return new String(raw, "UTF-8");
        }
        Object dObj = out.get("d");
        if (dObj == null) {
            return "";
        }
        String dStr = dObj instanceof byte[] ? new String((byte[]) dObj, "UTF-8") : String.valueOf(dObj);
        if (dStr.startsWith("gz64:")) {
            byte[] decoded = decodeBase64Compat(dStr.substring(5).trim());
            return new String(gunzip(decoded), "UTF-8");
        }
        return dStr;
    }

    private static byte[] decodeBase64Compat(String s) {
        int[] map = new int[128];
        for (int i = 0; i < map.length; i++) map[i] = -1;
        String alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
        for (int i = 0; i < alpha.length(); i++) map[alpha.charAt(i)] = i;
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int buf = 0, bits = 0;
        for (int i = 0; i < s.length(); i++) {
            char ch = s.charAt(i);
            if (ch == '=') break;
            if (ch >= 128 || map[ch] < 0) continue;
            buf = (buf << 6) | map[ch];
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }

    private static void verifyOfficialPluginMapAbi(String fsPath, String cmdPath, String diagPath, String tempPath, String portScanPath, String procNetPath, String httpRepPath, String javaContainerPath, String[] toolkitPaths, String dbManagerPath, String dbInspectorPath, String reconPath, String desktopScreenshotPath) throws Exception {
        PluginHarness loader = new PluginHarness();
        String source = "二维 Map 参数";
        java.io.FileOutputStream file = new java.io.FileOutputStream(tempPath);
        file.write(source.getBytes("UTF-8"));
        file.close();
        Object fs = loader.loadAnonymousPlugin(fsPath);
        Map args = new java.util.LinkedHashMap();
        args.put("action", "read");
        args.put("path", tempPath);
        args.put("mode", "bytes");
        args.put("limit", new Integer(512));
        args.put("allowed_roots", java.util.Arrays.asList(new String[]{new java.io.File(tempPath).getParent()}));
        Map out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager Map ABI rejected");
        if (!source.equals(new String((byte[]) out.get("content"), "UTF-8"))) throw new RuntimeException("fs.manager Map UTF-8 mismatch");

        args = new java.util.LinkedHashMap();
        args.put("action", "write");
        args.put("path", tempPath);
        args.put("content", "replacement".getBytes("UTF-8"));
        args.put("overwrite", Boolean.FALSE);
        args.put("allowed_roots", java.util.Arrays.asList(new String[]{new java.io.File(tempPath).getParent()}));
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager overwrite guard ABI rejected");
        if (!"0".equals(new String((byte[]) out.get("ok"), "UTF-8")) || !"already_exists".equals(new String((byte[]) out.get("error_code"), "UTF-8"))) {
            throw new RuntimeException("fs.manager Boolean overwrite option mismatch: " + out);
        }
        if (!source.equals(new String(readAllBytes(tempPath), "UTF-8"))) throw new RuntimeException("fs.manager overwrite=false changed existing content");

        args = new java.util.LinkedHashMap();
        args.put("action", "setattr");
        args.put("path", tempPath);
        args.put("mtime", "1700000000");
        args.put("allowed_roots", java.util.Arrays.asList(new String[]{new java.io.File(tempPath).getParent()}));
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager setattr Map ABI rejected");
        if (!"1".equals(new String((byte[]) out.get("ok"), "UTF-8"))) {
            throw new RuntimeException("fs.manager setattr failed: " + out);
        }

        // Verify fs.manager copy (file, overwrite guard, recursive dir, self-containment, symlink target safety, allowed_roots)
        java.io.File copyRoot = new java.io.File(tempPath).getParentFile();
        String copyRootPath = copyRoot.getCanonicalPath();
        java.io.File copiedFile = new java.io.File(copyRoot, "copied-sample.txt");
        args = new java.util.LinkedHashMap();
        args.put("action", "copy");
        args.put("path", tempPath);
        args.put("new_path", copiedFile.getAbsolutePath());
        args.put("overwrite", "0");
        args.put("allowed_roots", copyRootPath);
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy ABI rejected");
        if (!"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("copied_files")))) {
            throw new RuntimeException("fs.manager copy file failed: " + out);
        }
        if (!source.equals(new String(readAllBytes(copiedFile.getAbsolutePath()), "UTF-8"))) {
            throw new RuntimeException("fs.manager copy file content mismatch");
        }
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy dup ABI rejected");
        if (!"0".equals(asStr(out.get("ok"))) || !"already_exists".equals(asStr(out.get("error_code")))) {
            throw new RuntimeException("fs.manager copy overwrite=0 expected already_exists: " + out);
        }
        args.put("overwrite", "1");
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy overwrite=1 ABI rejected");
        if (!"1".equals(asStr(out.get("ok")))) {
            throw new RuntimeException("fs.manager copy overwrite=1 failed: " + out);
        }
        java.io.File srcDir = new java.io.File(copyRoot, "copy-src-dir");
        java.io.File srcNested = new java.io.File(srcDir, "nested");
        srcNested.mkdirs();
        java.io.File srcNestedFile = new java.io.File(srcNested, "hello.txt");
        java.io.FileOutputStream sfos = new java.io.FileOutputStream(srcNestedFile);
        sfos.write("nested-copy-payload".getBytes("UTF-8"));
        sfos.close();
        java.io.File dstDir = new java.io.File(new java.io.File(copyRoot, "copy-dst-parent"), "copied-dir");
        args = new java.util.LinkedHashMap();
        args.put("action", "copy");
        args.put("path", srcDir.getAbsolutePath());
        args.put("new_path", dstDir.getAbsolutePath());
        args.put("recursive", "1");
        args.put("create_parents", "1");
        args.put("overwrite", "0");
        args.put("allowed_roots", copyRootPath);
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy dir ABI rejected");
        if (!"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("copied_files")))) {
            throw new RuntimeException("fs.manager copy dir failed: " + out);
        }
        if (!"nested-copy-payload".equals(new String(readAllBytes(new java.io.File(new java.io.File(dstDir, "nested"), "hello.txt").getAbsolutePath()), "UTF-8"))) {
            throw new RuntimeException("fs.manager copy dir nested content mismatch");
        }
        args = new java.util.LinkedHashMap();
        args.put("action", "copy");
        args.put("path", srcDir.getAbsolutePath());
        args.put("new_path", new java.io.File(srcDir, "inside").getAbsolutePath());
        args.put("recursive", "1");
        args.put("allowed_roots", copyRootPath);
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy self-contain ABI rejected");
        if (!"0".equals(asStr(out.get("ok"))) || !"invalid_argument".equals(asStr(out.get("error_code")))) {
            throw new RuntimeException("fs.manager copy self-containment expected invalid_argument: " + out);
        }
        args = new java.util.LinkedHashMap();
        args.put("action", "copy");
        args.put("path", tempPath);
        args.put("new_path", "/noone-outside-copy/denied.txt");
        args.put("allowed_roots", copyRootPath);
        out = new java.util.LinkedHashMap();
        if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy allowed_roots ABI rejected");
        if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
            throw new RuntimeException("fs.manager copy outside allowed_roots expected permission_denied: " + out);
        }
        if (java.io.File.separatorChar == '/') {
            java.io.File victim = new java.io.File(copyRoot, "symlink-victim.txt");
            java.io.FileOutputStream vfos = new java.io.FileOutputStream(victim);
            vfos.write("untouched-victim".getBytes("UTF-8"));
            vfos.close();
            java.io.File dstLink = new java.io.File(copyRoot, "dest-symlink.txt");
            Process lnProc = Runtime.getRuntime().exec(new String[]{"ln", "-s", victim.getAbsolutePath(), dstLink.getAbsolutePath()});
            if (lnProc.waitFor() == 0) {
                args = new java.util.LinkedHashMap();
                args.put("action", "copy");
                args.put("path", tempPath);
                args.put("new_path", dstLink.getAbsolutePath());
                args.put("overwrite", "1");
                args.put("allowed_roots", copyRootPath);
                out = new java.util.LinkedHashMap();
                if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager copy symlink overwrite ABI rejected");
                if (!"1".equals(asStr(out.get("ok")))) {
                    throw new RuntimeException("fs.manager copy symlink overwrite failed: " + out);
                }
                if (!"untouched-victim".equals(new String(readAllBytes(victim.getAbsolutePath()), "UTF-8"))) {
                    throw new RuntimeException("fs.manager copy wrote through target symlink");
                }
                dstLink.delete();
            }
            victim.delete();
        }
        deleteTree(dstDir.getParentFile());
        deleteTree(srcDir);
        copiedFile.delete();

        Object cmd = loader.loadAnonymousPlugin(cmdPath);
        args = new java.util.LinkedHashMap();
        args.put("cmd", "printf 二维");
        args.put("timeout_ms", new Integer(2000));
        out = new java.util.LinkedHashMap();
        if (!cmd.equals(new Object[]{"exec", args, out})) throw new RuntimeException("cmd.exec Map ABI rejected");
        if (!"二维".equals(new String((byte[]) out.get("stdout"), "UTF-8"))) throw new RuntimeException("cmd.exec Map UTF-8 mismatch");

        Object diag = loader.loadAnonymousPlugin(diagPath);
        args = new java.util.LinkedHashMap();
        args.put("scope", "basic");
        args.put("include_env", Boolean.FALSE);
        args.put("include_properties", Boolean.FALSE);
        args.put("sections", java.util.Arrays.asList(new String[]{"memory", "process"}));
        out = new java.util.LinkedHashMap();
        if (!diag.equals(new Object[]{"exec", args, out})) throw new RuntimeException("diag.sys_info Map ABI rejected");
        String snapshot = new String((byte[]) out.get("data"), "UTF-8");
        if (snapshot.indexOf("\"language\":\"java\"") < 0 || snapshot.indexOf("\"env\"") >= 0 || snapshot.indexOf("\"properties\"") >= 0) {
            throw new RuntimeException("diag.sys_info Map options mismatch");
        }

        java.net.ServerSocket openSrv = new java.net.ServerSocket(0, 5, java.net.InetAddress.getByName("127.0.0.1"));
        int openPort = openSrv.getLocalPort();
        java.net.ServerSocket tmpSrv = new java.net.ServerSocket(0, 5, java.net.InetAddress.getByName("127.0.0.1"));
        int closedPort = tmpSrv.getLocalPort();
        tmpSrv.close();
        try {
            Object ps = portScanPath != null ? loader.loadAnonymousPlugin(portScanPath) : Class.forName("PortScanPlugin").newInstance();
            byte[] packed = new byte[]{
                (byte) ((openPort >>> 8) & 0xff), (byte) (openPort & 0xff),
                (byte) ((closedPort >>> 8) & 0xff), (byte) (closedPort & 0xff)
            };
            args = new java.util.LinkedHashMap();
            args.put("ip", "127.0.0.1");
            args.put("p", packed);
            args.put("t", new Integer(500));
            args.put("c", new Integer(8));
            out = new java.util.LinkedHashMap();
            if (!ps.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.port_scan Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok"))) || !"nio".equals(String.valueOf(out.get("b")))) {
                throw new RuntimeException("net.port_scan unexpected status/backend: " + out);
            }
            byte[] openBytes = (byte[]) out.get("o");
            if (openBytes == null || openBytes.length != 2 || (((openBytes[0] & 0xff) << 8) | (openBytes[1] & 0xff)) != openPort) {
                throw new RuntimeException("net.port_scan open port mismatch: " + out);
            }
            if (!"2".equals(String.valueOf(out.get("n")))) {
                throw new RuntimeException("net.port_scan checked count mismatch: " + out);
            }
            verifyNetFixturePortScan(loader, ps);
        } finally {
            openSrv.close();
        }

        if (procNetPath != null) {
            Object pn = loader.loadAnonymousPlugin(procNetPath);
            args = new java.util.LinkedHashMap();
            args.put("m", "proc");
            out = new java.util.LinkedHashMap();
            if (!pn.equals(new Object[]{"exec", args, out})) throw new RuntimeException("sys.proc_net Map ABI rejected");
            Object okVal = out.get("ok");
            String okStr = okVal instanceof byte[] ? new String((byte[]) okVal, "UTF-8") : String.valueOf(okVal);
            if (!"1".equals(okStr) || out.get("p") == null) {
                throw new RuntimeException("sys.proc_net unexpected output: " + out);
            }
        }
        if (httpRepPath != null) {
            final java.net.ServerSocket httpSrv = new java.net.ServerSocket(0, 5, java.net.InetAddress.getByName("127.0.0.1"));
            final int httpPort = httpSrv.getLocalPort();
            Thread srvThread = new Thread(new Runnable() {
                public void run() {
                    for (int reqIdx = 0; reqIdx < 3; reqIdx++) {
                        try {
                            java.net.Socket s = httpSrv.accept();
                            java.io.BufferedReader br = new java.io.BufferedReader(new java.io.InputStreamReader(s.getInputStream(), "ISO-8859-1"));
                            String reqLine = br.readLine();
                            String method = reqLine != null && reqLine.indexOf(' ') > 0 ? reqLine.substring(0, reqLine.indexOf(' ')) : "";
                            String target = "";
                            if (reqLine != null) {
                                String[] parts = reqLine.split(" ");
                                if (parts.length >= 2) target = parts[1];
                            }
                            int contentLen = 0;
                            String ln;
                            while ((ln = br.readLine()) != null && ln.length() > 0) {
                                if (ln.toLowerCase().startsWith("content-length:")) {
                                    contentLen = Integer.parseInt(ln.substring(15).trim());
                                }
                            }
                            char[] cbuf = new char[contentLen];
                            int off = 0;
                            while (off < contentLen) {
                                int r = br.read(cbuf, off, contentLen - off);
                                if (r < 0) break;
                                off += r;
                            }
                            if ("/bad-chunk".equals(target)) {
                                String bad = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\nZZ\r\nhello\r\n0\r\n\r\n";
                                s.getOutputStream().write(bad.getBytes("ISO-8859-1"));
                                s.getOutputStream().flush();
                                s.close();
                                continue;
                            }
                            if ("/eof-chunk".equals(target)) {
                                String eof = "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n5\r\nhi";
                                s.getOutputStream().write(eof.getBytes("ISO-8859-1"));
                                s.getOutputStream().flush();
                                s.close();
                                continue;
                            }
                            String respJson = "{\"method\":\"" + method + "\",\"echo\":" + new String(cbuf, 0, off) + "}";
                            byte[] respBytes = respJson.getBytes("UTF-8");
                            String head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nX-Echo-Method: " + method + "\r\nContent-Length: " + respBytes.length + "\r\nConnection: close\r\n\r\n";
                            s.getOutputStream().write(head.getBytes("ISO-8859-1"));
                            s.getOutputStream().write(respBytes);
                            s.getOutputStream().flush();
                            s.close();
                        } catch (Throwable ignored) {}
                    }
                }
            });
            srvThread.start();
            try {
                Object hr = loader.loadAnonymousPlugin(httpRepPath);
                args = new java.util.LinkedHashMap();
                args.put("m", "PATCH");
                args.put("u", "http://127.0.0.1:" + httpPort + "/api/echo?ok=1");
                args.put("h", "Content-Type: application/json\r\nX-Test: java\r\n");
                args.put("b", "{\"msg\":\"hello-java\"}".getBytes("UTF-8"));
                args.put("t", new Integer(5000));
                out = new java.util.LinkedHashMap();
                if (!hr.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.http_repeater Map ABI rejected");
                if (!"1".equals(String.valueOf(out.get("ok"))) || !"200".equals(String.valueOf(out.get("sc")))) {
                    throw new RuntimeException("net.http_repeater unexpected status: " + out);
                }
                String rh = String.valueOf(out.get("rh"));
                String rb = new String((byte[]) out.get("rb"), "UTF-8");
                if (rh.indexOf("X-Echo-Method: PATCH") < 0 || rb.indexOf("hello-java") < 0) {
                    throw new RuntimeException("net.http_repeater payload mismatch: rh=" + rh + " rb=" + rb);
                }

                // Malformed chunk size must fail with decode_failed instead of returning partial body
                args = new java.util.LinkedHashMap();
                args.put("m", "GET");
                args.put("u", "http://127.0.0.1:" + httpPort + "/bad-chunk");
                args.put("t", new Integer(5000));
                out = new java.util.LinkedHashMap();
                if (!hr.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.http_repeater bad-chunk ABI rejected");
                if (!"0".equals(String.valueOf(out.get("ok"))) || !"decode_failed".equals(String.valueOf(out.get("error_code")))) {
                    throw new RuntimeException("net.http_repeater bad-chunk expected decode_failed, got: " + out);
                }

                // Premature EOF inside chunked body must fail with decode_failed instead of returning partial body
                args = new java.util.LinkedHashMap();
                args.put("m", "GET");
                args.put("u", "http://127.0.0.1:" + httpPort + "/eof-chunk");
                args.put("t", new Integer(5000));
                out = new java.util.LinkedHashMap();
                if (!hr.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.http_repeater eof-chunk ABI rejected");
                if (!"0".equals(String.valueOf(out.get("ok"))) || !"decode_failed".equals(String.valueOf(out.get("error_code")))) {
                    throw new RuntimeException("net.http_repeater eof-chunk expected decode_failed, got: " + out);
                }
            } finally {
                httpSrv.close();
                srvThread.join(2000);
            }
        }
        if (javaContainerPath != null) {
            Object jc = loader.loadAnonymousPlugin(javaContainerPath);
            args = new java.util.LinkedHashMap();
            args.put("a", "list");
            out = new java.util.LinkedHashMap();
            if (!jc.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.container Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"container_not_detected".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.container standalone JVM expected container_not_detected, got: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("a", "bogus");
            out = new java.util.LinkedHashMap();
            if (!jc.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.container bogus action ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"invalid_action".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.container expected invalid_action, got: " + out);
            }
        }
        if (toolkitPaths != null) {
            java.io.File parentDir = new java.io.File(tempPath).getParentFile();
            String root = parentDir.getCanonicalPath();
            String zipOut = new java.io.File(parentDir, "interop-pack.zip").getCanonicalPath();
            Object ap = loader.loadAnonymousPlugin(toolkitPaths[0]);
            args = new java.util.LinkedHashMap();
            args.put("action", "compress");
            args.put("paths", tempPath);
            args.put("output", zipOut);
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok"))) || !new java.io.File(zipOut).isFile()) {
                throw new RuntimeException("archive.pack failed: " + out);
            }
            // Verify archive.pack list + extract + overwrite guard + 5 malicious ZIP rejections + allowed_roots
            args = new java.util.LinkedHashMap();
            args.put("action", "list");
            args.put("archive", zipOut);
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack list ABI rejected");
            if (!"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("safe"))) || !"1".equals(asStr(out.get("files")))) {
                throw new RuntimeException("archive.pack list mismatch: " + out);
            }
            java.io.File extractDir = new java.io.File(parentDir, "interop-extract");
            args = new java.util.LinkedHashMap();
            args.put("action", "extract");
            args.put("archive", zipOut);
            args.put("output", extractDir.getAbsolutePath());
            args.put("overwrite", "0");
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack extract ABI rejected");
            if (!"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("files")))) {
                throw new RuntimeException("archive.pack extract failed: " + out);
            }
            java.io.File extractedFile = new java.io.File(extractDir, new java.io.File(tempPath).getName());
            if (!source.equals(new String(readAllBytes(extractedFile.getAbsolutePath()), "UTF-8"))) {
                throw new RuntimeException("archive.pack extracted content mismatch");
            }
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack extract dup ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"already_exists".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("archive.pack extract overwrite=0 expected already_exists: " + out);
            }
            args.put("overwrite", "1");
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack extract overwrite=1 ABI rejected");
            if (!"1".equals(asStr(out.get("ok")))) {
                throw new RuntimeException("archive.pack extract overwrite=1 failed: " + out);
            }
            deleteTree(extractDir);

            // Allowed roots denial on list & extract
            args = new java.util.LinkedHashMap();
            args.put("action", "list");
            args.put("archive", "/noone-outside-archive/denied.zip");
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack list outside ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("archive.pack list outside allowed_roots expected permission_denied: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "extract");
            args.put("archive", zipOut);
            args.put("output", "/noone-outside-archive/out");
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack extract outside ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("archive.pack extract outside allowed_roots expected permission_denied: " + out);
            }

            // 5 malicious ZIP classes must be flagged by list (safe=0) and blocked by extract (unsafe_archive_entry, zero writes)
            Object[][] malCases = new Object[][]{
                new Object[]{"abs", new Object[][]{new Object[]{"/etc/pwn.txt", "x", new Integer(0100644)}}},
                new Object[]{"trav", new Object[][]{new Object[]{"../escape.txt", "x", new Integer(0100644)}}},
                new Object[]{"sym", new Object[][]{new Object[]{"evil_link", "../../etc/passwd", new Integer(0120777)}}},
                new Object[]{"ctrl", new Object[][]{new Object[]{"bad\u0007name.txt", "x", new Integer(0100644)}}},
                new Object[]{"case", new Object[][]{new Object[]{"ReadMe.txt", "a", new Integer(0100644)}, new Object[]{"readme.txt", "b", new Integer(0100644)}}}
            };
            for (int mi = 0; mi < malCases.length; mi++) {
                String tag = (String) malCases[mi][0];
                Object[][] entries = (Object[][]) malCases[mi][1];
                java.io.File malZip = new java.io.File(parentDir, "mal-" + tag + ".zip");
                java.io.FileOutputStream mfos = new java.io.FileOutputStream(malZip);
                mfos.write(buildRawZip(entries));
                mfos.close();
                args = new java.util.LinkedHashMap();
                args.put("action", "list");
                args.put("archive", malZip.getAbsolutePath());
                args.put("allowed_roots", root);
                out = new java.util.LinkedHashMap();
                if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack mal list ABI rejected: " + tag);
                if (!"1".equals(asStr(out.get("ok"))) || !"0".equals(asStr(out.get("safe")))) {
                    throw new RuntimeException("archive.pack mal list expected safe=0 for " + tag + ": " + out);
                }
                java.io.File malOut = new java.io.File(parentDir, "mal-out-" + tag);
                args = new java.util.LinkedHashMap();
                args.put("action", "extract");
                args.put("archive", malZip.getAbsolutePath());
                args.put("output", malOut.getAbsolutePath());
                args.put("overwrite", "1");
                args.put("allowed_roots", root);
                out = new java.util.LinkedHashMap();
                if (!ap.equals(new Object[]{"exec", args, out})) throw new RuntimeException("archive.pack mal extract ABI rejected: " + tag);
                if (!"0".equals(asStr(out.get("ok"))) || !"unsafe_archive_entry".equals(asStr(out.get("error_code")))) {
                    throw new RuntimeException("archive.pack mal extract expected unsafe_archive_entry for " + tag + ": " + out);
                }
                if (malOut.exists() && malOut.listFiles() != null && malOut.listFiles().length > 0) {
                    throw new RuntimeException("archive.pack mal extract wrote files for " + tag);
                }
                deleteTree(malOut);
                malZip.delete();
            }

            // ZipCrypto round-trip (UTF-8 password), password_required / invalid_password, encrypted symlink list, and Bit-3 Data Descriptor
            String encPw = "p@ss-密码-java";
            java.io.File encZip = new java.io.File(parentDir, "enc-java.zip");
            args = new java.util.LinkedHashMap();
            args.put("action", "compress");
            args.put("paths", tempPath);
            args.put("output", encZip.getAbsolutePath());
            args.put("level", "6");
            args.put("overwrite", "1");
            args.put("password", encPw);
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("encrypted")))) {
                throw new RuntimeException("archive.pack encrypted compress failed: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "list");
            args.put("archive", encZip.getAbsolutePath());
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"1".equals(asStr(out.get("ok"))) || asStr(out.get("entries_json")).indexOf("\"encrypted\":true") < 0) {
                throw new RuntimeException("archive.pack encrypted list missing encrypted flag: " + out);
            }
            java.io.File encOut = new java.io.File(parentDir, "enc-out-java");
            args = new java.util.LinkedHashMap();
            args.put("action", "extract");
            args.put("archive", encZip.getAbsolutePath());
            args.put("output", encOut.getAbsolutePath());
            args.put("overwrite", "1");
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"0".equals(asStr(out.get("ok"))) || !"password_required".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("archive.pack encrypted extract expected password_required: " + out);
            }
            args.put("password", "wrong-pw");
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"0".equals(asStr(out.get("ok"))) || !"invalid_password".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("archive.pack encrypted extract expected invalid_password: " + out);
            }
            args.put("password", encPw);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"1".equals(asStr(out.get("ok")))) {
                throw new RuntimeException("archive.pack encrypted extract with password failed: " + out);
            }
            byte[] encExtracted = readAllBytes(new java.io.File(encOut, new java.io.File(tempPath).getName()).getAbsolutePath());
            if (!java.util.Arrays.equals(encExtracted, readAllBytes(tempPath))) {
                throw new RuntimeException("archive.pack encrypted extracted content mismatch");
            }
            deleteTree(encOut);
            encZip.delete();

            // Encrypted symlink: passwordless list returns ok=1, safe=0 instead of failing with password_required
            java.io.File encSymZip = new java.io.File(parentDir, "enc-sym-java.zip");
            java.io.FileOutputStream esfos = new java.io.FileOutputStream(encSymZip);
            esfos.write(buildEncryptedRawZip("enc_link", "target.txt", 0120777, "sym-pw", false));
            esfos.close();
            args = new java.util.LinkedHashMap();
            args.put("action", "list");
            args.put("archive", encSymZip.getAbsolutePath());
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"1".equals(asStr(out.get("ok"))) || !"0".equals(asStr(out.get("safe"))) || asStr(out.get("entries_json")).indexOf("encrypted_symlink") < 0) {
                throw new RuntimeException("archive.pack encrypted symlink list failed: " + out);
            }
            encSymZip.delete();

            // Bit-3 Data Descriptor ZipCrypto archive (checkByte uses dosTime >> 8)
            java.io.File bit3Zip = new java.io.File(parentDir, "enc-bit3-java.zip");
            java.io.FileOutputStream b3fos = new java.io.FileOutputStream(bit3Zip);
            b3fos.write(buildEncryptedRawZip("bit3.txt", "bit3-data-descriptor-payload", 0100644, encPw, true));
            b3fos.close();
            java.io.File bit3Out = new java.io.File(parentDir, "enc-bit3-out-java");
            args = new java.util.LinkedHashMap();
            args.put("action", "extract");
            args.put("archive", bit3Zip.getAbsolutePath());
            args.put("output", bit3Out.getAbsolutePath());
            args.put("overwrite", "1");
            args.put("password", encPw);
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!ap.equals(new Object[]{"exec", args, out}) || !"1".equals(asStr(out.get("ok")))) {
                throw new RuntimeException("archive.pack bit3 extract failed: " + out);
            }
            if (!"bit3-data-descriptor-payload".equals(new String(readAllBytes(new java.io.File(bit3Out, "bit3.txt").getAbsolutePath()), "UTF-8"))) {
                throw new RuntimeException("archive.pack bit3 content mismatch");
            }
            deleteTree(bit3Out);
            bit3Zip.delete();
            new java.io.File(zipOut).delete();

            Object md = loader.loadAnonymousPlugin(toolkitPaths[1]);
            args = new java.util.LinkedHashMap();
            args.put("action", "info");
            out = new java.util.LinkedHashMap();
            if (!md.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.memory_dump Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok"))) || out.get("heap_used") == null) {
                throw new RuntimeException("java.memory_dump info failed: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "dump");
            args.put("path", "/noone-denied-outside/heap.hprof");
            args.put("allowed_roots", root);
            out = new java.util.LinkedHashMap();
            if (!md.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.memory_dump deny ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"permission_denied".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.memory_dump allowed_roots deny mismatch: " + out);
            }

            Object bl = loader.loadAnonymousPlugin(toolkitPaths[2]);
            args = new java.util.LinkedHashMap();
            args.put("action", "invoke");
            out = new java.util.LinkedHashMap();
            if (!bl.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.bytecode Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || out.get("error_code") == null) {
                throw new RuntimeException("java.bytecode missing bytes should return structured error: " + out);
            }

            Object sk = loader.loadAnonymousPlugin(toolkitPaths[3]);
            args = new java.util.LinkedHashMap();
            args.put("action", "show");
            out = new java.util.LinkedHashMap();
            if (!sk.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.shiro_key Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"shiro_not_detected".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.shiro_key standalone JVM expected shiro_not_detected: " + out);
            }
            if (out.get("error_message") == null || String.valueOf(out.get("error_message")).length() == 0) {
                throw new RuntimeException("java.shiro_key missing aggregated path failures: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "set");
            args.put("new_key", "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA");
            out = new java.util.LinkedHashMap();
            if (!sk.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.shiro_key Base64 set Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"shiro_not_detected".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.shiro_key standalone JVM accepted Base64 input but did not report shiro_not_detected: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "bogus");
            out = new java.util.LinkedHashMap();
            if (!sk.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.shiro_key invalid action Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"invalid_action".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.shiro_key invalid action mismatch: " + out);
            }
            String[][] invalidKeys = new String[][]{
                new String[]{"key", "AB=="},
                new String[]{"new_key", "not-base64!"},
                new String[]{"key", "AAAAAAAAAAAAAAAAAAAA"}
            };
            for (int ki = 0; ki < invalidKeys.length; ki++) {
                args = new java.util.LinkedHashMap();
                args.put("action", "set");
                args.put(invalidKeys[ki][0], invalidKeys[ki][1]);
                out = new java.util.LinkedHashMap();
                if (!sk.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.shiro_key invalid key Map ABI rejected");
                if (!"0".equals(String.valueOf(out.get("ok"))) || !"invalid_argument".equals(String.valueOf(out.get("error_code")))) {
                    throw new RuntimeException("java.shiro_key invalid key input mismatch: " + out);
                }
            }
        }
        if (dbManagerPath != null) {
            Object db = loader.loadAnonymousPlugin(dbManagerPath);
            args = new java.util.LinkedHashMap();
            args.put("a", "hello");
            out = new java.util.LinkedHashMap();
            if (!db.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.manager hello Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok"))) || !"stateful".equals(String.valueOf(out.get("mode")))) {
                throw new RuntimeException("db.manager hello failed: " + out);
            }
            String helloJson = decodeDbResultJson(out);
            if (helloJson.indexOf("\"kind\":\"hello\"") < 0 || helloJson.indexOf("\"language\":\"java\"") < 0) {
                throw new RuntimeException("db.manager hello payload mismatch: " + helloJson);
            }

            args = new java.util.LinkedHashMap();
            args.put("a", "drivers");
            java.util.List fakeLibs = new java.util.ArrayList();
            for (int li = 0; li < 6; li++) {
                fakeLibs.add("/nonexistent/noone-interop-jdbc-driver-padding-" + li + ".jar");
            }
            args.put("libs", fakeLibs);
            out = new java.util.LinkedHashMap();
            if (!db.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.manager drivers Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok")))) {
                throw new RuntimeException("db.manager drivers failed: " + out);
            }
            if (!"g".equals(String.valueOf(out.get("z")))) {
                throw new RuntimeException("db.manager drivers expected gzip compression for >512B payload: " + out);
            }
            String driversJson = decodeDbResultJson(out);
            if (driversJson.indexOf("\"kind\":\"drivers\"") < 0 || driversJson.indexOf("noone-interop-jdbc-driver-padding-0.jar") < 0) {
                throw new RuntimeException("db.manager drivers payload mismatch: " + driversJson);
            }

            args = new java.util.LinkedHashMap();
            args.put("a", "unknown_action");
            out = new java.util.LinkedHashMap();
            if (!db.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.manager unknown action Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"invalid_argument".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("db.manager unknown action expected invalid_argument: " + out);
            }

            Map connSpec = new java.util.LinkedHashMap();
            connSpec.put("engine", "oracle");
            connSpec.put("url", "jdbc:oracle:thin:@127.0.0.1:1521:orcl");
            args = new java.util.LinkedHashMap();
            args.put("a", "test");
            args.put("c", connSpec);
            out = new java.util.LinkedHashMap();
            if (!db.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.manager missing driver Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"driver_missing".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("db.manager missing driver expected driver_missing: " + out);
            }

            args = new java.util.LinkedHashMap();
            args.put("a", "close");
            out = new java.util.LinkedHashMap();
            if (!db.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.manager close action Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok")))) {
                throw new RuntimeException("db.manager close action failed: " + out);
            }
            if (!db.equals(new Object[]{"close"})) throw new RuntimeException("db.manager lifecycle close rejected");
        }
        if (dbInspectorPath != null) {
            java.io.File inspDir = new java.io.File(new java.io.File(tempPath).getParentFile(), "db-inspector-interop");
            inspDir.mkdirs();
            java.io.File envFile = new java.io.File(inspDir, ".env");
            java.io.FileOutputStream envOut = new java.io.FileOutputStream(envFile);
            envOut.write("DATABASE_URL=postgres://interop_user:interopPlainPass!@127.0.0.1:5432/interop_db\n".getBytes("UTF-8"));
            envOut.close();
            try {
                Object insp = loader.loadAnonymousPlugin(dbInspectorPath);
                args = new java.util.LinkedHashMap();
                args.put("a", "inspect");
                java.util.List roots = new java.util.ArrayList();
                roots.add(inspDir.getAbsolutePath());
                args.put("roots", roots);
                out = new java.util.LinkedHashMap();
                if (!insp.equals(new Object[]{"exec", args, out})) throw new RuntimeException("db.inspector Map ABI rejected");
                String okVal = String.valueOf(out.get("ok"));
                if (!"1".equals(okVal) && !"true".equalsIgnoreCase(okVal)) {
                    throw new RuntimeException("db.inspector inspect failed: " + out);
                }
                String inspJson = decodeDbResultJson(out);
                if (inspJson.indexOf("\"kind\":\"site_db_inspection\"") < 0 || inspJson.indexOf("\"language\":\"java\"") < 0 || inspJson.indexOf("interopPlainPass!") < 0) {
                    throw new RuntimeException("db.inspector payload mismatch: " + inspJson);
                }
            } finally {
                envFile.delete();
                inspDir.delete();
            }
        }
        if (reconPath != null) {
            Object recon = loader.loadAnonymousPlugin(reconPath);
            args = new java.util.LinkedHashMap();
            args.put("a", "bogus_action");
            out = new java.util.LinkedHashMap();
            if (!recon.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.recon Map ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_action".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("net.recon invalid action mismatch: " + out);
            }
            java.net.DatagramSocket tmpUdp = new java.net.DatagramSocket(0, java.net.InetAddress.getByName("127.0.0.1"));
            int udpPort = tmpUdp.getLocalPort();
            tmpUdp.close();
            args = new java.util.LinkedHashMap();
            args.put("a", "udp_probe");
            args.put("h", "127.0.0.1");
            args.put("p", new Integer(udpPort));
            args.put("ph", "00ff");
            args.put("t", new Integer(200));
            args.put("m", new Integer(256));
            out = new java.util.LinkedHashMap();
            if (!recon.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.recon udp_probe ABI rejected");
            String udpJson = asStr(out.get("result"));
            if (!"1".equals(asStr(out.get("ok"))) || udpJson.indexOf("\"action\":\"udp_probe\"") < 0 || udpJson.indexOf("\"sent_bytes\":2") < 0) {
                throw new RuntimeException("net.recon udp_probe result mismatch: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("a", "dns_query");
            args.put("n", "interop.invalid");
            args.put("rt", "A");
            args.put("s", "127.0.0.1");
            args.put("sp", new Integer(udpPort));
            args.put("t", new Integer(200));
            out = new java.util.LinkedHashMap();
            if (!recon.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.recon dns_query ABI rejected");
            String dnsJson = asStr(out.get("result"));
            if (!"1".equals(asStr(out.get("ok"))) || dnsJson.indexOf("\"action\":\"dns_query\"") < 0 || dnsJson.indexOf("\"status\"") < 0) {
                throw new RuntimeException("net.recon dns_query result mismatch: " + out);
            }
            verifyNetFixtureRecon(loader, recon);
        }
        if (desktopScreenshotPath != null) {
            Object desktop = loader.loadAnonymousPlugin(desktopScreenshotPath);
            args = new java.util.LinkedHashMap();
            args.put("action", "probe");
            out = new java.util.LinkedHashMap();
            if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot probe Map ABI rejected");
            if (!"1".equals(asStr(out.get("ok"))) || !"probe".equals(asStr(out.get("action"))) || !"java".equals(asStr(out.get("runtime")))) {
                throw new RuntimeException("desktop.screenshot probe metadata mismatch: " + out);
            }
            String supported = asStr(out.get("supported"));
            if (!"0".equals(supported) && !"1".equals(supported)) {
                throw new RuntimeException("desktop.screenshot probe supported mismatch: " + out);
            }
            if ("0".equals(supported) && asStr(out.get("reason_code")).length() == 0) {
                throw new RuntimeException("desktop.screenshot unavailable probe omitted reason_code: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "invalid");
            out = new java.util.LinkedHashMap();
            if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot invalid action ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_input".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("desktop.screenshot invalid action mismatch: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "capture");
            args.put("allowed_roots", java.util.Arrays.asList(new String[]{new java.io.File(tempPath).getParent()}));
            out = new java.util.LinkedHashMap();
            if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot allowed_roots ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))
                    || !"path_required_for_allowed_roots".equals(asStr(out.get("reason_code")))) {
                throw new RuntimeException("desktop.screenshot missing output_path expected permission_denied: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "capture");
            args.put("overwrite", "not-a-boolean");
            out = new java.util.LinkedHashMap();
            if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot invalid overwrite ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_input".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("desktop.screenshot invalid overwrite expected invalid_input: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "capture");
            args.put("max_inline_bytes", "0");
            out = new java.util.LinkedHashMap();
            if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot max_inline_bytes ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_input".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("desktop.screenshot max_inline_bytes=0 expected invalid_input: " + out);
            }

            java.io.File desktopBase = new java.io.File(tempPath).getCanonicalFile().getParentFile();
            long desktopTag = System.nanoTime();
            java.io.File desktopRoot = new java.io.File(desktopBase, "desktop-screenshot-interop-" + desktopTag);
            java.io.File outsideOutput = new java.io.File(desktopBase, "desktop-screenshot-outside-" + desktopTag + ".png");
            java.io.File victim = new java.io.File(desktopRoot, "victim.png");
            java.io.File targetLink = new java.io.File(desktopRoot, "target-link.png");
            java.io.File realDir = new java.io.File(desktopRoot, "real-dir");
            java.io.File parentLink = new java.io.File(desktopRoot, "parent-link");
            java.io.File rootLink = new java.io.File(desktopRoot, "root-link");
            if (!desktopRoot.mkdirs() || !realDir.mkdirs()) {
                throw new RuntimeException("desktop.screenshot interop root setup failed");
            }
            java.io.FileOutputStream victimOut = new java.io.FileOutputStream(victim);
            victimOut.write(new byte[]{1, 2, 3});
            victimOut.close();
            try {
                String desktopRootPath = desktopRoot.getCanonicalPath();
                args = new java.util.LinkedHashMap();
                args.put("action", "capture");
                args.put("output_path", outsideOutput.getAbsolutePath());
                args.put("allowed_roots", java.util.Arrays.asList(new String[]{desktopRootPath}));
                out = new java.util.LinkedHashMap();
                if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot outside allowed_roots ABI rejected");
                if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))
                        || !"path_outside_allowed_roots".equals(asStr(out.get("reason_code")))) {
                    throw new RuntimeException("desktop.screenshot outside allowed_roots mismatch: " + out);
                }
                if (tryCreateSymlink(targetLink, victim)) {
                    args = new java.util.LinkedHashMap();
                    args.put("action", "capture");
                    args.put("output_path", targetLink.getAbsolutePath());
                    args.put("overwrite", "1");
                    args.put("allowed_roots", java.util.Arrays.asList(new String[]{desktopRootPath}));
                    out = new java.util.LinkedHashMap();
                    if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot target symlink ABI rejected");
                    if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
                        throw new RuntimeException("desktop.screenshot target symlink expected permission_denied: " + out);
                    }
                } else {
                    System.out.println("Skipped desktop.screenshot target symlink assertion (symlink unsupported)");
                }
                if (tryCreateSymlink(parentLink, realDir)) {
                    args = new java.util.LinkedHashMap();
                    args.put("action", "capture");
                    args.put("output_path", new java.io.File(parentLink, "shot.png").getAbsolutePath());
                    args.put("allowed_roots", java.util.Arrays.asList(new String[]{desktopRootPath}));
                    out = new java.util.LinkedHashMap();
                    if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot parent symlink ABI rejected");
                    if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
                        throw new RuntimeException("desktop.screenshot parent symlink expected permission_denied: " + out);
                    }
                } else {
                    System.out.println("Skipped desktop.screenshot parent symlink assertion (symlink unsupported)");
                }
                if (tryCreateSymlink(rootLink, desktopRoot)) {
                    args = new java.util.LinkedHashMap();
                    args.put("action", "capture");
                    args.put("output_path", new java.io.File(desktopRoot, "allowed-root-shot.png").getAbsolutePath());
                    args.put("allowed_roots", java.util.Arrays.asList(new String[]{rootLink.getAbsolutePath()}));
                    out = new java.util.LinkedHashMap();
                    if (!desktop.equals(new Object[]{"exec", args, out})) throw new RuntimeException("desktop.screenshot allowed root symlink ABI rejected");
                    if (!"0".equals(asStr(out.get("ok"))) || !"permission_denied".equals(asStr(out.get("error_code")))) {
                        throw new RuntimeException("desktop.screenshot allowed root symlink expected permission_denied: " + out);
                    }
                } else {
                    System.out.println("Skipped desktop.screenshot allowed root symlink assertion (symlink unsupported)");
                }
            } finally {
                deleteSymlinkQuietly(targetLink);
                deleteSymlinkQuietly(parentLink);
                deleteSymlinkQuietly(rootLink);
                deleteTree(desktopRoot);
                outsideOutput.delete();
            }
        }
        System.out.println("Verified fs.manager, cmd.exec, diag.sys_info, net.port_scan, sys.proc_net, net.http_repeater, java.container, db.manager, db.inspector, net.recon, desktop.screenshot and 5 toolkit plugins Map ABI");
    }

    private static String findNetFixturePath() {
        Map env = System.getenv();
        for (Iterator it = env.keySet().iterator(); it.hasNext();) {
            Object keyObj = it.next();
            String key = String.valueOf(keyObj);
            if (key.endsWith("_NET_FIXTURE_CONFIG")) {
                String val = String.valueOf(env.get(keyObj));
                if (val.length() > 0) return val;
            }
        }
        return "";
    }

    private static Map loadNetFixtureConfig() throws Exception {
        String path = findNetFixturePath();
        if (path.length() == 0) return null;
        java.io.File f = new java.io.File(path);
        if (!f.isFile()) return null;
        Object parsed = MiniJson.parse(new String(readAllBytes(path), "UTF-8"));
        if (!(parsed instanceof Map)) throw new RuntimeException("net fixture config is not a JSON object");
        return (Map) parsed;
    }

    private static String cfgStr(Map cfg, String key) {
        Object v = cfg.get(key);
        if (v == null) throw new RuntimeException("net fixture config missing key: " + key);
        return String.valueOf(v);
    }

    private static int cfgInt(Map cfg, String key) {
        String s = cfgStr(cfg, key);
        return (int) Double.parseDouble(s);
    }

    private static byte[] packPorts(int[] ports) {
        byte[] out = new byte[ports.length * 2];
        for (int i = 0; i < ports.length; i++) {
            out[i * 2] = (byte) ((ports[i] >>> 8) & 0xff);
            out[i * 2 + 1] = (byte) (ports[i] & 0xff);
        }
        return out;
    }

    private static byte[] valueBytes(Object v) throws Exception {
        if (v == null) return new byte[0];
        if (v instanceof byte[]) return (byte[]) v;
        return String.valueOf(v).getBytes("UTF-8");
    }

    private static int[] unpackPorts(Object v) throws Exception {
        byte[] b = valueBytes(v);
        int[] out = new int[b.length / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = ((b[i * 2] & 0xff) << 8) | (b[i * 2 + 1] & 0xff);
        }
        return out;
    }

    private static Map invokePlugin(Object plugin, Map args, String label) throws Exception {
        Map out = new java.util.LinkedHashMap();
        if (!plugin.equals(new Object[]{"exec", args, out})) {
            throw new RuntimeException(label + " Map ABI rejected");
        }
        return out;
    }

    private static Map pluginArgs() {
        return new java.util.LinkedHashMap();
    }

    private static void checkPlugin(boolean cond, String message) {
        if (!cond) throw new RuntimeException(message);
    }

    private static void verifyNetFixturePortScan(PluginHarness loader, Object ps) throws Exception {
        Map cfg = loadNetFixtureConfig();
        if (cfg == null) return;
        String host = cfgStr(cfg, "host");
        int httpPort = cfgInt(cfg, "http_banner_port");
        int sshPort = cfgInt(cfg, "ssh_banner_port");
        int mysqlPort = cfgInt(cfg, "mysql_banner_port");
        int redisPort = cfgInt(cfg, "redis_banner_port");
        int closedPort = cfgInt(cfg, "closed_tcp_port");
        int udpEchoPort = cfgInt(cfg, "udp_echo_port");
        int udpSilentPort = cfgInt(cfg, "udp_silent_port");
        String mysqlVersion = cfgStr(cfg, "mysql_version");
        int[] openPorts = new int[]{httpPort, sshPort, mysqlPort, redisPort};
        java.util.Arrays.sort(openPorts);
        java.util.Map expectedFp = new java.util.HashMap();
        expectedFp.put(new Integer(httpPort), new String[]{"http", "nginx", "1.25.0"});
        expectedFp.put(new Integer(sshPort), new String[]{"ssh", "OpenSSH", "9.6p1"});
        expectedFp.put(new Integer(mysqlPort), new String[]{"mysql", "MySQL", mysqlVersion});
        expectedFp.put(new Integer(redisPort), new String[]{"redis", "Redis", "7.2.4"});
        int[] scanPorts = new int[]{openPorts[0], openPorts[1], openPorts[2], openPorts[3], closedPort};

        Map args = pluginArgs();
        args.put("ip", host);
        args.put("p", packPorts(scanPorts));
        args.put("t", "800");
        args.put("c", "16");
        args.put("eh", "5000");
        args.put("gb", "1");
        args.put("fp", "1");
        args.put("ud", "1");
        args.put("bt", "1000");
        args.put("bb", "2048");
        args.put("up", packPorts(new int[]{udpEchoPort, udpSilentPort}));
        args.put("uh", "68656c6c6f");
        args.put("ut", "300");
        args.put("um", "4096");
        Map out = invokePlugin(ps, args, "net.port_scan enhanced");
        checkPlugin("1".equals(asStr(out.get("ok"))), "java enhanced scan failed: " + asStr(out.get("error_code")) + ":" + asStr(out.get("error_message")));
        checkPlugin(String.valueOf(scanPorts.length).equals(asStr(out.get("n"))), "java enhanced checked mismatch: " + out);
        int[] actualOpen = unpackPorts(out.get("o"));
        java.util.Arrays.sort(actualOpen);
        checkPlugin(actualOpen.length == openPorts.length, "java enhanced open count mismatch: " + out);
        for (int i = 0; i < openPorts.length; i++) {
            checkPlugin(actualOpen[i] == openPorts[i], "java enhanced open port mismatch: " + java.util.Arrays.toString(actualOpen));
        }
        List banners = (List) MiniJson.parse(asStr(out.get("bn")));
        List fingerprints = (List) MiniJson.parse(asStr(out.get("fp")));
        List udpResults = (List) MiniJson.parse(asStr(out.get("ur")));
        checkPlugin(banners.size() == 4, "java enhanced banners count: " + banners.size());
        checkPlugin(fingerprints.size() == 4, "java enhanced fingerprints count: " + fingerprints.size());
        checkPlugin(udpResults.size() == 2, "java enhanced udp results count: " + udpResults.size());
        for (int i = 0; i < banners.size(); i++) {
            Map b = (Map) banners.get(i);
            int port = ((Number) b.get("port")).intValue();
            checkPlugin(port == openPorts[i], "java banner port order mismatch: " + port);
            String banner = String.valueOf(b.get("banner"));
            String rawHex = String.valueOf(b.get("raw_hex"));
            checkPlugin(banner.length() > 0, "java banner text missing port " + port);
            checkPlugin(rawHex.length() > 0, "java banner raw_hex missing port " + port);
            if (port == httpPort) checkPlugin(banner.indexOf("Server: nginx/1.25.0") >= 0, "java http banner mismatch: " + banner);
            if (port == sshPort) checkPlugin(banner.startsWith("SSH-2.0-OpenSSH_9.6p1"), "java ssh banner mismatch: " + banner);
            if (port == mysqlPort) checkPlugin(rawHex.indexOf(hexOf(mysqlVersion)) >= 0, "java mysql banner hex mismatch");
            if (port == redisPort) checkPlugin(banner.indexOf("redis_version:7.2.4") >= 0, "java redis banner mismatch: " + banner);
        }
        for (int i = 0; i < fingerprints.size(); i++) {
            Map fp = (Map) fingerprints.get(i);
            int port = ((Number) fp.get("port")).intValue();
            String[] want = (String[]) expectedFp.get(new Integer(port));
            checkPlugin(want != null, "java unexpected fingerprint port " + port);
            checkPlugin(want[0].equals(String.valueOf(fp.get("service"))), "java fp service mismatch: " + fp);
            checkPlugin(want[1].equals(String.valueOf(fp.get("product"))), "java fp product mismatch: " + fp);
            checkPlugin(want[2].equals(String.valueOf(fp.get("version"))), "java fp version mismatch: " + fp);
            checkPlugin("high".equals(String.valueOf(fp.get("confidence"))), "java fp confidence mismatch: " + fp);
        }
        Map echoRes = null; Map silentRes = null;
        for (int i = 0; i < udpResults.size(); i++) {
            Map u = (Map) udpResults.get(i);
            int port = ((Number) u.get("port")).intValue();
            if (port == udpEchoPort) echoRes = u;
            if (port == udpSilentPort) silentRes = u;
        }
        checkPlugin(echoRes != null && silentRes != null, "java udp result ports missing " + udpResults);
        checkPlugin("responded".equals(String.valueOf(echoRes.get("status"))), "java udp echo status: " + echoRes);
        checkPlugin("68656c6c6f".equals(String.valueOf(echoRes.get("sent_hex"))), "java udp echo sent_hex: " + echoRes);
        checkPlugin("6563686f3a68656c6c6f".equals(String.valueOf(echoRes.get("response_hex"))), "java udp echo response_hex: " + echoRes);
        checkPlugin(((Number) echoRes.get("response_bytes")).intValue() == 10, "java udp echo response_bytes: " + echoRes);
        checkPlugin("echo:hello".equals(String.valueOf(echoRes.get("response_text"))), "java udp echo response_text: " + echoRes);
        checkPlugin("no_response".equals(String.valueOf(silentRes.get("status"))), "java udp silent status: " + silentRes);
        checkPlugin("timeout".equals(String.valueOf(silentRes.get("error_code"))), "java udp silent error_code: " + silentRes);
        int[] respondedUdp = unpackPorts(out.get("u"));
        checkPlugin(respondedUdp.length == 1 && respondedUdp[0] == udpEchoPort, "java responded udp port mismatch: " + java.util.Arrays.toString(respondedUdp));

        Map fpOnlyArgs = pluginArgs();
        fpOnlyArgs.put("ip", host);
        fpOnlyArgs.put("p", packPorts(openPorts));
        fpOnlyArgs.put("t", "800");
        fpOnlyArgs.put("c", "8");
        fpOnlyArgs.put("eh", "3000");
        fpOnlyArgs.put("gb", "0");
        fpOnlyArgs.put("fp", "1");
        fpOnlyArgs.put("ud", "0");
        fpOnlyArgs.put("bt", "800");
        fpOnlyArgs.put("bb", "2048");
        Map fpOnly = invokePlugin(ps, fpOnlyArgs, "net.port_scan fp-only");
        checkPlugin("1".equals(asStr(fpOnly.get("ok"))), "java fp-only failed: " + fpOnly);
        String fpOnlyBn = asStr(fpOnly.get("bn"));
        checkPlugin(fpOnlyBn.length() == 0 || "[]".equals(fpOnlyBn), "java fp-only should omit banners: " + fpOnlyBn);
        List fpOnlyList = (List) MiniJson.parse(asStr(fpOnly.get("fp")));
        checkPlugin(fpOnlyList.size() == 4, "java fp-only fingerprints: " + fpOnlyList.size());

        Map offArgs = pluginArgs();
        offArgs.put("ip", host);
        offArgs.put("p", packPorts(openPorts));
        offArgs.put("t", "800");
        offArgs.put("c", "8");
        offArgs.put("eh", "3000");
        offArgs.put("gb", "true");
        offArgs.put("fp", "yes");
        offArgs.put("ud", "true");
        Map offOut = invokePlugin(ps, offArgs, "net.port_scan flags non-1");
        checkPlugin("1".equals(asStr(offOut.get("ok"))), "java non-1 flags failed: " + offOut);
        checkPlugin(asStr(offOut.get("bn")).length() == 0 && asStr(offOut.get("fp")).length() == 0 && asStr(offOut.get("ur")).length() == 0,
            "java non-1 flags must not enhance: " + offOut);

        Map emptyArgs = pluginArgs();
        emptyArgs.put("ip", host);
        emptyArgs.put("p", packPorts(new int[]{closedPort}));
        emptyArgs.put("t", "500");
        emptyArgs.put("c", "4");
        emptyArgs.put("eh", "1500");
        emptyArgs.put("gb", "0");
        emptyArgs.put("fp", "0");
        emptyArgs.put("ud", "1");
        emptyArgs.put("up", packPorts(new int[]{udpEchoPort}));
        emptyArgs.put("uh", "");
        emptyArgs.put("ut", "300");
        emptyArgs.put("um", "4096");
        Map emptyOut = invokePlugin(ps, emptyArgs, "net.port_scan empty udp payload");
        checkPlugin("1".equals(asStr(emptyOut.get("ok"))), "java empty udp payload failed: " + emptyOut);
        List emptyUdp = (List) MiniJson.parse(asStr(emptyOut.get("ur")));
        checkPlugin(emptyUdp.size() == 1, "java empty udp result size: " + emptyUdp);
        Map emptyItem = (Map) emptyUdp.get(0);
        checkPlugin(((Number) emptyItem.get("sent_bytes")).intValue() == 0, "java empty udp sent_bytes: " + emptyItem);
        checkPlugin("".equals(String.valueOf(emptyItem.get("sent_hex"))), "java empty udp sent_hex: " + emptyItem);
        checkPlugin("responded".equals(String.valueOf(emptyItem.get("status"))), "java empty udp status: " + emptyItem);
        checkPlugin("6563686f3a".equals(String.valueOf(emptyItem.get("response_hex"))), "java empty udp response: " + emptyItem);

        Map badHexArgs = new java.util.LinkedHashMap(emptyArgs);
        badHexArgs.put("uh", "zz");
        Map badHex = invokePlugin(ps, badHexArgs, "net.port_scan invalid udp payload");
        checkPlugin("0".equals(asStr(badHex.get("ok"))) && "invalid_udp_payload".equals(asStr(badHex.get("error_code"))),
            "java invalid udp payload expected invalid_udp_payload: " + badHex);

        Map limitArgs = pluginArgs();
        limitArgs.put("ip", host);
        limitArgs.put("p", packPorts(new int[]{httpPort}));
        limitArgs.put("t", "500");
        limitArgs.put("c", "4");
        limitArgs.put("eh", "1500");
        limitArgs.put("gb", "1");
        limitArgs.put("fp", "0");
        limitArgs.put("ud", "0");
        limitArgs.put("bt", "500");
        limitArgs.put("bb", "64");
        Map limitOut = invokePlugin(ps, limitArgs, "net.port_scan banner max bytes");
        checkPlugin("1".equals(asStr(limitOut.get("ok"))), "java banner limit failed: " + limitOut);
        List limited = (List) MiniJson.parse(asStr(limitOut.get("bn")));
        checkPlugin(limited.size() == 1, "java banner limit size: " + limited);
        Map limitedItem = (Map) limited.get(0);
        checkPlugin(((Number) limitedItem.get("bytes_read")).intValue() == 64, "java banner max bytes mismatch: " + limitedItem);
        checkPlugin(String.valueOf(limitedItem.get("raw_hex")).length() == 128, "java banner raw_hex max length mismatch: " + limitedItem);
        System.out.println("Verified Java port_scan enhanced fixture protocols");
    }

    private static void verifyNetFixtureRecon(PluginHarness loader, Object recon) throws Exception {
        Map cfg = loadNetFixtureConfig();
        if (cfg == null) return;
        String host = cfgStr(cfg, "host");
        int dnsPort = cfgInt(cfg, "dns_port");
        int httpPort = cfgInt(cfg, "http_banner_port");
        int udpEchoPort = cfgInt(cfg, "udp_echo_port");
        int udpSilentPort = cfgInt(cfg, "udp_silent_port");
        int smbPort = cfgInt(cfg, "smb_port");
        int smb1Port = cfgInt(cfg, "smb1_port");
        int nbPort = cfgInt(cfg, "netbios_port");
        int oxidPort = cfgInt(cfg, "oxid_port");
        int ms17VulnPort = cfgInt(cfg, "ms17_vuln_port");
        int ms17PatchedPort = cfgInt(cfg, "ms17_patched_port");
        String alpha = cfgStr(cfg, "dns_alpha_name");
        String beta = cfgStr(cfg, "dns_beta_name");
        String missing = cfgStr(cfg, "dns_missing_name");
        String fail = cfgStr(cfg, "dns_fail_name");
        String truncated = cfgStr(cfg, "dns_truncated_name");
        String alphaIp = cfgStr(cfg, "dns_alpha_ipv4");
        String betaIp = cfgStr(cfg, "dns_beta_ipv4");
        String dnsAaaa = cfgStr(cfg, "dns_aaaa");
        String dnsCname = cfgStr(cfg, "dns_cname");
        String dnsNs = cfgStr(cfg, "dns_ns");
        String dnsPtr = cfgStr(cfg, "dns_ptr");
        String dnsMxHost = cfgStr(cfg, "dns_mx_host");
        String dnsTxt = cfgStr(cfg, "dns_txt");
        String dnsCaaValue = cfgStr(cfg, "dns_caa_value");
        String dnsSoa = cfgStr(cfg, "dns_soa");

        Map dnsBase = pluginArgs();
        dnsBase.put("a", "dns_query");
        dnsBase.put("s", host);
        dnsBase.put("sp", String.valueOf(dnsPort));
        dnsBase.put("t", "2000");
        String[][] recordChecks = new String[][]{
            {"A", alphaIp}, {"AAAA", dnsAaaa}, {"CNAME", dnsCname}, {"NS", dnsNs}, {"PTR", dnsPtr},
            {"MX", dnsMxHost}, {"TXT", dnsTxt}, {"SOA", dnsSoa}, {"SRV", "443 service.recon.test"},
            {"CAA", dnsCaaValue}, {"ANY", alphaIp}
        };
        for (int i = 0; i < recordChecks.length; i++) {
            String rt = recordChecks[i][0];
            String wantData = recordChecks[i][1];
            Map a = new java.util.LinkedHashMap(dnsBase);
            a.put("n", alpha);
            a.put("rt", rt);
            Map res = callReconFixture(recon, a);
            checkPlugin("dns_query".equals(res.get("action")), "java dns action mismatch: " + res);
            checkPlugin("ok".equals(res.get("status")), "java dns " + rt + " status " + res.get("status"));
            checkPlugin(((Number) res.get("rcode")).intValue() == 0, "java dns " + rt + " rcode " + res);
            List answers = (List) res.get("answers");
            checkPlugin(answers != null && answers.size() >= 1, "java dns " + rt + " answers empty");
            boolean found = false;
            for (int k = 0; k < answers.size(); k++) {
                String data = String.valueOf(((Map) answers.get(k)).get("data"));
                if (data.indexOf(wantData) >= 0) found = true;
            }
            checkPlugin(found, "java dns " + rt + " data missing " + wantData + ": " + answers);
            if ("ANY".equals(rt)) {
                checkPlugin(answers.size() >= 4, "java dns ANY answer count: " + answers);
                boolean hasTxt = false;
                for (int k = 0; k < answers.size(); k++) {
                    if ("TXT".equals(String.valueOf(((Map) answers.get(k)).get("type")))) hasTxt = true;
                }
                checkPlugin(hasTxt, "java dns ANY missing TXT: " + answers);
            }
        }

        Map truncArgs = new java.util.LinkedHashMap(dnsBase);
        truncArgs.put("n", truncated);
        truncArgs.put("rt", "A");
        Map trunc = callReconFixture(recon, truncArgs);
        checkPlugin("ok".equals(trunc.get("status")), "java dns tcp fallback status: " + trunc);
        checkPlugin(Boolean.FALSE.equals(trunc.get("truncated")), "java dns tcp fallback truncated: " + trunc);
        checkPlugin(hasAnswerData((List) trunc.get("answers"), betaIp), "java dns tcp fallback failed: " + trunc);

        Map missingArgs = new java.util.LinkedHashMap(dnsBase);
        missingArgs.put("n", missing);
        missingArgs.put("rt", "A");
        Map missingRes = callReconFixture(recon, missingArgs);
        checkPlugin("nxdomain".equals(missingRes.get("status")) && ((Number) missingRes.get("rcode")).intValue() == 3, "java dns nxdomain mismatch: " + missingRes);
        checkPlugin(((List) missingRes.get("answers")).size() == 0, "java dns nxdomain answers not empty");

        Map failArgs = new java.util.LinkedHashMap(dnsBase);
        failArgs.put("n", fail);
        failArgs.put("rt", "A");
        Map failRes = callReconFixture(recon, failArgs);
        checkPlugin("servfail".equals(failRes.get("status")) && ((Number) failRes.get("rcode")).intValue() == 2, "java dns servfail mismatch: " + failRes);

        Map bulkArgs = pluginArgs();
        bulkArgs.put("a", "dns_bulk");
        bulkArgs.put("ns", "[\"" + alpha + "\",\"" + beta + "\",\"" + missing + "\"]");
        bulkArgs.put("rt", "A");
        bulkArgs.put("c", "4");
        bulkArgs.put("s", host);
        bulkArgs.put("sp", String.valueOf(dnsPort));
        bulkArgs.put("t", "2000");
        Map bulk = callReconFixture(recon, bulkArgs);
        checkPlugin(((Number) bulk.get("total")).intValue() == 3, "java bulk total mismatch: " + bulk);
        checkPlugin(((Number) bulk.get("resolved")).intValue() == 2, "java bulk resolved mismatch: " + bulk);
        checkPlugin(((Number) bulk.get("failed")).intValue() == 1, "java bulk failed mismatch: " + bulk);
        List bulkItems = (List) bulk.get("results");
        Map byName = new java.util.HashMap();
        for (int i = 0; i < bulkItems.size(); i++) {
            Map item = (Map) bulkItems.get(i);
            byName.put(String.valueOf(item.get("name")), item);
        }
        Map aItem = (Map) byName.get(alpha);
        Map bItem = (Map) byName.get(beta);
        Map mItem = (Map) byName.get(missing);
        checkPlugin(aItem != null && "ok".equals(aItem.get("status")) && hasAnswerData((List) aItem.get("answers"), alphaIp), "java bulk alpha mismatch: " + bulk);
        checkPlugin(bItem != null && "ok".equals(bItem.get("status")) && hasAnswerData((List) bItem.get("answers"), betaIp), "java bulk beta mismatch: " + bulk);
        checkPlugin(mItem != null && "nxdomain".equals(mItem.get("status")), "java bulk missing mismatch: " + bulk);

        Map systemDnsArgs = pluginArgs();
        systemDnsArgs.put("a", "dns_query");
        systemDnsArgs.put("n", "localhost");
        systemDnsArgs.put("rt", "A");
        systemDnsArgs.put("rm", "system");
        systemDnsArgs.put("t", "1000");
        Map systemDns = callReconFixture(recon, systemDnsArgs);
        checkPlugin("system".equals(systemDns.get("resolver_mode")) && "system_resolver".equals(systemDns.get("method")), "java dns system mode mismatch: " + systemDns);
        checkPlugin("".equals(systemDns.get("server")) && ((Number) systemDns.get("server_port")).intValue() == 0 && "ok".equals(systemDns.get("status")), "java dns system metadata mismatch: " + systemDns);
        List systemAddresses = (List) systemDns.get("addresses");
        checkPlugin(systemAddresses != null && systemAddresses.size() > 0 && ((Number) systemDns.get("address_count")).intValue() == systemAddresses.size(), "java dns system addresses mismatch: " + systemDns);

        Map systemBulkArgs = pluginArgs();
        systemBulkArgs.put("a", "dns_bulk");
        systemBulkArgs.put("ns", "[\"localhost\"]");
        systemBulkArgs.put("rt", "A");
        systemBulkArgs.put("rm", "system");
        systemBulkArgs.put("c", "1");
        systemBulkArgs.put("t", "1000");
        Map systemBulk = callReconFixture(recon, systemBulkArgs);
        checkPlugin("system".equals(systemBulk.get("resolver_mode")) && "system_resolver".equals(systemBulk.get("method")), "java dns bulk system mode mismatch: " + systemBulk);
        checkPlugin("".equals(systemBulk.get("server")) && ((Number) systemBulk.get("server_port")).intValue() == 0, "java dns bulk system metadata mismatch: " + systemBulk);
        List systemBulkItems = (List) systemBulk.get("results");
        checkPlugin(((Number) systemBulk.get("total")).intValue() == 1 && ((Number) systemBulk.get("resolved")).intValue() == 1 && systemBulkItems != null && ((Number) ((Map) systemBulkItems.get(0)).get("address_count")).intValue() > 0, "java dns bulk system result mismatch: " + systemBulk);

        Map udpEchoArgs = pluginArgs();
        udpEchoArgs.put("a", "udp_probe");
        udpEchoArgs.put("h", host);
        udpEchoArgs.put("p", String.valueOf(udpEchoPort));
        udpEchoArgs.put("ph", "68656c6c6f");
        udpEchoArgs.put("t", "800");
        udpEchoArgs.put("m", "4096");
        Map udpEcho = callReconFixture(recon, udpEchoArgs);
        checkPlugin("responded".equals(udpEcho.get("status")), "java udp echo status: " + udpEcho);
        checkPlugin("6563686f3a68656c6c6f".equals(udpEcho.get("response_hex")), "java udp echo hex: " + udpEcho);
        checkPlugin("echo:hello".equals(udpEcho.get("response_text")), "java udp echo text: " + udpEcho);

        Map udpEmptyArgs = new java.util.LinkedHashMap(udpEchoArgs);
        udpEmptyArgs.put("ph", "");
        Map udpEmpty = callReconFixture(recon, udpEmptyArgs);
        checkPlugin("responded".equals(udpEmpty.get("status")), "java udp empty status: " + udpEmpty);
        checkPlugin(((Number) udpEmpty.get("sent_bytes")).intValue() == 0, "java udp empty sent_bytes: " + udpEmpty);
        checkPlugin("6563686f3a".equals(udpEmpty.get("response_hex")), "java udp empty response: " + udpEmpty);

        Map udpSilentArgs = pluginArgs();
        udpSilentArgs.put("a", "udp_probe");
        udpSilentArgs.put("h", host);
        udpSilentArgs.put("p", String.valueOf(udpSilentPort));
        udpSilentArgs.put("ph", "68656c6c6f");
        udpSilentArgs.put("t", "200");
        udpSilentArgs.put("m", "4096");
        Map udpSilent = callReconFixture(recon, udpSilentArgs);
        checkPlugin("no_response".equals(udpSilent.get("status")) && "timeout".equals(udpSilent.get("error_code")), "java udp silent mismatch: " + udpSilent);

        Map udpSentArgs = new java.util.LinkedHashMap(udpEchoArgs);
        udpSentArgs.put("er", "0");
        Map udpSent = callReconFixture(recon, udpSentArgs);
        checkPlugin("sent".equals(udpSent.get("status")) && Boolean.FALSE.equals(udpSent.get("expect_response")) && Boolean.FALSE.equals(udpSent.get("response_received")) && ((Number) udpSent.get("response_bytes")).intValue() == 0, "java udp fire-and-forget mismatch: " + udpSent);

        Map tcpArgs = pluginArgs();
        tcpArgs.put("a", "tcp_probe");
        tcpArgs.put("h", host);
        tcpArgs.put("p", String.valueOf(httpPort));
        tcpArgs.put("t", "2000");
        tcpArgs.put("m", "4096");
        Map tcp = callReconFixture(recon, tcpArgs);
        checkPlugin("connected".equals(tcp.get("status")) && Boolean.TRUE.equals(tcp.get("reachable")) && Boolean.TRUE.equals(tcp.get("connected")) && Boolean.TRUE.equals(tcp.get("read_response")), "java tcp connection mismatch: " + tcp);
        checkPlugin(String.valueOf(tcp.get("response_text")).contains("HTTP/1.1 200 OK"), "java tcp response mismatch: " + tcp);

        Map icmpArgs = pluginArgs();
        icmpArgs.put("a", "icmp_probe");
        icmpArgs.put("h", "127.0.0.1");
        icmpArgs.put("t", "1000");
        Map icmp = callReconFixture(recon, icmpArgs);
        checkPlugin("icmp_probe".equals(icmp.get("action")) && "127.0.0.1".equals(icmp.get("host")) && (icmp.get("reachable") instanceof Boolean), "java icmp result mismatch: " + icmp);
        checkPlugin(String.valueOf(icmp.get("status")).length() > 0 && String.valueOf(icmp.get("method")).length() > 0 && Boolean.FALSE.equals(icmp.get("output_truncated")), "java icmp metadata mismatch: " + icmp);

        Map smbArgs = pluginArgs();
        smbArgs.put("a", "smb_probe");
        smbArgs.put("h", host);
        smbArgs.put("p", String.valueOf(smbPort));
        smbArgs.put("t", "2000");
        Map smb = callReconFixture(recon, smbArgs);
        checkPlugin("ok".equals(smb.get("status")), "java smb status: " + smb);
        checkPlugin(cfgStr(cfg, "smb2_dialect").equals(smb.get("dialect")), "java smb dialect: " + smb);
        checkPlugin(((Number) smb.get("dialect_id")).intValue() == 0x0302, "java smb dialect_id: " + smb);
        checkPlugin(Boolean.TRUE.equals(smb.get("signing_enabled")) && Boolean.FALSE.equals(smb.get("signing_required")), "java smb signing: " + smb);
        checkPlugin(cfgStr(cfg, "smb2_server_guid").toUpperCase().equals(smb.get("server_guid")), "java smb guid: " + smb);
        checkPlugin(hexOf(cfgStr(cfg, "smb2_security")).equals(smb.get("security_blob_hex")), "java smb security blob: " + smb);

        Map smb1Args = new java.util.LinkedHashMap(smbArgs);
        smb1Args.put("p", String.valueOf(smb1Port));
        Map smb1 = callReconFixture(recon, smb1Args);
        checkPlugin("ok".equals(smb1.get("status")), "java smb1 status: " + smb1);
        checkPlugin("SMB1".equals(smb1.get("smb_version")), "java smb1 version: " + smb1);
        checkPlugin("NT LM 0.12".equals(smb1.get("dialect")), "java smb1 dialect: " + smb1);

        Map nbArgs = pluginArgs();
        nbArgs.put("a", "netbios_probe");
        nbArgs.put("h", host);
        nbArgs.put("p", String.valueOf(nbPort));
        nbArgs.put("t", "1500");
        Map nb = callReconFixture(recon, nbArgs);
        checkPlugin("ok".equals(nb.get("status")), "java netbios status: " + nb);
        checkPlugin(cfgStr(cfg, "netbios_name").equals(nb.get("netbios_name")), "java netbios name: " + nb);
        checkPlugin(cfgStr(cfg, "netbios_workgroup").equals(nb.get("workgroup")), "java netbios workgroup: " + nb);
        checkPlugin(cfgStr(cfg, "netbios_mac").equals(nb.get("mac_address")), "java netbios mac: " + nb);
        checkPlugin(((Number) nb.get("name_count")).intValue() == 2, "java netbios count: " + nb);
        boolean groupOk = false;
        List nbNames = (List) nb.get("names");
        for (int i = 0; i < nbNames.size(); i++) {
            Map nm = (Map) nbNames.get(i);
            if (cfgStr(cfg, "netbios_workgroup").equals(nm.get("name")) && Boolean.TRUE.equals(nm.get("group")) && ((Number) nm.get("flags")).intValue() == 0x8400) groupOk = true;
        }
        checkPlugin(groupOk, "java netbios group flags mismatch: " + nbNames);

        Map oxidArgs = pluginArgs();
        oxidArgs.put("a", "oxid_probe");
        oxidArgs.put("h", host);
        oxidArgs.put("p", String.valueOf(oxidPort));
        oxidArgs.put("t", "2000");
        Map oxid = callReconFixture(recon, oxidArgs);
        checkPlugin("ok".equals(oxid.get("status")), "java oxid status: " + oxid);
        checkPlugin(((Number) oxid.get("binding_ack_result")).intValue() == 0, "java oxid ack result: " + oxid);
        checkPlugin(Boolean.TRUE.equals(oxid.get("server_alive")), "java oxid server_alive: " + oxid);
        checkPlugin(cfgStr(cfg, "oxid_endpoint").equals(oxid.get("endpoint")), "java oxid endpoint: " + oxid);

        Map ms17Args = pluginArgs();
        ms17Args.put("a", "ms17_probe");
        ms17Args.put("h", host);
        ms17Args.put("p", String.valueOf(ms17VulnPort));
        ms17Args.put("t", "4000");
        Map ms17v = callReconFixture(recon, ms17Args);
        checkPlugin("vulnerable".equals(ms17v.get("status")), "java ms17 vulnerable status: " + ms17v);
        checkPlugin(Boolean.TRUE.equals(ms17v.get("vulnerable")) && Boolean.FALSE.equals(ms17v.get("access_denied")), "java ms17 vulnerable flags: " + ms17v);
        checkPlugin(Boolean.TRUE.equals(ms17v.get("smb1_negotiated")) && Boolean.TRUE.equals(ms17v.get("session_setup")) && Boolean.TRUE.equals(ms17v.get("tree_connect")) && Boolean.TRUE.equals(ms17v.get("pipe_probe_sent")), "java ms17 steps: " + ms17v);

        Map ms17PatchedArgs = new java.util.LinkedHashMap(ms17Args);
        ms17PatchedArgs.put("p", String.valueOf(ms17PatchedPort));
        Map ms17p = callReconFixture(recon, ms17PatchedArgs);
        checkPlugin("patched".equals(ms17p.get("status")), "java ms17 patched status: " + ms17p);
        checkPlugin(Boolean.FALSE.equals(ms17p.get("vulnerable")) && Boolean.TRUE.equals(ms17p.get("access_denied")), "java ms17 patched flags: " + ms17p);
        System.out.println("Verified Java net.recon fixture protocols");
    }

    private static Map callReconFixture(Object recon, Map args) throws Exception {
        Map out = invokePlugin(recon, args, "net.recon " + String.valueOf(args.get("a")));
        checkPlugin("1".equals(asStr(out.get("ok"))), "java recon " + args.get("a") + " failed: " + asStr(out.get("error_code")) + ":" + asStr(out.get("error_message")));
        checkPlugin("java".equals(asStr(out.get("b"))), "java recon backend mismatch: " + asStr(out.get("b")));
        Object parsed = MiniJson.parse(asStr(out.get("result")));
        if (!(parsed instanceof Map)) throw new RuntimeException("java recon result is not a JSON object: " + asStr(out.get("result")));
        return (Map) parsed;
    }

    private static boolean hasAnswerData(List answers, String expectedSubstring) {
        if (answers == null) return false;
        for (int i = 0; i < answers.size(); i++) {
            Object data = ((Map) answers.get(i)).get("data");
            if (data != null && String.valueOf(data).indexOf(expectedSubstring) >= 0) return true;
        }
        return false;
    }

    private static String hexOf(String s) {
        try {
            byte[] b = s.getBytes("UTF-8");
            StringBuilder sb = new StringBuilder();
            String alpha = "0123456789abcdef";
            for (int i = 0; i < b.length; i++) {
                int v = b[i] & 0xff;
                sb.append(alpha.charAt((v >>> 4) & 0xf));
                sb.append(alpha.charAt(v & 0xf));
            }
            return sb.toString();
        } catch (Throwable t) {
            return "";
        }
    }

    private static final class MiniJson {
        private final String s;
        private int i;

        private MiniJson(String s) { this.s = s; }

        static Object parse(String raw) {
            MiniJson p = new MiniJson(raw);
            p.skipWs();
            Object v = p.readValue();
            p.skipWs();
            if (p.i != raw.length()) throw new RuntimeException("trailing JSON data at " + p.i + ": " + raw.substring(p.i));
            return v;
        }

        private void skipWs() {
            while (i < s.length() && Character.isWhitespace(s.charAt(i))) i++;
        }

        private Object readValue() {
            skipWs();
            if (i >= s.length()) throw new RuntimeException("unexpected end of JSON");
            char c = s.charAt(i);
            if (c == '{') return readObject();
            if (c == '[') return readArray();
            if (c == '"') return readString();
            if (s.startsWith("true", i)) { i += 4; return Boolean.TRUE; }
            if (s.startsWith("false", i)) { i += 5; return Boolean.FALSE; }
            if (s.startsWith("null", i)) { i += 4; return null; }
            return readNumber();
        }

        private Map readObject() {
            Map m = new java.util.LinkedHashMap();
            i++;
            skipWs();
            if (i < s.length() && s.charAt(i) == '}') { i++; return m; }
            while (true) {
                skipWs();
                if (i >= s.length() || s.charAt(i) != '"') throw new RuntimeException("expected JSON object key at " + i);
                String k = readString();
                skipWs();
                if (i >= s.length() || s.charAt(i) != ':') throw new RuntimeException("expected ':' at " + i);
                i++;
                m.put(k, readValue());
                skipWs();
                if (i >= s.length()) throw new RuntimeException("unterminated JSON object");
                char c = s.charAt(i++);
                if (c == '}') return m;
                if (c != ',') throw new RuntimeException("expected ',' or '}' at " + (i - 1));
            }
        }

        private List readArray() {
            List list = new java.util.ArrayList();
            i++;
            skipWs();
            if (i < s.length() && s.charAt(i) == ']') { i++; return list; }
            while (true) {
                list.add(readValue());
                skipWs();
                if (i >= s.length()) throw new RuntimeException("unterminated JSON array");
                char c = s.charAt(i++);
                if (c == ']') return list;
                if (c != ',') throw new RuntimeException("expected ',' or ']' at " + (i - 1));
            }
        }

        private String readString() {
            StringBuilder sb = new StringBuilder();
            i++;
            while (i < s.length()) {
                char c = s.charAt(i++);
                if (c == '"') return sb.toString();
                if (c != '\\') { sb.append(c); continue; }
                if (i >= s.length()) throw new RuntimeException("unterminated JSON escape");
                char e = s.charAt(i++);
                if (e == '"' || e == '\\' || e == '/') sb.append(e);
                else if (e == 'b') sb.append('\b');
                else if (e == 'f') sb.append('\f');
                else if (e == 'n') sb.append('\n');
                else if (e == 'r') sb.append('\r');
                else if (e == 't') sb.append('\t');
                else if (e == 'u') {
                    if (i + 4 > s.length()) throw new RuntimeException("invalid unicode escape");
                    sb.append((char) Integer.parseInt(s.substring(i, i + 4), 16));
                    i += 4;
                } else sb.append(e);
            }
            throw new RuntimeException("unterminated JSON string");
        }

        private Object readNumber() {
            int start = i;
            if (i < s.length() && s.charAt(i) == '-') i++;
            while (i < s.length()) {
                char c = s.charAt(i);
                if ((c >= '0' && c <= '9') || c == '.' || c == 'e' || c == 'E' || c == '+' || c == '-') i++;
                else break;
            }
            if (start == i) throw new RuntimeException("invalid JSON value at " + i);
            String tok = s.substring(start, i);
            if (tok.indexOf('.') >= 0 || tok.indexOf('e') >= 0 || tok.indexOf('E') >= 0) return Double.valueOf(tok);
            return Long.valueOf(tok);
        }
    }

    private static String asStr(Object v) throws Exception {
        if (v == null) return "";
        if (v instanceof byte[]) return new String((byte[]) v, "UTF-8");
        return String.valueOf(v);
    }

    private static void deleteTree(java.io.File f) {
        if (f == null || !f.exists()) return;
        if (f.isDirectory()) {
            java.io.File[] children = f.listFiles();
            if (children != null) {
                for (int i = 0; i < children.length; i++) deleteTree(children[i]);
            }
        }
        f.delete();
    }

    private static boolean tryCreateSymlink(java.io.File link, java.io.File target) {
        try {
            java.nio.file.Files.createSymbolicLink(link.toPath(), target.toPath());
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static void deleteSymlinkQuietly(java.io.File link) {
        try {
            java.nio.file.Files.deleteIfExists(link.toPath());
        } catch (Throwable ignored) {
        }
    }

    private static void putU16(ByteArrayOutputStream out, int v) {
        out.write(v & 0xFF);
        out.write((v >>> 8) & 0xFF);
    }

    private static void putU32(ByteArrayOutputStream out, long v) {
        out.write((int) (v & 0xFF));
        out.write((int) ((v >>> 8) & 0xFF));
        out.write((int) ((v >>> 16) & 0xFF));
        out.write((int) ((v >>> 24) & 0xFF));
    }

    private static byte[] buildEncryptedRawZip(String entryName, String payloadStr, int mode, String password, boolean dataDescriptor) throws Exception {
        byte[] name = entryName.getBytes("UTF-8");
        byte[] plain = payloadStr.getBytes("UTF-8");
        byte[] pw = password.getBytes("UTF-8");
        java.util.zip.CRC32 crc = new java.util.zip.CRC32();
        crc.update(plain);
        long crcVal = crc.getValue() & 0xFFFFFFFFL;
        int crcHigh = (int) ((crcVal >>> 24) & 0xFFL);
        int dosTime = (((crcHigh ^ 0x55) & 0xFF) << 8) | 0x21;
        int checkByte = dataDescriptor ? ((dosTime >>> 8) & 0xFF) : crcHigh;
        int flags = dataDescriptor ? 0x0809 : 0x0801;

        long[] tbl = new long[256];
        for (int i = 0; i < 256; i++) {
            long c = i;
            for (int k = 0; k < 8; k++) c = ((c & 1L) != 0L) ? (0xEDB88320L ^ (c >>> 1)) : (c >>> 1);
            tbl[i] = c & 0xFFFFFFFFL;
        }
        long k0 = 0x12345678L, k1 = 0x23456789L, k2 = 0x34567890L;
        for (int i = 0; i < pw.length; i++) {
            int b = pw[i] & 0xFF;
            k0 = ((k0 >>> 8) ^ tbl[(int) ((k0 ^ b) & 0xFFL)]) & 0xFFFFFFFFL;
            k1 = (((k1 + (k0 & 0xFFL)) * 134775813L) + 1L) & 0xFFFFFFFFL;
            k2 = ((k2 >>> 8) ^ tbl[(int) ((k2 ^ ((k1 >>> 24) & 0xFFL)) & 0xFFL)]) & 0xFFFFFFFFL;
        }
        byte[] enc = new byte[12 + plain.length];
        for (int i = 0; i < 12; i++) {
            int p = (i == 11) ? checkByte : ((i * 19 + 7) & 0xFF);
            long tmp = (k2 | 2L) & 0xFFFFL;
            int kb = (int) (((tmp * (tmp ^ 1L)) >>> 8) & 0xFFL);
            enc[i] = (byte) (p ^ kb);
            k0 = ((k0 >>> 8) ^ tbl[(int) ((k0 ^ p) & 0xFFL)]) & 0xFFFFFFFFL;
            k1 = (((k1 + (k0 & 0xFFL)) * 134775813L) + 1L) & 0xFFFFFFFFL;
            k2 = ((k2 >>> 8) ^ tbl[(int) ((k2 ^ ((k1 >>> 24) & 0xFFL)) & 0xFFL)]) & 0xFFFFFFFFL;
        }
        for (int i = 0; i < plain.length; i++) {
            int p = plain[i] & 0xFF;
            long tmp = (k2 | 2L) & 0xFFFFL;
            int kb = (int) (((tmp * (tmp ^ 1L)) >>> 8) & 0xFFL);
            enc[12 + i] = (byte) (p ^ kb);
            k0 = ((k0 >>> 8) ^ tbl[(int) ((k0 ^ p) & 0xFFL)]) & 0xFFFFFFFFL;
            k1 = (((k1 + (k0 & 0xFFL)) * 134775813L) + 1L) & 0xFFFFFFFFL;
            k2 = ((k2 >>> 8) ^ tbl[(int) ((k2 ^ ((k1 >>> 24) & 0xFFL)) & 0xFFL)]) & 0xFFFFFFFFL;
        }

        ByteArrayOutputStream body = new ByteArrayOutputStream();
        ByteArrayOutputStream cd = new ByteArrayOutputStream();
        putU32(body, 0x04034b50L);
        putU16(body, 20);
        putU16(body, flags);
        putU16(body, 0);
        putU16(body, dosTime);
        putU16(body, 0x0021);
        putU32(body, dataDescriptor ? 0L : crcVal);
        putU32(body, dataDescriptor ? 0L : (long) enc.length);
        putU32(body, dataDescriptor ? 0L : (long) plain.length);
        putU16(body, name.length);
        putU16(body, 0);
        body.write(name);
        body.write(enc);
        if (dataDescriptor) {
            putU32(body, 0x08074b50L);
            putU32(body, crcVal);
            putU32(body, enc.length);
            putU32(body, plain.length);
        }

        putU32(cd, 0x02014b50L);
        putU16(cd, (3 << 8) | 20);
        putU16(cd, 20);
        putU16(cd, flags);
        putU16(cd, 0);
        putU16(cd, dosTime);
        putU16(cd, 0x0021);
        putU32(cd, crcVal);
        putU32(cd, enc.length);
        putU32(cd, plain.length);
        putU16(cd, name.length);
        putU16(cd, 0);
        putU16(cd, 0);
        putU16(cd, 0);
        putU16(cd, 0);
        putU32(cd, ((long) mode) << 16);
        putU32(cd, 0L);
        cd.write(name);

        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] bodyBytes = body.toByteArray();
        byte[] cdBytes = cd.toByteArray();
        out.write(bodyBytes);
        out.write(cdBytes);
        putU32(out, 0x06054b50L);
        putU16(out, 0);
        putU16(out, 0);
        putU16(out, 1);
        putU16(out, 1);
        putU32(out, cdBytes.length);
        putU32(out, bodyBytes.length);
        putU16(out, 0);
        return out.toByteArray();
    }

    private static byte[] buildRawZip(Object[][] entries) throws Exception {
        ByteArrayOutputStream body = new ByteArrayOutputStream();
        ByteArrayOutputStream cd = new ByteArrayOutputStream();
        for (int i = 0; i < entries.length; i++) {
            byte[] name = ((String) entries[i][0]).getBytes("UTF-8");
            byte[] data = ((String) entries[i][1]).getBytes("UTF-8");
            int mode = ((Integer) entries[i][2]).intValue();
            java.util.zip.CRC32 crc = new java.util.zip.CRC32();
            crc.update(data);
            long crcVal = crc.getValue();
            int offset = body.size();
            putU32(body, 0x04034b50L);
            putU16(body, 20);
            putU16(body, 0x0800);
            putU16(body, 0);
            putU16(body, 0);
            putU16(body, 0x0021);
            putU32(body, crcVal);
            putU32(body, data.length);
            putU32(body, data.length);
            putU16(body, name.length);
            putU16(body, 0);
            body.write(name);
            body.write(data);

            putU32(cd, 0x02014b50L);
            putU16(cd, (3 << 8) | 20);
            putU16(cd, 20);
            putU16(cd, 0x0800);
            putU16(cd, 0);
            putU16(cd, 0);
            putU16(cd, 0x0021);
            putU32(cd, crcVal);
            putU32(cd, data.length);
            putU32(cd, data.length);
            putU16(cd, name.length);
            putU16(cd, 0);
            putU16(cd, 0);
            putU16(cd, 0);
            putU16(cd, 0);
            putU32(cd, ((long) mode) << 16);
            putU32(cd, offset);
            cd.write(name);
        }
        int cdOffset = body.size();
        byte[] cdBytes = cd.toByteArray();
        body.write(cdBytes);
        putU32(body, 0x06054b50L);
        putU16(body, 0);
        putU16(body, 0);
        putU16(body, entries.length);
        putU16(body, entries.length);
        putU32(body, cdBytes.length);
        putU32(body, cdOffset);
        putU16(body, 0);
        return body.toByteArray();
    }
}
