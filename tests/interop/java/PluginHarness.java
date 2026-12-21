import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.util.Hashtable;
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

    private static byte[] pack(byte[] enc, byte[] mac, byte[] endpoint, byte[] magic, byte[] plain) throws Exception {
        byte[] wire = new byte[72 + plain.length];
        wire[0] = magic[0]; wire[1] = magic[1]; wire[2] = 0x20;
        System.arraycopy(endpoint, 0, wire, 4, 16);
        long now = System.currentTimeMillis() / 1000L;
        wire[20] = (byte) (now >>> 24); wire[21] = (byte) (now >>> 16); wire[22] = (byte) (now >>> 8); wire[23] = (byte) now;
        for (int i = 24; i < 32; i++) wire[i] = (byte) (i * 7 + ++requestSequence);
        wire[32] = 1;
        wire[52] = (byte) (plain.length >>> 24); wire[53] = (byte) (plain.length >>> 16); wire[54] = (byte) (plain.length >>> 8); wire[55] = (byte) plain.length;
        byte[] nonce = new byte[12]; System.arraycopy(wire, 20, nonce, 0, 12);
        byte[] encrypted = NoOneConnector.chacha20Xor(enc, 1, nonce, plain);
        System.arraycopy(encrypted, 0, wire, 56, encrypted.length);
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

    private static byte[] decrypt(byte[] enc, byte[] wire) {
        byte[] nonce = new byte[12]; System.arraycopy(wire, 20, nonce, 0, 12);
        byte[] encrypted = new byte[wire.length - 72]; System.arraycopy(wire, 56, encrypted, 0, encrypted.length);
        return NoOneConnector.chacha20Xor(enc, 1, nonce, encrypted);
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
        java.lang.reflect.Field c2eEnc = cls.getDeclaredField("c2eEncKey");
        java.lang.reflect.Field e2cEnc = cls.getDeclaredField("e2cEncKey");
        java.lang.reflect.Field c2eMac = cls.getDeclaredField("c2eMacKey");
        java.lang.reflect.Field endpoint = cls.getDeclaredField("endpointId");
        java.lang.reflect.Field magic = cls.getDeclaredField("magic");
        c2eEnc.setAccessible(true);
        e2cEnc.setAccessible(true);
        c2eMac.setAccessible(true);
        endpoint.setAccessible(true);
        magic.setAccessible(true);
        byte[] wire = pack((byte[]) c2eEnc.get(connector), (byte[]) c2eMac.get(connector), (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), plain);
        byte[][] holder = new byte[1][];
        if (!connector.equals((Object) new Object[]{"frame", wire, holder, new Integer(0)})) throw new RuntimeException("plugin_exec rejected");
        byte[] responsePlain = decrypt((byte[]) e2cEnc.get(connector), holder[0]);
        Map response = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{responsePlain});
        if (!"ok".equals(response.get("status")) || !(response.get("data") instanceof Map)) throw new RuntimeException("dynamic plugin load/exec failed: " + response);
        Map result = (Map) response.get("data");
        if (!java.util.Arrays.equals(new byte[]{0, 1, 2, (byte) 255}, (byte[]) result.get("echo_msg"))) throw new RuntimeException("plugin argument mismatch");
        Map listCall = new java.util.LinkedHashMap();
        listCall.put("op", "plugin_list");
        byte[] listPlain = (byte[]) encode.invoke(null, new Object[]{listCall});
        byte[] listWire = pack((byte[]) c2eEnc.get(connector), (byte[]) c2eMac.get(connector), (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), listPlain);
        listWire[24] ^= (byte) 0x5A;
        byte[] listCipher = NoOneConnector.chacha20Xor((byte[]) c2eEnc.get(connector), 1, slice(listWire, 20, 12), listPlain);
        System.arraycopy(listCipher, 0, listWire, 56, listCipher.length);
        byte[] listTag = NoOneConnector.hmacSha256((byte[]) c2eMac.get(connector), slice(listWire, 0, listWire.length - 16));
        System.arraycopy(listTag, 0, listWire, listWire.length - 16, 16);
        if (!connector.equals((Object) new Object[]{"frame", listWire, holder, new Integer(0)})) throw new RuntimeException("plugin_list rejected");
        Map listResp = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt((byte[]) e2cEnc.get(connector), holder[0])});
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
        byte[] cachedFalseWire = pack((byte[]) c2eEnc.get(connector), (byte[]) c2eMac.get(connector), (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), cachedFalsePlain);
        if (!connector.equals((Object) new Object[]{"frame", cachedFalseWire, holder, new Integer(0)})) throw new RuntimeException("cached plugin_exec with cache=false rejected");
        Map cachedFalseResp = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt((byte[]) e2cEnc.get(connector), holder[0])});
        if (!"ok".equals(cachedFalseResp.get("status"))
                || !Boolean.TRUE.equals(cachedFalseResp.get("cache_hit"))
                || !(cachedFalseResp.get("data") instanceof Map)
                || !java.util.Arrays.equals(new byte[]{0, 1, 2, (byte) 255}, (byte[]) ((Map) cachedFalseResp.get("data")).get("echo_msg"))) {
            throw new RuntimeException("cached plugin_exec with cache=false failed: " + cachedFalseResp);
        }
        System.out.println("Verified dynamic single-class plugin loading and nested plugin NTLV ABI");
        Map invalidCall = new java.util.LinkedHashMap();
        invalidCall.put("op", "invalid.test");
        byte[] invalidWire = pack((byte[]) c2eEnc.get(connector), (byte[]) c2eMac.get(connector), (byte[]) endpoint.get(connector), (byte[]) magic.get(connector),
                (byte[]) encode.invoke(null, new Object[]{invalidCall}));
        if (!connector.equals((Object) new Object[]{"frame", invalidWire, holder, new Integer(0)})) throw new RuntimeException("error response rejected");
        if ((holder[0][3] & NoOneConnector.FLAG_RESPONSE) == 0 || (holder[0][3] & NoOneConnector.FLAG_ERROR) == 0) {
            throw new RuntimeException("error response flags missing");
        }
        Map error = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt((byte[]) e2cEnc.get(connector), holder[0])});
        if (!"error".equals(error.get("status")) || !"unknown_op".equals(error.get("error_code"))) throw new RuntimeException("unexpected error response: " + error);
        System.out.println("Verified encrypted error response direction and error flags");
        String[] methods = new String[]{"sys.env_probe", "fs.stat_read", "log.tail"};
        for (int i = 0; i < methods.length; i++) {
            Map call = new java.util.LinkedHashMap();
            call.put("op", "api.call");
            call.put("method", methods[i]);
            Map apiArgs = new java.util.LinkedHashMap();
            if (i > 0) {
                apiArgs.put("path", args[1]);
                apiArgs.put("length", new Integer(37));
            }
            call.put("args", apiArgs);
            byte[] callPlain = (byte[]) encode.invoke(null, new Object[]{call});
            for (int n = 24; n < 32; n++) callPlain[callPlain.length - 1] ^= (byte) i;
            byte[] callWire = pack((byte[]) c2eEnc.get(connector), (byte[]) c2eMac.get(connector), (byte[]) endpoint.get(connector), (byte[]) magic.get(connector), callPlain);
            callWire[24] ^= (byte) (i + 1);
            // Repack with a new deterministic nonce for each request.
            java.lang.reflect.Field rng = cls.getDeclaredField("rng");
            rng.setAccessible(true);
            byte[] nonce = new byte[8];
            ((java.security.SecureRandom) rng.get(connector)).nextBytes(nonce);
            long now = System.currentTimeMillis() / 1000L;
            callWire[20] = (byte) (now >>> 24); callWire[21] = (byte) (now >>> 16); callWire[22] = (byte) (now >>> 8); callWire[23] = (byte) now;
            System.arraycopy(nonce, 0, callWire, 24, 8);
            byte[] cipher = NoOneConnector.chacha20Xor((byte[]) c2eEnc.get(connector), 1, slice(callWire, 20, 12), callPlain);
            System.arraycopy(cipher, 0, callWire, 56, cipher.length);
            byte[] tag = NoOneConnector.hmacSha256((byte[]) c2eMac.get(connector), slice(callWire, 0, callWire.length - 16));
            System.arraycopy(tag, 0, callWire, callWire.length - 16, 16);
            if (!connector.equals((Object) new Object[]{"frame", callWire, holder, new Integer(0)})) throw new RuntimeException(methods[i] + " rejected");
            Map apiResponse = (Map) cls.getMethod("decodeMap", new Class[]{byte[].class}).invoke(null, new Object[]{decrypt((byte[]) e2cEnc.get(connector), holder[0])});
            if (!"ok".equals(apiResponse.get("status")) || !(apiResponse.get("data") instanceof Map)) throw new RuntimeException(methods[i] + " failed: " + apiResponse);
        }
        System.out.println("Verified all three declarative APIs through encrypted requests");
        if (args.length >= 6) {
            String portScanPath = args.length >= 7 ? args[6] : null;
            String procNetPath = args.length >= 8 ? args[7] : null;
            String httpRepPath = args.length >= 9 ? args[8] : null;
            String javaContainerPath = args.length >= 10 ? args[9] : null;
            String[] toolkitPaths = args.length >= 15
                ? new String[]{args[10], args[11], args[12], args[13], args[14]}
                : null;
            String dbManagerPath = args.length >= 16 ? args[15] : null;
            String dbInspectorPath = args.length >= 17 ? args[16] : null;
            verifyOfficialPluginMapAbi(args[2], args[3], args[4], args[5], portScanPath, procNetPath, httpRepPath, javaContainerPath, toolkitPaths, dbManagerPath, dbInspectorPath);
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

    private static void verifyOfficialPluginMapAbi(String fsPath, String cmdPath, String diagPath, String tempPath, String portScanPath, String procNetPath, String httpRepPath, String javaContainerPath, String[] toolkitPaths, String dbManagerPath, String dbInspectorPath) throws Exception {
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
            new java.io.File(zipOut).delete();

            java.net.ServerSocket epSrv = new java.net.ServerSocket(0, 5, java.net.InetAddress.getByName("127.0.0.1"));
            try {
                Object ep = loader.loadAnonymousPlugin(toolkitPaths[1]);
                args = new java.util.LinkedHashMap();
                args.put("protocol", "tcp");
                args.put("host", "127.0.0.1");
                args.put("port", String.valueOf(epSrv.getLocalPort()));
                args.put("timeout_ms", "1500");
                out = new java.util.LinkedHashMap();
                if (!ep.equals(new Object[]{"exec", args, out})) throw new RuntimeException("net.egress_probe Map ABI rejected");
                if (!"1".equals(String.valueOf(out.get("ok"))) || !"1".equals(String.valueOf(out.get("reachable")))) {
                    throw new RuntimeException("net.egress_probe TCP check failed: " + out);
                }
            } finally {
                epSrv.close();
            }

            Object md = loader.loadAnonymousPlugin(toolkitPaths[2]);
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

            Object bl = loader.loadAnonymousPlugin(toolkitPaths[3]);
            args = new java.util.LinkedHashMap();
            args.put("action", "invoke");
            out = new java.util.LinkedHashMap();
            if (!bl.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.bytecode Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || out.get("error_code") == null) {
                throw new RuntimeException("java.bytecode missing bytes should return structured error: " + out);
            }

            Object sk = loader.loadAnonymousPlugin(toolkitPaths[4]);
            args = new java.util.LinkedHashMap();
            args.put("action", "show");
            out = new java.util.LinkedHashMap();
            if (!sk.equals(new Object[]{"exec", args, out})) throw new RuntimeException("java.shiro_key Map ABI rejected");
            if (!"0".equals(String.valueOf(out.get("ok"))) || !"shiro_not_detected".equals(String.valueOf(out.get("error_code")))) {
                throw new RuntimeException("java.shiro_key standalone JVM expected shiro_not_detected: " + out);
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
        System.out.println("Verified fs.manager, cmd.exec, diag.sys_info, net.port_scan, sys.proc_net, net.http_repeater, java.container, db.manager, db.inspector and 5 toolkit plugins Map ABI");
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
