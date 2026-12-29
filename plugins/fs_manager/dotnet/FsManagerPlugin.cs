using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using Microsoft.Win32.SafeHandles;

/// <summary>
/// NoOne Official File Manager Plugin (fs.manager v1.4.0) for .NET Framework 3.5+ / Mono / .NET Core / .NET 6-9.
/// Zero external dependencies; uses reflection when available for symlink resolution on .NET 6+.
/// </summary>
public sealed class NoOnePlugin
{
    private const int MaxWriteBytes = 512 * 1024;
    private const int MaxReadBytes = 512 * 1024;
    private const int DefaultReadBytes = 64 * 1024;
    private const int MaxReadLines = 1000;
    private const int DefaultReadLines = 200;
    private const int MaxChunkBytes = 1024 * 1024;
    private const int DefaultChunkBytes = 256 * 1024;
    private const int MaxPageSize = 500;
    private const int DefaultPageSize = 100;
    private const int UnixModeMask = 4095;
    private const int OwnerWriteBit = 128; // 0200 octal
    private const long MaxUnixSeconds = 253402300799L; // 9999-12-31T23:59:59Z
    private const int MaxSymlinkHops = 32;
    private const uint WinFileShareAll = 0x00000001 | 0x00000002 | 0x00000004;
    private const uint WinOpenExisting = 3;
    private const uint WinFileFlagBackupSemantics = 0x02000000;

    private static readonly PropertyInfo LinkTargetProp = typeof(FileSystemInfo).GetProperty("LinkTarget");
    private static readonly MethodInfo ResolveLinkTargetMethod = typeof(FileSystemInfo).GetMethod("ResolveLinkTarget", new Type[] { typeof(bool) });

    [DllImport("kernel32.dll", EntryPoint = "CreateFileW", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern SafeFileHandle CreateFileW(
        string lpFileName,
        uint dwDesiredAccess,
        uint dwShareMode,
        IntPtr lpSecurityAttributes,
        uint dwCreationDisposition,
        uint dwFlagsAndAttributes,
        IntPtr hTemplateFile);

    [DllImport("kernel32.dll", EntryPoint = "GetFinalPathNameByHandleW", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandleW(
        SafeFileHandle hFile,
        StringBuilder lpszFilePath,
        uint cchFilePath,
        uint dwFlags);

    [DllImport("libc", EntryPoint = "realpath", SetLastError = true)]
    private static extern IntPtr RealPathUnix(byte[] path, IntPtr resolvedPath);

    [DllImport("libc", EntryPoint = "free")]
    private static extern void FreeUnix(IntPtr ptr);

    private sealed class FsEntry
    {
        public string Name;
        public string Path;
        public string Type;
        public long Size;
        public long Mtime;
        public int Mode;
        public long Atime;
        public bool Executable;
        public bool Readable;
        public bool Writable;
        public string SymlinkTarget;
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" && action != "stream") return false;
        if (ctx.Length < 3) return false;
        if (action == "stream")
        {
            if (ctx.Length < 4) return false;
            string target = ctx[1] as string;
            Dictionary<string, object> streamArgs = ctx[2] as Dictionary<string, object>;
            if (streamArgs == null || ctx[3] == null) return false;
            string actionArg = target == "fs.download" ? "download" : (target == "fs.upload" ? "upload" : "");
            if (actionArg.Length == 0) return false;
            streamArgs["action"] = actionArg;
            Dictionary<string, object> result = new Dictionary<string, object>();
            if (!Equals(new object[] { "exec", streamArgs, result })) return false;
            return ctx[3].Equals(new object[] { "data", result });
        }
        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOutput = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOutput != null)
        {
            Dictionary<string, byte[]> convertedOutput = new Dictionary<string, byte[]>();
            RunExec(ToLegacy(nestedArgs), convertedOutput);
            foreach (KeyValuePair<string, byte[]> pair in convertedOutput)
            {
                string key = pair.Key;
                byte[] value = pair.Value;
                if (key == "content" || key == "chunk") nestedOutput[key] = value;
                else if (key == "size" || key == "file_size" || key == "total" || key == "page" || key == "page_size" || key == "offset" || key == "next_offset" || key == "mtime" || key == "mode" || key == "atime") nestedOutput[key] = ToLong(value);
                else if (key == "has_more") nestedOutput[key] = Encoding.UTF8.GetString(value) == "1";
                else nestedOutput[key] = Encoding.UTF8.GetString(value);
            }
            return true;
        }
        Dictionary<string, byte[]> args = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> output = ctx[2] as Dictionary<string, byte[]>;
        if (args == null || output == null) return false;
        RunExec(args, output);
        return true;
    }

    public override int GetHashCode() { return 0x46534D47; }

    private static void RunExec(Dictionary<string, byte[]> args, Dictionary<string, byte[]> output)
    {
        string op = ArgStr(args, "action", "");
        string allowedRoots = ArgStr(args, "allowed_roots", "");
        if (op == "list") HandleList(args, allowedRoots, output);
        else if (op == "read") HandleRead(args, allowedRoots, output);
        else if (op == "write") HandleWrite(args, allowedRoots, output);
        else if (op == "upload") HandleUpload(args, allowedRoots, output);
        else if (op == "download") HandleDownload(args, allowedRoots, output);
        else if (op == "hash") HandleHash(args, allowedRoots, output);
        else if (op == "delete") HandleDelete(args, allowedRoots, output);
        else if (op == "mkdir") HandleMkdir(args, allowedRoots, output);
        else if (op == "rename") HandleRename(args, allowedRoots, output);
        else if (op == "copy") HandleCopy(args, allowedRoots, output);
        else if (op == "setattr") HandleSetAttr(args, allowedRoots, output);
        else PutErr(output, "invalid_argument", "unknown action: " + op);
    }

    private static void HandleList(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath)) rawPath = Environment.CurrentDirectory;
        int page = Math.Max(1, ArgInt(args, "page", 1));
        int pageSize = Math.Max(1, Math.Min(MaxPageSize, ArgInt(args, "page_size", DefaultPageSize)));
        string sortBy = ArgStr(args, "sort", "name");
        bool desc = ArgStr(args, "order", "asc") == "desc";

        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (!Directory.Exists(resolved))
        {
            if (File.Exists(resolved))
            {
                PutErr(output, "not_a_directory", "path is not a directory");
                return;
            }
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        FileSystemInfo[] items;
        try
        {
            DirectoryInfo di = new DirectoryInfo(resolved);
            items = di.GetFileSystemInfos();
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
            return;
        }

        if (items.Length > 50000)
        {
            PutErr(output, "payload_too_large", "directory exceeds 50000 entry listing cap");
            return;
        }
        List<FsEntry> entries = new List<FsEntry>(items.Length);
        for (int i = 0; i < items.Length; i++)
        {
            FileSystemInfo item = items[i];
            try
            {
                string symTarget = GetLinkTarget(item);
                bool isLink = !string.IsNullOrEmpty(symTarget) || ((item.Attributes & FileAttributes.ReparsePoint) != 0);
                bool isDir = Directory.Exists(item.FullName);
                bool isFile = !isDir && File.Exists(item.FullName);
                string type = "other";
                if (isLink && !isDir && !isFile) type = "symlink";
                else if (isDir) type = "dir";
                else if (isFile) type = "file";

                long sz = 0;
                long mt = 0;
                long at = 0;
                try
                {
                    if (isFile)
                    {
                        FileInfo fi = new FileInfo(item.FullName);
                        sz = fi.Length;
                        mt = ToUnixSec(fi.LastWriteTimeUtc);
                        at = ToUnixSec(fi.LastAccessTimeUtc);
                    }
                    else
                    {
                        mt = ToUnixSec(item.LastWriteTimeUtc);
                        at = ToUnixSec(item.LastAccessTimeUtc);
                    }
                }
                catch { }

                bool writable = true;
                try
                {
                    writable = (item.Attributes & FileAttributes.ReadOnly) == 0;
                }
                catch { writable = false; }

                FsEntry e = new FsEntry();
                e.Name = item.Name;
                e.Path = item.FullName;
                e.Type = type;
                e.Size = sz;
                e.Mtime = mt;
                // .NET Framework 3.5 exposes no portable POSIX mode API. Report -1
                // (unknown) instead of guessing permission bits from FileAttributes.ReadOnly.
                e.Mode = GetModeBitsBestEffort(item.FullName);
                e.Atime = at;
                e.Executable = IsExecutableMode(e.Mode);
                e.Readable = true;
                e.Writable = writable;
                e.SymlinkTarget = symTarget ?? "";
                entries.Add(e);
            }
            catch { }
        }

        entries.Sort(delegate(FsEntry a, FsEntry b)
        {
            bool aDir = a.Type == "dir";
            bool bDir = b.Type == "dir";
            if (aDir != bDir) return aDir ? -1 : 1;
            int cmp;
            if (sortBy == "size") cmp = a.Size < b.Size ? -1 : (a.Size > b.Size ? 1 : 0);
            else if (sortBy == "mtime") cmp = a.Mtime < b.Mtime ? -1 : (a.Mtime > b.Mtime ? 1 : 0);
            else cmp = string.CompareOrdinal(a.Name, b.Name);
            if (cmp != 0) return desc ? -cmp : cmp;
            return string.CompareOrdinal(a.Name, b.Name);
        });

        int total = entries.Count;
        int start = (page - 1) * pageSize;
        int end = Math.Min(total, start + pageSize);
        bool hasMore = end < total;

        StringBuilder sb = new StringBuilder(Math.Max(64, (end > start ? (end - start) * 96 : 16)));
        sb.Append('[');
        if (start < total)
        {
            for (int i = start; i < end; i++)
            {
                if (i > start) sb.Append(',');
                FsEntry e = entries[i];
                sb.Append("{\"name\":").Append(Js(e.Name))
                  .Append(",\"path\":").Append(Js(e.Path))
                  .Append(",\"type\":").Append(Js(e.Type))
                  .Append(",\"size\":").Append(e.Size)
                  .Append(",\"mtime\":").Append(e.Mtime)
                  .Append(",\"mode\":").Append(e.Mode)
                  .Append(",\"atime\":").Append(e.Atime)
                  .Append(",\"executable\":").Append(e.Executable ? "true" : "false")
                  .Append(",\"readable\":").Append(e.Readable ? "true" : "false")
                  .Append(",\"writable\":").Append(e.Writable ? "true" : "false")
                  .Append(",\"symlink_target\":").Append(Js(e.SymlinkTarget))
                  .Append('}');
            }
        }
        sb.Append(']');

        string parentPath = "";
        if (!IsRootPath(resolved))
        {
            DirectoryInfo pdi = Directory.GetParent(resolved);
            if (pdi != null) parentPath = pdi.FullName;
        }

        PutStr(output, "ok", "1");
        PutStr(output, "resolved_path", resolved);
        PutStr(output, "parent_path", parentPath);
        PutStr(output, "total", total.ToString());
        PutStr(output, "page", page.ToString());
        PutStr(output, "page_size", pageSize.ToString());
        PutStr(output, "has_more", hasMore ? "1" : "0");
        PutStr(output, "entries", sb.ToString());
    }

    private static void HandleRead(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        string mode = ArgStr(args, "mode", "bytes");
        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (Directory.Exists(resolved))
        {
            PutErr(output, "not_a_file", "path is a directory");
            return;
        }
        if (!File.Exists(resolved))
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            FileInfo fi = new FileInfo(resolved);
            long fileSize = fi.Length;

            if (mode == "lines")
            {
                int startLine = Math.Max(1, ArgInt(args, "start_line", 1));
                int maxLines = Math.Max(1, Math.Min(MaxReadLines, ArgInt(args, "limit", DefaultReadLines)));

                using (FileStream fs = new FileStream(resolved, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
                {
                    int probeLen = (int)Math.Min(8192L, fileSize);
                    byte[] probe = new byte[probeLen];
                    int pr = ReadExact(fs, probe, 0, probeLen);
                    if (pr < probeLen)
                    {
                        byte[] trimmed = new byte[pr];
                        Buffer.BlockCopy(probe, 0, trimmed, 0, pr);
                        probe = trimmed;
                    }
                    if (DetectBinary(probe))
                    {
                        PutStr(output, "ok", "1");
                        PutStr(output, "resolved_path", resolved);
                        PutStr(output, "file_size", fileSize.ToString());
                        PutStr(output, "offset", "0");
                        PutStr(output, "next_offset", probe.Length.ToString());
                        PutStr(output, "eof", probe.Length >= fileSize ? "1" : "0");
                        PutStr(output, "is_binary", "1");
                        PutStr(output, "encoding", "binary");
                        output["content"] = probe;
                        return;
                    }

                    fs.Seek(0, SeekOrigin.Begin);
                    MemoryStream result = new MemoryStream();
                    MemoryStream lineBuf = new MemoryStream();
                    byte[] ioBuf = new byte[65536];
                    int curLine = 1;
                    int linesRead = 0;
                    bool hitCap = false;
                    bool streamEof = false;
                    int n;
                    while (!hitCap && linesRead < maxLines && (n = fs.Read(ioBuf, 0, ioBuf.Length)) > 0)
                    {
                        for (int i = 0; i < n; i++)
                        {
                            byte b = ioBuf[i];
                            if (curLine >= startLine)
                            {
                                lineBuf.WriteByte(b);
                                if (lineBuf.Length > MaxReadBytes)
                                {
                                    if (linesRead == 0)
                                    {
                                        PutErr(output, "payload_too_large", "single line exceeds 512 KiB; use bytes mode");
                                        return;
                                    }
                                    hitCap = true;
                                    lineBuf.SetLength(0);
                                    break;
                                }
                            }
                            if (b == (byte)'\n')
                            {
                                if (curLine >= startLine)
                                {
                                    byte[] lb = lineBuf.ToArray();
                                    if (result.Length + lb.Length > MaxReadBytes)
                                    {
                                        if (linesRead == 0)
                                        {
                                            PutErr(output, "payload_too_large", "single line exceeds 512 KiB; use bytes mode");
                                            return;
                                        }
                                        hitCap = true;
                                        lineBuf.SetLength(0);
                                        break;
                                    }
                                    result.Write(lb, 0, lb.Length);
                                    linesRead++;
                                    if (linesRead >= maxLines)
                                    {
                                        lineBuf.SetLength(0);
                                        if (i == n - 1 && fs.Position >= fileSize)
                                        {
                                            streamEof = true;
                                        }
                                        break;
                                    }
                                }
                                curLine++;
                                lineBuf.SetLength(0);
                            }
                        }
                        if (hitCap || linesRead >= maxLines) break;
                    }
                    if (!hitCap && linesRead < maxLines)
                    {
                        streamEof = true;
                        if (lineBuf.Length > 0 && curLine >= startLine)
                        {
                            byte[] lb = lineBuf.ToArray();
                            if (result.Length + lb.Length <= MaxReadBytes)
                            {
                                result.Write(lb, 0, lb.Length);
                                linesRead++;
                            }
                            else
                            {
                                streamEof = false;
                            }
                        }
                    }

                    PutStr(output, "ok", "1");
                    PutStr(output, "resolved_path", resolved);
                    PutStr(output, "file_size", fileSize.ToString());
                    PutStr(output, "offset", startLine.ToString());
                    PutStr(output, "next_offset", (startLine + linesRead).ToString());
                    PutStr(output, "eof", (!hitCap && streamEof) ? "1" : "0");
                    PutStr(output, "is_binary", "0");
                    PutStr(output, "encoding", "utf-8");
                    output["content"] = result.ToArray();
                    return;
                }
            }

            long offset = ArgLong(args, "offset", 0);
            int limit = Math.Max(1, Math.Min(MaxReadBytes, ArgInt(args, "limit", DefaultReadBytes)));
            if (offset < 0 || offset > fileSize)
            {
                PutErr(output, "invalid_range", "offset out of range");
                return;
            }
            int toRead = (int)Math.Min((long)limit, fileSize - offset);
            using (FileStream fs = new FileStream(resolved, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                byte[] buf = new byte[toRead];
                int n = 0;
                if (toRead > 0)
                {
                    fs.Seek(offset, SeekOrigin.Begin);
                    n = ReadExact(fs, buf, 0, toRead);
                }
                byte[] content = buf;
                if (n < toRead)
                {
                    content = new byte[n];
                    Buffer.BlockCopy(buf, 0, content, 0, n);
                }
                bool isBin = DetectBinary(content);
                if (!isBin && offset > 0 && fileSize > 0)
                {
                    fs.Seek(0, SeekOrigin.Begin);
                    int hLen = (int)Math.Min(8192L, fileSize);
                    byte[] head = new byte[hLen];
                    int hn = ReadExact(fs, head, 0, hLen);
                    if (hn < hLen)
                    {
                        byte[] hTrim = new byte[hn];
                        Buffer.BlockCopy(head, 0, hTrim, 0, hn);
                        head = hTrim;
                    }
                    isBin = DetectBinary(head);
                }
                long nextOffset = offset + content.Length;
                PutStr(output, "ok", "1");
                PutStr(output, "resolved_path", resolved);
                PutStr(output, "file_size", fileSize.ToString());
                PutStr(output, "offset", offset.ToString());
                PutStr(output, "next_offset", nextOffset.ToString());
                PutStr(output, "eof", nextOffset >= fileSize ? "1" : "0");
                PutStr(output, "is_binary", isBin ? "1" : "0");
                PutStr(output, "encoding", isBin ? "binary" : "utf-8");
                output["content"] = content;
            }
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleWrite(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing to write through unresolved symlink");
            return;
        }
        byte[] content;
        if (!args.TryGetValue("content", out content) || content == null) content = new byte[0];
        if (content.Length > MaxWriteBytes)
        {
            PutErr(output, "payload_too_large", "content exceeds 512 KiB");
            return;
        }
        bool createParents = ArgStr(args, "create_parents", "0") == "1";
        bool overwrite = ArgStr(args, "overwrite", "1") != "0";

        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (Directory.Exists(resolved))
        {
            PutErr(output, "not_a_file", "target is a directory");
            return;
        }
        if (File.Exists(resolved) && !overwrite)
        {
            PutErr(output, "already_exists", "file already exists");
            return;
        }

        string parent = Path.GetDirectoryName(resolved);
        if (!string.IsNullOrEmpty(parent) && !Directory.Exists(parent))
        {
            if (!createParents)
            {
                PutErr(output, "path_not_found", "parent directory does not exist");
                return;
            }
            try
            {
                Directory.CreateDirectory(parent);
            }
            catch (Exception ex)
            {
                PutErr(output, MapErrorCode(ex), ex.Message);
                return;
            }
        }

        try
        {
            File.WriteAllBytes(resolved, content);
            FileInfo fi = new FileInfo(resolved);
            string real = ResolveRealOrParent(resolved);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", real);
            PutStr(output, "bytes_written", content.Length.ToString());
            PutStr(output, "mtime", ToUnixSec(fi.LastWriteTimeUtc).ToString());
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static bool IsSymlinkPath(string fullPath)
    {
        try
        {
            if (!string.IsNullOrEmpty(GetImmediateLinkTarget(fullPath))) return true;
            if (File.Exists(fullPath) || Directory.Exists(fullPath))
            {
                return (File.GetAttributes(fullPath) & FileAttributes.ReparsePoint) != 0;
            }
            return false;
        }
        catch
        {
            return false;
        }
    }

    private static void CommitMovedFile(string srcPath, string dstPath, bool overwrite)
    {
        MethodInfo moveOverwrite = typeof(File).GetMethod("Move", new Type[] { typeof(string), typeof(string), typeof(bool) });
        if (moveOverwrite != null)
        {
            moveOverwrite.Invoke(null, new object[] { srcPath, dstPath, overwrite });
            return;
        }
        if (File.Exists(dstPath))
        {
            if (!overwrite)
            {
                throw new IOException("file already exists");
            }
            File.Replace(srcPath, dstPath, null);
            return;
        }
        File.Move(srcPath, dstPath);
    }

    private static void HandleUpload(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        string uploadId = ArgStr(args, "upload_id", "");
        bool abortUpload = ArgStr(args, "abort", "0") == "1";
        bool probeUpload = ArgStr(args, "probe", "0") == "1";
        if (!IsValidUploadId(uploadId))
        {
            PutErr(output, "invalid_argument", "invalid upload_id");
            return;
        }

        string nodeId = ComputeNodeId();
        string expectedNodeId = ArgStr(args, "expected_node_id", "").Trim();
        if (expectedNodeId.Length > 0 && !string.Equals(expectedNodeId, nodeId, StringComparison.OrdinalIgnoreCase))
        {
            PutErr(output, "node_mismatch", "upload routed to different backend node: expected " + expectedNodeId + ", got " + nodeId);
            return;
        }

        string stagingMode = ArgStr(args, "staging_mode", "system_tmp").Trim().ToLowerInvariant();
        if (stagingMode.Length == 0) stagingMode = "system_tmp";
        if (stagingMode != "system_tmp" && stagingMode != "target_dir" && stagingMode != "custom_dir" && stagingMode != "in_place")
        {
            PutErr(output, "invalid_argument", "unsupported staging_mode: " + stagingMode);
            return;
        }
        bool inPlace = stagingMode == "in_place";

        string resolved = null;
        string parent = null;
        string resolvedStagingDir = null;
        string tmpPath = null;

        if (stagingMode == "system_tmp")
        {
            tmpPath = Path.Combine(Path.GetTempPath(), ".upl-" + uploadId + ".part");
        }
        else if (stagingMode == "target_dir" || inPlace)
        {
            if (string.IsNullOrEmpty(rawPath))
            {
                PutErr(output, "invalid_argument", "path is required");
                return;
            }
            if (IsDanglingSymlink(rawPath))
            {
                PutErr(output, "permission_denied", "refusing to upload through unresolved symlink");
                return;
            }
            resolved = ResolveRealOrParent(rawPath);
            if (!IsWithinAllowedRoots(resolved, allowedRoots))
            {
                PutErr(output, "permission_denied", "path outside allowed_roots");
                return;
            }
            parent = Path.GetDirectoryName(resolved);
            if (stagingMode == "target_dir")
            {
                if (string.IsNullOrEmpty(parent))
                {
                    PutErr(output, "invalid_argument", "target path has no parent directory");
                    return;
                }
                if (!IsWithinAllowedRoots(parent, allowedRoots))
                {
                    PutErr(output, "permission_denied", "path outside allowed_roots");
                    return;
                }
                tmpPath = Path.Combine(parent, ".upl-" + uploadId + ".part");
            }
            else
            {
                tmpPath = resolved;
            }
        }
        else
        {
            string stagingDir = ArgStr(args, "staging_dir", "");
            if (string.IsNullOrEmpty(stagingDir))
            {
                PutErr(output, "invalid_argument", "staging_dir is required for custom_dir staging_mode");
                return;
            }
            if (HasParentTraversalSegment(stagingDir))
            {
                PutErr(output, "invalid_argument", "staging_dir must not contain '..'");
                return;
            }
            if (IsDanglingSymlink(stagingDir))
            {
                PutErr(output, "permission_denied", "refusing unresolved symlink staging_dir");
                return;
            }
            resolvedStagingDir = ResolveRealOrParent(stagingDir);
            if (!IsWithinAllowedRoots(resolvedStagingDir, allowedRoots))
            {
                PutErr(output, "permission_denied", "staging_dir outside allowed_roots");
                return;
            }
            tmpPath = Path.Combine(resolvedStagingDir, ".upl-" + uploadId + ".part");
        }

        if (abortUpload)
        {
            if (inPlace)
            {
                if (ArgStr(args, "abort_unlink", "0") == "1"
                    && !IsSymlinkPath(resolved)
                    && !Directory.Exists(resolved)
                    && File.Exists(resolved))
                {
                    TryDelete(resolved);
                }
            }
            else
            {
                bool stageParentExists = true;
                if (stagingMode == "target_dir") stageParentExists = Directory.Exists(parent);
                else if (stagingMode == "custom_dir") stageParentExists = Directory.Exists(resolvedStagingDir);
                if (stageParentExists && !IsSymlinkPath(tmpPath)) TryDelete(tmpPath);
            }
            PutStr(output, "ok", "1");
            PutStr(output, "aborted", "1");
            PutStr(output, "node_id", nodeId);
            return;
        }
        if (probeUpload)
        {
            if ((stagingMode == "target_dir" && !Directory.Exists(parent))
                || (stagingMode == "custom_dir" && !Directory.Exists(resolvedStagingDir)))
            {
                PutStr(output, "ok", "1");
                PutStr(output, "exists", "0");
                PutStr(output, "received_bytes", "0");
                PutStr(output, "node_id", nodeId);
                return;
            }
            if (IsSymlinkPath(tmpPath))
            {
                PutErr(output, "permission_denied", inPlace ? "refusing symlink target file" : "refusing symlink temp file");
                return;
            }
            if (!File.Exists(tmpPath))
            {
                if (Directory.Exists(tmpPath))
                {
                    PutErr(output, "io_error", inPlace ? "upload target path is not a regular file" : "upload temp path is not a regular file");
                    return;
                }
                PutStr(output, "ok", "1");
                PutStr(output, "exists", "0");
                PutStr(output, "received_bytes", "0");
                PutStr(output, "node_id", nodeId);
                return;
            }
            FileInfo pfi = new FileInfo(tmpPath);
            PutStr(output, "ok", "1");
            PutStr(output, "exists", "1");
            PutStr(output, "received_bytes", pfi.Length.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "node_id", nodeId);
            return;
        }

        long offset = ArgLong(args, "offset", -1);
        bool isLast = ArgStr(args, "is_last", "0") == "1";
        string expectedSha = ArgStr(args, "expected_sha256", "").ToLowerInvariant();
        string expectedMd5 = ArgStr(args, "expected_md5", "").ToLowerInvariant();
        string checksumAlgoReq = ArgStr(args, "checksum_algo", "").ToLowerInvariant();
        bool createParents = ArgStr(args, "create_parents", "0") == "1";
        bool overwrite = ArgStr(args, "overwrite", "1") != "0";
        byte[] chunk;
        if (!args.TryGetValue("chunk", out chunk) || chunk == null) chunk = new byte[0];

        if (resolved == null)
        {
            if (string.IsNullOrEmpty(rawPath))
            {
                PutErr(output, "invalid_argument", "path is required");
                return;
            }
            if (IsDanglingSymlink(rawPath))
            {
                PutErr(output, "permission_denied", "refusing to upload through unresolved symlink");
                return;
            }
            resolved = ResolveRealOrParent(rawPath);
            if (!IsWithinAllowedRoots(resolved, allowedRoots))
            {
                PutErr(output, "permission_denied", "path outside allowed_roots");
                return;
            }
            parent = Path.GetDirectoryName(resolved);
        }

        if (offset < 0)
        {
            PutErr(output, "invalid_range", "offset must be >= 0");
            return;
        }
        if (chunk.Length > MaxChunkBytes)
        {
            PutErr(output, "payload_too_large", "chunk exceeds 1 MiB");
            return;
        }

        string chunkLenRaw = ArgStr(args, "chunk_len", "").Trim();
        if (chunkLenRaw.Length > 0)
        {
            int expectedChunkLen;
            if (!int.TryParse(chunkLenRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out expectedChunkLen)
                || expectedChunkLen < 0 || expectedChunkLen != chunk.Length)
            {
                PutErr(output, "chunk_corrupted", "chunk length mismatch: expected " + chunkLenRaw + ", got " + chunk.Length);
                return;
            }
        }
        string chunkMd5 = ArgStr(args, "chunk_md5", "").Trim().ToLowerInvariant();
        if (chunkMd5.Length > 0)
        {
            string actualChunkMd5 = ComputeMd5Hex(chunk);
            if (actualChunkMd5 != chunkMd5)
            {
                PutErr(output, "chunk_corrupted", "chunk md5 mismatch: expected " + chunkMd5 + ", got " + actualChunkMd5);
                return;
            }
        }

        if (IsSymlinkPath(tmpPath))
        {
            PutErr(output, "permission_denied", inPlace ? "refusing symlink target file" : "refusing symlink temp file");
            return;
        }

        if (offset == 0)
        {
            if (Directory.Exists(resolved))
            {
                PutErr(output, "not_a_file", "target is a directory");
                return;
            }
            if (!overwrite && File.Exists(resolved))
            {
                PutErr(output, "already_exists", "file already exists");
                return;
            }
            if (!string.IsNullOrEmpty(parent) && !Directory.Exists(parent))
            {
                if (File.Exists(parent))
                {
                    PutErr(output, "not_a_directory", "parent directory is a file");
                    return;
                }
                if (!createParents)
                {
                    PutErr(output, "path_not_found", "parent directory does not exist");
                    return;
                }
                if (stagingMode == "target_dir" || inPlace)
                {
                    try
                    {
                        Directory.CreateDirectory(parent);
                    }
                    catch (Exception ex)
                    {
                        PutErr(output, MapErrorCode(ex), ex.Message);
                        return;
                    }
                }
            }
            if (stagingMode == "custom_dir")
            {
                if (File.Exists(resolvedStagingDir))
                {
                    PutErr(output, "not_a_directory", "staging_dir is not a directory");
                    return;
                }
                if (!Directory.Exists(resolvedStagingDir))
                {
                    if (!createParents)
                    {
                        PutErr(output, "path_not_found", "staging_dir does not exist");
                        return;
                    }
                    try
                    {
                        Directory.CreateDirectory(resolvedStagingDir);
                    }
                    catch (Exception ex)
                    {
                        PutErr(output, MapErrorCode(ex), ex.Message);
                        return;
                    }
                }
            }
        }
        else
        {
            if (stagingMode == "custom_dir" && File.Exists(resolvedStagingDir))
            {
                PutErr(output, "not_a_directory", "staging_dir is not a directory");
                return;
            }
            if (inPlace && Directory.Exists(resolved))
            {
                PutErr(output, "not_a_file", "target is a directory");
                return;
            }
        }

        try
        {
            if (offset == 0)
            {
                using (FileStream fs = new FileStream(tmpPath, FileMode.Create, FileAccess.Write, FileShare.None))
                {
                    if (chunk.Length > 0) fs.Write(chunk, 0, chunk.Length);
                }
            }
            else
            {
                if (!File.Exists(tmpPath))
                {
                    PutErr(output, "invalid_range", "upload session not found");
                    return;
                }
                FileInfo tfi = new FileInfo(tmpPath);
                if (tfi.Length != offset)
                {
                    PutErr(output, "invalid_range", "expected offset " + tfi.Length + ", got " + offset);
                    return;
                }
                using (FileStream fs = new FileStream(tmpPath, FileMode.Append, FileAccess.Write, FileShare.None))
                {
                    if (chunk.Length > 0) fs.Write(chunk, 0, chunk.Length);
                }
            }

            long received = offset + chunk.Length;
            if (!isLast)
            {
                PutStr(output, "ok", "1");
                PutStr(output, "resolved_path", resolved);
                PutStr(output, "received_bytes", received.ToString(CultureInfo.InvariantCulture));
                PutStr(output, "finished", "0");
                PutStr(output, "node_id", nodeId);
                return;
            }

            string algo = checksumAlgoReq;
            if (string.IsNullOrEmpty(algo))
            {
                algo = (!string.IsNullOrEmpty(expectedMd5) && string.IsNullOrEmpty(expectedSha)) ? "md5" : "sha256";
            }
            else if (algo != "none" && algo != "md5" && algo != "sha256")
            {
                TryDelete(tmpPath);
                PutErr(output, "invalid_argument", "unsupported checksum_algo: " + algo);
                return;
            }
            if (algo == "none" && (!string.IsNullOrEmpty(expectedSha) || !string.IsNullOrEmpty(expectedMd5)))
            {
                algo = (!string.IsNullOrEmpty(expectedMd5) && string.IsNullOrEmpty(expectedSha)) ? "md5" : "sha256";
            }

            string actualSha = "";
            string actualMd5 = "";
            if (algo == "sha256")
            {
                actualSha = HashFile(tmpPath, "sha256");
                if (!string.IsNullOrEmpty(expectedSha) && actualSha != expectedSha)
                {
                    TryDelete(tmpPath);
                    PutErr(output, "checksum_mismatch", "expected " + expectedSha + ", got " + actualSha);
                    return;
                }
            }
            else if (algo == "md5")
            {
                actualMd5 = HashFile(tmpPath, "md5");
                if (!string.IsNullOrEmpty(expectedMd5) && actualMd5 != expectedMd5)
                {
                    TryDelete(tmpPath);
                    PutErr(output, "checksum_mismatch", "expected " + expectedMd5 + ", got " + actualMd5);
                    return;
                }
            }

            if (!inPlace)
            {
                if (Directory.Exists(resolved))
                {
                    TryDelete(tmpPath);
                    PutErr(output, "not_a_file", "target is a directory");
                    return;
                }
                if (!overwrite && File.Exists(resolved))
                {
                    TryDelete(tmpPath);
                    PutErr(output, "already_exists", "file already exists");
                    return;
                }

                if (!string.IsNullOrEmpty(parent) && !Directory.Exists(parent))
                {
                    if (!createParents)
                    {
                        TryDelete(tmpPath);
                        PutErr(output, "path_not_found", "parent directory does not exist");
                        return;
                    }
                    Directory.CreateDirectory(parent);
                }

                // Try direct move first to avoid copying large files on the same filesystem; fall back to copy+replace on EXDEV.
                try
                {
                    CommitMovedFile(tmpPath, resolved, overwrite);
                }
                catch (Exception directEx)
                {
                    if (!overwrite && File.Exists(resolved))
                    {
                        TryDelete(tmpPath);
                        PutErr(output, "already_exists", "file already exists");
                        return;
                    }
                    string localTmp = Path.Combine(string.IsNullOrEmpty(parent) ? "." : parent, ".fs-tmp-" + uploadId);
                    try
                    {
                        File.Copy(tmpPath, localTmp, true);
                        CommitMovedFile(localTmp, resolved, overwrite);
                        TryDelete(tmpPath);
                    }
                    catch (Exception moveEx)
                    {
                        TryDelete(localTmp);
                        TryDelete(tmpPath);
                        Exception inner = (moveEx is TargetInvocationException && moveEx.InnerException != null) ? moveEx.InnerException : moveEx;
                        if (inner == null) inner = directEx;
                        PutErr(output, MapErrorCode(inner), inner.Message);
                        return;
                    }
                }
            }

            long appliedMtime = 0;
            bool hasAppliedMtime = false;
            string mtimeRaw = ArgStr(args, "mtime", "").Trim();
            if (mtimeRaw.Length > 0)
            {
                long parsedMtime;
                if (long.TryParse(mtimeRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out parsedMtime)
                    && parsedMtime > 0 && parsedMtime <= MaxUnixSeconds)
                {
                    try
                    {
                        File.SetLastWriteTimeUtc(resolved, UnixSecondsToUtc(parsedMtime));
                        appliedMtime = ToUnixSec(File.GetLastWriteTimeUtc(resolved));
                        hasAppliedMtime = true;
                    }
                    catch { }
                }
            }

            string real = ResolveRealOrParent(resolved);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", real);
            PutStr(output, "received_bytes", received.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "finished", "1");
            PutStr(output, "checksum_algo", algo);
            PutStr(output, "node_id", nodeId);
            if (hasAppliedMtime)
            {
                PutStr(output, "mtime", appliedMtime.ToString(CultureInfo.InvariantCulture));
            }
            if (!string.IsNullOrEmpty(actualSha))
            {
                PutStr(output, "sha256", actualSha);
                PutStr(output, "checksum", actualSha);
            }
            else if (!string.IsNullOrEmpty(actualMd5))
            {
                PutStr(output, "md5", actualMd5);
                PutStr(output, "checksum", actualMd5);
            }
        }
        catch (Exception ex)
        {
            if (isLast && !inPlace) TryDelete(tmpPath);
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleDownload(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        long offset = ArgLong(args, "offset", 0);
        int chunkSize = Math.Max(1, Math.Min(MaxChunkBytes, ArgInt(args, "chunk_size", DefaultChunkBytes)));
        bool withSha = ArgStr(args, "with_sha256", "0") == "1";
        bool withMd5 = ArgStr(args, "with_md5", "0") == "1";
        bool withChunkMd5 = ArgStr(args, "with_chunk_md5", "0") == "1";

        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (Directory.Exists(resolved))
        {
            PutErr(output, "not_a_file", "path is a directory");
            return;
        }
        if (!File.Exists(resolved))
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            FileInfo fi = new FileInfo(resolved);
            long fileSize = fi.Length;
            long mtime = ToUnixSec(fi.LastWriteTimeUtc);
            if (offset < 0 || offset > fileSize)
            {
                PutErr(output, "invalid_range", "offset out of range");
                return;
            }
            int toRead = (int)Math.Min((long)chunkSize, fileSize - offset);
            byte[] chunk;
            using (FileStream fs = new FileStream(resolved, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                byte[] buf = new byte[toRead];
                int n = 0;
                if (toRead > 0)
                {
                    fs.Seek(offset, SeekOrigin.Begin);
                    n = ReadExact(fs, buf, 0, toRead);
                }
                if (n < toRead)
                {
                    chunk = new byte[n];
                    Buffer.BlockCopy(buf, 0, chunk, 0, n);
                }
                else
                {
                    chunk = buf;
                }
            }
            long nextOffset = offset + chunk.Length;
            bool eof = nextOffset >= fileSize;
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", resolved);
            PutStr(output, "file_size", fileSize.ToString());
            PutStr(output, "mtime", mtime.ToString());
            PutStr(output, "offset", offset.ToString());
            PutStr(output, "next_offset", nextOffset.ToString());
            PutStr(output, "eof", eof ? "1" : "0");
            PutStr(output, "chunk_len", chunk.Length.ToString(CultureInfo.InvariantCulture));
            if (withChunkMd5)
            {
                PutStr(output, "chunk_md5", ComputeMd5Hex(chunk));
            }
            output["chunk"] = chunk;
            if (eof)
            {
                if (withSha)
                {
                    PutStr(output, "sha256", HashFile(resolved, "sha256"));
                }
                if (withMd5)
                {
                    PutStr(output, "md5", HashFile(resolved, "md5"));
                }
            }
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleHash(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        string algo = ArgStr(args, "algo", "sha256").ToLowerInvariant();
        if (algo != "sha256" && algo != "md5")
        {
            PutErr(output, "invalid_argument", "unsupported checksum algo: " + algo);
            return;
        }
        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (Directory.Exists(resolved))
        {
            PutErr(output, "not_a_file", "path is a directory");
            return;
        }
        if (!File.Exists(resolved))
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }
        try
        {
            FileInfo fi = new FileInfo(resolved);
            long fileSize = fi.Length;
            long mtime = ToUnixSec(fi.LastWriteTimeUtc);
            string digest = HashFile(resolved, algo);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", resolved);
            PutStr(output, "file_size", fileSize.ToString());
            PutStr(output, "mtime", mtime.ToString());
            PutStr(output, "checksum_algo", algo);
            PutStr(output, "checksum", digest);
            PutStr(output, algo, digest);
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleMkdir(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        bool createParents = ArgStr(args, "create_parents", "1") != "0";

        string resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        if (Directory.Exists(resolved) || File.Exists(resolved))
        {
            PutErr(output, "already_exists", "path already exists");
            return;
        }
        string parent = Path.GetDirectoryName(resolved);
        if (!createParents && !string.IsNullOrEmpty(parent) && !Directory.Exists(parent))
        {
            PutErr(output, "path_not_found", "parent directory does not exist");
            return;
        }
        try
        {
            Directory.CreateDirectory(resolved);
            string real = ResolveRealOrParent(resolved);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", real);
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleRename(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawSrc = ArgStr(args, "path", "");
        string rawDst = ArgStr(args, "new_path", "");
        if (string.IsNullOrEmpty(rawSrc) || string.IsNullOrEmpty(rawDst))
        {
            PutErr(output, "invalid_argument", "path and new_path are required");
            return;
        }
        bool overwrite = ArgStr(args, "overwrite", "0") == "1";

        string srcAbs = Path.GetFullPath(rawSrc);
        string dstAbs = Path.GetFullPath(rawDst);
        if (IsRootPath(srcAbs) || IsRootPath(dstAbs))
        {
            PutErr(output, "permission_denied", "refusing to rename root directory");
            return;
        }
        string srcParentRaw = Path.GetDirectoryName(srcAbs);
        string dstParentRaw = Path.GetDirectoryName(dstAbs);
        if (string.IsNullOrEmpty(srcParentRaw) || string.IsNullOrEmpty(dstParentRaw))
        {
            PutErr(output, "permission_denied", "refusing to rename root directory");
            return;
        }
        string srcParentReal = ResolveRealOrParent(srcParentRaw);
        string srcTarget = Path.Combine(srcParentReal, Path.GetFileName(srcAbs));
        string dstParentReal = ResolveRealOrParent(dstParentRaw);
        string dstTarget = Path.Combine(dstParentReal, Path.GetFileName(dstAbs));

        if (IsRootPath(srcTarget) || IsRootPath(dstTarget))
        {
            PutErr(output, "permission_denied", "refusing to rename root directory");
            return;
        }
        if (!IsWithinAllowedRoots(srcParentReal, allowedRoots) ||
            !IsWithinAllowedRoots(srcTarget, allowedRoots) ||
            !IsWithinAllowedRoots(dstParentReal, allowedRoots) ||
            !IsWithinAllowedRoots(dstTarget, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }

        bool srcIsDir = Directory.Exists(srcTarget);
        bool srcIsFile = File.Exists(srcTarget);
        if (!srcIsDir && !srcIsFile)
        {
            PutErr(output, "path_not_found", "source path not found");
            return;
        }
        if (srcTarget == dstTarget)
        {
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", dstTarget);
            return;
        }
        if (!Directory.Exists(dstParentReal))
        {
            PutErr(output, "path_not_found", "destination parent directory does not exist");
            return;
        }
        string sep = Path.DirectorySeparatorChar.ToString();
        string srcPrefix = srcTarget.EndsWith(sep) ? srcTarget : (srcTarget + sep);
        if (srcIsDir && dstTarget.StartsWith(srcPrefix, StringComparison.Ordinal))
        {
            PutErr(output, "invalid_argument", "cannot move directory into itself");
            return;
        }

        bool dstExists = Directory.Exists(dstTarget) || File.Exists(dstTarget);
        if (dstExists && !overwrite)
        {
            PutErr(output, "already_exists", "destination already exists");
            return;
        }

        try
        {
            if (srcIsDir)
            {
                Directory.Move(srcTarget, dstTarget);
            }
            else
            {
                if (overwrite && File.Exists(dstTarget))
                {
                    MethodInfo moveOverwrite = typeof(File).GetMethod("Move", new Type[] { typeof(string), typeof(string), typeof(bool) });
                    if (moveOverwrite != null)
                    {
                        moveOverwrite.Invoke(null, new object[] { srcTarget, dstTarget, true });
                    }
                    else
                    {
                        File.Replace(srcTarget, dstTarget, null);
                    }
                }
                else
                {
                    File.Move(srcTarget, dstTarget);
                }
            }
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", dstTarget);
        }
        catch (Exception ex)
        {
            Exception inner = (ex is TargetInvocationException && ex.InnerException != null) ? ex.InnerException : ex;
            PutErr(output, MapErrorCode(inner), inner.Message);
        }
    }

    private static void HandleCopy(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawSrc = ArgStr(args, "path", "");
        string rawDst = ArgStr(args, "new_path", ArgStr(args, "dest_path", ""));
        if (string.IsNullOrEmpty(rawSrc) || string.IsNullOrEmpty(rawDst))
        {
            PutErr(output, "invalid_argument", "path and new_path are required");
            return;
        }
        bool overwrite = ArgStr(args, "overwrite", "0") == "1";
        bool recursive = ArgStr(args, "recursive", "1") != "0";
        bool createParents = ArgStr(args, "create_parents", "0") == "1";

        string srcAbs = Path.GetFullPath(rawSrc);
        string dstAbs = Path.GetFullPath(rawDst);
        if (IsRootPath(srcAbs) || IsRootPath(dstAbs))
        {
            PutErr(output, "permission_denied", "refusing to copy root directory");
            return;
        }
        string srcParentRaw = Path.GetDirectoryName(srcAbs);
        string dstParentRaw = Path.GetDirectoryName(dstAbs);
        if (string.IsNullOrEmpty(srcParentRaw) || string.IsNullOrEmpty(dstParentRaw))
        {
            PutErr(output, "permission_denied", "refusing to copy root directory");
            return;
        }
        string srcParentReal = ResolveRealOrParent(srcParentRaw);
        string srcTarget = Path.Combine(srcParentReal, Path.GetFileName(srcAbs));
        string dstParentReal = ResolveRealOrParent(dstParentRaw);
        string dstTarget = Path.Combine(dstParentReal, Path.GetFileName(dstAbs));

        if (IsRootPath(srcTarget) || IsRootPath(dstTarget))
        {
            PutErr(output, "permission_denied", "refusing to copy root directory");
            return;
        }
        if (!IsWithinAllowedRoots(srcParentReal, allowedRoots) ||
            !IsWithinAllowedRoots(srcTarget, allowedRoots) ||
            !IsWithinAllowedRoots(dstParentReal, allowedRoots) ||
            !IsWithinAllowedRoots(dstTarget, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }

        bool srcIsLink = IsSymlinkPath(srcTarget);
        if (!srcIsLink && !Directory.Exists(srcTarget) && !File.Exists(srcTarget))
        {
            PutErr(output, "path_not_found", "source path not found");
            return;
        }
        string srcReal = srcTarget;
        if (srcIsLink)
        {
            if (IsDanglingSymlink(srcTarget) || (!File.Exists(srcTarget) && !Directory.Exists(srcTarget)))
            {
                PutErr(output, "permission_denied", "refusing unresolved symlink");
                return;
            }
            string resolvedLink = TryResolveLink(srcTarget);
            if (!string.IsNullOrEmpty(resolvedLink)) srcReal = resolvedLink;
            if (!IsWithinAllowedRoots(srcReal, allowedRoots))
            {
                PutErr(output, "permission_denied", "path outside allowed_roots");
                return;
            }
        }

        StringComparison cmp = (Path.DirectorySeparatorChar == '\\') ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        if (string.Equals(srcTarget, dstTarget, cmp) || string.Equals(srcReal, dstTarget, cmp))
        {
            PutErr(output, "invalid_argument", "source and destination are the same");
            return;
        }

        bool srcIsDir = Directory.Exists(srcReal);
        if (srcIsDir)
        {
            if (!recursive)
            {
                PutErr(output, "not_a_file", "source is a directory; set recursive=1");
                return;
            }
            string sep = Path.DirectorySeparatorChar.ToString();
            string p1 = srcTarget.EndsWith(sep) ? srcTarget : (srcTarget + sep);
            string p2 = srcReal.EndsWith(sep) ? srcReal : (srcReal + sep);
            if (dstTarget.StartsWith(p1, cmp) || dstTarget.StartsWith(p2, cmp))
            {
                PutErr(output, "invalid_argument", "cannot copy directory into itself");
                return;
            }
        }

        if (!Directory.Exists(dstParentReal))
        {
            if (File.Exists(dstParentReal))
            {
                PutErr(output, "not_a_directory", "destination parent is not a directory");
                return;
            }
            if (!createParents)
            {
                PutErr(output, "path_not_found", "destination parent directory does not exist");
                return;
            }
            try
            {
                Directory.CreateDirectory(dstParentReal);
                dstParentReal = ResolveRealOrParent(dstParentReal);
                if (!IsWithinAllowedRoots(dstParentReal, allowedRoots))
                {
                    PutErr(output, "permission_denied", "path outside allowed_roots");
                    return;
                }
                dstTarget = Path.Combine(dstParentReal, Path.GetFileName(dstAbs));
            }
            catch (Exception ex)
            {
                PutErr(output, MapErrorCode(ex), ex.Message);
                return;
            }
        }

        if (!overwrite && (Directory.Exists(dstTarget) || File.Exists(dstTarget) || IsSymlinkPath(dstTarget)))
        {
            PutErr(output, "already_exists", "destination already exists");
            return;
        }

        try
        {
            long[] stats = new long[3];
            string err = CopyTree(srcReal, dstTarget, overwrite, allowedRoots, stats);
            if (err != null)
            {
                int idx = err.IndexOf(':');
                PutErr(output, idx > 0 ? err.Substring(0, idx) : "io_error", idx > 0 ? err.Substring(idx + 1) : err);
                return;
            }
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", ResolveRealOrParent(dstTarget));
            PutStr(output, "copied_files", stats[0].ToString(CultureInfo.InvariantCulture));
            PutStr(output, "copied_dirs", stats[1].ToString(CultureInfo.InvariantCulture));
            PutStr(output, "bytes_copied", stats[2].ToString(CultureInfo.InvariantCulture));
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static string CopyTree(string src, string dst, bool overwrite, string allowedRoots, long[] stats)
    {
        if (stats[0] + stats[1] >= 50000L) return "payload_too_large:copy exceeds 50000 entry cap";
        if (IsSymlinkPath(src))
        {
            if (IsDanglingSymlink(src) || (!File.Exists(src) && !Directory.Exists(src)))
            {
                return "permission_denied:refusing unresolved symlink";
            }
            string real = TryResolveLink(src);
            if (string.IsNullOrEmpty(real)) real = src;
            if (!IsWithinAllowedRoots(real, allowedRoots))
            {
                return "permission_denied:path outside allowed_roots";
            }
            if (Directory.Exists(real))
            {
                return "permission_denied:refusing symlink directory during recursive copy";
            }
            src = real;
        }
        if (Directory.Exists(src))
        {
            bool dstLink = IsSymlinkPath(dst);
            if (dstLink)
            {
                if (!overwrite) return "already_exists:destination already exists";
                if (Directory.Exists(dst)) Directory.Delete(dst, false);
                else File.Delete(dst);
                Directory.CreateDirectory(dst);
            }
            else if (File.Exists(dst))
            {
                return "not_a_directory:destination is a file";
            }
            else if (!Directory.Exists(dst))
            {
                Directory.CreateDirectory(dst);
            }
            stats[1]++;
            string[] children = Directory.GetFileSystemEntries(src);
            for (int i = 0; i < children.Length; i++)
            {
                string child = children[i];
                string err = CopyTree(child, Path.Combine(dst, Path.GetFileName(child)), overwrite, allowedRoots, stats);
                if (err != null) return err;
            }
            return null;
        }
        if (!File.Exists(src)) return "not_a_file:unsupported source entry type";
        bool dstIsLink = IsSymlinkPath(dst);
        if (dstIsLink || File.Exists(dst) || Directory.Exists(dst))
        {
            if (!overwrite) return "already_exists:destination already exists";
            if (dstIsLink)
            {
                if (Directory.Exists(dst)) Directory.Delete(dst, false);
                else File.Delete(dst);
            }
            else if (Directory.Exists(dst))
            {
                return "not_a_file:destination is a directory";
            }
        }
        File.Copy(src, dst, true);
        FileInfo fi = new FileInfo(dst);
        stats[0]++;
        stats[2] += fi.Length;
        return null;
    }

    private static void HandleSetAttr(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }

        string modeRaw = ArgStr(args, "mode", "").Trim();
        string mtimeRaw = ArgStr(args, "mtime", "").Trim();
        string atimeRaw = ArgStr(args, "atime", "").Trim();
        bool hasMode = modeRaw.Length > 0;
        bool hasMtime = mtimeRaw.Length > 0;
        bool hasAtime = atimeRaw.Length > 0;
        int mode = 0;
        long mtime = 0;
        long atime = 0;
        if (hasMode && !TryParseModeArg(modeRaw, out mode))
        {
            PutErr(output, "invalid_argument", "mode must be an integer from 0 to 4095");
            return;
        }
        if (hasMtime && !TryParseUnixSecondsArg(mtimeRaw, out mtime))
        {
            PutErr(output, "invalid_argument", "mtime must be unix seconds >= 0");
            return;
        }
        if (hasAtime && !TryParseUnixSecondsArg(atimeRaw, out atime))
        {
            PutErr(output, "invalid_argument", "atime must be unix seconds >= 0");
            return;
        }
        if (!hasMode && !hasMtime && !hasAtime)
        {
            PutErr(output, "invalid_argument", "at least one of mode, mtime, or atime is required");
            return;
        }

        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        string resolved;
        try
        {
            resolved = ResolveRealOrParent(rawPath);
        }
        catch (Exception ex)
        {
            PutErr(output, "invalid_argument", ex.Message);
            return;
        }
        if (IsRootPath(resolved))
        {
            PutErr(output, "permission_denied", "refusing to modify root directory");
            return;
        }
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }
        bool isDir = Directory.Exists(resolved);
        if (!isDir && !File.Exists(resolved))
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            if (hasMtime)
            {
                DateTime mtimeUtc = UnixSecondsToUtc(mtime);
                if (isDir) Directory.SetLastWriteTimeUtc(resolved, mtimeUtc);
                else File.SetLastWriteTimeUtc(resolved, mtimeUtc);
            }
            if (hasAtime)
            {
                DateTime atimeUtc = UnixSecondsToUtc(atime);
                if (isDir) Directory.SetLastAccessTimeUtc(resolved, atimeUtc);
                else File.SetLastAccessTimeUtc(resolved, atimeUtc);
            }
            if (hasMode)
            {
                // .NET 3.5 cannot set POSIX permission bits portably. Best effort:
                // map the owner-write bit (0200) onto FileAttributes.ReadOnly. The
                // response reports the actual mode (-1 = unknown) rather than lying.
                FileAttributes attrs = File.GetAttributes(resolved);
                if ((mode & OwnerWriteBit) != 0) attrs = attrs & ~FileAttributes.ReadOnly;
                else attrs = attrs | FileAttributes.ReadOnly;
                File.SetAttributes(resolved, attrs);
            }

            int actualMode = GetModeBitsBestEffort(resolved);
            long actualMtime = ToUnixSec(isDir ? Directory.GetLastWriteTimeUtc(resolved) : File.GetLastWriteTimeUtc(resolved));
            long actualAtime = ToUnixSec(isDir ? Directory.GetLastAccessTimeUtc(resolved) : File.GetLastAccessTimeUtc(resolved));
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", resolved);
            PutStr(output, "mode", actualMode.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "mtime", actualMtime.ToString(CultureInfo.InvariantCulture));
            PutStr(output, "atime", actualAtime.ToString(CultureInfo.InvariantCulture));
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleDelete(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        bool recursive = ArgStr(args, "recursive", "0") == "1";

        string abs = Path.GetFullPath(rawPath);
        if (IsRootPath(abs))
        {
            PutErr(output, "permission_denied", "refusing to delete root directory");
            return;
        }
        string parentRaw = Path.GetDirectoryName(abs);
        if (string.IsNullOrEmpty(parentRaw))
        {
            PutErr(output, "permission_denied", "refusing to delete root directory");
            return;
        }
        string parentReal = ResolveRealOrParent(parentRaw);
        string target = Path.Combine(parentReal, Path.GetFileName(abs));
        if (IsRootPath(target))
        {
            PutErr(output, "permission_denied", "refusing to delete root directory");
            return;
        }
        if (!IsWithinAllowedRoots(parentReal, allowedRoots) || !IsWithinAllowedRoots(target, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }

        bool isLink = false;
        try
        {
            FileInfo lfi = new FileInfo(target);
            isLink = !string.IsNullOrEmpty(GetLinkTarget(lfi)) || ((File.GetAttributes(target) & FileAttributes.ReparsePoint) != 0);
        }
        catch { }

        bool isDir = Directory.Exists(target);
        bool isFile = File.Exists(target);
        if (!isDir && !isFile && !isLink)
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            if (isLink)
            {
                if (isDir) Directory.Delete(target, false);
                else File.Delete(target);
                PutStr(output, "ok", "1");
                PutStr(output, "resolved_path", target);
                PutStr(output, "deleted_count", "1");
                return;
            }
            if (isFile)
            {
                File.Delete(target);
                PutStr(output, "ok", "1");
                PutStr(output, "resolved_path", target);
                PutStr(output, "deleted_count", "1");
                return;
            }
            string[] entries = Directory.GetFileSystemEntries(target);
            if (entries.Length > 0 && !recursive)
            {
                PutErr(output, "dir_not_empty", "directory is not empty");
                return;
            }
            int cnt = CountTree(target);
            Directory.Delete(target, recursive);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", target);
            PutStr(output, "deleted_count", cnt.ToString());
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static int CountTree(string path)
    {
        if (!Directory.Exists(path)) return 1;
        int total = 1;
        try
        {
            foreach (string child in Directory.GetFileSystemEntries(path))
            {
                if (Directory.Exists(child)) total += CountTree(child);
                else total += 1;
            }
        }
        catch { }
        return total;
    }

    // ==================== Path & Symlink Helpers ====================

    private static string GetLinkTarget(FileSystemInfo info)
    {
        try
        {
            if (LinkTargetProp != null)
            {
                object v = LinkTargetProp.GetValue(info, null);
                if (v != null) return v.ToString();
            }
        }
        catch { }
        return "";
    }

    private static string GetImmediateLinkTarget(string fullPath)
    {
        if (LinkTargetProp == null || string.IsNullOrEmpty(fullPath)) return null;
        try
        {
            if (Directory.Exists(fullPath))
            {
                string dt = GetLinkTarget(new DirectoryInfo(fullPath));
                if (!string.IsNullOrEmpty(dt)) return dt;
            }
            string ft = GetLinkTarget(new FileInfo(fullPath));
            if (!string.IsNullOrEmpty(ft)) return ft;
            string dtFallback = GetLinkTarget(new DirectoryInfo(fullPath));
            if (!string.IsNullOrEmpty(dtFallback)) return dtFallback;
        }
        catch { }
        return null;
    }

    private static bool IsDanglingSymlink(string raw)
    {
        if (string.IsNullOrEmpty(raw)) return false;
        try
        {
            string abs = Path.GetFullPath(raw);
            string lt = GetImmediateLinkTarget(abs);
            if (!string.IsNullOrEmpty(lt))
            {
                return !File.Exists(abs) && !Directory.Exists(abs);
            }
            if (Path.DirectorySeparatorChar == '\\' && (File.GetAttributes(abs) & FileAttributes.ReparsePoint) != 0)
            {
                return TryGetFinalPathWindows(abs) == null;
            }
        }
        catch { }
        return false;
    }

    private static string StripWindowsDevicePrefix(string p)
    {
        if (string.IsNullOrEmpty(p)) return p;
        if (p.StartsWith("\\\\?\\UNC\\", StringComparison.OrdinalIgnoreCase) ||
            p.StartsWith("\\??\\UNC\\", StringComparison.OrdinalIgnoreCase))
        {
            return "\\\\" + p.Substring(8);
        }
        if (p.StartsWith("\\\\?\\", StringComparison.Ordinal) ||
            p.StartsWith("\\??\\", StringComparison.Ordinal))
        {
            return p.Substring(4);
        }
        return p;
    }

    private static string TryGetFinalPathWindows(string fullPath)
    {
        if (string.IsNullOrEmpty(fullPath)) return null;
        try
        {
            using (SafeFileHandle handle = CreateFileW(
                fullPath,
                0,
                WinFileShareAll,
                IntPtr.Zero,
                WinOpenExisting,
                WinFileFlagBackupSemantics,
                IntPtr.Zero))
            {
                if (handle == null || handle.IsInvalid) return null;
                StringBuilder sb = new StringBuilder(512);
                uint len = GetFinalPathNameByHandleW(handle, sb, (uint)sb.Capacity, 0);
                if (len >= (uint)sb.Capacity)
                {
                    sb = new StringBuilder((int)len + 2);
                    len = GetFinalPathNameByHandleW(handle, sb, (uint)sb.Capacity, 0);
                }
                if (len == 0 || len >= (uint)sb.Capacity) return null;
                string cleaned = StripWindowsDevicePrefix(sb.ToString(0, (int)len));
                return Path.GetFullPath(cleaned);
            }
        }
        catch
        {
            return null;
        }
    }

    private static string TryRealPathUnix(string fullPath)
    {
        if (string.IsNullOrEmpty(fullPath)) return null;
        IntPtr ptr = IntPtr.Zero;
        try
        {
            int utf8Len = Encoding.UTF8.GetByteCount(fullPath);
            byte[] pathBytes = new byte[utf8Len + 1];
            Encoding.UTF8.GetBytes(fullPath, 0, fullPath.Length, pathBytes, 0);
            ptr = RealPathUnix(pathBytes, IntPtr.Zero);
            if (ptr == IntPtr.Zero) return null;
            int len = 0;
            while (Marshal.ReadByte(ptr, len) != 0) len++;
            if (len == 0) return null;
            byte[] outBytes = new byte[len];
            Marshal.Copy(ptr, outBytes, 0, len);
            return Encoding.UTF8.GetString(outBytes);
        }
        catch
        {
            return null;
        }
        finally
        {
            if (ptr != IntPtr.Zero)
            {
                try { FreeUnix(ptr); } catch { }
            }
        }
    }

    private static string TryResolveNativeFinalPath(string fullPath)
    {
        if (Path.DirectorySeparatorChar == '\\') return TryGetFinalPathWindows(fullPath);
        return TryRealPathUnix(fullPath);
    }

    private static List<string> SplitRootAndParts(string fullPath, out string root)
    {
        string pathRoot = Path.GetPathRoot(fullPath);
        if (string.IsNullOrEmpty(pathRoot))
        {
            root = Path.DirectorySeparatorChar.ToString();
            pathRoot = "";
        }
        else if (Path.DirectorySeparatorChar == '\\')
        {
            if (pathRoot.Length == 2 && pathRoot[1] == ':') root = pathRoot + "\\";
            else root = pathRoot;
        }
        else
        {
            root = "/";
        }

        string rest = fullPath.Length > pathRoot.Length ? fullPath.Substring(pathRoot.Length) : "";
        string[] rawParts = rest.Split(new char[] { '/', '\\' }, StringSplitOptions.RemoveEmptyEntries);
        List<string> parts = new List<string>(rawParts.Length);
        for (int i = 0; i < rawParts.Length; i++) parts.Add(rawParts[i]);
        return parts;
    }

    private static string CombineLinkTarget(string linkParent, string linkTarget)
    {
        if (Path.DirectorySeparatorChar == '\\')
        {
            linkTarget = StripWindowsDevicePrefix(linkTarget);
            if (linkTarget.StartsWith("\\\\", StringComparison.Ordinal) ||
                (linkTarget.Length >= 3 && char.IsLetter(linkTarget[0]) && linkTarget[1] == ':' && (linkTarget[2] == '\\' || linkTarget[2] == '/')))
            {
                return Path.GetFullPath(linkTarget);
            }
            if (linkTarget.Length > 0 && (linkTarget[0] == '\\' || linkTarget[0] == '/'))
            {
                string driveRoot = Path.GetPathRoot(linkParent);
                if (!string.IsNullOrEmpty(driveRoot))
                {
                    return Path.GetFullPath(Path.Combine(driveRoot, linkTarget.TrimStart('\\', '/')));
                }
            }
        }
        else if (linkTarget.StartsWith("/", StringComparison.Ordinal))
        {
            return Path.GetFullPath(linkTarget);
        }

        if (string.IsNullOrEmpty(linkParent)) return Path.GetFullPath(linkTarget);
        return Path.GetFullPath(Path.Combine(linkParent, linkTarget));
    }

    private static string ResolveTopDownWithReflection(string abs)
    {
        string current;
        List<string> pending = SplitRootAndParts(abs, out current);
        int idx = 0;
        int hops = 0;
        bool parentExists = true;

        while (idx < pending.Count)
        {
            string part = pending[idx++];
            if (part.Length == 0 || part == ".") continue;
            if (part == "..")
            {
                string parent = Path.GetDirectoryName(current);
                if (!string.IsNullOrEmpty(parent)) current = parent;
                continue;
            }

            string next = Path.Combine(current, part);
            if (parentExists)
            {
                string linkTarget = GetImmediateLinkTarget(next);
                if (!string.IsNullOrEmpty(linkTarget) && hops < MaxSymlinkHops)
                {
                    hops++;
                    string linkParent = Path.GetDirectoryName(next);
                    if (string.IsNullOrEmpty(linkParent)) linkParent = current;
                    string resolvedTarget = CombineLinkTarget(linkParent, linkTarget);
                    string newRoot;
                    List<string> targetParts = SplitRootAndParts(resolvedTarget, out newRoot);
                    for (int r = idx; r < pending.Count; r++) targetParts.Add(pending[r]);
                    current = newRoot;
                    pending = targetParts;
                    idx = 0;
                    parentExists = true;
                    continue;
                }
                if (idx < pending.Count && !Directory.Exists(next))
                {
                    parentExists = false;
                }
            }

            current = next;
        }

        return Path.GetFullPath(current);
    }

    private static string TryResolveLink(string fullPath)
    {
        if (string.IsNullOrEmpty(fullPath)) return null;
        if (ResolveLinkTargetMethod != null && LinkTargetProp != null)
        {
            try
            {
                return ResolveTopDownWithReflection(Path.GetFullPath(fullPath));
            }
            catch { }
        }
        if (Directory.Exists(fullPath) || File.Exists(fullPath))
        {
            return TryResolveNativeFinalPath(fullPath);
        }
        return null;
    }

    private static string ResolveRealOrParent(string raw)
    {
        string abs = Path.GetFullPath(string.IsNullOrEmpty(raw) ? Environment.CurrentDirectory : raw);
        if (ResolveLinkTargetMethod != null && LinkTargetProp != null)
        {
            return ResolveTopDownWithReflection(abs);
        }
        if (Directory.Exists(abs) || File.Exists(abs))
        {
            string direct = TryResolveNativeFinalPath(abs);
            if (!string.IsNullOrEmpty(direct)) return direct;
        }

        List<string> tail = new List<string>();
        string cur = abs;
        while (true)
        {
            string parent = Path.GetDirectoryName(cur);
            if (string.IsNullOrEmpty(parent) || parent == cur) break;
            tail.Insert(0, Path.GetFileName(cur));
            cur = parent;
            if (Directory.Exists(cur) || File.Exists(cur))
            {
                string anc = TryResolveNativeFinalPath(cur);
                if (!string.IsNullOrEmpty(anc))
                {
                    string rebuilt = anc;
                    for (int i = 0; i < tail.Count; i++) rebuilt = Path.Combine(rebuilt, tail[i]);
                    return Path.GetFullPath(rebuilt);
                }
            }
        }
        return abs;
    }

    private static bool IsWithinAllowedRoots(string resolved, string allowedRootsRaw)
    {
        if (string.IsNullOrEmpty(allowedRootsRaw)) return true;
        string[] lines = allowedRootsRaw.Split('\n');
        List<string> roots = new List<string>();
        for (int i = 0; i < lines.Length; i++)
        {
            string t = lines[i].Trim();
            if (t.Length > 0) roots.Add(t);
        }
        if (roots.Count == 0) return true;
        StringComparison cmp = (Path.DirectorySeparatorChar == '\\') ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        string normTarget = TrimTrailingSep(resolved);
        for (int i = 0; i < roots.Count; i++)
        {
            string normRoot = TrimTrailingSep(ResolveRealOrParent(roots[i]));
            if (string.Equals(normTarget, normRoot, cmp)) return true;
            string prefix = (normRoot == "/" || normRoot.EndsWith(Path.DirectorySeparatorChar.ToString()))
                ? normRoot : (normRoot + Path.DirectorySeparatorChar);
            if (normTarget.StartsWith(prefix, cmp)) return true;
        }
        return false;
    }

    private static string TrimTrailingSep(string p)
    {
        if (string.IsNullOrEmpty(p)) return "/";
        while (p.Length > 1 && (p.EndsWith("/") || p.EndsWith("\\")))
        {
            if (p.Length == 3 && p[1] == ':') break;
            p = p.Substring(0, p.Length - 1);
        }
        return p;
    }

    private static bool IsRootPath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        string s = p.Replace('\\', '/');
        if (s == "/") return true;
        if (s.Length == 2 && char.IsLetter(s[0]) && s[1] == ':') return true;
        if (s.Length == 3 && char.IsLetter(s[0]) && s[1] == ':' && s[2] == '/') return true;
        return false;
    }

    private static bool IsValidUploadId(string s)
    {
        if (string.IsNullOrEmpty(s) || s.Length > 64) return false;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            bool ok = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
                || c == '.' || c == '_' || c == '-';
            if (!ok) return false;
        }
        return true;
    }

    private static bool DetectBinary(byte[] buf)
    {
        int n = Math.Min(buf.Length, 8192);
        if (n == 0) return false;
        int ctrl = 0;
        for (int i = 0; i < n; i++)
        {
            byte b = buf[i];
            if (b == 0) return true;
            if (b < 7 || (b > 13 && b < 32 && b != 27)) ctrl++;
        }
        return ((double)ctrl / (double)n) > 0.1;
    }

    private static int ReadExact(Stream s, byte[] buf, int offset, int count)
    {
        int total = 0;
        while (total < count)
        {
            int n = s.Read(buf, offset + total, count - total);
            if (n <= 0) break;
            total += n;
        }
        return total;
    }

    private static bool HasParentTraversalSegment(string rawPath)
    {
        if (string.IsNullOrEmpty(rawPath)) return false;
        string[] parts = rawPath.Split(new char[] { '/', '\\' });
        for (int i = 0; i < parts.Length; i++)
        {
            if (parts[i] == "..") return true;
        }
        return false;
    }

    private static string ComputeMd5Hex(byte[] data)
    {
        using (MD5 md5 = MD5.Create())
        {
            byte[] hash = md5.ComputeHash(data ?? new byte[0]);
            StringBuilder sb = new StringBuilder(hash.Length * 2);
            for (int i = 0; i < hash.Length; i++) sb.Append(hash[i].ToString("x2"));
            return sb.ToString();
        }
    }

    private static string ComputeNodeId()
    {
        try
        {
            string seed = (Environment.MachineName ?? "") + "|" + (Path.GetTempPath() ?? "");
            string hex = ComputeMd5Hex(Encoding.UTF8.GetBytes(seed));
            return hex.Length >= 16 ? hex.Substring(0, 16) : hex;
        }
        catch
        {
            return "";
        }
    }

    private static string HashFile(string path, string algo)
    {
        using (HashAlgorithm hasher = (algo == "md5") ? (HashAlgorithm)MD5.Create() : (HashAlgorithm)SHA256.Create())
        using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
        {
            byte[] hash = hasher.ComputeHash(fs);
            StringBuilder sb = new StringBuilder(hash.Length * 2);
            for (int i = 0; i < hash.Length; i++) sb.Append(hash[i].ToString("x2"));
            return sb.ToString();
        }
    }

    private static void TryDelete(string path)
    {
        try { if (File.Exists(path)) File.Delete(path); } catch { }
    }

    private static int GetModeBitsBestEffort(string path)
    {
        // .NET Framework 3.5 has no portable POSIX mode API. -1 means unknown; we
        // deliberately do not synthesize permission bits from FileAttributes.ReadOnly.
        return -1;
    }

    private static bool IsExecutableMode(int mode)
    {
        // 0111 octal = any execute bit set; unknown modes are never executable.
        return mode >= 0 && (mode & 0x49) != 0;
    }

    private static bool TryParseUnsignedDigits(string s, long max, out long value)
    {
        value = 0;
        if (string.IsNullOrEmpty(s)) return false;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c < '0' || c > '9') return false;
            value = value * 10 + (c - '0');
            if (value > max) return false;
        }
        return true;
    }

    private static bool TryParseModeArg(string s, out int mode)
    {
        long v;
        if (!TryParseUnsignedDigits(s, UnixModeMask, out v))
        {
            mode = 0;
            return false;
        }
        mode = (int)v;
        return true;
    }

    private static bool TryParseUnixSecondsArg(string s, out long seconds)
    {
        return TryParseUnsignedDigits(s, MaxUnixSeconds, out seconds);
    }

    private static DateTime UnixSecondsToUtc(long seconds)
    {
        return new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc).AddSeconds((double)seconds);
    }

    private static long ToUnixSec(DateTime utc)
    {
        return (long)(utc - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
    }

    private static string MapErrorCode(Exception ex)
    {
        if (ex is FileNotFoundException || ex is DirectoryNotFoundException) return "path_not_found";
        if (ex is UnauthorizedAccessException) return "permission_denied";
        string msg = (ex.Message ?? "").ToLowerInvariant();
        if (msg.IndexOf("permission") >= 0 || msg.IndexOf("denied") >= 0 || msg.IndexOf("read-only") >= 0) return "permission_denied";
        if (msg.IndexOf("not empty") >= 0) return "dir_not_empty";
        return "io_error";
    }

    private static long ToLong(byte[] value)
    {
        long parsed;
        return long.TryParse(Encoding.UTF8.GetString(value ?? new byte[0]), out parsed) ? parsed : 0;
    }

    private static Dictionary<string, byte[]> ToLegacy(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> result = new Dictionary<string, byte[]>();
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[]) result[pair.Key] = (byte[])pair.Value;
            else if (pair.Value is bool) result[pair.Key] = Encoding.ASCII.GetBytes((bool)pair.Value ? "1" : "0");
            else if (pair.Value is List<object>) result[pair.Key] = Encoding.UTF8.GetBytes(JoinList((List<object>)pair.Value, pair.Key == "allowed_roots" ? "\n" : ","));
            else if (pair.Value != null) result[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, System.Globalization.CultureInfo.InvariantCulture));
        }
        return result;
    }

    private static string JoinList(List<object> list, string sep)
    {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < list.Count; i++)
        {
            if (i > 0) sb.Append(sep);
            object item = list[i];
            if (item is byte[]) sb.Append(Encoding.UTF8.GetString((byte[])item));
            else if (item != null) sb.Append(Convert.ToString(item, System.Globalization.CultureInfo.InvariantCulture));
        }
        return sb.ToString();
    }

    private static string ArgStr(Dictionary<string, byte[]> a, string k, string def)
    {
        byte[] b;
        return a.TryGetValue(k, out b) && b != null && b.Length > 0 ? Encoding.UTF8.GetString(b) : def;
    }

    private static int ArgInt(Dictionary<string, byte[]> a, string k, int def)
    {
        int v;
        return int.TryParse(ArgStr(a, k, "").Trim(), out v) ? v : def;
    }

    private static long ArgLong(Dictionary<string, byte[]> a, string k, long def)
    {
        long v;
        return long.TryParse(ArgStr(a, k, "").Trim(), out v) ? v : def;
    }

    private static void PutStr(Dictionary<string, byte[]> output, string k, string v)
    {
        output[k] = Encoding.UTF8.GetBytes(v ?? "");
    }

    private static void PutErr(Dictionary<string, byte[]> output, string code, string msg)
    {
        PutStr(output, "ok", "0");
        PutStr(output, "error_code", code);
        PutStr(output, "error_message", msg ?? code);
    }

    private static string Js(string s)
    {
        if (s == null) return "\"\"";
        StringBuilder sb = new StringBuilder(s.Length + 4);
        sb.Append('"');
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c == '"') sb.Append("\\\"");
            else if (c == '\\') sb.Append("\\\\");
            else if (c == '\n') sb.Append("\\n");
            else if (c == '\r') sb.Append("\\r");
            else if (c == '\t') sb.Append("\\t");
            else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4"));
            else sb.Append(c);
        }
        return sb.Append('"').ToString();
    }
}
