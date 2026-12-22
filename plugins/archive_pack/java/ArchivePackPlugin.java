import java.io.BufferedOutputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.io.RandomAccessFile;
import java.lang.reflect.Array;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Calendar;
import java.util.HashMap;
import java.util.HashSet;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.TimeZone;
import java.util.zip.CRC32;
import java.util.zip.Deflater;
import java.util.zip.Inflater;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/**
 * NoOne Archive Pack Plugin (archive.pack v1.1.0) for Java 5+ (bytecode 49.0).
 * Compress, inspect, and safely extract ZIP archives. Compiles to a SINGLE .class file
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
    private static final int CTX_RAF = 9;          // RandomAccessFile for encrypted ZIP output
    private static final int CTX_ENC_RECORDS = 10; // ArrayList of Object[] CD records
    private static final int CTX_PASSWORD = 11;    // byte[] UTF-8 password bytes
    private static final int CTX_LEVEL = 12;       // Integer compression level
    private static final int CTX_RNG = 13;         // java.util.Random (SecureRandom if available)

    private static final long DEFAULT_MAX_FILES = 200000L;
    private static final long DEFAULT_MAX_TOTAL_BYTES = 512L * 1024L * 1024L;
    private static final int MAX_SYMLINK_TARGET_BYTES = 4096;
    private static final int COPY_BUFFER = 65536;
    private static final int STREAM_CHUNK = 32768;

    // Parsed ZIP entry Object[] slots (avoids inner classes for single-.class compilation)
    private static final int E_NAME = 0;
    private static final int E_NAME_BYTES = 1;
    private static final int E_VALID_UTF8 = 2;
    private static final int E_TYPE = 3;
    private static final int E_UNCOMP = 4;
    private static final int E_COMP = 5;
    private static final int E_MTIME = 6;
    private static final int E_CRC32 = 7;
    private static final int E_METHOD = 8;
    private static final int E_MODE = 9;
    private static final int E_DATA_OFFSET = 10;
    private static final int E_SYMLINK_TARGET = 11;
    private static final int E_REL_PATH = 12;
    private static final int E_SEGMENTS = 13;
    private static final int E_UNSAFE_REASON = 14;
    private static final int E_ENCRYPTED = 15;
    private static final int E_FLAGS = 16;
    private static final int E_DOS_TIME = 17;

    private static final boolean HAS_NIO;
    private static final Method M_FILE_TO_PATH;
    private static final Method M_PATHS_GET;
    private static final Method M_FILES_IS_SYMLINK;
    private static final Method M_FILES_EXISTS;
    private static final Method M_FILES_DELETE;
    private static final Method M_FILES_CREATE_SYMLINK;
    private static final Method M_FILES_SET_ATTR;
    private static final Object NOFOLLOW_OPTS;
    private static final Object EMPTY_LINK_OPTS;
    private static final Object EMPTY_FILE_ATTRS;

    static {
        boolean ok = false;
        Method fileToPath = null;
        Method pathsGet = null;
        Method isSymlink = null;
        Method exists = null;
        Method del = null;
        Method createSymlink = null;
        Method setAttr = null;
        Object nofollow = null;
        Object emptyLinks = null;
        Object emptyAttrs = null;
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class pathsCls = Class.forName("java.nio.file.Paths");
            Class filesCls = Class.forName("java.nio.file.Files");
            Class linkOptCls = Class.forName("java.nio.file.LinkOption");
            Class fileAttrCls = Class.forName("java.nio.file.attribute.FileAttribute");
            Class linkOptArrCls = Array.newInstance(linkOptCls, 0).getClass();
            Class fileAttrArrCls = Array.newInstance(fileAttrCls, 0).getClass();
            Class strArrCls = Array.newInstance(String.class, 0).getClass();

            fileToPath = File.class.getMethod("toPath", new Class[0]);
            pathsGet = pathsCls.getMethod("get", new Class[]{String.class, strArrCls});
            isSymlink = filesCls.getMethod("isSymbolicLink", new Class[]{pathCls});
            exists = filesCls.getMethod("exists", new Class[]{pathCls, linkOptArrCls});
            del = filesCls.getMethod("delete", new Class[]{pathCls});
            createSymlink = filesCls.getMethod("createSymbolicLink", new Class[]{pathCls, pathCls, fileAttrArrCls});
            setAttr = filesCls.getMethod("setAttribute", new Class[]{pathCls, String.class, Object.class, linkOptArrCls});

            emptyLinks = Array.newInstance(linkOptCls, 0);
            nofollow = Array.newInstance(linkOptCls, 1);
            Array.set(nofollow, 0, Enum.valueOf(linkOptCls, "NOFOLLOW_LINKS"));
            emptyAttrs = Array.newInstance(fileAttrCls, 0);
            ok = true;
        } catch (Throwable ignored) {
            ok = false;
        }
        HAS_NIO = ok;
        M_FILE_TO_PATH = fileToPath;
        M_PATHS_GET = pathsGet;
        M_FILES_IS_SYMLINK = isSymlink;
        M_FILES_EXISTS = exists;
        M_FILES_DELETE = del;
        M_FILES_CREATE_SYMLINK = createSymlink;
        M_FILES_SET_ATTR = setAttr;
        NOFOLLOW_OPTS = nofollow;
        EMPTY_LINK_OPTS = emptyLinks;
        EMPTY_FILE_ATTRS = emptyAttrs;
    }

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
            String action = argStr(args, "action", "").trim().toLowerCase(Locale.ENGLISH);
            if (action.length() == 0) action = "compress";
            if ("compress".equals(action)) {
                handleCompress(args, out);
            } else if ("list".equals(action)) {
                handleList(args, out);
            } else if ("extract".equals(action)) {
                handleExtract(args, out);
            } else {
                setErr(out, "invalid_action", "unsupported action: " + action);
            }
        } catch (Throwable t) {
            setErr(out, "io_error", "unexpected error: " + describeError(t));
        }
    }

    private static final long[] ZIP_CRC32_TABLE = buildZipCrc32Table();

    private static long[] buildZipCrc32Table() {
        long[] table = new long[256];
        for (int i = 0; i < 256; i++) {
            long c = (long) i;
            for (int k = 0; k < 8; k++) {
                c = ((c & 1L) != 0L) ? (0xEDB88320L ^ (c >>> 1)) : (c >>> 1);
            }
            table[i] = c & 0xFFFFFFFFL;
        }
        return table;
    }

    private static byte[] encodeUtf8(String value) {
        try { return value.getBytes("UTF-8"); } catch (Throwable t) { return value.getBytes(); }
    }

    private static long[] zipCryptoInit(byte[] password) {
        long[] state = new long[]{0x12345678L, 0x23456789L, 0x34567890L};
        for (int i = 0; i < password.length; i++) zipCryptoUpdate(state, password[i] & 0xFF);
        return state;
    }

    private static void zipCryptoUpdate(long[] state, int byteValue) {
        state[0] = (((state[0] >>> 8) ^ ZIP_CRC32_TABLE[(int) ((state[0] ^ byteValue) & 0xFFL)]) & 0xFFFFFFFFL);
        state[1] = (((state[1] + (state[0] & 0xFFL)) * 134775813L + 1L) & 0xFFFFFFFFL);
        state[2] = (((state[2] >>> 8) ^ ZIP_CRC32_TABLE[(int) ((state[2] ^ ((state[1] >>> 24) & 0xFFL)) & 0xFFL)]) & 0xFFFFFFFFL);
    }

    private static int zipCryptoKeyByte(long[] state) {
        long temp = (state[2] | 2L) & 0xFFFFL;
        return (int) ((temp * (temp ^ 1L) >>> 8) & 0xFFL);
    }

    private static void zipCryptoEncryptInPlace(long[] state, byte[] buf, int off, int len) {
        int end = off + len;
        for (int i = off; i < end; i++) {
            int plain = buf[i] & 0xFF;
            buf[i] = (byte) (plain ^ zipCryptoKeyByte(state));
            zipCryptoUpdate(state, plain);
        }
    }

    private static void zipCryptoDecryptInPlace(long[] state, byte[] buf, int off, int len) {
        int end = off + len;
        for (int i = off; i < end; i++) {
            int plain = (buf[i] & 0xFF) ^ zipCryptoKeyByte(state);
            buf[i] = (byte) plain;
            zipCryptoUpdate(state, plain);
        }
    }

    private static java.util.Random createZipCryptoRng() {
        try {
            return new java.security.SecureRandom();
        } catch (Throwable t) {
            return new java.util.Random(System.currentTimeMillis());
        }
    }

    private static void putU16LE(byte[] b, int off, int value) {
        b[off] = (byte) (value & 0xFF);
        b[off + 1] = (byte) ((value >>> 8) & 0xFF);
    }

    private static void putU32LE(byte[] b, int off, long value) {
        b[off] = (byte) (value & 0xFFL);
        b[off + 1] = (byte) ((value >>> 8) & 0xFFL);
        b[off + 2] = (byte) ((value >>> 16) & 0xFFL);
        b[off + 3] = (byte) ((value >>> 24) & 0xFFL);
    }

    private static int[] unixMsToDos(long mtimeMs) {
        Calendar cal = Calendar.getInstance();
        cal.setTimeInMillis(mtimeMs > 0L ? mtimeMs : System.currentTimeMillis());
        int year = cal.get(Calendar.YEAR);
        if (year < 1980) {
            return new int[]{0, (1 << 5) | 1};
        }
        if (year > 2107) year = 2107;
        int dosTime = ((cal.get(Calendar.HOUR_OF_DAY) & 0x1F) << 11)
                | ((cal.get(Calendar.MINUTE) & 0x3F) << 5)
                | ((cal.get(Calendar.SECOND) >>> 1) & 0x1F);
        int dosDate = (((year - 1980) & 0x7F) << 9)
                | (((cal.get(Calendar.MONTH) + 1) & 0x0F) << 5)
                | (cal.get(Calendar.DAY_OF_MONTH) & 0x1F);
        return new int[]{dosTime, dosDate};
    }

    private static int addEncryptedDirectoryEntry(File dir, String entryName, Object[] st) {
        RandomAccessFile raf = (RandomAccessFile) st[CTX_RAF];
        List records = (List) st[CTX_ENC_RECORDS];
        if (records.size() >= 0xFFFF) {
            setCtxError(st, "payload_too_large", "archive exceeds ZIP32 entry limit (65535)");
            return -1;
        }
        byte[] nameBytes = encodeUtf8(entryName);
        if (nameBytes.length > 0xFFFF) {
            setCtxError(st, "invalid_argument", "entry name exceeds ZIP32 length limit: " + entryName);
            return -1;
        }
        try {
            long localOffset = raf.getFilePointer();
            if (localOffset > 0xFFFFFFFFL) {
                setCtxError(st, "payload_too_large", "archive exceeds ZIP32 4GiB limit");
                return -1;
            }
            long mod = dir != null ? dir.lastModified() : 0L;
            int[] dt = unixMsToDos(mod);
            byte[] lfh = new byte[30];
            putU32LE(lfh, 0, 0x04034B50L);
            putU16LE(lfh, 4, 20);
            putU16LE(lfh, 6, 0x0800);
            putU16LE(lfh, 8, 0);
            putU16LE(lfh, 10, dt[0]);
            putU16LE(lfh, 12, dt[1]);
            putU32LE(lfh, 14, 0L);
            putU32LE(lfh, 18, 0L);
            putU32LE(lfh, 22, 0L);
            putU16LE(lfh, 26, nameBytes.length);
            putU16LE(lfh, 28, 0);
            raf.write(lfh);
            raf.write(nameBytes);
            records.add(new Object[]{
                Integer.valueOf(0x0800), Integer.valueOf(0), Integer.valueOf(dt[0]), Integer.valueOf(dt[1]),
                Long.valueOf(0L), Long.valueOf(0L), Long.valueOf(0L), Long.valueOf(0x10L),
                Long.valueOf(localOffset), nameBytes
            });
            long[] counts = (long[]) st[CTX_COUNTS];
            counts[1]++;
            return 1;
        } catch (Throwable t) {
            setCtxError(st, "io_error", "failed to add directory entry " + entryName
                    + ": " + describeError(t));
            return -1;
        }
    }

    private static boolean addEncryptedFileEntry(File file, String zipName, Object[] st) {
        RandomAccessFile raf = (RandomAccessFile) st[CTX_RAF];
        List records = (List) st[CTX_ENC_RECORDS];
        if (records.size() >= 0xFFFF) {
            return setCtxError(st, "payload_too_large", "archive exceeds ZIP32 entry limit (65535)");
        }
        byte[] nameBytes = encodeUtf8(zipName);
        if (nameBytes.length > 0xFFFF) {
            return setCtxError(st, "invalid_argument", "entry name exceeds ZIP32 length limit: " + zipName);
        }

        // Pass 1: compute CRC32 and exact uncompressed size without buffering the file in memory.
        FileInputStream pass1 = null;
        CRC32 crc32 = new CRC32();
        long uncompSize = 0L;
        byte[] inBuf = new byte[STREAM_CHUNK];
        try {
            pass1 = new FileInputStream(file);
        } catch (Throwable t) {
            addSkipped(st);
            return true;
        }
        try {
            int n;
            while ((n = pass1.read(inBuf)) != -1) {
                if (n > 0) {
                    crc32.update(inBuf, 0, n);
                    uncompSize += n;
                    if (uncompSize > 0xFFFFFFFFL) {
                        return setCtxError(st, "payload_too_large", "file exceeds ZIP32 4GiB limit: " + zipName);
                    }
                }
            }
        } catch (Throwable t) {
            return setCtxError(st, "io_error", "failed to read file " + zipName + ": " + describeError(t));
        } finally {
            closeQuietly(pass1);
        }

        Set names = (Set) st[CTX_NAMES];
        names.add(zipName);

        long crc = crc32.getValue() & 0xFFFFFFFFL;
        int level = ((Integer) st[CTX_LEVEL]).intValue();
        int method = (level > 0 && uncompSize > 0L) ? 8 : 0;
        long mod = file.lastModified();
        int[] dt = unixMsToDos(mod);

        FileInputStream pass2 = null;
        Deflater deflater = null;
        try {
            long localOffset = raf.getFilePointer();
            if (localOffset > 0xFFFFFFFFL) {
                return setCtxError(st, "payload_too_large", "archive exceeds ZIP32 4GiB limit");
            }
            byte[] lfh = new byte[30];
            putU32LE(lfh, 0, 0x04034B50L);
            putU16LE(lfh, 4, 20);
            putU16LE(lfh, 6, 0x0801);
            putU16LE(lfh, 8, method);
            putU16LE(lfh, 10, dt[0]);
            putU16LE(lfh, 12, dt[1]);
            putU32LE(lfh, 14, crc);
            putU32LE(lfh, 18, 0L);
            putU32LE(lfh, 22, uncompSize);
            putU16LE(lfh, 26, nameBytes.length);
            putU16LE(lfh, 28, 0);
            raf.write(lfh);
            raf.write(nameBytes);

            long dataStart = raf.getFilePointer();
            byte[] header = new byte[12];
            java.util.Random rng = (java.util.Random) st[CTX_RNG];
            rng.nextBytes(header);
            header[11] = (byte) ((crc >>> 24) & 0xFFL);
            long[] crypto = zipCryptoInit((byte[]) st[CTX_PASSWORD]);
            zipCryptoEncryptInPlace(crypto, header, 0, 12);
            raf.write(header);

            pass2 = new FileInputStream(file);
            long actualUncomp = 0L;
            if (method == 8) {
                deflater = new Deflater(level, true);
                byte[] outBuf = new byte[STREAM_CHUNK];
                int n;
                while ((n = pass2.read(inBuf)) != -1) {
                    if (n <= 0) continue;
                    actualUncomp += n;
                    deflater.setInput(inBuf, 0, n);
                    while (!deflater.needsInput()) {
                        int k = deflater.deflate(outBuf);
                        if (k > 0) {
                            zipCryptoEncryptInPlace(crypto, outBuf, 0, k);
                            raf.write(outBuf, 0, k);
                        } else {
                            break;
                        }
                    }
                }
                deflater.finish();
                while (!deflater.finished()) {
                    int k = deflater.deflate(outBuf);
                    if (k > 0) {
                        zipCryptoEncryptInPlace(crypto, outBuf, 0, k);
                        raf.write(outBuf, 0, k);
                    } else {
                        break;
                    }
                }
            } else {
                int n;
                while ((n = pass2.read(inBuf)) != -1) {
                    if (n <= 0) continue;
                    actualUncomp += n;
                    zipCryptoEncryptInPlace(crypto, inBuf, 0, n);
                    raf.write(inBuf, 0, n);
                }
            }
            if (actualUncomp != uncompSize) {
                return setCtxError(st, "io_error", "file changed size while archiving: " + zipName);
            }

            long dataEnd = raf.getFilePointer();
            long compSize = dataEnd - dataStart;
            if (compSize > 0xFFFFFFFFL) {
                return setCtxError(st, "payload_too_large", "encrypted entry exceeds ZIP32 4GiB limit: " + zipName);
            }
            byte[] compPatch = new byte[4];
            putU32LE(compPatch, 0, compSize);
            raf.seek(localOffset + 18L);
            raf.write(compPatch);
            raf.seek(dataEnd);

            records.add(new Object[]{
                Integer.valueOf(0x0801), Integer.valueOf(method), Integer.valueOf(dt[0]), Integer.valueOf(dt[1]),
                Long.valueOf(crc), Long.valueOf(compSize), Long.valueOf(uncompSize), Long.valueOf(0L),
                Long.valueOf(localOffset), nameBytes
            });
            long[] counts = (long[]) st[CTX_COUNTS];
            counts[0]++;
            return true;
        } catch (Throwable t) {
            return setCtxError(st, "io_error", "failed to add file " + zipName
                    + ": " + describeError(t));
        } finally {
            if (deflater != null) { try { deflater.end(); } catch (Throwable ignored) {} }
            closeQuietly(pass2);
        }
    }

    private static void finishEncryptedZip(RandomAccessFile raf, List records) throws IOException {
        long cdOffset = raf.getFilePointer();
        if (cdOffset > 0xFFFFFFFFL || records.size() > 0xFFFF) {
            throw new IOException("archive exceeds ZIP32 limits");
        }
        byte[] cdh = new byte[46];
        for (int i = 0; i < records.size(); i++) {
            Object[] rec = (Object[]) records.get(i);
            byte[] name = (byte[]) rec[9];
            putU32LE(cdh, 0, 0x02014B50L);
            putU16LE(cdh, 4, 20);
            putU16LE(cdh, 6, 20);
            putU16LE(cdh, 8, ((Integer) rec[0]).intValue());
            putU16LE(cdh, 10, ((Integer) rec[1]).intValue());
            putU16LE(cdh, 12, ((Integer) rec[2]).intValue());
            putU16LE(cdh, 14, ((Integer) rec[3]).intValue());
            putU32LE(cdh, 16, ((Long) rec[4]).longValue());
            putU32LE(cdh, 20, ((Long) rec[5]).longValue());
            putU32LE(cdh, 24, ((Long) rec[6]).longValue());
            putU16LE(cdh, 28, name.length);
            putU16LE(cdh, 30, 0);
            putU16LE(cdh, 32, 0);
            putU16LE(cdh, 34, 0);
            putU16LE(cdh, 36, 0);
            putU32LE(cdh, 38, ((Long) rec[7]).longValue());
            putU32LE(cdh, 42, ((Long) rec[8]).longValue());
            raf.write(cdh);
            raf.write(name);
        }
        long cdSize = raf.getFilePointer() - cdOffset;
        if (cdSize > 0xFFFFFFFFL) {
            throw new IOException("central directory exceeds ZIP32 limits");
        }
        byte[] eocd = new byte[22];
        putU32LE(eocd, 0, 0x06054B50L);
        putU16LE(eocd, 4, 0);
        putU16LE(eocd, 6, 0);
        putU16LE(eocd, 8, records.size());
        putU16LE(eocd, 10, records.size());
        putU32LE(eocd, 12, cdSize);
        putU32LE(eocd, 16, cdOffset);
        putU16LE(eocd, 20, 0);
        raf.write(eocd);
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

        String password = argStr(args, "password", "");
        byte[] passwordBytes = password.length() == 0 ? null : encodeUtf8(password);
        if (passwordBytes != null && passwordBytes.length > 1024) {
            setErr(out, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }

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
        RandomAccessFile encRaf = null;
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
            st = new Object[14];
            if (passwordBytes != null) {
                encRaf = new RandomAccessFile(tempFile, "rw");
                encRaf.setLength(0L);
                st[CTX_ZOS] = null;
                st[CTX_RAF] = encRaf;
                st[CTX_ENC_RECORDS] = new ArrayList();
                st[CTX_PASSWORD] = passwordBytes;
                st[CTX_LEVEL] = Integer.valueOf(level);
                st[CTX_RNG] = createZipCryptoRng();
            } else {
                fos = new FileOutputStream(tempFile);
                zos = new ZipOutputStream(new BufferedOutputStream(fos, COPY_BUFFER));
                fos = null; // ZipOutputStream now owns the FileOutputStream.
                zos.setLevel(level);
                st[CTX_ZOS] = zos;
            }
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
                if (encRaf != null) {
                    finishEncryptedZip(encRaf, (List) st[CTX_ENC_RECORDS]);
                    encRaf.close();
                    encRaf = null;
                } else {
                    zos.close();
                    zos = null;
                }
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
            if (encRaf != null) { try { encRaf.close(); } catch (Throwable ignored) {} }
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
        out.put("encrypted", passwordBytes != null ? "1" : "0");
    }

    // ==================== list & extract actions ====================

    private static void handleList(Map args, Map out) {
        String format = argStr(args, "format", "").trim().toLowerCase(Locale.ENGLISH);
        if (format.length() == 0) format = "zip";
        if (!"zip".equals(format)) {
            setErr(out, "unsupported_format", "unsupported archive format: " + format);
            return;
        }
        String archiveRaw = argStr(args, "archive", "").trim();
        if (archiveRaw.length() == 0) archiveRaw = argStr(args, "path", "").trim();
        if (archiveRaw.length() == 0) {
            setErr(out, "invalid_argument", "archive path is required");
            return;
        }
        int page = 1;
        String pageRaw = argStr(args, "page", "").trim();
        if (pageRaw.length() > 0) {
            try { page = Integer.parseInt(pageRaw); } catch (Throwable t) { page = 0; }
            if (page < 1) {
                setErr(out, "invalid_argument", "page must be a positive integer");
                return;
            }
        }
        int pageSize = 200;
        String pageSizeRaw = argStr(args, "page_size", "").trim();
        if (pageSizeRaw.length() > 0) {
            try { pageSize = Integer.parseInt(pageSizeRaw); } catch (Throwable t) { pageSize = 0; }
            if (pageSize < 1) {
                setErr(out, "invalid_argument", "page_size must be a positive integer");
                return;
            }
            if (pageSize > 1000) pageSize = 1000;
        }
        String filter = argStr(args, "filter", "").trim().toLowerCase(Locale.ENGLISH);
        String password = argStr(args, "password", "");
        if (password.length() > 0 && encodeUtf8(password).length > 1024) {
            setErr(out, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }

        List allowedNorm = parseAllowedRootsNorm(args, out);
        if (allowedNorm == null) return;
        boolean restricted = !allowedNorm.isEmpty();

        File archiveFile = new File(archiveRaw).getAbsoluteFile();
        String archiveCanon;
        try {
            archiveCanon = canonicalizeAllowMissing(archiveFile);
        } catch (Throwable t) {
            setErr(out, "io_error", "cannot resolve archive path: " + describeError(t));
            return;
        }
        if (restricted && !withinAny(normalizeForCompare(archiveCanon), allowedNorm)) {
            setErr(out, "permission_denied", "archive path outside allowed_roots: " + archiveRaw);
            return;
        }

        Object[] parsed = parseZipArchive(new File(archiveCanon), out, password, true);
        if (parsed == null) return;
        List entries = (List) parsed[0];
        long fileSize = ((Long) parsed[1]).longValue();
        Object[] summary = validateZipEntries(entries);

        List filtered = new ArrayList();
        if (filter.length() == 0) {
            filtered = entries;
        } else {
            for (int i = 0; i < entries.size(); i++) {
                Object[] e = (Object[]) entries.get(i);
                String name = (String) e[E_NAME];
                if (name.toLowerCase(Locale.ENGLISH).indexOf(filter) >= 0) {
                    filtered.add(e);
                }
            }
        }

        int filteredTotal = filtered.size();
        int start = (page - 1) * pageSize;
        int end = start + pageSize;
        if (end > filteredTotal) end = filteredTotal;
        boolean hasMore = end < filteredTotal;

        StringBuffer sb = new StringBuffer(Math.max(64, (end > start ? (end - start) * 128 : 16)));
        sb.append('[');
        if (start < filteredTotal) {
            for (int i = start; i < end; i++) {
                if (i > start) sb.append(',');
                Object[] e = (Object[]) filtered.get(i);
                long crc = ((Long) e[E_CRC32]).longValue();
                int method = ((Integer) e[E_METHOD]).intValue();
                sb.append("{\"name\":").append(jsonStr((String) e[E_NAME]))
                  .append(",\"type\":").append(jsonStr((String) e[E_TYPE]))
                  .append(",\"size\":").append(((Long) e[E_UNCOMP]).longValue())
                  .append(",\"compressed_size\":").append(((Long) e[E_COMP]).longValue())
                  .append(",\"mtime\":").append(((Long) e[E_MTIME]).longValue())
                  .append(",\"crc32\":").append(jsonStr(hex8(crc)))
                  .append(",\"method\":").append(jsonStr(method == 8 ? "deflate" : "store"))
                  .append(",\"mode\":").append(((Integer) e[E_MODE]).intValue())
                  .append(",\"symlink_target\":").append(jsonStr((String) e[E_SYMLINK_TARGET]))
                  .append(",\"unsafe_reason\":").append(jsonStr((String) e[E_UNSAFE_REASON]))
                  .append(",\"encrypted\":").append(((Boolean) e[E_ENCRYPTED]).booleanValue())
                  .append('}');
            }
        }
        sb.append(']');

        long[] counts = (long[]) summary[0];
        String firstViolation = (String) summary[1];
        out.put("ok", "1");
        out.put("archive", archiveCanon);
        out.put("format", "zip");
        out.put("size", String.valueOf(fileSize));
        out.put("total_entries", String.valueOf(entries.size()));
        out.put("filtered_entries", String.valueOf(filteredTotal));
        out.put("files", String.valueOf(counts[0]));
        out.put("directories", String.valueOf(counts[1]));
        out.put("symlinks", String.valueOf(counts[2]));
        out.put("total_uncompressed_bytes", String.valueOf(counts[3]));
        out.put("safe", counts[4] == 0L ? "1" : "0");
        out.put("violation_count", String.valueOf(counts[4]));
        out.put("first_violation", firstViolation);
        out.put("page", String.valueOf(page));
        out.put("page_size", String.valueOf(pageSize));
        out.put("has_more", hasMore ? "1" : "0");
        out.put("entries_json", sb.toString());
    }

    private static void handleExtract(Map args, Map out) {
        long startMs = System.currentTimeMillis();
        String format = argStr(args, "format", "").trim().toLowerCase(Locale.ENGLISH);
        if (format.length() == 0) format = "zip";
        if (!"zip".equals(format)) {
            setErr(out, "unsupported_format", "unsupported archive format: " + format);
            return;
        }
        String archiveRaw = argStr(args, "archive", "").trim();
        if (archiveRaw.length() == 0) archiveRaw = argStr(args, "path", "").trim();
        if (archiveRaw.length() == 0) {
            setErr(out, "invalid_argument", "archive path is required");
            return;
        }
        String outputRaw = argStr(args, "output", "").trim();
        if (outputRaw.length() == 0) outputRaw = argStr(args, "dest", "").trim();
        if (outputRaw.length() == 0) {
            setErr(out, "invalid_argument", "output directory is required");
            return;
        }

        int overwriteFlag = parseBoolFlag(argStr(args, "overwrite", ""));
        if (overwriteFlag < 0) {
            setErr(out, "invalid_argument", "overwrite must be 1, 0, true or false");
            return;
        }
        // Default overwrite for extract is false (parseBoolFlag returns 2 when empty).
        boolean overwrite = (overwriteFlag == 1);
        String password = argStr(args, "password", "");
        if (password.length() > 0 && encodeUtf8(password).length > 1024) {
            setErr(out, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }

        long maxFiles = DEFAULT_MAX_FILES;
        String maxFilesRaw = argStr(args, "max_files", "").trim();
        if (maxFilesRaw.length() > 0) {
            try { maxFiles = Long.parseLong(maxFilesRaw); } catch (Throwable t) { maxFiles = -1L; }
            if (maxFiles < 0L) {
                setErr(out, "invalid_argument", "max_files must be a non-negative integer");
                return;
            }
        }
        long maxTotalBytes = DEFAULT_MAX_TOTAL_BYTES;
        String maxBytesRaw = argStr(args, "max_total_bytes", "").trim();
        if (maxBytesRaw.length() > 0) {
            try { maxTotalBytes = Long.parseLong(maxBytesRaw); } catch (Throwable t) { maxTotalBytes = -1L; }
            if (maxTotalBytes < 0L) {
                setErr(out, "invalid_argument", "max_total_bytes must be a non-negative integer");
                return;
            }
        }

        List allowedNorm = parseAllowedRootsNorm(args, out);
        if (allowedNorm == null) return;
        boolean restricted = !allowedNorm.isEmpty();

        File archiveFile = new File(archiveRaw).getAbsoluteFile();
        String archiveCanon;
        try {
            archiveCanon = canonicalizeAllowMissing(archiveFile);
        } catch (Throwable t) {
            setErr(out, "io_error", "cannot resolve archive path: " + describeError(t));
            return;
        }
        if (restricted && !withinAny(normalizeForCompare(archiveCanon), allowedNorm)) {
            setErr(out, "permission_denied", "archive path outside allowed_roots: " + archiveRaw);
            return;
        }

        File outputFile = new File(outputRaw).getAbsoluteFile();
        String outputCanonFull;
        String outputEff;
        try {
            outputCanonFull = canonicalizeAllowMissing(outputFile);
            outputEff = effectiveOutputPath(outputFile);
        } catch (Throwable t) {
            setErr(out, "io_error", "cannot resolve output path: " + describeError(t));
            return;
        }
        if (restricted && (!withinAny(normalizeForCompare(outputCanonFull), allowedNorm)
                || !withinAny(normalizeForCompare(outputEff), allowedNorm))) {
            setErr(out, "permission_denied", "output path outside allowed_roots: " + outputRaw);
            return;
        }

        if (isSymlinkExact(outputFile)) {
            setErr(out, "unsafe_archive_entry", "refusing to extract into symlink output path: " + outputFile.getPath());
            return;
        }
        if (existsNoFollow(outputFile) && !outputFile.isDirectory()) {
            setErr(out, "not_a_directory", "output path exists and is not a directory: " + outputFile.getPath());
            return;
        }

        Object[] parsed = parseZipArchive(new File(archiveCanon), out, password, false);
        if (parsed == null) return;
        List entries = (List) parsed[0];
        Object[] summary = validateZipEntries(entries);
        long[] counts = (long[]) summary[0];
        String firstViolation = (String) summary[1];
        if (counts[4] > 0L) {
            setErr(out, "unsafe_archive_entry", firstViolation);
            return;
        }
        if (counts[0] + counts[2] > maxFiles) {
            setErr(out, "payload_too_large", "archive exceeds max_files limit (" + maxFiles + ")");
            return;
        }
        if (counts[3] > maxTotalBytes) {
            setErr(out, "payload_too_large", "archive exceeds max_total_bytes limit (" + maxTotalBytes + ")");
            return;
        }

        // Pre-flight checks on existing destination directory (zero writes before all checks pass)
        File outputBase = new File(outputCanonFull);
        String outputBaseNorm = normalizeForCompare(outputCanonFull);
        Map dirListingCache = new HashMap();
        for (int i = 0; i < entries.size(); i++) {
            Object[] ent = (Object[]) entries.get(i);
            String[] segs = (String[]) ent[E_SEGMENTS];
            String entType = (String) ent[E_TYPE];
            String entName = (String) ent[E_NAME];
            File target = buildChildFile(outputBase, segs);
            String targetNorm = normalizeForCompare(target.getPath());
            if (!withinOrEqual(targetNorm, outputBaseNorm) || (restricted && !withinAny(targetNorm, allowedNorm))) {
                setErr(out, "permission_denied", "extracted path outside allowed boundary: " + entName);
                return;
            }
            File cur = outputBase;
            for (int s = 0; s < segs.length; s++) {
                String seg = segs[s];
                File next = new File(cur, seg);
                if (cur.isDirectory()) {
                    Map lmap = getLowerDirMap(cur, dirListingCache);
                    String existing = (String) lmap.get(seg.toLowerCase(Locale.ENGLISH));
                    if (existing != null && !existing.equals(seg)) {
                        setErr(out, "unsafe_archive_entry", "case_conflict: destination already has " + existing + " conflicting with " + entName);
                        return;
                    }
                }
                boolean nextExists = existsNoFollow(next);
                boolean nextIsLink = isSymlinkExact(next);
                boolean isLast = (s == segs.length - 1);
                if (!isLast) {
                    if (nextExists || nextIsLink) {
                        if (nextIsLink) {
                            setErr(out, "unsafe_archive_entry", "symlink_escape: existing symlink ancestor at " + next.getPath());
                            return;
                        }
                        if (!next.isDirectory()) {
                            setErr(out, "not_a_directory", "existing non-directory ancestor at " + next.getPath());
                            return;
                        }
                    }
                } else if (nextExists || nextIsLink) {
                    if ("dir".equals(entType)) {
                        if (nextIsLink) {
                            setErr(out, "unsafe_archive_entry", "symlink_escape: existing symlink at directory target " + next.getPath());
                            return;
                        }
                        if (!next.isDirectory()) {
                            setErr(out, "not_a_directory", "existing file blocks directory extraction: " + next.getPath());
                            return;
                        }
                    } else {
                        if (!overwrite) {
                            setErr(out, "already_exists", "destination already exists: " + next.getPath());
                            return;
                        }
                        if (next.isDirectory() && !nextIsLink) {
                            setErr(out, "not_a_file", "cannot overwrite existing directory with file: " + next.getPath());
                            return;
                        }
                    }
                }
                cur = next;
            }
        }

        // Phase 2: perform extraction
        if (!outputBase.isDirectory()) {
            if (!outputBase.mkdirs() && !outputBase.isDirectory()) {
                setErr(out, "io_error", "cannot create output directory: " + outputBase.getPath());
                return;
            }
        }
        String outputRealStr;
        try {
            outputRealStr = canonicalizeAllowMissing(outputBase);
        } catch (Throwable t) {
            setErr(out, "io_error", "cannot resolve output directory: " + describeError(t));
            return;
        }
        if (restricted && !withinAny(normalizeForCompare(outputRealStr), allowedNorm)) {
            setErr(out, "permission_denied", "resolved output directory outside allowed_roots");
            return;
        }
        File outputReal = new File(outputRealStr);

        RandomAccessFile raf = null;
        long filesExtracted = 0L;
        long dirsExtracted = 0L;
        long symlinksExtracted = 0L;
        long bytesExtracted = 0L;
        try {
            raf = new RandomAccessFile(new File(archiveCanon), "r");
            for (int i = 0; i < entries.size(); i++) {
                Object[] ent = (Object[]) entries.get(i);
                String entType = (String) ent[E_TYPE];
                if ("symlink".equals(entType)) continue;
                String[] segs = (String[]) ent[E_SEGMENTS];
                File target = buildChildFile(outputReal, segs);
                if ("dir".equals(entType)) {
                    if (!target.isDirectory() && !target.mkdirs() && !target.isDirectory()) {
                        setErr(out, "io_error", "failed to create directory: " + target.getPath());
                        return;
                    }
                    dirsExtracted++;
                    continue;
                }
                File parent = target.getParentFile();
                if (parent != null && !parent.isDirectory() && !parent.mkdirs() && !parent.isDirectory()) {
                    setErr(out, "io_error", "failed to create parent directory: " + parent.getPath());
                    return;
                }
                if (isSymlinkExact(target)) {
                    deleteExact(target);
                }
                long remaining = maxTotalBytes - bytesExtracted;
                long written = extractFileEntry(raf, ent, target, remaining, out, password);
                if (written < 0L) return;
                int mode = ((Integer) ent[E_MODE]).intValue();
                if (mode >= 0 && File.separatorChar == '/') {
                    applyUnixModeQuietly(target, mode & 0777);
                }
                filesExtracted++;
                bytesExtracted += written;
            }
            raf.close();
            raf = null;

            for (int i = 0; i < entries.size(); i++) {
                Object[] ent = (Object[]) entries.get(i);
                if (!"symlink".equals(ent[E_TYPE])) continue;
                String[] segs = (String[]) ent[E_SEGMENTS];
                File target = buildChildFile(outputReal, segs);
                File parent = target.getParentFile();
                if (parent != null && !parent.isDirectory() && !parent.mkdirs() && !parent.isDirectory()) {
                    setErr(out, "io_error", "failed to create parent directory for symlink: " + parent.getPath());
                    return;
                }
                if (existsNoFollow(target) || isSymlinkExact(target)) {
                    deleteExact(target);
                }
                if (!createSymlinkExact(target, (String) ent[E_SYMLINK_TARGET])) {
                    setErr(out, "io_error", "failed to create symlink: " + target.getPath());
                    return;
                }
                symlinksExtracted++;
            }
        } catch (Throwable t) {
            setErr(out, "io_error", "extraction failed: " + describeError(t));
            return;
        } finally {
            if (raf != null) { try { raf.close(); } catch (Throwable ignored) {} }
        }

        long duration = System.currentTimeMillis() - startMs;
        if (duration < 0L) duration = 0L;
        out.put("ok", "1");
        out.put("archive", archiveCanon);
        out.put("output", outputRealStr);
        out.put("format", "zip");
        out.put("files", String.valueOf(filesExtracted));
        out.put("directories", String.valueOf(dirsExtracted));
        out.put("symlinks", String.valueOf(symlinksExtracted));
        out.put("bytes_extracted", String.valueOf(bytesExtracted));
        out.put("duration_ms", String.valueOf(duration));
    }

    private static List parseAllowedRootsNorm(Map args, Map out) {
        List allowedRaw = parseLines(argStr(args, "allowed_roots", ""));
        List allowedNorm = new ArrayList();
        for (int i = 0; i < allowedRaw.size(); i++) {
            File rf = new File((String) allowedRaw.get(i)).getAbsoluteFile();
            try {
                allowedNorm.add(normalizeForCompare(canonicalizeAllowMissing(rf)));
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "cannot resolve allowed_roots entry: " + describeError(t));
                return null;
            }
        }
        return allowedNorm;
    }

    private static Object[] parseZipArchive(File archiveFile, Map out, String password, boolean forList) {
        if (!archiveFile.exists()) {
            setErr(out, "path_not_found", "archive not found: " + archiveFile.getPath());
            return null;
        }
        if (!archiveFile.isFile()) {
            setErr(out, "invalid_argument", "archive path is not a regular file: " + archiveFile.getPath());
            return null;
        }
        long fileSize = archiveFile.length();
        if (fileSize < 22L) {
            setErr(out, "corrupt_archive", "archive is too small to be a valid ZIP file");
            return null;
        }
        RandomAccessFile raf = null;
        try {
            raf = new RandomAccessFile(archiveFile, "r");
            int tailLen = (int) Math.min(fileSize, 65557L);
            long tailStart = fileSize - tailLen;
            byte[] tailBuf = new byte[tailLen];
            raf.seek(tailStart);
            raf.readFully(tailBuf);

            int eocdInTail = -1;
            for (int i = tailLen - 22; i >= 0; i--) {
                if (readU32LE(tailBuf, i) == 0x06054B50L) {
                    int commentLen = readU16LE(tailBuf, i + 20);
                    if (i + 22 + commentLen == tailLen) {
                        eocdInTail = i;
                        break;
                    }
                }
            }
            if (eocdInTail < 0) {
                setErr(out, "corrupt_archive", "ZIP end of central directory signature not found");
                return null;
            }
            long eocdPos = tailStart + eocdInTail;
            int diskNum = readU16LE(tailBuf, eocdInTail + 4);
            int cdDisk = readU16LE(tailBuf, eocdInTail + 6);
            int diskEntries = readU16LE(tailBuf, eocdInTail + 8);
            int totalEntries = readU16LE(tailBuf, eocdInTail + 10);
            long cdSize = readU32LE(tailBuf, eocdInTail + 12);
            long cdOffset = readU32LE(tailBuf, eocdInTail + 16);

            if (diskNum != 0 || cdDisk != 0 || diskEntries != totalEntries) {
                setErr(out, "unsupported_format", "multi-disk ZIP archives are not supported");
                return null;
            }
            if (totalEntries == 0xFFFF || cdSize == 0xFFFFFFFFL || cdOffset == 0xFFFFFFFFL) {
                setErr(out, "unsupported_format", "ZIP64 archives are not supported");
                return null;
            }
            if (cdOffset + cdSize > eocdPos || cdSize > Integer.MAX_VALUE) {
                setErr(out, "corrupt_archive", "central directory extends beyond archive bounds");
                return null;
            }

            byte[] cdBuf = new byte[(int) cdSize];
            if (cdSize > 0L) {
                raf.seek(cdOffset);
                raf.readFully(cdBuf);
            }

            List entries = new ArrayList(totalEntries);
            int pos = 0;
            byte[] lfhBuf = new byte[30];
            for (int idx = 0; idx < totalEntries; idx++) {
                if (pos + 46 > cdBuf.length) {
                    setErr(out, "corrupt_archive", "truncated central directory header at entry " + idx);
                    return null;
                }
                if (readU32LE(cdBuf, pos) != 0x02014B50L) {
                    setErr(out, "corrupt_archive", "invalid central directory signature at entry " + idx);
                    return null;
                }
                int flags = readU16LE(cdBuf, pos + 8);
                int method = readU16LE(cdBuf, pos + 10);
                int dosTime = readU16LE(cdBuf, pos + 12);
                int dosDate = readU16LE(cdBuf, pos + 14);
                long crc32 = readU32LE(cdBuf, pos + 16);
                long compSize = readU32LE(cdBuf, pos + 20);
                long uncompSize = readU32LE(cdBuf, pos + 24);
                int nameLen = readU16LE(cdBuf, pos + 28);
                int extraLen = readU16LE(cdBuf, pos + 30);
                int commentLen = readU16LE(cdBuf, pos + 32);
                long extAttr = readU32LE(cdBuf, pos + 38);
                long localOffset = readU32LE(cdBuf, pos + 42);

                if (pos + 46 + nameLen + extraLen + commentLen > cdBuf.length) {
                    setErr(out, "corrupt_archive", "central directory entry extends past directory end");
                    return null;
                }
                if (method != 0 && method != 8) {
                    setErr(out, "unsupported_format", "unsupported compression method: " + method);
                    return null;
                }
                if (localOffset + 30L > fileSize) {
                    setErr(out, "corrupt_archive", "local file header out of archive bounds");
                    return null;
                }
                raf.seek(localOffset);
                raf.readFully(lfhBuf);
                if (readU32LE(lfhBuf, 0) != 0x04034B50L) {
                    setErr(out, "corrupt_archive", "invalid local file header signature");
                    return null;
                }
                int lhNameLen = readU16LE(lfhBuf, 26);
                int lhExtraLen = readU16LE(lfhBuf, 28);
                long dataOffset = localOffset + 30L + lhNameLen + lhExtraLen;
                if (dataOffset + compSize > fileSize) {
                    setErr(out, "corrupt_archive", "entry payload extends past archive end");
                    return null;
                }

                byte[] nameBytes = new byte[nameLen];
                System.arraycopy(cdBuf, pos + 46, nameBytes, 0, nameLen);
                boolean validUtf8 = isValidUtf8(nameBytes);
                String name = decodeUtf8(nameBytes);
                int unixMode = (int) ((extAttr >>> 16) & 0xFFFFL);
                boolean isSym = ((unixMode & 0xF000) == 0xA000);
                boolean isDir = !isSym && (
                    name.endsWith("/") ||
                    name.endsWith("\\") ||
                    ((unixMode & 0xF000) == 0x4000) ||
                    (unixMode == 0 && ((extAttr & 0x10L) != 0L) && uncompSize == 0L)
                );
                String type = isSym ? "symlink" : (isDir ? "dir" : "file");
                int mode = unixMode != 0 ? (unixMode & 0x0FFF) : -1;

                Object[] ent = new Object[18];
                ent[E_NAME] = name;
                ent[E_NAME_BYTES] = nameBytes;
                ent[E_VALID_UTF8] = Boolean.valueOf(validUtf8);
                ent[E_TYPE] = type;
                ent[E_UNCOMP] = Long.valueOf(uncompSize);
                ent[E_COMP] = Long.valueOf(compSize);
                ent[E_MTIME] = Long.valueOf(dosToUnixSec(dosTime, dosDate));
                ent[E_CRC32] = Long.valueOf(crc32);
                ent[E_METHOD] = Integer.valueOf(method);
                ent[E_MODE] = Integer.valueOf(mode);
                ent[E_DATA_OFFSET] = Long.valueOf(dataOffset);
                ent[E_SYMLINK_TARGET] = "";
                ent[E_REL_PATH] = "";
                ent[E_SEGMENTS] = new String[0];
                ent[E_UNSAFE_REASON] = "";
                ent[E_ENCRYPTED] = Boolean.valueOf((flags & 0x01) != 0);
                ent[E_FLAGS] = Integer.valueOf(flags);
                ent[E_DOS_TIME] = Integer.valueOf(dosTime);

                if (isSym) {
                    if (uncompSize > (long) MAX_SYMLINK_TARGET_BYTES) {
                        ent[E_UNSAFE_REASON] = "symlink_escape: symlink target exceeds maximum length";
                    } else if (forList && ((Boolean) ent[E_ENCRYPTED]).booleanValue()
                            && (password == null || password.length() == 0)) {
                        ent[E_UNSAFE_REASON] = "encrypted_symlink: password required to inspect symlink target";
                    } else {
                        ByteArrayOutputStream baos = new ByteArrayOutputStream();
                        long r = streamDecompressEntry(raf, ent, baos, MAX_SYMLINK_TARGET_BYTES, out, password);
                        if (r < 0L) return null;
                        byte[] tgtBytes = baos.toByteArray();
                        if (!isValidUtf8(tgtBytes)) {
                            ent[E_UNSAFE_REASON] = "control_char: invalid UTF-8 in symlink target";
                        } else {
                            ent[E_SYMLINK_TARGET] = decodeUtf8(tgtBytes);
                        }
                    }
                }

                entries.add(ent);
                pos += 46 + nameLen + extraLen + commentLen;
            }
            return new Object[]{entries, Long.valueOf(fileSize)};
        } catch (SecurityException se) {
            setErr(out, "permission_denied", "archive not readable: " + describeError(se));
            return null;
        } catch (Throwable t) {
            String msg = t.getMessage() != null ? t.getMessage().toLowerCase(Locale.ENGLISH) : "";
            if (msg.indexOf("permission") >= 0 || msg.indexOf("denied") >= 0) {
                setErr(out, "permission_denied", "archive not readable: " + describeError(t));
            } else {
                setErr(out, "corrupt_archive", "failed reading ZIP archive: " + describeError(t));
            }
            return null;
        } finally {
            if (raf != null) { try { raf.close(); } catch (Throwable ignored) {} }
        }
    }

    private static Object[] validateZipEntries(List entries) {
        Map lowerExact = new HashMap();
        Map lowerType = new HashMap();
        Map symlinkRelByLower = new HashMap();
        Map symlinkTargetByExact = new HashMap();
        boolean isWin = (File.separatorChar == '\\');

        for (int i = 0; i < entries.size(); i++) {
            Object[] ent = (Object[]) entries.get(i);
            if (((String) ent[E_UNSAFE_REASON]).length() > 0) continue;
            String name = (String) ent[E_NAME];
            if (!((Boolean) ent[E_VALID_UTF8]).booleanValue()) {
                ent[E_UNSAFE_REASON] = "control_char: invalid UTF-8 in entry name";
                continue;
            }
            if (hasControlChars(name)) {
                ent[E_UNSAFE_REASON] = "control_char: entry name contains control character";
                continue;
            }
            if (isAbsoluteZipPath(name)) {
                ent[E_UNSAFE_REASON] = "absolute_path: entry path must be relative";
                continue;
            }
            String unified = name.replace('\\', '/');
            String trimmed = unified.endsWith("/") ? unified.substring(0, unified.length() - 1) : unified;
            if (trimmed.length() == 0) {
                ent[E_UNSAFE_REASON] = "path_traversal: empty entry path";
                continue;
            }
            String[] segs = splitRawSlash(trimmed);
            String segErr = "";
            for (int s = 0; s < segs.length; s++) {
                String seg = segs[s];
                if (seg.length() == 0 || ".".equals(seg) || "..".equals(seg)) {
                    segErr = "path_traversal: entry contains traversal or empty segment";
                    break;
                }
                if (isWin && hasInvalidWinChars(seg)) {
                    segErr = "control_char: entry contains invalid Windows filename character";
                    break;
                }
            }
            if (segErr.length() > 0) {
                ent[E_UNSAFE_REASON] = segErr;
                continue;
            }
            String relPath = joinSlash(segs, segs.length);
            ent[E_REL_PATH] = relPath;
            ent[E_SEGMENTS] = segs;

            String prefix = "";
            String parentErr = "";
            for (int s = 0; s < segs.length - 1; s++) {
                prefix = prefix.length() == 0 ? segs[s] : (prefix + "/" + segs[s]);
                String lp = prefix.toLowerCase(Locale.ENGLISH);
                if (lowerExact.containsKey(lp)) {
                    String prevType = (String) lowerType.get(lp);
                    String prevExact = (String) lowerExact.get(lp);
                    if (!"dir".equals(prevType)) {
                        parentErr = "case_conflict: parent directory collides with " + prevType + " " + prevExact;
                        break;
                    }
                    if (!prevExact.equals(prefix)) {
                        parentErr = "case_conflict: case-insensitive directory collision between " + prevExact + " and " + prefix;
                        break;
                    }
                } else {
                    lowerExact.put(lp, prefix);
                    lowerType.put(lp, "dir");
                }
            }
            if (parentErr.length() > 0) {
                ent[E_UNSAFE_REASON] = parentErr;
                continue;
            }

            String lowRel = relPath.toLowerCase(Locale.ENGLISH);
            String curType = (String) ent[E_TYPE];
            if (lowerExact.containsKey(lowRel)) {
                String prevExact = (String) lowerExact.get(lowRel);
                String prevType = (String) lowerType.get(lowRel);
                if ("dir".equals(curType) && "dir".equals(prevType)) {
                    if (!prevExact.equals(relPath)) {
                        ent[E_UNSAFE_REASON] = "case_conflict: case-insensitive directory collision between " + prevExact + " and " + relPath;
                        continue;
                    }
                } else if (!prevType.equals(curType)) {
                    ent[E_UNSAFE_REASON] = "case_conflict: path type collision between " + prevExact + " (" + prevType + ") and " + relPath + " (" + curType + ")";
                    continue;
                } else if (!prevExact.equals(relPath)) {
                    ent[E_UNSAFE_REASON] = "case_conflict: case-insensitive filename collision between " + prevExact + " and " + relPath;
                    continue;
                } else {
                    ent[E_UNSAFE_REASON] = "case_conflict: duplicate archive entry " + relPath;
                    continue;
                }
            } else {
                lowerExact.put(lowRel, relPath);
                lowerType.put(lowRel, curType);
            }

            if ("symlink".equals(curType)) {
                String target = (String) ent[E_SYMLINK_TARGET];
                if (target.length() == 0) {
                    ent[E_UNSAFE_REASON] = "symlink_escape: empty symlink target";
                    continue;
                }
                if (hasControlChars(target)) {
                    ent[E_UNSAFE_REASON] = "control_char: symlink target contains control character";
                    continue;
                }
                if (isAbsoluteZipPath(target)) {
                    ent[E_UNSAFE_REASON] = "symlink_escape: absolute symlink target is forbidden";
                    continue;
                }
                if (resolveRelativeTarget(segs, segs.length - 1, target) == null) {
                    ent[E_UNSAFE_REASON] = "symlink_escape: symlink target escapes archive root";
                    continue;
                }
                symlinkRelByLower.put(lowRel, relPath);
                symlinkTargetByExact.put(relPath, target);
            }
        }

        for (int i = 0; i < entries.size(); i++) {
            Object[] ent = (Object[]) entries.get(i);
            String relPath = (String) ent[E_REL_PATH];
            if (((String) ent[E_UNSAFE_REASON]).length() > 0 || relPath.length() == 0) continue;
            String[] segs = (String[]) ent[E_SEGMENTS];
            String prefix = "";
            for (int s = 0; s < segs.length - 1; s++) {
                prefix = prefix.length() == 0 ? segs[s] : (prefix + "/" + segs[s]);
                if (symlinkRelByLower.containsKey(prefix.toLowerCase(Locale.ENGLISH))) {
                    ent[E_UNSAFE_REASON] = "symlink_escape: entry traverses archive symlink ancestor " + prefix;
                    break;
                }
            }
            if (((String) ent[E_UNSAFE_REASON]).length() > 0) continue;

            if ("symlink".equals(ent[E_TYPE])) {
                String curPath = relPath;
                Set visited = new HashSet();
                visited.add(curPath.toLowerCase(Locale.ENGLISH));
                int hops = 0;
                while (hops < 32) {
                    String tgt = (String) symlinkTargetByExact.get(curPath);
                    if (tgt == null) break;
                    String[] curSegs = splitRawSlash(curPath);
                    String resolvedRel = resolveRelativeTarget(curSegs, curSegs.length - 1, tgt);
                    if (resolvedRel == null) {
                        ent[E_UNSAFE_REASON] = "symlink_escape: symlink chain escapes archive root";
                        break;
                    }
                    String resolvedLow = resolvedRel.toLowerCase(Locale.ENGLISH);
                    if (symlinkRelByLower.containsKey(resolvedLow)) {
                        if (visited.contains(resolvedLow)) {
                            ent[E_UNSAFE_REASON] = "symlink_escape: symlink target loop detected";
                            break;
                        }
                        visited.add(resolvedLow);
                        curPath = (String) symlinkRelByLower.get(resolvedLow);
                        hops++;
                    } else {
                        break;
                    }
                }
                if (((String) ent[E_UNSAFE_REASON]).length() == 0 && hops >= 32) {
                    ent[E_UNSAFE_REASON] = "symlink_escape: symlink chain exceeds maximum depth";
                }
            }
        }

        long[] counts = new long[5]; // files, dirs, symlinks, totalUncomp, violations
        String firstViolation = "";
        for (int i = 0; i < entries.size(); i++) {
            Object[] ent = (Object[]) entries.get(i);
            String t = (String) ent[E_TYPE];
            if ("dir".equals(t)) counts[1]++;
            else if ("symlink".equals(t)) counts[2]++;
            else counts[0]++;
            counts[3] += ((Long) ent[E_UNCOMP]).longValue();
            String reason = (String) ent[E_UNSAFE_REASON];
            if (reason.length() > 0) {
                counts[4]++;
                if (firstViolation.length() == 0) {
                    firstViolation = ((String) ent[E_NAME]) + ": " + reason;
                }
            }
        }
        return new Object[]{counts, firstViolation};
    }

    private static long extractFileEntry(RandomAccessFile raf, Object[] ent, File target, long maxBytes, Map out, String password) throws IOException {
        FileOutputStream fos = null;
        boolean ok = false;
        try {
            fos = new FileOutputStream(target, false);
            long written = streamDecompressEntry(raf, ent, fos, maxBytes, out, password);
            if (written < 0L) return -1L;
            fos.flush();
            fos.close();
            fos = null;
            ok = true;
            return written;
        } finally {
            if (fos != null) closeQuietly(fos);
            if (!ok) { try { target.delete(); } catch (Throwable ignored) {} }
        }
    }

    private static long streamDecompressEntry(RandomAccessFile raf, Object[] ent, OutputStream dst, long maxBytes, Map out, String password) throws IOException {
        long compSize = ((Long) ent[E_COMP]).longValue();
        long uncompSize = ((Long) ent[E_UNCOMP]).longValue();
        long expectedCrc = ((Long) ent[E_CRC32]).longValue();
        int method = ((Integer) ent[E_METHOD]).intValue();
        long dataOffset = ((Long) ent[E_DATA_OFFSET]).longValue();
        String name = (String) ent[E_NAME];
        boolean encrypted = ((Boolean) ent[E_ENCRYPTED]).booleanValue();
        if (encrypted) {
            return streamDecryptEntry(raf, ent, dst, maxBytes, out, password);
        }

        if (uncompSize > maxBytes) {
            setErr(out, "payload_too_large", "entry exceeds max_total_bytes limit: " + name);
            return -1L;
        }
        CRC32 crc = new CRC32();
        long totalOut = 0L;
        raf.seek(dataOffset);

        if (method == 0) {
            if (compSize != uncompSize) {
                setErr(out, "corrupt_archive", "stored entry size mismatch: " + name);
                return -1L;
            }
            byte[] buf = new byte[COPY_BUFFER];
            long rem = compSize;
            while (rem > 0L) {
                int toRead = (int) Math.min((long) buf.length, rem);
                int n = raf.read(buf, 0, toRead);
                if (n <= 0) {
                    setErr(out, "corrupt_archive", "truncated stored entry: " + name);
                    return -1L;
                }
                totalOut += n;
                if (totalOut > maxBytes) {
                    setErr(out, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                    return -1L;
                }
                crc.update(buf, 0, n);
                dst.write(buf, 0, n);
                rem -= n;
            }
        } else if (method == 8) {
            Inflater inflater = new Inflater(true);
            try {
                byte[] inBuf = new byte[COPY_BUFFER];
                byte[] outBuf = new byte[COPY_BUFFER];
                long rem = compSize;
                while (!inflater.finished()) {
                    if (inflater.needsInput()) {
                        if (rem <= 0L) break;
                        int toRead = (int) Math.min((long) inBuf.length, rem);
                        int n = raf.read(inBuf, 0, toRead);
                        if (n <= 0) {
                            setErr(out, "corrupt_archive", "truncated deflated entry: " + name);
                            return -1L;
                        }
                        rem -= n;
                        inflater.setInput(inBuf, 0, n);
                    }
                    int inflated;
                    try {
                        inflated = inflater.inflate(outBuf);
                    } catch (Throwable dt) {
                        setErr(out, "corrupt_archive", "failed to inflate entry " + name + ": " + describeError(dt));
                        return -1L;
                    }
                    if (inflated > 0) {
                        totalOut += inflated;
                        if (totalOut > maxBytes) {
                            setErr(out, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                            return -1L;
                        }
                        crc.update(outBuf, 0, inflated);
                        dst.write(outBuf, 0, inflated);
                    } else if (inflater.needsDictionary()) {
                        setErr(out, "corrupt_archive", "deflate entry requires preset dictionary: " + name);
                        return -1L;
                    } else if (inflater.needsInput() && rem <= 0L) {
                        break;
                    }
                }
                if (totalOut != uncompSize) {
                    setErr(out, "corrupt_archive", "inflated size mismatch for " + name);
                    return -1L;
                }
            } finally {
                inflater.end();
            }
        } else {
            setErr(out, "unsupported_format", "unsupported compression method: " + method);
            return -1L;
        }

        if ((crc.getValue() & 0xFFFFFFFFL) != (expectedCrc & 0xFFFFFFFFL)) {
            setErr(out, "corrupt_archive", "CRC-32 mismatch for " + name);
            return -1L;
        }
        return totalOut;
    }

    private static long streamDecryptEntry(RandomAccessFile raf, Object[] ent, OutputStream dst, long maxBytes, Map out, String password) throws IOException {
        long compSize = ((Long) ent[E_COMP]).longValue();
        long uncompSize = ((Long) ent[E_UNCOMP]).longValue();
        long expectedCrc = ((Long) ent[E_CRC32]).longValue();
        int method = ((Integer) ent[E_METHOD]).intValue();
        long dataOffset = ((Long) ent[E_DATA_OFFSET]).longValue();
        int flags = ((Integer) ent[E_FLAGS]).intValue();
        int dosTime = ((Integer) ent[E_DOS_TIME]).intValue();
        String name = (String) ent[E_NAME];

        if (password == null || password.length() == 0) {
            setErr(out, "password_required", "archive entry is encrypted; provide password: " + name);
            return -1L;
        }
        if (compSize < 12L) {
            setErr(out, "corrupt_archive", "truncated ZipCrypto header: " + name);
            return -1L;
        }
        if (uncompSize > maxBytes) {
            setErr(out, "payload_too_large", "entry exceeds max_total_bytes limit: " + name);
            return -1L;
        }
        raf.seek(dataOffset);
        byte[] encHdr = new byte[12];
        raf.readFully(encHdr);
        long[] crypto = zipCryptoInit(encodeUtf8(password));
        zipCryptoDecryptInPlace(crypto, encHdr, 0, 12);
        int checkByte = encHdr[11] & 0xFF;
        int expectedCheck = ((flags & 0x08) != 0)
                ? ((dosTime >>> 8) & 0xFF)
                : (int) (((expectedCrc & 0xFFFFFFFFL) >>> 24) & 0xFFL);
        if (checkByte != expectedCheck) {
            setErr(out, "invalid_password", "incorrect archive password for " + name);
            return -1L;
        }

        CRC32 crc = new CRC32();
        long totalOut = 0L;
        long rem = compSize - 12L;
        byte[] inBuf = new byte[STREAM_CHUNK];

        if (method == 0) {
            if (rem != uncompSize) {
                setErr(out, "corrupt_archive", "stored entry size mismatch: " + name);
                return -1L;
            }
            while (rem > 0L) {
                int toRead = (int) Math.min((long) inBuf.length, rem);
                int n = raf.read(inBuf, 0, toRead);
                if (n <= 0) {
                    setErr(out, "corrupt_archive", "truncated stored entry: " + name);
                    return -1L;
                }
                zipCryptoDecryptInPlace(crypto, inBuf, 0, n);
                totalOut += n;
                if (totalOut > maxBytes) {
                    setErr(out, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                    return -1L;
                }
                crc.update(inBuf, 0, n);
                dst.write(inBuf, 0, n);
                rem -= n;
            }
        } else if (method == 8) {
            Inflater inflater = new Inflater(true);
            try {
                byte[] outBuf = new byte[STREAM_CHUNK];
                while (!inflater.finished()) {
                    if (inflater.needsInput()) {
                        if (rem <= 0L) break;
                        int toRead = (int) Math.min((long) inBuf.length, rem);
                        int n = raf.read(inBuf, 0, toRead);
                        if (n <= 0) {
                            setErr(out, "corrupt_archive", "truncated deflated entry: " + name);
                            return -1L;
                        }
                        rem -= n;
                        zipCryptoDecryptInPlace(crypto, inBuf, 0, n);
                        inflater.setInput(inBuf, 0, n);
                    }
                    int inflated;
                    try {
                        inflated = inflater.inflate(outBuf);
                    } catch (Throwable dt) {
                        setErr(out, "corrupt_archive", "failed to inflate entry " + name + ": " + describeError(dt));
                        return -1L;
                    }
                    if (inflated > 0) {
                        totalOut += inflated;
                        if (totalOut > maxBytes) {
                            setErr(out, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                            return -1L;
                        }
                        crc.update(outBuf, 0, inflated);
                        dst.write(outBuf, 0, inflated);
                    } else if (inflater.needsDictionary()) {
                        setErr(out, "corrupt_archive", "deflate entry requires preset dictionary: " + name);
                        return -1L;
                    } else if (inflater.needsInput() && rem <= 0L) {
                        break;
                    }
                }
                if (totalOut != uncompSize) {
                    setErr(out, "corrupt_archive", "inflated size mismatch for " + name);
                    return -1L;
                }
            } finally {
                inflater.end();
            }
        } else {
            setErr(out, "unsupported_format", "unsupported compression method: " + method);
            return -1L;
        }

        if ((crc.getValue() & 0xFFFFFFFFL) != (expectedCrc & 0xFFFFFFFFL)) {
            setErr(out, "corrupt_archive", "CRC-32 mismatch for " + name);
            return -1L;
        }
        return totalOut;
    }

    private static int readU16LE(byte[] b, int off) {
        return (b[off] & 0xFF) | ((b[off + 1] & 0xFF) << 8);
    }

    private static long readU32LE(byte[] b, int off) {
        return ((long) (b[off] & 0xFF))
                | (((long) (b[off + 1] & 0xFF)) << 8)
                | (((long) (b[off + 2] & 0xFF)) << 16)
                | (((long) (b[off + 3] & 0xFF)) << 24);
    }

    private static long dosToUnixSec(int dosTime, int dosDate) {
        int year = ((dosDate >>> 9) & 0x7F) + 1980;
        int month = (dosDate >>> 5) & 0x0F;
        int day = dosDate & 0x1F;
        int hour = (dosTime >>> 11) & 0x1F;
        int minute = (dosTime >>> 5) & 0x3F;
        int second = (dosTime & 0x1F) * 2;
        if (month < 1 || month > 12 || day < 1 || day > 31) return 0L;
        Calendar cal = Calendar.getInstance(TimeZone.getTimeZone("UTC"));
        cal.set(Calendar.YEAR, year);
        cal.set(Calendar.MONTH, month - 1);
        cal.set(Calendar.DAY_OF_MONTH, day);
        cal.set(Calendar.HOUR_OF_DAY, hour);
        cal.set(Calendar.MINUTE, minute);
        cal.set(Calendar.SECOND, second);
        cal.set(Calendar.MILLISECOND, 0);
        long s = cal.getTimeInMillis() / 1000L;
        return s > 0L ? s : 0L;
    }

    private static boolean isValidUtf8(byte[] buf) {
        int i = 0;
        int len = buf.length;
        while (i < len) {
            int b0 = buf[i] & 0xFF;
            if (b0 <= 0x7F) { i++; continue; }
            if (b0 >= 0xC2 && b0 <= 0xDF) {
                if (i + 1 >= len || (buf[i + 1] & 0xC0) != 0x80) return false;
                i += 2;
                continue;
            }
            if (b0 >= 0xE0 && b0 <= 0xEF) {
                if (i + 2 >= len) return false;
                int b1 = buf[i + 1] & 0xFF;
                int b2 = buf[i + 2] & 0xFF;
                if ((b1 & 0xC0) != 0x80 || (b2 & 0xC0) != 0x80) return false;
                if (b0 == 0xE0 && b1 < 0xA0) return false;
                if (b0 == 0xED && b1 >= 0xA0) return false;
                i += 3;
                continue;
            }
            if (b0 >= 0xF0 && b0 <= 0xF4) {
                if (i + 3 >= len) return false;
                int b1 = buf[i + 1] & 0xFF;
                int b2 = buf[i + 2] & 0xFF;
                int b3 = buf[i + 3] & 0xFF;
                if ((b1 & 0xC0) != 0x80 || (b2 & 0xC0) != 0x80 || (b3 & 0xC0) != 0x80) return false;
                if (b0 == 0xF0 && b1 < 0x90) return false;
                if (b0 == 0xF4 && b1 > 0x8F) return false;
                i += 4;
                continue;
            }
            return false;
        }
        return true;
    }

    private static String decodeUtf8(byte[] buf) {
        try { return new String(buf, "UTF-8"); } catch (Throwable t) { return new String(buf); }
    }

    private static boolean hasControlChars(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c == 0x7F || (c >= 0x80 && c <= 0x9F)) return true;
        }
        return false;
    }

    private static boolean hasInvalidWinChars(String s) {
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '<' || c == '>' || c == ':' || c == '"' || c == '|' || c == '?' || c == '*') return true;
        }
        return false;
    }

    private static boolean isAbsoluteZipPath(String p) {
        if (p == null || p.length() == 0) return false;
        char c0 = p.charAt(0);
        if (c0 == '/' || c0 == '\\') return true;
        if (p.length() >= 2 && ((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) && p.charAt(1) == ':') return true;
        return false;
    }

    private static String[] splitRawSlash(String s) {
        List parts = new ArrayList();
        int start = 0;
        for (int i = 0; i <= s.length(); i++) {
            if (i == s.length() || s.charAt(i) == '/') {
                parts.add(s.substring(start, i));
                start = i + 1;
            }
        }
        String[] arr = new String[parts.size()];
        for (int i = 0; i < parts.size(); i++) arr[i] = (String) parts.get(i);
        return arr;
    }

    private static String joinSlash(String[] segs, int count) {
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < count; i++) {
            if (i > 0) sb.append('/');
            sb.append(segs[i]);
        }
        return sb.toString();
    }

    private static String resolveRelativeTarget(String[] parentSegs, int parentLen, String target) {
        List stack = new ArrayList();
        for (int i = 0; i < parentLen; i++) stack.add(parentSegs[i]);
        String[] tSegs = splitRawSlash(target.replace('\\', '/'));
        for (int i = 0; i < tSegs.length; i++) {
            String part = tSegs[i];
            if (part.length() == 0 || ".".equals(part)) continue;
            if ("..".equals(part)) {
                if (stack.isEmpty()) return null;
                stack.remove(stack.size() - 1);
            } else {
                stack.add(part);
            }
        }
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < stack.size(); i++) {
            if (i > 0) sb.append('/');
            sb.append((String) stack.get(i));
        }
        return sb.toString();
    }

    private static File buildChildFile(File base, String[] segs) {
        File cur = base;
        for (int i = 0; i < segs.length; i++) cur = new File(cur, segs[i]);
        return cur;
    }

    private static Map getLowerDirMap(File dir, Map cache) {
        String key = dir.getPath();
        Map m = (Map) cache.get(key);
        if (m != null) return m;
        m = new HashMap();
        String[] names = dir.list();
        if (names != null) {
            for (int i = 0; i < names.length; i++) {
                m.put(names[i].toLowerCase(Locale.ENGLISH), names[i]);
            }
        }
        cache.put(key, m);
        return m;
    }

    private static boolean isSymlinkExact(File f) {
        if (HAS_NIO) {
            try {
                Object p = M_FILE_TO_PATH.invoke(f, new Object[0]);
                return Boolean.TRUE.equals(M_FILES_IS_SYMLINK.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        return isSymlink(f);
    }

    private static boolean existsNoFollow(File f) {
        if (HAS_NIO) {
            try {
                Object p = M_FILE_TO_PATH.invoke(f, new Object[0]);
                return Boolean.TRUE.equals(M_FILES_EXISTS.invoke(null, new Object[]{p, NOFOLLOW_OPTS}));
            } catch (Throwable ignored) {}
        }
        return f.exists() || isSymlink(f);
    }

    private static void deleteExact(File f) throws IOException {
        if (HAS_NIO) {
            try {
                Object p = M_FILE_TO_PATH.invoke(f, new Object[0]);
                M_FILES_DELETE.invoke(null, new Object[]{p});
                return;
            } catch (Throwable t) {
                throw new IOException("failed to delete " + f.getPath() + ": " + describeError(t));
            }
        }
        if (!f.delete()) throw new IOException("failed to delete " + f.getPath());
    }

    private static boolean createSymlinkExact(File linkFile, String targetStr) {
        if (!HAS_NIO) return false;
        try {
            Object lp = M_FILE_TO_PATH.invoke(linkFile, new Object[0]);
            Object tp = M_PATHS_GET.invoke(null, new Object[]{targetStr, new String[0]});
            M_FILES_CREATE_SYMLINK.invoke(null, new Object[]{lp, tp, EMPTY_FILE_ATTRS});
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private static void applyUnixModeQuietly(File f, int mode) {
        if (!HAS_NIO) return;
        try {
            Object p = M_FILE_TO_PATH.invoke(f, new Object[0]);
            M_FILES_SET_ATTR.invoke(null, new Object[]{p, "unix:mode", Integer.valueOf(mode), EMPTY_LINK_OPTS});
        } catch (Throwable ignored) {}
    }

    private static String hex8(long v) {
        String s = Long.toHexString(v & 0xFFFFFFFFL);
        StringBuffer sb = new StringBuffer(8);
        for (int i = s.length(); i < 8; i++) sb.append('0');
        sb.append(s);
        return sb.toString();
    }

    private static String jsonStr(String s) {
        if (s == null) return "\"\"";
        StringBuffer sb = new StringBuffer(s.length() + 4);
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
            } else {
                sb.append(c);
            }
        }
        return sb.append('"').toString();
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
        if (st[CTX_RAF] != null) {
            return addEncryptedDirectoryEntry(dir, entryName, st);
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
        if (st[CTX_RAF] != null) {
            return addEncryptedFileEntry(file, zipName, st);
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
