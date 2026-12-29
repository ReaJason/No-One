import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.lang.reflect.Array;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Hashtable;
import java.util.List;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.Iterator;

/**
 * NoOne Official File Manager Plugin (fs.manager v1.4.0) for Java 5+ (bytecode 49.0).
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO external dependencies.
 * Uses java.nio.file.* dynamically via reflection on Java 7+ for exact symlink & atomic move semantics,
 * with clean java.io.File fallbacks on Java 5-6.
 */
public final class FsManagerPlugin {

    private static final int MAX_WRITE_BYTES = 512 * 1024;
    private static final int MAX_READ_BYTES = 512 * 1024;
    private static final int DEFAULT_READ_BYTES = 64 * 1024;
    private static final int MAX_READ_LINES = 1000;
    private static final int DEFAULT_READ_LINES = 200;
    private static final int MAX_CHUNK_BYTES = 1024 * 1024;
    private static final int DEFAULT_CHUNK_BYTES = 256 * 1024;
    private static final int MAX_PAGE_SIZE = 500;
    private static final int DEFAULT_PAGE_SIZE = 100;
    private static final int MODE_MASK = 4095; // octal 07777: rwx + setuid/setgid/sticky
    private static final long MAX_TIME_SECONDS = 253402300799L; // 9999-12-31T23:59:59Z

    // Optional Java 7+ NIO reflection handles (all null on Java 5-6)
    private static final boolean HAS_NIO;
    private static final Method M_FILE_TO_PATH;
    private static final Method M_PATH_TO_REAL;
    private static final Method M_FILES_IS_SYMLINK;
    private static final Method M_FILES_READ_SYMLINK;
    private static final Method M_FILES_EXISTS;
    private static final Method M_FILES_IS_DIR;
    private static final Method M_FILES_IS_READABLE;
    private static final Method M_FILES_IS_WRITABLE;
    private static final Method M_FILES_IS_EXECUTABLE;
    private static final Method M_FILES_DELETE;
    private static final Method M_FILES_CREATE_DIR;
    private static final Method M_FILES_CREATE_DIRS;
    private static final Method M_FILES_MOVE;
    private static final Method M_FILES_COPY;
    private static final Object EMPTY_LINK_OPTS;
    private static final Object NOFOLLOW_LINK_OPTS;
    private static final Object EMPTY_FILE_ATTRS;
    private static final Object OPT_COPY_NONE;
    private static final Object OPT_COPY_REPLACE;
    private static final Object OPT_COPY_ATOMIC_REPLACE;
    private static final boolean HAS_NIO_ATTRS;
    private static final Method M_FILES_GET_ATTRIBUTE;
    private static final Method M_FILES_SET_ATTRIBUTE;
    private static final Method M_FILES_GET_VIEW;
    private static final Method M_BASIC_VIEW_SET_TIMES;
    private static final Method M_FILE_TIME_TO_MILLIS;
    private static final Method M_FILE_TIME_FROM;
    private static final Object UNIT_SECONDS;
    private static final Class BASIC_VIEW_CLASS;

    static {
        boolean ok = false;
        Method fileToPath = null;
        Method pathToReal = null;
        Method isSymlink = null;
        Method readSymlink = null;
        Method exists = null;
        Method isDir = null;
        Method isReadable = null;
        Method isWritable = null;
        Method isExecutable = null;
        Method del = null;
        Method createDir = null;
        Method createDirs = null;
        Method move = null;
        Method copy = null;
        Object emptyLinkOpts = null;
        Object nofollowOpts = null;
        Object emptyAttrs = null;
        Object copyNone = null;
        Object copyReplace = null;
        Object copyAtomicReplace = null;
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class filesCls = Class.forName("java.nio.file.Files");
            Class linkOptCls = Class.forName("java.nio.file.LinkOption");
            Class copyOptCls = Class.forName("java.nio.file.CopyOption");
            Class stdCopyOptCls = Class.forName("java.nio.file.StandardCopyOption");
            Class fileAttrCls = Class.forName("java.nio.file.attribute.FileAttribute");

            Class linkOptArrCls = Array.newInstance(linkOptCls, 0).getClass();
            Class copyOptArrCls = Array.newInstance(copyOptCls, 0).getClass();
            Class fileAttrArrCls = Array.newInstance(fileAttrCls, 0).getClass();

            fileToPath = File.class.getMethod("toPath", new Class[0]);
            pathToReal = pathCls.getMethod("toRealPath", new Class[]{linkOptArrCls});
            isSymlink = filesCls.getMethod("isSymbolicLink", new Class[]{pathCls});
            readSymlink = filesCls.getMethod("readSymbolicLink", new Class[]{pathCls});
            exists = filesCls.getMethod("exists", new Class[]{pathCls, linkOptArrCls});
            isDir = filesCls.getMethod("isDirectory", new Class[]{pathCls, linkOptArrCls});
            isReadable = filesCls.getMethod("isReadable", new Class[]{pathCls});
            isWritable = filesCls.getMethod("isWritable", new Class[]{pathCls});
            isExecutable = filesCls.getMethod("isExecutable", new Class[]{pathCls});
            del = filesCls.getMethod("delete", new Class[]{pathCls});
            createDir = filesCls.getMethod("createDirectory", new Class[]{pathCls, fileAttrArrCls});
            createDirs = filesCls.getMethod("createDirectories", new Class[]{pathCls, fileAttrArrCls});
            move = filesCls.getMethod("move", new Class[]{pathCls, pathCls, copyOptArrCls});
            copy = filesCls.getMethod("copy", new Class[]{pathCls, pathCls, copyOptArrCls});

            emptyLinkOpts = Array.newInstance(linkOptCls, 0);
            nofollowOpts = Array.newInstance(linkOptCls, 1);
            Array.set(nofollowOpts, 0, Enum.valueOf(linkOptCls, "NOFOLLOW_LINKS"));
            emptyAttrs = Array.newInstance(fileAttrCls, 0);

            Object replaceEnum = Enum.valueOf(stdCopyOptCls, "REPLACE_EXISTING");
            Object atomicEnum = Enum.valueOf(stdCopyOptCls, "ATOMIC_MOVE");
            copyNone = Array.newInstance(copyOptCls, 0);
            copyReplace = Array.newInstance(copyOptCls, 1);
            Array.set(copyReplace, 0, replaceEnum);
            copyAtomicReplace = Array.newInstance(copyOptCls, 2);
            Array.set(copyAtomicReplace, 0, atomicEnum);
            Array.set(copyAtomicReplace, 1, replaceEnum);

            ok = true;
        } catch (Throwable ignored) {
            ok = false;
        }
        HAS_NIO = ok;
        M_FILE_TO_PATH = fileToPath;
        M_PATH_TO_REAL = pathToReal;
        M_FILES_IS_SYMLINK = isSymlink;
        M_FILES_READ_SYMLINK = readSymlink;
        M_FILES_EXISTS = exists;
        M_FILES_IS_DIR = isDir;
        M_FILES_IS_READABLE = isReadable;
        M_FILES_IS_WRITABLE = isWritable;
        M_FILES_IS_EXECUTABLE = isExecutable;
        M_FILES_DELETE = del;
        M_FILES_CREATE_DIR = createDir;
        M_FILES_CREATE_DIRS = createDirs;
        M_FILES_MOVE = move;
        M_FILES_COPY = copy;
        EMPTY_LINK_OPTS = emptyLinkOpts;
        NOFOLLOW_LINK_OPTS = nofollowOpts;
        EMPTY_FILE_ATTRS = emptyAttrs;
        OPT_COPY_NONE = copyNone;
        OPT_COPY_REPLACE = copyReplace;
        OPT_COPY_ATOMIC_REPLACE = copyAtomicReplace;
    }

    static {
        boolean ok = false;
        Method getAttribute = null;
        Method setAttribute = null;
        Method getView = null;
        Method setTimes = null;
        Method fileTimeToMillis = null;
        Method fileTimeFrom = null;
        Object unitSeconds = null;
        Class basicViewCls = null;
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class filesCls = Class.forName("java.nio.file.Files");
            Class linkOptCls = Class.forName("java.nio.file.LinkOption");
            Class fileTimeCls = Class.forName("java.nio.file.attribute.FileTime");
            Class basicView = Class.forName("java.nio.file.attribute.BasicFileAttributeView");
            Class timeUnitCls = Class.forName("java.util.concurrent.TimeUnit");
            Class linkOptArrCls = Array.newInstance(linkOptCls, 0).getClass();

            getAttribute = filesCls.getMethod("getAttribute", new Class[]{pathCls, String.class, linkOptArrCls});
            setAttribute = filesCls.getMethod("setAttribute", new Class[]{pathCls, String.class, Object.class, linkOptArrCls});
            getView = filesCls.getMethod("getFileAttributeView", new Class[]{pathCls, Class.class, linkOptArrCls});
            setTimes = basicView.getMethod("setTimes", new Class[]{fileTimeCls, fileTimeCls, fileTimeCls});
            fileTimeToMillis = fileTimeCls.getMethod("toMillis", new Class[0]);
            fileTimeFrom = fileTimeCls.getMethod("from", new Class[]{Long.TYPE, timeUnitCls});
            unitSeconds = Enum.valueOf(timeUnitCls, "SECONDS");
            basicViewCls = basicView;
            ok = true;
        } catch (Throwable ignored) {
            ok = false;
        }
        HAS_NIO_ATTRS = ok && HAS_NIO;
        M_FILES_GET_ATTRIBUTE = getAttribute;
        M_FILES_SET_ATTRIBUTE = setAttribute;
        M_FILES_GET_VIEW = getView;
        M_BASIC_VIEW_SET_TIMES = setTimes;
        M_FILE_TIME_TO_MILLIS = fileTimeToMillis;
        M_FILE_TIME_FROM = fileTimeFrom;
        UNIT_SECONDS = unitSeconds;
        BASIC_VIEW_CLASS = basicViewCls;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("stream".equals(action) && ctx.length >= 4 && ctx[2] instanceof Map) return runStream((String) ctx[1], (Map) ctx[2], ctx[3]);
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Hashtable legacyArgs = flattenArgs((Map) ctx[1]);
            Hashtable legacyOut = new Hashtable();
            runExec(legacyArgs, legacyOut);
            expandResult(legacyOut, (Map) ctx[2]);
            return true;
        }
        if (!(ctx[1] instanceof Hashtable) || !(ctx[2] instanceof Hashtable)) return false;
        runExec((Hashtable) ctx[1], (Hashtable) ctx[2]);
        return true;
    }

    private static Hashtable flattenArgs(Map args) {
        Hashtable out = new Hashtable();
        for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            Object value = entry.getValue();
            String key = String.valueOf(entry.getKey());
            if (value instanceof Boolean) out.put(key, utf8(((Boolean) value).booleanValue() ? "1" : "0"));
            else if (value instanceof Map) out.put(key, value);
            else if (value instanceof List) out.put(key, utf8(joinList((List) value, "allowed_roots".equals(key) ? "\n" : ",")));
            else if (value instanceof byte[]) out.put(key, value);
            else if (value != null) out.put(key, utf8(String.valueOf(value)));
        }
        return out;
    }

    private static String joinList(List list, String separator) {
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) out.append(separator);
            Object value = list.get(i);
            if (value instanceof byte[]) {
                try { out.append(new String((byte[]) value, "UTF-8")); }
                catch (Throwable t) { out.append(new String((byte[]) value)); }
            } else out.append(String.valueOf(value));
        }
        return out.toString();
    }

    private static void expandResult(Hashtable legacy, Map out) {
        for (Iterator it = legacy.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            out.put(String.valueOf(entry.getKey()), entry.getValue());
        }
        Object entries = legacy.get("entries");
        if (entries instanceof String) out.put("entries_json", entries);
    }

    private static byte[] utf8(String value) {
        try { return value.getBytes("UTF-8"); } catch (Throwable t) { return value.getBytes(); }
    }

    private static boolean runStream(String target, Map args, Object sink) {
        if (!"fs.download".equals(target) && !"fs.upload".equals(target) && !"log.tail".equals(target)) return false;
        Hashtable flat = flattenArgs(args);
        String path = argStr(flat, "path", "");
        if (path.length() == 0 || isDanglingSymlink(path)) return false;
        try {
            if ("fs.upload".equals(target)) return streamUpload(path, flat, sink);
            return streamRead(target, path, flat, sink);
        } catch (Throwable t) {
            return false;
        }
    }

    private static boolean streamRead(String target, String path, Hashtable args, Object sink) throws Exception {
        String resolved = resolveRealOrParent(path);
        if (!isWithinAllowedRoots(resolved, argStr(args, "allowed_roots", ""))) return false;
        File file = new File(resolved);
        if (!file.isFile() || !nioIsReadable(file)) return false;
        long offset = argLong(args, "offset", 0L);
        if (offset < 0L || offset > file.length()) return false;
        boolean follow = "log.tail".equals(target);
        int idleMs = Math.max(0, Math.min(25000, argInt(args, "idle_ms", 1000)));
        long deadline = System.currentTimeMillis() + idleMs;
        RandomAccessFile input = new RandomAccessFile(file, "r");
        try {
            input.seek(offset);
            byte[] buffer = new byte[262144];
            while (true) {
                int count = input.read(buffer);
                if (count < 0) {
                    if (follow && System.currentTimeMillis() < deadline) {
                        try { Thread.sleep(100L); } catch (InterruptedException e) { return false; }
                        continue;
                    }
                    break;
                }
                if (count == 0) continue;
                byte[] data;
                if (count == buffer.length) {
                    data = buffer;
                } else {
                    data = new byte[count];
                    System.arraycopy(buffer, 0, data, 0, count);
                }
                if (!sink.equals(new Object[]{"write", data})) return false;
            }
        } finally {
            input.close();
        }
        return sink.equals(new Object[]{"end"});
    }

    private static boolean streamUpload(String path, Hashtable args, Object sink) throws Exception {
        String resolved = resolveRealOrParent(path);
        if (!isWithinAllowedRoots(resolved, argStr(args, "allowed_roots", ""))) return false;
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        File target = new File(resolved);
        if (target.exists() && (!target.isFile() || !overwrite)) return false;
        File parent = target.getParentFile();
        if (parent != null && !parent.isDirectory()) {
            if (!createParents || !parent.mkdirs()) return false;
        }
        File temporary = File.createTempFile(".fs-stream-", ".part", parent);
        restrictPrivateFile(temporary);
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        FileOutputStream output = null;
        boolean committed = false;
        try {
            output = new FileOutputStream(temporary, false);
            while (true) {
                byte[][] holder = new byte[1][];
                if (!sink.equals(new Object[]{"read", holder, new Integer(262144)})) return false;
                byte[] data = holder[0];
                if (data == null) return false;
                if (data.length == 0) break;
                output.write(data);
                digest.update(data);
            }
            output.flush();
            output.close();
            output = null;
            String actual = hexEncode(digest.digest());
            String expected = argStr(args, "sha256", argStr(args, "expected_sha256", "")).toLowerCase();
            if (expected.length() > 0 && !expected.equals(actual)) return false;
            if (target.exists() && !overwrite) return false;
            nioMove(temporary, target, false, overwrite);
            restoreCommittedFileMode(target);
            committed = true;
        } finally {
            if (output != null) try { output.close(); } catch (Throwable ignored) {}
            if (!committed) temporary.delete();
        }
        return sink.equals(new Object[]{"end"});
    }

    private static void runExec(Hashtable args, Hashtable out) {
        String op = argStr(args, "action", "");
        String allowedRoots = argStr(args, "allowed_roots", "");
        if ("list".equals(op)) {
            handleList(args, allowedRoots, out);
        } else if ("read".equals(op)) {
            handleRead(args, allowedRoots, out);
        } else if ("write".equals(op)) {
            handleWrite(args, allowedRoots, out);
        } else if ("upload".equals(op)) {
            handleUpload(args, allowedRoots, out);
        } else if ("download".equals(op)) {
            handleDownload(args, allowedRoots, out);
        } else if ("hash".equals(op)) {
            handleHash(args, allowedRoots, out);
        } else if ("delete".equals(op)) {
            handleDelete(args, allowedRoots, out);
        } else if ("mkdir".equals(op)) {
            handleMkdir(args, allowedRoots, out);
        } else if ("rename".equals(op)) {
            handleRename(args, allowedRoots, out);
        } else if ("copy".equals(op)) {
            handleCopy(args, allowedRoots, out);
        } else if ("setattr".equals(op)) {
            handleSetattr(args, allowedRoots, out);
        } else {
            putErr(out, "invalid_argument", "unknown action: " + op);
        }
    }

    private static void handleList(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            rawPath = System.getProperty("user.dir", "/");
        }
        int page = Math.max(1, argInt(args, "page", 1));
        int pageSize = Math.max(1, Math.min(MAX_PAGE_SIZE, argInt(args, "page_size", DEFAULT_PAGE_SIZE)));
        String sortBy = argStr(args, "sort", "name");
        boolean desc = "desc".equals(argStr(args, "order", "asc"));

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File dir = new File(resolved);
        if (!dir.exists()) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (!dir.isDirectory()) {
            putErr(out, "not_a_directory", "path is not a directory");
            return;
        }
        File[] children = dir.listFiles();
        if (children == null) {
            putErr(out, "permission_denied", "cannot read directory");
            return;
        }
        if (children.length > 50000) {
            putErr(out, "payload_too_large", "directory exceeds 50000 entry listing cap");
            return;
        }

        // Store entries in Object[11] to avoid inner classes:
        // [0]=name(String), [1]=path(String), [2]=type(String), [3]=size(Long),
        // [4]=mtime(Long), [5]=readable(Boolean), [6]=writable(Boolean), [7]=symlinkTarget(String),
        // [8]=mode(Integer, -1 unknown), [9]=atime(Long, 0 unknown), [10]=executable(Boolean)
        List<Object[]> entries = new ArrayList<Object[]>(children.length);
        for (int i = 0; i < children.length; i++) {
            File f = children[i];
            String name = f.getName();
            String full = f.getPath();
            boolean isLink = nioIsSymbolicLink(f);
            String symTarget = isLink ? nioReadSymbolicLink(f) : "";
            boolean isDir = f.isDirectory();
            boolean isFile = f.isFile();
            String type = "other";
            if (isLink && !isDir && !isFile) {
                type = "symlink";
            } else if (isDir) {
                type = "dir";
            } else if (isFile) {
                type = "file";
            }
            long sz = isDir ? 0L : f.length();
            long mt = f.lastModified() / 1000L;
            boolean readable = nioIsReadable(f);
            boolean writable = nioIsWritable(f);
            int modeBits = nioReadMode(f);
            long at = nioReadAtimeSeconds(f);
            boolean executable = modeBits >= 0 ? (modeBits & 0111) != 0 : nioIsExecutable(f);
            entries.add(new Object[]{
                name, full, type, Long.valueOf(sz), Long.valueOf(mt),
                Boolean.valueOf(readable), Boolean.valueOf(writable), symTarget,
                Integer.valueOf(modeBits), Long.valueOf(at), Boolean.valueOf(executable)
            });
        }

        sortEntries(entries, sortBy, desc);

        int total = entries.size();
        int start = (page - 1) * pageSize;
        int end = Math.min(total, start + pageSize);
        boolean hasMore = end < total;

        StringBuilder sb = new StringBuilder(Math.max(64, (end > start ? (end - start) * 96 : 16)));
        sb.append('[');
        if (start < total) {
            for (int i = start; i < end; i++) {
                if (i > start) sb.append(',');
                Object[] e = entries.get(i);
                sb.append("{\"name\":").append(js((String) e[0]))
                  .append(",\"path\":").append(js((String) e[1]))
                  .append(",\"type\":").append(js((String) e[2]))
                  .append(",\"size\":").append(((Long) e[3]).longValue())
                  .append(",\"mtime\":").append(((Long) e[4]).longValue())
                  .append(",\"readable\":").append(((Boolean) e[5]).booleanValue() ? "true" : "false")
                  .append(",\"writable\":").append(((Boolean) e[6]).booleanValue() ? "true" : "false")
                  .append(",\"symlink_target\":").append(js((String) e[7]))
                  .append(",\"mode\":").append(((Integer) e[8]).intValue())
                  .append(",\"atime\":").append(((Long) e[9]).longValue())
                  .append(",\"executable\":").append(((Boolean) e[10]).booleanValue() ? "true" : "false")
                  .append('}');
            }
        }
        sb.append(']');

        String parentPath = "";
        if (!isRootPath(resolved)) {
            File pf = dir.getParentFile();
            if (pf != null) parentPath = pf.getPath();
        }

        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolved);
        putStr(out, "parent_path", parentPath);
        putStr(out, "total", Integer.toString(total));
        putStr(out, "page", Integer.toString(page));
        putStr(out, "page_size", Integer.toString(pageSize));
        putStr(out, "has_more", hasMore ? "1" : "0");
        putStr(out, "entries", sb.toString());
    }

    private static void handleRead(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        String mode = argStr(args, "mode", "bytes");
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File f = new File(resolved);
        if (!f.exists()) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (f.isDirectory()) {
            putErr(out, "not_a_file", "path is a directory");
            return;
        }
        if (!nioIsReadable(f)) {
            putErr(out, "permission_denied", "file not readable");
            return;
        }

        long fileSize = f.length();

        if ("lines".equals(mode)) {
            int startLine = Math.max(1, argInt(args, "start_line", 1));
            int maxLines = Math.max(1, Math.min(MAX_READ_LINES, argInt(args, "limit", DEFAULT_READ_LINES)));
            FileInputStream fis = null;
            try {
                fis = new FileInputStream(f);
                int probeLen = (int) Math.min(8192L, fileSize);
                byte[] probe = new byte[probeLen];
                int pr = 0;
                while (pr < probeLen) {
                    int n = fis.read(probe, pr, probeLen - pr);
                    if (n < 0) break;
                    pr += n;
                }
                if (pr < probeLen) {
                    byte[] trimmed = new byte[pr];
                    System.arraycopy(probe, 0, trimmed, 0, pr);
                    probe = trimmed;
                }
                if (detectBinary(probe)) {
                    putStr(out, "ok", "1");
                    putStr(out, "resolved_path", resolved);
                    putStr(out, "file_size", Long.toString(fileSize));
                    putStr(out, "offset", "0");
                    putStr(out, "next_offset", Integer.toString(probe.length));
                    putStr(out, "eof", probe.length >= fileSize ? "1" : "0");
                    putStr(out, "is_binary", "1");
                    putStr(out, "encoding", "binary");
                    out.put("content", probe);
                    return;
                }
                fis.close();
                fis = new FileInputStream(f);

                ByteArrayOutputStream result = new ByteArrayOutputStream();
                ByteArrayOutputStream lineBuf = new ByteArrayOutputStream(256);
                byte[] ioBuf = new byte[65536];
                int curLine = 1;
                int linesRead = 0;
                boolean hitCap = false;
                boolean streamEof = false;
                int n;
                while (!hitCap && linesRead < maxLines && (n = fis.read(ioBuf)) != -1) {
                    for (int i = 0; i < n; i++) {
                        byte b = ioBuf[i];
                        if (curLine >= startLine) {
                            lineBuf.write(b);
                            if (lineBuf.size() > MAX_READ_BYTES) {
                                if (linesRead == 0) {
                                    putErr(out, "payload_too_large", "single line exceeds 512 KiB; use bytes mode");
                                    return;
                                }
                                hitCap = true;
                                lineBuf.reset();
                                break;
                            }
                        }
                        if (b == '\n') {
                            if (curLine >= startLine) {
                                byte[] lb = lineBuf.toByteArray();
                                if (result.size() + lb.length > MAX_READ_BYTES) {
                                    if (linesRead == 0) {
                                        putErr(out, "payload_too_large", "single line exceeds 512 KiB; use bytes mode");
                                        return;
                                    }
                                    hitCap = true;
                                    lineBuf.reset();
                                    break;
                                }
                                result.write(lb, 0, lb.length);
                                linesRead++;
                                if (linesRead >= maxLines) {
                                    lineBuf.reset();
                                    if (i == n - 1 && fis.read() == -1) {
                                        streamEof = true;
                                    }
                                    break;
                                }
                            }
                            curLine++;
                            lineBuf.reset();
                        }
                    }
                    if (hitCap || linesRead >= maxLines) break;
                }
                if (!hitCap && linesRead < maxLines) {
                    streamEof = true;
                    if (lineBuf.size() > 0 && curLine >= startLine) {
                        byte[] lb = lineBuf.toByteArray();
                        if (result.size() + lb.length <= MAX_READ_BYTES) {
                            result.write(lb, 0, lb.length);
                            linesRead++;
                        } else {
                            streamEof = false;
                        }
                    }
                }
                putStr(out, "ok", "1");
                putStr(out, "resolved_path", resolved);
                putStr(out, "file_size", Long.toString(fileSize));
                putStr(out, "offset", Integer.toString(startLine));
                putStr(out, "next_offset", Integer.toString(startLine + linesRead));
                putStr(out, "eof", (!hitCap && streamEof) ? "1" : "0");
                putStr(out, "is_binary", "0");
                putStr(out, "encoding", "utf-8");
                out.put("content", result.toByteArray());
                return;
            } catch (Throwable t) {
                putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
                return;
            } finally {
                if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} }
            }
        }

        // Default: bytes mode
        long offset = argLong(args, "offset", 0L);
        int limit = Math.max(1, Math.min(MAX_READ_BYTES, argInt(args, "limit", DEFAULT_READ_BYTES)));
        if (offset < 0L || offset > fileSize) {
            putErr(out, "invalid_range", "offset out of range");
            return;
        }
        int toRead = (int) Math.min((long) limit, fileSize - offset);
        RandomAccessFile raf = null;
        try {
            raf = new RandomAccessFile(f, "r");
            byte[] buf = new byte[toRead];
            int totalRead = 0;
            if (toRead > 0) {
                raf.seek(offset);
                while (totalRead < toRead) {
                    int n = raf.read(buf, totalRead, toRead - totalRead);
                    if (n < 0) break;
                    totalRead += n;
                }
            }
            byte[] content = buf;
            if (totalRead < toRead) {
                content = new byte[totalRead];
                System.arraycopy(buf, 0, content, 0, totalRead);
            }
            boolean isBin = detectBinary(content);
            if (!isBin && offset > 0L && fileSize > 0L) {
                raf.seek(0L);
                int hLen = (int) Math.min(8192L, fileSize);
                byte[] head = new byte[hLen];
                int hn = 0;
                while (hn < hLen) {
                    int r = raf.read(head, hn, hLen - hn);
                    if (r < 0) break;
                    hn += r;
                }
                if (hn < hLen) {
                    byte[] hTrim = new byte[hn];
                    System.arraycopy(head, 0, hTrim, 0, hn);
                    head = hTrim;
                }
                isBin = detectBinary(head);
            }
            long nextOffset = offset + content.length;
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "file_size", Long.toString(fileSize));
            putStr(out, "offset", Long.toString(offset));
            putStr(out, "next_offset", Long.toString(nextOffset));
            putStr(out, "eof", nextOffset >= fileSize ? "1" : "0");
            putStr(out, "is_binary", isBin ? "1" : "0");
            putStr(out, "encoding", isBin ? "binary" : "utf-8");
            out.put("content", content);
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        } finally {
            if (raf != null) { try { raf.close(); } catch (Throwable ignored) {} }
        }
    }

    private static void handleWrite(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing to write through unresolved symlink");
            return;
        }
        byte[] content = (byte[]) args.get("content");
        if (content == null) content = new byte[0];
        if (content.length > MAX_WRITE_BYTES) {
            putErr(out, "payload_too_large", "content exceeds 512 KiB");
            return;
        }
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File f = new File(resolved);
        if (f.exists()) {
            if (f.isDirectory()) {
                putErr(out, "not_a_file", "target is a directory");
                return;
            }
            if (!overwrite) {
                putErr(out, "already_exists", "file already exists");
                return;
            }
        }
        File parent = f.getParentFile();
        if (parent != null && !parent.exists()) {
            if (!createParents) {
                putErr(out, "path_not_found", "parent directory does not exist");
                return;
            }
            if (!parent.mkdirs() && !parent.isDirectory()) {
                putErr(out, "permission_denied", "failed to create parent directory");
                return;
            }
        }
        FileOutputStream fos = null;
        try {
            fos = new FileOutputStream(f, false);
            if (content.length > 0) fos.write(content);
            fos.flush();
            fos.close();
            fos = null;
            String real = resolveRealOrParent(f.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", real);
            putStr(out, "bytes_written", Integer.toString(content.length));
            putStr(out, "mtime", Long.toString(f.lastModified() / 1000L));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        } finally {
            if (fos != null) { try { fos.close(); } catch (Throwable ignored) {} }
        }
    }

    private static void restrictPrivateFile(File f) {
        try {
            Method mRead = File.class.getMethod("setReadable", new Class[]{Boolean.TYPE, Boolean.TYPE});
            Method mWrite = File.class.getMethod("setWritable", new Class[]{Boolean.TYPE, Boolean.TYPE});
            mRead.invoke(f, new Object[]{Boolean.FALSE, Boolean.FALSE});
            mRead.invoke(f, new Object[]{Boolean.TRUE, Boolean.TRUE});
            mWrite.invoke(f, new Object[]{Boolean.FALSE, Boolean.FALSE});
            mWrite.invoke(f, new Object[]{Boolean.TRUE, Boolean.TRUE});
        } catch (Throwable ignored) {}
    }

    // Staging temp file uses 0600 in shared tmpdir; restore standard read permission (0644) on commit.
    private static void restoreCommittedFileMode(File f) {
        try {
            Method mRead = File.class.getMethod("setReadable", new Class[]{Boolean.TYPE, Boolean.TYPE});
            mRead.invoke(f, new Object[]{Boolean.TRUE, Boolean.FALSE});
        } catch (Throwable ignored) {}
    }

    private static String computeNodeId() {
        String host = "";
        try {
            String h = java.net.InetAddress.getLocalHost().getHostName();
            if (h != null) host = h;
        } catch (Throwable ignored) {}
        String tmp = System.getProperty("java.io.tmpdir", "/tmp");
        try {
            MessageDigest md = MessageDigest.getInstance("MD5");
            md.update(utf8(host + "|" + tmp));
            String hex = hexEncode(md.digest());
            return hex.length() >= 16 ? hex.substring(0, 16) : hex;
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static boolean hasTraversalSegment(String raw) {
        if (raw == null) return false;
        String normalized = raw.replace('\\', '/');
        int start = 0;
        int len = normalized.length();
        while (start <= len) {
            int slash = normalized.indexOf('/', start);
            String seg = slash < 0 ? normalized.substring(start) : normalized.substring(start, slash);
            if ("..".equals(seg)) return true;
            if (slash < 0) break;
            start = slash + 1;
        }
        return false;
    }

    private static String md5Bytes(byte[] data) throws Exception {
        MessageDigest md = MessageDigest.getInstance("MD5");
        if (data != null && data.length > 0) md.update(data);
        return hexEncode(md.digest());
    }

    private static boolean validateChunkIntegrity(Hashtable args, byte[] chunk, Hashtable out) {
        String chunkLenRaw = argStr(args, "chunk_len", "").trim();
        if (chunkLenRaw.length() > 0) {
            int expectedLen = -1;
            try { expectedLen = Integer.parseInt(chunkLenRaw); } catch (Throwable ignored) {}
            if (expectedLen < 0 || expectedLen != chunk.length) {
                putErr(out, "chunk_corrupted", "chunk length mismatch: expected " + chunkLenRaw + ", got " + chunk.length);
                return false;
            }
        }
        String expectedMd5 = argStr(args, "chunk_md5", "").trim().toLowerCase();
        if (expectedMd5.length() > 0) {
            try {
                String actualMd5 = md5Bytes(chunk);
                if (!expectedMd5.equals(actualMd5)) {
                    putErr(out, "chunk_corrupted", "chunk md5 mismatch: expected " + expectedMd5 + ", got " + actualMd5);
                    return false;
                }
            } catch (Throwable t) {
                putErr(out, "io_error", String.valueOf(t.getMessage()));
                return false;
            }
        }
        return true;
    }

    private static void applyUploadMtime(Hashtable args, File target, Hashtable out) {
        String mtimeRaw = argStr(args, "mtime", "").trim();
        if (mtimeRaw.length() == 0) return;
        try {
            long reqMtime = Long.parseLong(mtimeRaw);
            if (reqMtime > 0L && reqMtime <= MAX_TIME_SECONDS) {
                try { target.setLastModified(reqMtime * 1000L); } catch (Throwable ignored) {}
                putStr(out, "mtime", Long.toString(nioReadMtimeSeconds(target)));
            }
        } catch (Throwable ignored) {}
    }

    private static void handleUpload(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        String uploadId = argStr(args, "upload_id", "");
        if (!isValidUploadId(uploadId)) {
            putErr(out, "invalid_argument", "invalid upload_id");
            return;
        }
        String nodeId = computeNodeId();
        String expectedNodeId = argStr(args, "expected_node_id", "").trim();
        if (expectedNodeId.length() > 0 && !expectedNodeId.equalsIgnoreCase(nodeId)) {
            putErr(out, "node_mismatch", "upload routed to different backend node: expected " + expectedNodeId + ", got " + nodeId);
            return;
        }

        String stagingMode = argStr(args, "staging_mode", "system_tmp").trim().toLowerCase();
        if (stagingMode.length() == 0) stagingMode = "system_tmp";
        boolean isSystemTmp = "system_tmp".equals(stagingMode);
        boolean isTargetDir = "target_dir".equals(stagingMode);
        boolean isCustomDir = "custom_dir".equals(stagingMode);
        boolean isInPlace = "in_place".equals(stagingMode);
        if (!isSystemTmp && !isTargetDir && !isCustomDir && !isInPlace) {
            putErr(out, "invalid_argument", "unsupported staging_mode: " + stagingMode);
            return;
        }

        boolean abortUpload = "1".equals(argStr(args, "abort", "0"));
        boolean probeUpload = "1".equals(argStr(args, "probe", "0"));
        if (isInPlace) {
            handleUploadInPlace(args, allowedRoots, rawPath, nodeId, abortUpload, probeUpload, out);
            return;
        }

        File stageDir;
        if (isSystemTmp) {
            stageDir = new File(System.getProperty("java.io.tmpdir", "/tmp"));
        } else if (isTargetDir) {
            if (rawPath.length() == 0) {
                putErr(out, "invalid_argument", "path is required");
                return;
            }
            if (isDanglingSymlink(rawPath)) {
                putErr(out, "permission_denied", "refusing to upload through unresolved symlink");
                return;
            }
            String resolvedForStage = resolveRealOrParent(rawPath);
            if (!isWithinAllowedRoots(resolvedForStage, allowedRoots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
            stageDir = new File(resolvedForStage).getParentFile();
            if (stageDir == null) {
                putErr(out, "invalid_argument", "target path has no parent directory");
                return;
            }
        } else {
            String stagingDirRaw = argStr(args, "staging_dir", "").trim();
            if (stagingDirRaw.length() == 0) {
                putErr(out, "invalid_argument", "staging_dir is required for custom_dir staging_mode");
                return;
            }
            if (hasTraversalSegment(stagingDirRaw)) {
                putErr(out, "invalid_argument", "staging_dir must not contain path traversal segments (..)");
                return;
            }
            if (isDanglingSymlink(stagingDirRaw)) {
                putErr(out, "permission_denied", "refusing unresolved symlink staging_dir");
                return;
            }
            String resolvedStagingDir = resolveRealOrParent(stagingDirRaw);
            if (!isWithinAllowedRoots(resolvedStagingDir, allowedRoots)) {
                putErr(out, "permission_denied", "staging_dir outside allowed_roots");
                return;
            }
            stageDir = new File(resolvedStagingDir);
        }

        File tmpFile = new File(stageDir, ".upl-" + uploadId + ".part");
        if (abortUpload) {
            if (stageDir.exists() && stageDir.isDirectory() && !nioIsSymbolicLink(tmpFile)) {
                try { tmpFile.delete(); } catch (Throwable ignored) {}
            }
            putStr(out, "ok", "1");
            putStr(out, "aborted", "1");
            putStr(out, "node_id", nodeId);
            return;
        }
        if (probeUpload) {
            if ((isTargetDir || isCustomDir) && !stageDir.exists()) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if ((isTargetDir || isCustomDir) && !stageDir.isDirectory()) {
                putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                return;
            }
            if (nioIsSymbolicLink(tmpFile)) {
                putErr(out, "permission_denied", "refusing symlink temp file");
                return;
            }
            if (!nioExistsNoFollow(tmpFile)) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if (!tmpFile.isFile()) {
                putErr(out, "io_error", "upload temp path is not a regular file");
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exists", "1");
            putStr(out, "received_bytes", Long.toString(tmpFile.length()));
            putStr(out, "node_id", nodeId);
            return;
        }

        long offset = argLong(args, "offset", -1L);
        boolean isLast = "1".equals(argStr(args, "is_last", "0"));
        String expectedSha = argStr(args, "expected_sha256", "").toLowerCase();
        String expectedMd5 = argStr(args, "expected_md5", "").toLowerCase();
        String checksumAlgoReq = argStr(args, "checksum_algo", "").toLowerCase();
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        byte[] chunk = (byte[]) args.get("chunk");
        if (chunk == null) chunk = new byte[0];

        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing to upload through unresolved symlink");
            return;
        }
        if (offset < 0L) {
            putErr(out, "invalid_range", "offset must be >= 0");
            return;
        }
        if (chunk.length > MAX_CHUNK_BYTES) {
            putErr(out, "payload_too_large", "chunk exceeds 1 MiB");
            return;
        }
        if (!validateChunkIntegrity(args, chunk, out)) {
            return;
        }

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }

        if (offset == 0L) {
            File preTarget = new File(resolved);
            if (preTarget.exists()) {
                if (preTarget.isDirectory()) {
                    putErr(out, "not_a_file", "target is a directory");
                    return;
                }
                if (!overwrite) {
                    putErr(out, "already_exists", "file already exists");
                    return;
                }
            } else if (nioIsSymbolicLink(preTarget) && !overwrite) {
                putErr(out, "already_exists", "file already exists");
                return;
            }
            File preParent = preTarget.getParentFile();
            if (preParent != null && !preParent.exists() && !createParents) {
                putErr(out, "path_not_found", "parent directory does not exist");
                return;
            }
            if (isTargetDir || isCustomDir) {
                if (!stageDir.exists()) {
                    if (!createParents) {
                        putErr(out, "path_not_found", isCustomDir ? "staging_dir does not exist" : "parent directory does not exist");
                        return;
                    }
                    if (!stageDir.mkdirs() && !stageDir.isDirectory()) {
                        putErr(out, "permission_denied", isCustomDir ? "failed to create staging_dir" : "failed to create parent directory");
                        return;
                    }
                } else if (!stageDir.isDirectory()) {
                    putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                    return;
                }
            }
        } else if (isTargetDir || isCustomDir) {
            if (!stageDir.exists()) {
                putErr(out, "invalid_range", "upload session not found");
                return;
            }
            if (!stageDir.isDirectory()) {
                putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                return;
            }
        }

        if (nioIsSymbolicLink(tmpFile)) {
            putErr(out, "permission_denied", "refusing symlink temp file");
            return;
        }

        FileOutputStream fos = null;
        try {
            if (offset == 0L) {
                fos = new FileOutputStream(tmpFile, false);
                restrictPrivateFile(tmpFile);
                if (chunk.length > 0) fos.write(chunk);
                fos.flush();
                fos.close();
                fos = null;
            } else {
                if (!nioExistsNoFollow(tmpFile)) {
                    putErr(out, "invalid_range", "upload session not found");
                    return;
                }
                if (!tmpFile.isFile()) {
                    putErr(out, "io_error", "upload temp path is not a regular file");
                    return;
                }
                long curSz = tmpFile.length();
                if (curSz != offset) {
                    putErr(out, "invalid_range", "expected offset " + curSz + ", got " + offset);
                    return;
                }
                fos = new FileOutputStream(tmpFile, true);
                if (chunk.length > 0) fos.write(chunk);
                fos.flush();
                fos.close();
                fos = null;
            }
        } catch (Throwable t) {
            if (fos != null) { try { fos.close(); } catch (Throwable ignored) {} }
            putErr(out, "io_error", String.valueOf(t.getMessage()));
            return;
        }

        long received = offset + chunk.length;
        if (!isLast) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "received_bytes", Long.toString(received));
            putStr(out, "finished", "0");
            putStr(out, "node_id", nodeId);
            return;
        }

        try {
            String algo = checksumAlgoReq;
            if (algo.length() == 0) {
                algo = (expectedMd5.length() > 0 && expectedSha.length() == 0) ? "md5" : "sha256";
            } else if (!"none".equals(algo) && !"md5".equals(algo) && !"sha256".equals(algo)) {
                tmpFile.delete();
                putErr(out, "invalid_argument", "unsupported checksum_algo: " + algo);
                return;
            }
            if ("none".equals(algo) && (expectedSha.length() > 0 || expectedMd5.length() > 0)) {
                algo = (expectedMd5.length() > 0 && expectedSha.length() == 0) ? "md5" : "sha256";
            }

            String actualSha = "";
            String actualMd5 = "";
            if ("sha256".equals(algo)) {
                actualSha = hashFile(tmpFile, "SHA-256");
                if (expectedSha.length() > 0 && !actualSha.equals(expectedSha)) {
                    tmpFile.delete();
                    putErr(out, "checksum_mismatch", "expected " + expectedSha + ", got " + actualSha);
                    return;
                }
            } else if ("md5".equals(algo)) {
                actualMd5 = hashFile(tmpFile, "MD5");
                if (expectedMd5.length() > 0 && !actualMd5.equals(expectedMd5)) {
                    tmpFile.delete();
                    putErr(out, "checksum_mismatch", "expected " + expectedMd5 + ", got " + actualMd5);
                    return;
                }
            }

            File target = new File(resolved);
            if (target.exists() && target.isDirectory()) {
                tmpFile.delete();
                putErr(out, "not_a_file", "target is a directory");
                return;
            }
            if ((target.exists() || nioIsSymbolicLink(target)) && !overwrite) {
                tmpFile.delete();
                putErr(out, "already_exists", "file already exists");
                return;
            }
            File parent = target.getParentFile();
            if (parent != null && !parent.exists()) {
                if (!createParents) {
                    tmpFile.delete();
                    putErr(out, "path_not_found", "parent directory does not exist");
                    return;
                }
                if (!parent.mkdirs() && !parent.isDirectory()) {
                    tmpFile.delete();
                    putErr(out, "permission_denied", "failed to create parent directory");
                    return;
                }
            }
            try {
                nioMove(tmpFile, target, true, overwrite);
            } catch (Throwable moveErr) {
                if (!overwrite && (target.exists() || nioIsSymbolicLink(target))) {
                    tmpFile.delete();
                    putErr(out, "already_exists", "file already exists");
                    return;
                }
                File localTmp = new File(parent != null ? parent : new File("."), ".fs-tmp-" + uploadId);
                try {
                    nioCopyReplace(tmpFile, localTmp);
                    try {
                        nioMove(localTmp, target, true, overwrite);
                    } catch (Throwable atomicErr) {
                        if (!overwrite && (target.exists() || nioIsSymbolicLink(target))) {
                            throw atomicErr;
                        }
                        nioMove(localTmp, target, false, overwrite);
                    }
                    tmpFile.delete();
                } catch (Throwable copyErr) {
                    localTmp.delete();
                    tmpFile.delete();
                    putErr(out, mapExceptionCode(copyErr), String.valueOf(copyErr.getMessage()));
                    return;
                }
            }
            restoreCommittedFileMode(target);
            applyUploadMtime(args, target, out);
            String real = resolveRealOrParent(target.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", real);
            putStr(out, "received_bytes", Long.toString(received));
            putStr(out, "finished", "1");
            putStr(out, "checksum_algo", algo);
            putStr(out, "node_id", nodeId);
            if (actualSha.length() > 0) {
                putStr(out, "sha256", actualSha);
                putStr(out, "checksum", actualSha);
            } else if (actualMd5.length() > 0) {
                putStr(out, "md5", actualMd5);
                putStr(out, "checksum", actualMd5);
            }
        } catch (Throwable t) {
            tmpFile.delete();
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleUploadInPlace(Hashtable args, String allowedRoots, String rawPath,
                                            String nodeId, boolean abortUpload, boolean probeUpload, Hashtable out) {
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing to upload through unresolved symlink");
            return;
        }
        File rawAbs = new File(normalizeAbsPath(rawPath));
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File target = new File(resolved);
        boolean isSym = nioIsSymbolicLink(rawAbs) || nioIsSymbolicLink(target);
        if (abortUpload) {
            if ("1".equals(argStr(args, "abort_unlink", "0")) && !isSym && nioExistsNoFollow(target) && target.isFile()) {
                try { target.delete(); } catch (Throwable ignored) {}
            }
            putStr(out, "ok", "1");
            putStr(out, "aborted", "1");
            putStr(out, "node_id", nodeId);
            return;
        }
        if (probeUpload) {
            if (isSym) {
                putErr(out, "permission_denied", "refusing symlink target file");
                return;
            }
            if (!nioExistsNoFollow(target)) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if (target.isDirectory() || !target.isFile()) {
                putErr(out, "io_error", "upload target path is not a regular file");
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exists", "1");
            putStr(out, "received_bytes", Long.toString(target.length()));
            putStr(out, "node_id", nodeId);
            return;
        }

        long offset = argLong(args, "offset", -1L);
        boolean isLast = "1".equals(argStr(args, "is_last", "0"));
        String expectedSha = argStr(args, "expected_sha256", "").toLowerCase();
        String expectedMd5 = argStr(args, "expected_md5", "").toLowerCase();
        String checksumAlgoReq = argStr(args, "checksum_algo", "").toLowerCase();
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        byte[] chunk = (byte[]) args.get("chunk");
        if (chunk == null) chunk = new byte[0];

        if (offset < 0L) {
            putErr(out, "invalid_range", "offset must be >= 0");
            return;
        }
        if (chunk.length > MAX_CHUNK_BYTES) {
            putErr(out, "payload_too_large", "chunk exceeds 1 MiB");
            return;
        }
        if (!validateChunkIntegrity(args, chunk, out)) {
            return;
        }
        if (isSym) {
            putErr(out, "permission_denied", "refusing symlink target file");
            return;
        }

        FileOutputStream fos = null;
        try {
            if (offset == 0L) {
                if (target.exists()) {
                    if (target.isDirectory()) {
                        putErr(out, "not_a_file", "target is a directory");
                        return;
                    }
                    if (!overwrite) {
                        putErr(out, "already_exists", "file already exists");
                        return;
                    }
                }
                File parent = target.getParentFile();
                if (parent != null && !parent.exists()) {
                    if (!createParents) {
                        putErr(out, "path_not_found", "parent directory does not exist");
                        return;
                    }
                    if (!parent.mkdirs() && !parent.isDirectory()) {
                        putErr(out, "permission_denied", "failed to create parent directory");
                        return;
                    }
                } else if (parent != null && !parent.isDirectory()) {
                    putErr(out, "not_a_directory", "parent path is not a directory");
                    return;
                }
                fos = new FileOutputStream(target, false);
                if (chunk.length > 0) fos.write(chunk);
                fos.flush();
                fos.close();
                fos = null;
            } else {
                if (!nioExistsNoFollow(target)) {
                    putErr(out, "invalid_range", "upload session not found");
                    return;
                }
                if (!target.isFile()) {
                    putErr(out, "io_error", "upload target path is not a regular file");
                    return;
                }
                long curSz = target.length();
                if (curSz != offset) {
                    putErr(out, "invalid_range", "expected offset " + curSz + ", got " + offset);
                    return;
                }
                fos = new FileOutputStream(target, true);
                if (chunk.length > 0) fos.write(chunk);
                fos.flush();
                fos.close();
                fos = null;
            }
        } catch (Throwable t) {
            if (fos != null) { try { fos.close(); } catch (Throwable ignored) {} }
            putErr(out, "io_error", String.valueOf(t.getMessage()));
            return;
        }

        long received = offset + chunk.length;
        if (!isLast) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "received_bytes", Long.toString(received));
            putStr(out, "finished", "0");
            putStr(out, "node_id", nodeId);
            return;
        }

        try {
            String algo = checksumAlgoReq;
            if (algo.length() == 0) {
                algo = (expectedMd5.length() > 0 && expectedSha.length() == 0) ? "md5" : "sha256";
            } else if (!"none".equals(algo) && !"md5".equals(algo) && !"sha256".equals(algo)) {
                target.delete();
                putErr(out, "invalid_argument", "unsupported checksum_algo: " + algo);
                return;
            }
            if ("none".equals(algo) && (expectedSha.length() > 0 || expectedMd5.length() > 0)) {
                algo = (expectedMd5.length() > 0 && expectedSha.length() == 0) ? "md5" : "sha256";
            }

            String actualSha = "";
            String actualMd5 = "";
            if ("sha256".equals(algo)) {
                actualSha = hashFile(target, "SHA-256");
                if (expectedSha.length() > 0 && !actualSha.equals(expectedSha)) {
                    target.delete();
                    putErr(out, "checksum_mismatch", "expected " + expectedSha + ", got " + actualSha);
                    return;
                }
            } else if ("md5".equals(algo)) {
                actualMd5 = hashFile(target, "MD5");
                if (expectedMd5.length() > 0 && !actualMd5.equals(expectedMd5)) {
                    target.delete();
                    putErr(out, "checksum_mismatch", "expected " + expectedMd5 + ", got " + actualMd5);
                    return;
                }
            }

            applyUploadMtime(args, target, out);
            String real = resolveRealOrParent(target.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", real);
            putStr(out, "received_bytes", Long.toString(received));
            putStr(out, "finished", "1");
            putStr(out, "checksum_algo", algo);
            putStr(out, "node_id", nodeId);
            if (actualSha.length() > 0) {
                putStr(out, "sha256", actualSha);
                putStr(out, "checksum", actualSha);
            } else if (actualMd5.length() > 0) {
                putStr(out, "md5", actualMd5);
                putStr(out, "checksum", actualMd5);
            }
        } catch (Throwable t) {
            target.delete();
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleDownload(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        long offset = argLong(args, "offset", 0L);
        int chunkSize = Math.max(1, Math.min(MAX_CHUNK_BYTES, argInt(args, "chunk_size", DEFAULT_CHUNK_BYTES)));
        boolean withSha = "1".equals(argStr(args, "with_sha256", "0"));
        boolean withMd5 = "1".equals(argStr(args, "with_md5", "0"));
        boolean withChunkMd5 = "1".equals(argStr(args, "with_chunk_md5", "0"));

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File f = new File(resolved);
        if (!f.exists()) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (f.isDirectory()) {
            putErr(out, "not_a_file", "path is a directory");
            return;
        }
        if (!nioIsReadable(f)) {
            putErr(out, "permission_denied", "file not readable");
            return;
        }

        long fileSize = f.length();
        long mtime = f.lastModified() / 1000L;
        if (offset < 0L || offset > fileSize) {
            putErr(out, "invalid_range", "offset out of range");
            return;
        }
        int toRead = (int) Math.min((long) chunkSize, fileSize - offset);
        RandomAccessFile raf = null;
        try {
            raf = new RandomAccessFile(f, "r");
            byte[] buf = new byte[toRead];
            int totalRead = 0;
            if (toRead > 0) {
                raf.seek(offset);
                while (totalRead < toRead) {
                    int n = raf.read(buf, totalRead, toRead - totalRead);
                    if (n < 0) break;
                    totalRead += n;
                }
            }
            raf.close();
            raf = null;
            byte[] chunk = buf;
            if (totalRead < toRead) {
                chunk = new byte[totalRead];
                System.arraycopy(buf, 0, chunk, 0, totalRead);
            }
            long nextOffset = offset + chunk.length;
            boolean eof = nextOffset >= fileSize;
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "file_size", Long.toString(fileSize));
            putStr(out, "mtime", Long.toString(mtime));
            putStr(out, "offset", Long.toString(offset));
            putStr(out, "next_offset", Long.toString(nextOffset));
            putStr(out, "eof", eof ? "1" : "0");
            putStr(out, "chunk_len", Integer.toString(chunk.length));
            if (withChunkMd5) {
                putStr(out, "chunk_md5", md5Bytes(chunk));
            }
            out.put("chunk", chunk);
            if (eof) {
                if (withSha) {
                    putStr(out, "sha256", hashFile(f, "SHA-256"));
                }
                if (withMd5) {
                    putStr(out, "md5", hashFile(f, "MD5"));
                }
            }
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        } finally {
            if (raf != null) { try { raf.close(); } catch (Throwable ignored) {} }
        }
    }

    private static void handleHash(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        String algo = argStr(args, "algo", "sha256").toLowerCase();
        if (!"sha256".equals(algo) && !"md5".equals(algo)) {
            putErr(out, "invalid_argument", "unsupported checksum algo: " + algo);
            return;
        }
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File f = new File(resolved);
        if (!f.exists()) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (f.isDirectory()) {
            putErr(out, "not_a_file", "path is a directory");
            return;
        }
        if (!nioIsReadable(f)) {
            putErr(out, "permission_denied", "file not readable");
            return;
        }
        try {
            long fileSize = f.length();
            long mtime = f.lastModified() / 1000L;
            String digest = hashFile(f, "md5".equals(algo) ? "MD5" : "SHA-256");
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "file_size", Long.toString(fileSize));
            putStr(out, "mtime", Long.toString(mtime));
            putStr(out, "checksum_algo", algo);
            putStr(out, "checksum", digest);
            putStr(out, algo, digest);
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleDelete(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        boolean recursive = "1".equals(argStr(args, "recursive", "0"));

        String absStr = normalizeAbsPath(rawPath);
        File absFile = new File(absStr);
        File absParent = absFile.getParentFile();
        String baseName = absFile.getName();
        if (isRootPath(absStr) || absParent == null || baseName == null || baseName.length() == 0) {
            putErr(out, "permission_denied", "refusing to delete root directory");
            return;
        }
        // Authorize parent directory without dereferencing the final symlink component
        String parentReal = resolveRealOrParent(absParent.getPath());
        File targetFile = new File(parentReal, baseName);
        String targetStr = normalizeAbsPath(targetFile.getPath());
        targetFile = new File(targetStr);
        if (isRootPath(targetStr)) {
            putErr(out, "permission_denied", "refusing to delete root directory");
            return;
        }
        if (!isWithinAllowedRoots(parentReal, allowedRoots) || !isWithinAllowedRoots(targetStr, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }

        if (!nioExistsNoFollow(targetFile)) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        try {
            if (nioIsSymbolicLink(targetFile) || !nioIsDirectoryNoFollow(targetFile)) {
                nioDelete(targetFile);
                putStr(out, "ok", "1");
                putStr(out, "resolved_path", targetStr);
                putStr(out, "deleted_count", "1");
                return;
            }
            File[] children = targetFile.listFiles();
            if (children == null) {
                putErr(out, "permission_denied", "cannot read directory");
                return;
            }
            if (children.length > 0 && !recursive) {
                putErr(out, "dir_not_empty", "directory is not empty");
                return;
            }
            int count = deleteTree(targetFile);
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", targetStr);
            putStr(out, "deleted_count", Integer.toString(count));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleMkdir(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        boolean createParents = !"0".equals(argStr(args, "create_parents", "1"));

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File target = new File(resolved);
        if (nioExistsNoFollow(target)) {
            putErr(out, "already_exists", "path already exists");
            return;
        }
        File parent = target.getParentFile();
        if (!createParents && parent != null && !parent.exists()) {
            putErr(out, "path_not_found", "parent directory does not exist");
            return;
        }
        try {
            nioCreateDir(target, createParents);
            restoreCommittedFileMode(target);
            String real = resolveRealOrParent(target.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", real);
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleRename(Hashtable args, String allowedRoots, Hashtable out) {
        String rawSrc = argStr(args, "path", "");
        String rawDst = argStr(args, "new_path", "");
        if (rawSrc.length() == 0 || rawDst.length() == 0) {
            putErr(out, "invalid_argument", "path and new_path are required");
            return;
        }
        boolean overwrite = "1".equals(argStr(args, "overwrite", "0"));

        String srcAbsStr = normalizeAbsPath(rawSrc);
        String dstAbsStr = normalizeAbsPath(rawDst);
        File srcAbs = new File(srcAbsStr);
        File dstAbs = new File(dstAbsStr);
        if (isRootPath(srcAbsStr) || srcAbs.getParentFile() == null || srcAbs.getName().length() == 0 ||
            isRootPath(dstAbsStr) || dstAbs.getParentFile() == null || dstAbs.getName().length() == 0) {
            putErr(out, "permission_denied", "refusing to rename root directory");
            return;
        }
        String srcParentReal = resolveRealOrParent(srcAbs.getParentFile().getPath());
        String srcTargetStr = normalizeAbsPath(new File(srcParentReal, srcAbs.getName()).getPath());
        File srcTarget = new File(srcTargetStr);

        String dstParentReal = resolveRealOrParent(dstAbs.getParentFile().getPath());
        String dstTargetStr = normalizeAbsPath(new File(dstParentReal, dstAbs.getName()).getPath());
        File dstTarget = new File(dstTargetStr);

        if (isRootPath(srcTargetStr) || isRootPath(dstTargetStr)) {
            putErr(out, "permission_denied", "refusing to rename root directory");
            return;
        }
        if (!isWithinAllowedRoots(srcParentReal, allowedRoots) ||
            !isWithinAllowedRoots(srcTargetStr, allowedRoots) ||
            !isWithinAllowedRoots(dstParentReal, allowedRoots) ||
            !isWithinAllowedRoots(dstTargetStr, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (!nioExistsNoFollow(srcTarget)) {
            putErr(out, "path_not_found", "source path not found");
            return;
        }
        if (srcTargetStr.equals(dstTargetStr)) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", dstTargetStr);
            return;
        }
        File dstParentFile = new File(dstParentReal);
        if (!dstParentFile.isDirectory()) {
            putErr(out, "path_not_found", "destination parent directory does not exist");
            return;
        }
        String srcPrefix = srcTargetStr.endsWith(File.separator) ? srcTargetStr : srcTargetStr + File.separator;
        if (nioIsDirectoryNoFollow(srcTarget) && !nioIsSymbolicLink(srcTarget) && dstTargetStr.startsWith(srcPrefix)) {
            putErr(out, "invalid_argument", "cannot move directory into itself");
            return;
        }
        if (nioExistsNoFollow(dstTarget) && !overwrite) {
            putErr(out, "already_exists", "destination already exists");
            return;
        }
        try {
            nioMove(srcTarget, dstTarget, false, overwrite);
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", dstTargetStr);
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleCopy(Hashtable args, String allowedRoots, Hashtable out) {
        String rawSrc = argStr(args, "path", "");
        String rawDst = argStr(args, "new_path", argStr(args, "dest_path", ""));
        if (rawSrc.length() == 0 || rawDst.length() == 0) {
            putErr(out, "invalid_argument", "path and new_path are required");
            return;
        }
        boolean overwrite = "1".equals(argStr(args, "overwrite", "0"));
        boolean recursive = !"0".equals(argStr(args, "recursive", "1"));
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));

        String srcAbsStr = normalizeAbsPath(rawSrc);
        String dstAbsStr = normalizeAbsPath(rawDst);
        File srcAbs = new File(srcAbsStr);
        File dstAbs = new File(dstAbsStr);
        if (isRootPath(srcAbsStr) || srcAbs.getParentFile() == null || srcAbs.getName().length() == 0 ||
            isRootPath(dstAbsStr) || dstAbs.getParentFile() == null || dstAbs.getName().length() == 0) {
            putErr(out, "permission_denied", "refusing to copy root directory");
            return;
        }
        String srcParentReal = resolveRealOrParent(srcAbs.getParentFile().getPath());
        String srcTargetStr = normalizeAbsPath(new File(srcParentReal, srcAbs.getName()).getPath());
        File srcTarget = new File(srcTargetStr);

        String dstParentReal = resolveRealOrParent(dstAbs.getParentFile().getPath());
        String dstTargetStr = normalizeAbsPath(new File(dstParentReal, dstAbs.getName()).getPath());
        File dstTarget = new File(dstTargetStr);

        if (isRootPath(srcTargetStr) || isRootPath(dstTargetStr)) {
            putErr(out, "permission_denied", "refusing to copy root directory");
            return;
        }
        if (!isWithinAllowedRoots(srcParentReal, allowedRoots) ||
            !isWithinAllowedRoots(srcTargetStr, allowedRoots) ||
            !isWithinAllowedRoots(dstParentReal, allowedRoots) ||
            !isWithinAllowedRoots(dstTargetStr, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (!nioExistsNoFollow(srcTarget)) {
            putErr(out, "path_not_found", "source path not found");
            return;
        }
        String srcReal = srcTargetStr;
        if (nioIsSymbolicLink(srcTarget)) {
            try {
                srcReal = nioToRealPath(srcTarget);
            } catch (Throwable t) {
                putErr(out, "permission_denied", "refusing unresolved symlink");
                return;
            }
            if (!isWithinAllowedRoots(srcReal, allowedRoots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
        }
        boolean isWin = File.separatorChar == '\\';
        boolean samePath = isWin
            ? (srcTargetStr.equalsIgnoreCase(dstTargetStr) || srcReal.equalsIgnoreCase(dstTargetStr))
            : (srcTargetStr.equals(dstTargetStr) || srcReal.equals(dstTargetStr));
        if (samePath) {
            putErr(out, "invalid_argument", "source and destination are the same");
            return;
        }
        File srcEffective = new File(srcReal);
        boolean srcIsDir = srcEffective.isDirectory();
        if (srcIsDir) {
            if (!recursive) {
                putErr(out, "not_a_file", "source is a directory; set recursive=1");
                return;
            }
            if (isPathInside(dstTargetStr, srcTargetStr, isWin) || isPathInside(dstTargetStr, srcReal, isWin)) {
                putErr(out, "invalid_argument", "cannot copy directory into itself");
                return;
            }
        }
        File dstParentFile = new File(dstParentReal);
        if (!dstParentFile.exists()) {
            if (!createParents) {
                putErr(out, "path_not_found", "destination parent directory does not exist");
                return;
            }
            try {
                nioCreateDir(dstParentFile, true);
            } catch (Throwable t) {
                putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
                return;
            }
            dstParentReal = resolveRealOrParent(dstParentFile.getPath());
            if (!isWithinAllowedRoots(dstParentReal, allowedRoots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
            dstTargetStr = normalizeAbsPath(new File(dstParentReal, dstAbs.getName()).getPath());
            dstTarget = new File(dstTargetStr);
        } else if (!dstParentFile.isDirectory()) {
            putErr(out, "not_a_directory", "destination parent is not a directory");
            return;
        }
        boolean dstExists = nioExistsNoFollow(dstTarget);
        if (dstExists && !overwrite) {
            putErr(out, "already_exists", "destination already exists");
            return;
        }
        try {
            // stats: [0]=copied_files, [1]=copied_dirs, [2]=bytes_copied
            long[] stats = new long[3];
            String err = copyTree(srcEffective, dstTarget, overwrite, allowedRoots, stats);
            if (err != null) {
                int sep = err.indexOf(':');
                putErr(out, sep > 0 ? err.substring(0, sep) : "io_error", sep > 0 ? err.substring(sep + 1) : err);
                return;
            }
            String realDst = resolveRealOrParent(dstTarget.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", realDst);
            putStr(out, "copied_files", Long.toString(stats[0]));
            putStr(out, "copied_dirs", Long.toString(stats[1]));
            putStr(out, "bytes_copied", Long.toString(stats[2]));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static boolean isPathInside(String candidate, String baseDir, boolean isWin) {
        String sep = File.separator;
        String b = baseDir.endsWith(sep) ? baseDir : baseDir + sep;
        if (isWin) return candidate.toLowerCase().startsWith(b.toLowerCase());
        return candidate.startsWith(b);
    }

    private static String copyTree(File src, File dst, boolean overwrite, String allowedRoots, long[] stats) throws Exception {
        if (stats[0] + stats[1] >= 50000L) {
            return "payload_too_large:copy exceeds 50000 entry cap";
        }
        if (nioIsSymbolicLink(src)) {
            String real;
            try {
                real = nioToRealPath(src);
            } catch (Throwable t) {
                return "permission_denied:refusing unresolved symlink";
            }
            if (!isWithinAllowedRoots(real, allowedRoots)) {
                return "permission_denied:path outside allowed_roots";
            }
            File realFile = new File(real);
            if (realFile.isDirectory()) {
                return "permission_denied:refusing symlink directory during recursive copy";
            }
            src = realFile;
        }
        if (src.isDirectory()) {
            if (nioExistsNoFollow(dst)) {
                if (nioIsSymbolicLink(dst)) {
                    if (!overwrite) return "already_exists:destination already exists";
                    nioDelete(dst);
                    nioCreateDir(dst, false);
                } else if (!nioIsDirectoryNoFollow(dst)) {
                    return "not_a_directory:destination is a file";
                }
            } else {
                nioCreateDir(dst, false);
            }
            stats[1]++;
            File[] children = src.listFiles();
            if (children == null) {
                return "permission_denied:cannot read source directory";
            }
            for (int i = 0; i < children.length; i++) {
                File child = children[i];
                String err = copyTree(child, new File(dst, child.getName()), overwrite, allowedRoots, stats);
                if (err != null) return err;
            }
            return null;
        }
        if (!src.isFile()) {
            return "not_a_file:unsupported source entry type";
        }
        if (!nioIsReadable(src)) {
            return "permission_denied:source file not readable";
        }
        if (nioExistsNoFollow(dst)) {
            if (!overwrite) return "already_exists:destination already exists";
            if (nioIsSymbolicLink(dst)) {
                nioDelete(dst);
            } else if (nioIsDirectoryNoFollow(dst)) {
                return "not_a_file:destination is a directory";
            }
        }
        long copied = copySingleFile(src, dst);
        stats[0]++;
        stats[2] += copied;
        return null;
    }

    private static long copySingleFile(File src, File dst) throws Exception {
        long total = 0L;
        FileInputStream fis = null;
        FileOutputStream fos = null;
        try {
            fis = new FileInputStream(src);
            fos = new FileOutputStream(dst, false);
            byte[] buf = new byte[65536];
            int n;
            while ((n = fis.read(buf)) > 0) {
                fos.write(buf, 0, n);
                total += n;
            }
            fos.flush();
        } finally {
            if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} }
            if (fos != null) { try { fos.close(); } catch (Throwable ignored) {} }
        }
        return total;
    }

    private static void handleSetattr(Hashtable args, String allowedRoots, Hashtable out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.length() == 0) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        boolean hasMode = args.containsKey("mode");
        boolean hasMtime = args.containsKey("mtime");
        boolean hasAtime = args.containsKey("atime");
        if (!hasMode && !hasMtime && !hasAtime) {
            putErr(out, "invalid_argument", "at least one of mode, mtime, or atime is required");
            return;
        }
        String modeRaw = argStr(args, "mode", "").trim();
        String mtimeRaw = argStr(args, "mtime", "").trim();
        String atimeRaw = argStr(args, "atime", "").trim();
        int modeVal = 0;
        long mtimeVal = 0L;
        long atimeVal = 0L;
        long[] parsed = new long[1];
        if (hasMode) {
            if (!parseUnsignedAttr(modeRaw, MODE_MASK, parsed)) {
                putErr(out, "invalid_argument", "mode must be an integer from 0 to 4095");
                return;
            }
            modeVal = (int) parsed[0];
        }
        if (hasMtime) {
            if (!parseUnsignedAttr(mtimeRaw, MAX_TIME_SECONDS, parsed)) {
                putErr(out, "invalid_argument", "mtime must be a non-negative integer within range");
                return;
            }
            mtimeVal = parsed[0];
        }
        if (hasAtime) {
            if (!parseUnsignedAttr(atimeRaw, MAX_TIME_SECONDS, parsed)) {
                putErr(out, "invalid_argument", "atime must be a non-negative integer within range");
                return;
            }
            atimeVal = parsed[0];
        }

        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        String resolved = resolveRealOrParent(rawPath);
        if (isRootPath(resolved)) {
            putErr(out, "permission_denied", "refusing to modify root directory");
            return;
        }
        if (!isWithinAllowedRoots(resolved, allowedRoots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        File target = new File(resolved);
        if (!target.exists()) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (hasAtime && !HAS_NIO_ATTRS) {
            putErr(out, "io_error", "setting atime is not supported on this Java runtime");
            return;
        }
        try {
            if (hasMode) {
                nioSetMode(target, modeVal);
                int actual = nioReadMode(target);
                if (actual >= 0 && actual != modeVal) {
                    putErr(out, "io_error", "requested mode was not applied: requested "
                        + modeVal + ", actual " + actual);
                    return;
                }
            }
            if (hasMtime || hasAtime) {
                nioSetTimes(target, hasMtime, mtimeVal, hasAtime, atimeVal);
            }
            String real = resolveRealOrParent(target.getPath());
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", real);
            putStr(out, "mode", Integer.toString(nioReadMode(target)));
            putStr(out, "mtime", Long.toString(nioReadMtimeSeconds(target)));
            putStr(out, "atime", Long.toString(nioReadAtimeSeconds(target)));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static int deleteTree(File f) throws Exception {
        if (nioIsSymbolicLink(f) || !nioIsDirectoryNoFollow(f)) {
            nioDelete(f);
            return 1;
        }
        int cnt = 0;
        File[] children = f.listFiles();
        if (children != null) {
            for (int i = 0; i < children.length; i++) {
                cnt += deleteTree(children[i]);
            }
        }
        nioDelete(f);
        return cnt + 1;
    }

    // ==================== Java 5+ / Optional Java 7+ NIO Bridge ====================

    private static Object toNioPath(File f) throws Exception {
        return M_FILE_TO_PATH.invoke(f, new Object[0]);
    }

    private static Throwable unwrapReflect(Throwable t) {
        if (t instanceof java.lang.reflect.InvocationTargetException && t.getCause() != null) {
            return t.getCause();
        }
        return t;
    }

    private static boolean nioIsSymbolicLink(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_IS_SYMLINK.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        // Java 5-6 fallback: canonical path differs from normalized absolute path when symlinked
        try {
            File canonParent = f.getParentFile() != null ? f.getParentFile().getCanonicalFile() : null;
            File testFile = canonParent != null ? new File(canonParent, f.getName()) : f;
            return !testFile.getCanonicalFile().equals(testFile.getAbsoluteFile());
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static String nioReadSymbolicLink(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                Object target = M_FILES_READ_SYMLINK.invoke(null, new Object[]{p});
                return target != null ? target.toString() : "";
            } catch (Throwable ignored) {}
        }
        try {
            return f.getCanonicalPath();
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static boolean nioExistsNoFollow(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_EXISTS.invoke(null, new Object[]{p, NOFOLLOW_LINK_OPTS}));
            } catch (Throwable ignored) {}
        }
        return f.exists() || nioIsSymbolicLink(f);
    }

    private static boolean nioIsDirectoryNoFollow(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_IS_DIR.invoke(null, new Object[]{p, NOFOLLOW_LINK_OPTS}));
            } catch (Throwable ignored) {}
        }
        return f.isDirectory() && !nioIsSymbolicLink(f);
    }

    private static boolean nioIsReadable(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_IS_READABLE.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        return f.canRead();
    }

    private static boolean nioIsWritable(File f) {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_IS_WRITABLE.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        return f.canWrite();
    }

    private static boolean nioIsExecutable(File f) {
        if (HAS_NIO && M_FILES_IS_EXECUTABLE != null) {
            try {
                Object p = toNioPath(f);
                return Boolean.TRUE.equals(M_FILES_IS_EXECUTABLE.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        try {
            Method m = File.class.getMethod("canExecute", new Class[0]);
            return Boolean.TRUE.equals(m.invoke(f, new Object[0]));
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static int nioReadMode(File f) {
        if (HAS_NIO_ATTRS) {
            try {
                Object p = toNioPath(f);
                Object v = M_FILES_GET_ATTRIBUTE.invoke(null, new Object[]{p, "unix:mode", EMPTY_LINK_OPTS});
                if (v instanceof Number) return ((Number) v).intValue() & MODE_MASK;
            } catch (Throwable ignored) {}
        }
        return -1;
    }

    private static long nioReadAtimeSeconds(File f) {
        if (HAS_NIO_ATTRS) {
            try {
                Object p = toNioPath(f);
                Object v = M_FILES_GET_ATTRIBUTE.invoke(null, new Object[]{p, "basic:lastAccessTime", EMPTY_LINK_OPTS});
                if (v != null) {
                    Object millis = M_FILE_TIME_TO_MILLIS.invoke(v, new Object[0]);
                    if (millis instanceof Number) {
                        long s = ((Number) millis).longValue() / 1000L;
                        return s > 0L ? s : 0L;
                    }
                }
            } catch (Throwable ignored) {}
        }
        return 0L;
    }

    private static long nioReadMtimeSeconds(File f) {
        long ms = f.lastModified();
        if (ms <= 0L) return 0L;
        return ms / 1000L;
    }

    private static void nioSetMode(File f, int mode) throws Exception {
        if (HAS_NIO_ATTRS) {
            try {
                Object p = toNioPath(f);
                M_FILES_SET_ATTRIBUTE.invoke(null,
                    new Object[]{p, "unix:mode", Integer.valueOf(mode), EMPTY_LINK_OPTS});
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (!(cause instanceof UnsupportedOperationException) && !(cause instanceof IllegalArgumentException)) {
                    if (cause instanceof Exception) throw (Exception) cause;
                    throw new IOException(String.valueOf(cause));
                }
            }
        }
        // Java 5/6 (or non-Unix filesystems): best-effort rwx via java.io.File reflection.
        applyFileModeFallback(f, mode);
    }

    private static void applyFileModeFallback(File f, int mode) throws Exception {
        applyFilePermTriad(f, "setReadable",
            (mode & 0400) != 0, (mode & 0040) != 0, (mode & 0004) != 0);
        applyFilePermTriad(f, "setWritable",
            (mode & 0200) != 0, (mode & 0020) != 0, (mode & 0002) != 0);
        applyFilePermTriad(f, "setExecutable",
            (mode & 0100) != 0, (mode & 0010) != 0, (mode & 0001) != 0);
    }

    private static void applyFilePermTriad(File f, String setter, boolean owner, boolean group, boolean other) throws Exception {
        // java.io.File can only address "owner only" or "everybody", so group/other are applied together.
        if (group || other) {
            invokeFilePerm(f, setter, true, false);
            if (!owner) invokeFilePerm(f, setter, false, true);
        } else if (owner) {
            invokeFilePerm(f, setter, false, false);
            invokeFilePerm(f, setter, true, true);
        } else {
            invokeFilePerm(f, setter, false, false);
        }
    }

    private static void invokeFilePerm(File f, String setter, boolean value, boolean ownerOnly) throws Exception {
        Method m;
        try {
            m = File.class.getMethod(setter, new Class[]{Boolean.TYPE, Boolean.TYPE});
        } catch (Throwable t) {
            throw new IOException("permission changes are not supported on this Java runtime");
        }
        Object result;
        try {
            result = m.invoke(f, new Object[]{Boolean.valueOf(value), Boolean.valueOf(ownerOnly)});
        } catch (Throwable t) {
            Throwable cause = unwrapReflect(t);
            if (cause instanceof Exception) throw (Exception) cause;
            throw new IOException(String.valueOf(cause));
        }
        if (!Boolean.TRUE.equals(result)) {
            throw new IOException("failed to change permissions: " + f.getPath());
        }
    }

    private static void nioSetTimes(File f, boolean setMtime, long mtimeSec, boolean setAtime, long atimeSec) throws Exception {
        if (HAS_NIO_ATTRS) {
            try {
                Object p = toNioPath(f);
                Object mtime = setMtime
                    ? M_FILE_TIME_FROM.invoke(null, new Object[]{Long.valueOf(mtimeSec), UNIT_SECONDS})
                    : null;
                Object atime = setAtime
                    ? M_FILE_TIME_FROM.invoke(null, new Object[]{Long.valueOf(atimeSec), UNIT_SECONDS})
                    : null;
                Object view = M_FILES_GET_VIEW.invoke(null,
                    new Object[]{p, BASIC_VIEW_CLASS, EMPTY_LINK_OPTS});
                if (view == null) throw new UnsupportedOperationException("basic file attribute view not available");
                M_BASIC_VIEW_SET_TIMES.invoke(view, new Object[]{mtime, atime, null});
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof UnsupportedOperationException) {
                    if (setAtime) throw new IOException("setting atime is not supported on this filesystem");
                    // mtime-only: fall through to File.setLastModified
                } else {
                    if (cause instanceof Exception) throw (Exception) cause;
                    throw new IOException(String.valueOf(cause));
                }
            }
        }
        if (setAtime) throw new IOException("setting atime is not supported on this filesystem");
        if (setMtime) {
            long millis = mtimeSec * 1000L;
            if (!f.setLastModified(millis)) {
                throw new IOException("failed to set modification time: " + f.getPath());
            }
        }
    }

    private static String nioToRealPath(File f) throws Exception {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                Object real = M_PATH_TO_REAL.invoke(p, new Object[]{EMPTY_LINK_OPTS});
                if (real != null) return real.toString();
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof Exception) throw (Exception) cause;
                throw new IOException(String.valueOf(cause));
            }
        }
        if (!f.exists()) throw new IOException("NoSuchFile: " + f.getPath());
        return f.getCanonicalPath();
    }

    private static void nioDelete(File f) throws Exception {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                M_FILES_DELETE.invoke(null, new Object[]{p});
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof Exception) throw (Exception) cause;
                throw new IOException(String.valueOf(cause));
            }
        }
        if (!f.delete()) {
            throw new IOException("permission denied or cannot delete: " + f.getPath());
        }
    }

    private static void nioCreateDir(File f, boolean parents) throws Exception {
        if (HAS_NIO) {
            try {
                Object p = toNioPath(f);
                if (parents) {
                    M_FILES_CREATE_DIRS.invoke(null, new Object[]{p, EMPTY_FILE_ATTRS});
                } else {
                    M_FILES_CREATE_DIR.invoke(null, new Object[]{p, EMPTY_FILE_ATTRS});
                }
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof Exception) throw (Exception) cause;
                throw new IOException(String.valueOf(cause));
            }
        }
        boolean ok = parents ? f.mkdirs() : f.mkdir();
        if (!ok && !f.isDirectory()) {
            throw new IOException("permission denied: failed to create directory " + f.getPath());
        }
    }

    private static void nioCopyReplace(File src, File dst) throws Exception {
        if (HAS_NIO) {
            try {
                M_FILES_COPY.invoke(null, new Object[]{toNioPath(src), toNioPath(dst), OPT_COPY_REPLACE});
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof Exception) throw (Exception) cause;
                throw new IOException(String.valueOf(cause));
            }
        }
        FileInputStream fis = null;
        FileOutputStream fos = null;
        try {
            fis = new FileInputStream(src);
            fos = new FileOutputStream(dst, false);
            byte[] buf = new byte[65536];
            int n;
            while ((n = fis.read(buf)) > 0) {
                fos.write(buf, 0, n);
            }
            fos.flush();
        } finally {
            if (fis != null) { try { fis.close(); } catch (Throwable ignored) {} }
            if (fos != null) { try { fos.close(); } catch (Throwable ignored) {} }
        }
    }

    private static void nioMove(File src, File dst, boolean atomic, boolean overwrite) throws Exception {
        if (HAS_NIO) {
            try {
                Object opts = atomic ? (overwrite ? OPT_COPY_ATOMIC_REPLACE : OPT_COPY_NONE) : (overwrite ? OPT_COPY_REPLACE : OPT_COPY_NONE);
                M_FILES_MOVE.invoke(null, new Object[]{toNioPath(src), toNioPath(dst), opts});
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapReflect(t);
                if (cause instanceof Exception) throw (Exception) cause;
                throw new IOException(String.valueOf(cause));
            }
        }
        if (dst.exists() && !overwrite) {
            throw new IOException("FileAlreadyExists: " + dst.getPath());
        }
        if (src.renameTo(dst)) return;
        File backup = null;
        if (overwrite && dst.exists()) {
            backup = new File(dst.getParentFile(), ".fs-bak-" + System.nanoTime());
            if (dst.renameTo(backup)) {
                if (src.renameTo(dst)) {
                    backup.delete();
                    return;
                }
                backup.renameTo(dst);
            }
        }
        if (atomic) {
            throw new IOException("atomic rename unsupported across filesystems");
        }
        nioCopyReplace(src, dst);
        src.delete();
    }

    // ==================== Sorting (no inner Comparator classes) ====================

    private static void sortEntries(List<Object[]> list, String sortBy, boolean desc) {
        int n = list.size();
        if (n <= 1) return;
        int[] gaps = new int[]{701, 301, 132, 57, 23, 10, 4, 1};
        for (int g = 0; g < gaps.length; g++) {
            int gap = gaps[g];
            for (int i = gap; i < n; i++) {
                Object[] temp = list.get(i);
                int j = i;
                while (j >= gap && compareEntries(list.get(j - gap), temp, sortBy, desc) > 0) {
                    list.set(j, list.get(j - gap));
                    j -= gap;
                }
                list.set(j, temp);
            }
        }
    }

    private static int compareEntries(Object[] a, Object[] b, String sortBy, boolean desc) {
        boolean aDir = "dir".equals(a[2]);
        boolean bDir = "dir".equals(b[2]);
        if (aDir != bDir) return aDir ? -1 : 1;
        int cmp;
        if ("size".equals(sortBy)) {
            long sa = ((Long) a[3]).longValue();
            long sb = ((Long) b[3]).longValue();
            cmp = sa < sb ? -1 : (sa > sb ? 1 : 0);
        } else if ("mtime".equals(sortBy)) {
            long ma = ((Long) a[4]).longValue();
            long mb = ((Long) b[4]).longValue();
            cmp = ma < mb ? -1 : (ma > mb ? 1 : 0);
        } else {
            cmp = ((String) a[0]).compareTo((String) b[0]);
        }
        if (cmp != 0) return desc ? -cmp : cmp;
        return ((String) a[0]).compareTo((String) b[0]);
    }

    // ==================== Path & Security Helpers ====================

    private static String normalizeAbsPath(String raw) {
        String p = (raw != null && raw.length() > 0) ? raw : System.getProperty("user.dir", "/");
        File f = new File(p);
        String abs = f.getAbsolutePath();
        boolean isWin = File.separatorChar == '\\';
        String unified = abs.replace('\\', '/');
        String prefix = "";
        String rest = unified;
        if (unified.length() >= 2 && Character.isLetter(unified.charAt(0)) && unified.charAt(1) == ':') {
            prefix = unified.substring(0, 2);
            rest = unified.substring(2);
            if (rest.startsWith("/")) {
                prefix = prefix + "/";
                rest = rest.substring(1);
            }
        } else if (unified.startsWith("//")) {
            prefix = "//";
            rest = unified.substring(2);
        } else if (unified.startsWith("/")) {
            prefix = "/";
            rest = unified.substring(1);
        }
        String[] segs = rest.split("/");
        List<String> stack = new ArrayList<String>(segs.length);
        for (int i = 0; i < segs.length; i++) {
            String s = segs[i];
            if (s.length() == 0 || ".".equals(s)) continue;
            if ("..".equals(s)) {
                if (!stack.isEmpty()) stack.remove(stack.size() - 1);
                continue;
            }
            stack.add(s);
        }
        StringBuilder sb = new StringBuilder(abs.length());
        sb.append(prefix);
        for (int i = 0; i < stack.size(); i++) {
            if (i > 0) sb.append('/');
            sb.append(stack.get(i));
        }
        String out = sb.length() == 0 ? "/" : sb.toString();
        return isWin ? out.replace('/', '\\') : out;
    }

    private static boolean isDanglingSymlink(String raw) {
        if (raw == null || raw.length() == 0) return false;
        File abs = new File(normalizeAbsPath(raw));
        if (nioIsSymbolicLink(abs)) {
            try {
                nioToRealPath(abs);
                return false;
            } catch (Throwable t) {
                return true;
            }
        }
        return false;
    }

    private static String resolveRealOrParent(String raw) {
        String absStr = normalizeAbsPath(raw);
        File abs = new File(absStr);
        try {
            return nioToRealPath(abs);
        } catch (Throwable ignored) {}
        List<String> tail = new ArrayList<String>();
        File cur = abs;
        while (true) {
            File parent = cur.getParentFile();
            if (parent == null) {
                return absStr;
            }
            String fn = cur.getName();
            if (fn != null && fn.length() > 0) tail.add(0, fn);
            cur = parent;
            try {
                String realAnc = nioToRealPath(cur);
                File rebuilt = new File(realAnc);
                for (int i = 0; i < tail.size(); i++) {
                    rebuilt = new File(rebuilt, tail.get(i));
                }
                return normalizeAbsPath(rebuilt.getPath());
            } catch (Throwable ignored) {}
        }
    }

    private static boolean isWithinAllowedRoots(String resolved, String allowedRootsRaw) {
        if (allowedRootsRaw == null || allowedRootsRaw.length() == 0) return true;
        String[] lines = allowedRootsRaw.split("\n");
        List<String> roots = new ArrayList<String>();
        for (int i = 0; i < lines.length; i++) {
            String t = lines[i].trim();
            if (t.length() > 0) roots.add(t);
        }
        if (roots.isEmpty()) return true;
        String normTarget = trimTrailingSep(resolved);
        for (int i = 0; i < roots.size(); i++) {
            String normRoot = trimTrailingSep(resolveRealOrParent(roots.get(i)));
            if (normTarget.equals(normRoot)) return true;
            String prefix = "/".equals(normRoot) || normRoot.endsWith(File.separator)
                ? normRoot : (normRoot + File.separator);
            if (normTarget.startsWith(prefix)) return true;
        }
        return false;
    }

    private static String trimTrailingSep(String p) {
        if (p == null || p.length() == 0) return "/";
        while (p.length() > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
            if (p.length() == 3 && p.charAt(1) == ':') break;
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean isRootPath(String p) {
        if (p == null) return false;
        String s = p.replace('\\', '/');
        if ("/".equals(s)) return true;
        if (s.length() == 2 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':') return true;
        if (s.length() == 3 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':' && s.charAt(2) == '/') return true;
        return false;
    }

    private static boolean isValidUploadId(String s) {
        if (s == null || s.length() == 0 || s.length() > 64) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            boolean ok = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
                || c == '.' || c == '_' || c == '-';
            if (!ok) return false;
        }
        return true;
    }

    private static boolean detectBinary(byte[] buf) {
        int n = Math.min(buf.length, 8192);
        if (n == 0) return false;
        int ctrl = 0;
        for (int i = 0; i < n; i++) {
            int b = buf[i] & 0xff;
            if (b == 0) return true;
            if (b < 7 || (b > 13 && b < 32 && b != 27)) ctrl++;
        }
        return ((double) ctrl / (double) n) > 0.1;
    }

    private static String hashFile(File f, String algorithm) throws Exception {
        MessageDigest md = MessageDigest.getInstance(algorithm);
        FileInputStream fis = new FileInputStream(f);
        try {
            byte[] buf = new byte[65536];
            int n;
            while ((n = fis.read(buf)) > 0) {
                md.update(buf, 0, n);
            }
        } finally {
            fis.close();
        }
        return hexEncode(md.digest());
    }

    private static String hexEncode(byte[] digest) {
        char[] hex = "0123456789abcdef".toCharArray();
        char[] out = new char[digest.length * 2];
        for (int i = 0; i < digest.length; i++) {
            int v = digest[i] & 0xff;
            out[i * 2] = hex[v >>> 4];
            out[i * 2 + 1] = hex[v & 0x0f];
        }
        return new String(out);
    }

    private static String mapExceptionCode(Throwable t) {
        if (t == null) return "io_error";
        String cn = t.getClass().getName();
        String msg = t.getMessage() != null ? t.getMessage().toLowerCase() : "";
        if (cn.indexOf("NoSuchFile") >= 0 || cn.indexOf("FileNotFound") >= 0) {
            if (msg.indexOf("permission") >= 0 || msg.indexOf("denied") >= 0) return "permission_denied";
            return "path_not_found";
        }
        if (cn.indexOf("AccessDenied") >= 0 || cn.indexOf("SecurityException") >= 0 || msg.indexOf("permission") >= 0 || msg.indexOf("denied") >= 0) {
            return "permission_denied";
        }
        if (cn.indexOf("DirectoryNotEmpty") >= 0) return "dir_not_empty";
        if (cn.indexOf("NotDirectory") >= 0) return "not_a_directory";
        if (cn.indexOf("FileAlreadyExists") >= 0) return "already_exists";
        return "io_error";
    }

    private static String argStr(Hashtable a, String k, String def) {
        byte[] b = (byte[]) a.get(k);
        if (b == null || b.length == 0) return def;
        try { return new String(b, "UTF-8"); } catch (Throwable t) { return def; }
    }

    private static int argInt(Hashtable a, String k, int def) {
        String s = argStr(a, k, "");
        if (s.length() == 0) return def;
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static long argLong(Hashtable a, String k, long def) {
        String s = argStr(a, k, "");
        if (s.length() == 0) return def;
        try { return Long.parseLong(s.trim()); } catch (Throwable t) { return def; }
    }

    private static boolean parseUnsignedAttr(String s, long max, long[] result) {
        if (s == null || s.length() == 0) return false;
        long value = 0L;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < '0' || c > '9') return false;
            value = value * 10L + (long) (c - '0');
            if (value > max) return false;
        }
        result[0] = value;
        return true;
    }

    private static void putStr(Hashtable out, String k, String v) {
        try { out.put(k, v.getBytes("UTF-8")); } catch (Throwable t) { out.put(k, v.getBytes()); }
    }

    private static void putErr(Hashtable out, String code, String msg) {
        putStr(out, "ok", "0");
        putStr(out, "error_code", code);
        putStr(out, "error_message", msg != null ? msg : code);
    }

    private static String js(String s) {
        if (s == null) return "\"\"";
        StringBuilder sb = new StringBuilder(s.length() + 4);
        sb.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"') sb.append("\\\"");
            else if (c == '\\') sb.append("\\\\");
            else if (c == '\n') sb.append("\\n");
            else if (c == '\r') sb.append("\\r");
            else if (c == '\t') sb.append("\\t");
            else if (c < 0x20) {
                String h = Integer.toHexString(c);
                sb.append("\\u00").append(h.length() < 2 ? "0" : "").append(h);
            } else {
                sb.append(c);
            }
        }
        return sb.append('"').toString();
    }
}
