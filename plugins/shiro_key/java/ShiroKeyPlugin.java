import java.lang.reflect.AccessibleObject;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * NoOne Apache Shiro rememberMe cipher key plugin for Java 5+ (single top-level class).
 *
 * Uses reflection only: there is no compile-time or runtime Shiro dependency.
 * The plugin inspects the live Shiro SecurityManager and RememberMeManager in the
 * current JVM and can replace both cipher keys in memory.
 *
 * exec args:
 *   action  - "show" (default) or "set"
 *   key     - new key for "set", hex (even length, preferred) or standard Base64
 *   new_key - alias for key
 *
 * Results are written as String values into out. Errors are reported as
 * ok=0, error_code, error_message (capped at 2000 characters).
 */
public final class ShiroKeyPlugin {

    private static final String[] SHIRO_CLASS_NAMES = new String[]{
        "org.apache.shiro.SecurityUtils",
        "org.apache.shiro.mgt.SecurityManager",
        "org.apache.shiro.mgt.DefaultSecurityManager",
        "org.apache.shiro.web.mgt.DefaultWebSecurityManager",
        "org.apache.shiro.mgt.AbstractRememberMeManager",
        "org.apache.shiro.web.mgt.CookieRememberMeManager"
    };

    private static final Class[] NO_PARAM_TYPES = new Class[0];
    private static final Object[] NO_ARGS = new Object[0];
    private static final int MAX_ERROR_MESSAGE = 2000;
    private static final char[] HEX_CHARS = "0123456789abcdef".toCharArray();
    private static final char[] B64_CHARS =
        "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
    private static final String NOTES =
        "Reflection-only inspection of cipher keys held by this JVM's live Shiro RememberMeManager"
        + " across thread context, plugin, system and active ThreadGroup classloaders (max 32);"
        + " external configuration files and Spring contexts are not scanned.";

    /**
     * NoOne plugin ABI. equals is the dispatch method, not a value comparison.
     */
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String command = (String) ctx[0];
        if ("close".equals(command)) return true;
        if (!"exec".equals(command) || ctx.length < 3) return false;
        if (!(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        Map args = (Map) ctx[1];
        Map out = (Map) ctx[2];
        try {
            runExec(args, out);
        } catch (Throwable t) {
            try {
                setErr(out, "shiro_inspection_failed", describeThrowable(t));
            } catch (Throwable ignored) {
                // The output map itself is unusable; the ABI call is still handled.
            }
        }
        return true;
    }

    private static void runExec(Map args, Map out) throws Throwable {
        String action = argStr(args, "action", "show").trim().toLowerCase(Locale.ENGLISH);
        if ("show".equals(action)) {
            handleShow(out);
            return;
        }
        if ("set".equals(action)) {
            String rawKey = argStr(args, "key", "");
            if (rawKey.trim().length() == 0) {
                rawKey = argStr(args, "new_key", "");
            }
            Object[] parsed = parseKeyInput(rawKey);
            if (parsed[0] == null) {
                setErr(out, "invalid_argument", (String) parsed[1]);
                return;
            }
            handleSet(out, (byte[]) parsed[0]);
            return;
        }
        setErr(out, "invalid_action", "unsupported action '" + action + "'; allowed actions are show and set");
    }

    // ==================== Shiro discovery ====================

    private static List candidateClassLoaders() {
        List list = new ArrayList(8);
        IdentityHashMap seen = new IdentityHashMap();
        try {
            addCandidateLoader(list, seen, Thread.currentThread().getContextClassLoader());
        } catch (Throwable ignored) {
        }
        try {
            addCandidateLoader(list, seen, ShiroKeyPlugin.class.getClassLoader());
        } catch (Throwable ignored) {
        }
        try {
            addCandidateLoader(list, seen, ClassLoader.getSystemClassLoader());
        } catch (Throwable ignored) {
        }
        try {
            ThreadGroup group = Thread.currentThread().getThreadGroup();
            while (group != null && group.getParent() != null) {
                group = group.getParent();
            }
            if (group != null) {
                Thread[] threads = new Thread[Math.min(512, Math.max(32, group.activeCount() * 2 + 16))];
                int count = group.enumerate(threads, true);
                for (int i = 0; i < count && list.size() < 32; i++) {
                    Thread t = threads[i];
                    if (t == null) continue;
                    try {
                        addCandidateLoader(list, seen, t.getContextClassLoader());
                    } catch (Throwable ignored) {
                    }
                }
            }
        } catch (Throwable ignored) {
        }
        return list;
    }

    private static void addCandidateLoader(List list, IdentityHashMap seen, ClassLoader loader) {
        if (loader == null || list.size() >= 32 || seen.containsKey(loader)) return;
        seen.put(loader, Boolean.TRUE);
        list.add(loader);
    }

    /**
     * Probes all known Shiro classes on each candidate loader with initialization
     * disabled. Returns { ClassLoader, SecurityUtils Class } for the first loader
     * that can load SecurityUtils, or null when Shiro is absent.
     */
    private static Object[] findSecurityUtils() {
        List loaders = candidateClassLoaders();
        for (int i = 0; i < loaders.size(); i++) {
            ClassLoader loader = (ClassLoader) loaders.get(i);
            Class secUtils = loadClassQuiet(loader, SHIRO_CLASS_NAMES[0]);
            for (int j = 1; j < SHIRO_CLASS_NAMES.length; j++) {
                loadClassQuiet(loader, SHIRO_CLASS_NAMES[j]);
            }
            if (secUtils != null) {
                return new Object[]{loader, secUtils};
            }
        }
        return null;
    }

    private static Class loadClassQuiet(ClassLoader loader, String name) {
        try {
            return Class.forName(name, false, loader);
        } catch (Throwable ignored) {
            return null;
        }
    }

    /**
     * Resolves the live SecurityManager and RememberMeManager. Writes the
     * appropriate error and returns null when they cannot be resolved.
     * Returns { SecurityManager, RememberMeManager } on success.
     */
    private static Object[] resolveRememberMeManager(Map out) throws Throwable {
        Object[] shiro = findSecurityUtils();
        if (shiro == null) {
            setErr(out, "shiro_not_detected",
                "Apache Shiro SecurityUtils was not found on the thread context, plugin, or system classloader");
            return null;
        }
        Class securityUtilsClass = (Class) shiro[1];
        Object securityManager = null;
        Throwable smFailure = null;

        Method smGetter = null;
        try {
            smGetter = findMethodInHierarchy(securityUtilsClass, "getSecurityManager", NO_PARAM_TYPES, true);
        } catch (Throwable t) {
            smFailure = unwrapThrowable(t);
        }
        if (smGetter != null && Modifier.isStatic(smGetter.getModifiers())) {
            try {
                securityManager = smGetter.invoke(null, NO_ARGS);
            } catch (Throwable t) {
                smFailure = unwrapThrowable(t);
            }
        }

        if (securityManager == null) {
            Field smField = null;
            try {
                smField = securityUtilsClass.getDeclaredField("securityManager");
            } catch (NoSuchFieldException ignored) {
                smField = null;
            }
            if (smField != null) {
                try {
                    makeAccessible(smField);
                    securityManager = smField.get(null);
                } catch (Throwable t) {
                    if (smFailure == null) smFailure = unwrapThrowable(t);
                }
            }
        }

        if (securityManager == null) {
            String msg = "Apache Shiro is present but no Shiro SecurityManager is bound"
                + " (SecurityUtils.getSecurityManager() returned null or failed,"
                + " and static field securityManager is null or absent)";
            if (smFailure != null) msg = msg + ": " + describeThrowable(smFailure);
            setErr(out, "shiro_not_detected", msg);
            return null;
        }

        Object rememberMeManager = null;
        Throwable rmFailure = null;
        Method rmGetter = null;
        try {
            rmGetter = findMethodInHierarchy(securityManager.getClass(), "getRememberMeManager", NO_PARAM_TYPES, true);
            if (rmGetter == null) {
                rmGetter = findMethodInHierarchy(securityManager.getClass(), "getRememberMeManager", NO_PARAM_TYPES, false);
            }
        } catch (Throwable t) {
            rmFailure = unwrapThrowable(t);
        }
        if (rmGetter != null) {
            try {
                rememberMeManager = rmGetter.invoke(securityManager, NO_ARGS);
            } catch (Throwable t) {
                rmFailure = unwrapThrowable(t);
            }
        }
        if (rememberMeManager == null) {
            Field rmField = findFieldInHierarchy(securityManager.getClass(), "rememberMeManager");
            if (rmField != null) {
                try {
                    makeAccessible(rmField);
                    rememberMeManager = rmField.get(securityManager);
                } catch (Throwable t) {
                    if (rmFailure == null) rmFailure = unwrapThrowable(t);
                }
            }
        }
        if (rememberMeManager == null) {
            if (rmFailure != null) throw rmFailure;
            setErr(out, "remember_me_manager_not_found",
                "SecurityManager " + securityManager.getClass().getName()
                + " has no RememberMeManager (getRememberMeManager() returned null"
                + " and field rememberMeManager is null or absent)");
            return null;
        }
        return new Object[]{securityManager, rememberMeManager};
    }

    // ==================== show ====================

    private static void handleShow(Map out) throws Throwable {
        Object[] ctx = resolveRememberMeManager(out);
        if (ctx == null) return;
        Object securityManager = ctx[0];
        Object manager = ctx[1];

        Object[] encInfo = readCipherKey(manager, "getEncryptionCipherKey", "encryptionCipherKey");
        Object[] decInfo = readCipherKey(manager, "getDecryptionCipherKey", "decryptionCipherKey");
        byte[] encKey = (byte[]) encInfo[0];
        byte[] decKey = (byte[]) decInfo[0];

        if (encKey == null && decKey == null) {
            setErr(out, "shiro_key_not_found",
                "RememberMeManager " + manager.getClass().getName()
                + " exposes no non-null encryption or decryption cipher key"
                + " (a custom manager may store the key elsewhere)");
            return;
        }

        byte[] display = encKey != null ? encKey : decKey;
        String source = encKey != null ? (String) encInfo[1] : (String) decInfo[1];
        putKeyReport(out, securityManager, manager, display, encKey, decKey, source);
        out.put("in_memory", "1");
        out.put("notes", NOTES);
    }

    private static void putKeyReport(Map out, Object securityManager, Object manager,
                                     byte[] display, byte[] encKey, byte[] decKey, String source) {
        out.put("ok", "1");
        out.put("manager_class", manager.getClass().getName());
        out.put("security_manager_class", securityManager.getClass().getName());
        out.put("key_hex", hexEncode(display));
        out.put("key_base64", base64Encode(display));
        out.put("key_length", String.valueOf(display.length));
        out.put("encryption_key_hex", encKey != null ? hexEncode(encKey) : "");
        out.put("decryption_key_hex", decKey != null ? hexEncode(decKey) : "");
        out.put("key_source", source != null ? source : "");
    }

    /**
     * Reads one cipher key through hierarchy getters first, then hierarchy fields.
     * Returns { byte[] or null, source String or null }. Reflection invocation
     * failures are rethrown when no usable fallback key was found.
     */
    private static Object[] readCipherKey(Object manager, String getterName, String fieldName) throws Throwable {
        Throwable getterFailure = null;
        Method getter = null;
        try {
            getter = findMethodInHierarchy(manager.getClass(), getterName, NO_PARAM_TYPES, true);
            if (getter == null) {
                getter = findMethodInHierarchy(manager.getClass(), getterName, NO_PARAM_TYPES, false);
            }
        } catch (Throwable t) {
            getterFailure = unwrapThrowable(t);
        }
        if (getter != null) {
            try {
                Object value = getter.invoke(manager, NO_ARGS);
                if (value instanceof byte[]) {
                    return new Object[]{value, getterName};
                }
            } catch (Throwable t) {
                getterFailure = unwrapThrowable(t);
            }
        }

        Field field = null;
        try {
            field = findFieldInHierarchy(manager.getClass(), fieldName);
        } catch (Throwable t) {
            if (getterFailure == null) getterFailure = unwrapThrowable(t);
        }
        if (field != null) {
            try {
                makeAccessible(field);
                Object value = field.get(manager);
                if (value instanceof byte[]) {
                    return new Object[]{value, "field:" + fieldName};
                }
            } catch (Throwable t) {
                if (getterFailure == null) getterFailure = unwrapThrowable(t);
            }
        }

        if (getterFailure != null) throw getterFailure;
        return new Object[]{null, null};
    }

    // ==================== set ====================

    private static void handleSet(Map out, byte[] newKey) throws Throwable {
        Object[] ctx = resolveRememberMeManager(out);
        if (ctx == null) return;
        Object securityManager = ctx[0];
        Object manager = ctx[1];
        Class managerClass = manager.getClass();

        Method encSetter = findSetter(managerClass, "setEncryptionCipherKey");
        Method decSetter = findSetter(managerClass, "setDecryptionCipherKey");
        Field encField = findFieldInHierarchy(managerClass, "encryptionCipherKey");
        Field decField = findFieldInHierarchy(managerClass, "decryptionCipherKey");

        if (encSetter == null && decSetter == null && encField == null && decField == null) {
            setErr(out, "shiro_key_not_writable",
                "RememberMeManager " + managerClass.getName()
                + " exposes no setEncryptionCipherKey/setDecryptionCipherKey byte[] setter"
                + " and no encryptionCipherKey/decryptionCipherKey field");
            return;
        }

        StringBuffer writeSource = new StringBuffer();
        StringBuffer writeErrors = new StringBuffer();
        if (encSetter == null && encField == null) {
            appendWriteInfo(writeErrors, "no setEncryptionCipherKey(byte[]) setter or encryptionCipherKey field");
        }
        if (decSetter == null && decField == null) {
            appendWriteInfo(writeErrors, "no setDecryptionCipherKey(byte[]) setter or decryptionCipherKey field");
        }
        writeCipherKeySide(manager, encSetter, encField, newKey, writeSource, writeErrors);
        writeCipherKeySide(manager, decSetter, decField, newKey, writeSource, writeErrors);

        // Re-read both keys through the same accessors used by show and verify.
        Object[] encInfo = readCipherKey(manager, "getEncryptionCipherKey", "encryptionCipherKey");
        Object[] decInfo = readCipherKey(manager, "getDecryptionCipherKey", "decryptionCipherKey");
        byte[] encNow = (byte[]) encInfo[0];
        byte[] decNow = (byte[]) decInfo[0];
        if (encNow == null || decNow == null
                || !Arrays.equals(encNow, newKey) || !Arrays.equals(decNow, newKey)) {
            String msg = "Shiro cipher key update did not verify: expected " + hexEncode(newKey)
                + ", encryption=" + (encNow != null ? hexEncode(encNow) : "<null>")
                + ", decryption=" + (decNow != null ? hexEncode(decNow) : "<null>");
            if (writeErrors.length() > 0) msg = msg + "; write errors: " + writeErrors.toString();
            setErr(out, "shiro_key_update_failed", msg);
            return;
        }

        String source = encInfo[1] != null ? (String) encInfo[1] : (String) decInfo[1];
        putKeyReport(out, securityManager, manager, newKey, encNow, decNow, source);
        out.put("modified", "1");
        out.put("in_memory", "1");
        if (writeSource.length() > 0) out.put("write_source", writeSource.toString());
        out.put("notes", NOTES);
    }

    private static Method findSetter(Class cls, String name) {
        Class[] params = new Class[]{byte[].class};
        Method m = findMethodInHierarchy(cls, name, params, true);
        if (m == null) m = findMethodInHierarchy(cls, name, params, false);
        return m;
    }

    /**
     * Prefers a setter for this side. If the setter is absent or throws, falls
     * back to writing the matching field directly. Failures are recorded and
     * the post-write read-back decides whether the operation succeeded.
     */
    private static void writeCipherKeySide(Object manager, Method setter, Field field, byte[] newKey,
                                           StringBuffer writeSource, StringBuffer writeErrors) {
        boolean setterCompleted = false;
        if (setter != null) {
            try {
                makeAccessible(setter);
                setter.invoke(manager, new Object[]{copyBytes(newKey)});
                setterCompleted = true;
                appendWriteInfo(writeSource, "setter:" + setter.getName());
            } catch (Throwable t) {
                appendWriteInfo(writeErrors, "setter:" + setter.getName() + " threw " + describeThrowable(t));
            }
        }
        if (setterCompleted) return;
        if (field != null) {
            try {
                makeAccessible(field);
                field.set(manager, copyBytes(newKey));
                appendWriteInfo(writeSource, "field:" + field.getName());
            } catch (Throwable t) {
                appendWriteInfo(writeErrors, "field:" + field.getName() + " threw " + describeThrowable(t));
            }
        }
    }

    private static void appendWriteInfo(StringBuffer sb, String text) {
        if (sb.length() > 0) sb.append("; ");
        sb.append(text);
    }

    private static byte[] copyBytes(byte[] src) {
        return (byte[]) src.clone();
    }

    // ==================== Reflection helpers ====================

    /**
     * Walks the superclass chain. When publicOnly is true only public declared
     * methods match; a second pass with publicOnly=false allows non-public ones.
     */
    private static Method findMethodInHierarchy(Class cls, String name, Class[] paramTypes, boolean publicOnly) {
        Class cur = cls;
        while (cur != null) {
            try {
                Method m = cur.getDeclaredMethod(name, paramTypes);
                if (!publicOnly || Modifier.isPublic(m.getModifiers())) {
                    makeAccessible(m);
                    return m;
                }
            } catch (NoSuchMethodException ignored) {
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static Field findFieldInHierarchy(Class cls, String name) {
        Class cur = cls;
        while (cur != null) {
            try {
                Field f = cur.getDeclaredField(name);
                makeAccessible(f);
                return f;
            } catch (NoSuchFieldException ignored) {
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static void makeAccessible(AccessibleObject obj) {
        if (obj == null) return;
        try {
            obj.setAccessible(true);
        } catch (Throwable ignored) {
        }
    }

    private static Throwable unwrapThrowable(Throwable t) {
        Throwable cur = t;
        int depth = 0;
        while (cur instanceof InvocationTargetException && depth < 16) {
            Throwable target = ((InvocationTargetException) cur).getTargetException();
            if (target == null || target == cur) break;
            cur = target;
            depth++;
        }
        return cur;
    }

    private static String describeThrowable(Throwable t) {
        Throwable u = unwrapThrowable(t);
        String name = u.getClass().getName();
        String msg = u.getMessage();
        if (msg != null && msg.length() > 0) return name + ": " + msg;
        return name;
    }

    // ==================== Key input parsing / encoding ====================

    /**
     * Returns { byte[] key, null } on success or { null, error message } when
     * the input is empty, malformed, or not a valid AES key size.
     */
    private static Object[] parseKeyInput(String raw) {
        String s = raw != null ? raw.trim() : "";
        if (s.length() == 0) {
            return new Object[]{null,
                "key is required for action set; pass hex or Base64 in 'key' or 'new_key'"};
        }
        byte[] decoded = null;
        if (isEvenLengthHex(s)) {
            decoded = hexDecode(s);
        } else {
            decoded = base64Decode(s);
        }
        if (decoded == null) {
            return new Object[]{null,
                "key must be even-length hex or standard Base64 (RFC 4648 with padding)"};
        }
        if (decoded.length != 16 && decoded.length != 24 && decoded.length != 32) {
            return new Object[]{null,
                "AES key must be 16, 24, or 32 bytes; decoded " + decoded.length + " bytes"};
        }
        return new Object[]{decoded, null};
    }

    private static boolean isEvenLengthHex(String s) {
        if (s == null || s.length() == 0 || (s.length() % 2) != 0) return false;
        for (int i = 0; i < s.length(); i++) {
            if (hexValue(s.charAt(i)) < 0) return false;
        }
        return true;
    }

    private static int hexValue(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static String hexEncode(byte[] data) {
        if (data == null) return "";
        char[] chars = new char[data.length * 2];
        for (int i = 0; i < data.length; i++) {
            int v = data[i] & 0xff;
            chars[i * 2] = HEX_CHARS[v >>> 4];
            chars[i * 2 + 1] = HEX_CHARS[v & 0x0f];
        }
        return new String(chars);
    }

    private static byte[] hexDecode(String s) {
        if (s == null || (s.length() % 2) != 0) return null;
        int n = s.length() / 2;
        byte[] out = new byte[n];
        for (int i = 0; i < n; i++) {
            int hi = hexValue(s.charAt(i * 2));
            int lo = hexValue(s.charAt(i * 2 + 1));
            if (hi < 0 || lo < 0) return null;
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static String base64Encode(byte[] data) {
        if (data == null) return "";
        StringBuffer sb = new StringBuffer(((data.length + 2) / 3) * 4);
        int i = 0;
        while (i + 2 < data.length) {
            int n = ((data[i] & 0xff) << 16) | ((data[i + 1] & 0xff) << 8) | (data[i + 2] & 0xff);
            sb.append(B64_CHARS[(n >>> 18) & 63]);
            sb.append(B64_CHARS[(n >>> 12) & 63]);
            sb.append(B64_CHARS[(n >>> 6) & 63]);
            sb.append(B64_CHARS[n & 63]);
            i += 3;
        }
        int rem = data.length - i;
        if (rem == 1) {
            int n = (data[i] & 0xff) << 16;
            sb.append(B64_CHARS[(n >>> 18) & 63]);
            sb.append(B64_CHARS[(n >>> 12) & 63]);
            sb.append("==");
        } else if (rem == 2) {
            int n = ((data[i] & 0xff) << 16) | ((data[i + 1] & 0xff) << 8);
            sb.append(B64_CHARS[(n >>> 18) & 63]);
            sb.append(B64_CHARS[(n >>> 12) & 63]);
            sb.append(B64_CHARS[(n >>> 6) & 63]);
            sb.append('=');
        }
        return sb.toString();
    }

    private static int base64Value(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    /**
     * Strict RFC 4648 Base64 decoder (standard alphabet, required padding).
     * Returns null on any invalid character, missing or malformed padding, or
     * non-canonical trailing bits.
     */
    private static byte[] base64Decode(String s) {
        if (s == null) return null;
        int len = s.length();
        if (len == 0 || (len % 4) != 0) return null;
        int pad = 0;
        while (pad < 2 && len - 1 - pad >= 0 && s.charAt(len - 1 - pad) == '=') pad++;
        int dataLen = len - pad;
        if (dataLen <= 0) return null;
        for (int i = 0; i < dataLen; i++) {
            if (s.charAt(i) == '=') return null;
        }
        if (pad == 1 && (dataLen % 4) != 3) return null;
        if (pad == 2 && (dataLen % 4) != 2) return null;
        if (pad == 0 && (dataLen % 4) != 0) return null;
        int outLen = (len / 4) * 3 - pad;
        if (outLen < 0) return null;
        byte[] out = new byte[outLen];
        int outPos = 0;
        for (int i = 0; i < len; i += 4) {
            int v0 = base64Value(s.charAt(i));
            int v1 = base64Value(s.charAt(i + 1));
            if (v0 < 0 || v1 < 0) return null;
            int v2 = 0;
            int v3 = 0;
            char c2 = s.charAt(i + 2);
            char c3 = s.charAt(i + 3);
            if (c2 != '=') {
                v2 = base64Value(c2);
                if (v2 < 0) return null;
            }
            if (c3 != '=') {
                v3 = base64Value(c3);
                if (v3 < 0) return null;
            }
            int groupDataChars = dataLen - i;
            if (groupDataChars > 4) groupDataChars = 4;
            if (groupDataChars < 2) return null;
            if (groupDataChars == 2 && (v1 & 0x0f) != 0) return null;
            if (groupDataChars == 3 && (v2 & 0x03) != 0) return null;
            int n = (v0 << 18) | (v1 << 12) | (v2 << 6) | v3;
            if (outPos < outLen) out[outPos++] = (byte) ((n >>> 16) & 0xff);
            if (outPos < outLen) out[outPos++] = (byte) ((n >>> 8) & 0xff);
            if (outPos < outLen) out[outPos++] = (byte) (n & 0xff);
        }
        if (outPos != outLen) return null;
        return out;
    }

    // ==================== Small utilities ====================

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            try {
                return new String((byte[]) v, "UTF-8");
            } catch (Throwable ignored) {
                return "";
            }
        }
        return String.valueOf(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        String text = msg != null ? msg : code;
        out.put("error_message", capMessage(text));
    }

    private static String capMessage(String msg) {
        if (msg == null) return "";
        if (msg.length() <= MAX_ERROR_MESSAGE) return msg;
        return msg.substring(0, MAX_ERROR_MESSAGE);
    }
}
