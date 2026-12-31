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

    private static byte[] buildAAD(int domain, int dir, int suite, int bodyLen, byte[] outer) {
        byte[] aad = new byte[19];
        aad[0] = (byte) domain; aad[1] = (byte) dir; aad[2] = (byte) suite;
        aad[3] = (byte) (bodyLen >>> 24); aad[4] = (byte) (bodyLen >>> 16); aad[5] = (byte) (bodyLen >>> 8); aad[6] = (byte) bodyLen;
        System.arraycopy(outer, 0, aad, 7, 12);
        return aad;
    }

    private static byte[] pack(byte[] enc, byte[] mac, byte[] endpoint, byte[] magic, byte[] plain) throws Exception {
        byte[] inner = new byte[48 + plain.length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x50; inner[3] = 0; inner[4] = 0x02;
        inner[5] = (byte) (plain.length >>> 16); inner[6] = (byte) (plain.length >>> 8); inner[7] = (byte) plain.length;
        System.arraycopy(endpoint, 0, inner, 8, 16);
        long now = System.currentTimeMillis() / 1000L;
        inner[24] = (byte) (now >>> 24); inner[25] = (byte) (now >>> 16); inner[26] = (byte) (now >>> 8); inner[27] = (byte) now;
        for (int i = 28; i < 36; i++) inner[i] = (byte) (i * 7 + ++requestSequence);
        inner[36] = 1;
        System.arraycopy(plain, 0, inner, 48, plain.length);
        byte[] outer = new byte[12];
        for (int i = 0; i < 12; i++) outer[i] = (byte) (i * 13 + ++requestSequence);
        byte[] encrypted = aesCtr(enc, outer, inner);
        byte[] aad = buildAAD(0x50, 0, 2, encrypted.length, outer);
        byte[] macIn = new byte[aad.length + encrypted.length];
        System.arraycopy(aad, 0, macIn, 0, aad.length);
        System.arraycopy(encrypted, 0, macIn, aad.length, encrypted.length);
        byte[] tag = NoOneConnector.hmacSha256(mac, macIn);
        byte[] wire = new byte[12 + encrypted.length + 16];
        System.arraycopy(outer, 0, wire, 0, 12);
        System.arraycopy(encrypted, 0, wire, 12, encrypted.length);
        System.arraycopy(tag, 0, wire, 12 + encrypted.length, 16);
        return wire;
    }

    private static byte[] slice(byte[] data, int offset, int length) {
        byte[] result = new byte[length];
        System.arraycopy(data, offset, result, 0, length);
        return result;
    }

    private static byte[] decrypt(byte[] enc, byte[] wire) throws Exception {
        return decrypt(enc, wire, null);
    }

    private static byte[] decrypt(byte[] enc, byte[] wire, byte[][] hdrOut) throws Exception {
        byte[] outer = slice(wire, 0, 12);
        byte[] encrypted = slice(wire, 12, wire.length - 28);
        byte[] inner = aesCtr(enc, outer, encrypted);
        if (hdrOut != null) hdrOut[0] = slice(inner, 0, 48);
        byte[] plain = slice(inner, 48, inner.length - 48);
        if ((inner[3] & 8) != 0 && plain.length > 0) {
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
        byte[][] errHdr = new byte[1][];
        byte[] errPlain = decrypt(e2cEncKey, holder[0], errHdr);
        if ((errHdr[0][3] & NoOneConnector.FLAG_RESPONSE) == 0 || (errHdr[0][3] & NoOneConnector.FLAG_ERROR) == 0) {
            throw new RuntimeException("error response flags missing");
        }
        Map error = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{errPlain});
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
            String javaInspectorPath = args.length >= 19 ? args[18] : null;
            String linuxPrivAuditPath = args.length >= 20 ? args[19] : null;
            verifyOfficialPluginMapAbi(args[2], args[3], args[4], args[5], portScanPath, procNetPath, httpRepPath, javaContainerPath, toolkitPaths, dbManagerPath, dbInspectorPath, reconPath, desktopScreenshotPath, javaInspectorPath, linuxPrivAuditPath);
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

    private static String decodeInspectorGzipJson(Map out) throws Exception {
        Object dObj = out.get("d");
        if (dObj == null) return "";
        byte[] raw = dObj instanceof byte[] ? (byte[]) dObj : String.valueOf(dObj).getBytes("UTF-8");
        String z = out.get("z") instanceof byte[] ? new String((byte[]) out.get("z"), "UTF-8") : String.valueOf(out.get("z") != null ? out.get("z") : "");
        if ("g".equals(z)) {
            raw = gunzip(raw);
        }
        return new String(raw, "UTF-8");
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

    private static void verifyOfficialPluginMapAbi(String fsPath, String cmdPath, String diagPath, String tempPath, String portScanPath, String procNetPath, String httpRepPath, String javaContainerPath, String[] toolkitPaths, String dbManagerPath, String dbInspectorPath, String reconPath, String desktopScreenshotPath, String javaInspectorPath, String linuxPrivAuditPath) throws Exception {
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

        verifyFsManagerV140(fs, copyRoot, copyRootPath);

        Object cmd = loader.loadAnonymousPlugin(cmdPath);
        args = new java.util.LinkedHashMap();
        args.put("cmd", "printf 二维");
        args.put("timeout_ms", new Integer(2000));
        out = new java.util.LinkedHashMap();
        if (!cmd.equals(new Object[]{"exec", args, out})) throw new RuntimeException("cmd.exec Map ABI rejected");
        if (!"二维".equals(new String((byte[]) out.get("stdout"), "UTF-8"))) throw new RuntimeException("cmd.exec Map UTF-8 mismatch");
        if (System.getProperty("os.name", "").toLowerCase().indexOf("win") < 0) {
            Map bgArgs = new java.util.LinkedHashMap();
            bgArgs.put("cmd", "(sleep 30 &); printf ok");
            bgArgs.put("timeout_ms", new Integer(5000));
            Map bgOut = new java.util.LinkedHashMap();
            long bgStart = System.currentTimeMillis();
            if (!cmd.equals(new Object[]{"exec", bgArgs, bgOut})) throw new RuntimeException("cmd.exec background grandchild Map ABI rejected");
            long bgElapsed = System.currentTimeMillis() - bgStart;
            if (bgElapsed >= 3000L) throw new RuntimeException("cmd.exec background grandchild pipe inheritance blocked for " + bgElapsed + " ms");
            if (!"ok".equals(new String((byte[]) bgOut.get("stdout"), "UTF-8"))) throw new RuntimeException("cmd.exec background grandchild stdout mismatch: " + bgOut);
        }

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
            args = new java.util.LinkedHashMap();
            args.put("action", "histogram");
            args.put("top", "10");
            args.put("all_objects", "1");
            out = new java.util.LinkedHashMap();
            if (!md.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.memory_dump histogram Map ABI rejected");
            if (!"1".equals(String.valueOf(out.get("ok")))) {
                throw new RuntimeException("java.memory_dump histogram failed: " + out);
            }
            String histJson = decodeInspectorGzipJson(out);
            if (histJson.indexOf("\"classes\"") < 0 || histJson.indexOf("\"elapsed_ms\"") < 0) {
                throw new RuntimeException("java.memory_dump histogram payload missing classes/elapsed_ms: " + histJson);
            }

            Object bl = loader.loadAnonymousPlugin(toolkitPaths[2]);
            args = new java.util.LinkedHashMap();
            args.put("action", "invoke");
            out = new java.util.LinkedHashMap();
            if (!bl.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.bytecode Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || out.get("error_code") == null) {
                throw new RuntimeException("java.bytecode missing bytes should return structured error: " + out);
            }
            verifyBytecodeLoaderV11AndCodeExecRunner(loader, bl, toolkitPaths[2]);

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
        if (javaInspectorPath != null) {
            Object ji = loader.loadAnonymousPlugin(javaInspectorPath);
            args = new java.util.LinkedHashMap();
            args.put("action", "probe");
            out = new java.util.LinkedHashMap();
            if (!ji.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.inspector probe Map ABI rejected");
            if (!"1".equals(asStr(out.get("ok")))) {
                throw new RuntimeException("java.inspector probe failed: " + out);
            }
            String probeJson = decodeInspectorGzipJson(out);
            if (probeJson.indexOf("\"capabilities\"") < 0) {
                throw new RuntimeException("java.inspector probe missing capabilities: " + probeJson);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "bogus");
            out = new java.util.LinkedHashMap();
            if (!ji.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.inspector bogus Map ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_action".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("java.inspector invalid action mismatch: " + out);
            }
        }
        if (linuxPrivAuditPath != null) {
            Object lpa = loader.loadAnonymousPlugin(linuxPrivAuditPath);
            args = new java.util.LinkedHashMap();
            args.put("action", "all");
            args.put("probe_k8s_api", "0");
            args.put("probe_imds", "0");
            out = new java.util.LinkedHashMap();
            if (!lpa.equals(new Object[]{"exec", args, out})) throw new RuntimeException("linux.priv_audit Map ABI rejected");
            if (!"1".equals(asStr(out.get("ok")))) {
                throw new RuntimeException("linux.priv_audit audit failed: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "bogus");
            out = new java.util.LinkedHashMap();
            if (!lpa.equals(new Object[]{"exec", args, out})) throw new RuntimeException("linux.priv_audit bogus Map ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_action".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("linux.priv_audit invalid action mismatch: " + out);
            }
            java.io.File privCoreFile = new java.io.File(new java.io.File(linuxPrivAuditPath).getParentFile(), "PrivCorePlugin.class");
            if (privCoreFile.isFile()) {
                Object pc = loader.loadAnonymousPlugin(privCoreFile.getPath());
                args = new java.util.LinkedHashMap();
                args.put("action", "status");
                out = new java.util.LinkedHashMap();
                if (!pc.equals(new Object[]{"exec", args, out})) throw new RuntimeException("priv.core Map ABI rejected");
            }
        }
        System.out.println("Verified fs.manager, cmd.exec, diag.sys_info, net.port_scan, sys.proc_net, net.http_repeater, java.container, java.inspector, linux.priv_audit, db.manager, db.inspector, net.recon, desktop.screenshot and 5 toolkit plugins Map ABI");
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

    private static int countTempBytecodeDirs() {
        String tmp = System.getProperty("java.io.tmpdir", "");
        if (tmp.length() == 0) return 0;
        java.io.File dir = new java.io.File(tmp);
        String[] names = dir.list();
        if (names == null) return 0;
        int n = 0;
        for (int i = 0; i < names.length; i++) {
            if (names[i].startsWith("noone-bytecode-")) n++;
        }
        return n;
    }

    private static byte[] buildMinimalClassBytes(String internalName, int major, String methodName, String returnValue, int padBytes) throws Exception {
        ByteArrayOutputStream b = new ByteArrayOutputStream();
        java.io.DataOutputStream d = new java.io.DataOutputStream(b);
        d.writeInt(0xCAFEBABE);
        d.writeShort(0);
        d.writeShort(major);
        d.writeShort(15); // constant_pool_count (1..14)
        d.writeByte(7); d.writeShort(2); // #1 Class -> #2
        d.writeByte(1); d.writeUTF(internalName); // #2
        d.writeByte(7); d.writeShort(4); // #3 Class -> #4
        d.writeByte(1); d.writeUTF("java/lang/Object"); // #4
        d.writeByte(1); d.writeUTF("Code"); // #5
        d.writeByte(1); d.writeUTF("<init>"); // #6
        d.writeByte(1); d.writeUTF("()V"); // #7
        d.writeByte(10); d.writeShort(3); d.writeShort(9); // #8 Methodref Object.<init>
        d.writeByte(12); d.writeShort(6); d.writeShort(7); // #9 NameAndType <init>:()V
        d.writeByte(1); d.writeUTF(methodName); // #10
        d.writeByte(1); d.writeUTF("()Ljava/lang/String;"); // #11
        d.writeByte(8); d.writeShort(13); // #12 String -> #13
        d.writeByte(1); d.writeUTF(returnValue); // #13
        d.writeByte(1); d.writeUTF("NoOnePad"); // #14

        d.writeShort(0x0021); // ACC_PUBLIC | ACC_SUPER
        d.writeShort(1); // this_class
        d.writeShort(3); // super_class
        d.writeShort(0); // interfaces
        d.writeShort(0); // fields
        d.writeShort(2); // methods

        // <init>()V
        d.writeShort(0x0001); // ACC_PUBLIC
        d.writeShort(6);
        d.writeShort(7);
        d.writeShort(1); // Code attr
        d.writeShort(5); // "Code"
        d.writeInt(17);
        d.writeShort(1); // max_stack
        d.writeShort(1); // max_locals
        d.writeInt(5); // code_length
        d.writeByte(0x2A); // aload_0
        d.writeByte(0xB7); d.writeShort(8); // invokespecial #8
        d.writeByte(0xB1); // return
        d.writeShort(0); // exception_table
        d.writeShort(0); // attrs

        // public String <methodName>()
        d.writeShort(0x0001); // ACC_PUBLIC
        d.writeShort(10);
        d.writeShort(11);
        d.writeShort(1); // Code attr
        d.writeShort(5);
        d.writeInt(15);
        d.writeShort(1); // max_stack
        d.writeShort(1); // max_locals
        d.writeInt(3); // code_length
        d.writeByte(0x12); d.writeByte(12); // ldc #12
        d.writeByte(0xB0); // areturn
        d.writeShort(0); // exception_table
        d.writeShort(0); // attrs

        if (padBytes > 0) {
            d.writeShort(1); // class attrs
            d.writeShort(14); // "NoOnePad"
            d.writeInt(padBytes);
            byte[] zeros = new byte[4096];
            int rem = padBytes;
            while (rem > 0) {
                int step = rem < zeros.length ? rem : zeros.length;
                d.write(zeros, 0, step);
                rem -= step;
            }
        } else {
            d.writeShort(0);
        }
        d.flush();
        return b.toByteArray();
    }

    private static void verifyBytecodeLoaderV11AndCodeExecRunner(PluginHarness loader, Object bl, String bytecodePluginPath) throws Exception {
        int beforeTmp = countTempBytecodeDirs();
        byte[] smallClass = buildMinimalClassBytes("noone/test/MemProbe", 49, "run", "mem-ok", 0);
        Map args = new java.util.LinkedHashMap();
        args.put("class_bytes", smallClass);
        args.put("method", "run");
        args.put("parent_kind", "jdk_only");
        Map out = new java.util.LinkedHashMap();
        if (!bl.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.bytecode v1.1 exec rejected");
        if (!"1".equals(String.valueOf(out.get("ok"))) || !"mem-ok".equals(String.valueOf(out.get("result"))) || !"jdk_only".equals(String.valueOf(out.get("parent_kind")))) {
            throw new RuntimeException("java.bytecode v1.1 jdk_only mismatch: " + out);
        }
        int afterTmp = countTempBytecodeDirs();
        if (afterTmp > beforeTmp) {
            throw new RuntimeException("java.bytecode v1.1 created temp dirs in java.io.tmpdir: before=" + beforeTmp + " after=" + afterTmp);
        }

        // Unsupported future classfile major
        byte[] futureClass = buildMinimalClassBytes("noone/test/FutureClass", 99, "run", "nope", 0);
        args = new java.util.LinkedHashMap();
        args.put("class_bytes", futureClass);
        args.put("method", "run");
        out = new java.util.LinkedHashMap();
        if (!bl.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.bytecode future class ABI rejected");
        if (!"0".equals(String.valueOf(out.get("ok"))) || !"class_version_unsupported".equals(String.valueOf(out.get("error_code")))) {
            throw new RuntimeException("java.bytecode expected class_version_unsupported: " + out);
        }

        // Chunked assembly > 512 KiB
        byte[] largeClass = buildMinimalClassBytes("noone/test/ChunkedProbe", 49, "run", "chunk-ok", 560 * 1024);
        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_begin");
        args.put("total_bytes", String.valueOf(largeClass.length));
        out = new java.util.LinkedHashMap();
        if (!bl.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok")))) {
            throw new RuntimeException("java.bytecode assemble_begin failed: " + out);
        }
        String uploadId = String.valueOf(out.get("upload_id"));
        int chunkSize = 256 * 1024;
        for (int off = 0; off < largeClass.length; off += chunkSize) {
            int end = Math.min(off + chunkSize, largeClass.length);
            byte[] part = slice(largeClass, off, end - off);
            args = new java.util.LinkedHashMap();
            args.put("action", "assemble_append");
            args.put("upload_id", uploadId);
            args.put("chunk", part);
            out = new java.util.LinkedHashMap();
            if (!bl.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok")))) {
                throw new RuntimeException("java.bytecode assemble_append failed at " + off + ": " + out);
            }
        }
        args = new java.util.LinkedHashMap();
        args.put("upload_id", uploadId);
        args.put("method", "run");
        out = new java.util.LinkedHashMap();
        if (!bl.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok"))) || !"chunk-ok".equals(String.valueOf(out.get("result")))) {
            throw new RuntimeException("java.bytecode chunked exec failed: " + out);
        }

        // BytecodeLoaderPlugin 256 KiB chunk cap, empty/invalid Base64 error mapping, and daemon timeout interrupt
        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_begin");
        args.put("total_bytes", "300000");
        args.put("sha256", "not-64-hex");
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out})
            && "0".equals(asStr(out.get("ok")))
            && "invalid_argument".equals(asStr(out.get("error_code"))),
            "java.bytecode assemble_begin invalid sha256 expected invalid_argument: " + out);

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_begin");
        args.put("total_bytes", "300000");
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out}) && "1".equals(asStr(out.get("ok"))),
            "java.bytecode assemble_begin for chunk guard test failed: " + out);
        String guardUplId = asStr(out.get("upload_id"));

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_append");
        args.put("upload_id", guardUplId);
        args.put("chunk", new byte[0]);
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out})
            && "0".equals(asStr(out.get("ok")))
            && "invalid_argument".equals(asStr(out.get("error_code"))),
            "java.bytecode empty chunk expected invalid_argument: " + out);

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_append");
        args.put("upload_id", guardUplId);
        args.put("chunk_b64", "%%%not-base64%%%");
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out})
            && "0".equals(asStr(out.get("ok")))
            && "invalid_argument".equals(asStr(out.get("error_code"))),
            "java.bytecode malformed chunk_b64 expected invalid_argument (not invocation_failed): " + out);

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_append");
        args.put("upload_id", guardUplId);
        args.put("chunk", new byte[262145]);
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out})
            && "0".equals(asStr(out.get("ok")))
            && "payload_too_large".equals(asStr(out.get("error_code"))),
            "java.bytecode >256 KiB chunk expected payload_too_large: " + out);

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_append");
        args.put("upload_id", guardUplId);
        args.put("chunk", new byte[1024]);
        out = new java.util.LinkedHashMap();
        checkPlugin(bl.equals(new Object[]{"exec", args, out})
            && "1".equals(asStr(out.get("ok")))
            && "1024".equals(asStr(out.get("received_bytes"))),
            "java.bytecode session should remain intact after rejected >256 KiB chunk: " + out);

        args = new java.util.LinkedHashMap();
        args.put("action", "assemble_abort");
        args.put("upload_id", guardUplId);
        out = new java.util.LinkedHashMap();
        bl.equals(new Object[]{"exec", args, out});

        Map bcTimeoutSources = new java.util.LinkedHashMap();
        bcTimeoutSources.put("noone/test/SleepyBytecode.java",
            "package noone.test;\n" +
            "public class SleepyBytecode {\n" +
            "    public static String hang() throws Exception {\n" +
            "        try {\n" +
            "            Thread.sleep(30000L);\n" +
            "            return \"slept\";\n" +
            "        } catch (InterruptedException ie) {\n" +
            "            System.setProperty(\"noone.test.bcInterrupted\", \"1\");\n" +
            "            throw ie;\n" +
            "        }\n" +
            "    }\n" +
            "    public static String fast(String v) {\n" +
            "        return \"fast:\" + v;\n" +
            "    }\n" +
            "}\n");
        byte[] sleepyBcBytes = (byte[]) compileJavaSources(bcTimeoutSources).get("noone.test.SleepyBytecode");
        System.getProperties().remove("noone.test.bcInterrupted");
        try {
            long t0 = System.currentTimeMillis();
            args = new java.util.LinkedHashMap();
            args.put("class_bytes", sleepyBcBytes);
            args.put("method", "hang");
            args.put("timeout_ms", "200");
            out = new java.util.LinkedHashMap();
            checkPlugin(bl.equals(new Object[]{"exec", args, out})
                && "0".equals(asStr(out.get("ok")))
                && "execution_timeout".equals(asStr(out.get("error_code")))
                && "1".equals(asStr(out.get("timed_out"))),
                "java.bytecode timeout expected execution_timeout with timed_out=1: " + out);
            long elapsed = System.currentTimeMillis() - t0;
            checkPlugin(elapsed < 4000L, "java.bytecode timeout took too long: " + elapsed + " ms");

            for (int wi = 0; wi < 25 && !"1".equals(System.getProperty("noone.test.bcInterrupted")); wi++) {
                Thread.sleep(20L);
            }
            checkPlugin("1".equals(System.getProperty("noone.test.bcInterrupted")),
                "java.bytecode daemon worker did not receive Thread.interrupt()");
            Object[] hungHolder = new Object[1];
            for (int wi = 0; wi < 25; wi++) {
                bl.equals(new Object[]{"hung_threads", hungHolder});
                if (hungHolder[0] instanceof Number && ((Number) hungHolder[0]).intValue() == 0) break;
                Thread.sleep(20L);
            }
            checkPlugin(hungHolder[0] instanceof Number && ((Number) hungHolder[0]).intValue() == 0,
                "java.bytecode hung_threads did not drain back to 0 after interrupt exit: " + hungHolder[0]);

            args = new java.util.LinkedHashMap();
            args.put("class_bytes", sleepyBcBytes);
            args.put("method", "fast");
            args.put("args", "after-timeout");
            args.put("timeout_ms", "5000");
            out = new java.util.LinkedHashMap();
            checkPlugin(bl.equals(new Object[]{"exec", args, out})
                && "1".equals(asStr(out.get("ok")))
                && "fast:after-timeout".equals(asStr(out.get("result"))),
                "java.bytecode follow-up invocation after timeout failed: " + out);
        } finally {
            System.getProperties().remove("noone.test.bcInterrupted");
        }
        System.out.println("Verified java.bytecode v1.1.0 in-memory defineClass, jdk_only parent, version check, chunked assembly, 256 KiB chunk cap, and daemon timeout");

        // Internal JavaCodeExecRunnerPlugin check (adjacent under dist/codeexec/)
        java.io.File bcFile = new java.io.File(bytecodePluginPath);
        java.io.File runnerFile = new java.io.File(bcFile.getParentFile().getParentFile(), "codeexec/JavaCodeExecRunnerPlugin.class");
        if (runnerFile.isFile()) {
            Object runner = loader.loadAnonymousPlugin(runnerFile.getPath());
            args = new java.util.LinkedHashMap();
            args.put("action", "probe");
            out = new java.util.LinkedHashMap();
            if (!runner.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok"))) || out.get("host_id") == null || out.get("class_major") == null) {
                throw new RuntimeException("JavaCodeExecRunnerPlugin probe failed: " + out);
            }
            byte[] snippetCls = buildMinimalClassBytes("noone/test/SnippetOk", 49, "toString", "snip-ok", 0);
            args = new java.util.LinkedHashMap();
            args.put("action", "run_snippet");
            args.put("main_class", "noone.test.SnippetOk");
            args.put("mode", "class");
            args.put("class_count", "1");
            args.put("class_name_0", "noone.test.SnippetOk");
            args.put("class_bytes_0", snippetCls);
            out = new java.util.LinkedHashMap();
            if (!runner.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok"))) || !"snip-ok".equals(String.valueOf(out.get("result")))) {
                throw new RuntimeException("JavaCodeExecRunnerPlugin run_snippet failed: " + out);
            }
            byte[] noToStringCls = buildMinimalClassBytes("noone/test/SnippetNoTs", 49, "other", "x", 0);
            args = new java.util.LinkedHashMap();
            args.put("action", "run_snippet");
            args.put("main_class", "noone.test.SnippetNoTs");
            args.put("mode", "class");
            args.put("class_count", "1");
            args.put("class_name_0", "noone.test.SnippetNoTs");
            args.put("class_bytes_0", noToStringCls);
            out = new java.util.LinkedHashMap();
            if (!runner.equals(new Object[]{"exec", args, out}) || !"1".equals(String.valueOf(out.get("ok"))) || !String.valueOf(out.get("result")).startsWith("noone.test.SnippetNoTs@")) {
                throw new RuntimeException("JavaCodeExecRunnerPlugin default allow_default_to_string failed: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "run_snippet");
            args.put("main_class", "noone.test.SnippetNoTs");
            args.put("mode", "class");
            args.put("allow_default_to_string", "0");
            args.put("class_count", "1");
            args.put("class_name_0", "noone.test.SnippetNoTs");
            args.put("class_bytes_0", noToStringCls);
            out = new java.util.LinkedHashMap();
            if (!runner.equals(new Object[]{"exec", args, out}) || !"toString_not_overridden".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("JavaCodeExecRunnerPlugin expected toString_not_overridden: " + out);
            }
            System.out.println("Verified JavaCodeExecRunnerPlugin probe, run_snippet, and toString_not_overridden");
        }
        verifyJavaCodeExecPlugins(loader, bytecodePluginPath);
    }

    private static Map hostExec(Object host, Map args) throws Exception {
        Map out = new java.util.LinkedHashMap();
        if (!host.equals(new Object[]{"exec", args, out})) {
            throw new RuntimeException("JavaCodeExecHostPlugin Map ABI rejected for action " + args.get("action"));
        }
        return out;
    }

    private static Map hostLayerExec(Object host, String layerId, byte[] payload, Map layerArgs) throws Exception {
        Map args = new java.util.LinkedHashMap();
        args.put("action", "layer_exec");
        args.put("layer_id", layerId);
        if (payload != null) {
            args.put("layer_payload", payload);
            args.put("layer_sha256", sha256Raw(payload));
        }
        args.put("layer_args", layerArgs);
        return hostExec(host, args);
    }

    private static Map hostToolsBridge(Object host, String action, Map subArgs) throws Exception {
        Map args = new java.util.LinkedHashMap();
        args.put("action", "tools_bridge");
        args.put("sub_action", action);
        args.put("sub_args", subArgs);
        return hostExec(host, args);
    }

    private static String hostAssembleUpload(Object host, String purpose, byte[] data) throws Exception {
        Map args = new java.util.LinkedHashMap();
        args.put("action", "assemble_begin");
        args.put("purpose", purpose);
        args.put("total_bytes", String.valueOf(data.length));
        args.put("sha256", hexBytes(sha256Raw(data)));
        Map out = hostExec(host, args);
        checkPlugin("1".equals(asStr(out.get("ok"))), "host assemble_begin failed: " + out);
        String uploadId = asStr(out.get("upload_id"));
        checkPlugin(uploadId.length() > 0, "host assemble_begin missing upload_id: " + out);
        int chunkSize = 256 * 1024;
        for (int off = 0; off < data.length; off += chunkSize) {
            int end = Math.min(off + chunkSize, data.length);
            Map appendArgs = new java.util.LinkedHashMap();
            appendArgs.put("action", "assemble_append");
            appendArgs.put("upload_id", uploadId);
            appendArgs.put("chunk", slice(data, off, end - off));
            Map appendOut = hostExec(host, appendArgs);
            checkPlugin("1".equals(asStr(appendOut.get("ok"))), "host assemble_append failed at " + off + ": " + appendOut);
        }
        return uploadId;
    }

    private static byte[] sha256Raw(byte[] data) throws Exception {
        java.security.MessageDigest md = java.security.MessageDigest.getInstance("SHA-256");
        return md.digest(data);
    }

    private static byte[] hexDecode(String hex) {
        int n = hex.length() / 2;
        byte[] out = new byte[n];
        for (int i = 0; i < n; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }

    private static String hexBytes(byte[] data) {
        String alpha = "0123456789abcdef";
        StringBuilder sb = new StringBuilder(data.length * 2);
        for (int i = 0; i < data.length; i++) {
            int v = data[i] & 0xff;
            sb.append(alpha.charAt((v >>> 4) & 0xf));
            sb.append(alpha.charAt(v & 0xf));
        }
        return sb.toString();
    }

    private static byte[] buildJarBytes(Map entries, String manifest) throws Exception {
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        java.util.zip.ZipOutputStream zos = new java.util.zip.ZipOutputStream(bos);
        try {
            if (manifest != null) {
                java.util.zip.ZipEntry me = new java.util.zip.ZipEntry("META-INF/MANIFEST.MF");
                zos.putNextEntry(me);
                zos.write(manifest.getBytes("UTF-8"));
                zos.closeEntry();
            }
            for (Iterator it = entries.keySet().iterator(); it.hasNext();) {
                String name = String.valueOf(it.next());
                byte[] data = (byte[]) entries.get(name);
                java.util.zip.ZipEntry ze = new java.util.zip.ZipEntry(name);
                zos.putNextEntry(ze);
                zos.write(data);
                zos.closeEntry();
            }
        } finally {
            zos.close();
        }
        return bos.toByteArray();
    }

    private static Map compileJavaSources(Map sources) throws Exception {
        javax.tools.JavaCompiler compiler = javax.tools.ToolProvider.getSystemJavaCompiler();
        if (compiler == null) {
            throw new RuntimeException("system Java compiler unavailable for harness test classes");
        }
        java.io.File root = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-harness-compile-" + System.nanoTime());
        java.io.File srcDir = new java.io.File(root, "src");
        java.io.File outDir = new java.io.File(root, "out");
        if (!srcDir.mkdirs() || !outDir.mkdirs()) {
            throw new RuntimeException("cannot create harness compile dir: " + root);
        }
        try {
            List sourceFiles = new java.util.ArrayList();
            List expectedClasses = new java.util.ArrayList();
            for (Iterator it = sources.keySet().iterator(); it.hasNext();) {
                String rel = String.valueOf(it.next());
                String sourceText = String.valueOf(sources.get(rel));
                java.io.File srcFile = new java.io.File(srcDir, rel);
                if (srcFile.getParentFile() != null) srcFile.getParentFile().mkdirs();
                java.io.FileOutputStream fos = new java.io.FileOutputStream(srcFile);
                try {
                    fos.write(sourceText.getBytes("UTF-8"));
                } finally {
                    fos.close();
                }
                sourceFiles.add(srcFile);
                expectedClasses.add(rel.substring(0, rel.length() - 5).replace('/', '.'));
            }
            List cmd = new java.util.ArrayList();
            cmd.add("-d");
            cmd.add(outDir.getAbsolutePath());
            cmd.add("-encoding");
            cmd.add("UTF-8");
            for (int i = 0; i < sourceFiles.size(); i++) {
                cmd.add(((java.io.File) sourceFiles.get(i)).getAbsolutePath());
            }
            ByteArrayOutputStream errOut = new ByteArrayOutputStream();
            int rc = compiler.run(null, new ByteArrayOutputStream(), errOut, (String[]) cmd.toArray(new String[cmd.size()]));
            if (rc != 0) {
                throw new RuntimeException("harness Java compilation failed rc=" + rc + ": " + new String(errOut.toByteArray(), "UTF-8"));
            }
            Map compiled = new java.util.LinkedHashMap();
            for (int i = 0; i < expectedClasses.size(); i++) {
                String cn = String.valueOf(expectedClasses.get(i));
                java.io.File cf = new java.io.File(outDir, cn.replace('.', '/') + ".class");
                if (!cf.isFile()) {
                    throw new RuntimeException("compiled harness class missing: " + cn);
                }
                compiled.put(cn, readAllBytes(cf.getAbsolutePath()));
            }
            return compiled;
        } finally {
            deleteTree(root);
        }
    }

    private static String canonicalPath(java.io.File f) {
        try {
            return f.getCanonicalPath();
        } catch (Throwable t) {
            return f.getAbsolutePath();
        }
    }

    private static String normalizeOsName() {
        String s = System.getProperty("os.name", "").toLowerCase();
        if (s.indexOf("mac") >= 0 || s.indexOf("darwin") >= 0 || s.indexOf("os x") >= 0) return "darwin";
        if (s.indexOf("win") >= 0) return "windows";
        if (s.indexOf("linux") >= 0) return "linux";
        return s;
    }

    private static String normalizeArchName() {
        String s = System.getProperty("os.arch", "").toLowerCase();
        if ("amd64".equals(s) || "x86_64".equals(s) || "x64".equals(s)) return "x86_64";
        if ("aarch64".equals(s) || "arm64".equals(s)) return "aarch64";
        if ("x86".equals(s) || "i386".equals(s) || "i486".equals(s) || "i586".equals(s) || "i686".equals(s)) return "x86";
        return s;
    }

    private static String detectBitsValue() {
        String model = System.getProperty("sun.arch.data.model", "").trim();
        if ("32".equals(model) || "64".equals(model)) return model;
        String lower = System.getProperty("os.arch", "").toLowerCase();
        if (lower.indexOf("64") >= 0) return "64";
        return "32";
    }

    private static String jnaPlatformId(String normOs, String normArch) {
        String key = normOs + "/" + normArch;
        if ("linux/x86_64".equals(key)) return "linux-x86-64";
        if ("linux/aarch64".equals(key)) return "linux-aarch64";
        if ("linux/x86".equals(key)) return "linux-x86";
        if ("darwin/aarch64".equals(key)) return "darwin-aarch64";
        if ("darwin/x86_64".equals(key)) return "darwin-x86-64";
        if ("windows/x86_64".equals(key)) return "win32-x86-64";
        if ("windows/x86".equals(key)) return "win32-x86";
        if ("windows/aarch64".equals(key)) return "win32-aarch64";
        return null;
    }

    private static String nativeHelperFilename(String normOs, String normArch) {
        String key = normOs + "/" + normArch;
        if ("darwin/aarch64".equals(key)) return "noone-native-helper-darwin-arm64";
        if ("darwin/x86_64".equals(key)) return "noone-native-helper-darwin-x86_64";
        if ("linux/x86_64".equals(key)) return "noone-native-helper-linux-x86_64";
        if ("linux/aarch64".equals(key)) return "noone-native-helper-linux-aarch64";
        if ("windows/x86_64".equals(key)) return "noone-native-helper-windows-x86_64.exe";
        if ("windows/x86".equals(key)) return "noone-native-helper-windows-x86.exe";
        return null;
    }

    private static Map buildNativeShellcodeArgs(String declaredOs, String declaredArch, String declaredBits, String payloadHex, byte[] helperBytes, String helperSha, java.io.File stagingDir) {
        Map args = new java.util.LinkedHashMap();
        args.put("action", "exec_shellcode");
        args.put("declared_os", declaredOs);
        args.put("declared_arch", declaredArch);
        args.put("declared_bits", declaredBits);
        args.put("payload", hexDecode(payloadHex));
        args.put("helper_bytes", helperBytes);
        args.put("helper_sha256", helperSha);
        args.put("staging_dir", stagingDir.getAbsolutePath());
        args.put("timeout_ms", "10000");
        return args;
    }

    private static final class SentinelClassLoader extends ClassLoader {
        SentinelClassLoader(ClassLoader parent) {
            super(parent);
        }
    }

    private static void verifyJavaCodeExecPlugins(PluginHarness loader, String bytecodePluginPath) throws Exception {
        java.io.File bcFile = new java.io.File(bytecodePluginPath);
        java.io.File distDir = bcFile.getParentFile().getParentFile();
        java.io.File codeExecDir = new java.io.File(distDir, "codeexec");
        java.io.File hostClassFile = new java.io.File(codeExecDir, "JavaCodeExecHostPlugin.class");
        java.io.File jarHostClassFile = new java.io.File(codeExecDir, "JavaCodeExecJarHostPlugin.class");
        if (!hostClassFile.isFile() || !jarHostClassFile.isFile()) {
            throw new RuntimeException("missing Java code exec host classes under " + codeExecDir);
        }
        Object host = loader.loadAnonymousPlugin(hostClassFile.getPath());
        try {
            // Host probe with default args and explicit allowed_roots
            Map probeArgs = new java.util.LinkedHashMap();
            probeArgs.put("action", "probe");
            Map probeOut = hostExec(host, probeArgs);
            checkPlugin("1".equals(asStr(probeOut.get("ok"))), "JavaCodeExecHostPlugin probe failed: " + probeOut);
            String hostId = asStr(probeOut.get("host_id"));
            checkPlugin(hostId.length() > 0, "JavaCodeExecHostPlugin probe missing host_id: " + probeOut);
            String noExec = asStr(probeOut.get("staging_noexec"));
            checkPlugin("0".equals(noExec) || "1".equals(noExec) || "unknown".equals(noExec),
                "JavaCodeExecHostPlugin probe unexpected staging_noexec: " + probeOut);
            int classMajor = 0;
            try {
                classMajor = Integer.parseInt(asStr(probeOut.get("class_major")).trim());
            } catch (Throwable ignored) {
            }
            checkPlugin(classMajor >= 49, "JavaCodeExecHostPlugin probe invalid class_major: " + probeOut);

            java.io.File tempStaging = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-host-probe-" + System.nanoTime());
            if (!tempStaging.mkdirs()) throw new RuntimeException("cannot create host probe staging dir: " + tempStaging);
            try {
                Map probeArgs2 = new java.util.LinkedHashMap();
                probeArgs2.put("action", "probe");
                probeArgs2.put("allowed_roots", tempStaging.getAbsolutePath());
                Map probeOut2 = hostExec(host, probeArgs2);
                checkPlugin("1".equals(asStr(probeOut2.get("ok"))), "JavaCodeExecHostPlugin probe(allowed_roots) failed: " + probeOut2);
                checkPlugin(asStr(probeOut2.get("host_id")).length() > 0, "JavaCodeExecHostPlugin probe(allowed_roots) missing host_id: " + probeOut2);
                String noExec2 = asStr(probeOut2.get("staging_noexec"));
                checkPlugin("0".equals(noExec2) || "1".equals(noExec2) || "unknown".equals(noExec2),
                    "JavaCodeExecHostPlugin probe(allowed_roots) unexpected staging_noexec: " + probeOut2);
                String gotStaging = asStr(probeOut2.get("staging_dir"));
                checkPlugin(canonicalPath(tempStaging).equals(canonicalPath(new java.io.File(gotStaging))),
                    "JavaCodeExecHostPlugin probe(allowed_roots) staging_dir mismatch: got=" + gotStaging + " want=" + tempStaging.getAbsolutePath());
            } finally {
                deleteTree(tempStaging);
            }

            // Chunked upload assembly round-trip
            byte[] uploadData = new byte[4097];
            for (int i = 0; i < uploadData.length; i++) {
                uploadData[i] = (byte) ((i * 31 + 7) & 0xff);
            }
            Map beginArgs = new java.util.LinkedHashMap();
            beginArgs.put("action", "assemble_begin");
            beginArgs.put("purpose", "jar");
            beginArgs.put("total_bytes", String.valueOf(uploadData.length));
            beginArgs.put("sha256", hexBytes(sha256Raw(uploadData)));
            Map beginOut = hostExec(host, beginArgs);
            checkPlugin("1".equals(asStr(beginOut.get("ok"))), "host assemble_begin failed: " + beginOut);
            String uploadId = asStr(beginOut.get("upload_id"));
            checkPlugin(uploadId.length() > 0, "host assemble_begin missing upload_id: " + beginOut);
            int[] cuts = new int[]{0, 1234, 2500, uploadData.length};
            for (int c = 1; c < cuts.length; c++) {
                int off = cuts[c - 1];
                int len = cuts[c] - off;
                Map appendArgs = new java.util.LinkedHashMap();
                appendArgs.put("action", "assemble_append");
                appendArgs.put("upload_id", uploadId);
                appendArgs.put("chunk", slice(uploadData, off, len));
                Map appendOut = hostExec(host, appendArgs);
                checkPlugin("1".equals(asStr(appendOut.get("ok"))), "host assemble_append failed: " + appendOut);
                checkPlugin(String.valueOf(cuts[c]).equals(asStr(appendOut.get("received_bytes"))),
                    "host assemble_append received_bytes mismatch: " + appendOut);
            }
            Object[] uploadHolder = new Object[1];
            checkPlugin(host.equals(new Object[]{"take_upload", uploadId, uploadHolder}), "host take_upload rejected");
            checkPlugin(uploadHolder[0] instanceof byte[] && java.util.Arrays.equals(uploadData, (byte[]) uploadHolder[0]),
                "host take_upload bytes round-trip mismatch");
            System.out.println("Verified JavaCodeExecHostPlugin probe, allowed_roots staging, and chunked upload round-trip");

            // Stage JAR host via layer_exec and verify caching on second call
            byte[] jarHostBytes = readAllBytes(jarHostClassFile.getAbsolutePath());
            Map listLayerArgs = new java.util.LinkedHashMap();
            listLayerArgs.put("action", "list_jars");
            Map firstLayerOut = hostLayerExec(host, "java.code_exec.jar.host", jarHostBytes, listLayerArgs);
            checkPlugin("1".equals(asStr(firstLayerOut.get("ok"))), "JAR host layer_exec first call failed: " + firstLayerOut);
            checkPlugin("0".equals(asStr(firstLayerOut.get("layer_cache_hit"))),
                "JAR host first layer_exec expected layer_cache_hit=0: " + firstLayerOut);
            Map secondLayerOut = hostLayerExec(host, "java.code_exec.jar.host", jarHostBytes, listLayerArgs);
            checkPlugin("1".equals(asStr(secondLayerOut.get("ok"))), "JAR host layer_exec second call failed: " + secondLayerOut);
            checkPlugin("1".equals(asStr(secondLayerOut.get("layer_cache_hit"))),
                "JAR host second layer_exec expected layer_cache_hit=1: " + secondLayerOut);
            System.out.println("Verified JavaCodeExecHostPlugin layer_exec staging and caching");

            // Compile harness test classes for JAR tests
            Map sources = new java.util.LinkedHashMap();
            sources.put("noone/test/JarProbe.java",
                "package noone.test;\n" +
                "public class JarProbe {\n" +
                "    public String run() { return \"jar-ok\"; }\n" +
                "    public static String add(int a, int b) { return String.valueOf(a + b); }\n" +
                "    public static String join(String a, String b) { return a + \":\" + b; }\n" +
                "}\n");
            sources.put("noone/test/MainProbe.java",
                "package noone.test;\n" +
                "public class MainProbe {\n" +
                "    public static void main(String[] args) {\n" +
                "        Thread t = Thread.currentThread();\n" +
                "        System.getProperties().put(\"noone.test.mainTccl\", t.getContextClassLoader());\n" +
                "        System.getProperties().put(\"noone.test.mainThread\", t);\n" +
                "        System.getProperties().put(\"noone.test.mainArgs\", args.length > 0 ? args[0] : \"\");\n" +
                "        System.out.println(\"MainProbe-ran:\" + (args.length > 0 ? args[0] : \"\"));\n" +
                "    }\n" +
                "}\n");
            sources.put("noone/test/ParentProbe.java",
                "package noone.test;\n" +
                "public class ParentProbe {\n" +
                "    public static String greet() { return \"parent-ok\"; }\n" +
                "    public String run() { return \"parent-run\"; }\n" +
                "}\n");
            sources.put("noone/test/ChildProbe.java",
                "package noone.test;\n" +
                "public class ChildProbe {\n" +
                "    public String run() { return \"child-\" + ParentProbe.greet(); }\n" +
                "}\n");
            sources.put("noone/test/ParentUsingBytecode.java",
                "package noone.test;\n" +
                "public class ParentUsingBytecode {\n" +
                "    public static String run() { return \"bc-\" + ParentProbe.greet(); }\n" +
                "}\n");
            sources.put("noone/test/ParentUsingRunner.java",
                "package noone.test;\n" +
                "public class ParentUsingRunner {\n" +
                "    public String toString() { return \"runner-\" + ParentProbe.greet(); }\n" +
                "}\n");
            sources.put("noone/test/StreamProbe.java",
                "package noone.test;\n" +
                "public final class StreamProbe {\n" +
                "    public static String run() {\n" +
                "        System.out.print(\"bytecode-capture-ok\");\n" +
                "        System.out.flush();\n" +
                "        return \"stream-ok\";\n" +
                "    }\n" +
                "}\n");
            Map compiled = compileJavaSources(sources);

            byte[] jarProbeClass = (byte[]) compiled.get("noone.test.JarProbe");
            byte[] mainProbeClass = (byte[]) compiled.get("noone.test.MainProbe");
            Map mainEntries = new java.util.LinkedHashMap();
            mainEntries.put("noone/test/JarProbe.class", jarProbeClass);
            mainEntries.put("noone/test/MainProbe.class", mainProbeClass);
            byte[] mainJarBytes = buildJarBytes(mainEntries, "Manifest-Version: 1.0\r\nMain-Class: noone.test.MainProbe\r\n\r\n");

            // Disk JAR load/unload preserves original file
            java.io.File diskJar = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-harness-disk-" + System.nanoTime() + ".jar");
            java.io.FileOutputStream dfos = new java.io.FileOutputStream(diskJar);
            try {
                dfos.write(mainJarBytes);
            } finally {
                dfos.close();
            }
            try {
                Map loadDiskArgs = new java.util.LinkedHashMap();
                loadDiskArgs.put("action", "load_disk");
                loadDiskArgs.put("path", diskJar.getAbsolutePath());
                loadDiskArgs.put("label", "disk-main");
                Map loadDiskOut = hostLayerExec(host, "java.code_exec.jar.host", null, loadDiskArgs);
                checkPlugin("1".equals(asStr(loadDiskOut.get("ok"))) && "disk".equals(asStr(loadDiskOut.get("mode"))),
                    "JAR host load_disk failed: " + loadDiskOut);
                String diskJarId = asStr(loadDiskOut.get("jar_id"));
                checkPlugin(diskJarId.length() > 0, "JAR host load_disk missing jar_id: " + loadDiskOut);

                // Export classpath JAR chunk while valid
                Map exportArgs = new java.util.LinkedHashMap();
                exportArgs.put("action", "export_classpath_jar");
                exportArgs.put("jar_id", diskJarId);
                exportArgs.put("offset", "0");
                exportArgs.put("max_bytes", "262144");
                Map exportOut = hostLayerExec(host, "java.code_exec.jar.host", null, exportArgs);
                checkPlugin("1".equals(asStr(exportOut.get("ok"))) && "1".equals(asStr(exportOut.get("eof")))
                    && java.util.Arrays.equals(mainJarBytes, (byte[]) exportOut.get("chunk")),
                    "JAR host export_classpath_jar failed: " + exportOut);

                // Tamper disk JAR -> resolve_parent_loader & export_classpath_jar must return jar_digest_mismatch
                java.io.FileOutputStream tfos = new java.io.FileOutputStream(diskJar);
                try {
                    tfos.write(mainJarBytes);
                    tfos.write(new byte[]{1, 2, 3});
                } finally {
                    tfos.close();
                }
                Map tamperExportOut = hostLayerExec(host, "java.code_exec.jar.host", null, exportArgs);
                checkPlugin("0".equals(asStr(tamperExportOut.get("ok"))) && "jar_digest_mismatch".equals(asStr(tamperExportOut.get("error_code"))),
                    "JAR host tampered export_classpath_jar expected jar_digest_mismatch: " + tamperExportOut);
                Object[] badLoader = new Object[1];
                Object[] badErr = new Object[1];
                boolean resolvedTampered = host.equals(new Object[]{"resolve_parent_loader", "jar", diskJarId, badLoader, badErr});
                checkPlugin(!resolvedTampered && badErr[0] != null && String.valueOf(badErr[0]).startsWith("jar_digest_mismatch:"),
                    "Host resolve_parent_loader expected jar_digest_mismatch for tampered disk JAR: " + badErr[0]);

                Map unloadDiskArgs = new java.util.LinkedHashMap();
                unloadDiskArgs.put("action", "unload");
                unloadDiskArgs.put("jar_id", diskJarId);
                unloadDiskArgs.put("force", "0");
                Map unloadDiskOut = hostLayerExec(host, "java.code_exec.jar.host", null, unloadDiskArgs);
                checkPlugin("1".equals(asStr(unloadDiskOut.get("ok"))) && "1".equals(asStr(unloadDiskOut.get("unloaded"))),
                    "JAR host unload disk failed: " + unloadDiskOut);
                checkPlugin(diskJar.isFile() && diskJar.length() == mainJarBytes.length + 3,
                    "JAR host unload disk did not preserve original file");
            } finally {
                diskJar.delete();
            }

            // ZIP-bomb guard: single entry > 4 MiB uncompressed with compression ratio > 100
            ByteArrayOutputStream bombBos = new ByteArrayOutputStream();
            java.util.zip.ZipOutputStream bombZos = new java.util.zip.ZipOutputStream(bombBos);
            try {
                java.util.zip.ZipEntry be = new java.util.zip.ZipEntry("payload.bin");
                bombZos.putNextEntry(be);
                byte[] zeros = new byte[65536];
                for (int i = 0; i < 80; i++) bombZos.write(zeros); // 5 MiB zeros
                bombZos.closeEntry();
            } finally {
                bombZos.close();
            }
            Map bombArgs = new java.util.LinkedHashMap();
            bombArgs.put("action", "load_memory");
            bombArgs.put("jar_bytes", bombBos.toByteArray());
            bombArgs.put("label", "zip-bomb.jar");
            Map bombOut = hostLayerExec(host, "java.code_exec.jar.host", null, bombArgs);
            checkPlugin("0".equals(asStr(bombOut.get("ok")))
                && "zip_bomb_detected".equals(asStr(bombOut.get("error_code"))),
                "JAR host ZIP-bomb expected zip_bomb_detected: " + bombOut);

            // Memory JAR load + list_classes + describe + invoke typed args + run_main TCCL restore
            Map loadMemArgs = new java.util.LinkedHashMap();
            loadMemArgs.put("action", "load_memory");
            loadMemArgs.put("jar_bytes", mainJarBytes);
            loadMemArgs.put("label", "mem-main");
            Map loadMemOut = hostLayerExec(host, "java.code_exec.jar.host", null, loadMemArgs);
            checkPlugin("1".equals(asStr(loadMemOut.get("ok"))) && "memory".equals(asStr(loadMemOut.get("mode"))),
                "JAR host load_memory failed: " + loadMemOut);
            String memJarId = asStr(loadMemOut.get("jar_id"));
            checkPlugin(memJarId.length() > 0, "JAR host load_memory missing jar_id: " + loadMemOut);

            Map listClassesArgs = new java.util.LinkedHashMap();
            listClassesArgs.put("action", "list_classes");
            listClassesArgs.put("jar_id", memJarId);
            listClassesArgs.put("limit", "50");
            listClassesArgs.put("include_resources", "1");
            Map listClassesOut = hostLayerExec(host, "java.code_exec.jar.host", null, listClassesArgs);
            checkPlugin("1".equals(asStr(listClassesOut.get("ok"))), "JAR host list_classes failed: " + listClassesOut);
            List classesList = (List) listClassesOut.get("classes");
            checkPlugin(classesList != null && classesList.contains("noone.test.JarProbe") && classesList.contains("noone.test.MainProbe"),
                "JAR host list_classes missing test classes: " + listClassesOut);

            Map describeArgs = new java.util.LinkedHashMap();
            describeArgs.put("action", "describe");
            describeArgs.put("jar_id", memJarId);
            describeArgs.put("class_name", "noone.test.JarProbe");
            Map describeOut = hostLayerExec(host, "java.code_exec.jar.host", null, describeArgs);
            checkPlugin("1".equals(asStr(describeOut.get("ok"))) && "class".equals(asStr(describeOut.get("kind"))),
                "JAR host describe failed: " + describeOut);
            int describedMajor = Integer.parseInt(asStr(describeOut.get("class_major")).trim());
            checkPlugin(describedMajor >= 49, "JAR host describe unexpected class_major: " + describeOut);
            List describedMethods = (List) describeOut.get("methods");
            boolean sawAddMethod = false;
            if (describedMethods != null) {
                for (int i = 0; i < describedMethods.size(); i++) {
                    if (String.valueOf(describedMethods.get(i)).indexOf("add") >= 0) sawAddMethod = true;
                }
            }
            checkPlugin(sawAddMethod, "JAR host describe missing add method: " + describeOut);

            List typedAddArgs = new java.util.ArrayList();
            typedAddArgs.add("7".getBytes("UTF-8"));
            typedAddArgs.add("5".getBytes("UTF-8"));
            Map invokeAddArgs = new java.util.LinkedHashMap();
            invokeAddArgs.put("action", "invoke");
            invokeAddArgs.put("jar_id", memJarId);
            invokeAddArgs.put("class_name", "noone.test.JarProbe");
            invokeAddArgs.put("method", "add");
            invokeAddArgs.put("invoke_args", typedAddArgs);
            invokeAddArgs.put("timeout_ms", "5000");
            Map invokeAddOut = hostLayerExec(host, "java.code_exec.jar.host", null, invokeAddArgs);
            checkPlugin("1".equals(asStr(invokeAddOut.get("ok"))) && "12".equals(asStr(invokeAddOut.get("result"))),
                "JAR host typed invoke_args (byte[] elements) failed: " + invokeAddOut);

            List typedJoinArgs = new java.util.ArrayList();
            typedJoinArgs.add("left".getBytes("UTF-8"));
            typedJoinArgs.add("right".getBytes("UTF-8"));
            Map invokeJoinArgs = new java.util.LinkedHashMap();
            invokeJoinArgs.put("action", "invoke");
            invokeJoinArgs.put("jar_id", memJarId);
            invokeJoinArgs.put("class_name", "noone.test.JarProbe");
            invokeJoinArgs.put("method", "join");
            invokeJoinArgs.put("invoke_args", typedJoinArgs);
            invokeJoinArgs.put("timeout_ms", "5000");
            Map invokeJoinOut = hostLayerExec(host, "java.code_exec.jar.host", null, invokeJoinArgs);
            checkPlugin("1".equals(asStr(invokeJoinOut.get("ok"))) && "left:right".equals(asStr(invokeJoinOut.get("result"))),
                "JAR host string invoke_args (byte[] elements) failed: " + invokeJoinOut);

            System.getProperties().remove("noone.test.mainTccl");
            System.getProperties().remove("noone.test.mainThread");
            System.getProperties().remove("noone.test.mainArgs");
            ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
            SentinelClassLoader sentinelLoader = new SentinelClassLoader(prevTccl);
            Object capturedMainTccl = null;
            Object capturedMainThread = null;
            Object capturedMainArgs = null;
            try {
                Thread.currentThread().setContextClassLoader(sentinelLoader);
                List mainInvokeArgs = new java.util.ArrayList();
                mainInvokeArgs.add("arg-one".getBytes("UTF-8"));
                Map runMainArgs = new java.util.LinkedHashMap();
                runMainArgs.put("action", "run_main");
                runMainArgs.put("jar_id", memJarId);
                runMainArgs.put("invoke_args", mainInvokeArgs);
                runMainArgs.put("timeout_ms", "5000");
                Map runMainOut = hostLayerExec(host, "java.code_exec.jar.host", null, runMainArgs);
                checkPlugin("1".equals(asStr(runMainOut.get("ok"))), "JAR host run_main failed: " + runMainOut);
                capturedMainTccl = System.getProperties().get("noone.test.mainTccl");
                capturedMainThread = System.getProperties().get("noone.test.mainThread");
                capturedMainArgs = System.getProperties().get("noone.test.mainArgs");
            } finally {
                Thread.currentThread().setContextClassLoader(prevTccl);
                System.getProperties().remove("noone.test.mainTccl");
                System.getProperties().remove("noone.test.mainThread");
                System.getProperties().remove("noone.test.mainArgs");
            }
            checkPlugin(capturedMainTccl instanceof ClassLoader && capturedMainTccl != sentinelLoader && capturedMainTccl != prevTccl,
                "JAR host run_main did not switch TCCL to JAR loader: " + capturedMainTccl);
            checkPlugin(capturedMainThread instanceof Thread, "JAR host run_main missing captured worker thread");
            ClassLoader restoredTccl = ((Thread) capturedMainThread).getContextClassLoader();
            checkPlugin(restoredTccl == sentinelLoader,
                "JAR host run_main did not restore TCCL after return: got=" + restoredTccl + " want=" + sentinelLoader);
            checkPlugin("arg-one".equals(String.valueOf(capturedMainArgs)),
                "JAR host run_main args mismatch: " + capturedMainArgs);
            System.out.println("Verified JavaCodeExecJarHostPlugin memory JAR load, inspect, typed invoke, and run_main TCCL restore");

            // Multi-Release JAR resolution across JDK 8 and JDK 9+
            byte[] mrBase = buildMinimalClassBytes("noone/test/MrProbe", 49, "ver", "v8", 0);
            byte[] mrVersion9 = buildMinimalClassBytes("noone/test/MrProbe", 49, "ver", "v9+", 0);
            Map mrEntries = new java.util.LinkedHashMap();
            mrEntries.put("noone/test/MrProbe.class", mrBase);
            mrEntries.put("META-INF/versions/9/noone/test/MrProbe.class", mrVersion9);
            byte[] mrJarBytes = buildJarBytes(mrEntries, "Manifest-Version: 1.0\r\nMulti-Release: true\r\n\r\n");
            Map mrLoadArgs = new java.util.LinkedHashMap();
            mrLoadArgs.put("action", "load_memory");
            mrLoadArgs.put("jar_bytes", mrJarBytes);
            mrLoadArgs.put("label", "mr-probe");
            Map mrLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, mrLoadArgs);
            checkPlugin("1".equals(asStr(mrLoadOut.get("ok"))) && "1".equals(asStr(mrLoadOut.get("multi_release"))),
                "JAR host Multi-Release load failed: " + mrLoadOut);
            String mrJarId = asStr(mrLoadOut.get("jar_id"));
            Map mrInvokeArgs = new java.util.LinkedHashMap();
            mrInvokeArgs.put("action", "invoke");
            mrInvokeArgs.put("jar_id", mrJarId);
            mrInvokeArgs.put("class_name", "noone.test.MrProbe");
            mrInvokeArgs.put("method", "ver");
            mrInvokeArgs.put("timeout_ms", "5000");
            Map mrInvokeOut = hostLayerExec(host, "java.code_exec.jar.host", null, mrInvokeArgs);
            String expectedMr = classMajor < 53 ? "v8" : "v9+";
            checkPlugin("1".equals(asStr(mrInvokeOut.get("ok"))) && expectedMr.equals(asStr(mrInvokeOut.get("result"))),
                "JAR host Multi-Release expected " + expectedMr + " on class_major=" + classMajor + ": " + mrInvokeOut);
            Map mrUnloadArgs = new java.util.LinkedHashMap();
            mrUnloadArgs.put("action", "unload");
            mrUnloadArgs.put("jar_id", mrJarId);
            mrUnloadArgs.put("force", "0");
            checkPlugin("1".equals(asStr(hostLayerExec(host, "java.code_exec.jar.host", null, mrUnloadArgs).get("ok"))),
                "JAR host Multi-Release unload failed");
            System.out.println("Verified JavaCodeExecJarHostPlugin Multi-Release JAR resolution (" + expectedMr + ")");

            // ZIP-slip rejection
            Map slipEntries = new java.util.LinkedHashMap();
            slipEntries.put("../evil.class", compiled.get("noone.test.JarProbe"));
            byte[] slipJarBytes = buildJarBytes(slipEntries, "Manifest-Version: 1.0\r\n\r\n");
            Map slipLoadArgs = new java.util.LinkedHashMap();
            slipLoadArgs.put("action", "load_memory");
            slipLoadArgs.put("jar_bytes", slipJarBytes);
            slipLoadArgs.put("label", "zip-slip");
            Map slipLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, slipLoadArgs);
            checkPlugin("0".equals(asStr(slipLoadOut.get("ok"))) && "zip_slip_detected".equals(asStr(slipLoadOut.get("error_code"))),
                "JAR host expected zip_slip_detected: " + slipLoadOut);
            System.out.println("Verified JavaCodeExecJarHostPlugin ZIP-slip rejection");

            // Parent JAR dependency chain + host-bound BytecodeLoader/Runner parent_kind=jar
            Map parentEntries = new java.util.LinkedHashMap();
            parentEntries.put("noone/test/ParentProbe.class", compiled.get("noone.test.ParentProbe"));
            byte[] parentJarBytes = buildJarBytes(parentEntries, "Manifest-Version: 1.0\r\n\r\n");
            Map childEntries = new java.util.LinkedHashMap();
            childEntries.put("noone/test/ChildProbe.class", compiled.get("noone.test.ChildProbe"));
            byte[] childJarBytes = buildJarBytes(childEntries, "Manifest-Version: 1.0\r\n\r\n");

            Map parentLoadArgs = new java.util.LinkedHashMap();
            parentLoadArgs.put("action", "load_memory");
            parentLoadArgs.put("jar_bytes", parentJarBytes);
            parentLoadArgs.put("label", "parent-probe");
            Map parentLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, parentLoadArgs);
            checkPlugin("1".equals(asStr(parentLoadOut.get("ok"))), "JAR host parent load failed: " + parentLoadOut);
            String parentJarId = asStr(parentLoadOut.get("jar_id"));
            Map childLoadArgs = new java.util.LinkedHashMap();
            childLoadArgs.put("action", "load_memory");
            childLoadArgs.put("jar_bytes", childJarBytes);
            childLoadArgs.put("label", "child-probe");
            childLoadArgs.put("parent_kind", "jar");
            childLoadArgs.put("parent_jar_id", parentJarId);
            Map childLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, childLoadArgs);
            checkPlugin("1".equals(asStr(childLoadOut.get("ok")))
                && "jar".equals(asStr(childLoadOut.get("parent_kind")))
                && parentJarId.equals(asStr(childLoadOut.get("parent_jar_id"))),
                "JAR host child load with parent jar failed: " + childLoadOut);
            String childJarId = asStr(childLoadOut.get("jar_id"));
            Map childInvokeArgs = new java.util.LinkedHashMap();
            childInvokeArgs.put("action", "invoke");
            childInvokeArgs.put("jar_id", childJarId);
            childInvokeArgs.put("class_name", "noone.test.ChildProbe");
            childInvokeArgs.put("method", "run");
            childInvokeArgs.put("timeout_ms", "5000");
            Map childInvokeOut = hostLayerExec(host, "java.code_exec.jar.host", null, childInvokeArgs);
            checkPlugin("1".equals(asStr(childInvokeOut.get("ok"))) && "child-parent-ok".equals(asStr(childInvokeOut.get("result"))),
                "JAR host child invocation with parent jar failed: " + childInvokeOut);

            byte[] bytecodePluginBytes = readAllBytes(bytecodePluginPath);
            Map bytecodeLayerArgs = new java.util.LinkedHashMap();
            bytecodeLayerArgs.put("action", "invoke");
            bytecodeLayerArgs.put("class_bytes", compiled.get("noone.test.ParentUsingBytecode"));
            bytecodeLayerArgs.put("class_name", "noone.test.ParentUsingBytecode");
            bytecodeLayerArgs.put("method", "run");
            bytecodeLayerArgs.put("parent_kind", "jar");
            bytecodeLayerArgs.put("parent_jar_id", parentJarId);
            Map bytecodeLayerOut = hostLayerExec(host, "java.bytecode", bytecodePluginBytes, bytecodeLayerArgs);
            checkPlugin("1".equals(asStr(bytecodeLayerOut.get("ok")))
                && "bc-parent-ok".equals(asStr(bytecodeLayerOut.get("result")))
                && "jar".equals(asStr(bytecodeLayerOut.get("parent_kind"))),
                "Host-bound BytecodeLoaderPlugin parent_kind=jar failed: " + bytecodeLayerOut);

            java.io.File runnerClassFile = new java.io.File(codeExecDir, "JavaCodeExecRunnerPlugin.class");
            if (!runnerClassFile.isFile()) {
                throw new RuntimeException("missing JavaCodeExecRunnerPlugin.class under " + codeExecDir);
            }
            byte[] runnerPluginBytes = readAllBytes(runnerClassFile.getAbsolutePath());
            Map runnerLayerArgs = new java.util.LinkedHashMap();
            runnerLayerArgs.put("action", "run_snippet");
            runnerLayerArgs.put("main_class", "noone.test.ParentUsingRunner");
            runnerLayerArgs.put("mode", "class");
            runnerLayerArgs.put("class_count", "1");
            runnerLayerArgs.put("class_name_0", "noone.test.ParentUsingRunner");
            runnerLayerArgs.put("class_bytes_0", compiled.get("noone.test.ParentUsingRunner"));
            runnerLayerArgs.put("parent_kind", "jar");
            runnerLayerArgs.put("parent_jar_id", parentJarId);
            runnerLayerArgs.put("timeout_ms", "5000");
            Map runnerLayerOut = hostLayerExec(host, "java.code_exec.snippet.runner", runnerPluginBytes, runnerLayerArgs);
            checkPlugin("1".equals(asStr(runnerLayerOut.get("ok")))
                && "runner-parent-ok".equals(asStr(runnerLayerOut.get("result")))
                && "jar".equals(asStr(runnerLayerOut.get("parent_kind"))),
                "Host-bound JavaCodeExecRunnerPlugin parent_kind=jar failed: " + runnerLayerOut);

            Map unloadParentBlockedArgs = new java.util.LinkedHashMap();
            unloadParentBlockedArgs.put("action", "unload");
            unloadParentBlockedArgs.put("jar_id", parentJarId);
            unloadParentBlockedArgs.put("force", "0");
            Map unloadParentBlockedOut = hostLayerExec(host, "java.code_exec.jar.host", null, unloadParentBlockedArgs);
            checkPlugin("0".equals(asStr(unloadParentBlockedOut.get("ok")))
                && "handle_in_use".equals(asStr(unloadParentBlockedOut.get("error_code"))),
                "JAR host unload parent without force expected handle_in_use: " + unloadParentBlockedOut);
            Map unloadParentForceArgs = new java.util.LinkedHashMap();
            unloadParentForceArgs.put("action", "unload");
            unloadParentForceArgs.put("jar_id", parentJarId);
            unloadParentForceArgs.put("force", "1");
            Map unloadParentForceOut = hostLayerExec(host, "java.code_exec.jar.host", null, unloadParentForceArgs);
            checkPlugin("1".equals(asStr(unloadParentForceOut.get("ok")))
                && "1".equals(asStr(unloadParentForceOut.get("unloaded"))),
                "JAR host unload parent with force failed: " + unloadParentForceOut);
            Map unloadChildArgs = new java.util.LinkedHashMap();
            unloadChildArgs.put("action", "unload");
            unloadChildArgs.put("jar_id", childJarId);
            unloadChildArgs.put("force", "0");
            checkPlugin("1".equals(asStr(hostLayerExec(host, "java.code_exec.jar.host", null, unloadChildArgs).get("ok"))),
                "JAR host unload child failed");
            Map unloadMemArgs = new java.util.LinkedHashMap();
            unloadMemArgs.put("action", "unload");
            unloadMemArgs.put("jar_id", memJarId);
            unloadMemArgs.put("force", "0");
            checkPlugin("1".equals(asStr(hostLayerExec(host, "java.code_exec.jar.host", null, unloadMemArgs).get("ok"))),
                "JAR host unload memory main failed");
            System.out.println("Verified JavaCodeExecJarHostPlugin parent JAR chaining, handle_in_use force unload, and layer classpath binding");

            // JNA adapter checks (Java 6+ / class_major >= 50 and matching slim JNA JAR)
            String normOs = normalizeOsName();
            String normArch = normalizeArchName();
            String bits = detectBitsValue();
            if (classMajor >= 50) {
                String jnaPlatform = jnaPlatformId(normOs, normArch);
                java.io.File jnaJarFile = jnaPlatform == null ? null : new java.io.File(new java.io.File(codeExecDir, "jna"), "jna-" + jnaPlatform + ".jar");
                java.io.File jnaClassFile = new java.io.File(codeExecDir, "JavaCodeExecJnaAdapterPlugin.class");
                if (jnaJarFile == null || !jnaJarFile.isFile() || !jnaClassFile.isFile()) {
                    System.out.println("Skipped JavaCodeExecJnaAdapterPlugin checks: no matching slim JNA JAR for " + normOs + "/" + normArch);
                } else {
                    byte[] jnaClassBytes = readAllBytes(jnaClassFile.getAbsolutePath());
                    byte[] jnaJarBytes = readAllBytes(jnaJarFile.getAbsolutePath());
                    java.io.File jnaStageDir = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-jna-stage-" + System.nanoTime());
                    if (!jnaStageDir.mkdirs()) throw new RuntimeException("cannot create JNA staging dir: " + jnaStageDir);
                    try {
                        Map installArgs = new java.util.LinkedHashMap();
                        installArgs.put("action", "install");
                        installArgs.put("platform_id", jnaPlatform);
                        installArgs.put("staging_dir", jnaStageDir.getAbsolutePath());
                        if (jnaJarBytes.length <= 262144) {
                            installArgs.put("jna_jar_bytes", jnaJarBytes);
                        } else {
                            installArgs.put("upload_id", hostAssembleUpload(host, "jna", jnaJarBytes));
                        }
                        Map installOut = hostLayerExec(host, "java.code_exec.jna.adapter", jnaClassBytes, installArgs);
                        checkPlugin("1".equals(asStr(installOut.get("ok"))) && "1".equals(asStr(installOut.get("installed"))),
                            "JNA adapter install failed: " + installOut);
                        String extractDir = asStr(installOut.get("extract_dir"));
                        checkPlugin(extractDir.length() > 0 && new java.io.File(extractDir).isDirectory(),
                            "JNA adapter install missing extract_dir: " + installOut);

                        String libraryName = "windows".equals(normOs) ? "msvcrt" : "c";
                        Map loadLibArgs = new java.util.LinkedHashMap();
                        loadLibArgs.put("action", "load_library");
                        loadLibArgs.put("library", libraryName);
                        Map loadLibOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, loadLibArgs);
                        checkPlugin("1".equals(asStr(loadLibOut.get("ok"))) && asStr(loadLibOut.get("lib_id")).length() > 0,
                            "JNA adapter load_library failed: " + loadLibOut);
                        String libId = asStr(loadLibOut.get("lib_id"));

                        Map getFnArgs = new java.util.LinkedHashMap();
                        getFnArgs.put("action", "get_function");
                        getFnArgs.put("lib_id", libId);
                        getFnArgs.put("symbol", "strlen");
                        Map getFnOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, getFnArgs);
                        checkPlugin("1".equals(asStr(getFnOut.get("ok"))) && asStr(getFnOut.get("fn_id")).length() > 0,
                            "JNA adapter get_function failed: " + getFnOut);
                        String fnId = asStr(getFnOut.get("fn_id"));

                        List nativeArgs = new java.util.ArrayList();
                        Map strlenArg = new java.util.LinkedHashMap();
                        strlenArg.put("type", "string");
                        strlenArg.put("value", "hello");
                        nativeArgs.add(strlenArg);
                        Map invokeArgs = new java.util.LinkedHashMap();
                        invokeArgs.put("action", "invoke");
                        invokeArgs.put("fn_id", fnId);
                        invokeArgs.put("return_type", "64".equals(bits) ? "int64" : "int32");
                        invokeArgs.put("native_args", nativeArgs);
                        Map invokeOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, invokeArgs);
                        checkPlugin("1".equals(asStr(invokeOut.get("ok"))) && "5".equals(asStr(invokeOut.get("result"))),
                            "JNA adapter strlen invoke failed: " + invokeOut);

                        Map allocArgs = new java.util.LinkedHashMap();
                        allocArgs.put("action", "alloc");
                        allocArgs.put("size", "16");
                        Map allocOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, allocArgs);
                        checkPlugin("1".equals(asStr(allocOut.get("ok"))) && asStr(allocOut.get("mem_id")).length() > 0,
                            "JNA adapter alloc failed: " + allocOut);
                        String memId = asStr(allocOut.get("mem_id"));

                        Map writeMemArgs = new java.util.LinkedHashMap();
                        writeMemArgs.put("action", "write_memory");
                        writeMemArgs.put("mem_id", memId);
                        writeMemArgs.put("hex", "68656c6c6f");
                        Map writeMemOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, writeMemArgs);
                        checkPlugin("1".equals(asStr(writeMemOut.get("ok"))) && "5".equals(asStr(writeMemOut.get("written"))),
                            "JNA adapter write_memory failed: " + writeMemOut);

                        Map readMemArgs = new java.util.LinkedHashMap();
                        readMemArgs.put("action", "read_memory");
                        readMemArgs.put("mem_id", memId);
                        readMemArgs.put("length", "5");
                        Map readMemOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readMemArgs);
                        checkPlugin("1".equals(asStr(readMemOut.get("ok"))) && "68656c6c6f".equals(asStr(readMemOut.get("hex"))),
                            "JNA adapter read_memory failed: " + readMemOut);

                        Map allocStrArgs = new java.util.LinkedHashMap();
                        allocStrArgs.put("action", "alloc_string");
                        allocStrArgs.put("value", "jna-str");
                        Map allocStrOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, allocStrArgs);
                        checkPlugin("1".equals(asStr(allocStrOut.get("ok"))) && asStr(allocStrOut.get("str_id")).length() > 0,
                            "JNA adapter alloc_string failed: " + allocStrOut);
                        String strId = asStr(allocStrOut.get("str_id"));

                        Map readStrArgs = new java.util.LinkedHashMap();
                        readStrArgs.put("action", "read_string");
                        readStrArgs.put("str_id", strId);
                        Map readStrOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readStrArgs);
                        checkPlugin("1".equals(asStr(readStrOut.get("ok"))) && "jna-str".equals(asStr(readStrOut.get("value"))),
                            "JNA adapter read_string failed: " + readStrOut);

                        Map freeArgs = new java.util.LinkedHashMap();
                        freeArgs.put("action", "free");
                        freeArgs.put("mem_id", memId);
                        Map freeOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, freeArgs);
                        checkPlugin("1".equals(asStr(freeOut.get("ok"))) && memId.equals(asStr(freeOut.get("freed"))),
                            "JNA adapter free(mem_id) failed: " + freeOut);
                        Map freeStrArgs = new java.util.LinkedHashMap();
                        freeStrArgs.put("action", "free");
                        freeStrArgs.put("str_id", strId);
                        Map freeStrOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, freeStrArgs);
                        checkPlugin("1".equals(asStr(freeStrOut.get("ok"))), "JNA adapter free(str_id) failed: " + freeStrOut);

                        // JNA already_installed cross-staging_dir guard & upload drain
                        java.io.File jnaOtherDir = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-jna-other-" + System.nanoTime());
                        if (!jnaOtherDir.mkdirs()) throw new RuntimeException("cannot create second JNA staging dir: " + jnaOtherDir);
                        try {
                            String dummyUploadId = hostAssembleUpload(host, "jna", new byte[16]);
                            Map crossInstallArgs = new java.util.LinkedHashMap();
                            crossInstallArgs.put("action", "install");
                            crossInstallArgs.put("upload_id", dummyUploadId);
                            crossInstallArgs.put("staging_dir", jnaOtherDir.getAbsolutePath());
                            Map crossInstallOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, crossInstallArgs);
                            checkPlugin("0".equals(asStr(crossInstallOut.get("ok")))
                                && "handle_in_use".equals(asStr(crossInstallOut.get("error_code")))
                                && crossInstallOut.get("extract_dir") == null,
                                "JNA already_installed cross-staging_dir expected handle_in_use without extract_dir: " + crossInstallOut);
                            Map statusUploadArgs = new java.util.LinkedHashMap();
                            statusUploadArgs.put("action", "assemble_status");
                            statusUploadArgs.put("upload_id", dummyUploadId);
                            Map statusUploadOut = hostExec(host, statusUploadArgs);
                            checkPlugin("0".equals(asStr(statusUploadOut.get("ok")))
                                && "handle_not_found".equals(asStr(statusUploadOut.get("error_code"))),
                                "JNA already_installed did not drain upload_id: " + statusUploadOut);
                        } finally {
                            deleteTree(jnaOtherDir);
                        }

                        // JNA cumulative 64 MiB allocation cap & free recovery
                        List capHandles = new java.util.ArrayList();
                        try {
                            for (int ai = 0; ai < 4; ai++) {
                                Map a16 = new java.util.LinkedHashMap();
                                a16.put("action", "alloc");
                                a16.put("size", "16777216");
                                Map a16Out = hostLayerExec(host, "java.code_exec.jna.adapter", null, a16);
                                checkPlugin("1".equals(asStr(a16Out.get("ok"))) && asStr(a16Out.get("mem_id")).length() > 0,
                                    "JNA 16 MiB alloc #" + ai + " failed: " + a16Out);
                                capHandles.add(asStr(a16Out.get("mem_id")));
                            }
                            Map overCap = new java.util.LinkedHashMap();
                            overCap.put("action", "alloc");
                            overCap.put("size", "1024");
                            Map overCapOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, overCap);
                            checkPlugin("0".equals(asStr(overCapOut.get("ok")))
                                && "allocation_limit_exceeded".equals(asStr(overCapOut.get("error_code"))),
                                "JNA cumulative >64 MiB expected allocation_limit_exceeded: " + overCapOut);
                            Map freeFirst = new java.util.LinkedHashMap();
                            freeFirst.put("action", "free");
                            freeFirst.put("mem_id", String.valueOf(capHandles.remove(0)));
                            checkPlugin("1".equals(asStr(hostLayerExec(host, "java.code_exec.jna.adapter", null, freeFirst).get("ok"))),
                                "JNA free first 16 MiB failed");
                            Map smallAfterFree = new java.util.LinkedHashMap();
                            smallAfterFree.put("action", "alloc");
                            smallAfterFree.put("size", "1024");
                            Map smallAfterFreeOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, smallAfterFree);
                            checkPlugin("1".equals(asStr(smallAfterFreeOut.get("ok"))) && asStr(smallAfterFreeOut.get("mem_id")).length() > 0,
                                "JNA alloc after free failed: " + smallAfterFreeOut);
                            capHandles.add(asStr(smallAfterFreeOut.get("mem_id")));
                        } finally {
                            for (int fi = 0; fi < capHandles.size(); fi++) {
                                Map fOne = new java.util.LinkedHashMap();
                                fOne.put("action", "free");
                                fOne.put("mem_id", String.valueOf(capHandles.get(fi)));
                                hostLayerExec(host, "java.code_exec.jna.adapter", null, fOne);
                            }
                        }

                        // JNA double arg & NTLV-safe String return serialization (floor(3.75) == 3.0 / 0x4008000000000000)
                        String mathLibName = "windows".equals(normOs) ? "msvcrt" : "m";
                        Map mathLibArgs = new java.util.LinkedHashMap();
                        mathLibArgs.put("action", "load_library");
                        mathLibArgs.put("library", mathLibName);
                        Map mathLibOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, mathLibArgs);
                        boolean separateMathLib = false;
                        String mathLibId = libId;
                        if ("1".equals(asStr(mathLibOut.get("ok"))) && asStr(mathLibOut.get("lib_id")).length() > 0) {
                            mathLibId = asStr(mathLibOut.get("lib_id"));
                            separateMathLib = !mathLibId.equals(libId);
                        }
                        try {
                            Map floorFnArgs = new java.util.LinkedHashMap();
                            floorFnArgs.put("action", "get_function");
                            floorFnArgs.put("lib_id", mathLibId);
                            floorFnArgs.put("symbol", "floor");
                            Map floorFnOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, floorFnArgs);
                            checkPlugin("1".equals(asStr(floorFnOut.get("ok"))) && asStr(floorFnOut.get("fn_id")).length() > 0,
                                "JNA get_function(floor) failed: " + floorFnOut);
                            List floorArgs = new java.util.ArrayList();
                            Map dblArg = new java.util.LinkedHashMap();
                            dblArg.put("type", "double");
                            dblArg.put("value", "3.75");
                            floorArgs.add(dblArg);
                            Map floorInvoke = new java.util.LinkedHashMap();
                            floorInvoke.put("action", "invoke");
                            floorInvoke.put("fn_id", asStr(floorFnOut.get("fn_id")));
                            floorInvoke.put("return_type", "double");
                            floorInvoke.put("native_args", floorArgs);
                            Map floorOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, floorInvoke);
                            checkPlugin("1".equals(asStr(floorOut.get("ok")))
                                && floorOut.get("result") instanceof String
                                && asStr(floorOut.get("result")).startsWith("3.0")
                                && "0x4008000000000000".equalsIgnoreCase(asStr(floorOut.get("result_hex"))),
                                "JNA double floor(3.75) mismatch: " + floorOut);
                        } finally {
                            if (separateMathLib) {
                                Map relMath = new java.util.LinkedHashMap();
                                relMath.put("action", "release_library");
                                relMath.put("lib_id", mathLibId);
                                hostLayerExec(host, "java.code_exec.jna.adapter", null, relMath);
                            }
                        }

                        // Host exec_consumer 4-element toolsCtx ABI (positive lease + auto-reclaim, negative abi_mismatch)
                        Map consumerSources = new java.util.LinkedHashMap();
                        consumerSources.put("GoodConsumer.java",
                            "import java.util.LinkedHashMap;\n" +
                            "import java.util.Map;\n" +
                            "public class GoodConsumer {\n" +
                            "  public boolean equals(Object obj) {\n" +
                            "    if (!(obj instanceof Object[])) return false;\n" +
                            "    Object[] arr = (Object[]) obj;\n" +
                            "    if (arr.length != 4 || !\"exec\".equals(arr[0])) return false;\n" +
                            "    Map out = (Map) arr[2];\n" +
                            "    Map toolsCtx = (Map) arr[3];\n" +
                            "    Object bridge = toolsCtx.get(\"bridge\");\n" +
                            "    Map acqArgs = new LinkedHashMap();\n" +
                            "    acqArgs.put(\"tool_id\", \"jna\");\n" +
                            "    acqArgs.put(\"consumer_id\", String.valueOf(toolsCtx.get(\"consumer_id\")));\n" +
                            "    Map acqOut = new LinkedHashMap();\n" +
                            "    if (!bridge.equals(new Object[]{\"tools\", \"acquire\", acqArgs, acqOut})) return false;\n" +
                            "    Map invArgs = new LinkedHashMap();\n" +
                            "    invArgs.put(\"lease_id\", String.valueOf(acqOut.get(\"lease_id\")));\n" +
                            "    invArgs.put(\"tool_action\", \"status\");\n" +
                            "    Map invOut = new LinkedHashMap();\n" +
                            "    if (!bridge.equals(new Object[]{\"tools\", \"invoke\", invArgs, invOut})) return false;\n" +
                            "    out.put(\"ok\", \"1\");\n" +
                            "    out.put(\"lease_used\", String.valueOf(acqOut.get(\"lease_id\")));\n" +
                            "    out.put(\"jna_installed\", String.valueOf(invOut.get(\"installed\")));\n" +
                            "    return true;\n" +
                            "  }\n" +
                            "}\n");
                        consumerSources.put("BadConsumer.java",
                            "public class BadConsumer { public boolean equals(Object obj) { return false; } }\n");
                        Map compiledConsumers = compileJavaSources(consumerSources);
                        Map goodConsumerArgs = new java.util.LinkedHashMap();
                        goodConsumerArgs.put("action", "exec_consumer");
                        goodConsumerArgs.put("consumer_id", "harness.exec.consumer");
                        goodConsumerArgs.put("consumer_payload", (byte[]) compiledConsumers.get("GoodConsumer"));
                        Map goodConsumerOut = hostExec(host, goodConsumerArgs);
                        checkPlugin("1".equals(asStr(goodConsumerOut.get("ok")))
                            && "1".equals(asStr(goodConsumerOut.get("jna_installed")))
                            && asStr(goodConsumerOut.get("lease_used")).length() > 0,
                            "Host exec_consumer 4-element ABI failed: " + goodConsumerOut);
                        Map bridgeAfterConsumer = hostToolsBridge(host, "status", new java.util.LinkedHashMap());
                        checkPlugin("0".equals(asStr(bridgeAfterConsumer.get("active_leases"))),
                            "Host exec_consumer did not auto-reclaim lease in finally: " + bridgeAfterConsumer);

                        Map badConsumerArgs = new java.util.LinkedHashMap();
                        badConsumerArgs.put("action", "exec_consumer");
                        badConsumerArgs.put("consumer_id", "harness.bad.consumer");
                        badConsumerArgs.put("consumer_payload", (byte[]) compiledConsumers.get("BadConsumer"));
                        Map badConsumerOut = hostExec(host, badConsumerArgs);
                        checkPlugin("0".equals(asStr(badConsumerOut.get("ok")))
                            && "abi_mismatch".equals(asStr(badConsumerOut.get("error_code"))),
                            "Host exec_consumer expected abi_mismatch: " + badConsumerOut);

                        // JNA strict integer parsing, uint64 18446744073709551615 round-trip, wide strings, bounded read_string, and bridge allowlist
                        if ("64".equals(bits)) {
                            String strtoullSym = "windows".equals(normOs) ? "_strtoui64" : "strtoull";
                            Map getStrtoullArgs = new java.util.LinkedHashMap();
                            getStrtoullArgs.put("action", "get_function");
                            getStrtoullArgs.put("lib_id", libId);
                            getStrtoullArgs.put("symbol", strtoullSym);
                            Map getStrtoullOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, getStrtoullArgs);
                            checkPlugin("1".equals(asStr(getStrtoullOut.get("ok"))), "JNA get_function(" + strtoullSym + ") failed: " + getStrtoullOut);
                            String strtoullFnId = asStr(getStrtoullOut.get("fn_id"));

                            List u64RetArgs = new java.util.ArrayList();
                            Map a0 = new java.util.LinkedHashMap(); a0.put("type", "string"); a0.put("value", "18446744073709551615");
                            Map a1 = new java.util.LinkedHashMap(); a1.put("type", "pointer"); a1.put("value", "0");
                            Map a2 = new java.util.LinkedHashMap(); a2.put("type", "int32"); a2.put("value", "+10");
                            u64RetArgs.add(a0); u64RetArgs.add(a1); u64RetArgs.add(a2);
                            Map u64RetInv = new java.util.LinkedHashMap();
                            u64RetInv.put("action", "invoke");
                            u64RetInv.put("fn_id", strtoullFnId);
                            u64RetInv.put("return_type", "uint64");
                            u64RetInv.put("native_args", u64RetArgs);
                            Map u64RetOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, u64RetInv);
                            checkPlugin("1".equals(asStr(u64RetOut.get("ok")))
                                && "18446744073709551615".equals(asStr(u64RetOut.get("result")))
                                && "0xffffffffffffffff".equalsIgnoreCase(asStr(u64RetOut.get("result_hex"))),
                                "JNA uint64 max return value mismatch: " + u64RetOut);

                            Map getStrnlenArgs = new java.util.LinkedHashMap();
                            getStrnlenArgs.put("action", "get_function");
                            getStrnlenArgs.put("lib_id", libId);
                            getStrnlenArgs.put("symbol", "strnlen");
                            Map getStrnlenOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, getStrnlenArgs);
                            checkPlugin("1".equals(asStr(getStrnlenOut.get("ok"))), "JNA get_function(strnlen) failed: " + getStrnlenOut);
                            String strnlenFnId = asStr(getStrnlenOut.get("fn_id"));

                            List u64InArgs = new java.util.ArrayList();
                            Map s0 = new java.util.LinkedHashMap(); s0.put("type", "string"); s0.put("value", "hello");
                            Map s1 = new java.util.LinkedHashMap(); s1.put("type", "uint64"); s1.put("value", "18446744073709551615");
                            u64InArgs.add(s0); u64InArgs.add(s1);
                            Map u64InInv = new java.util.LinkedHashMap();
                            u64InInv.put("action", "invoke");
                            u64InInv.put("fn_id", strnlenFnId);
                            u64InInv.put("return_type", "uint64");
                            u64InInv.put("native_args", u64InArgs);
                            Map u64InOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, u64InInv);
                            checkPlugin("1".equals(asStr(u64InOut.get("ok"))) && "5".equals(asStr(u64InOut.get("result"))),
                                "JNA uint64 max input arg (18446744073709551615) failed: " + u64InOut);

                            String[][] badJnaNums = new String[][]{
                                new String[]{"uint64", "18446744073709551616"},
                                new String[]{"uint64", "-1"},
                                new String[]{"uint64", "0x-1"},
                                new String[]{"int8", "128"},
                                new String[]{"double", "not-a-double"},
                                new String[]{"pointer", "0x-1"}
                            };
                            for (int bi = 0; bi < badJnaNums.length; bi++) {
                                List badArgs = new java.util.ArrayList();
                                Map ba0 = new java.util.LinkedHashMap(); ba0.put("type", "string"); ba0.put("value", "x");
                                Map ba1 = new java.util.LinkedHashMap(); ba1.put("type", badJnaNums[bi][0]); ba1.put("value", badJnaNums[bi][1]);
                                badArgs.add(ba0); badArgs.add(ba1);
                                Map badInv = new java.util.LinkedHashMap();
                                badInv.put("action", "invoke");
                                badInv.put("fn_id", strnlenFnId);
                                badInv.put("return_type", "uint64");
                                badInv.put("native_args", badArgs);
                                Map badOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, badInv);
                                checkPlugin("0".equals(asStr(badOut.get("ok")))
                                    && "invalid_argument".equals(asStr(badOut.get("error_code"))),
                                    "JNA expected invalid_argument for " + badJnaNums[bi][0] + "=" + badJnaNums[bi][1] + ": " + badOut);
                            }
                        }

                        // Wide string round-trip (WCHAR_SIZE=4 on Linux/macOS, WCHAR_SIZE=2 on Windows)
                        String wideSample = "宽字符-wide-42";
                        Map allocWideArgs = new java.util.LinkedHashMap();
                        allocWideArgs.put("action", "alloc_string");
                        allocWideArgs.put("wide", "1");
                        allocWideArgs.put("value", wideSample);
                        Map allocWideOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, allocWideArgs);
                        checkPlugin("1".equals(asStr(allocWideOut.get("ok"))) && asStr(allocWideOut.get("str_id")).length() > 0,
                            "JNA alloc_string(wide=true) failed: " + allocWideOut);
                        String wideStrId = asStr(allocWideOut.get("str_id"));
                        try {
                            Map wcslenFnArgs = new java.util.LinkedHashMap();
                            wcslenFnArgs.put("action", "get_function");
                            wcslenFnArgs.put("lib_id", libId);
                            wcslenFnArgs.put("symbol", "wcslen");
                            Map wcslenFnOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, wcslenFnArgs);
                            checkPlugin("1".equals(asStr(wcslenFnOut.get("ok"))), "JNA get_function(wcslen) failed: " + wcslenFnOut);
                            List wcsArgs = new java.util.ArrayList();
                            Map wpArg = new java.util.LinkedHashMap();
                            wpArg.put("type", "pointer");
                            wpArg.put("value", wideStrId);
                            wcsArgs.add(wpArg);
                            Map wcsInv = new java.util.LinkedHashMap();
                            wcsInv.put("action", "invoke");
                            wcsInv.put("fn_id", asStr(wcslenFnOut.get("fn_id")));
                            wcsInv.put("return_type", "64".equals(bits) ? "uint64" : "uint32");
                            wcsInv.put("native_args", wcsArgs);
                            Map wcsOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, wcsInv);
                            checkPlugin("1".equals(asStr(wcsOut.get("ok")))
                                && String.valueOf(wideSample.length()).equals(asStr(wcsOut.get("result"))),
                                "JNA wcslen on wide string mismatch: " + wcsOut);

                            Map readWideArgs = new java.util.LinkedHashMap();
                            readWideArgs.put("action", "read_string");
                            readWideArgs.put("str_id", wideStrId);
                            readWideArgs.put("wide", "1");
                            Map readWideOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readWideArgs);
                            checkPlugin("1".equals(asStr(readWideOut.get("ok")))
                                && wideSample.equals(asStr(readWideOut.get("value")))
                                && "1".equals(asStr(readWideOut.get("terminated"))),
                                "JNA read_string(wide=true) round-trip mismatch: " + readWideOut);
                        } finally {
                            Map freeWide = new java.util.LinkedHashMap();
                            freeWide.put("action", "free");
                            freeWide.put("str_id", wideStrId);
                            hostLayerExec(host, "java.code_exec.jna.adapter", null, freeWide);
                        }

                        // Unterminated (no \0) buffer read_string & 64-bit offset+length overflow checks
                        Map allocUntermArgs = new java.util.LinkedHashMap();
                        allocUntermArgs.put("action", "alloc");
                        allocUntermArgs.put("size", "5");
                        Map allocUntermOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, allocUntermArgs);
                        checkPlugin("1".equals(asStr(allocUntermOut.get("ok"))), "JNA 5-byte alloc failed: " + allocUntermOut);
                        String untermId = asStr(allocUntermOut.get("mem_id"));
                        try {
                            Map writeB64Args = new java.util.LinkedHashMap();
                            writeB64Args.put("action", "write_memory");
                            writeB64Args.put("mem_id", untermId);
                            writeB64Args.put("data_b64", "aGVsbG8=");
                            Map writeB64Out = hostLayerExec(host, "java.code_exec.jna.adapter", null, writeB64Args);
                            checkPlugin("1".equals(asStr(writeB64Out.get("ok"))) && "5".equals(asStr(writeB64Out.get("written"))),
                                "JNA write_memory(data_b64) failed: " + writeB64Out);

                            Map readUntermArgs = new java.util.LinkedHashMap();
                            readUntermArgs.put("action", "read_string");
                            readUntermArgs.put("mem_id", untermId);
                            Map readUntermOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readUntermArgs);
                            checkPlugin("1".equals(asStr(readUntermOut.get("ok")))
                                && "hello".equals(asStr(readUntermOut.get("value")))
                                && "0".equals(asStr(readUntermOut.get("terminated"))),
                                "JNA unterminated read_string over-read or failed: " + readUntermOut);

                            Map readAtEndArgs = new java.util.LinkedHashMap();
                            readAtEndArgs.put("action", "read_string");
                            readAtEndArgs.put("mem_id", untermId);
                            readAtEndArgs.put("offset", "5");
                            Map readAtEndOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readAtEndArgs);
                            checkPlugin("0".equals(asStr(readAtEndOut.get("ok")))
                                && "invalid_argument".equals(asStr(readAtEndOut.get("error_code"))),
                                "JNA read_string at offset==cap expected invalid_argument: " + readAtEndOut);

                            Map readOverflowArgs = new java.util.LinkedHashMap();
                            readOverflowArgs.put("action", "read_memory");
                            readOverflowArgs.put("mem_id", untermId);
                            readOverflowArgs.put("offset", "9223372036854775800");
                            readOverflowArgs.put("length", "16");
                            Map readOverflowOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, readOverflowArgs);
                            checkPlugin("0".equals(asStr(readOverflowOut.get("ok")))
                                && "invalid_argument".equals(asStr(readOverflowOut.get("error_code"))),
                                "JNA read_memory offset+length overflow expected invalid_argument: " + readOverflowOut);

                            Map writeOobArgs = new java.util.LinkedHashMap();
                            writeOobArgs.put("action", "write_memory");
                            writeOobArgs.put("mem_id", untermId);
                            writeOobArgs.put("offset", "4");
                            writeOobArgs.put("hex", "aabb");
                            Map writeOobOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, writeOobArgs);
                            checkPlugin("0".equals(asStr(writeOobOut.get("ok")))
                                && "invalid_argument".equals(asStr(writeOobOut.get("error_code"))),
                                "JNA write_memory OOB expected invalid_argument: " + writeOobOut);
                        } finally {
                            Map freeUnterm = new java.util.LinkedHashMap();
                            freeUnterm.put("action", "free");
                            freeUnterm.put("mem_id", untermId);
                            hostLayerExec(host, "java.code_exec.jna.adapter", null, freeUnterm);
                        }

                        // JNA load_library allowed_roots enforcement (relative .dll/.so/.dylib and outside path)
                        Map relDllArgs = new java.util.LinkedHashMap();
                        relDllArgs.put("action", "load_library");
                        relDllArgs.put("library", "evil.dll");
                        relDllArgs.put("allowed_roots", jnaStageDir.getAbsolutePath());
                        Map relDllOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, relDllArgs);
                        checkPlugin("0".equals(asStr(relDllOut.get("ok")))
                            && "path_not_allowed".equals(asStr(relDllOut.get("error_code"))),
                            "JNA load_library relative .dll under allowed_roots expected path_not_allowed: " + relDllOut);

                        // Tools bridge lifecycle & restricted sub-action allowlist on host
                        Map acquireSubArgs = new java.util.LinkedHashMap();
                        acquireSubArgs.put("tool_id", "jna");
                        acquireSubArgs.put("consumer_id", "harness.consumer");
                        Map acquireOut = hostToolsBridge(host, "acquire", acquireSubArgs);
                        checkPlugin("1".equals(asStr(acquireOut.get("ok"))) && asStr(acquireOut.get("lease_id")).length() > 0,
                            "host tools bridge acquire failed: " + acquireOut);
                        String leaseId = asStr(acquireOut.get("lease_id"));

                        String[] restrictedBridgeActions = new String[]{"install", "uninstall", "exec_in_process_shellcode"};
                        for (int ri = 0; ri < restrictedBridgeActions.length; ri++) {
                            Map blockedBridgeArgs = new java.util.LinkedHashMap();
                            blockedBridgeArgs.put("tool_id", "jna");
                            blockedBridgeArgs.put("lease_id", leaseId);
                            blockedBridgeArgs.put("tool_action", restrictedBridgeActions[ri]);
                            blockedBridgeArgs.put("call_args", new java.util.LinkedHashMap());
                            Map blockedBridgeOut = hostToolsBridge(host, "invoke", blockedBridgeArgs);
                            checkPlugin("0".equals(asStr(blockedBridgeOut.get("ok")))
                                && "invalid_argument".equals(asStr(blockedBridgeOut.get("error_code"))),
                                "host tools bridge expected invalid_argument for restricted action " + restrictedBridgeActions[ri] + ": " + blockedBridgeOut);
                        }

                        Map bridgeCallArgs = new java.util.LinkedHashMap();
                        bridgeCallArgs.put("library", libraryName);
                        Map bridgeInvokeSubArgs = new java.util.LinkedHashMap();
                        bridgeInvokeSubArgs.put("tool_id", "jna");
                        bridgeInvokeSubArgs.put("lease_id", leaseId);
                        bridgeInvokeSubArgs.put("tool_action", "load_library");
                        bridgeInvokeSubArgs.put("call_args", bridgeCallArgs);
                        Map bridgeInvokeOut = hostToolsBridge(host, "invoke", bridgeInvokeSubArgs);
                        checkPlugin("1".equals(asStr(bridgeInvokeOut.get("ok"))) && asStr(bridgeInvokeOut.get("lib_id")).length() > 0,
                            "host tools bridge invoke load_library failed: " + bridgeInvokeOut);

                        Map uninstallArgs = new java.util.LinkedHashMap();
                        uninstallArgs.put("action", "uninstall");
                        Map uninstallBlockedOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, uninstallArgs);
                        checkPlugin("0".equals(asStr(uninstallBlockedOut.get("ok")))
                            && "handle_in_use".equals(asStr(uninstallBlockedOut.get("error_code"))),
                            "JNA adapter uninstall without force expected handle_in_use: " + uninstallBlockedOut);
                        checkPlugin(new java.io.File(extractDir).exists(),
                            "JNA adapter extract_dir disappeared while lease active: " + extractDir);

                        Map releaseSubArgs = new java.util.LinkedHashMap();
                        releaseSubArgs.put("lease_id", leaseId);
                        Map releaseOut = hostToolsBridge(host, "release", releaseSubArgs);
                        checkPlugin("1".equals(asStr(releaseOut.get("ok"))) && "1".equals(asStr(releaseOut.get("released"))),
                            "host tools bridge release failed: " + releaseOut);

                        Map uninstallOut = hostLayerExec(host, "java.code_exec.jna.adapter", null, uninstallArgs);
                        checkPlugin("1".equals(asStr(uninstallOut.get("ok"))) && "1".equals(asStr(uninstallOut.get("uninstalled"))),
                            "JNA adapter uninstall failed: " + uninstallOut);
                        checkPlugin(!new java.io.File(extractDir).exists(),
                            "JNA adapter uninstall did not clean extract_dir: " + extractDir);
                        System.out.println("Verified JavaCodeExecJnaAdapterPlugin install, native strlen, memory/string handles, tools bridge leases, and uninstall cleanup");
                    } finally {
                        deleteTree(jnaStageDir);
                    }
                }
            }

            // Native helper checks (matching binary under dist/native_helper/)
            String helperFilename = nativeHelperFilename(normOs, normArch);
            java.io.File helperFile = helperFilename == null ? null : new java.io.File(new java.io.File(distDir, "native_helper"), helperFilename);
            java.io.File nativeClassFile = new java.io.File(codeExecDir, "JavaCodeExecNativeHelperPlugin.class");
            if (helperFile == null || !helperFile.isFile() || !nativeClassFile.isFile()) {
                System.out.println("Skipped JavaCodeExecNativeHelperPlugin checks: no matching helper for " + normOs + "/" + normArch);
            } else {
                byte[] nativeClassBytes = readAllBytes(nativeClassFile.getAbsolutePath());
                byte[] helperBytes = readAllBytes(helperFile.getAbsolutePath());
                String helperSha = hexBytes(sha256Raw(helperBytes));
                java.io.File helperStageDir = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-native-stage-" + System.nanoTime());
                if (!helperStageDir.mkdirs()) throw new RuntimeException("cannot create native helper staging dir: " + helperStageDir);
                try {
                    Map nativeProbeArgs = new java.util.LinkedHashMap();
                    nativeProbeArgs.put("action", "native_probe");
                    nativeProbeArgs.put("staging_dir", helperStageDir.getAbsolutePath());
                    nativeProbeArgs.put("verify_helper", "1");
                    nativeProbeArgs.put("helper_bytes", helperBytes);
                    nativeProbeArgs.put("helper_sha256", helperSha);
                    Map nativeProbeOut = hostLayerExec(host, "native.loader.helper", nativeClassBytes, nativeProbeArgs);
                    checkPlugin("1".equals(asStr(nativeProbeOut.get("ok"))), "Native helper native_probe failed: " + nativeProbeOut);
                    checkPlugin(asStr(nativeProbeOut.get("stdout")).indexOf("HELPER_OK") >= 0,
                        "Native helper native_probe stdout missing HELPER_OK: " + nativeProbeOut);

                    // Verify inspect_pe_file detects 32-bit and 64-bit PE headers
                    for (int pi = 0; pi < 2; pi++) {
                        boolean is64 = (pi == 1);
                        java.io.File peTmp = new java.io.File(helperStageDir, is64 ? "pe64.bin" : "pe32.bin");
                        byte[] peHdr = new byte[128];
                        peHdr[0] = 'M'; peHdr[1] = 'Z';
                        peHdr[60] = 0x40;
                        peHdr[64] = 'P'; peHdr[65] = 'E'; peHdr[66] = 0; peHdr[67] = 0;
                        peHdr[68] = (byte) (is64 ? 0x64 : 0x4C);
                        peHdr[69] = (byte) (is64 ? 0x86 : 0x01);
                        java.io.FileOutputStream pfos = new java.io.FileOutputStream(peTmp);
                        try { pfos.write(peHdr); } finally { pfos.close(); }
                        Map inspArgs = new java.util.LinkedHashMap();
                        inspArgs.put("action", "inspect_pe_file");
                        inspArgs.put("payload_path", peTmp.getAbsolutePath());
                        Map inspOut = hostLayerExec(host, "native.loader.helper", null, inspArgs);
                        String wantArch = is64 ? "x86_64" : "x86";
                        checkPlugin("1".equals(asStr(inspOut.get("ok"))) && wantArch.equals(asStr(inspOut.get("pe_arch"))),
                            "Native helper inspect_pe_file expected " + wantArch + ": " + inspOut);
                    }

                    String pluginDeclaredOs = normOs;
                    String wrongOs = "darwin".equals(normOs) ? "linux" : ("linux".equals(normOs) ? "windows" : "linux");
                    Map mismatchArgs = buildNativeShellcodeArgs(wrongOs, normArch, bits, "40058052c0035fd6", helperBytes, helperSha, helperStageDir);
                    Map mismatchOut = hostLayerExec(host, "native.loader.helper", null, mismatchArgs);
                    checkPlugin("0".equals(asStr(mismatchOut.get("ok")))
                        && "platform_mismatch".equals(asStr(mismatchOut.get("error_code"))),
                        "Native helper platform mismatch expected platform_mismatch: " + mismatchOut);

                    String return42Hex = null;
                    String crashHex = null;
                    String loopHex = null;
                    if ("aarch64".equals(normArch)) {
                        return42Hex = "40058052c0035fd6";
                        crashHex = "000020d4";
                        loopHex = "00000014";
                    } else if ("x86_64".equals(normArch)) {
                        return42Hex = "b82a000000c3";
                        crashHex = "0f0b";
                        loopHex = "ebfe";
                    }
                    if (return42Hex == null) {
                        System.out.println("Skipped native shellcode execution checks: unsupported host arch " + normArch);
                    } else {
                        Map shellArgs = buildNativeShellcodeArgs(pluginDeclaredOs, normArch, bits, return42Hex, helperBytes, helperSha, helperStageDir);
                        Map shellOut = hostLayerExec(host, "native.loader.helper", null, shellArgs);
                        checkPlugin("1".equals(asStr(shellOut.get("ok")))
                            && "42".equals(asStr(shellOut.get("exit_code")))
                            && "0".equals(asStr(shellOut.get("crashed"))),
                            "Native helper return-42 shellcode failed: " + shellOut);

                        Map crashArgs = buildNativeShellcodeArgs(pluginDeclaredOs, normArch, bits, crashHex, helperBytes, helperSha, helperStageDir);
                        Map crashOut = hostLayerExec(host, "native.loader.helper", null, crashArgs);
                        checkPlugin("1".equals(asStr(crashOut.get("crashed"))),
                            "Native helper crash shellcode expected crashed=1: " + crashOut);

                        Map loopArgs = buildNativeShellcodeArgs(pluginDeclaredOs, normArch, bits, loopHex, helperBytes, helperSha, helperStageDir);
                        loopArgs.put("timeout_ms", "250");
                        long loopT0 = System.currentTimeMillis();
                        Map loopOut = hostLayerExec(host, "native.loader.helper", null, loopArgs);
                        long loopElapsed = System.currentTimeMillis() - loopT0;
                        checkPlugin("0".equals(asStr(loopOut.get("ok")))
                            && "execution_timeout".equals(asStr(loopOut.get("error_code")))
                            && "1".equals(asStr(loopOut.get("timed_out")))
                            && "0".equals(asStr(loopOut.get("crashed")))
                            && loopElapsed < 5000L,
                            "Native helper timeout watchdog/killProcessTree failed: elapsed=" + loopElapsed + " out=" + loopOut);

                        Map aliveArgs = new java.util.LinkedHashMap();
                        aliveArgs.put("action", "probe");
                        Map aliveOut = hostExec(host, aliveArgs);
                        checkPlugin("1".equals(asStr(aliveOut.get("ok"))) && hostId.equals(asStr(aliveOut.get("host_id"))),
                            "Host JVM probe failed after helper crash: " + aliveOut);
                        System.out.println("Verified JavaCodeExecNativeHelperPlugin native_probe, platform mismatch, return-42 shellcode, crash isolation, and JVM liveness");
                    }
                } finally {
                    deleteTree(helperStageDir);
                }
            }

            // Hardening regression suite: host 256 KiB upload cap, forged ZIP header inflate bomb, symlink allowed_roots, and layer_unload
            verifyJavaCodeExecHardeningRegressions(loader, host, codeExecDir, bytecodePluginPath, compiled, mainJarBytes, classMajor, normOs, normArch);
        } finally {
            try {
                host.equals(new Object[]{"close"});
            } catch (Throwable ignored) {
            }
        }
    }

    private static byte[] buildForgedDeflateZip(String entryName, int forgedUncompSize, int actualUncompBytes) throws Exception {
        byte[] rawData = new byte[actualUncompBytes];
        for (int i = 0; i < rawData.length; i++) rawData[i] = (byte) 'A';
        java.util.zip.CRC32 crc = new java.util.zip.CRC32();
        crc.update(rawData);
        long crcVal = crc.getValue();

        java.util.zip.Deflater def = new java.util.zip.Deflater(java.util.zip.Deflater.BEST_COMPRESSION, true);
        ByteArrayOutputStream compBos = new ByteArrayOutputStream();
        try {
            def.setInput(rawData);
            def.finish();
            byte[] buf = new byte[1024];
            while (!def.finished()) {
                int n = def.deflate(buf);
                if (n > 0) compBos.write(buf, 0, n);
            }
        } finally {
            def.end();
        }
        byte[] compBytes = compBos.toByteArray();
        byte[] nameBytes = entryName.getBytes("UTF-8");

        ByteArrayOutputStream body = new ByteArrayOutputStream();
        ByteArrayOutputStream cd = new ByteArrayOutputStream();
        putU32(body, 0x04034b50L);
        putU16(body, 20);
        putU16(body, 0);
        putU16(body, 8);
        putU16(body, 0);
        putU16(body, 0x0021);
        putU32(body, crcVal);
        putU32(body, compBytes.length);
        putU32(body, forgedUncompSize);
        putU16(body, nameBytes.length);
        putU16(body, 0);
        body.write(nameBytes);
        body.write(compBytes);

        putU32(cd, 0x02014b50L);
        putU16(cd, 20);
        putU16(cd, 20);
        putU16(cd, 0);
        putU16(cd, 8);
        putU16(cd, 0);
        putU16(cd, 0x0021);
        putU32(cd, crcVal);
        putU32(cd, compBytes.length);
        putU32(cd, forgedUncompSize);
        putU16(cd, nameBytes.length);
        putU16(cd, 0);
        putU16(cd, 0);
        putU16(cd, 0);
        putU16(cd, 0);
        putU32(cd, 0L);
        putU32(cd, 0L);
        cd.write(nameBytes);

        int cdOff = body.size();
        byte[] cdBytes = cd.toByteArray();
        body.write(cdBytes);
        putU32(body, 0x06054b50L);
        putU16(body, 0);
        putU16(body, 0);
        putU16(body, 1);
        putU16(body, 1);
        putU32(body, cdBytes.length);
        putU32(body, cdOff);
        putU16(body, 0);
        return body.toByteArray();
    }

    private static void verifyJavaCodeExecHardeningRegressions(
            PluginHarness loader,
            Object host,
            java.io.File codeExecDir,
            String bytecodePluginPath,
            Map compiled,
            byte[] mainJarBytes,
            int classMajor,
            String normOs,
            String normArch) throws Exception {
        // 1. Host assemble_begin sha256 validation & assemble_append 256 KiB cap preserving active upload session
        Map badHostBegin = new java.util.LinkedHashMap();
        badHostBegin.put("action", "assemble_begin");
        badHostBegin.put("total_bytes", "300000");
        badHostBegin.put("sha256", "xyz");
        Map badHostBeginOut = hostExec(host, badHostBegin);
        checkPlugin("0".equals(asStr(badHostBeginOut.get("ok")))
            && "invalid_argument".equals(asStr(badHostBeginOut.get("error_code"))),
            "host assemble_begin invalid sha256 expected invalid_argument: " + badHostBeginOut);

        Map okHostBegin = new java.util.LinkedHashMap();
        okHostBegin.put("action", "assemble_begin");
        okHostBegin.put("purpose", "jar");
        okHostBegin.put("total_bytes", "300000");
        Map okHostBeginOut = hostExec(host, okHostBegin);
        checkPlugin("1".equals(asStr(okHostBeginOut.get("ok"))), "host assemble_begin failed: " + okHostBeginOut);
        String hUplId = asStr(okHostBeginOut.get("upload_id"));
        try {
            Map emptyChunkArgs = new java.util.LinkedHashMap();
            emptyChunkArgs.put("action", "assemble_append");
            emptyChunkArgs.put("upload_id", hUplId);
            emptyChunkArgs.put("chunk", new byte[0]);
            Map emptyChunkOut = hostExec(host, emptyChunkArgs);
            checkPlugin("0".equals(asStr(emptyChunkOut.get("ok")))
                && "invalid_argument".equals(asStr(emptyChunkOut.get("error_code"))),
                "host assemble_append empty chunk expected invalid_argument: " + emptyChunkOut);

            Map bigChunkArgs = new java.util.LinkedHashMap();
            bigChunkArgs.put("action", "assemble_append");
            bigChunkArgs.put("upload_id", hUplId);
            bigChunkArgs.put("chunk", new byte[262145]);
            Map bigChunkOut = hostExec(host, bigChunkArgs);
            checkPlugin("0".equals(asStr(bigChunkOut.get("ok")))
                && "payload_too_large".equals(asStr(bigChunkOut.get("error_code"))),
                "host assemble_append >256 KiB chunk expected payload_too_large: " + bigChunkOut);

            Map stArgs = new java.util.LinkedHashMap();
            stArgs.put("action", "assemble_status");
            stArgs.put("upload_id", hUplId);
            Map stOut = hostExec(host, stArgs);
            checkPlugin("1".equals(asStr(stOut.get("ok"))) && "0".equals(asStr(stOut.get("received_bytes"))),
                "host upload session should remain open after oversized chunk rejection: " + stOut);
        } finally {
            Map abArgs = new java.util.LinkedHashMap();
            abArgs.put("action", "assemble_abort");
            abArgs.put("upload_id", hUplId);
            hostExec(host, abArgs);
        }

        // 2. Forged ZIP header inflate bomb interception in both memory and disk modes + module-info filtering
        byte[] forgedBombZip = buildForgedDeflateZip("bomb.txt", 16, 128 * 1024);
        Map loadMemBombArgs = new java.util.LinkedHashMap();
        loadMemBombArgs.put("action", "load_memory");
        loadMemBombArgs.put("jar_bytes", forgedBombZip);
        loadMemBombArgs.put("label", "forged-mem-bomb");
        Map loadMemBombOut = hostLayerExec(host, "java.code_exec.jar.host", null, loadMemBombArgs);
        checkPlugin("1".equals(asStr(loadMemBombOut.get("ok"))), "forged memory JAR load failed: " + loadMemBombOut);
        String memBombJarId = asStr(loadMemBombOut.get("jar_id"));
        try {
            Map descBombArgs = new java.util.LinkedHashMap();
            descBombArgs.put("action", "describe");
            descBombArgs.put("jar_id", memBombJarId);
            descBombArgs.put("resource_name", "bomb.txt");
            Map descBombOut = hostLayerExec(host, "java.code_exec.jar.host", null, descBombArgs);
            checkPlugin("0".equals(asStr(descBombOut.get("ok")))
                && "zip_bomb_detected".equals(asStr(descBombOut.get("error_code"))),
                "forged memory ZIP bomb expected zip_bomb_detected: " + descBombOut);
        } finally {
            Map unl = new java.util.LinkedHashMap();
            unl.put("action", "unload");
            unl.put("jar_id", memBombJarId);
            unl.put("force", "1");
            hostLayerExec(host, "java.code_exec.jar.host", null, unl);
        }

        java.io.File forgedDiskFile = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-forged-bomb-" + System.nanoTime() + ".jar");
        java.io.FileOutputStream fbfos = new java.io.FileOutputStream(forgedDiskFile);
        try {
            fbfos.write(forgedBombZip);
        } finally {
            fbfos.close();
        }
        try {
            Map loadDiskBombArgs = new java.util.LinkedHashMap();
            loadDiskBombArgs.put("action", "load_disk");
            loadDiskBombArgs.put("path", forgedDiskFile.getAbsolutePath());
            loadDiskBombArgs.put("label", "forged-disk-bomb");
            Map loadDiskBombOut = hostLayerExec(host, "java.code_exec.jar.host", null, loadDiskBombArgs);
            checkPlugin("1".equals(asStr(loadDiskBombOut.get("ok"))), "forged disk JAR load failed: " + loadDiskBombOut);
            String diskBombJarId = asStr(loadDiskBombOut.get("jar_id"));
            try {
                Map descDiskBombArgs = new java.util.LinkedHashMap();
                descDiskBombArgs.put("action", "describe");
                descDiskBombArgs.put("jar_id", diskBombJarId);
                descDiskBombArgs.put("resource_name", "bomb.txt");
                Map descDiskBombOut = hostLayerExec(host, "java.code_exec.jar.host", null, descDiskBombArgs);
                checkPlugin("0".equals(asStr(descDiskBombOut.get("ok")))
                    && "zip_bomb_detected".equals(asStr(descDiskBombOut.get("error_code"))),
                    "forged disk ZIP bomb expected zip_bomb_detected: " + descDiskBombOut);
            } finally {
                Map unl = new java.util.LinkedHashMap();
                unl.put("action", "unload");
                unl.put("jar_id", diskBombJarId);
                unl.put("force", "1");
                hostLayerExec(host, "java.code_exec.jar.host", null, unl);
            }
        } finally {
            forgedDiskFile.delete();
        }

        Map filterEntries = new java.util.LinkedHashMap();
        filterEntries.put("noone/test/JarProbe.class", compiled.get("noone.test.JarProbe"));
        filterEntries.put("module-info.class", new byte[]{(byte) 0xCA, (byte) 0xFE, (byte) 0xBA, (byte) 0xBE, 0, 0, 0, 53});
        filterEntries.put("META-INF/versions/9/META-INF/services/demo.Svc", "svc".getBytes("UTF-8"));
        byte[] filterJarBytes = buildJarBytes(filterEntries, "Manifest-Version: 1.0\r\nMulti-Release: true\r\n\r\n");
        Map filterLoadArgs = new java.util.LinkedHashMap();
        filterLoadArgs.put("action", "load_memory");
        filterLoadArgs.put("jar_bytes", filterJarBytes);
        Map filterLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, filterLoadArgs);
        checkPlugin("1".equals(asStr(filterLoadOut.get("ok"))), "filter JAR load failed: " + filterLoadOut);
        String filterJarId = asStr(filterLoadOut.get("jar_id"));
        try {
            Map lcArgs = new java.util.LinkedHashMap();
            lcArgs.put("action", "list_classes");
            lcArgs.put("jar_id", filterJarId);
            lcArgs.put("include_resources", "1");
            Map lcOut = hostLayerExec(host, "java.code_exec.jar.host", null, lcArgs);
            List clsList = (List) lcOut.get("classes");
            List resList = (List) lcOut.get("resources");
            checkPlugin(clsList != null && !clsList.contains("module-info"),
                "buildLogicalIndex did not filter module-info.class: " + lcOut);
            checkPlugin(resList != null && !resList.contains("META-INF/services/demo.Svc")
                && !resList.contains("META-INF/versions/9/META-INF/services/demo.Svc"),
                "buildLogicalIndex did not filter versioned META-INF entry: " + lcOut);
        } finally {
            Map unl = new java.util.LinkedHashMap();
            unl.put("action", "unload");
            unl.put("jar_id", filterJarId);
            unl.put("force", "1");
            hostLayerExec(host, "java.code_exec.jar.host", null, unl);
        }

        // 3. Symlink allowed_roots containment across Host, Runner, JAR Host, JNA Adapter, and Native Helper
        if (java.io.File.separatorChar == '/') {
            java.io.File sandboxBase = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-ar-test-" + System.nanoTime());
            java.io.File allowedDir = new java.io.File(sandboxBase, "allowed");
            java.io.File outsideDir = new java.io.File(sandboxBase, "outside");
            java.io.File outsideSub = new java.io.File(outsideDir, "sub");
            if (!allowedDir.mkdirs() || !outsideSub.mkdirs()) {
                throw new RuntimeException("cannot create allowed_roots test dirs under " + sandboxBase);
            }
            try {
                String canonAllowed = canonicalPath(allowedDir);
                java.io.File outsideJar = new java.io.File(outsideDir, "outside.jar");
                java.io.FileOutputStream ojfos = new java.io.FileOutputStream(outsideJar);
                try { ojfos.write(mainJarBytes); } finally { ojfos.close(); }

                java.io.File outsidePe = new java.io.File(outsideDir, "outside.pe");
                byte[] peHdr = new byte[128];
                peHdr[0] = 'M'; peHdr[1] = 'Z'; peHdr[60] = 0x40;
                peHdr[64] = 'P'; peHdr[65] = 'E'; peHdr[68] = 0x64; peHdr[69] = (byte) 0x86;
                java.io.FileOutputStream opfos = new java.io.FileOutputStream(outsidePe);
                try { opfos.write(peHdr); } finally { opfos.close(); }

                java.io.File symDir = new java.io.File(allowedDir, "link-dir");
                java.io.File symJar = new java.io.File(allowedDir, "link.jar");
                java.io.File symPe = new java.io.File(allowedDir, "link.pe");
                int rc1 = Runtime.getRuntime().exec(new String[]{"ln", "-s", outsideSub.getAbsolutePath(), symDir.getAbsolutePath()}).waitFor();
                int rc2 = Runtime.getRuntime().exec(new String[]{"ln", "-s", outsideJar.getAbsolutePath(), symJar.getAbsolutePath()}).waitFor();
                int rc3 = Runtime.getRuntime().exec(new String[]{"ln", "-s", outsidePe.getAbsolutePath(), symPe.getAbsolutePath()}).waitFor();
                if (rc1 == 0 && rc2 == 0 && rc3 == 0) {
                    Map hpArgs = new java.util.LinkedHashMap();
                    hpArgs.put("action", "probe");
                    hpArgs.put("staging_path", symDir.getAbsolutePath());
                    hpArgs.put("allowed_roots", canonAllowed);
                    Map hpOut = hostExec(host, hpArgs);
                    checkPlugin("0".equals(asStr(hpOut.get("ok"))) && "path_not_allowed".equals(asStr(hpOut.get("error_code"))),
                        "Host probe symlink staging_path escape expected path_not_allowed: " + hpOut);

                    Object runnerObj = new PluginHarness().loadAnonymousPlugin(new java.io.File(codeExecDir, "JavaCodeExecRunnerPlugin.class").getPath());
                    Map rpOut = new java.util.LinkedHashMap();
                    runnerObj.equals(new Object[]{"exec", hpArgs, rpOut});
                    checkPlugin("0".equals(asStr(rpOut.get("ok"))) && "path_not_allowed".equals(asStr(rpOut.get("error_code"))),
                        "Runner probe symlink staging_path escape expected path_not_allowed: " + rpOut);

                    Map ldSymArgs = new java.util.LinkedHashMap();
                    ldSymArgs.put("action", "load_disk");
                    ldSymArgs.put("path", symJar.getAbsolutePath());
                    ldSymArgs.put("allowed_roots", canonAllowed);
                    Map ldSymOut = hostLayerExec(host, "java.code_exec.jar.host", null, ldSymArgs);
                    checkPlugin("0".equals(asStr(ldSymOut.get("ok"))) && "path_not_allowed".equals(asStr(ldSymOut.get("error_code"))),
                        "JAR host load_disk symlink escape expected path_not_allowed: " + ldSymOut);

                    // Admin mounts outsideJar without allowed_roots; restricted call with allowed_roots must be denied
                    Map adminLdArgs = new java.util.LinkedHashMap();
                    adminLdArgs.put("action", "load_disk");
                    adminLdArgs.put("path", outsideJar.getAbsolutePath());
                    Map adminLdOut = hostLayerExec(host, "java.code_exec.jar.host", null, adminLdArgs);
                    checkPlugin("1".equals(asStr(adminLdOut.get("ok"))), "Admin load_disk failed: " + adminLdOut);
                    String adminJarId = asStr(adminLdOut.get("jar_id"));
                    try {
                        String[] restrictedJarActions = new String[]{"list_classes", "describe", "invoke", "export_classpath_jar"};
                        for (int ai = 0; ai < restrictedJarActions.length; ai++) {
                            Map rArgs = new java.util.LinkedHashMap();
                            rArgs.put("action", restrictedJarActions[ai]);
                            rArgs.put("jar_id", adminJarId);
                            rArgs.put("class_name", "noone.test.JarProbe");
                            rArgs.put("allowed_roots", canonAllowed);
                            Map rOut = hostLayerExec(host, "java.code_exec.jar.host", null, rArgs);
                            checkPlugin("0".equals(asStr(rOut.get("ok"))) && "path_not_allowed".equals(asStr(rOut.get("error_code"))),
                                "JAR host " + restrictedJarActions[ai] + " on outside handle expected path_not_allowed: " + rOut);
                        }
                    } finally {
                        Map unl = new java.util.LinkedHashMap();
                        unl.put("action", "unload");
                        unl.put("jar_id", adminJarId);
                        unl.put("force", "1");
                        hostLayerExec(host, "java.code_exec.jar.host", null, unl);
                    }

                    java.io.File jnaClassFile = new java.io.File(codeExecDir, "JavaCodeExecJnaAdapterPlugin.class");
                    if (classMajor >= 50 && jnaClassFile.isFile()) {
                        Map jnaSymInstall = new java.util.LinkedHashMap();
                        jnaSymInstall.put("action", "install");
                        jnaSymInstall.put("jna_jar_bytes", new byte[]{1, 2, 3});
                        jnaSymInstall.put("staging_dir", symDir.getAbsolutePath());
                        jnaSymInstall.put("allowed_roots", canonAllowed);
                        Map jnaSymOut = hostLayerExec(host, "java.code_exec.jna.adapter", readAllBytes(jnaClassFile.getPath()), jnaSymInstall);
                        checkPlugin("0".equals(asStr(jnaSymOut.get("ok"))) && "path_not_allowed".equals(asStr(jnaSymOut.get("error_code"))),
                            "JNA install symlink staging_dir escape expected path_not_allowed: " + jnaSymOut);
                    }

                    java.io.File nativeClassFile = new java.io.File(codeExecDir, "JavaCodeExecNativeHelperPlugin.class");
                    if (nativeClassFile.isFile()) {
                        byte[] nativeBytes = readAllBytes(nativeClassFile.getPath());
                        Map npSymArgs = new java.util.LinkedHashMap();
                        npSymArgs.put("action", "native_probe");
                        npSymArgs.put("staging_dir", symDir.getAbsolutePath());
                        npSymArgs.put("allowed_roots", canonAllowed);
                        Map npSymOut = hostLayerExec(host, "native.loader.helper", nativeBytes, npSymArgs);
                        checkPlugin("0".equals(asStr(npSymOut.get("ok"))) && "path_not_allowed".equals(asStr(npSymOut.get("error_code"))),
                            "Native helper probe symlink staging_dir escape expected path_not_allowed: " + npSymOut);

                        Map peSymArgs = new java.util.LinkedHashMap();
                        peSymArgs.put("action", "inspect_pe_file");
                        peSymArgs.put("payload_path", symPe.getAbsolutePath());
                        peSymArgs.put("allowed_roots", canonAllowed);
                        Map peSymOut = hostLayerExec(host, "native.loader.helper", null, peSymArgs);
                        checkPlugin("0".equals(asStr(peSymOut.get("ok"))) && "path_not_allowed".equals(asStr(peSymOut.get("error_code"))),
                            "Native helper inspect_pe_file symlink escape expected path_not_allowed: " + peSymOut);
                    }
                }
            } finally {
                deleteTree(sandboxBase);
            }
        }

        // 3b. BytecodeLoader host stream capture and transitive parent JAR allowed_roots denial
        byte[] bytecodeLayerBytes = readAllBytes(bytecodePluginPath);
        Map streamCaptureArgs = new java.util.LinkedHashMap();
        streamCaptureArgs.put("action", "invoke");
        streamCaptureArgs.put("class_name", "noone.test.StreamProbe");
        streamCaptureArgs.put("class_bytes", compiled.get("noone.test.StreamProbe"));
        streamCaptureArgs.put("method", "run");
        streamCaptureArgs.put("timeout_ms", "5000");
        Map streamCaptureOut = hostLayerExec(host, "java.bytecode", bytecodeLayerBytes, streamCaptureArgs);
        checkPlugin("1".equals(asStr(streamCaptureOut.get("ok")))
            && "stream-ok".equals(asStr(streamCaptureOut.get("result")))
            && asStr(streamCaptureOut.get("stdout")).indexOf("bytecode-capture-ok") >= 0,
            "BytecodeLoader host stream capture failed: " + streamCaptureOut);

        java.io.File transitiveRoot = new java.io.File(System.getProperty("java.io.tmpdir", "."), "noone-transitive-roots-" + System.nanoTime());
        java.io.File transitiveAllowed = new java.io.File(transitiveRoot, "allowed");
        java.io.File transitiveOutside = new java.io.File(transitiveRoot, "outside");
        if (!transitiveAllowed.mkdirs() || !transitiveOutside.mkdirs()) {
            throw new RuntimeException("cannot create transitive allowed_roots test dirs under " + transitiveRoot);
        }
        java.io.File outsideParentJar = new java.io.File(transitiveOutside, "parent.jar");
        java.io.FileOutputStream outsideParentFos = new java.io.FileOutputStream(outsideParentJar);
        try {
            outsideParentFos.write(mainJarBytes);
        } finally {
            outsideParentFos.close();
        }
        String transitiveParentId = "";
        String transitiveChildId = "";
        try {
            Map transitiveParentLoadArgs = new java.util.LinkedHashMap();
            transitiveParentLoadArgs.put("action", "load_disk");
            transitiveParentLoadArgs.put("path", outsideParentJar.getAbsolutePath());
            transitiveParentLoadArgs.put("label", "transitive-outside-parent");
            Map transitiveParentLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, transitiveParentLoadArgs);
            checkPlugin("1".equals(asStr(transitiveParentLoadOut.get("ok"))),
                "transitive test outside parent disk load failed: " + transitiveParentLoadOut);
            transitiveParentId = asStr(transitiveParentLoadOut.get("jar_id"));

            Map transitiveChildEntries = new java.util.LinkedHashMap();
            transitiveChildEntries.put("noone/test/JarProbe.class", compiled.get("noone.test.JarProbe"));
            byte[] transitiveChildJar = buildJarBytes(transitiveChildEntries, "Manifest-Version: 1.0\r\n\r\n");
            Map transitiveChildLoadArgs = new java.util.LinkedHashMap();
            transitiveChildLoadArgs.put("action", "load_memory");
            transitiveChildLoadArgs.put("jar_bytes", transitiveChildJar);
            transitiveChildLoadArgs.put("label", "transitive-child");
            transitiveChildLoadArgs.put("parent_kind", "jar");
            transitiveChildLoadArgs.put("parent_jar_id", transitiveParentId);
            Map transitiveChildLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, transitiveChildLoadArgs);
            checkPlugin("1".equals(asStr(transitiveChildLoadOut.get("ok"))),
                "transitive test memory child load failed: " + transitiveChildLoadOut);
            transitiveChildId = asStr(transitiveChildLoadOut.get("jar_id"));

            Map transitiveAccessArgs = new java.util.LinkedHashMap();
            transitiveAccessArgs.put("action", "list_classes");
            transitiveAccessArgs.put("jar_id", transitiveChildId);
            transitiveAccessArgs.put("allowed_roots", canonicalPath(transitiveAllowed));
            Map transitiveAccessOut = hostLayerExec(host, "java.code_exec.jar.host", null, transitiveAccessArgs);
            checkPlugin("0".equals(asStr(transitiveAccessOut.get("ok")))
                && "path_not_allowed".equals(asStr(transitiveAccessOut.get("error_code"))),
                "transitive parent JAR allowed_roots expected path_not_allowed: " + transitiveAccessOut);
        } finally {
            if (transitiveChildId.length() > 0) {
                Map transitiveChildUnloadArgs = new java.util.LinkedHashMap();
                transitiveChildUnloadArgs.put("action", "unload");
                transitiveChildUnloadArgs.put("jar_id", transitiveChildId);
                transitiveChildUnloadArgs.put("force", "1");
                hostLayerExec(host, "java.code_exec.jar.host", null, transitiveChildUnloadArgs);
            }
            if (transitiveParentId.length() > 0) {
                Map transitiveParentUnloadArgs = new java.util.LinkedHashMap();
                transitiveParentUnloadArgs.put("action", "unload");
                transitiveParentUnloadArgs.put("jar_id", transitiveParentId);
                transitiveParentUnloadArgs.put("force", "1");
                hostLayerExec(host, "java.code_exec.jar.host", null, transitiveParentUnloadArgs);
            }
            deleteTree(transitiveRoot);
        }

        // 4. Fine-grained layer_unload preserves sibling layers/handles and reports accurate remaining counts
        Map keepLoadArgs = new java.util.LinkedHashMap();
        keepLoadArgs.put("action", "load_memory");
        keepLoadArgs.put("jar_bytes", mainJarBytes);
        keepLoadArgs.put("label", "layer-unload-keep");
        Map keepLoadOut = hostLayerExec(host, "java.code_exec.jar.host", null, keepLoadArgs);
        checkPlugin("1".equals(asStr(keepLoadOut.get("ok"))), "keep JAR load failed: " + keepLoadOut);
        String keepJarId = asStr(keepLoadOut.get("jar_id"));

        byte[] bcLayerBytes = readAllBytes(bytecodePluginPath);
        Map bcStageArgs = new java.util.LinkedHashMap();
        bcStageArgs.put("action", "invoke");
        bcStageArgs.put("class_bytes", buildMinimalClassBytes("noone/test/LayerBc", 49, "run", "layer-bc-ok", 0));
        bcStageArgs.put("method", "run");
        Map bcStageOut = hostLayerExec(host, "java.bytecode", bcLayerBytes, bcStageArgs);
        checkPlugin("1".equals(asStr(bcStageOut.get("ok"))), "host java.bytecode stage failed: " + bcStageOut);

        Map probeHungOut = hostExec(host, probeMap());
        checkPlugin(asStr(probeHungOut.get("hung_exec_threads")).length() > 0,
            "host probe missing hung_exec_threads: " + probeHungOut);

        Map unlBcArgs = new java.util.LinkedHashMap();
        unlBcArgs.put("action", "layer_unload");
        unlBcArgs.put("layer_id", "java.bytecode");
        Map unlBcOut = hostExec(host, unlBcArgs);
        checkPlugin("1".equals(asStr(unlBcOut.get("ok")))
            && "1".equals(asStr(unlBcOut.get("unloaded")))
            && "1".equals(asStr(unlBcOut.get("active_jars")))
            && Integer.parseInt(asStr(unlBcOut.get("remaining_layers"))) >= 1,
            "layer_unload(java.bytecode) unexpected counts: " + unlBcOut);

        Map verifyKeepInvoke = new java.util.LinkedHashMap();
        verifyKeepInvoke.put("action", "invoke");
        verifyKeepInvoke.put("jar_id", keepJarId);
        verifyKeepInvoke.put("class_name", "noone.test.JarProbe");
        verifyKeepInvoke.put("method", "run");
        Map verifyKeepOut = hostLayerExec(host, "java.code_exec.jar.host", null, verifyKeepInvoke);
        checkPlugin("1".equals(asStr(verifyKeepOut.get("ok"))) && "jar-ok".equals(asStr(verifyKeepOut.get("result"))),
            "layer_unload(java.bytecode) broke sibling JAR handle: " + verifyKeepOut);

        String[] remainingLayerIds = new String[]{
            "java.code_exec.snippet.runner",
            "java.code_exec.jna.adapter",
            "native.loader.helper",
            "java.code_exec.jar.host"
        };
        Map lastUnlOut = null;
        for (int li = 0; li < remainingLayerIds.length; li++) {
            Map uArgs = new java.util.LinkedHashMap();
            uArgs.put("action", "layer_unload");
            uArgs.put("layer_id", remainingLayerIds[li]);
            uArgs.put("force", "1");
            lastUnlOut = hostExec(host, uArgs);
            checkPlugin("1".equals(asStr(lastUnlOut.get("ok"))),
                "layer_unload(" + remainingLayerIds[li] + ") failed: " + lastUnlOut);
        }
        checkPlugin("0".equals(asStr(lastUnlOut.get("remaining_layers")))
            && "0".equals(asStr(lastUnlOut.get("active_jars")))
            && "0".equals(asStr(lastUnlOut.get("active_uploads")))
            && "0".equals(asStr(lastUnlOut.get("active_tools"))),
            "final layer_unload expected empty host state: " + lastUnlOut);

        System.gc();
        Map handleProbeOut = hostExec(host, probeMap());
        int baselineHandles = Integer.parseInt(asStr(handleProbeOut.get("active_object_handles")).trim());
        Object liveObject = new Object();
        java.lang.ref.WeakReference liveRef = new java.lang.ref.WeakReference(liveObject);
        Object[] liveMeta = new Object[2];
        checkPlugin(host.equals(new Object[]{"register_object_handle", liveObject, "verify-layer", "java.lang.Object", liveMeta})
            && liveMeta[0] != null,
            "failed to register live object handle for layer_unload check");
        Map handleUnloadArgs = new java.util.LinkedHashMap();
        handleUnloadArgs.put("action", "layer_unload");
        handleUnloadArgs.put("layer_id", "verify.nonexistent.layer");
        Map handleUnloadOut = hostExec(host, handleUnloadArgs);
        checkPlugin("1".equals(asStr(handleUnloadOut.get("ok")))
            && "0".equals(asStr(handleUnloadOut.get("unloaded")))
            && String.valueOf(baselineHandles + 1).equals(asStr(handleUnloadOut.get("active_object_handles")))
            && liveRef.get() == liveObject,
            "layer_unload active_object_handles mismatch: " + handleUnloadOut);
        System.out.println("Verified Java code exec hardening regressions (256 KiB chunk cap, forged ZIP bomb, symlink allowed_roots, stream capture, transitive allowed_roots, object handles, and layer_unload)");
    }

    private static Map probeMap() {
        Map m = new java.util.LinkedHashMap();
        m.put("action", "probe");
        return m;
    }

    private static String md5Hex(byte[] data) throws Exception {
        java.security.MessageDigest md = java.security.MessageDigest.getInstance("MD5");
        if (data != null && data.length > 0) md.update(data);
        byte[] digest = md.digest();
        char[] hex = "0123456789abcdef".toCharArray();
        char[] out = new char[digest.length * 2];
        for (int i = 0; i < digest.length; i++) {
            int v = digest[i] & 0xff;
            out[i * 2] = hex[v >>> 4];
            out[i * 2 + 1] = hex[v & 0x0f];
        }
        return new String(out);
    }

    private static void verifyFsManagerV140(Object fs, java.io.File workRoot, String allowedRoot) throws Exception {
        java.io.File v14Dir = new java.io.File(workRoot, "v14-transfer");
        deleteTree(v14Dir);
        try {
            // 1. Probe with target_dir on missing parent -> exists=0, node_id present
            java.io.File targetDirParent = new java.io.File(v14Dir, "target-stage");
            java.io.File targetFile = new java.io.File(targetDirParent, "payload.bin");
            String uploadId = "v14-target-" + System.nanoTime();
            Map args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", uploadId);
            args.put("path", targetFile.getAbsolutePath());
            args.put("staging_mode", "target_dir");
            args.put("probe", "1");
            args.put("allowed_roots", allowedRoot);
            Map out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager v1.4 probe ABI rejected");
            String nodeId = asStr(out.get("node_id"));
            if (!"1".equals(asStr(out.get("ok"))) || !"0".equals(asStr(out.get("exists"))) || nodeId.length() != 16) {
                throw new RuntimeException("fs.manager v1.4 probe expected ok=1, exists=0, 16-char node_id: " + out);
            }

            // 2. expected_node_id mismatch -> node_mismatch before touching disk
            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", uploadId);
            args.put("path", targetFile.getAbsolutePath());
            args.put("staging_mode", "target_dir");
            args.put("expected_node_id", "0000000000000000".equals(nodeId) ? "ffffffffffffffff" : "0000000000000000");
            args.put("offset", "0");
            args.put("is_last", "0");
            args.put("create_parents", "1");
            args.put("chunk", "hello-".getBytes("UTF-8"));
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager node_mismatch ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"node_mismatch".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("fs.manager expected node_mismatch: " + out);
            }
            if (targetDirParent.exists()) {
                throw new RuntimeException("fs.manager node_mismatch touched disk before failing");
            }

            // 3. chunk_md5 & chunk_len corruption check -> chunk_corrupted before touching disk
            byte[] part1 = "hello-v14-".getBytes("UTF-8");
            byte[] part2 = "transfer-world".getBytes("UTF-8");
            String part1Md5 = md5Hex(part1);
            String part2Md5 = md5Hex(part2);

            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", uploadId);
            args.put("path", targetFile.getAbsolutePath());
            args.put("staging_mode", "target_dir");
            args.put("expected_node_id", nodeId);
            args.put("offset", "0");
            args.put("is_last", "0");
            args.put("create_parents", "1");
            args.put("chunk", part1);
            args.put("chunk_len", String.valueOf(part1.length));
            args.put("chunk_md5", "deadbeefdeadbeefdeadbeefdeadbeef");
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager chunk_md5 mismatch ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"chunk_corrupted".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("fs.manager expected chunk_corrupted on bad chunk_md5: " + out);
            }
            if (targetDirParent.exists()) {
                throw new RuntimeException("fs.manager chunk_corrupted touched disk before failing");
            }

            // 4. Valid chunk 0 with staging_mode=target_dir + chunk_len + chunk_md5
            args.put("chunk_md5", part1Md5);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager chunk 0 ABI rejected");
            if (!"1".equals(asStr(out.get("ok")))
                    || !"0".equals(asStr(out.get("finished")))
                    || !String.valueOf(part1.length).equals(asStr(out.get("received_bytes")))
                    || !nodeId.equals(asStr(out.get("node_id")))) {
                throw new RuntimeException("fs.manager target_dir chunk 0 failed: " + out);
            }
            java.io.File partFile = new java.io.File(targetDirParent, ".upl-" + uploadId + ".part");
            if (!partFile.isFile() || partFile.length() != part1.length) {
                throw new RuntimeException("fs.manager target_dir part file missing or wrong size: " + partFile);
            }

            // 5. Bad chunk_len on chunk 1 -> chunk_corrupted, part file unchanged
            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", uploadId);
            args.put("path", targetFile.getAbsolutePath());
            args.put("staging_mode", "target_dir");
            args.put("expected_node_id", nodeId);
            args.put("offset", String.valueOf(part1.length));
            args.put("is_last", "1");
            args.put("chunk", part2);
            args.put("chunk_len", String.valueOf(part2.length + 1));
            args.put("chunk_md5", part2Md5);
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager chunk_len mismatch ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"chunk_corrupted".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("fs.manager expected chunk_corrupted on bad chunk_len: " + out);
            }
            if (partFile.length() != part1.length) {
                throw new RuntimeException("fs.manager chunk_len mismatch mutated part file");
            }

            // 6. Commit chunk 1 with mtime preservation
            long targetMtime = 1700001234L;
            args.put("chunk_len", String.valueOf(part2.length));
            args.put("mtime", String.valueOf(targetMtime));
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager commit ABI rejected");
            if (!"1".equals(asStr(out.get("ok")))
                    || !"1".equals(asStr(out.get("finished")))
                    || !nodeId.equals(asStr(out.get("node_id")))
                    || !String.valueOf(targetMtime).equals(asStr(out.get("mtime")))) {
                throw new RuntimeException("fs.manager target_dir commit with mtime failed: " + out);
            }
            if (partFile.exists()) {
                throw new RuntimeException("fs.manager target_dir part file left behind after commit");
            }
            String expectedContent = "hello-v14-transfer-world";
            if (!expectedContent.equals(new String(readAllBytes(targetFile.getAbsolutePath()), "UTF-8"))) {
                throw new RuntimeException("fs.manager target_dir committed content mismatch");
            }
            if (targetFile.lastModified() / 1000L != targetMtime) {
                throw new RuntimeException("fs.manager target_dir mtime not preserved: " + (targetFile.lastModified() / 1000L));
            }

            // 7. Download with with_chunk_md5=1 and verify chunk_len + chunk_md5
            args = new java.util.LinkedHashMap();
            args.put("action", "download");
            args.put("path", targetFile.getAbsolutePath());
            args.put("offset", "0");
            args.put("chunk_size", "10");
            args.put("with_chunk_md5", "1");
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager download with_chunk_md5 ABI rejected");
            byte[] dlChunk = (byte[]) out.get("chunk");
            if (!"1".equals(asStr(out.get("ok")))
                    || dlChunk == null
                    || dlChunk.length != 10
                    || !"10".equals(asStr(out.get("chunk_len")))
                    || !md5Hex(dlChunk).equals(asStr(out.get("chunk_md5")))) {
                throw new RuntimeException("fs.manager download with_chunk_md5 mismatch: " + out);
            }

            // 8. staging_mode=custom_dir traversal rejection & staging_mode=in_place roundtrip + abort_unlink
            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", "v14-custom-trav");
            args.put("path", targetFile.getAbsolutePath());
            args.put("staging_mode", "custom_dir");
            args.put("staging_dir", v14Dir.getAbsolutePath() + "/../escape");
            args.put("probe", "1");
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager custom_dir traversal ABI rejected");
            if (!"0".equals(asStr(out.get("ok"))) || !"invalid_argument".equals(asStr(out.get("error_code")))) {
                throw new RuntimeException("fs.manager custom_dir traversal expected invalid_argument: " + out);
            }

            java.io.File inPlaceFile = new java.io.File(v14Dir, "in-place.bin");
            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", "v14-inplace");
            args.put("path", inPlaceFile.getAbsolutePath());
            args.put("staging_mode", "in_place");
            args.put("offset", "0");
            args.put("is_last", "0");
            args.put("create_parents", "1");
            args.put("chunk", part1);
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager in_place chunk 0 ABI rejected");
            if (!"1".equals(asStr(out.get("ok"))) || !inPlaceFile.isFile() || inPlaceFile.length() != part1.length) {
                throw new RuntimeException("fs.manager in_place chunk 0 failed: " + out);
            }
            args = new java.util.LinkedHashMap();
            args.put("action", "upload");
            args.put("upload_id", "v14-inplace");
            args.put("path", inPlaceFile.getAbsolutePath());
            args.put("staging_mode", "in_place");
            args.put("abort", "1");
            args.put("abort_unlink", "1");
            args.put("allowed_roots", allowedRoot);
            out = new java.util.LinkedHashMap();
            if (!fs.equals(new Object[]{"exec", args, out})) throw new RuntimeException("fs.manager in_place abort ABI rejected");
            if (!"1".equals(asStr(out.get("ok"))) || !"1".equals(asStr(out.get("aborted"))) || !nodeId.equals(asStr(out.get("node_id"))) || inPlaceFile.exists()) {
                throw new RuntimeException("fs.manager in_place abort_unlink failed: " + out);
            }
        } finally {
            deleteTree(v14Dir);
        }
    }
}
