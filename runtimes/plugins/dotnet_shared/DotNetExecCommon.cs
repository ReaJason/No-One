using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;

internal static class DotNetExecCommon
{
    public const int MaxHungThreads = 8;

    private const int MaxSymlinkHops = 32;
    private const uint FileShareAll = 0x00000007u;
    private const uint OpenExisting = 3u;
    private const uint FileFlagBackupSemantics = 0x02000000u;
    private const uint FileAttributeReparsePoint = 0x00000400u;
    private const uint InvalidFileAttributes = 0xFFFFFFFFu;

    private static readonly object FallbackConsoleLock = new object();
#if !NET8_MODERN
    private static readonly object RngLock = new object();
    private static readonly RandomNumberGenerator StaticRng = RandomNumberGenerator.Create();
    private static readonly char[] HexChars = "0123456789abcdef".ToCharArray();
#endif

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr CreateFileW(
        string lpFileName,
        uint dwDesiredAccess,
        uint dwShareMode,
        IntPtr lpSecurityAttributes,
        uint dwCreationDisposition,
        uint dwFlagsAndAttributes,
        IntPtr hTemplateFile);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandleW(
        IntPtr hFile,
        StringBuilder lpszFilePath,
        uint cchFilePath,
        uint dwFlags);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFileAttributesW(string lpFileName);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr hObject);

    [DllImport("libc", EntryPoint = "realpath", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr PosixRealPath(string path, IntPtr resolvedPath);

    [DllImport("libc", EntryPoint = "readlink", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr PosixReadLink(string path, IntPtr buf, IntPtr bufsiz);

    public static bool HasControlChar(string s)
    {
        if (s == null) return false;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c <= 0x1F || c == 0x7F || (c >= 0x80 && c <= 0x9F)) return true;
        }
        return false;
    }

    public static bool HasAllowedRoots(string allowedRootsRaw)
    {
        return SplitAllowedRoots(allowedRootsRaw).Count > 0;
    }

    public static List<string> SplitAllowedRoots(string allowedRootsRaw)
    {
        List<string> roots = new List<string>();
        if (string.IsNullOrEmpty(allowedRootsRaw)) return roots;
        string[] parts = allowedRootsRaw.Split(new char[] { '\n', '\r', ';', ',' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < parts.Length; i++)
        {
            string r = parts[i].Trim();
            if (r.Length > 0 && !HasControlChar(r)) roots.Add(r);
        }
        return roots;
    }

    public static bool IsUncPath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        string s = p.Trim();
        return s.StartsWith("\\\\", StringComparison.Ordinal) || s.StartsWith("//", StringComparison.Ordinal);
    }

    public static bool IsExplicitAbsolutePath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        string s = p.Trim();
        if (s.Length == 0) return false;
        if (s.StartsWith("/", StringComparison.Ordinal) || s.StartsWith("\\\\", StringComparison.Ordinal)) return true;
        if (s.Length >= 3 && char.IsLetter(s[0]) && s[1] == ':' && (s[2] == '\\' || s[2] == '/')) return true;
        return false;
    }

    public static string TrimTrailingPathSep(string p)
    {
        if (string.IsNullOrEmpty(p)) return p;
        while (p.Length > 1 && (p.EndsWith("/", StringComparison.Ordinal) || p.EndsWith("\\", StringComparison.Ordinal)))
        {
            if (p.Length == 3 && char.IsLetter(p[0]) && p[1] == ':') break;
            if (p.Length == 2 && p[0] == '\\' && p[1] == '\\') break;
            p = p.Substring(0, p.Length - 1);
        }
        return p;
    }

    public static bool PathWithinRoot(string canonTarget, string canonRoot)
    {
        if (string.IsNullOrEmpty(canonTarget) || string.IsNullOrEmpty(canonRoot)) return false;
        string t = TrimTrailingPathSep(canonTarget);
        string r = TrimTrailingPathSep(canonRoot);
        StringComparison cmp = Path.DirectorySeparatorChar == '\\' ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        if (string.Equals(t, r, cmp)) return true;
        string prefix = (r.EndsWith("/", StringComparison.Ordinal) || r.EndsWith("\\", StringComparison.Ordinal))
            ? r : (r + Path.DirectorySeparatorChar);
        return t.StartsWith(prefix, cmp);
    }

    public static string CanonicalizeWithinAllowedRoots(string rawPath, string allowedRootsRaw)
    {
        if (string.IsNullOrEmpty(rawPath)) return null;
        string trimmed = rawPath.Trim();
        if (trimmed.Length == 0 || HasControlChar(trimmed)) return null;

        List<string> roots = SplitAllowedRoots(allowedRootsRaw);
        bool allowUnc = false;
        for (int i = 0; i < roots.Count; i++)
        {
            if (IsUncPath(roots[i]))
            {
                allowUnc = true;
                break;
            }
        }
        // Reject UNC/double-slash paths before touching the filesystem unless allowed_roots explicitly includes a UNC root.
        if (!allowUnc && IsUncPath(trimmed)) return null;
        if (roots.Count > 0 && !IsExplicitAbsolutePath(trimmed)) return null;

        string canonTarget = CanonicalizePath(trimmed);
        if (canonTarget == null) return null;
        if (!allowUnc && IsUncPath(canonTarget)) return null;
        if (roots.Count == 0) return canonTarget;

        for (int i = 0; i < roots.Count; i++)
        {
            string canonRoot = CanonicalizePath(roots[i]);
            if (canonRoot != null && PathWithinRoot(canonTarget, canonRoot)) return canonTarget;
        }
        return null;
    }

    public static string CanonicalizePath(string rawPath)
    {
        if (string.IsNullOrEmpty(rawPath)) return null;
        string trimmed = rawPath.Trim();
        if (trimmed.Length == 0 || HasControlChar(trimmed)) return null;

        string full;
        try { full = Path.GetFullPath(trimmed); }
        catch { return null; }

        string direct = TryCanonicalizeExisting(full);
        if (direct != null) return TrimTrailingPathSep(direct);
        if (IsDanglingReparseOrSymlink(full)) return null;

        List<string> tail = new List<string>();
        string cur = full;
        while (true)
        {
            string name = Path.GetFileName(cur);
            string parent = Path.GetDirectoryName(cur);
            if (string.IsNullOrEmpty(parent) || parent == cur)
            {
                return TrimTrailingPathSep(full);
            }
            if (!string.IsNullOrEmpty(name)) tail.Insert(0, name);
            cur = parent;
            string ancReal = TryCanonicalizeExisting(cur);
            if (ancReal != null)
            {
                string rebuilt = ancReal;
                for (int i = 0; i < tail.Count; i++) rebuilt = Path.Combine(rebuilt, tail[i]);
                try { return TrimTrailingPathSep(Path.GetFullPath(rebuilt)); }
                catch { return null; }
            }
            if (IsDanglingReparseOrSymlink(cur)) return null;
        }
    }

    private static string TryCanonicalizeExisting(string fullPath)
    {
        if (!File.Exists(fullPath) && !Directory.Exists(fullPath)) return null;
#if NET8_MODERN
        return ResolveModernPathWithAncestors(fullPath);
#else
        if (Path.DirectorySeparatorChar == '\\') return TryWin32FinalPath(fullPath);
        return TryPosixRealPath(fullPath);
#endif
    }

#if NET8_MODERN
    private static string ResolveModernPathWithAncestors(string fullPath)
    {
        try
        {
            StringComparison cmp = Path.DirectorySeparatorChar == '\\' ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
            string currentPath = Path.GetFullPath(fullPath);
            int hops = 0;
            while (true)
            {
                string root = Path.GetPathRoot(currentPath);
                if (string.IsNullOrEmpty(root)) return null;
                string rel = currentPath.Substring(root.Length);
                string[] segs = rel.Split(new char[] { Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar }, StringSplitOptions.RemoveEmptyEntries);
                string cur = root;
                bool restarted = false;

                for (int i = 0; i < segs.Length; i++)
                {
                    string next = Path.Combine(cur, segs[i]);
                    bool isDir = Directory.Exists(next);
                    bool isFile = !isDir && File.Exists(next);
                    if (!isDir && !isFile) return null;

                    FileSystemInfo info = isDir ? (FileSystemInfo)new DirectoryInfo(next) : new FileInfo(next);
                    bool isLink = false;
                    FileAttributes attrs;
                    try
                    {
                        attrs = info.Attributes;
                    }
                    catch
                    {
                        return null;
                    }
                    if (attrs == (FileAttributes)(-1)) return null;
                    if ((attrs & FileAttributes.ReparsePoint) != 0)
                    {
                        isLink = true;
                    }
                    else
                    {
                        string linkTarget;
                        try { linkTarget = info.LinkTarget; }
                        catch { return null; }
                        if (!string.IsNullOrEmpty(linkTarget)) isLink = true;
                    }

                    if (isLink)
                    {
                        FileSystemInfo resolved;
                        try
                        {
                            resolved = info.ResolveLinkTarget(true);
                        }
                        catch
                        {
                            return null;
                        }
                        if (resolved == null) return null;

                        string resolvedFull;
                        try { resolvedFull = Path.GetFullPath(resolved.FullName); }
                        catch { return null; }

                        string nextFull;
                        try { nextFull = Path.GetFullPath(next); }
                        catch { return null; }

                        if (!string.Equals(TrimTrailingPathSep(resolvedFull), TrimTrailingPathSep(nextFull), cmp))
                        {
                            hops++;
                            if (hops > MaxSymlinkHops) return null;
                            string rebuilt = resolvedFull;
                            for (int k = i + 1; k < segs.Length; k++)
                            {
                                rebuilt = Path.Combine(rebuilt, segs[k]);
                            }
                            try { currentPath = Path.GetFullPath(rebuilt); }
                            catch { return null; }
                            restarted = true;
                            break;
                        }
                        cur = resolvedFull;
                    }
                    else
                    {
                        cur = next;
                    }
                }

                if (!restarted)
                {
                    return Path.GetFullPath(cur);
                }
            }
        }
        catch
        {
            return null;
        }
    }
#endif

    private static string TryWin32FinalPath(string path)
    {
        IntPtr handle = CreateFileW(path, 0u, FileShareAll, IntPtr.Zero, OpenExisting, FileFlagBackupSemantics, IntPtr.Zero);
        if (handle == IntPtr.Zero || handle == new IntPtr(-1)) return null;
        try
        {
            StringBuilder sb = new StringBuilder(1024);
            uint n = GetFinalPathNameByHandleW(handle, sb, (uint)sb.Capacity, 0u);
            if (n == 0u) return null;
            if (n >= sb.Capacity)
            {
                sb = new StringBuilder((int)n + 1);
                n = GetFinalPathNameByHandleW(handle, sb, (uint)sb.Capacity, 0u);
                if (n == 0u) return null;
            }
            string finalPath = sb.ToString();
            if (finalPath.StartsWith("\\\\?\\UNC\\", StringComparison.OrdinalIgnoreCase))
            {
                return "\\\\" + finalPath.Substring(8);
            }
            if (finalPath.StartsWith("\\\\?\\", StringComparison.OrdinalIgnoreCase))
            {
                return finalPath.Substring(4);
            }
            return finalPath;
        }
        finally
        {
            CloseHandle(handle);
        }
    }

    private static string TryPosixRealPath(string path)
    {
        IntPtr buf = Marshal.AllocHGlobal(8192);
        try
        {
            IntPtr res = PosixRealPath(path, buf);
            if (res == IntPtr.Zero) return null;
            return Marshal.PtrToStringAnsi(res);
        }
        finally
        {
            Marshal.FreeHGlobal(buf);
        }
    }

    private static bool IsDanglingReparseOrSymlink(string path)
    {
        try
        {
#if NET8_MODERN
            FileSystemInfo info = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : new FileInfo(path);
            bool isLink = false;
            try
            {
                FileAttributes attrs = info.Attributes;
                if (attrs != (FileAttributes)(-1) && (attrs & FileAttributes.ReparsePoint) != 0) isLink = true;
            }
            catch { }
            if (!isLink && !string.IsNullOrEmpty(info.LinkTarget)) isLink = true;
            if (isLink)
            {
                FileSystemInfo target = info.ResolveLinkTarget(true);
                if (target == null) return true;
                return ResolveModernPathWithAncestors(target.FullName) == null;
            }
            return false;
#else
            if (Path.DirectorySeparatorChar == '\\')
            {
                uint attrs = GetFileAttributesW(path);
                if (attrs != InvalidFileAttributes && (attrs & FileAttributeReparsePoint) != 0)
                {
                    return TryWin32FinalPath(path) == null;
                }
                return false;
            }
            IntPtr buf = Marshal.AllocHGlobal(4096);
            try
            {
                long n = PosixReadLink(path, buf, new IntPtr(4096)).ToInt64();
                return n >= 0 && TryPosixRealPath(path) == null;
            }
            finally
            {
                Marshal.FreeHGlobal(buf);
            }
#endif
        }
        catch
        {
            return false;
        }
    }

    public static object GetSharedConsoleLock(Dictionary<string, object> hostCtx)
    {
        if (hostCtx != null)
        {
            object rawServices;
            if (hostCtx.TryGetValue("services", out rawServices))
            {
                Dictionary<string, object> services = rawServices as Dictionary<string, object>;
                if (services != null)
                {
                    lock (services)
                    {
                        object existing;
                        if (services.TryGetValue("lock:console", out existing) && existing != null)
                        {
                            return existing;
                        }
                        object created = new object();
                        services["lock:console"] = created;
                        return created;
                    }
                }
            }
        }
        return FallbackConsoleLock;
    }

    public static void DualCloseEvent(ref ManualResetEvent ev, ref int closedFlag)
    {
        if (Interlocked.Increment(ref closedFlag) == 2)
        {
            ManualResetEvent toClose = Interlocked.Exchange(ref ev, null);
            if (toClose != null)
            {
                try { toClose.Close(); } catch { }
            }
        }
    }

    public static void CloseEventImmediate(ref ManualResetEvent ev)
    {
        ManualResetEvent toClose = Interlocked.Exchange(ref ev, null);
        if (toClose != null)
        {
            try { toClose.Close(); } catch { }
        }
    }

    public static void ReleaseOrphanBlobs(Dictionary<string, object> args, Dictionary<string, object> hostCtx)
    {
        if (args == null || hostCtx == null) return;
        object blobBridge;
        if (!hostCtx.TryGetValue("blob", out blobBridge) || blobBridge == null) return;
        ReleaseSingleBlob(blobBridge, args, "blob_id");
        ReleaseSingleBlob(blobBridge, args, "payload_blob_id");
        ReleaseSingleBlob(blobBridge, args, "helper_blob_id");
    }

    private static void ReleaseSingleBlob(object blobBridge, Dictionary<string, object> args, string key)
    {
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return;
        string blobId = (v is byte[])
            ? Encoding.UTF8.GetString((byte[])v).Trim()
            : (Convert.ToString(v, CultureInfo.InvariantCulture) ?? "").Trim();
        if (blobId.Length == 0) return;
        try { blobBridge.Equals(new object[] { "release", blobId }); } catch { }
    }

    public static string CapUtf8(string s, int maxBytes, out bool truncated)
    {
        truncated = false;
        if (string.IsNullOrEmpty(s)) return "";
        if (maxBytes <= 0)
        {
            truncated = true;
            return "";
        }
        if ((long)s.Length * 4L <= (long)maxBytes) return s;

        int limit = s.Length;
        if (limit > maxBytes)
        {
            limit = maxBytes;
            if (limit > 0 && char.IsHighSurrogate(s[limit - 1])) limit--;
        }

        int usedBytes = 0;
        int i = 0;
        while (i < limit)
        {
            char c = s[i];
            int stepChars = 1;
            int stepBytes;
            if (c <= 0x7F)
            {
                stepBytes = 1;
            }
            else if (c <= 0x7FF)
            {
                stepBytes = 2;
            }
            else if (char.IsHighSurrogate(c))
            {
                if (i + 1 < limit && char.IsLowSurrogate(s[i + 1]))
                {
                    stepChars = 2;
                    stepBytes = 4;
                }
                else if (i + 1 < s.Length && char.IsLowSurrogate(s[i + 1]))
                {
                    truncated = true;
                    return i == 0 ? "" : s.Substring(0, i);
                }
                else
                {
                    stepBytes = 3;
                }
            }
            else
            {
                stepBytes = 3;
            }

            if (usedBytes + stepBytes > maxBytes)
            {
                truncated = true;
                return i == 0 ? "" : s.Substring(0, i);
            }
            usedBytes += stepBytes;
            i += stepChars;
        }

        if (limit < s.Length)
        {
            truncated = true;
            return limit == 0 ? "" : s.Substring(0, limit);
        }
        return s;
    }

    public static string RandomHex(int byteLen)
    {
        if (byteLen <= 0) return "";
        byte[] buf = new byte[byteLen];
#if NET8_MODERN
        RandomNumberGenerator.Fill(buf);
        return Convert.ToHexString(buf).ToLowerInvariant();
#else
        lock (RngLock)
        {
            StaticRng.GetBytes(buf);
        }
        char[] chars = new char[byteLen * 2];
        for (int i = 0; i < byteLen; i++)
        {
            byte b = buf[i];
            chars[i * 2] = HexChars[b >> 4];
            chars[i * 2 + 1] = HexChars[b & 0x0F];
        }
        return new string(chars);
#endif
    }

    public static ushort ReadU16LE(byte[] data, int off)
    {
        return (ushort)(data[off] | (data[off + 1] << 8));
    }

    public static uint ReadU32LE(byte[] data, int off)
    {
        return (uint)data[off]
            | ((uint)data[off + 1] << 8)
            | ((uint)data[off + 2] << 16)
            | ((uint)data[off + 3] << 24);
    }

    public static int RvaToFileOffset(byte[] data, int secTable, int numSections, uint rva)
    {
        long rva64 = (long)rva;
        for (int i = 0; i < numSections; i++)
        {
            int sec = secTable + i * 40;
            if (sec < 0 || sec + 40 > data.Length) break;
            uint vSize = ReadU32LE(data, sec + 8);
            uint vAddr = ReadU32LE(data, sec + 12);
            uint rawSize = ReadU32LE(data, sec + 16);
            uint rawPtr = ReadU32LE(data, sec + 20);
            long span = (long)(vSize > rawSize ? vSize : rawSize);
            if (span <= 0L) continue;
            long vAddr64 = (long)vAddr;
            if (rva64 >= vAddr64 && rva64 < vAddr64 + span)
            {
                long delta = rva64 - vAddr64;
                if (delta < (long)rawSize)
                {
                    long fileOff = (long)rawPtr + delta;
                    return (fileOff >= 0L && fileOff < data.Length) ? (int)fileOff : -1;
                }
            }
        }
        return -1;
    }

    public static bool CheckPeBitnessCompatibility(ushort optionalMagic, uint cliFlags, out string errCode, out string errMsg)
    {
        errCode = "";
        errMsg = "";
        if (optionalMagic == 0x020B && IntPtr.Size == 4)
        {
            errCode = "target_framework_incompatible";
            errMsg = "64-bit PE32+ assembly cannot be loaded into a 32-bit process";
            return false;
        }
        const uint ComImageFlags32BitRequired = 0x00000002u;
        const uint ComImageFlags32BitPreferred = 0x00020000u;
        if (optionalMagic == 0x010B && IntPtr.Size == 8 &&
            (cliFlags & ComImageFlags32BitRequired) != 0 &&
            (cliFlags & ComImageFlags32BitPreferred) == 0)
        {
            errCode = "target_framework_incompatible";
            errMsg = "32-bit-required assembly (COMIMAGE_FLAGS_32BITREQUIRED) cannot be loaded into a 64-bit process";
            return false;
        }
        return true;
    }
}

internal sealed class CappedStringWriter : TextWriter
{
    private readonly int _maxBytes;
    private readonly StringBuilder _sb = new StringBuilder();
    private readonly object _lock = new object();
    private int _bytes;
    private bool _truncated;
    private char _pendingHighSurrogate;

    public CappedStringWriter(int maxBytes)
    {
        _maxBytes = maxBytes;
    }

    public override Encoding Encoding { get { return Encoding.UTF8; } }
    public bool Truncated { get { lock (_lock) return _truncated; } }
    public int CapturedBytes { get { lock (_lock) return _bytes; } }

    public override void Write(char value)
    {
        lock (_lock)
        {
            if (_truncated) return;
            if (_pendingHighSurrogate != '\0')
            {
                char hi = _pendingHighSurrogate;
                _pendingHighSurrogate = '\0';
                if (char.IsLowSurrogate(value))
                {
                    if (_bytes + 4 > _maxBytes) { _truncated = true; return; }
                    _sb.Append(hi);
                    _sb.Append(value);
                    _bytes += 4;
                    return;
                }
                if (_bytes + 3 > _maxBytes) { _truncated = true; return; }
                _sb.Append(hi);
                _bytes += 3;
            }
            if (char.IsHighSurrogate(value))
            {
                _pendingHighSurrogate = value;
                return;
            }
            int cb = Utf8SingleCharBytes(value);
            if (_bytes + cb > _maxBytes) { _truncated = true; return; }
            _sb.Append(value);
            _bytes += cb;
        }
    }

    public override void Write(string value)
    {
        if (string.IsNullOrEmpty(value)) return;
        lock (_lock)
        {
            if (_truncated) return;
            int i = 0;
            int len = value.Length;
            if (_pendingHighSurrogate != '\0')
            {
                char hi = _pendingHighSurrogate;
                _pendingHighSurrogate = '\0';
                if (char.IsLowSurrogate(value[0]))
                {
                    if (_bytes + 4 > _maxBytes) { _truncated = true; return; }
                    _sb.Append(hi);
                    _sb.Append(value[0]);
                    _bytes += 4;
                    i = 1;
                }
                else
                {
                    if (_bytes + 3 > _maxBytes) { _truncated = true; return; }
                    _sb.Append(hi);
                    _bytes += 3;
                }
            }
            int start = i;
            while (i < len)
            {
                char c = value[i];
                int stepChars = 1;
                int stepBytes;
                if (c <= 0x7F)
                {
                    stepBytes = 1;
                }
                else if (c <= 0x7FF)
                {
                    stepBytes = 2;
                }
                else if (char.IsHighSurrogate(c))
                {
                    if (i + 1 < len && char.IsLowSurrogate(value[i + 1]))
                    {
                        stepChars = 2;
                        stepBytes = 4;
                    }
                    else if (i + 1 == len)
                    {
                        if (i > start) _sb.Append(value, start, i - start);
                        _pendingHighSurrogate = c;
                        return;
                    }
                    else
                    {
                        stepBytes = 3;
                    }
                }
                else
                {
                    stepBytes = 3;
                }

                if (_bytes + stepBytes > _maxBytes)
                {
                    if (i > start) _sb.Append(value, start, i - start);
                    _truncated = true;
                    return;
                }
                _bytes += stepBytes;
                i += stepChars;
            }
            if (len > start) _sb.Append(value, start, len - start);
        }
    }

    public override void Write(char[] buffer, int index, int count)
    {
        if (buffer == null || count <= 0) return;
        lock (_lock)
        {
            if (_truncated) return;
            int i = index;
            int end = index + count;
            if (_pendingHighSurrogate != '\0')
            {
                char hi = _pendingHighSurrogate;
                _pendingHighSurrogate = '\0';
                if (char.IsLowSurrogate(buffer[i]))
                {
                    if (_bytes + 4 > _maxBytes) { _truncated = true; return; }
                    _sb.Append(hi);
                    _sb.Append(buffer[i]);
                    _bytes += 4;
                    i++;
                }
                else
                {
                    if (_bytes + 3 > _maxBytes) { _truncated = true; return; }
                    _sb.Append(hi);
                    _bytes += 3;
                }
            }
            int start = i;
            while (i < end)
            {
                char c = buffer[i];
                int stepChars = 1;
                int stepBytes;
                if (c <= 0x7F)
                {
                    stepBytes = 1;
                }
                else if (c <= 0x7FF)
                {
                    stepBytes = 2;
                }
                else if (char.IsHighSurrogate(c))
                {
                    if (i + 1 < end && char.IsLowSurrogate(buffer[i + 1]))
                    {
                        stepChars = 2;
                        stepBytes = 4;
                    }
                    else if (i + 1 == end)
                    {
                        if (i > start) _sb.Append(buffer, start, i - start);
                        _pendingHighSurrogate = c;
                        return;
                    }
                    else
                    {
                        stepBytes = 3;
                    }
                }
                else
                {
                    stepBytes = 3;
                }

                if (_bytes + stepBytes > _maxBytes)
                {
                    if (i > start) _sb.Append(buffer, start, i - start);
                    _truncated = true;
                    return;
                }
                _bytes += stepBytes;
                i += stepChars;
            }
            if (end > start) _sb.Append(buffer, start, end - start);
        }
    }

    public override string ToString()
    {
        lock (_lock)
        {
            if (_pendingHighSurrogate != '\0' && !_truncated)
            {
                if (_bytes + 3 <= _maxBytes)
                {
                    _sb.Append(_pendingHighSurrogate);
                    _bytes += 3;
                }
                else
                {
                    _truncated = true;
                }
                _pendingHighSurrogate = '\0';
            }
            return _sb.ToString();
        }
    }

    private static int Utf8SingleCharBytes(char c)
    {
        if (c <= 0x7F) return 1;
        if (c <= 0x7FF) return 2;
        return 3;
    }
}
