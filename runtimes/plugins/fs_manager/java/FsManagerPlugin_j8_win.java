import java.io.ByteArrayOutputStream;
import java.io.Closeable;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.RandomAccessFile;
import java.nio.charset.StandardCharsets;
import java.nio.file.AccessDeniedException;
import java.nio.file.AtomicMoveNotSupportedException;
import java.nio.file.DirectoryNotEmptyException;
import java.nio.file.DirectoryStream;
import java.nio.file.FileAlreadyExistsException;
import java.nio.file.Files;
import java.nio.file.InvalidPathException;
import java.nio.file.LinkOption;
import java.nio.file.NoSuchFileException;
import java.nio.file.NotDirectoryException;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.nio.file.StandardCopyOption;
import java.nio.file.StandardOpenOption;
import java.nio.file.attribute.BasicFileAttributeView;
import java.nio.file.attribute.DosFileAttributeView;
import java.nio.file.attribute.FileTime;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.TimeUnit;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class FsManagerPlugin_j8_win {

    private static final int MAX_WRITE_BYTES = 512 * 1024;
    private static final int MAX_READ_BYTES = 512 * 1024;
    private static final int MAX_CHUNK_BYTES = 1024 * 1024;
    private static final int MODE_MASK = 4095; // octal 07777: rwx + setuid/setgid/sticky
    private static final long MAX_TIME_SECONDS = 253402300799L; // 9999-12-31T23:59:59Z

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("stream".equals(action) && ctx.length >= 4 && ctx[2] instanceof Map) {
            return runStream((String) ctx[1], (Map) ctx[2], ctx[3]);
        }
        if (!"exec".equals(action) || ctx.length < 3 || !(ctx[1] instanceof Map) || !(ctx[2] instanceof Map)) return false;
        runExec(flattenArgs((Map) ctx[1]), (Map) ctx[2]);
        return true;
    }

    private static Map flattenArgs(Map args) {
        Map out = new HashMap(args.size());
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

    private static String joinList(List list, String sep) {
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) out.append(sep);
            Object v = list.get(i);
            out.append(v instanceof byte[] ? new String((byte[]) v, StandardCharsets.UTF_8) : String.valueOf(v));
        }
        return out.toString();
    }

    private static byte[] utf8(String v) {
        return v.getBytes(StandardCharsets.UTF_8);
    }

    private static boolean runStream(String target, Map args, Object sink) {
        if (!"fs.download".equals(target) && !"fs.upload".equals(target) && !"log.tail".equals(target)) return false;
        Map flat = flattenArgs(args);
        String path = argStr(flat, "path", "");
        try {
            if (path.isEmpty() || isDanglingSymlink(path)) return false;
            return "fs.upload".equals(target) ? streamUpload(path, flat, sink) : streamRead(target, path, flat, sink);
        } catch (Throwable t) {
            return false;
        }
    }

    private static boolean streamRead(String target, String path, Map args, Object sink) throws Exception {
        String resolved = resolveRealOrParent(path);
        if (!isWithinAllowedRoots(resolved, argStr(args, "allowed_roots", ""))) return false;
        Path file = Paths.get(resolved);
        if (!Files.isRegularFile(file) || !Files.isReadable(file)) return false;
        long offset = argLong(args, "offset", 0L);
        if (offset < 0L || offset > Files.size(file)) return false;
        boolean follow = "log.tail".equals(target);
        long deadline = System.currentTimeMillis() + clamp(argInt(args, "idle_ms", 1000), 0, 25000);
        RandomAccessFile input = new RandomAccessFile(file.toFile(), "r");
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
                if (!sink.equals(new Object[]{"write", slice(buffer, count)})) return false;
            }
        } finally {
            closeQuietly(input);
        }
        return sink.equals(new Object[]{"end"});
    }

    private static boolean streamUpload(String path, Map args, Object sink) throws Exception {
        String resolved = resolveRealOrParent(path);
        if (!isWithinAllowedRoots(resolved, argStr(args, "allowed_roots", ""))) return false;
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        Path target = Paths.get(resolved);
        if (Files.exists(target, LinkOption.NOFOLLOW_LINKS) && (!Files.isRegularFile(target) || !overwrite)) return false;
        Path parent = target.getParent();
        if (parent != null && !Files.isDirectory(parent)) {
            if (!createParents) return false;
            Files.createDirectories(parent);
        }
        Path temporary = Files.createTempFile(parent != null ? parent : Paths.get("."), ".fs-stream-", ".part");
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        OutputStream output = null;
        boolean committed = false;
        try {
            output = Files.newOutputStream(temporary, StandardOpenOption.WRITE, StandardOpenOption.TRUNCATE_EXISTING);
            Integer chunkCap = Integer.valueOf(262144);
            while (true) {
                byte[][] holder = new byte[1][];
                if (!sink.equals(new Object[]{"read", holder, chunkCap})) return false;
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
            String expected = argStr(args, "sha256", argStr(args, "expected_sha256", "")).toLowerCase(Locale.ROOT);
            if (!expected.isEmpty() && !expected.equals(actual)) return false;
            if (Files.exists(target, LinkOption.NOFOLLOW_LINKS) && !overwrite) return false;
            moveFile(temporary, target, false, overwrite);
            committed = true;
        } finally {
            closeQuietly(output);
            if (!committed) deleteQuietly(temporary);
        }
        return sink.equals(new Object[]{"end"});
    }

    private static void runExec(Map args, Map out) {
        String op = argStr(args, "action", "");
        String roots = argStr(args, "allowed_roots", "");
        try {
            if ("list".equals(op)) handleList(args, roots, out);
            else if ("read".equals(op)) handleRead(args, roots, out);
            else if ("write".equals(op)) handleWrite(args, roots, out);
            else if ("upload".equals(op)) handleUpload(args, roots, out);
            else if ("download".equals(op)) handleDownload(args, roots, out);
            else if ("hash".equals(op)) handleHash(args, roots, out);
            else if ("delete".equals(op)) handleDelete(args, roots, out);
            else if ("mkdir".equals(op)) handleMkdir(args, roots, out);
            else if ("rename".equals(op)) handleRename(args, roots, out);
            else if ("copy".equals(op)) handleCopy(args, roots, out);
            else if ("setattr".equals(op)) handleSetattr(args, roots, out);
            else putErr(out, "invalid_argument", "unknown action: ".concat(op));
        } catch (AccessDeniedException e) {
            putErr(out, "permission_denied", String.valueOf(e.getMessage()));
        } catch (FileAlreadyExistsException e) {
            putErr(out, "already_exists", String.valueOf(e.getMessage()));
        } catch (DirectoryNotEmptyException e) {
            putErr(out, "dir_not_empty", String.valueOf(e.getMessage()));
        } catch (NotDirectoryException e) {
            putErr(out, "not_a_directory", String.valueOf(e.getMessage()));
        } catch (InvalidPathException e) {
            putErr(out, "invalid_argument", e.getMessage());
        } catch (NoSuchFileException e) {
            putErr(out, mapExceptionCode(e), String.valueOf(e.getMessage()));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleList(Map args, String roots, Map out) throws IOException {
        String rawPath = argStr(args, "path", "");
        if (rawPath.isEmpty()) rawPath = System.getProperty("user.dir", "C:\\");
        int page = argInt(args, "page", 1);
        if (page < 1) page = 1;
        int pageSize = clamp(argInt(args, "page_size", 100), 1, 500);
        String sortBy = argStr(args, "sort", "name");
        boolean desc = "desc".equals(argStr(args, "order", "asc"));

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        Path dir = Paths.get(resolved);
        if (!Files.exists(dir)) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (!Files.isDirectory(dir)) {
            putErr(out, "not_a_directory", "path is not a directory");
            return;
        }

        List children = listDir(dir, 50001);
        if (children.size() > 50000) {
            putErr(out, "payload_too_large", "directory exceeds 50000 entry listing cap");
            return;
        }

        List entries = new ArrayList(children.size());
        for (int i = 0; i < children.size(); i++) {
            entries.add(statChild((Path) children.get(i)));
        }

        sortEntries(entries, sortBy, desc);

        int total = entries.size();
        int start = (page - 1) * pageSize;
        int end = start + pageSize;
        if (end > total) end = total;

        StringBuilder sb = new StringBuilder(end > start ? (end - start) * 96 : 64);
        sb.append('[');
        for (int i = start; i < end; i++) {
            if (i > start) sb.append(',');
            Object[] e = (Object[]) entries.get(i);
            long[] m = (long[]) e[3];
            sb.append("{\"name\":").append(js((String) e[0]))
              .append(",\"path\":").append(js((String) e[1]))
              .append(",\"type\":").append(js((String) e[2]))
              .append(",\"size\":").append(m[0])
              .append(",\"mtime\":").append(m[1])
              .append(",\"readable\":").append((m[2] & 1L) != 0 ? "true" : "false")
              .append(",\"writable\":").append((m[2] & 2L) != 0 ? "true" : "false")
              .append(",\"symlink_target\":").append(js((String) e[4]))
              .append(",\"mode\":").append(m[3])
              .append(",\"atime\":").append(m[4])
              .append(",\"executable\":").append((m[2] & 4L) != 0 ? "true" : "false")
              .append('}');
        }
        sb.append(']');

        String parentPath = (!isWinRootPath(resolved) && dir.getParent() != null) ? dir.getParent().toString() : "";

        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolved);
        putStr(out, "parent_path", parentPath);
        putStr(out, "total", String.valueOf(total));
        putStr(out, "page", String.valueOf(page));
        putStr(out, "page_size", String.valueOf(pageSize));
        putStr(out, "has_more", end < total ? "1" : "0");
        putStr(out, "entries", sb.toString());
    }

    private static void handleRead(Map args, String roots, Map out) throws IOException {
        Path p = requireReadableFile(argStr(args, "path", ""), roots, out);
        if (p == null) return;
        String resolved = p.toString();
        long fileSize = Files.size(p);

        if ("lines".equals(argStr(args, "mode", "bytes"))) {
            int startLine = argInt(args, "start_line", 1);
            if (startLine < 1) startLine = 1;
            readLinesMode(p, resolved, fileSize, startLine, clamp(argInt(args, "limit", 200), 1, 1000), out);
            return;
        }

        long offset = argLong(args, "offset", 0L);
        int limit = clamp(argInt(args, "limit", 65536), 1, MAX_READ_BYTES);
        if (offset < 0L || offset > fileSize) {
            putErr(out, "invalid_range", "offset out of range");
            return;
        }
        long rem = fileSize - offset;
        byte[] content = readRange(p, offset, rem < limit ? (int) rem : limit);
        boolean isBin = detectBinary(content);
        if (!isBin && offset > 0L && fileSize > 0L) {
            isBin = detectBinary(readRange(p, 0L, fileSize < 8192L ? (int) fileSize : 8192));
        }
        long nextOffset = offset + content.length;
        putReadResult(out, resolved, fileSize, String.valueOf(offset), String.valueOf(nextOffset),
                nextOffset >= fileSize, isBin, content);
    }

    private static void readLinesMode(Path p, String resolved, long fileSize, int startLine, int maxLines, Map out) throws IOException {
        byte[] probe = readRange(p, 0L, fileSize < 8192L ? (int) fileSize : 8192);
        if (detectBinary(probe)) {
            putReadResult(out, resolved, fileSize, "0", String.valueOf(probe.length), probe.length >= fileSize, true, probe);
            return;
        }
        ByteArrayOutputStream result = new ByteArrayOutputStream();
        ByteArrayOutputStream lineBuf = new ByteArrayOutputStream(256);
        byte[] ioBuf = new byte[65536];
        int curLine = 1, linesRead = 0;
        boolean hitCap = false, streamEof = false;
        InputStream in = Files.newInputStream(p);
        try {
            int n;
            while (!hitCap && linesRead < maxLines && (n = in.read(ioBuf)) != -1) {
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
                                if (i == n - 1 && in.read() == -1) streamEof = true;
                                break;
                            }
                        }
                        curLine++;
                        lineBuf.reset();
                    }
                }
            }
        } finally {
            closeQuietly(in);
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
        putReadResult(out, resolved, fileSize, String.valueOf(startLine), String.valueOf(startLine + linesRead),
                !hitCap && streamEof, false, result.toByteArray());
    }

    private static void putReadResult(Map out, String resolved, long fileSize, String off, String nextOff,
                                      boolean eof, boolean isBin, byte[] content) {
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolved);
        putStr(out, "file_size", String.valueOf(fileSize));
        putStr(out, "offset", off);
        putStr(out, "next_offset", nextOff);
        putStr(out, "eof", eof ? "1" : "0");
        putStr(out, "is_binary", isBin ? "1" : "0");
        putStr(out, "encoding", isBin ? "binary" : "utf-8");
        out.put("content", content);
    }

    private static void handleWrite(Map args, String roots, Map out) throws IOException {
        String rawPath = argStr(args, "path", "");
        if (rawPath.isEmpty()) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing to write through unresolved symlink");
            return;
        }
        byte[] content = argBytes(args, "content");
        if (content.length > MAX_WRITE_BYTES) {
            putErr(out, "payload_too_large", "content exceeds 512 KiB");
            return;
        }
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        Path target = Paths.get(resolved);
        if (!prepareWriteTarget(target, !"0".equals(argStr(args, "overwrite", "1")),
                "1".equals(argStr(args, "create_parents", "0")), true, out)) {
            return;
        }
        Files.write(target, content, StandardOpenOption.CREATE, StandardOpenOption.TRUNCATE_EXISTING, StandardOpenOption.WRITE);
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolveRealOrParent(target.toString()));
        putStr(out, "bytes_written", String.valueOf(content.length));
        putStr(out, "mtime", String.valueOf(Files.getLastModifiedTime(target).toMillis() / 1000L));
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
            md.update(utf8(host.concat("|").concat(tmp)));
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

    private static boolean validateChunkIntegrity(Map args, byte[] chunk, Map out) {
        String chunkLenRaw = argStr(args, "chunk_len", "").trim();
        if (!chunkLenRaw.isEmpty()) {
            int expectedLen = -1;
            try { expectedLen = Integer.parseInt(chunkLenRaw); } catch (Throwable ignored) {}
            if (expectedLen < 0 || expectedLen != chunk.length) {
                putErr(out, "chunk_corrupted", "chunk length mismatch: expected " + chunkLenRaw + ", got " + chunk.length);
                return false;
            }
        }
        String expectedMd5 = argStr(args, "chunk_md5", "").trim().toLowerCase(Locale.ROOT);
        if (!expectedMd5.isEmpty()) {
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

    private static void applyUploadMtime(Map args, Path target, Map out) {
        String mtimeRaw = argStr(args, "mtime", "").trim();
        if (mtimeRaw.isEmpty()) return;
        try {
            long reqMtime = Long.parseLong(mtimeRaw);
            if (reqMtime > 0L && reqMtime <= MAX_TIME_SECONDS) {
                try { Files.setLastModifiedTime(target, FileTime.from(reqMtime, TimeUnit.SECONDS)); } catch (Throwable ignored) {}
                putStr(out, "mtime", String.valueOf(readMtimeSeconds(target)));
            }
        } catch (Throwable ignored) {}
    }

    private static void handleUpload(Map args, String roots, Map out) throws Exception {
        String uploadId = argStr(args, "upload_id", "");
        if (!isValidUploadId(uploadId)) {
            putErr(out, "invalid_argument", "invalid upload_id");
            return;
        }
        String nodeId = computeNodeId();
        String expectedNodeId = argStr(args, "expected_node_id", "").trim();
        if (!expectedNodeId.isEmpty() && !expectedNodeId.equalsIgnoreCase(nodeId)) {
            putErr(out, "node_mismatch", "upload routed to different backend node: expected " + expectedNodeId + ", got " + nodeId);
            return;
        }

        String stagingMode = argStr(args, "staging_mode", "system_tmp").trim().toLowerCase(Locale.ROOT);
        if (stagingMode.isEmpty()) stagingMode = "system_tmp";
        boolean isSystemTmp = "system_tmp".equals(stagingMode);
        boolean isTargetDir = "target_dir".equals(stagingMode);
        boolean isCustomDir = "custom_dir".equals(stagingMode);
        boolean isInPlace = "in_place".equals(stagingMode);
        if (!isSystemTmp && !isTargetDir && !isCustomDir && !isInPlace) {
            putErr(out, "invalid_argument", "unsupported staging_mode: ".concat(stagingMode));
            return;
        }

        boolean abortUpload = "1".equals(argStr(args, "abort", "0"));
        boolean probeUpload = "1".equals(argStr(args, "probe", "0"));
        String rawPath = argStr(args, "path", "");
        if (isInPlace) {
            handleUploadInPlace(args, roots, rawPath, nodeId, abortUpload, probeUpload, out);
            return;
        }

        Path stageDir;
        if (isSystemTmp) {
            stageDir = Paths.get(System.getProperty("java.io.tmpdir", "C:\\Windows\\Temp"));
        } else if (isTargetDir) {
            if (rawPath.isEmpty()) {
                putErr(out, "invalid_argument", "path is required");
                return;
            }
            if (isDanglingSymlink(rawPath)) {
                putErr(out, "permission_denied", "refusing to upload through unresolved symlink");
                return;
            }
            String resolvedForStage = resolveRealOrParent(rawPath);
            if (!isWithinAllowedRoots(resolvedForStage, roots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
            stageDir = Paths.get(resolvedForStage).getParent();
            if (stageDir == null) {
                putErr(out, "invalid_argument", "target path has no parent directory");
                return;
            }
        } else {
            String stagingDirRaw = argStr(args, "staging_dir", "").trim();
            if (stagingDirRaw.isEmpty()) {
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
            if (!isWithinAllowedRoots(resolvedStagingDir, roots)) {
                putErr(out, "permission_denied", "staging_dir outside allowed_roots");
                return;
            }
            stageDir = Paths.get(resolvedStagingDir);
        }

        Path tmpFile = stageDir.resolve(".upl-".concat(uploadId).concat(".part"));
        if (abortUpload) {
            if (Files.isDirectory(stageDir) && !Files.isSymbolicLink(tmpFile)) deleteQuietly(tmpFile);
            putStr(out, "ok", "1");
            putStr(out, "aborted", "1");
            putStr(out, "node_id", nodeId);
            return;
        }
        if (probeUpload) {
            if ((isTargetDir || isCustomDir) && !Files.exists(stageDir)) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if ((isTargetDir || isCustomDir) && !Files.isDirectory(stageDir)) {
                putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                return;
            }
            if (Files.isSymbolicLink(tmpFile)) {
                putErr(out, "permission_denied", "refusing symlink temp file");
                return;
            }
            if (!Files.exists(tmpFile, LinkOption.NOFOLLOW_LINKS)) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if (!Files.isRegularFile(tmpFile, LinkOption.NOFOLLOW_LINKS)) {
                putErr(out, "io_error", "upload temp path is not a regular file");
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exists", "1");
            putStr(out, "received_bytes", String.valueOf(Files.size(tmpFile)));
            putStr(out, "node_id", nodeId);
            return;
        }

        long offset = argLong(args, "offset", -1L);
        byte[] chunk = argBytes(args, "chunk");
        if (rawPath.isEmpty()) {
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
        if (!validateChunkIntegrity(args, chunk, out)) return;

        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }

        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        Path target = Paths.get(resolved);
        if (offset == 0L) {
            if (!prepareWriteTarget(target, overwrite, createParents, false, out)) return;
            if (isTargetDir || isCustomDir) {
                if (!Files.exists(stageDir)) {
                    if (!createParents) {
                        putErr(out, "path_not_found", isCustomDir ? "staging_dir does not exist" : "parent directory does not exist");
                        return;
                    }
                    try {
                        Files.createDirectories(stageDir);
                    } catch (Throwable t) {
                        putErr(out, "permission_denied", isCustomDir ? "failed to create staging_dir" : "failed to create parent directory");
                        return;
                    }
                } else if (!Files.isDirectory(stageDir)) {
                    putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                    return;
                }
            }
        } else if (isTargetDir || isCustomDir) {
            if (!Files.exists(stageDir)) {
                putErr(out, "invalid_range", "upload session not found");
                return;
            }
            if (!Files.isDirectory(stageDir)) {
                putErr(out, "not_a_directory", isCustomDir ? "staging_dir is not a directory" : "parent path is not a directory");
                return;
            }
        }

        if (Files.isSymbolicLink(tmpFile)) {
            putErr(out, "permission_denied", "refusing symlink temp file");
            return;
        }

        try {
            if (offset == 0L) {
                Files.write(tmpFile, chunk, StandardOpenOption.CREATE, StandardOpenOption.TRUNCATE_EXISTING, StandardOpenOption.WRITE);
            } else {
                if (!Files.exists(tmpFile, LinkOption.NOFOLLOW_LINKS)) {
                    putErr(out, "invalid_range", "upload session not found");
                    return;
                }
                if (!Files.isRegularFile(tmpFile, LinkOption.NOFOLLOW_LINKS)) {
                    putErr(out, "io_error", "upload temp path is not a regular file");
                    return;
                }
                long curSz = Files.size(tmpFile);
                if (curSz != offset) {
                    putErr(out, "invalid_range", "expected offset ".concat(String.valueOf(curSz)).concat(", got ").concat(String.valueOf(offset)));
                    return;
                }
                if (chunk.length > 0) Files.write(tmpFile, chunk, StandardOpenOption.APPEND, StandardOpenOption.WRITE);
            }
        } catch (Throwable t) {
            putErr(out, "io_error", String.valueOf(t.getMessage()));
            return;
        }

        long received = offset + chunk.length;
        if (!"1".equals(argStr(args, "is_last", "0"))) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "received_bytes", String.valueOf(received));
            putStr(out, "finished", "0");
            putStr(out, "node_id", nodeId);
            return;
        }

        commitUpload(args, tmpFile, target, received, overwrite, createParents, nodeId, out);
    }

    private static void handleUploadInPlace(Map args, String roots, String rawPath, String nodeId,
                                            boolean abortUpload, boolean probeUpload, Map out) throws Exception {
        if (rawPath.isEmpty()) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing to upload through unresolved symlink");
            return;
        }
        Path rawAbs = Paths.get(normalizeAbsPath(rawPath));
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        Path target = Paths.get(resolved);
        boolean isSym = Files.isSymbolicLink(rawAbs) || Files.isSymbolicLink(target);
        if (abortUpload) {
            if ("1".equals(argStr(args, "abort_unlink", "0")) && !isSym
                    && Files.exists(target, LinkOption.NOFOLLOW_LINKS)
                    && Files.isRegularFile(target, LinkOption.NOFOLLOW_LINKS)) {
                deleteQuietly(target);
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
            if (!Files.exists(target, LinkOption.NOFOLLOW_LINKS)) {
                putStr(out, "ok", "1");
                putStr(out, "exists", "0");
                putStr(out, "received_bytes", "0");
                putStr(out, "node_id", nodeId);
                return;
            }
            if (Files.isDirectory(target, LinkOption.NOFOLLOW_LINKS) || !Files.isRegularFile(target, LinkOption.NOFOLLOW_LINKS)) {
                putErr(out, "io_error", "upload target path is not a regular file");
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exists", "1");
            putStr(out, "received_bytes", String.valueOf(Files.size(target)));
            putStr(out, "node_id", nodeId);
            return;
        }

        long offset = argLong(args, "offset", -1L);
        byte[] chunk = argBytes(args, "chunk");
        if (offset < 0L) {
            putErr(out, "invalid_range", "offset must be >= 0");
            return;
        }
        if (chunk.length > MAX_CHUNK_BYTES) {
            putErr(out, "payload_too_large", "chunk exceeds 1 MiB");
            return;
        }
        if (!validateChunkIntegrity(args, chunk, out)) return;
        if (isSym) {
            putErr(out, "permission_denied", "refusing symlink target file");
            return;
        }

        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        boolean overwrite = !"0".equals(argStr(args, "overwrite", "1"));
        try {
            if (offset == 0L) {
                if (!prepareWriteTarget(target, overwrite, createParents, true, out)) return;
                Path parent = target.getParent();
                if (parent != null && !Files.isDirectory(parent)) {
                    putErr(out, "not_a_directory", "parent path is not a directory");
                    return;
                }
                Files.write(target, chunk, StandardOpenOption.CREATE, StandardOpenOption.TRUNCATE_EXISTING, StandardOpenOption.WRITE);
            } else {
                if (!Files.exists(target, LinkOption.NOFOLLOW_LINKS)) {
                    putErr(out, "invalid_range", "upload session not found");
                    return;
                }
                if (!Files.isRegularFile(target, LinkOption.NOFOLLOW_LINKS)) {
                    putErr(out, "io_error", "upload target path is not a regular file");
                    return;
                }
                long curSz = Files.size(target);
                if (curSz != offset) {
                    putErr(out, "invalid_range", "expected offset ".concat(String.valueOf(curSz)).concat(", got ").concat(String.valueOf(offset)));
                    return;
                }
                if (chunk.length > 0) Files.write(target, chunk, StandardOpenOption.APPEND, StandardOpenOption.WRITE);
            }
        } catch (Throwable t) {
            putErr(out, "io_error", String.valueOf(t.getMessage()));
            return;
        }

        long received = offset + chunk.length;
        if (!"1".equals(argStr(args, "is_last", "0"))) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolved);
            putStr(out, "received_bytes", String.valueOf(received));
            putStr(out, "finished", "0");
            putStr(out, "node_id", nodeId);
            return;
        }

        try {
            String expectedSha = argStr(args, "expected_sha256", "").toLowerCase(Locale.ROOT);
            String expectedMd5 = argStr(args, "expected_md5", "").toLowerCase(Locale.ROOT);
            String algo = argStr(args, "checksum_algo", "").toLowerCase(Locale.ROOT);
            if (algo.isEmpty()) {
                algo = (!expectedMd5.isEmpty() && expectedSha.isEmpty()) ? "md5" : "sha256";
            } else if (!"none".equals(algo) && !"md5".equals(algo) && !"sha256".equals(algo)) {
                deleteQuietly(target);
                putErr(out, "invalid_argument", "unsupported checksum_algo: ".concat(algo));
                return;
            }
            if ("none".equals(algo) && (!expectedSha.isEmpty() || !expectedMd5.isEmpty())) {
                algo = (!expectedMd5.isEmpty() && expectedSha.isEmpty()) ? "md5" : "sha256";
            }

            String digest = "";
            if (!"none".equals(algo)) {
                digest = hashFile(target, "md5".equals(algo) ? "MD5" : "SHA-256");
                String want = "md5".equals(algo) ? expectedMd5 : expectedSha;
                if (!want.isEmpty() && !digest.equals(want)) {
                    deleteQuietly(target);
                    putErr(out, "checksum_mismatch", "expected ".concat(want).concat(", got ").concat(digest));
                    return;
                }
            }

            applyUploadMtime(args, target, out);
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolveRealOrParent(target.toString()));
            putStr(out, "received_bytes", String.valueOf(received));
            putStr(out, "finished", "1");
            putStr(out, "checksum_algo", algo);
            putStr(out, "node_id", nodeId);
            if (!digest.isEmpty()) {
                putStr(out, algo, digest);
                putStr(out, "checksum", digest);
            }
        } catch (Throwable t) {
            deleteQuietly(target);
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void commitUpload(Map args, Path tmpFile, Path target, long received,
                                     boolean overwrite, boolean createParents, String nodeId, Map out) {
        try {
            String expectedSha = argStr(args, "expected_sha256", "").toLowerCase(Locale.ROOT);
            String expectedMd5 = argStr(args, "expected_md5", "").toLowerCase(Locale.ROOT);
            String algo = argStr(args, "checksum_algo", "").toLowerCase(Locale.ROOT);
            if (algo.isEmpty()) {
                algo = (!expectedMd5.isEmpty() && expectedSha.isEmpty()) ? "md5" : "sha256";
            } else if (!"none".equals(algo) && !"md5".equals(algo) && !"sha256".equals(algo)) {
                deleteQuietly(tmpFile);
                putErr(out, "invalid_argument", "unsupported checksum_algo: ".concat(algo));
                return;
            }
            if ("none".equals(algo) && (!expectedSha.isEmpty() || !expectedMd5.isEmpty())) {
                algo = (!expectedMd5.isEmpty() && expectedSha.isEmpty()) ? "md5" : "sha256";
            }

            String digest = "";
            if (!"none".equals(algo)) {
                digest = hashFile(tmpFile, "md5".equals(algo) ? "MD5" : "SHA-256");
                String want = "md5".equals(algo) ? expectedMd5 : expectedSha;
                if (!want.isEmpty() && !digest.equals(want)) {
                    deleteQuietly(tmpFile);
                    putErr(out, "checksum_mismatch", "expected ".concat(want).concat(", got ").concat(digest));
                    return;
                }
            }

            if (!prepareWriteTarget(target, overwrite, createParents, true, out)) {
                deleteQuietly(tmpFile);
                return;
            }

            try {
                moveFile(tmpFile, target, true, overwrite);
            } catch (Throwable moveErr) {
                if (!overwrite && Files.exists(target, LinkOption.NOFOLLOW_LINKS)) {
                    deleteQuietly(tmpFile);
                    putErr(out, "already_exists", "file already exists");
                    return;
                }
                Path parent = target.getParent();
                Path localTmp = Files.createTempFile(parent != null ? parent : Paths.get("."), ".fs-tmp-", ".part");
                try {
                    Files.copy(tmpFile, localTmp, StandardCopyOption.REPLACE_EXISTING);
                    moveFile(localTmp, target, false, overwrite);
                    deleteQuietly(tmpFile);
                } catch (Throwable copyErr) {
                    deleteQuietly(localTmp);
                    deleteQuietly(tmpFile);
                    putErr(out, mapExceptionCode(copyErr), String.valueOf(copyErr.getMessage()));
                    return;
                }
            }
            applyUploadMtime(args, target, out);
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolveRealOrParent(target.toString()));
            putStr(out, "received_bytes", String.valueOf(received));
            putStr(out, "finished", "1");
            putStr(out, "checksum_algo", algo);
            putStr(out, "node_id", nodeId);
            if (!digest.isEmpty()) {
                putStr(out, algo, digest);
                putStr(out, "checksum", digest);
            }
        } catch (Throwable t) {
            deleteQuietly(tmpFile);
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static void handleDownload(Map args, String roots, Map out) throws Exception {
        Path p = requireReadableFile(argStr(args, "path", ""), roots, out);
        if (p == null) return;
        long offset = argLong(args, "offset", 0L);
        int chunkSize = clamp(argInt(args, "chunk_size", 262144), 1, MAX_CHUNK_BYTES);
        long fileSize = Files.size(p);
        if (offset < 0L || offset > fileSize) {
            putErr(out, "invalid_range", "offset out of range");
            return;
        }
        long rem = fileSize - offset;
        byte[] chunk = readRange(p, offset, rem < chunkSize ? (int) rem : chunkSize);
        long nextOffset = offset + chunk.length;
        boolean eof = nextOffset >= fileSize;
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", p.toString());
        putStr(out, "file_size", String.valueOf(fileSize));
        putStr(out, "mtime", String.valueOf(Files.getLastModifiedTime(p).toMillis() / 1000L));
        putStr(out, "offset", String.valueOf(offset));
        putStr(out, "next_offset", String.valueOf(nextOffset));
        putStr(out, "eof", eof ? "1" : "0");
        putStr(out, "chunk_len", String.valueOf(chunk.length));
        if ("1".equals(argStr(args, "with_chunk_md5", "0"))) putStr(out, "chunk_md5", md5Bytes(chunk));
        out.put("chunk", chunk);
        if (eof) {
            if ("1".equals(argStr(args, "with_sha256", "0"))) putStr(out, "sha256", hashFile(p, "SHA-256"));
            if ("1".equals(argStr(args, "with_md5", "0"))) putStr(out, "md5", hashFile(p, "MD5"));
        }
    }

    private static void handleHash(Map args, String roots, Map out) throws Exception {
        String algo = argStr(args, "algo", "sha256").toLowerCase(Locale.ROOT);
        if (!"sha256".equals(algo) && !"md5".equals(algo)) {
            putErr(out, "invalid_argument", "unsupported checksum algo: ".concat(algo));
            return;
        }
        Path p = requireReadableFile(argStr(args, "path", ""), roots, out);
        if (p == null) return;
        String digest = hashFile(p, "md5".equals(algo) ? "MD5" : "SHA-256");
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", p.toString());
        putStr(out, "file_size", String.valueOf(Files.size(p)));
        putStr(out, "mtime", String.valueOf(Files.getLastModifiedTime(p).toMillis() / 1000L));
        putStr(out, "checksum_algo", algo);
        putStr(out, "checksum", digest);
        putStr(out, algo, digest);
    }

    private static void handleDelete(Map args, String roots, Map out) throws IOException {
        String rawPath = argStr(args, "path", "");
        if (rawPath.isEmpty()) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        boolean recursive = "1".equals(argStr(args, "recursive", "0"));
        Path targetPath = resolveAuthorizedTarget(rawPath, roots, "refusing to delete root directory", out);
        if (targetPath == null) return;
        String targetStr = targetPath.toString();

        if (!Files.exists(targetPath, LinkOption.NOFOLLOW_LINKS)) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        if (Files.isSymbolicLink(targetPath) || !Files.isDirectory(targetPath, LinkOption.NOFOLLOW_LINKS)) {
            Files.delete(targetPath);
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", targetStr);
            putStr(out, "deleted_count", "1");
            return;
        }
        if (!recursive && !listDir(targetPath, 1).isEmpty()) {
            putErr(out, "dir_not_empty", "directory is not empty");
            return;
        }
        int count = recursive ? deleteTree(targetPath) : deleteSingle(targetPath);
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", targetStr);
        putStr(out, "deleted_count", String.valueOf(count));
    }

    private static void handleMkdir(Map args, String roots, Map out) throws IOException {
        String rawPath = argStr(args, "path", "");
        if (rawPath.isEmpty()) {
            putErr(out, "invalid_argument", "path is required");
            return;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        boolean createParents = !"0".equals(argStr(args, "create_parents", "1"));
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        Path target = Paths.get(resolved);
        if (Files.exists(target, LinkOption.NOFOLLOW_LINKS)) {
            putErr(out, "already_exists", "path already exists");
            return;
        }
        Path parent = target.getParent();
        if (!createParents && parent != null && !Files.exists(parent)) {
            putErr(out, "path_not_found", "parent directory does not exist");
            return;
        }
        if (createParents) Files.createDirectories(target);
        else Files.createDirectory(target);
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolveRealOrParent(target.toString()));
    }

    private static void handleRename(Map args, String roots, Map out) throws IOException {
        String rawSrc = argStr(args, "path", "");
        String rawDst = argStr(args, "new_path", "");
        if (rawSrc.isEmpty() || rawDst.isEmpty()) {
            putErr(out, "invalid_argument", "path and new_path are required");
            return;
        }
        boolean overwrite = "1".equals(argStr(args, "overwrite", "0"));
        Path srcTarget = resolveAuthorizedTarget(rawSrc, roots, "refusing to rename root directory", out);
        if (srcTarget == null) return;
        Path dstTarget = resolveAuthorizedTarget(rawDst, roots, "refusing to rename root directory", out);
        if (dstTarget == null) return;
        String srcTargetStr = srcTarget.toString();
        String dstTargetStr = dstTarget.toString();

        if (!Files.exists(srcTarget, LinkOption.NOFOLLOW_LINKS)) {
            putErr(out, "path_not_found", "source path not found");
            return;
        }
        if (srcTargetStr.equals(dstTargetStr)) {
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", dstTargetStr);
            return;
        }
        if (dstTarget.getParent() == null || !Files.isDirectory(dstTarget.getParent())) {
            putErr(out, "path_not_found", "destination parent directory does not exist");
            return;
        }
        String srcPrefix = (srcTargetStr.endsWith("\\") ? srcTargetStr : srcTargetStr.concat("\\")).toLowerCase(Locale.ROOT);
        if (Files.isDirectory(srcTarget, LinkOption.NOFOLLOW_LINKS) &&
            dstTargetStr.replace('/', '\\').toLowerCase(Locale.ROOT).startsWith(srcPrefix)) {
            putErr(out, "invalid_argument", "cannot move directory into itself");
            return;
        }
        if (Files.exists(dstTarget, LinkOption.NOFOLLOW_LINKS) && !overwrite) {
            putErr(out, "already_exists", "destination already exists");
            return;
        }
        moveFile(srcTarget, dstTarget, false, overwrite);
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", dstTargetStr);
    }

    private static void handleCopy(Map args, String roots, Map out) throws IOException {
        String rawSrc = argStr(args, "path", "");
        String rawDst = argStr(args, "new_path", argStr(args, "dest_path", ""));
        if (rawSrc.isEmpty() || rawDst.isEmpty()) {
            putErr(out, "invalid_argument", "path and new_path are required");
            return;
        }
        boolean overwrite = "1".equals(argStr(args, "overwrite", "0"));
        boolean recursive = !"0".equals(argStr(args, "recursive", "1"));
        boolean createParents = "1".equals(argStr(args, "create_parents", "0"));
        Path srcTarget = resolveAuthorizedTarget(rawSrc, roots, "refusing to copy root directory", out);
        if (srcTarget == null) return;
        Path dstTarget = resolveAuthorizedTarget(rawDst, roots, "refusing to copy root directory", out);
        if (dstTarget == null) return;
        if (!Files.exists(srcTarget, LinkOption.NOFOLLOW_LINKS)) {
            putErr(out, "path_not_found", "source path not found");
            return;
        }
        Path srcEff = srcTarget;
        if (Files.isSymbolicLink(srcTarget)) {
            try { srcEff = srcTarget.toRealPath(); } catch (Throwable t) {
                putErr(out, "permission_denied", "refusing unresolved symlink");
                return;
            }
            if (!isWithinAllowedRoots(srcEff.toString(), roots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
        }
        String srcCmp = srcTarget.toString().replace('/', '\\').toLowerCase(Locale.ROOT);
        String srcRealCmp = srcEff.toString().replace('/', '\\').toLowerCase(Locale.ROOT);
        String dstCmp = dstTarget.toString().replace('/', '\\').toLowerCase(Locale.ROOT);
        if (srcCmp.equals(dstCmp) || srcRealCmp.equals(dstCmp)) {
            putErr(out, "invalid_argument", "source and destination are the same");
            return;
        }
        if (Files.isDirectory(srcEff)) {
            if (!recursive) {
                putErr(out, "not_a_file", "source is a directory; set recursive=1");
                return;
            }
            String p1 = srcCmp.endsWith("\\") ? srcCmp : srcCmp.concat("\\");
            String p2 = srcRealCmp.endsWith("\\") ? srcRealCmp : srcRealCmp.concat("\\");
            if (dstCmp.startsWith(p1) || dstCmp.startsWith(p2)) {
                putErr(out, "invalid_argument", "cannot copy directory into itself");
                return;
            }
        }
        Path dstParent = dstTarget.getParent();
        if (dstParent != null && !Files.exists(dstParent)) {
            if (!createParents) {
                putErr(out, "path_not_found", "destination parent directory does not exist");
                return;
            }
            Files.createDirectories(dstParent);
            String pReal = resolveRealOrParent(dstParent.toString());
            if (!isWithinAllowedRoots(pReal, roots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return;
            }
            dstTarget = Paths.get(pReal).resolve(dstTarget.getFileName());
        } else if (dstParent == null || !Files.isDirectory(dstParent)) {
            putErr(out, "not_a_directory", "destination parent is not a directory");
            return;
        }
        if (Files.exists(dstTarget, LinkOption.NOFOLLOW_LINKS) && !overwrite) {
            putErr(out, "already_exists", "destination already exists");
            return;
        }
        long[] stats = new long[3];
        if (!copyTree(srcEff, dstTarget, overwrite, roots, stats, out)) return;
        putStr(out, "ok", "1");
        putStr(out, "resolved_path", resolveRealOrParent(dstTarget.toString()));
        putStr(out, "copied_files", String.valueOf(stats[0]));
        putStr(out, "copied_dirs", String.valueOf(stats[1]));
        putStr(out, "bytes_copied", String.valueOf(stats[2]));
    }

    private static boolean copyTree(Path src, Path dst, boolean overwrite, String roots, long[] stats, Map out) throws IOException {
        if (stats[0] + stats[1] >= 50000L) {
            putErr(out, "payload_too_large", "copy exceeds 50000 entry cap");
            return false;
        }
        if (Files.isSymbolicLink(src)) {
            Path real;
            try { real = src.toRealPath(); } catch (Throwable t) {
                putErr(out, "permission_denied", "refusing unresolved symlink");
                return false;
            }
            if (!isWithinAllowedRoots(real.toString(), roots)) {
                putErr(out, "permission_denied", "path outside allowed_roots");
                return false;
            }
            if (Files.isDirectory(real)) {
                putErr(out, "permission_denied", "refusing symlink directory during recursive copy");
                return false;
            }
            src = real;
        }
        if (Files.isDirectory(src, LinkOption.NOFOLLOW_LINKS)) {
            if (Files.exists(dst, LinkOption.NOFOLLOW_LINKS)) {
                if (Files.isSymbolicLink(dst)) {
                    if (!overwrite) { putErr(out, "already_exists", "destination already exists"); return false; }
                    Files.delete(dst);
                    Files.createDirectory(dst);
                } else if (!Files.isDirectory(dst, LinkOption.NOFOLLOW_LINKS)) {
                    putErr(out, "not_a_directory", "destination is a file");
                    return false;
                }
            } else {
                Files.createDirectory(dst);
            }
            stats[1]++;
            List children = listDir(src, 50001);
            for (int i = 0; i < children.size(); i++) {
                Path child = (Path) children.get(i);
                if (!copyTree(child, dst.resolve(child.getFileName()), overwrite, roots, stats, out)) return false;
            }
            return true;
        }
        if (!Files.isRegularFile(src)) {
            putErr(out, "not_a_file", "unsupported source entry type");
            return false;
        }
        if (!Files.isReadable(src)) {
            putErr(out, "permission_denied", "source file not readable");
            return false;
        }
        if (Files.exists(dst, LinkOption.NOFOLLOW_LINKS)) {
            if (!overwrite) { putErr(out, "already_exists", "destination already exists"); return false; }
            if (Files.isSymbolicLink(dst)) Files.delete(dst);
            else if (Files.isDirectory(dst, LinkOption.NOFOLLOW_LINKS)) {
                putErr(out, "not_a_file", "destination is a directory");
                return false;
            }
        }
        Files.copy(src, dst, StandardCopyOption.REPLACE_EXISTING);
        stats[0]++;
        stats[2] += Files.size(dst);
        return true;
    }

    private static void handleSetattr(Map args, String roots, Map out) {
        String rawPath = argStr(args, "path", "");
        if (rawPath.isEmpty()) {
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
        int mode = 0;
        long mtime = 0L;
        long atime = 0L;
        long[] parsed = new long[1];
        if (hasMode) {
            if (!parseUnsignedAttr(modeRaw, MODE_MASK, parsed)) {
                putErr(out, "invalid_argument", "mode must be an integer from 0 to 4095");
                return;
            }
            mode = (int) parsed[0];
        }
        if (hasMtime) {
            if (!parseUnsignedAttr(mtimeRaw, MAX_TIME_SECONDS, parsed)) {
                putErr(out, "invalid_argument", "mtime must be a non-negative integer within range");
                return;
            }
            mtime = parsed[0];
        }
        if (hasAtime) {
            if (!parseUnsignedAttr(atimeRaw, MAX_TIME_SECONDS, parsed)) {
                putErr(out, "invalid_argument", "atime must be a non-negative integer within range");
                return;
            }
            atime = parsed[0];
        }

        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return;
        }
        String resolved = resolveRealOrParent(rawPath);
        if (isWinRootPath(resolved)) {
            putErr(out, "permission_denied", "refusing to modify root directory");
            return;
        }
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return;
        }
        Path target = Paths.get(resolved);
        if (!Files.exists(target)) {
            putErr(out, "path_not_found", "path not found");
            return;
        }
        try {
            if (hasMode) {
                applyWindowsMode(target, mode);
                int actual = readMode(target);
                if (actual >= 0 && actual != mode) {
                    putErr(out, "io_error", "requested mode was not applied: requested "
                        + mode + ", actual " + actual);
                    return;
                }
            }
            if (hasMtime || hasAtime) {
                applyTimes(target, hasMtime, mtime, hasAtime, atime);
            }
            putStr(out, "ok", "1");
            putStr(out, "resolved_path", resolveRealOrParent(target.toString()));
            putStr(out, "mode", String.valueOf(readMode(target)));
            putStr(out, "mtime", String.valueOf(readMtimeSeconds(target)));
            putStr(out, "atime", String.valueOf(readAtimeSeconds(target)));
        } catch (Throwable t) {
            putErr(out, mapExceptionCode(t), String.valueOf(t.getMessage()));
        }
    }

    private static Path resolveAuthorizedTarget(String rawPath, String roots, String rootErrMsg, Map out) {
        String absStr = normalizeAbsPath(rawPath);
        Path absPath = Paths.get(absStr);
        Path absParent = absPath.getParent();
        Path baseFn = absPath.getFileName();
        if (isWinRootPath(absStr) || absParent == null || baseFn == null) {
            putErr(out, "permission_denied", rootErrMsg);
            return null;
        }
        String parentReal = resolveRealOrParent(absParent.toString());
        Path targetPath = Paths.get(normalizeAbsPath(Paths.get(parentReal).resolve(baseFn).toString()));
        String targetStr = targetPath.toString();
        if (isWinRootPath(targetStr)) {
            putErr(out, "permission_denied", rootErrMsg);
            return null;
        }
        if (!isWithinAllowedRoots(parentReal, roots) || !isWithinAllowedRoots(targetStr, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return null;
        }
        return targetPath;
    }

    private static Path requireReadableFile(String rawPath, String roots, Map out) {
        if (rawPath.isEmpty()) {
            putErr(out, "invalid_argument", "path is required");
            return null;
        }
        if (isDanglingSymlink(rawPath)) {
            putErr(out, "permission_denied", "refusing unresolved symlink");
            return null;
        }
        String resolved = resolveRealOrParent(rawPath);
        if (!isWithinAllowedRoots(resolved, roots)) {
            putErr(out, "permission_denied", "path outside allowed_roots");
            return null;
        }
        Path p = Paths.get(resolved);
        if (!Files.exists(p)) {
            putErr(out, "path_not_found", "path not found");
            return null;
        }
        if (Files.isDirectory(p)) {
            putErr(out, "not_a_file", "path is a directory");
            return null;
        }
        if (!Files.isReadable(p)) {
            putErr(out, "permission_denied", "file not readable");
            return null;
        }
        return p;
    }

    private static boolean prepareWriteTarget(Path target, boolean overwrite, boolean createParents, boolean mkdirNow, Map out) {
        if (Files.exists(target) && Files.isDirectory(target)) {
            putErr(out, "not_a_file", "target is a directory");
            return false;
        }
        if (Files.exists(target, LinkOption.NOFOLLOW_LINKS) && !overwrite) {
            putErr(out, "already_exists", "file already exists");
            return false;
        }
        Path parent = target.getParent();
        if (parent != null && !Files.exists(parent)) {
            if (!createParents) {
                putErr(out, "path_not_found", "parent directory does not exist");
                return false;
            }
            if (mkdirNow) {
                try {
                    Files.createDirectories(parent);
                } catch (Throwable t) {
                    putErr(out, "permission_denied", "failed to create parent directory");
                    return false;
                }
            }
        }
        return true;
    }

    private static Object[] statChild(Path child) {
        Path fn = child.getFileName();
        String name = fn != null ? fn.toString() : child.toString();
        boolean isLink = Files.isSymbolicLink(child);
        String symTarget = "";
        if (isLink) {
            try { symTarget = Files.readSymbolicLink(child).toString(); } catch (Throwable ignored) {}
        }
        boolean isDir = Files.isDirectory(child);
        boolean isFile = Files.isRegularFile(child);
        String type = "other";
        if (isLink && !isDir && !isFile) type = "symlink";
        else if (isDir) type = "dir";
        else if (isFile) type = "file";
        long sz = 0L, mt = 0L, flags = 0L;
        if (!isDir) { try { sz = Files.size(child); } catch (Throwable ignored) {} }
        try { mt = Files.getLastModifiedTime(child).toMillis() / 1000L; } catch (Throwable ignored) {}
        if (Files.isReadable(child)) flags |= 1L;
        if (Files.isWritable(child)) flags |= 2L;
        int mode = readMode(child);
        long atime = readAtimeSeconds(child);
        if (isExecutable(child, mode)) flags |= 4L;
        return new Object[]{name, child.toString(), type, new long[]{sz, mt, flags, mode, atime}, symTarget};
    }

    private static List listDir(Path dir, int cap) throws IOException {
        List out = new ArrayList();
        DirectoryStream ds = Files.newDirectoryStream(dir);
        try {
            for (Iterator it = ds.iterator(); it.hasNext();) {
                out.add(it.next());
                if (out.size() >= cap) break;
            }
        } finally {
            closeQuietly(ds);
        }
        return out;
    }

    private static byte[] readRange(Path p, long offset, int len) throws IOException {
        if (len <= 0) return new byte[0];
        RandomAccessFile raf = new RandomAccessFile(p.toFile(), "r");
        try {
            if (offset > 0L) raf.seek(offset);
            byte[] buf = new byte[len];
            int tot = 0;
            while (tot < len) {
                int n = raf.read(buf, tot, len - tot);
                if (n < 0) break;
                tot += n;
            }
            return slice(buf, tot);
        } finally {
            closeQuietly(raf);
        }
    }

    private static byte[] slice(byte[] b, int n) {
        if (n == b.length) return b;
        byte[] out = new byte[n];
        System.arraycopy(b, 0, out, 0, n);
        return out;
    }

    private static int clamp(int v, int lo, int hi) {
        return v < lo ? lo : (v > hi ? hi : v);
    }

    private static int deleteSingle(Path p) throws IOException {
        Files.delete(p);
        return 1;
    }

    private static int deleteTree(Path p) throws IOException {
        if (Files.isSymbolicLink(p) || !Files.isDirectory(p, LinkOption.NOFOLLOW_LINKS)) {
            return deleteSingle(p);
        }
        int cnt = 0;
        List children = listDir(p, Integer.MAX_VALUE);
        for (int i = 0; i < children.size(); i++) {
            cnt += deleteTree((Path) children.get(i));
        }
        Files.delete(p);
        return cnt + 1;
    }

    private static void moveFile(Path src, Path dst, boolean preferAtomic, boolean overwrite) throws IOException {
        if (preferAtomic && overwrite) {
            try {
                Files.move(src, dst, StandardCopyOption.ATOMIC_MOVE, StandardCopyOption.REPLACE_EXISTING);
                return;
            } catch (AtomicMoveNotSupportedException | AccessDeniedException ignored) {}
        }
        if (overwrite) Files.move(src, dst, StandardCopyOption.REPLACE_EXISTING);
        else Files.move(src, dst);
    }

    private static int readMode(Path p) {
        try {
            Object m = Files.getAttribute(p, "unix:mode");
            if (m instanceof Number) return ((Number) m).intValue() & MODE_MASK;
        } catch (Throwable ignored) {}
        return -1;
    }

    private static boolean isExecutable(Path p, int mode) {
        if (mode >= 0) return (mode & 0111) != 0;
        try { return Files.isExecutable(p); } catch (Throwable ignored) { return false; }
    }

    private static long readAtimeSeconds(Path p) {
        try {
            Object v = Files.getAttribute(p, "basic:lastAccessTime");
            if (v instanceof FileTime) {
                long s = ((FileTime) v).toMillis() / 1000L;
                return s > 0L ? s : 0L;
            }
        } catch (Throwable ignored) {}
        return 0L;
    }

    private static long readMtimeSeconds(Path p) {
        try {
            long s = Files.getLastModifiedTime(p).toMillis() / 1000L;
            return s > 0L ? s : 0L;
        } catch (Throwable ignored) {}
        return 0L;
    }

    private static void applyWindowsMode(Path target, int mode) throws IOException {
        try {
            Files.setAttribute(target, "unix:mode", Integer.valueOf(mode));
            return;
        } catch (UnsupportedOperationException ignored) {
        } catch (IllegalArgumentException ignored) {}
        // Windows has no POSIX bits; map the owner-write bit (0200) onto the read-only attribute.
        boolean readOnly = (mode & 0200) == 0;
        DosFileAttributeView view = Files.getFileAttributeView(target, DosFileAttributeView.class);
        if (view == null) {
            throw new IOException("read-only attribute is not supported on this filesystem");
        }
        view.setReadOnly(readOnly);
    }

    private static void applyTimes(Path target, boolean setMtime, long mtime, boolean setAtime, long atime) throws IOException {
        BasicFileAttributeView view = Files.getFileAttributeView(target, BasicFileAttributeView.class);
        if (view != null) {
            try {
                FileTime mtimeTime = setMtime ? FileTime.from(mtime, TimeUnit.SECONDS) : null;
                FileTime atimeTime = setAtime ? FileTime.from(atime, TimeUnit.SECONDS) : null;
                view.setTimes(mtimeTime, atimeTime, null);
                return;
            } catch (UnsupportedOperationException ignored) {}
        }
        if (setAtime) throw new IOException("setting atime is not supported on this filesystem");
        if (setMtime) {
            long millis = mtime * 1000L;
            if (!target.toFile().setLastModified(millis)) {
                throw new IOException("failed to set modification time: " + target);
            }
        }
    }

    private static void closeQuietly(Closeable c) {
        if (c != null) { try { c.close(); } catch (Throwable ignored) {} }
    }

    private static void deleteQuietly(Path p) {
        if (p != null) { try { Files.deleteIfExists(p); } catch (Throwable ignored) {} }
    }

    private static void sortEntries(List list, String sortBy, boolean desc) {
        int n = list.size();
        if (n <= 1) return;
        int[] gaps = {701, 301, 132, 57, 23, 10, 4, 1};
        for (int g = 0; g < gaps.length; g++) {
            int gap = gaps[g];
            for (int i = gap; i < n; i++) {
                Object[] temp = (Object[]) list.get(i);
                int j = i;
                while (j >= gap && compareEntries((Object[]) list.get(j - gap), temp, sortBy, desc) > 0) {
                    list.set(j, list.get(j - gap));
                    j -= gap;
                }
                list.set(j, temp);
            }
        }
    }

    private static int compareEntries(Object[] a, Object[] b, String sortBy, boolean desc) {
        boolean aDir = "dir".equals(a[2]);
        if (aDir != "dir".equals(b[2])) return aDir ? -1 : 1;
        long[] ma = (long[]) a[3], mb = (long[]) b[3];
        int cmp = "size".equals(sortBy) ? Long.compare(ma[0], mb[0])
                : ("mtime".equals(sortBy) ? Long.compare(ma[1], mb[1]) : ((String) a[0]).compareTo((String) b[0]));
        if (cmp != 0) return desc ? -cmp : cmp;
        return ((String) a[0]).compareTo((String) b[0]);
    }

    private static String normalizeAbsPath(String raw) {
        String p = (raw != null && !raw.isEmpty()) ? raw : System.getProperty("user.dir", "C:\\");
        return Paths.get(p).toAbsolutePath().normalize().toString();
    }

    private static boolean isDanglingSymlink(String raw) {
        if (raw == null || raw.isEmpty()) return false;
        Path abs = Paths.get(normalizeAbsPath(raw));
        if (Files.isSymbolicLink(abs)) {
            try { abs.toRealPath(); return false; } catch (Throwable t) { return true; }
        }
        return false;
    }

    private static String resolveRealOrParent(String raw) {
        String absStr = normalizeAbsPath(raw);
        Path abs = Paths.get(absStr);
        try { return abs.toRealPath().toString(); } catch (Throwable ignored) {}
        List tail = new ArrayList();
        Path cur = abs;
        while (true) {
            Path parent = cur.getParent();
            if (parent == null) return absStr;
            Path fn = cur.getFileName();
            if (fn != null) tail.add(0, fn);
            cur = parent;
            try {
                Path rebuilt = cur.toRealPath();
                for (int i = 0; i < tail.size(); i++) rebuilt = rebuilt.resolve((Path) tail.get(i));
                return normalizeAbsPath(rebuilt.toString());
            } catch (Throwable ignored) {}
        }
    }

    private static boolean isWithinAllowedRoots(String resolved, String allowedRootsRaw) {
        if (allowedRootsRaw == null || allowedRootsRaw.isEmpty()) return true;
        String[] lines = allowedRootsRaw.split("\n");
        boolean hasAny = false;
        String targetCmp = trimTrailingWinSep(resolved).replace('/', '\\').toLowerCase(Locale.ROOT);
        for (int i = 0; i < lines.length; i++) {
            String r = lines[i].trim();
            if (r.isEmpty()) continue;
            hasAny = true;
            String rootCmp = trimTrailingWinSep(resolveRealOrParent(r)).replace('/', '\\').toLowerCase(Locale.ROOT);
            if (targetCmp.equals(rootCmp)) return true;
            String prefix = rootCmp.endsWith("\\") ? rootCmp : rootCmp.concat("\\");
            if (targetCmp.startsWith(prefix)) return true;
        }
        return !hasAny;
    }

    private static String trimTrailingWinSep(String p) {
        if (p == null || p.isEmpty()) return "\\";
        while (p.length() > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
            if (p.length() == 3 && Character.isLetter(p.charAt(0)) && p.charAt(1) == ':') break;
            if ("//".equals(p) || "\\\\".equals(p)) break;
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean isWinRootPath(String p) {
        if (p == null || p.isEmpty()) return false;
        String s = p.replace('\\', '/');
        if ("/".equals(s) || "//".equals(s)) return true;
        if (s.length() == 2 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':') return true;
        if (s.length() == 3 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':' && s.charAt(2) == '/') return true;
        if (s.startsWith("//")) {
            String rest = s.substring(2);
            while (rest.endsWith("/")) rest = rest.substring(0, rest.length() - 1);
            int slash = rest.indexOf('/');
            if (slash < 0 || rest.indexOf('/', slash + 1) < 0) return true;
        }
        return false;
    }

    private static boolean isValidUploadId(String s) {
        if (s == null || s.isEmpty() || s.length() > 64) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (!((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
                    || c == '.' || c == '_' || c == '-')) return false;
        }
        return true;
    }

    private static boolean detectBinary(byte[] buf) {
        int n = buf.length < 8192 ? buf.length : 8192;
        if (n == 0) return false;
        int ctrl = 0;
        for (int i = 0; i < n; i++) {
            int b = buf[i] & 0xff;
            if (b == 0) return true;
            if (b < 7 || (b > 13 && b < 32 && b != 27)) ctrl++;
        }
        return (ctrl * 10) > n;
    }

    private static String hashFile(Path p, String algorithm) throws Exception {
        MessageDigest md = MessageDigest.getInstance(algorithm);
        try (InputStream in = Files.newInputStream(p)) {
            byte[] buf = new byte[65536];
            int n;
            while ((n = in.read(buf)) > 0) md.update(buf, 0, n);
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
        if (t instanceof AccessDeniedException || t instanceof SecurityException) return "permission_denied";
        if (t instanceof FileAlreadyExistsException) return "already_exists";
        if (t instanceof DirectoryNotEmptyException) return "dir_not_empty";
        if (t instanceof NotDirectoryException) return "not_a_directory";
        if (t instanceof InvalidPathException) return "invalid_argument";
        String msg = t.getMessage() != null ? t.getMessage().toLowerCase(Locale.ROOT) : "";
        if (t instanceof NoSuchFileException || t instanceof FileNotFoundException) {
            return (msg.contains("permission") || msg.contains("denied")) ? "permission_denied" : "path_not_found";
        }
        return (msg.contains("permission") || msg.contains("denied")) ? "permission_denied" : "io_error";
    }

    private static byte[] argBytes(Map a, String k) {
        Object v = a.get(k);
        if (v instanceof byte[]) return (byte[]) v;
        return v != null ? String.valueOf(v).getBytes(StandardCharsets.UTF_8) : new byte[0];
    }

    private static String argStr(Map a, String k, String def) {
        Object v = a.get(k);
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            return b.length == 0 ? def : new String(b, StandardCharsets.UTF_8);
        }
        if (v != null) {
            String s = String.valueOf(v);
            return s.isEmpty() ? def : s;
        }
        return def;
    }

    private static int argInt(Map a, String k, int def) {
        String s = argStr(a, k, "").trim();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable t) { return def; }
    }

    private static long argLong(Map a, String k, long def) {
        String s = argStr(a, k, "").trim();
        if (s.isEmpty()) return def;
        try { return Long.parseLong(s); } catch (Throwable t) { return def; }
    }

    private static boolean parseUnsignedAttr(String s, long max, long[] result) {
        if (s == null || s.isEmpty()) return false;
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

    private static void putStr(Map out, String k, String v) {
        out.put(k, v.getBytes(StandardCharsets.UTF_8));
    }

    private static void putErr(Map out, String code, String msg) {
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
                sb.append(h.length() < 2 ? "\\u000" : "\\u00").append(h);
            } else sb.append(c);
        }
        return sb.append('"').toString();
    }
}
