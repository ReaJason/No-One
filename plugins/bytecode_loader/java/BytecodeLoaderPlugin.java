import java.io.ByteArrayInputStream;
import java.io.DataInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/**
 * NoOne bytecode loader plugin (bytecode.loader v1.0.0) for Java 5+ (bytecode 49.0).
 *
 * Loads caller-supplied JVM class bytes into an isolated URLClassLoader rooted at a
 * temporary directory, resolves and invokes a method, and returns a printable result.
 *
 * ABI: plugin.equals(new Object[]{"exec", argsMap, outMap}) and
 * plugin.equals(new Object[]{"close"}). Inputs and outputs are plain java.util.Maps.
 * All output values written by this plugin are Strings.
 *
 * Arguments:
 *   class_bytes_b64 / class_bytes_hex : class bytes (base64 has precedence); at most 2 MiB decoded.
 *   class_name : optional FQCN; inferred from the class file's this_class when omitted.
 *   method : method name, default "run".
 *   args : newline-separated argument strings. An empty value means no arguments; one trailing
 *          newline is ignored; other empty lines remain empty-string arguments. At most 16 args.
 *
 * Argument conversion supports String, CharSequence, Object, the eight primitive types and their
 * wrappers. The literal text "null" is passed as Java null for every non-primitive parameter.
 * Arrays and all other reference parameter types are rejected with unsupported_argument_type
 * (unless the supplied argument is the null literal). Candidates are tried in deterministic
 * order: public methods first (sorted by signature), then non-public declared methods (whose
 * accessibility is raised before invocation). A method only called for its return value is
 * still invoked normally.
 *
 * Success outputs: ok=1, class_name, method, method_signature, result, result_type,
 * result_encoding ("text", "base64" for byte[], or "null" when the returned value is null),
 * static ("1"/"0"), duration_ms, args_count. A null result is rendered as "null"; a byte[]
 * result is base64-encoded; a char[] result is rendered as text.
 *
 * Failure outputs: ok=0, error_code, error_message. Where relevant, available_methods,
 * expected and actual are also written.
 *
 * WARNING: supplied bytecode runs in the target JVM with the target JVM's full permissions.
 * There is no sandbox or bytecode verification beyond what the JVM itself performs.
 *
 * This class compiles to exactly one .class file with Java 1.5 source/target and has no nested,
 * inner or anonymous classes.
 */
public final class BytecodeLoaderPlugin {

    private static final int MAX_CLASS_BYTES = 2 * 1024 * 1024;
    private static final int MAX_ARGS = 16;
    private static final int MAX_MESSAGE = 2000;
    private static final int MAX_CLASS_NAME = 1024;
    private static final String B64_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private static void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        try {
            execute(args, out, started);
        } catch (Throwable t) {
            try {
                setErr(out, "invocation_failed", "unexpected failure: " + describe(t));
            } catch (Throwable ignored) {}
        }
    }

    private static void execute(Map args, Map out, long started) {
        String b64 = argString(args, "class_bytes_b64", "");
        String hex = argString(args, "class_bytes_hex", "");
        byte[] classBytes = null;
        try {
            if (b64.trim().length() > 0) {
                classBytes = decodeBase64(b64, MAX_CLASS_BYTES);
            } else if (hex.trim().length() > 0) {
                classBytes = decodeHex(hex, MAX_CLASS_BYTES);
            } else {
                setErr(out, "invalid_argument", "class_bytes_b64 or class_bytes_hex is required");
                return;
            }
        } catch (IllegalArgumentException e) {
            setErr(out, "invalid_argument", e.getMessage());
            return;
        }
        if (classBytes.length == 0) {
            setErr(out, "invalid_class_bytes", "decoded class bytes are empty");
            return;
        }
        if (!hasClassMagic(classBytes)) {
            setErr(out, "invalid_class_bytes", "decoded bytes are not a JVM class file (missing CAFEBABE magic)");
            return;
        }

        String className = argString(args, "class_name", "").trim();
        if (className.length() == 0) {
            try {
                className = inferClassName(classBytes);
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "cannot infer class_name from the class file (" + describe(t) + "); provide class_name explicitly");
                return;
            }
        }
        if (!isValidClassName(className)) {
            setErr(out, "invalid_argument", "invalid class_name: " + preview(className, 160));
            return;
        }

        String methodName = argString(args, "method", "run").trim();
        if (methodName.length() == 0) methodName = "run";
        List argStrings = splitArgs(argString(args, "args", ""));
        if (argStrings.size() > MAX_ARGS) {
            setErr(out, "invalid_argument", "too many arguments: " + argStrings.size() + " (max " + MAX_ARGS + ")");
            return;
        }
        int argCount = argStrings.size();

        File workDir = null;
        URLClassLoader loader = null;
        try {
            try {
                workDir = createTempDirectory();
            } catch (Throwable t) {
                setErr(out, "load_failed", "cannot create temporary directory: " + describe(t));
                return;
            }
            try {
                writeClassFile(workDir, className, classBytes);
            } catch (Throwable t) {
                setErr(out, "load_failed", "cannot write class file to temporary directory: " + describe(t));
                return;
            }
            try {
                ClassLoader parent = Thread.currentThread().getContextClassLoader();
                if (parent == null) parent = BytecodeLoaderPlugin.class.getClassLoader();
                loader = new URLClassLoader(new URL[]{workDir.toURI().toURL()}, parent);
            } catch (Throwable t) {
                setErr(out, "load_failed", "cannot create URLClassLoader: " + describe(t));
                return;
            }

            Class loaded;
            try {
                loaded = Class.forName(className, true, loader);
            } catch (ClassNotFoundException e) {
                setErr(out, "class_not_found", "class not found: " + className + " (" + describe(e) + ")");
                return;
            } catch (Throwable t) {
                setErr(out, "load_failed", "failed to load class " + className + ": " + describe(t));
                return;
            }

            List candidates;
            try {
                candidates = collectNamedMethods(loaded, methodName);
            } catch (Throwable t) {
                setErr(out, "invocation_failed", "method lookup failed on " + className + ": " + describe(t));
                return;
            }
            if (candidates.isEmpty()) {
                String avail = "";
                try {
                    avail = cap(allPublicMethodSignatures(loaded), MAX_MESSAGE);
                } catch (Throwable ignored) {}
                out.put("available_methods", avail);
                setErr(out, "method_not_found", "no method named '" + methodName + "' on " + className + "; available: " + avail);
                return;
            }

            List matchingCount = new ArrayList();
            for (int i = 0; i < candidates.size(); i++) {
                Method m = (Method) candidates.get(i);
                if (m.getParameterTypes().length == argCount) matchingCount.add(m);
            }
            String available = cap(joinSignatures(candidates), MAX_MESSAGE);
            if (matchingCount.isEmpty()) {
                String expected = parameterCounts(candidates);
                out.put("available_methods", available);
                out.put("expected", expected);
                out.put("actual", String.valueOf(argCount));
                setErr(out, "argument_count_mismatch", "argument count mismatch: expected " + expected + ", actual " + argCount + "; available: " + available);
                return;
            }

            Method chosen = null;
            Object[] converted = null;
            String unsupportedMsg = null;
            String invalidMsg = null;
            for (int i = 0; i < matchingCount.size(); i++) {
                Method m = (Method) matchingCount.get(i);
                try {
                    Object[] conv = convertArguments(argStrings, m.getParameterTypes());
                    chosen = m;
                    converted = conv;
                    break;
                } catch (UnsupportedOperationException ue) {
                    if (unsupportedMsg == null) unsupportedMsg = ue.getMessage();
                } catch (IllegalArgumentException ie) {
                    if (invalidMsg == null) invalidMsg = ie.getMessage();
                }
            }
            if (chosen == null) {
                out.put("available_methods", available);
                if (invalidMsg != null) {
                    setErr(out, "invalid_argument", invalidMsg + "; available: " + available);
                } else {
                    setErr(out, "unsupported_argument_type", (unsupportedMsg != null ? unsupportedMsg : "unsupported argument type") + "; available: " + available);
                }
                return;
            }

            boolean isStatic = Modifier.isStatic(chosen.getModifiers());
            Object target = null;
            if (!isStatic) {
                try {
                    Constructor ctor = loaded.getDeclaredConstructor(new Class[0]);
                    ctor.setAccessible(true);
                    target = ctor.newInstance(new Object[0]);
                } catch (NoSuchMethodException e) {
                    setErr(out, "constructor_not_found", "no no-arg constructor on " + className);
                    return;
                } catch (InvocationTargetException ite) {
                    Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                    setErr(out, "invocation_failed", "constructor failed: " + describe(cause));
                    return;
                } catch (Throwable t) {
                    setErr(out, "constructor_not_found", "cannot use a no-arg constructor on " + className + ": " + describe(t));
                    return;
                }
            }

            Object result;
            try {
                try {
                    result = chosen.invoke(isStatic ? null : target, converted);
                } catch (IllegalAccessException iae) {
                    try {
                        chosen.setAccessible(true);
                    } catch (Throwable t) {
                        setErr(out, "invocation_failed", "method is not accessible: " + describe(t));
                        return;
                    }
                    result = chosen.invoke(isStatic ? null : target, converted);
                }
            } catch (InvocationTargetException ite) {
                Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                setErr(out, "invocation_failed", "method threw " + describe(cause));
                return;
            } catch (Throwable t) {
                setErr(out, "invocation_failed", "method invocation failed: " + describe(t));
                return;
            }

            String[] formatted;
            try {
                formatted = formatResult(result);
            } catch (Throwable t) {
                setErr(out, "invocation_failed", "cannot format result: " + describe(t));
                return;
            }
            long duration = System.currentTimeMillis() - started;
            if (duration < 0) duration = 0;
            out.put("ok", "1");
            out.put("class_name", className);
            out.put("method", methodName);
            out.put("method_signature", signatureOf(chosen));
            out.put("result", formatted[0]);
            out.put("result_encoding", formatted[1]);
            out.put("result_type", typeName(chosen.getReturnType()));
            out.put("static", isStatic ? "1" : "0");
            out.put("duration_ms", String.valueOf(duration));
            out.put("args_count", String.valueOf(argCount));
        } finally {
            closeLoaderQuietly(loader);
            deleteRecursively(workDir);
        }
    }

    // ==================== Arguments and result values ====================

    private static String argString(Map args, String key, String def) {
        if (args == null) return def;
        Object v;
        try {
            v = args.get(key);
        } catch (Throwable t) {
            return def;
        }
        if (v == null) return def;
        if (v instanceof byte[]) {
            try {
                return new String((byte[]) v, "UTF-8");
            } catch (Throwable ignored) {
                return def;
            }
        }
        if (v instanceof char[]) return new String((char[]) v);
        return String.valueOf(v);
    }

    private static List splitArgs(String raw) {
        List list = new ArrayList();
        if (raw == null || raw.length() == 0) return list;
        int n = raw.length();
        if (raw.charAt(n - 1) == '\n') n--;
        if (n > 0 && raw.charAt(n - 1) == '\r') n--;
        if (n == 0) return list;
        int start = 0;
        for (int i = 0; i < n; i++) {
            if (raw.charAt(i) == '\n') {
                int end = i;
                if (end > start && raw.charAt(end - 1) == '\r') end--;
                list.add(raw.substring(start, end));
                start = i + 1;
            }
        }
        int end = n;
        if (end > start && raw.charAt(end - 1) == '\r') end--;
        list.add(raw.substring(start, end));
        return list;
    }

    private static Object[] convertArguments(List argStrings, Class[] types) {
        Object[] converted = new Object[types.length];
        for (int i = 0; i < types.length; i++) {
            converted[i] = convertValue((String) argStrings.get(i), types[i], i);
        }
        return converted;
    }

    private static Object convertValue(String text, Class type, int index) {
        if (text == null) text = "";
        if ("null".equals(text) && !type.isPrimitive()) return null;
        if (type == String.class || type == CharSequence.class || type == Object.class) return text;
        if (type == Integer.TYPE || type == Integer.class) {
            try { return Integer.valueOf(Integer.parseInt(text)); } catch (NumberFormatException e) { throw invalidValue(text, "int", index); }
        }
        if (type == Long.TYPE || type == Long.class) {
            try { return Long.valueOf(Long.parseLong(text)); } catch (NumberFormatException e) { throw invalidValue(text, "long", index); }
        }
        if (type == Short.TYPE || type == Short.class) {
            try { return Short.valueOf(Short.parseShort(text)); } catch (NumberFormatException e) { throw invalidValue(text, "short", index); }
        }
        if (type == Byte.TYPE || type == Byte.class) {
            try { return Byte.valueOf(Byte.parseByte(text)); } catch (NumberFormatException e) { throw invalidValue(text, "byte", index); }
        }
        if (type == Float.TYPE || type == Float.class) {
            try { return Float.valueOf(Float.parseFloat(text)); } catch (NumberFormatException e) { throw invalidValue(text, "float", index); }
        }
        if (type == Double.TYPE || type == Double.class) {
            try { return Double.valueOf(Double.parseDouble(text)); } catch (NumberFormatException e) { throw invalidValue(text, "double", index); }
        }
        if (type == Boolean.TYPE || type == Boolean.class) {
            if ("true".equalsIgnoreCase(text) || "1".equals(text)) return Boolean.TRUE;
            if ("false".equalsIgnoreCase(text) || "0".equals(text)) return Boolean.FALSE;
            throw invalidValue(text, "boolean (true/1/false/0)", index);
        }
        if (type == Character.TYPE || type == Character.class) {
            if (text.length() != 1) throw invalidValue(text, "char (exactly one character)", index);
            return Character.valueOf(text.charAt(0));
        }
        if (type.isArray()) {
            throw new UnsupportedOperationException("unsupported argument type " + typeName(type) + " for argument " + (index + 1) + " (array parameters are not supported)");
        }
        throw new UnsupportedOperationException("unsupported argument type " + typeName(type) + " for argument " + (index + 1));
    }

    private static IllegalArgumentException invalidValue(String text, String typeLabel, int index) {
        return new IllegalArgumentException("argument " + (index + 1) + " value '" + preview(text, 80) + "' is not a valid " + typeLabel);
    }

    private static String[] formatResult(Object result) {
        if (result == null) return new String[]{"null", "null"};
        if (result instanceof byte[]) return new String[]{encodeBase64((byte[]) result), "base64"};
        if (result instanceof char[]) return new String[]{new String((char[]) result), "text"};
        return new String[]{String.valueOf(result), "text"};
    }

    // ==================== Byte decoding ====================

    private static byte[] decodeBase64(String text, int maxBytes) {
        int n = text.length();
        int sig = 0;
        int pad = 0;
        boolean paddingSeen = false;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            if (c == '=') {
                paddingSeen = true;
                pad++;
                if (pad > 2) throw new IllegalArgumentException("invalid base64: too many '=' padding characters");
                continue;
            }
            if (paddingSeen) throw new IllegalArgumentException("invalid base64: data appears after '=' padding");
            if (base64Value(c) < 0) throw new IllegalArgumentException("invalid base64 character '" + printableChar(c) + "' at offset " + i);
            sig++;
        }
        if (sig == 0) throw new IllegalArgumentException("invalid base64: no data");
        long total = (long) sig + (long) pad;
        if (total % 4 != 0) throw new IllegalArgumentException("invalid base64: significant character count " + total + " is not a multiple of 4");
        int rem = sig % 4;
        if (rem == 1) throw new IllegalArgumentException("invalid base64: truncated final group");
        long outLen = ((long) sig / 4) * 3;
        if (rem == 2) outLen += 1;
        else if (rem == 3) outLen += 2;
        if (outLen > (long) maxBytes) throw new IllegalArgumentException("decoded class bytes exceed the 2 MiB cap (" + maxBytes + " bytes)");
        byte[] out = new byte[(int) outLen];
        int[] quad = new int[4];
        int q = 0;
        int op = 0;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            if (c == '=') break;
            quad[q++] = base64Value(c);
            if (q == 4) {
                out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
                out[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
                out[op++] = (byte) ((quad[2] << 6) | quad[3]);
                q = 0;
            }
        }
        if (q == 2) {
            out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
        } else if (q == 3) {
            out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
            out[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
        }
        if (op != out.length) throw new IllegalArgumentException("invalid base64: decoded length mismatch");
        return out;
    }

    private static String encodeBase64(byte[] data) {
        if (data == null || data.length == 0) return "";
        StringBuilder sb = new StringBuilder();
        int i = 0;
        while (i + 2 < data.length) {
            int n = ((data[i] & 0xFF) << 16) | ((data[i + 1] & 0xFF) << 8) | (data[i + 2] & 0xFF);
            sb.append(B64_ALPHABET.charAt((n >>> 18) & 63));
            sb.append(B64_ALPHABET.charAt((n >>> 12) & 63));
            sb.append(B64_ALPHABET.charAt((n >>> 6) & 63));
            sb.append(B64_ALPHABET.charAt(n & 63));
            i += 3;
        }
        int rem = data.length - i;
        if (rem == 1) {
            int b0 = data[i] & 0xFF;
            sb.append(B64_ALPHABET.charAt(b0 >>> 2));
            sb.append(B64_ALPHABET.charAt((b0 & 3) << 4));
            sb.append("==");
        } else if (rem == 2) {
            int b0 = data[i] & 0xFF;
            int b1 = data[i + 1] & 0xFF;
            sb.append(B64_ALPHABET.charAt(b0 >>> 2));
            sb.append(B64_ALPHABET.charAt(((b0 & 3) << 4) | (b1 >>> 4)));
            sb.append(B64_ALPHABET.charAt((b1 & 15) << 2));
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

    private static byte[] decodeHex(String text, int maxBytes) {
        StringBuilder digits = new StringBuilder(text.length());
        for (int i = 0; i < text.length(); i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            digits.append(c);
        }
        int start = 0;
        if (digits.length() >= 2 && digits.charAt(0) == '0'
                && (digits.charAt(1) == 'x' || digits.charAt(1) == 'X')) {
            start = 2;
        }
        int count = digits.length() - start;
        if (count == 0) throw new IllegalArgumentException("invalid hex: no data");
        if ((count & 1) != 0) throw new IllegalArgumentException("invalid hex: odd number of digits (" + count + ")");
        long outLen = (long) (count / 2);
        if (outLen > (long) maxBytes) throw new IllegalArgumentException("decoded class bytes exceed the 2 MiB cap (" + maxBytes + " bytes)");
        byte[] out = new byte[(int) outLen];
        for (int i = 0; i < out.length; i++) {
            int hi = hexValue(digits.charAt(start + i * 2));
            int lo = hexValue(digits.charAt(start + i * 2 + 1));
            if (hi < 0 || lo < 0) {
                throw new IllegalArgumentException("invalid hex character at digit " + (start + i * 2) + ": '" + printableChar(digits.charAt(start + i * 2)) + "' / '" + printableChar(digits.charAt(start + i * 2 + 1)) + "'");
            }
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static int hexValue(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static boolean isAsciiSpace(char c) {
        return c == ' ' || c == '\t' || c == '\r' || c == '\n';
    }

    private static String printableChar(char c) {
        if (c >= 32 && c < 127) return String.valueOf(c);
        String hex = Integer.toHexString(c);
        while (hex.length() < 4) hex = "0" + hex;
        return "\\u" + hex;
    }

    // ==================== Minimal class file parser (class name inference) ====================

    private static boolean hasClassMagic(byte[] data) {
        return data != null && data.length >= 4
                && (data[0] & 0xFF) == 0xCA && (data[1] & 0xFF) == 0xFE
                && (data[2] & 0xFF) == 0xBA && (data[3] & 0xFF) == 0xBE;
    }

    private static String inferClassName(byte[] data) {
        try {
            DataInputStream in = new DataInputStream(new ByteArrayInputStream(data));
            int magic = in.readInt();
            if (magic != 0xCAFEBABE) throw new IllegalArgumentException("bad class file magic");
            in.readUnsignedShort(); // minor_version
            in.readUnsignedShort(); // major_version
            int cpCount = in.readUnsignedShort();
            if (cpCount == 0) throw new IllegalArgumentException("constant_pool_count is 0");
            String[] utf8 = new String[cpCount];
            int[] classRefs = new int[cpCount];
            for (int i = 1; i < cpCount; i++) {
                int tag = in.readUnsignedByte();
                switch (tag) {
                    case 1: // Utf8
                        utf8[i] = in.readUTF();
                        break;
                    case 3: // Integer
                    case 4: // Float
                        skipFully(in, 4);
                        break;
                    case 5: // Long
                    case 6: // Double
                        skipFully(in, 8);
                        i++;
                        break;
                    case 7: // Class
                        classRefs[i] = in.readUnsignedShort();
                        break;
                    case 8: // String
                    case 16: // MethodType
                    case 19: // Module
                    case 20: // Package
                        skipFully(in, 2);
                        break;
                    case 9: // Fieldref
                    case 10: // Methodref
                    case 11: // InterfaceMethodref
                    case 12: // NameAndType
                    case 17: // Dynamic
                    case 18: // InvokeDynamic
                        skipFully(in, 4);
                        break;
                    case 15: // MethodHandle
                        skipFully(in, 3);
                        break;
                    default:
                        throw new IllegalArgumentException("unsupported constant pool tag " + tag + " at entry " + i);
                }
            }
            in.readUnsignedShort(); // access_flags
            int thisClass = in.readUnsignedShort();
            if (thisClass <= 0 || thisClass >= cpCount) throw new IllegalArgumentException("invalid this_class index " + thisClass);
            int nameIndex = classRefs[thisClass];
            if (nameIndex <= 0 || nameIndex >= cpCount) throw new IllegalArgumentException("this_class is not a Class entry with a valid name index");
            String internalName = utf8[nameIndex];
            if (internalName == null) throw new IllegalArgumentException("this_class name is not a Utf8 constant");
            String dotted = internalName.replace('/', '.');
            if (!isValidClassName(dotted)) throw new IllegalArgumentException("invalid class name in class file: " + preview(dotted, 120));
            return dotted;
        } catch (IllegalArgumentException e) {
            throw e;
        } catch (IOException e) {
            throw new IllegalArgumentException("truncated class file: " + describe(e));
        } catch (Throwable t) {
            throw new IllegalArgumentException(describe(t));
        }
    }

    private static void skipFully(DataInputStream in, int count) throws IOException {
        int remaining = count;
        while (remaining > 0) {
            int skipped = in.skipBytes(remaining);
            if (skipped <= 0) {
                in.readByte();
                skipped = 1;
            }
            remaining -= skipped;
        }
    }

    private static boolean isValidClassName(String name) {
        if (name == null) return false;
        int len = name.length();
        if (len == 0 || len > MAX_CLASS_NAME) return false;
        int start = 0;
        while (start < len) {
            int end = name.indexOf('.', start);
            if (end < 0) end = len;
            if (end == start) return false;
            if (!Character.isJavaIdentifierStart(name.charAt(start))) return false;
            for (int i = start + 1; i < end; i++) {
                if (!Character.isJavaIdentifierPart(name.charAt(i))) return false;
            }
            if (end >= len) break;
            start = end + 1;
            if (start >= len) return false;
        }
        return true;
    }

    // ==================== Method lookup and reflection ====================

    private static List collectNamedMethods(Class cls, String name) {
        TreeMap pub = new TreeMap();
        TreeMap decl = new TreeMap();
        Method[] ms = cls.getMethods();
        for (int i = 0; i < ms.length; i++) {
            Method m = ms[i];
            if (!name.equals(m.getName())) continue;
            if (m.isBridge() || m.isSynthetic()) continue;
            pub.put(signatureOf(m), m);
        }
        Class cur = cls;
        while (cur != null) {
            Method[] ds = cur.getDeclaredMethods();
            for (int i = 0; i < ds.length; i++) {
                Method m = ds[i];
                if (!name.equals(m.getName())) continue;
                if (m.isBridge() || m.isSynthetic()) continue;
                String sig = signatureOf(m);
                if (!pub.containsKey(sig) && !decl.containsKey(sig)) decl.put(sig, m);
            }
            cur = cur.getSuperclass();
        }
        List result = new ArrayList();
        result.addAll(pub.values());
        result.addAll(decl.values());
        return result;
    }

    private static String allPublicMethodSignatures(Class cls) {
        TreeMap map = new TreeMap();
        Method[] ms = cls.getMethods();
        for (int i = 0; i < ms.length; i++) {
            Method m = ms[i];
            if (m.isBridge() || m.isSynthetic()) continue;
            map.put(signatureOf(m), m);
        }
        return joinSignatures(map.values());
    }

    private static String joinSignatures(java.util.Collection methods) {
        StringBuilder sb = new StringBuilder();
        Iterator it = methods.iterator();
        while (it.hasNext()) {
            if (sb.length() > 0) sb.append("; ");
            sb.append(signatureOf((Method) it.next()));
        }
        return sb.toString();
    }

    private static String signatureOf(Method m) {
        Class[] ps = m.getParameterTypes();
        StringBuilder sb = new StringBuilder();
        sb.append(m.getName()).append('(');
        for (int i = 0; i < ps.length; i++) {
            if (i > 0) sb.append(',');
            sb.append(typeName(ps[i]));
        }
        sb.append(')');
        return sb.toString();
    }

    private static String parameterCounts(List methods) {
        TreeMap counts = new TreeMap();
        for (int i = 0; i < methods.size(); i++) {
            Integer count = Integer.valueOf(((Method) methods.get(i)).getParameterTypes().length);
            counts.put(count, count);
        }
        StringBuilder sb = new StringBuilder();
        Iterator it = counts.keySet().iterator();
        while (it.hasNext()) {
            if (sb.length() > 0) sb.append(',');
            sb.append(String.valueOf(it.next()));
        }
        return sb.toString();
    }

    private static String typeName(Class type) {
        if (type == null) return "null";
        try {
            String canonical = type.getCanonicalName();
            if (canonical != null) return canonical;
        } catch (Throwable ignored) {}
        return type.getName();
    }

    // ==================== Temporary files and isolated class loading ====================

    private static File createTempDirectory() throws IOException {
        String tmp = System.getProperty("java.io.tmpdir");
        if (tmp == null || tmp.length() == 0) tmp = ".";
        File base = new File(tmp);
        File dir = File.createTempFile("noone-bytecode-", "", base);
        if (!dir.delete()) {
            throw new IOException("cannot replace temporary file with a directory: " + dir.getAbsolutePath());
        }
        if (!dir.mkdir()) {
            throw new IOException("cannot create temporary directory: " + dir.getAbsolutePath());
        }
        return dir;
    }

    private static void writeClassFile(File dir, String className, byte[] classBytes) throws IOException {
        String relative = className.replace('.', File.separatorChar) + ".class";
        File target = new File(dir, relative);
        File parent = target.getParentFile();
        if (parent != null && !parent.isDirectory()) {
            if (!parent.mkdirs() && !parent.isDirectory()) {
                throw new IOException("cannot create package directory: " + parent.getAbsolutePath());
            }
        }
        String rootPath = dir.getCanonicalPath();
        String targetPath = target.getCanonicalPath();
        if (!targetPath.startsWith(rootPath + File.separator)) {
            throw new IOException("class file path escapes the temporary directory");
        }
        FileOutputStream fos = new FileOutputStream(target);
        try {
            fos.write(classBytes);
        } finally {
            try { fos.close(); } catch (Throwable ignored) {}
        }
    }

    private static void closeLoaderQuietly(URLClassLoader loader) {
        if (loader == null) return;
        try {
            Method close = URLClassLoader.class.getMethod("close", new Class[0]);
            close.invoke(loader, new Object[0]);
        } catch (Throwable ignored) {}
    }

    private static void deleteRecursively(File file) {
        if (file == null) return;
        try {
            if (file.isDirectory()) {
                File[] children = file.listFiles();
                if (children != null) {
                    for (int i = 0; i < children.length; i++) deleteRecursively(children[i]);
                }
            }
            file.delete();
        } catch (Throwable ignored) {}
    }

    // ==================== Formatting helpers ====================

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", cap(message != null && message.length() > 0 ? message : code, MAX_MESSAGE));
    }

    private static String describe(Throwable t) {
        if (t == null) return "unknown error";
        String name;
        String msg;
        try { name = t.getClass().getName(); } catch (Throwable x) { name = "java.lang.Throwable"; }
        try { msg = t.getMessage(); } catch (Throwable x) { msg = null; }
        StringBuilder sb = new StringBuilder();
        sb.append(name);
        if (msg != null && msg.length() > 0) sb.append(": ").append(msg);
        try {
            Throwable cause = t.getCause();
            int depth = 0;
            while (cause != null && cause != t && depth < 3) {
                sb.append(" (cause: ").append(cause.getClass().getName());
                String cm = null;
                try { cm = cause.getMessage(); } catch (Throwable ignored) {}
                if (cm != null && cm.length() > 0) sb.append(": ").append(cm);
                sb.append(")");
                Throwable next;
                try { next = cause.getCause(); } catch (Throwable ignored) { next = null; }
                if (next == cause) break;
                cause = next;
                depth++;
            }
        } catch (Throwable ignored) {}
        return sb.toString();
    }

    private static String cap(String s, int max) {
        if (s == null) return "";
        if (s.length() <= max) return s;
        if (max <= 3) return s.substring(0, max);
        return s.substring(0, max - 3) + "...";
    }

    private static String preview(String s, int max) {
        if (s == null) return "";
        if (s.length() <= max) return s;
        return s.substring(0, max) + "...";
    }
}
