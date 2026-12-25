import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.RandomAccessFile;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Random;
import java.util.TimeZone;

public final class DesktopScreenshotPlugin {
    private static final int DEFAULT_MAX_INLINE_BYTES = 262144;
    private static final int MIN_MAX_INLINE_BYTES = 1024;
    private static final int HARD_MAX_INLINE_BYTES = 524288;
    private static final int BUFFER_SIZE = 65536;
    private static final int D_INDEX = 0;
    private static final int D_ID = 1;
    private static final int D_PRIMARY = 2;
    private static final int D_X = 3;
    private static final int D_Y = 4;
    private static final int D_WIDTH = 5;
    private static final int D_HEIGHT = 6;
    private static final int D_DPI = 7;
    private static final int D_SCALE = 8;
    private static final int D_DPI_SOURCE = 9;
    private static final int E_OS_NAME = 0;
    private static final int E_OS_ARCH = 1;
    private static final int E_HEADLESS = 2;
    private static final int E_DESKTOP_MODULE = 3;
    private static final int E_SUPPORTED = 4;
    private static final int E_AVAILABLE = 5;
    private static final int E_REASON = 6;
    private static final int E_PERMISSION_HINT = 7;
    private static final int E_DPI_SOURCE = 8;
    private static final int E_DISPLAYS = 9;
    private static final int E_DEVICES = 10;
    private static final boolean HAS_NIO;
    private static final Method FILE_TO_PATH;
    private static final Method FILES_MOVE;
    private static final Method FILE_IS_SYMLINK;
    private static final Method FILES_READ_ATTRS;
    private static final Class BASIC_ATTRS_CLASS;
    private static final Method ATTR_IS_SYMLINK;
    private static final Method ATTR_IS_OTHER;
    private static final Method ATTR_IS_REGULAR_FILE;
    private static final Object NOFOLLOW_OPTIONS;
    private static final Object COPY_OPTION_ATOMIC_MOVE;
    private static final Object COPY_OPTION_REPLACE_EXISTING;
    private static final Class COPY_OPTION_CLASS;

    static {
        boolean hasNio = false;
        Method fileToPath = null;
        Method filesMove = null;
        Object atomicMove = null;
        Object replaceExisting = null;
        Class copyOptionClass = null;
        Method fileIsSymlink = null;
        Method filesReadAttrs = null;
        Class basicAttrsClass = null;
        Method attrIsSymlink = null;
        Method attrIsOther = null;
        Method attrIsRegularFile = null;
        Object noFollowOptions = null;
        try {
            Class pathClass = Class.forName("java.nio.file.Path");
            Class filesClass = Class.forName("java.nio.file.Files");
            copyOptionClass = Class.forName("java.nio.file.CopyOption");
            Class standardCopyOption = Class.forName("java.nio.file.StandardCopyOption");
            Class copyOptionArrayClass = Array.newInstance(copyOptionClass, 0).getClass();
            fileToPath = File.class.getMethod("toPath", new Class[0]);
            filesMove = filesClass.getMethod("move", new Class[]{pathClass, pathClass, copyOptionArrayClass});
            atomicMove = Enum.valueOf((Class) standardCopyOption, "ATOMIC_MOVE");
            replaceExisting = Enum.valueOf((Class) standardCopyOption, "REPLACE_EXISTING");
            hasNio = true;
        } catch (Throwable ignored) {
            hasNio = false;
        }
        try {
            Class pathClass = Class.forName("java.nio.file.Path");
            Class filesClass = Class.forName("java.nio.file.Files");
            fileIsSymlink = filesClass.getMethod("isSymbolicLink", new Class[]{pathClass});
            basicAttrsClass = Class.forName("java.nio.file.attribute.BasicFileAttributes");
            Class linkOptionClass = Class.forName("java.nio.file.LinkOption");
            noFollowOptions = Array.newInstance(linkOptionClass, 1);
            Array.set(noFollowOptions, 0, Enum.valueOf((Class) linkOptionClass, "NOFOLLOW_LINKS"));
            filesReadAttrs = filesClass.getMethod("readAttributes",
                    new Class[]{pathClass, Class.class, noFollowOptions.getClass()});
            attrIsSymlink = basicAttrsClass.getMethod("isSymbolicLink", new Class[0]);
            attrIsOther = basicAttrsClass.getMethod("isOther", new Class[0]);
            attrIsRegularFile = basicAttrsClass.getMethod("isRegularFile", new Class[0]);
        } catch (Throwable ignored) {
            filesReadAttrs = null;
            basicAttrsClass = null;
            attrIsSymlink = null;
            attrIsOther = null;
            attrIsRegularFile = null;
            noFollowOptions = null;
        }
        HAS_NIO = hasNio;
        FILE_TO_PATH = fileToPath;
        FILES_MOVE = filesMove;
        FILE_IS_SYMLINK = fileIsSymlink;
        FILES_READ_ATTRS = filesReadAttrs;
        BASIC_ATTRS_CLASS = basicAttrsClass;
        ATTR_IS_SYMLINK = attrIsSymlink;
        ATTR_IS_OTHER = attrIsOther;
        ATTR_IS_REGULAR_FILE = attrIsRegularFile;
        NOFOLLOW_OPTIONS = noFollowOptions;
        COPY_OPTION_CLASS = copyOptionClass;
        COPY_OPTION_ATOMIC_MOVE = atomicMove;
        COPY_OPTION_REPLACE_EXISTING = replaceExisting;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return ctx.length == 1;
        if (!"exec".equals(action) || ctx.length != 3) return false;
        if (ctx[1] instanceof Hashtable && ctx[2] instanceof Hashtable) {
            Hashtable args = flattenArgs((Map) ctx[1]);
            Hashtable legacyOut = new Hashtable();
            runExec(args, legacyOut);
            for (Iterator it = legacyOut.entrySet().iterator(); it.hasNext();) {
                Map.Entry entry = (Map.Entry) it.next();
                Object value = entry.getValue();
                ((Map) ctx[2]).put(String.valueOf(entry.getKey()),
                        value instanceof byte[] ? value : utf8(String.valueOf(value)));
            }
            return true;
        }
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec(flattenArgs((Map) ctx[1]), (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private static Hashtable flattenArgs(Map args) {
        Hashtable out = new Hashtable();
        if (args == null) return out;
        for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            Object value = entry.getValue();
            String key = String.valueOf(entry.getKey());
            if (value instanceof Boolean) {
                out.put(key, utf8(((Boolean) value).booleanValue() ? "1" : "0"));
            } else if (value instanceof List) {
                out.put(key, utf8(joinList((List) value, "allowed_roots".equals(key) ? "\n" : ",")));
            } else if (value instanceof byte[]) {
                out.put(key, value);
            } else if (value != null) {
                out.put(key, utf8(String.valueOf(value)));
            }
        }
        return out;
    }

    private static String joinList(List list, String separator) {
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) out.append(separator);
            Object value = list.get(i);
            if (value instanceof byte[]) {
                try {
                    out.append(new String((byte[]) value, "UTF-8"));
                } catch (Throwable t) {
                    out.append(new String((byte[]) value));
                }
            } else if (value != null) {
                out.append(String.valueOf(value));
            }
        }
        return out.toString();
    }

    private static byte[] utf8(String value) {
        try {
            return value.getBytes("UTF-8");
        } catch (Throwable t) {
            return value.getBytes();
        }
    }

    private static void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        String action = argStr(args, "action", "probe").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "probe";
        if ("probe".equals(action)) {
            handleProbe(out, started);
        } else if ("capture".equals(action)) {
            handleCapture(args, out, started);
        } else {
            failCapture(out, "invalid_input", "unsupported action: " + action, "", started);
        }
    }

    private static void handleProbe(Map out, long started) {
        Object[] env = inspectEnvironment();
        boolean available = envBool(env, E_AVAILABLE);
        List displays = envDisplays(env);
        out.put("ok", "1");
        out.put("action", "probe");
        out.put("runtime", "java");
        out.put("language_version", safeProperty("java.version"));
        out.put("os_name", envString(env, E_OS_NAME));
        out.put("os_arch", envString(env, E_OS_ARCH));
        out.put("supported", envBool(env, E_SUPPORTED) ? "1" : "0");
        out.put("available", available ? "1" : "0");
        out.put("reason_code", envString(env, E_REASON));
        out.put("headless", envBool(env, E_HEADLESS) ? "1" : "0");
        out.put("desktop_module_present", envBool(env, E_DESKTOP_MODULE) ? "1" : "0");
        out.put("session_state", available ? "interactive" : "unavailable");
        out.put("display_count", String.valueOf(displays.size()));
        out.put("displays_json", displaysJson(displays));
        out.put("dpi_source", envString(env, E_DPI_SOURCE));
        out.put("permission_hint", envString(env, E_PERMISSION_HINT));
        out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
    }

    private static void handleCapture(Map args, Map out, long started) {
        String target = argStr(args, "target", "primary").trim().toLowerCase(Locale.ENGLISH);
        if (!"primary".equals(target) && !"all".equals(target) && !"display".equals(target)) {
            failCapture(out, "invalid_input", "target must be primary, all, or display", "", started);
            return;
        }
        int displayIndex;
        try {
            displayIndex = Integer.parseInt(argStr(args, "display_index", "0").trim());
        } catch (Throwable t) {
            failCapture(out, "invalid_input", "display_index must be an integer from 0 to 32", "", started);
            return;
        }
        if (displayIndex < 0 || displayIndex > 32) {
            failCapture(out, "invalid_input", "display_index must be an integer from 0 to 32", "", started);
            return;
        }
        int inlineValue = parseBoolArg(args, "inline", true);
        if (inlineValue < 0) {
            failCapture(out, "invalid_input", "inline must be a boolean", "", started);
            return;
        }
        int overwriteValue = parseBoolArg(args, "overwrite", false);
        if (overwriteValue < 0) {
            failCapture(out, "invalid_input", "overwrite must be a boolean", "", started);
            return;
        }
        boolean inline = inlineValue == 1;
        boolean overwrite = overwriteValue == 1;
        int maxInlineBytes;
        try {
            maxInlineBytes = Integer.parseInt(argStr(args, "max_inline_bytes",
                    String.valueOf(DEFAULT_MAX_INLINE_BYTES)).trim());
        } catch (Throwable t) {
            failCapture(out, "invalid_input", "max_inline_bytes must be an integer from 1024 to 524288", "", started);
            return;
        }
        if (maxInlineBytes < MIN_MAX_INLINE_BYTES || maxInlineBytes > HARD_MAX_INLINE_BYTES) {
            failCapture(out, "invalid_input", "max_inline_bytes must be an integer from 1024 to 524288", "", started);
            return;
        }
        String outputPath = argStr(args, "output_path", "").trim();
        List allowedRoots = parseAllowedRoots(argStr(args, "allowed_roots", ""));
        for (int i = 0; i < allowedRoots.size(); i++) {
            String invalid = validateAllowedRootPath((String) allowedRoots.get(i));
            if (invalid != null) {
                failCapture(out, "invalid_input", "invalid allowed_roots entry: " + invalid, "", started);
                return;
            }
        }
        boolean temporary = false;
        File rawOutput;
        File outputFile;
        List normalizedRoots;
        String[] pathFailure = new String[3];
        try {
            if (outputPath.length() == 0) {
                if (allowedRoots.size() > 0) {
                    failCapture(out, "permission_denied", "output_path is required when allowed_roots is configured",
                            "path_required_for_allowed_roots", started);
                    return;
                }
                outputPath = createTemporaryPath();
                temporary = true;
            }
            String invalid = validateFilePath(outputPath);
            if (invalid != null) {
                failCapture(out, "invalid_input", invalid, "", started);
                return;
            }
            rawOutput = new File(outputPath);
            if (!rawOutput.isAbsolute()) rawOutput = rawOutput.getAbsoluteFile();
            rawOutput = lexicalAbsoluteFile(rawOutput);
            if (!ensureNoSymlinkComponents(rawOutput, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            outputFile = rawOutput.getCanonicalFile();
            if (!ensureNoSymlinkComponents(outputFile, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            normalizedRoots = normalizeRoots(allowedRoots, pathFailure);
            if (normalizedRoots == null) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            if (allowedRoots.size() > 0
                    && !withinAny(normalizeForCompare(outputFile.getPath()), normalizedRoots)) {
                failCapture(out, "permission_denied", "output_path is outside allowed_roots",
                        "path_outside_allowed_roots", started);
                return;
            }
        } catch (Throwable t) {
            failCapture(out, "invalid_input", "invalid output_path: " + describeError(t), "", started);
            return;
        }
        Object[] env = inspectEnvironment();
        if (!envBool(env, E_DESKTOP_MODULE)) {
            failCapture(out, "capability_unavailable", "java.desktop module is unavailable",
                    "desktop_module_missing", started);
            return;
        }
        if (envBool(env, E_HEADLESS)) {
            failCapture(out, "capability_unavailable", "JVM is headless", "headless_jvm", started);
            return;
        }
        if (!envBool(env, E_AVAILABLE)) {
            String reason = envString(env, E_REASON);
            if (reason.length() == 0) reason = "no_graphics_environment";
            failCapture(out, "capability_unavailable", "graphical environment is unavailable", reason, started);
            return;
        }
        List displays = envDisplays(env);
        String[] selection;
        if ("display".equals(target)) {
            if (displayIndex < 0 || displayIndex >= displays.size()) {
                failCapture(out, "display_not_found", "display index " + displayIndex + " was not found", "", started);
                return;
            }
            selection = (String[]) displays.get(displayIndex);
        } else if ("primary".equals(target)) {
            selection = findPrimary(displays);
            if (selection == null) {
                failCapture(out, "display_not_found", "primary display was not found", "", started);
                return;
            }
            displayIndex = parseInt(selection[D_INDEX], 0);
        } else {
            selection = unionDisplays(displays);
            if (selection == null) {
                failCapture(out, "display_not_found", "no displays are available", "", started);
                return;
            }
            displayIndex = -1;
        }
        File parent = outputFile.getParentFile();
        try {
            if (!ensureNoSymlinkComponents(rawOutput, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            if (parent != null && !ensureNoSymlinkComponents(parent, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            if (parent != null && !parent.exists()) {
                if (!parent.mkdirs() && !parent.isDirectory()) {
                    failCapture(out, "io_error", "failed to create output parent directory: " + parent.getPath(), "", started);
                    return;
                }
            }
            if (parent != null && !parent.isDirectory()) {
                failCapture(out, "io_error", "output parent is not a directory: " + parent.getPath(), "", started);
                return;
            }
            if (!ensureNoSymlinkComponents(rawOutput, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            if (parent != null && !ensureNoSymlinkComponents(parent, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            if (!ensureNoSymlinkComponents(outputFile, pathFailure)) {
                failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                return;
            }
            File resolvedOutput = rawOutput.getCanonicalFile();
            if (!normalizeForCompare(resolvedOutput.getPath()).equals(normalizeForCompare(outputFile.getPath()))) {
                failCapture(out, "permission_denied", "output_path resolution changed during path preparation", "", started);
                return;
            }
            if (allowedRoots.size() > 0) {
                normalizedRoots = normalizeRoots(allowedRoots, pathFailure);
                if (normalizedRoots == null) {
                    failCapture(out, pathFailure[0], pathFailure[1], pathFailure[2], started);
                    return;
                }
                if (!withinAny(normalizeForCompare(resolvedOutput.getPath()), normalizedRoots)) {
                    failCapture(out, "permission_denied", "output_path is outside allowed_roots",
                            "path_outside_allowed_roots", started);
                    return;
                }
            }
            if (outputFile.exists()) {
                if (!overwrite) {
                    failCapture(out, "already_exists", "output file already exists: " + outputFile.getPath(), "", started);
                    return;
                }
                if (!isRegularFileNoFollow(outputFile) || isSymlink(outputFile)) {
                    failCapture(out, "invalid_input",
                            "overwrite only permits replacing a regular file: " + outputFile.getPath(), "", started);
                    return;
                }
            }
        } catch (Throwable t) {
            failCapture(out, isPermissionIo(t) ? "permission_denied" : "io_error",
                    "failed to prepare output path: " + describeError(t), "", started);
            return;
        }
        File partFile = new File(parent == null ? new File(".") : parent,
                "." + outputFile.getName() + "." + Long.toHexString(System.nanoTime()) + ".part");
        try {
            Object image = captureImage(target, selection, env);
            int width = intCall(image, "getWidth");
            int height = intCall(image, "getHeight");
            writePng(image, partFile);
            syncFile(partFile);
            moveIntoPlace(partFile, outputFile, overwrite);
            long fileSize = outputFile.length();
            String sha256 = sha256Hex(outputFile);
            boolean inlineIncluded = false;
            String skipReason = "";
            String base64 = "";
            if (!inline) {
                skipReason = "inline_disabled";
            } else if (fileSize > (long) maxInlineBytes) {
                skipReason = "image_exceeds_max_inline_bytes";
            } else {
                base64 = encodeBase64(readAllBytes(outputFile));
                inlineIncluded = true;
            }
            out.put("ok", "1");
            out.put("action", "capture");
            out.put("runtime", "java");
            out.put("reason_code", "");
            out.put("target", target);
            out.put("display_index", String.valueOf(displayIndex));
            out.put("path", outputFile.getPath());
            out.put("temporary", temporary ? "1" : "0");
            out.put("width", String.valueOf(width));
            out.put("height", String.valueOf(height));
            out.put("dpi", selection[D_DPI]);
            out.put("scale_factor", selection[D_SCALE]);
            out.put("dpi_source", selection[D_DPI_SOURCE]);
            out.put("mime_type", "image/png");
            out.put("file_size", String.valueOf(fileSize));
            out.put("sha256", sha256);
            out.put("inline_included", inlineIncluded ? "1" : "0");
            out.put("inline_skipped_reason", skipReason);
            out.put("max_inline_bytes", String.valueOf(maxInlineBytes));
            if (inlineIncluded) out.put("image_base64", base64);
            out.put("captured_at", isoNow());
            out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            out.remove("error_code");
            out.remove("error_message");
        } catch (Throwable t) {
            deleteQuietly(partFile);
            Throwable root = unwrap(t);
            String message = describeError(root);
            String lower = message.toLowerCase(Locale.ENGLISH);
            if (lower.indexOf("permission") >= 0 || lower.indexOf("access denied") >= 0
                    || lower.indexOf("not authorized") >= 0 || lower.indexOf("tcc") >= 0) {
                failCapture(out, "permission_denied", message, "screen_capture_permission_denied", started);
            } else if (lower.indexOf("headless") >= 0) {
                failCapture(out, "capability_unavailable", message, "headless_jvm", started);
            } else if (lower.indexOf("x11") >= 0 || (lower.indexOf("display") >= 0 && lower.indexOf("capture") < 0)) {
                failCapture(out, "capability_unavailable", message, "no_display", started);
            } else if (root instanceof IOException) {
                failCapture(out, isPermissionIo(root) ? "permission_denied" : "io_error", message, "", started);
            } else {
                failCapture(out, "capture_failed", message, "", started);
            }
        } finally {
            deleteQuietly(partFile);
        }
    }

    private static Object captureImage(String target, String[] selection, Object[] env) throws Throwable {
        Class rectangleClass = Class.forName("java.awt.Rectangle");
        Constructor rectangleCtor = rectangleClass.getConstructor(new Class[]{
                Integer.TYPE, Integer.TYPE, Integer.TYPE, Integer.TYPE});
        Object rectangle = rectangleCtor.newInstance(new Object[]{
                Integer.valueOf(parseInt(selection[D_X], 0)),
                Integer.valueOf(parseInt(selection[D_Y], 0)),
                Integer.valueOf(parseInt(selection[D_WIDTH], 0)),
                Integer.valueOf(parseInt(selection[D_HEIGHT], 0))});
        Class robotClass = Class.forName("java.awt.Robot");
        Object robot;
        if ("all".equals(target)) {
            robot = robotClass.getConstructor(new Class[0]).newInstance(new Object[0]);
        } else {
            List devices = (List) env[E_DEVICES];
            int selectedIndex = parseInt(selection[D_INDEX], 0);
            Object device = devices.size() > 0
                    ? devices.get(Math.max(0, Math.min(selectedIndex, devices.size() - 1))) : null;
            robot = createRobot(robotClass, device);
        }
        Method capture = robotClass.getMethod("createScreenCapture", new Class[]{rectangleClass});
        return invoke(capture, robot, new Object[]{rectangle});
    }

    private static Object createRobot(Class robotClass, Object device) throws Throwable {
        if (device != null) {
            try {
                Constructor deviceCtor = robotClass.getConstructor(new Class[]{Class.forName("java.awt.GraphicsDevice")});
                return deviceCtor.newInstance(new Object[]{device});
            } catch (NoSuchMethodException ignored) {
            }
        }
        return robotClass.getConstructor(new Class[0]).newInstance(new Object[0]);
    }

    private static void writePng(Object image, File file) throws Throwable {
        FileOutputStream out = new FileOutputStream(file);
        boolean ok = false;
        try {
            Class imageClass = Class.forName("java.awt.image.RenderedImage");
            Class imageIoClass = Class.forName("javax.imageio.ImageIO");
            Method write = imageIoClass.getMethod("write", new Class[]{imageClass, String.class, OutputStream.class});
            Object result = invoke(write, null, new Object[]{image, "png", out});
            if (result instanceof Boolean && !((Boolean) result).booleanValue()) {
                throw new IOException("ImageIO did not find a PNG writer");
            }
            out.flush();
            ok = true;
        } finally {
            try {
                out.close();
            } catch (Throwable ignored) {
            }
            if (!ok) deleteQuietly(file);
        }
    }

    private static void syncFile(File file) throws IOException {
        RandomAccessFile out = new RandomAccessFile(file, "rw");
        try {
            out.getFD().sync();
        } finally {
            out.close();
        }
    }

    private static void moveIntoPlace(File part, File target, boolean overwrite) throws IOException {
        if (overwrite) {
            if (tryNioMove(part, target, true)) return;
            if (part.renameTo(target)) return;
            if (target.exists() && !target.delete()) {
                throw new IOException("cannot replace existing target: " + target.getPath());
            }
            if (!part.renameTo(target)) {
                throw new IOException("cannot move temporary file into place: " + target.getPath());
            }
            return;
        }
        if (target.exists()) throw new IOException("target already exists: " + target.getPath());
        if (tryNioMove(part, target, false)) return;
        if (!part.renameTo(target)) {
            throw new IOException("cannot move temporary file into place: " + target.getPath());
        }
    }

    private static boolean tryNioMove(File source, File target, boolean overwrite) {
        if (!HAS_NIO || FILE_TO_PATH == null || FILES_MOVE == null) return false;
        try {
            Object sourcePath = invoke(FILE_TO_PATH, source, new Object[0]);
            Object targetPath = invoke(FILE_TO_PATH, target, new Object[0]);
            Object options;
            if (overwrite) {
                options = Array.newInstance(COPY_OPTION_CLASS, 2);
                Array.set(options, 0, COPY_OPTION_ATOMIC_MOVE);
                Array.set(options, 1, COPY_OPTION_REPLACE_EXISTING);
            } else {
                options = Array.newInstance(COPY_OPTION_CLASS, 1);
                Array.set(options, 0, COPY_OPTION_ATOMIC_MOVE);
            }
            invoke(FILES_MOVE, null, new Object[]{sourcePath, targetPath, options});
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static Object[] inspectEnvironment() {
        Object[] env = new Object[11];
        env[E_OS_NAME] = safeProperty("os.name");
        env[E_OS_ARCH] = safeProperty("os.arch");
        env[E_HEADLESS] = Boolean.valueOf(isJvmHeadless());
        boolean modulePresent = isPresent("java.awt.GraphicsEnvironment")
                && isPresent("java.awt.Robot") && isPresent("javax.imageio.ImageIO");
        env[E_DESKTOP_MODULE] = Boolean.valueOf(modulePresent);
        env[E_SUPPORTED] = Boolean.FALSE;
        env[E_AVAILABLE] = Boolean.FALSE;
        env[E_REASON] = "";
        env[E_PERMISSION_HINT] = buildPermissionHint();
        env[E_DPI_SOURCE] = "unknown";
        env[E_DISPLAYS] = new ArrayList();
        env[E_DEVICES] = new ArrayList();
        if (!modulePresent) {
            env[E_REASON] = "desktop_module_missing";
            return env;
        }
        boolean headless = envBool(env, E_HEADLESS) || isRuntimeHeadless();
        env[E_HEADLESS] = Boolean.valueOf(headless);
        if (envBool(env, E_HEADLESS)) {
            env[E_REASON] = "headless_jvm";
            return env;
        }
        if (isLinux() && isBlank(safeEnv("DISPLAY")) && isBlank(safeEnv("WAYLAND_DISPLAY"))) {
            env[E_REASON] = "no_display";
            return env;
        }
        try {
            Class geClass = Class.forName("java.awt.GraphicsEnvironment");
            Object ge = invokeStatic(geClass, "getLocalGraphicsEnvironment");
            Object defaultDevice = invoke(geClass.getMethod("getDefaultScreenDevice", new Class[0]), ge, new Object[0]);
            Object devicesArray = invoke(geClass.getMethod("getScreenDevices", new Class[0]), ge, new Object[0]);
            int count = devicesArray == null ? 0 : Array.getLength(devicesArray);
            List displays = (List) env[E_DISPLAYS];
            List devices = (List) env[E_DEVICES];
            for (int i = 0; i < count; i++) {
                Object device = Array.get(devicesArray, i);
                devices.add(device);
                displays.add(readDisplay(device, defaultDevice, i));
            }
            if (count == 0) {
                env[E_REASON] = "no_display";
                return env;
            }
            env[E_SUPPORTED] = Boolean.TRUE;
            env[E_AVAILABLE] = Boolean.TRUE;
            String[] primary = findPrimary(displays);
            if (primary != null) env[E_DPI_SOURCE] = primary[D_DPI_SOURCE];
        } catch (Throwable t) {
            Throwable root = unwrap(t);
            String msg = describeError(root).toLowerCase(Locale.ENGLISH);
            if (msg.indexOf("headless") >= 0) {
                env[E_HEADLESS] = Boolean.TRUE;
                env[E_REASON] = "headless_jvm";
            } else if (msg.indexOf("x11") >= 0 || msg.indexOf("display") >= 0) {
                env[E_REASON] = "no_display";
            } else {
                env[E_REASON] = "no_graphics_environment";
            }
        }
        return env;
    }

    private static String[] readDisplay(Object device, Object defaultDevice, int index) {
        String[] d = new String[10];
        d[D_INDEX] = String.valueOf(index);
        d[D_ID] = "display-" + index;
        d[D_PRIMARY] = defaultDevice != null && defaultDevice.equals(device) ? "1" : "0";
        d[D_X] = "0";
        d[D_Y] = "0";
        d[D_WIDTH] = "0";
        d[D_HEIGHT] = "0";
        int dpi = readSystemDpi();
        d[D_DPI] = String.valueOf(dpi);
        d[D_SCALE] = formatScale(dpi);
        d[D_DPI_SOURCE] = hasToolkitResolution() ? "awt_toolkit" : "system_default";
        try {
            d[D_ID] = stringCall(device, "getIDstring");
        } catch (Throwable ignored) {
        }
        try {
            Object configuration = call(device, "getDefaultConfiguration", new Object[0]);
            Object bounds = call(configuration, "getBounds", new Object[0]);
            d[D_X] = String.valueOf(intCall(bounds, "getX"));
            d[D_Y] = String.valueOf(intCall(bounds, "getY"));
            d[D_WIDTH] = String.valueOf(intCall(bounds, "getWidth"));
            d[D_HEIGHT] = String.valueOf(intCall(bounds, "getHeight"));
            try {
                Object transform = call(configuration, "getDefaultTransform", new Object[0]);
                double scale = Math.max(doubleCall(transform, "getScaleX"), doubleCall(transform, "getScaleY"));
                if (scale > 0.0) {
                    d[D_SCALE] = String.valueOf(scale);
                    if (Math.abs(scale - 1.0) > 0.01 && Math.abs((((double) dpi) / 96.0) - scale) > 0.05) {
                        d[D_DPI] = String.valueOf((int) Math.round(96.0 * scale));
                        d[D_DPI_SOURCE] = "awt_transform";
                    }
                }
            } catch (Throwable ignored) {
            }
            if (parseInt(d[D_WIDTH], 0) <= 0 || parseInt(d[D_HEIGHT], 0) <= 0) {
                Object mode = call(device, "getDisplayMode", new Object[0]);
                d[D_WIDTH] = String.valueOf(intCall(mode, "getWidth"));
                d[D_HEIGHT] = String.valueOf(intCall(mode, "getHeight"));
            }
        } catch (Throwable ignored) {
        }
        return d;
    }

    private static int readSystemDpi() {
        try {
            Class toolkitClass = Class.forName("java.awt.Toolkit");
            Object toolkit = invokeStatic(toolkitClass, "getDefaultToolkit");
            Object resolution = invoke(toolkitClass.getMethod("getScreenResolution", new Class[0]), toolkit, new Object[0]);
            if (resolution instanceof Number) {
                int dpi = ((Number) resolution).intValue();
                if (dpi > 0) return dpi;
            }
        } catch (Throwable ignored) {
        }
        return 96;
    }

    private static boolean hasToolkitResolution() {
        try {
            Class toolkitClass = Class.forName("java.awt.Toolkit");
            Object toolkit = invokeStatic(toolkitClass, "getDefaultToolkit");
            Object resolution = invoke(toolkitClass.getMethod("getScreenResolution", new Class[0]), toolkit, new Object[0]);
            return resolution instanceof Number && ((Number) resolution).intValue() > 0;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String formatScale(int dpi) {
        double scale = dpi <= 0 ? 1.0 : ((double) dpi) / 96.0;
        return String.valueOf(scale);
    }

    private static String[] findPrimary(List displays) {
        for (int i = 0; i < displays.size(); i++) {
            String[] d = (String[]) displays.get(i);
            if ("1".equals(d[D_PRIMARY])) return d;
        }
        return displays.size() > 0 ? (String[]) displays.get(0) : null;
    }

    private static String[] unionDisplays(List displays) {
        if (displays.size() == 0) return null;
        String[] first = (String[]) displays.get(0);
        int minX = parseInt(first[D_X], 0);
        int minY = parseInt(first[D_Y], 0);
        int maxX = minX + parseInt(first[D_WIDTH], 0);
        int maxY = minY + parseInt(first[D_HEIGHT], 0);
        for (int i = 1; i < displays.size(); i++) {
            String[] d = (String[]) displays.get(i);
            int x = parseInt(d[D_X], 0);
            int y = parseInt(d[D_Y], 0);
            minX = Math.min(minX, x);
            minY = Math.min(minY, y);
            maxX = Math.max(maxX, x + parseInt(d[D_WIDTH], 0));
            maxY = Math.max(maxY, y + parseInt(d[D_HEIGHT], 0));
        }
        String[] primary = findPrimary(displays);
        String[] result = new String[10];
        result[D_INDEX] = "-1";
        result[D_ID] = "all";
        result[D_PRIMARY] = "0";
        result[D_X] = String.valueOf(minX);
        result[D_Y] = String.valueOf(minY);
        result[D_WIDTH] = String.valueOf(maxX - minX);
        result[D_HEIGHT] = String.valueOf(maxY - minY);
        result[D_DPI] = primary != null ? primary[D_DPI] : "96";
        result[D_SCALE] = primary != null ? primary[D_SCALE] : "1.0";
        result[D_DPI_SOURCE] = primary != null ? primary[D_DPI_SOURCE] : "system_default";
        return result;
    }

    private static String displaysJson(List displays) {
        StringBuilder sb = new StringBuilder();
        sb.append('[');
        for (int i = 0; i < displays.size(); i++) {
            if (i > 0) sb.append(',');
            String[] d = (String[]) displays.get(i);
            sb.append('{');
            appendJsonField(sb, "index", parseInt(d[D_INDEX], 0), true);
            appendJsonString(sb, "id", d[D_ID], false);
            appendJsonNumber(sb, "primary", "1".equals(d[D_PRIMARY]) ? 1 : 0, false);
            appendJsonNumber(sb, "x", parseInt(d[D_X], 0), false);
            appendJsonNumber(sb, "y", parseInt(d[D_Y], 0), false);
            appendJsonNumber(sb, "width", parseInt(d[D_WIDTH], 0), false);
            appendJsonNumber(sb, "height", parseInt(d[D_HEIGHT], 0), false);
            appendJsonNumber(sb, "dpi", parseInt(d[D_DPI], 0), false);
            appendJsonString(sb, "scale_factor", d[D_SCALE], false);
            appendJsonString(sb, "dpi_source", d[D_DPI_SOURCE], false);
            sb.append('}');
        }
        sb.append(']');
        return sb.toString();
    }

    private static void appendJsonField(StringBuilder sb, String key, int value, boolean first) {
        appendJsonNumber(sb, key, value, first);
    }

    private static void appendJsonNumber(StringBuilder sb, String key, int value, boolean first) {
        if (!first) sb.append(',');
        sb.append('"').append(escapeJson(key)).append("\":").append(value);
    }

    private static void appendJsonString(StringBuilder sb, String key, String value, boolean first) {
        if (!first) sb.append(',');
        sb.append('"').append(escapeJson(key)).append("\":\"");
        sb.append(escapeJson(value == null ? "" : value)).append('"');
    }

    private static String escapeJson(String value) {
        if (value == null) return "";
        StringBuilder sb = new StringBuilder(value.length() + 8);
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '\\': sb.append("\\\\"); break;
                case '"': sb.append("\\\""); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        sb.append("\\u");
                        String hex = Integer.toHexString(c);
                        for (int j = hex.length(); j < 4; j++) sb.append('0');
                        sb.append(hex);
                    } else {
                        sb.append(c);
                    }
            }
        }
        return sb.toString();
    }

    private static boolean isJvmHeadless() {
        String prop = System.getProperty("java.awt.headless", "");
        return "true".equalsIgnoreCase(prop);
    }

    private static boolean isRuntimeHeadless() {
        try {
            Class geClass = Class.forName("java.awt.GraphicsEnvironment");
            Object result = invokeStatic(geClass, "isHeadless");
            return result instanceof Boolean && ((Boolean) result).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isPresent(String className) {
        try {
            Class.forName(className, false, DesktopScreenshotPlugin.class.getClassLoader());
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static boolean isLinux() {
        return safeProperty("os.name").toLowerCase(Locale.ENGLISH).indexOf("linux") >= 0;
    }

    private static boolean isMac() {
        String lower = safeProperty("os.name").toLowerCase(Locale.ENGLISH);
        return lower.indexOf("mac") >= 0 || lower.indexOf("darwin") >= 0;
    }

    private static boolean isWindows() {
        return safeProperty("os.name").toLowerCase(Locale.ENGLISH).indexOf("win") >= 0;
    }

    private static String createTemporaryPath() throws IOException {
        File tmp = new File(System.getProperty("java.io.tmpdir", "."));
        String name = "nn-desktop-" + Long.toHexString(System.currentTimeMillis())
                + "-" + Long.toHexString(System.nanoTime())
                + "-" + Integer.toHexString(new Random().nextInt()) + ".png";
        return new File(tmp, name).getCanonicalPath();
    }

    private static String validateControlChars(String path) {
        if (path == null || path.length() == 0) return "path is empty";
        for (int i = 0; i < path.length(); i++) {
            char c = path.charAt(i);
            if (c < 0x20 || c == 0x7f) return "path contains control characters";
        }
        if (path.trim().length() == 0) return "path is empty";
        return null;
    }

    private static String validateFilePath(String path) {
        String control = validateControlChars(path);
        if (control != null) return control;
        if (path.endsWith("/") || path.endsWith("\\")) {
            return "path must name a file";
        }
        if (isWindows() && isWindowsDevicePath(path)) {
            return "device paths are not permitted";
        }
        int slash = Math.max(path.lastIndexOf('/'), path.lastIndexOf('\\'));
        String base = slash >= 0 ? path.substring(slash + 1) : path;
        if (base.length() == 0 || ".".equals(base) || "..".equals(base)) {
            return "path has an invalid filename";
        }
        if (isWindows()) {
            if (base.endsWith(".") || base.endsWith(" ")) {
                return "Windows filenames cannot end with a dot or space";
            }
            if (hasInvalidWindowsFilenameChars(base)) {
                return "path contains invalid Windows filename characters";
            }
            if (isReservedWindowsName(base)) {
                return "path uses a reserved Windows filename";
            }
        }
        return null;
    }

    private static String validateAllowedRootPath(String path) {
        String control = validateControlChars(path);
        if (control != null) return control;
        if (isWindows() && isWindowsDevicePath(path)) {
            return "device paths are not permitted";
        }
        if (isRootPath(path)) return null;
        String trimmed = path;
        while (trimmed.length() > 1 && (trimmed.endsWith("/") || trimmed.endsWith("\\"))) {
            trimmed = trimmed.substring(0, trimmed.length() - 1);
        }
        if (isWindows()) {
            String normalized = trimmed.replace('/', '\\');
            String[] parts = normalized.split("\\\\");
            for (int i = 0; i < parts.length; i++) {
                String part = parts[i];
                if (part.length() == 0) continue;
                if (i == 0 && part.length() == 2 && part.charAt(1) == ':') continue;
                if (".".equals(part) || "..".equals(part)) continue;
                if (part.endsWith(".") || part.endsWith(" ")) {
                    return "Windows path segments cannot end with a dot or space";
                }
                if (hasInvalidWindowsFilenameChars(part)) {
                    return "path contains invalid Windows filename characters";
                }
            }
        }
        return null;
    }

    private static boolean isWindowsDevicePath(String path) {
        return path.startsWith("\\\\.\\") || path.startsWith("\\\\?\\")
                || path.startsWith("//./") || path.startsWith("//?/");
    }

    private static boolean hasInvalidWindowsFilenameChars(String value) {
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (c == '<' || c == '>' || c == ':' || c == '"' || c == '/' || c == '\\'
                    || c == '|' || c == '?' || c == '*') {
                return true;
            }
        }
        return false;
    }

    private static boolean isReservedWindowsName(String base) {
        String stem = base;
        int dot = stem.indexOf('.');
        if (dot >= 0) stem = stem.substring(0, dot);
        stem = stem.trim();
        String[] reserved = {
                "CON", "PRN", "AUX", "NUL",
                "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
                "COM\u00b9", "COM\u00b2", "COM\u00b3",
                "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
                "LPT\u00b9", "LPT\u00b2", "LPT\u00b3"
        };
        for (int i = 0; i < reserved.length; i++) {
            if (reserved[i].equalsIgnoreCase(stem)) return true;
        }
        return false;
    }

    private static boolean isRootPath(String path) {
        if ("/".equals(path) || "\\".equals(path)) return true;
        if (isWindows() && path.length() == 3 && path.charAt(1) == ':'
                && (path.charAt(2) == '/' || path.charAt(2) == '\\')) {
            return true;
        }
        return isWindows() && path.length() == 2 && path.charAt(1) == ':';
    }

    private static List parseAllowedRoots(String raw) {
        List roots = new ArrayList();
        if (raw == null) return roots;
        String[] lines = raw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() > 0) roots.add(line);
        }
        return roots;
    }

    private static List normalizeRoots(List rawRoots, String[] failure) {
        List out = new ArrayList();
        for (int i = 0; i < rawRoots.size(); i++) {
            String root = (String) rawRoots.get(i);
            String invalid = validateAllowedRootPath(root);
            if (invalid != null) {
                failure[0] = "invalid_input";
                failure[1] = "invalid allowed_roots entry: " + invalid;
                failure[2] = "";
                return null;
            }
            try {
                File f = new File(root);
                if (!f.isAbsolute()) f = f.getAbsoluteFile();
                f = lexicalAbsoluteFile(f);
                if (!ensureNoSymlinkComponents(f, failure)) return null;
                File canonical = f.getCanonicalFile();
                if (!ensureNoSymlinkComponents(canonical, failure)) return null;
                out.add(normalizeForCompare(canonical.getPath()));
            } catch (Throwable t) {
                failure[0] = "io_error";
                failure[1] = "cannot resolve allowed_roots entry: " + describeError(t);
                failure[2] = "";
                return null;
            }
        }
        return out;
    }

    private static File lexicalAbsoluteFile(File file) {
        String abs = file.getAbsoluteFile().getPath();
        if (isWindows()) abs = abs.replace('\\', '/');
        String prefix = "";
        String rest = abs;
        if (isWindows() && abs.length() >= 2 && abs.charAt(1) == ':') {
            prefix = abs.substring(0, 2);
            rest = abs.substring(2);
            if (rest.startsWith("/")) prefix = prefix + "/";
        } else if (abs.startsWith("//")) {
            prefix = "//";
            rest = abs.substring(2);
        } else if (abs.startsWith("/")) {
            prefix = "/";
            rest = abs.substring(1);
        }
        String[] segments = rest.split("/");
        List kept = new ArrayList();
        for (int i = 0; i < segments.length; i++) {
            String segment = segments[i];
            if (segment.length() == 0 || ".".equals(segment)) continue;
            if ("..".equals(segment)) {
                if (kept.size() > 0) kept.remove(kept.size() - 1);
                continue;
            }
            kept.add(segment);
        }
        StringBuilder normalized = new StringBuilder(prefix);
        for (int i = 0; i < kept.size(); i++) {
            if (normalized.length() > 0 && normalized.charAt(normalized.length() - 1) != '/') {
                normalized.append('/');
            }
            normalized.append((String) kept.get(i));
        }
        if (normalized.length() == 0) normalized.append('.');
        return new File(normalized.toString()).getAbsoluteFile();
    }

    private static boolean ensureNoSymlinkComponents(File file, String[] failure) {
        if (file == null) return true;
        File current = file.getAbsoluteFile();
        while (current != null) {
            if (isSymlink(current)) {
                failure[0] = "permission_denied";
                failure[1] = "symlink or reparse point traversal is not permitted: " + current.getPath();
                failure[2] = "";
                return false;
            }
            current = current.getParentFile();
        }
        return true;
    }

    private static boolean isSymlink(File file) {
        try {
            File abs = file.getAbsoluteFile();
            if (FILE_TO_PATH != null && FILE_IS_SYMLINK != null) {
                Object path = invoke(FILE_TO_PATH, abs, new Object[0]);
                Object symResult = invoke(FILE_IS_SYMLINK, null, new Object[]{path});
                if (symResult instanceof Boolean && ((Boolean) symResult).booleanValue()) {
                    return true;
                }
                if (FILES_READ_ATTRS != null && BASIC_ATTRS_CLASS != null && NOFOLLOW_OPTIONS != null) {
                    try {
                        Object attrs = invoke(FILES_READ_ATTRS, null,
                                new Object[]{path, BASIC_ATTRS_CLASS, NOFOLLOW_OPTIONS});
                        Object isSym = ATTR_IS_SYMLINK != null
                                ? invoke(ATTR_IS_SYMLINK, attrs, new Object[0]) : null;
                        if (isSym instanceof Boolean && ((Boolean) isSym).booleanValue()) {
                            return true;
                        }
                        if (isWindows() && ATTR_IS_OTHER != null) {
                            // OpenJDK WindowsFileAttributes.isOther() is true for NTFS junctions, reparse points, and devices.
                            Object isOther = invoke(ATTR_IS_OTHER, attrs, new Object[0]);
                            if (isOther instanceof Boolean && ((Boolean) isOther).booleanValue()) {
                                return true;
                            }
                        }
                    } catch (Throwable ignored) {
                        return false;
                    }
                }
                return false;
            }
            String name = abs.getName();
            if (name == null || name.length() == 0 || ".".equals(name) || "..".equals(name)) return false;
            File parent = abs.getParentFile();
            if (parent == null) return false;
            String canonical = abs.getCanonicalPath();
            String expected = new File(parent.getCanonicalFile(), name).getPath();
            return !normalizeForCompare(canonical).equals(normalizeForCompare(expected));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isRegularFileNoFollow(File file) {
        if (file == null) return false;
        if (FILE_TO_PATH != null && FILES_READ_ATTRS != null && BASIC_ATTRS_CLASS != null
                && NOFOLLOW_OPTIONS != null && ATTR_IS_REGULAR_FILE != null) {
            try {
                Object path = invoke(FILE_TO_PATH, file.getAbsoluteFile(), new Object[0]);
                Object attrs = invoke(FILES_READ_ATTRS, null,
                        new Object[]{path, BASIC_ATTRS_CLASS, NOFOLLOW_OPTIONS});
                Object regular = invoke(ATTR_IS_REGULAR_FILE, attrs, new Object[0]);
                return regular instanceof Boolean && ((Boolean) regular).booleanValue();
            } catch (Throwable ignored) {
                return false;
            }
        }
        return file.isFile();
    }

    private static String normalizeForCompare(String path) {
        if (path == null) return "";
        String p = File.separatorChar == '/' ? path : path.replace(File.separatorChar, '/');
        if (isWindows()) p = p.toLowerCase(Locale.ENGLISH);
        while (p.length() > 1 && p.charAt(p.length() - 1) == '/') {
            if (p.length() == 3 && p.charAt(1) == ':') break;
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean withinOrEqual(String child, String root) {
        if (child.equals(root)) return true;
        if (root.length() == 0) return false;
        if (root.charAt(root.length() - 1) == '/') return child.startsWith(root);
        return child.startsWith(root + "/");
    }

    private static boolean withinAny(String child, List roots) {
        for (int i = 0; i < roots.size(); i++) {
            if (withinOrEqual(child, (String) roots.get(i))) return true;
        }
        return false;
    }

    private static byte[] readAllBytes(File file) throws IOException {
        FileInputStream in = new FileInputStream(file);
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buffer = new byte[BUFFER_SIZE];
            int n;
            while ((n = in.read(buffer)) != -1) {
                if (n > 0) out.write(buffer, 0, n);
            }
            return out.toByteArray();
        } finally {
            closeQuietly(in);
        }
    }

    private static String sha256Hex(File file) throws IOException {
        MessageDigest md;
        try {
            md = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException e) {
            throw new IOException("SHA-256 is unavailable");
        }
        InputStream in = new FileInputStream(file);
        try {
            byte[] buffer = new byte[BUFFER_SIZE];
            int n;
            while ((n = in.read(buffer)) != -1) {
                if (n > 0) md.update(buffer, 0, n);
            }
        } finally {
            closeQuietly(in);
        }
        byte[] digest = md.digest();
        StringBuilder sb = new StringBuilder(digest.length * 2);
        for (int i = 0; i < digest.length; i++) {
            int v = digest[i] & 0xff;
            sb.append(Character.forDigit((v >>> 4) & 0xf, 16));
            sb.append(Character.forDigit(v & 0xf, 16));
        }
        return sb.toString();
    }

    private static String encodeBase64(byte[] data) {
        char[] alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
        StringBuilder sb = new StringBuilder(((data.length + 2) / 3) * 4);
        int i = 0;
        while (i < data.length) {
            int b0 = data[i++] & 0xff;
            boolean has1 = i < data.length;
            int b1 = has1 ? data[i++] & 0xff : 0;
            boolean has2 = i < data.length;
            int b2 = has2 ? data[i++] & 0xff : 0;
            sb.append(alphabet[b0 >>> 2]);
            sb.append(alphabet[((b0 & 0x3) << 4) | (b1 >>> 4)]);
            sb.append(has1 ? alphabet[((b1 & 0xf) << 2) | (b2 >>> 6)] : '=');
            sb.append(has2 ? alphabet[b2 & 0x3f] : '=');
        }
        return sb.toString();
    }

    private static String isoNow() {
        SimpleDateFormat f = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.ENGLISH);
        f.setTimeZone(TimeZone.getTimeZone("UTC"));
        return f.format(new Date());
    }

    private static Object invokeStatic(Class type, String name) throws Throwable {
        return invoke(type.getMethod(name, new Class[0]), null, new Object[0]);
    }

    private static Object invoke(Method method, Object target, Object[] args) throws Throwable {
        try {
            return method.invoke(target, args);
        } catch (InvocationTargetException e) {
            throw e.getTargetException() != null ? e.getTargetException() : e;
        }
    }

    private static Object call(Object target, String name, Object[] args) throws Throwable {
        if (target == null) throw new NoSuchMethodException(name);
        if (args == null || args.length == 0) {
            Method accessible = findPublicZeroArgMethod(target.getClass(), name);
            if (accessible != null) {
                return invoke(accessible, target, new Object[0]);
            }
        }
        Method[] methods = target.getClass().getMethods();
        for (int i = 0; i < methods.length; i++) {
            Method m = methods[i];
            if (m.getName().equals(name) && m.getParameterTypes().length == args.length) {
                return invoke(m, target, args);
            }
        }
        throw new NoSuchMethodException(target.getClass().getName() + "." + name);
    }

    private static Method findPublicZeroArgMethod(Class type, String name) {
        Class current = type;
        while (current != null) {
            if (exportedDeclaringClass(current)) {
                try {
                    Method method = current.getMethod(name, new Class[0]);
                    if (exportedDeclaringClass(method.getDeclaringClass())) {
                        return method;
                    }
                } catch (NoSuchMethodException ignored) {
                }
            }
            Class[] interfaces = current.getInterfaces();
            for (int i = 0; i < interfaces.length; i++) {
                if (!exportedDeclaringClass(interfaces[i])) continue;
                try {
                    Method method = interfaces[i].getMethod(name, new Class[0]);
                    if (exportedDeclaringClass(method.getDeclaringClass())) {
                        return method;
                    }
                } catch (NoSuchMethodException ignored) {
                }
            }
            current = current.getSuperclass();
        }
        return null;
    }

    private static boolean exportedDeclaringClass(Class type) {
        if (!Modifier.isPublic(type.getModifiers())) return false;
        String name = type.getName();
        return name.startsWith("java.") || name.startsWith("javax.");
    }

    private static String stringCall(Object target, String name) throws Throwable {
        Object value = call(target, name, new Object[0]);
        return value == null ? "" : String.valueOf(value);
    }

    private static int intCall(Object target, String name) throws Throwable {
        Object value = call(target, name, new Object[0]);
        return value instanceof Number ? ((Number) value).intValue() : 0;
    }

    private static double doubleCall(Object target, String name) throws Throwable {
        Object value = call(target, name, new Object[0]);
        return value instanceof Number ? ((Number) value).doubleValue() : 1.0;
    }

    private static Throwable unwrap(Throwable t) {
        Throwable cur = t;
        while (cur instanceof InvocationTargetException && ((InvocationTargetException) cur).getTargetException() != null) {
            cur = ((InvocationTargetException) cur).getTargetException();
        }
        return cur;
    }

    private static String describeError(Throwable t) {
        if (t == null) return "unknown error";
        String msg = t.getMessage();
        String name = t.getClass().getName();
        if (msg == null || msg.length() == 0) return name;
        return name + ": " + msg;
    }

    private static int parseBoolArg(Map args, String key, boolean def) {
        String raw = argStr(args, key, "").trim();
        if (raw.length() == 0) return def ? 1 : 0;
        if ("1".equals(raw) || "true".equalsIgnoreCase(raw)) return 1;
        if ("0".equals(raw) || "false".equalsIgnoreCase(raw)) return 0;
        return -1;
    }

    private static int parseInt(String raw, int def) {
        try {
            return Integer.parseInt(raw.trim());
        } catch (Throwable t) {
            return def;
        }
    }

    private static String argStr(Map args, String key, String def) {
        if (args == null) return def;
        Object value = args.get(key);
        if (value == null) return def;
        if (value instanceof byte[]) {
            byte[] bytes = (byte[]) value;
            if (bytes.length == 0) return def;
            try {
                return new String(bytes, "UTF-8");
            } catch (Throwable t) {
                return new String(bytes);
            }
        }
        String s = String.valueOf(value);
        return s.length() > 0 ? s : def;
    }

    private static String buildPermissionHint() {
        if (isMac()) {
            String uiElement = safeProperty("apple.awt.UIElement").trim();
            if ("true".equalsIgnoreCase(uiElement)) {
                return "macOS apple.awt.UIElement=true is enabled (Dock icon and focus changes suppressed); Screen Recording TCC permission prompt may still trigger.";
            }
            String current = uiElement.length() == 0 ? "unset" : uiElement;
            return "macOS apple.awt.UIElement is not enabled (current=" + current
                    + "); AWT initialization may show a Dock icon, change focus, or trigger a Screen Recording TCC permission prompt.";
        }
        if (isLinux()) {
            String wayland = safeEnv("WAYLAND_DISPLAY");
            String sessionType = safeEnv("XDG_SESSION_TYPE").trim();
            if (!isBlank(wayland) || "wayland".equalsIgnoreCase(sessionType)) {
                return "Wayland session detected; AWT Robot relies on X11/XWayland and Wayland compositor isolation may restrict or blank non-XWayland windows.";
            }
        }
        return "";
    }

    private static String safeProperty(String key) {
        try {
            String v = System.getProperty(key);
            return v == null ? "" : v;
        } catch (Throwable t) {
            return "";
        }
    }

    private static String safeEnv(String key) {
        try {
            String v = System.getenv(key);
            return v == null ? "" : v;
        } catch (Throwable t) {
            return "";
        }
    }

    private static boolean isBlank(String value) {
        return value == null || value.trim().length() == 0;
    }

    private static boolean envBool(Object[] env, int key) {
        return env[key] instanceof Boolean && ((Boolean) env[key]).booleanValue();
    }

    private static String envString(Object[] env, int key) {
        return env[key] == null ? "" : String.valueOf(env[key]);
    }

    private static List envDisplays(Object[] env) {
        return env[E_DISPLAYS] instanceof List ? (List) env[E_DISPLAYS] : new ArrayList();
    }

    private static void failCapture(Map out, String code, String message, String reasonCode, long started) {
        out.put("ok", "0");
        out.put("action", "capture");
        out.put("runtime", "java");
        out.put("error_code", code);
        out.put("error_message", message != null ? message : code);
        out.put("reason_code", reasonCode == null ? "" : reasonCode);
        out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
    }

    private static void deleteQuietly(File file) {
        if (file != null) {
            try {
                file.delete();
            } catch (Throwable ignored) {
            }
        }
    }

    private static void closeQuietly(InputStream in) {
        if (in != null) {
            try {
                in.close();
            } catch (Throwable ignored) {
            }
        }
    }

    private static boolean isPermissionIo(Throwable t) {
        String msg = describeError(t).toLowerCase(Locale.ENGLISH);
        return msg.indexOf("permission") >= 0 || msg.indexOf("access is denied") >= 0
                || msg.indexOf("access denied") >= 0 || msg.indexOf("read-only") >= 0
                || msg.indexOf("readonly") >= 0;
    }
}
