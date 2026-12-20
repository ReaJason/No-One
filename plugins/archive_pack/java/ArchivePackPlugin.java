import java.io.BufferedOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/**
 * NoOne Archive Pack Plugin (archive.pack v1.0.0) for Java 5+ (bytecode 49.0).
 * Compress files/directories into a ZIP archive. Compiles to a SINGLE .class file
 * with ZERO inner/anonymous classes, ZERO lambdas and only Java 1.5 APIs.
 *
 * Entry point (same convention as the built-in Java plugins):
 *   equals(new Object[]{"exec", argsMap, outMap})
 *   equals(new Object[]{"close"})
 * Unknown array shapes / entry actions return false. Arguments and results are
 * java.util.Map values; byte[] arguments are decoded as UTF-8 for legacy callers,
 * and every successful/failed result value written here is a String.
 *
 * Protocol:
 *   action         default "compress"; only "compress" is supported.
 *   paths          newline-separated input path list (blank lines ignored);
 *                  if empty, the singular "path" argument is used instead.
 *                  A single-line comma-separated value is also accepted when
 *                  the literal value is not itself an existing path.
 *   output         required ZIP path. Relative paths are accepted and resolved
 *                  with File.getAbsoluteFile(); "archive" is the absolute path.
 *   format         "" or "zip" only (anything else -> unsupported_format).
 *   level          0..9, default 6.
 *   overwrite      "1"/"true" (default) or "0"/"false".
 *   allowed_roots  optional newline-separated canonical path whitelist. Every
 *                  input and the output must be equal to or inside one root on
 *                  a path-separator boundary. Empty means unrestricted.
 *   include_root   "1" (default) puts each input under its basename. "0" places
 *                  a single directory's contents directly at the ZIP root; when
 *                  multiple inputs are present, unique basename prefixes are
 *                  still used so independently-rooted trees cannot collide
 *                  (this is the documented prefix-disambiguation mode).
 *   max_files      optional cap on regular file entries, default 200000 (0
 *                  means no regular file is allowed). Exceeding it fails with
 *                  payload_too_large and removes the temporary archive.
 *
 * Behaviour notes:
 *   - Missing parent directories of "output" are created after validation.
 *   - The archive is written to a sibling "<output>.part<timestamp>" file and
 *     renamed into place only after it is complete and hashed. On any failure
 *     the temporary file is deleted; an existing output is not removed until
 *     the final rename (a platform fallback may delete-then-rename).
 *   - The output file and the temporary archive are skipped if they occur
 *     inside an input tree (canonical path comparison).
 *   - Symbolic links are never followed and are counted in "skipped" (as are
 *     unreadable children and other non-regular entries). Explicit symlink
 *     roots are skipped too. Input root missing -> path_not_found; unreadable
 *     input root -> permission_denied.
 *   - ZIP entry names are relative, use '/' separators and contain every
 *     directory (including empty ones) as a trailing-slash entry. Names with
 *     empty, "." or ".." path segments are refused and skipped so no archive
 *     entry can escape an extraction root.
 */

public final class ArchivePackPlugin {

    // Object[] write-context slots used while building the archive.
    private static final int CTX_ZOS = 0;          // ZipOutputStream
    private static final int CTX_COUNTS = 1;       // long[]{files, directories, skipped}
    private static final int CTX_NAMES = 2;        // HashSet of emitted entry names
    private static final int CTX_OUT_NORM = 3;     // normalized effective output path
    private static final int CTX_TMP_NORM = 4;     // normalized temporary archive path
    private static final int CTX_MAX_FILES = 5;    // Long
    private static final int CTX_ERR_CODE = 6;     // String error code
    private static final int CTX_ERR_MSG = 7;      // String error message
    private static final int CTX_BUFFER = 8;       // byte[] copy buffer

    private static final long DEFAULT_MAX_FILES = 200000L;
    private static final int COPY_BUFFER = 65536;

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return ctx.length == 1;
        if (!"exec".equals(action) || ctx.length != 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private static void runExec(Map args, Map out) {
        try {
            handleCompress(args, out);
        } catch (Throwable t) {
            // Last-resort protocol guard. handleCompress normally cleans its
            // temporary file in its own finally block before reaching here.
            setErr(out, "io_error", "unexpected error: " + describeError(t));
        }
    }

    private static void handleCompress(Map args, Map out) {
        long startMs = System.currentTimeMillis();

        // -------------------- argument validation (no filesystem writes) --------------------
        String action = argStr(args, "action", "").trim().toLowerCase(Locale.ENGLISH);
        if (action.length() == 0) action = "compress";
        if (!"compress".equals(action)) {
            setErr(out, "invalid_action", "unsupported action: " + action);
            return;
        }

        String format = argStr(args, "format", "").trim().toLowerCase(Locale.ENGLISH);
        if (format.length() == 0) format = "zip";
        if (!"zip".equals(format)) {
            setErr(out, "unsupported_format", "unsupported archive format: " + format);
            return;
        }

        int level = 6;
        String levelRaw = argStr(args, "level", "").trim();
        if (levelRaw.length() > 0) {
            try {
                level = Integer.parseInt(levelRaw);
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "level must be an integer from 0 to 9");
                return;
            }
            if (level < 0 || level > 9) {
                setErr(out, "invalid_argument", "level must be from 0 to 9");
                return;
            }
        }

        int overwriteFlag = parseBoolFlag(argStr(args, "overwrite", ""));
        if (overwriteFlag < 0) {
            setErr(out, "invalid_argument", "overwrite must be 1, 0, true or false");
            return;
        }
        boolean overwrite = overwriteFlag != 0;

        int includeRootFlag = parseBoolFlag(argStr(args, "include_root", ""));
        if (includeRootFlag < 0) {
            setErr(out, "invalid_argument", "include_root must be 1, 0, true or false");
            return;
        }
        boolean includeRoot = includeRootFlag != 0;

        long maxFiles = DEFAULT_MAX_FILES;
        String maxFilesRaw = argStr(args, "max_files", "").trim();
        if (maxFilesRaw.length() > 0) {
            try {
                maxFiles = Long.parseLong(maxFilesRaw);
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "max_files must be a non-negative integer");
                return;
            }
            if (maxFiles < 0L) {
                setErr(out, "invalid_argument", "max_files must be a non-negative integer");
                return;
            }
        }

        List pathArgs = parsePaths(args);
        if (pathArgs.isEmpty()) {
            setErr(out, "invalid_argument", "paths is required (newline-separated)");
            return;
        }

        String outputRaw = argStr(args, "output", "").trim();
        if (outputRaw.length() == 0) {
            setErr(out, "invalid_argument", "output is required");
            return;
        }
        File outputFile = new File(outputRaw).getAbsoluteFile();
        String outputName = outputFile.getName();
        if (outputName == null || outputName.length() == 0
                || ".".equals(outputName) || "..".equals(outputName)) {
            setErr(out, "invalid_argument", "output path is not a file path");
            return;
        }
        if (outputFile.exists()) {
            if (outputFile.isDirectory()) {
                setErr(out, "invalid_argument", "output path is a directory");
                return;
            }
            if (!outputFile.isFile()) {
                setErr(out, "invalid_argument", "output path is not a regular file");
                return;
            }
        }

        // -------------------- canonical whitelist + input resolution --------------------
        List allowedRaw = parseLines(argStr(args, "allowed_roots", ""));
        List allowedNorm = new ArrayList();
        for (int i = 0; i < allowedRaw.size(); i++) {
            File rf = new File((String) allowedRaw.get(i)).getAbsoluteFile();
            try {
                allowedNorm.add(normalizeForCompare(canonicalizeAllowMissing(rf)));
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "cannot resolve allowed_roots entry: " + describeError(t));
                return;
            }
        }
        boolean restricted = !allowedNorm.isEmpty();

        List inputFiles = new ArrayList();
        List inputCanon = new ArrayList();
        for (int i = 0; i < pathArgs.size(); i++) {
            String rawPath = (String) pathArgs.get(i);
            File inputFile = new File(rawPath).getAbsoluteFile();
            String canonical;
            try {
                canonical = canonicalizeAllowMissing(inputFile);
            } catch (Throwable t) {
                setErr(out, "io_error", "cannot resolve input path " + rawPath + ": " + describeError(t));
                return;
            }
            if (restricted && !withinAny(normalizeForCompare(canonical), allowedNorm)) {
                setErr(out, "permission_denied", "input path outside allowed_roots: " + rawPath);
                return;
            }
            inputFiles.add(inputFile);
            inputCanon.add(canonical);
        }

        String outputCanonicalFull;
        String outputEffective;
        try {
            outputCanonicalFull = canonicalizeAllowMissing(outputFile);
            outputEffective = effectiveOutputPath(outputFile);
        } catch (Throwable t) {
            setErr(out, "io_error", "cannot resolve output path: " + describeError(t));
            return;
        }
        String outputFullNorm = normalizeForCompare(outputCanonicalFull);
        String outputEffNorm = normalizeForCompare(outputEffective);
        if (restricted && (!withinAny(outputFullNorm, allowedNorm)
                || !withinAny(outputEffNorm, allowedNorm))) {
            setErr(out, "permission_denied", "output path outside allowed_roots: " + outputRaw);
            return;
        }

        for (int i = 0; i < inputCanon.size(); i++) {
            String inNorm = normalizeForCompare((String) inputCanon.get(i));
            if (inNorm.equals(outputFullNorm) || inNorm.equals(outputEffNorm)) {
                setErr(out, "invalid_argument", "output path must not equal an input path");
                return;
            }
        }

        if (!overwrite && outputFile.exists()) {
            setErr(out, "output_exists", "output already exists: " + outputFile.getPath());
            return;
        }

        // -------------------- validate input roots and allocate unique ZIP root labels --------------------
        List activeRoots = new ArrayList();
        List activeIsDir = new ArrayList();
        List activeLabels = new ArrayList();
        Set usedLabels = new HashSet();
        int skippedRoots = 0;

        for (int i = 0; i < inputFiles.size(); i++) {
            File original = (File) inputFiles.get(i);
            File canonicalFile = new File((String) inputCanon.get(i));
            if (!original.exists()) {
                setErr(out, "path_not_found", "input path does not exist: " + original.getPath());
                return;
            }
            if (isSymlink(original)) {
                // Explicit symlink roots are skipped, never followed.
                skippedRoots++;
                continue;
            }
            if (!canonicalFile.exists()) {
                setErr(out, "path_not_found", "input path does not exist: " + original.getPath());
                return;
            }
            boolean isDir = canonicalFile.isDirectory();
            boolean isFile = canonicalFile.isFile();
            if (!isDir && !isFile) {
                setErr(out, "invalid_argument", "input path is not a regular file or directory: "
                        + original.getPath());
                return;
            }
            if (isDir) {
                String[] rootNames;
                try {
                    rootNames = canonicalFile.list();
                } catch (SecurityException se) {
                    setErr(out, "permission_denied", "input directory is not readable: " + original.getPath());
                    return;
                }
                if (rootNames == null) {
                    if (!canonicalFile.canRead()) {
                        setErr(out, "permission_denied", "input directory is not readable: " + original.getPath());
                    } else {
                        setErr(out, "io_error", "failed to list input directory: " + original.getPath());
                    }
                    return;
                }
            } else {
                boolean readable;
                try {
                    readable = canonicalFile.canRead();
                } catch (SecurityException se) {
                    readable = false;
                }
                if (!readable) {
                    setErr(out, "permission_denied", "input file is not readable: " + original.getPath());
                    return;
                }
                FileInputStream probe = null;
                try {
                    probe = new FileInputStream(canonicalFile);
                } catch (Throwable t) {
                    setErr(out, "permission_denied", "input file is not readable: " + original.getPath());
                    return;
                } finally {
                    closeQuietly(probe);
                }
            }
            String base = labelBase(canonicalFile);
            String label = uniqueLabel(base, usedLabels);
            activeRoots.add(canonicalFile);
            activeIsDir.add(Boolean.valueOf(isDir));
            activeLabels.add(label);
        }

        // -------------------- create missing parent directory only after validation --------------------
        File outParent = outputFile.getParentFile();
        if (outParent == null) {
            setErr(out, "invalid_argument", "output path has no parent directory");
            return;
        }
        if (!outParent.isDirectory()) {
            if (outParent.exists()) {
                setErr(out, "io_error", "output parent is not a directory: " + outParent.getPath());
                return;
            }
            boolean made = false;
            try {
                made = outParent.mkdirs();
            } catch (SecurityException se) {
                made = false;
            }
            if (!made && !outParent.isDirectory()) {
                setErr(out, "io_error", "cannot create output parent directory: " + outParent.getPath());
                return;
            }
        }

        // -------------------- reserve a unique sibling temporary archive --------------------
        long stamp = System.currentTimeMillis();
        String tempBase = outputName + ".part" + stamp;
        File tempFile = null;
        for (int attempt = 0; attempt < 1000; attempt++) {
            String suffix = attempt == 0 ? "" : ("_" + attempt);
            File candidate = new File(outParent, tempBase + suffix);
            boolean created = false;
            try {
                created = candidate.createNewFile();
            } catch (Throwable t) {
                setErr(out, "io_error", "cannot create temporary archive in " + outParent.getPath()
                        + ": " + describeError(t));
                return;
            }
            if (created) {
                tempFile = candidate;
                break;
            }
            if (!candidate.exists()) {
                setErr(out, "io_error", "cannot create temporary archive in " + outParent.getPath());
                return;
            }
        }
        if (tempFile == null) {
            setErr(out, "io_error", "cannot reserve a temporary archive name");
            return;
        }

        String tempNorm;
        try {
            tempNorm = normalizeForCompare(canonicalizeAllowMissing(tempFile));
        } catch (Throwable t) {
            try { tempFile.delete(); } catch (Throwable ignored) {}
            setErr(out, "io_error", "cannot resolve temporary archive path: " + describeError(t));
            return;
        }

        // -------------------- build archive into the temporary file --------------------
        FileOutputStream fos = null;
        ZipOutputStream zos = null;
        Object[] st = null;
        boolean installed = false;
        String failCode = null;
        String failMsg = null;
        long files = 0L;
        long directories = 0L;
        long skipped = 0L;
        long size = 0L;
        String digest = null;

        try {
            fos = new FileOutputStream(tempFile);
            zos = new ZipOutputStream(new BufferedOutputStream(fos, COPY_BUFFER));
            fos = null; // ZipOutputStream now owns the FileOutputStream.
            zos.setLevel(level);

            st = new Object[9];
            st[CTX_ZOS] = zos;
            st[CTX_COUNTS] = new long[]{0L, 0L, (long) skippedRoots};
            st[CTX_NAMES] = new HashSet();
            st[CTX_OUT_NORM] = outputEffNorm;
            st[CTX_TMP_NORM] = tempNorm;
            st[CTX_MAX_FILES] = Long.valueOf(maxFiles);
            st[CTX_ERR_CODE] = null;
            st[CTX_ERR_MSG] = null;
            st[CTX_BUFFER] = new byte[COPY_BUFFER];

            boolean ok = true;
            int activeCount = activeRoots.size();
            for (int i = 0; i < activeCount; i++) {
                File root = (File) activeRoots.get(i);
                boolean isDir = ((Boolean) activeIsDir.get(i)).booleanValue();
                String label = (String) activeLabels.get(i);
                // include_root=1 names every root; include_root=0 names a single
                // directory's contents directly, but prefixes multiple inputs by
                // unique basename to keep otherwise colliding trees separate.
                boolean createTop = includeRoot || activeCount > 1;
                String rootNorm = normalizeForCompare(root.getPath());
                boolean checkOutput = withinOrEqual(outputEffNorm, rootNorm)
                        || withinOrEqual(tempNorm, rootNorm);

                if (isDir) {
                    String prefix = "";
                    if (createTop) {
                        int added = addDirectoryEntry(root, label, st);
                        if (added < 0) {
                            ok = false;
                            break;
                        }
                        if (added == 0) {
                            // Label was refused/skipped; do not emit its subtree.
                            continue;
                        }
                        prefix = label;
                    }
                    if (!walkDirectory(root, prefix, checkOutput, st)) {
                        ok = false;
                        break;
                    }
                } else {
                    if (!addFileEntry(root, label, st)) {
                        ok = false;
                        break;
                    }
                }
            }

            if (ok) {
                zos.close();
                zos = null;
                long[] counts = (long[]) st[CTX_COUNTS];
                files = counts[0];
                directories = counts[1];
                skipped = counts[2];
                digest = sha256Hex(tempFile);
                size = tempFile.length();

                if (!overwrite && outputFile.exists()) {
                    failCode = "output_exists";
                    failMsg = "output already exists: " + outputFile.getPath();
                } else if (installTemp(tempFile, outputFile, overwrite)) {
                    installed = true;
                } else {
                    failCode = "io_error";
                    failMsg = "failed to move archive into place: " + outputFile.getPath();
                }
            } else {
                failCode = (String) st[CTX_ERR_CODE];
                failMsg = (String) st[CTX_ERR_MSG];
                if (failCode == null) {
                    failCode = "io_error";
                    failMsg = "archive creation failed";
                }
            }
        } catch (Throwable t) {
            failCode = "io_error";
            failMsg = "archive creation failed: " + describeError(t);
        } finally {
            if (zos != null) closeQuietly(zos);
            if (fos != null) closeQuietly(fos);
            if (!installed) {
                try { tempFile.delete(); } catch (Throwable ignored) {}
            }
        }

        if (!installed) {
            setErr(out, failCode != null ? failCode : "io_error",
                    failMsg != null ? failMsg : "archive creation failed");
            return;
        }

        // -------------------- success result (all values are Strings) --------------------
        long duration = System.currentTimeMillis() - startMs;
        if (duration < 0L) duration = 0L;
        out.put("ok", "1");
        out.put("archive", outputFile.getAbsolutePath());
        out.put("format", "zip");
        out.put("files", String.valueOf(files));
        out.put("directories", String.valueOf(directories));
        out.put("skipped", String.valueOf(skipped));
        out.put("size", String.valueOf(size));
        out.put("sha256", digest != null ? digest : "");
        out.put("duration_ms", String.valueOf(duration));
    }

    // ==================== ZIP traversal / entry writing ====================

    private static boolean walkDirectory(File dir, String prefix, boolean checkOutput, Object[] st) {
        String[] names;
        try {
            names = dir.list();
        } catch (Throwable t) {
            names = null;
        }
        if (names == null) {
            addSkipped(st);
            return true;
        }
        Arrays.sort(names);
        for (int i = 0; i < names.length; i++) {
            String name = names[i];
            if (name == null || name.length() == 0) continue;
            File child = new File(dir, name);

            if (isSymlink(child)) {
                addSkipped(st);
                continue;
            }
            if (checkOutput) {
                String childCanonical;
                try {
                    childCanonical = normalizeForCompare(canonicalizeAllowMissing(child));
                } catch (Throwable t) {
                    addSkipped(st);
                    continue;
                }
                if (childCanonical.equals(st[CTX_OUT_NORM])
                        || childCanonical.equals(st[CTX_TMP_NORM])) {
                    addSkipped(st);
                    continue;
                }
            }

            String entryName = prefix.length() == 0 ? name : (prefix + "/" + name);
            boolean isDir;
            boolean isFile;
            try {
                isDir = child.isDirectory();
                isFile = child.isFile();
            } catch (SecurityException se) {
                addSkipped(st);
                continue;
            }
            if (isDir) {
                int added = addDirectoryEntry(child, entryName, st);
                if (added < 0) return false;
                if (added == 0) continue; // unsafe or duplicate: skip whole subtree
                if (!walkDirectory(child, entryName, checkOutput, st)) return false;
            } else if (isFile) {
                if (!addFileEntry(child, entryName, st)) return false;
            } else {
                // Broken symlink, socket, FIFO, device, or vanished entry.
                addSkipped(st);
            }
        }
        return true;
    }

    /**
     * @return 1 when the directory entry was written, 0 when skipped (already
     *         counted in skipped), -1 when a fatal archive error was recorded.
     */
    private static int addDirectoryEntry(File dir, String rawName, Object[] st) {
        String zipName = toZipEntryPath(rawName);
        if (!isSafeEntryName(zipName)) {
            addSkipped(st);
            return 0;
        }
        String entryName = zipName + "/";
        Set names = (Set) st[CTX_NAMES];
        if (!names.add(entryName)) {
            addSkipped(st);
            return 0;
        }
        ZipOutputStream zos = (ZipOutputStream) st[CTX_ZOS];
        try {
            ZipEntry entry = new ZipEntry(entryName);
            long mod = dir != null ? dir.lastModified() : 0L;
            if (mod > 0L) entry.setTime(mod);
            zos.putNextEntry(entry);
            zos.closeEntry();
        } catch (Throwable t) {
            setCtxError(st, "io_error", "failed to add directory entry " + entryName
                    + ": " + describeError(t));
            return -1;
        }
        long[] counts = (long[]) st[CTX_COUNTS];
        counts[1]++;
        return 1;
    }

    /**
     * Writes one regular file entry. Returns false only for fatal archive
     * errors; unreadable children and unsafe/duplicate names are skipped and
     * counted in "skipped".
     */
    private static boolean addFileEntry(File file, String rawName, Object[] st) {
        String zipName = toZipEntryPath(rawName);
        if (!isSafeEntryName(zipName)) {
            addSkipped(st);
            return true;
        }
        Set names = (Set) st[CTX_NAMES];
        if (names.contains(zipName)) {
            addSkipped(st);
            return true;
        }
        long[] counts = (long[]) st[CTX_COUNTS];
        long maxFiles = ((Long) st[CTX_MAX_FILES]).longValue();
        if (counts[0] >= maxFiles) {
            return setCtxError(st, "payload_too_large", "max_files limit exceeded (" + maxFiles + ")");
        }

        FileInputStream in;
        try {
            in = new FileInputStream(file);
        } catch (Throwable t) {
            addSkipped(st);
            return true;
        }
        names.add(zipName);
        ZipOutputStream zos = (ZipOutputStream) st[CTX_ZOS];
        byte[] buffer = (byte[]) st[CTX_BUFFER];
        try {
            ZipEntry entry = new ZipEntry(zipName);
            long mod = file.lastModified();
            if (mod > 0L) entry.setTime(mod);
            zos.putNextEntry(entry);
            int n;
            while ((n = in.read(buffer)) != -1) {
                if (n > 0) zos.write(buffer, 0, n);
            }
            zos.closeEntry();
        } catch (Throwable t) {
            closeQuietly(in);
            return setCtxError(st, "io_error", "failed to add file " + zipName
                    + ": " + describeError(t));
        }
        closeQuietly(in);
        counts[0]++;
        return true;
    }

    private static void addSkipped(Object[] st) {
        long[] counts = (long[]) st[CTX_COUNTS];
        counts[2]++;
    }

    private static boolean setCtxError(Object[] st, String code, String msg) {
        st[CTX_ERR_CODE] = code;
        st[CTX_ERR_MSG] = msg;
        return false;
    }

    private static String toZipEntryPath(String raw) {
        if (raw == null) return "";
        // ZIP uses '/' for hierarchy; a literal backslash in a POSIX filename
        // is therefore interpreted as a separator and checked by the safe-name
        // scanner below (a resulting ".." segment is refused).
        return raw.replace('\\', '/');
    }

    private static boolean isSafeEntryName(String name) {
        if (name == null || name.length() == 0 || name.charAt(0) == '/') return false;
        int segmentStart = 0;
        for (int i = 0; i <= name.length(); i++) {
            if (i == name.length() || name.charAt(i) == '/') {
                int len = i - segmentStart;
                if (len == 0) return false;
                if (len == 1 && name.charAt(segmentStart) == '.') return false;
                if (len == 2 && name.charAt(segmentStart) == '.'
                        && name.charAt(segmentStart + 1) == '.') return false;
                segmentStart = i + 1;
            }
        }
        return true;
    }

    // ==================== path / whitelist helpers ====================

    private static List parsePaths(Map args) {
        String rawPaths = argStr(args, "paths", "");
        List lines = parseLines(rawPaths);
        if (!lines.isEmpty()) {
            // Primary form is newline-separated. Also accept a single-line
            // comma-separated list (unless the literal value names an existing
            // path, so comma-containing filenames still work).
            if (lines.size() == 1 && rawPaths.indexOf('\n') < 0 && rawPaths.indexOf('\r') < 0) {
                String one = (String) lines.get(0);
                if (one.indexOf(',') >= 0 && !new File(one).exists()) {
                    List comma = parseCommaList(one);
                    if (comma.size() > 1) return comma;
                }
            }
            return lines;
        }
        String single = argStr(args, "path", "").trim();
        if (single.indexOf(',') >= 0 && single.indexOf('\n') < 0 && single.indexOf('\r') < 0
                && !new File(single).exists()) {
            List comma = parseCommaList(single);
            if (comma.size() > 1) return comma;
        }
        List one = new ArrayList();
        if (single.length() > 0) one.add(single);
        return one;
    }

    private static List parseCommaList(String raw) {
        List out = new ArrayList();
        if (raw == null) return out;
        int start = 0;
        for (int i = 0; i <= raw.length(); i++) {
            if (i == raw.length() || raw.charAt(i) == ',') {
                String item = raw.substring(start, i).trim();
                if (item.length() > 0) out.add(item);
                start = i + 1;
            }
        }
        return out;
    }

    private static List parseLines(String raw) {
        List out = new ArrayList();
        if (raw == null) return out;
        int start = 0;
        int n = raw.length();
        for (int i = 0; i <= n; i++) {
            if (i == n || raw.charAt(i) == '\n' || raw.charAt(i) == '\r') {
                String line = raw.substring(start, i).trim();
                if (line.length() > 0) out.add(line);
                if (i < n && raw.charAt(i) == '\r' && i + 1 < n && raw.charAt(i + 1) == '\n') i++;
                start = i + 1;
            }
        }
        return out;
    }

    /**
     * Like File.getCanonicalPath() but also works for a not-yet-existing target
     * by canonicalizing its deepest existing ancestor and appending the missing
     * name components.
     */
    private static String canonicalizeAllowMissing(File file) throws IOException {
        File abs = file.getAbsoluteFile();
        try {
            return abs.getCanonicalPath();
        } catch (IOException first) {
            List tail = new ArrayList();
            File current = abs;
            while (current != null) {
                File parent = current.getParentFile();
                String name = current.getName();
                if (parent == null) return abs.getCanonicalPath();
                tail.add(0, name);
                current = parent;
                if (current.exists()) {
                    String base = current.getCanonicalPath();
                    StringBuffer sb = new StringBuffer(base);
                    for (int i = 0; i < tail.size(); i++) {
                        if (sb.length() == 0
                                || sb.charAt(sb.length() - 1) != File.separatorChar) {
                            sb.append(File.separatorChar);
                        }
                        sb.append((String) tail.get(i));
                    }
                    return sb.toString();
                }
            }
            throw first;
        }
    }

    /**
     * Path where writing the final directory entry effectively happens: the
     * canonical parent plus the final name. For a final-component symlink this
     * is the link's own location (rename replaces the link rather than writing
     * through it); the caller additionally checks the fully resolved target.
     */
    private static String effectiveOutputPath(File target) throws IOException {
        File abs = target.getAbsoluteFile();
        String name = abs.getName();
        File parent = abs.getParentFile();
        if (parent == null || name == null || name.length() == 0
                || ".".equals(name) || "..".equals(name)) {
            return canonicalizeAllowMissing(abs);
        }
        if (isSymlink(abs)) {
            String parentCanon = canonicalizeAllowMissing(parent);
            return new File(parentCanon, name).getPath();
        }
        return canonicalizeAllowMissing(abs);
    }

    private static boolean isSymlink(File file) {
        // Java 5-compatible link check: for a normal child, canonical path is
        // exactly canonical(parent) + name. A symlink's canonical path points
        // at its target instead. Never follows a directory link when walking
        // because every child is tested before isDirectory()/list().
        try {
            File abs = file.getAbsoluteFile();
            String name = abs.getName();
            if (name == null || name.length() == 0
                    || ".".equals(name) || "..".equals(name)) {
                return false;
            }
            File parent = abs.getParentFile();
            if (parent == null) return false;
            String canonical = abs.getCanonicalPath();
            String expected = new File(parent.getCanonicalFile(), name).getPath();
            return !normalizeForCompare(canonical).equals(normalizeForCompare(expected));
        } catch (Throwable t) {
            return false;
        }
    }

    private static String normalizeForCompare(String path) {
        if (path == null) return "";
        char sep = File.separatorChar;
        String p = sep == '/' ? path : path.replace(sep, '/');
        if (sep == '\\') p = p.toLowerCase(Locale.ENGLISH);
        while (p.length() > 1 && p.charAt(p.length() - 1) == '/') {
            if (p.length() == 3 && p.charAt(1) == ':') break; // C:/
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean withinOrEqual(String childNorm, String rootNorm) {
        String child = normalizeForCompare(childNorm);
        String root = normalizeForCompare(rootNorm);
        if (child.equals(root)) return true;
        if (root.length() == 0) return false;
        if (root.charAt(root.length() - 1) == '/') return child.startsWith(root);
        return child.startsWith(root + "/");
    }

    private static boolean withinAny(String childNorm, List rootsNorm) {
        for (int i = 0; i < rootsNorm.size(); i++) {
            if (withinOrEqual(childNorm, (String) rootsNorm.get(i))) return true;
        }
        return false;
    }

    private static String labelBase(File canonicalFile) {
        String name = canonicalFile.getName();
        if (name == null || name.length() == 0) return "root";
        StringBuffer sb = new StringBuffer(name.length());
        for (int i = 0; i < name.length(); i++) {
            char c = name.charAt(i);
            if (c == '\\' || c == '/' || c < 0x20) sb.append('_');
            else sb.append(c);
        }
        String safe = sb.toString();
        if (safe.length() == 0 || ".".equals(safe) || "..".equals(safe)) {
            safe = "root";
        }
        return safe;
    }

    private static String uniqueLabel(String base, Set used) {
        String candidate = base;
        int n = 2;
        while (used.contains(candidate)) {
            candidate = base + "_" + n;
            n++;
        }
        used.add(candidate);
        return candidate;
    }

    // ==================== temporary-file installation / hashing ====================

    private static boolean installTemp(File tempFile, File outputFile, boolean overwrite) {
        // On POSIX rename(2) replaces the destination atomically. Some
        // platforms refuse renameTo over an existing file; fall back to an
        // explicit delete-then-rename only when overwrite is allowed.
        if (tempFile.renameTo(outputFile)) return true;
        if (!overwrite) return false;
        if (outputFile.exists()) {
            boolean deleted;
            try {
                deleted = outputFile.delete();
            } catch (SecurityException se) {
                deleted = false;
            }
            if (!deleted) return false;
        }
        return tempFile.renameTo(outputFile);
    }

    private static String sha256Hex(File file) throws IOException {
        MessageDigest md;
        try {
            md = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException e) {
            throw new IOException("SHA-256 is unavailable");
        }
        FileInputStream in = null;
        try {
            in = new FileInputStream(file);
            byte[] buffer = new byte[COPY_BUFFER];
            int n;
            while ((n = in.read(buffer)) != -1) {
                if (n > 0) md.update(buffer, 0, n);
            }
        } finally {
            closeQuietly(in);
        }
        byte[] digest = md.digest();
        StringBuffer sb = new StringBuffer(digest.length * 2);
        for (int i = 0; i < digest.length; i++) {
            int v = digest[i] & 0xff;
            sb.append(Character.forDigit((v >>> 4) & 0xf, 16));
            sb.append(Character.forDigit(v & 0xf, 16));
        }
        return sb.toString();
    }

    // ==================== argument / result helpers ====================

    private static String argStr(Map args, String key, String def) {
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

    /**
     * @return 1 true, 0 false, 2 empty (default true), -1 invalid.
     */
    private static int parseBoolFlag(String raw) {
        String s = raw.trim();
        if (s.length() == 0) return 2;
        if ("1".equals(s) || "true".equalsIgnoreCase(s)) return 1;
        if ("0".equals(s) || "false".equalsIgnoreCase(s)) return 0;
        return -1;
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg != null ? msg : code);
    }

    private static String describeError(Throwable t) {
        if (t == null) return "unknown error";
        String msg = t.getMessage();
        String name = t.getClass().getName();
        if (msg == null || msg.length() == 0) return name;
        return name + ": " + msg;
    }

    private static void closeQuietly(InputStream in) {
        if (in != null) {
            try { in.close(); } catch (Throwable ignored) {}
        }
    }

    private static void closeQuietly(OutputStream out) {
        if (out != null) {
            try { out.close(); } catch (Throwable ignored) {}
        }
    }
}
