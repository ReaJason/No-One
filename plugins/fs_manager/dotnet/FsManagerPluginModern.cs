#if !OS_UNIX && !OS_WINDOWS
#define OS_UNIX
#endif
#if OS_UNIX
#pragma warning disable CA1416
#endif

using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using Microsoft.Win32.SafeHandles;

public sealed class NoOnePlugin
{
    private const int MaxReadBytes = 512 * 1024;
    private const int MaxChunkBytes = 1024 * 1024;
    private const int UnixModeMask = 4095;
    private const int OwnerWriteBit = 128; // 0200 octal
    private const long MaxUnixSeconds = 253402300799L; // 9999-12-31T23:59:59Z
    private const int MaxSymlinkHops = 32;

#if OS_UNIX
    private const StringComparison PathCmp = StringComparison.Ordinal;
    private const UnixFileMode Mode0600 = UnixFileMode.UserRead | UnixFileMode.UserWrite;
    private const UnixFileMode Mode0644 = UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.GroupRead | UnixFileMode.OtherRead;
#elif OS_WINDOWS
    private const StringComparison PathCmp = StringComparison.OrdinalIgnoreCase;
#endif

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
        if (obj is not object[] ctx || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" && action != "stream") return false;
        if (ctx.Length < 3) return false;
        if (action == "stream")
        {
            if (ctx.Length < 4) return false;
            string target = ctx[1] as string;
            if (ctx[2] is not Dictionary<string, object> streamArgs || ctx[3] == null) return false;
            string actionArg = target == "fs.download" ? "download" : (target == "fs.upload" ? "upload" : "");
            if (actionArg.Length == 0) return false;
            streamArgs["action"] = actionArg;
            Dictionary<string, object> result = new Dictionary<string, object>();
            if (!Equals(new object[] { "exec", streamArgs, result })) return false;
            return ctx[3].Equals(new object[] { "data", result });
        }
        if (ctx[1] is Dictionary<string, object> nestedArgs && ctx[2] is Dictionary<string, object> nestedOutput)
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
        if (ctx[1] is Dictionary<string, byte[]> args && ctx[2] is Dictionary<string, byte[]> output)
        {
            RunExec(args, output);
            return true;
        }
        return false;
    }

    public override int GetHashCode() => 0x46534D47;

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

    private static bool TryResolveExistingFile(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output, out string resolved)
    {
        resolved = null;
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath))
        {
            PutErr(output, "invalid_argument", "path is required");
            return false;
        }
        if (IsDanglingSymlink(rawPath))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return false;
        }
        resolved = ResolveRealOrParent(rawPath);
        if (!IsWithinAllowedRoots(resolved, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return false;
        }
        if (Directory.Exists(resolved))
        {
            PutErr(output, "not_a_file", "path is a directory");
            return false;
        }
        if (!File.Exists(resolved))
        {
            PutErr(output, "path_not_found", "path not found");
            return false;
        }
        return true;
    }

    private static bool TryResolveNonRootTarget(string rawPath, string rootErrMsg, Dictionary<string, byte[]> output, out string parentReal, out string target)
    {
        parentReal = null;
        target = null;
        string abs = Path.GetFullPath(rawPath);
        string parentRaw = IsRootPath(abs) ? null : Path.GetDirectoryName(abs);
        if (string.IsNullOrEmpty(parentRaw))
        {
            PutErr(output, "permission_denied", rootErrMsg);
            return false;
        }
        parentReal = ResolveRealOrParent(parentRaw);
        target = Path.Combine(parentReal, Path.GetFileName(abs));
        if (IsRootPath(target))
        {
            PutErr(output, "permission_denied", rootErrMsg);
            return false;
        }
        return true;
    }

    private static void HandleList(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string rawPath = ArgStr(args, "path", "");
        if (string.IsNullOrEmpty(rawPath)) rawPath = Environment.CurrentDirectory;
        int page = Math.Max(1, ArgInt(args, "page", 1));
        int pageSize = Math.Clamp(ArgInt(args, "page_size", 100), 1, 500);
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
            bool isFile = File.Exists(resolved);
            PutErr(output, isFile ? "not_a_directory" : "path_not_found", isFile ? "path is not a directory" : "path not found");
            return;
        }

        FileSystemInfo[] items;
        try
        {
            items = new DirectoryInfo(resolved).GetFileSystemInfos();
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
                string symTarget = item.LinkTarget;
                bool isLink = symTarget != null || ((item.Attributes & FileAttributes.ReparsePoint) != 0);
                bool isDir = Directory.Exists(item.FullName);
                bool isFile = !isDir && File.Exists(item.FullName);
                string type = (isLink && !isDir && !isFile) ? "symlink" : (isDir ? "dir" : (isFile ? "file" : "other"));

                long sz = 0;
                long mt = 0;
                long at = 0;
                try
                {
                    if (isFile)
                    {
                        FileInfo fi = item as FileInfo ?? new FileInfo(item.FullName);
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
                try { writable = (item.Attributes & FileAttributes.ReadOnly) == 0; }
                catch { writable = false; }

                int modeBits = GetModeBitsBestEffort(item.FullName);
                entries.Add(new FsEntry
                {
                    Name = item.Name,
                    Path = item.FullName,
                    Type = type,
                    Size = sz,
                    Mtime = mt,
                    Mode = modeBits,
                    Atime = at,
                    Executable = IsExecutableMode(modeBits),
                    Readable = true,
                    Writable = writable,
                    SymlinkTarget = symTarget ?? ""
                });
            }
            catch { }
        }

        entries.Sort((a, b) =>
        {
            bool aDir = a.Type == "dir";
            bool bDir = b.Type == "dir";
            if (aDir != bDir) return aDir ? -1 : 1;
            int cmp = sortBy == "size" ? a.Size.CompareTo(b.Size)
                : (sortBy == "mtime" ? a.Mtime.CompareTo(b.Mtime) : string.CompareOrdinal(a.Name, b.Name));
            return cmp != 0 ? (desc ? -cmp : cmp) : string.CompareOrdinal(a.Name, b.Name);
        });

        int total = entries.Count;
        int start = (page - 1) * pageSize;
        int end = Math.Min(total, start + pageSize);

        using MemoryStream ms = new MemoryStream(Math.Max(64, end > start ? (end - start) * 96 : 16));
        using (Utf8JsonWriter w = new Utf8JsonWriter(ms))
        {
            w.WriteStartArray();
            if (start < total)
            {
                for (int i = start; i < end; i++)
                {
                    FsEntry e = entries[i];
                    w.WriteStartObject();
                    w.WriteString("name", e.Name);
                    w.WriteString("path", e.Path);
                    w.WriteString("type", e.Type);
                    w.WriteNumber("size", e.Size);
                    w.WriteNumber("mtime", e.Mtime);
                    w.WriteNumber("mode", e.Mode);
                    w.WriteNumber("atime", e.Atime);
                    w.WriteBoolean("executable", e.Executable);
                    w.WriteBoolean("readable", e.Readable);
                    w.WriteBoolean("writable", e.Writable);
                    w.WriteString("symlink_target", e.SymlinkTarget);
                    w.WriteEndObject();
                }
            }
            w.WriteEndArray();
        }

        string parentPath = !IsRootPath(resolved) ? (Directory.GetParent(resolved)?.FullName ?? "") : "";
        PutStr(output, "ok", "1");
        PutStr(output, "resolved_path", resolved);
        PutStr(output, "parent_path", parentPath);
        PutNum(output, "total", total);
        PutNum(output, "page", page);
        PutNum(output, "page_size", pageSize);
        PutStr(output, "has_more", end < total ? "1" : "0");
        output["entries"] = ms.ToArray();
    }

    private static void HandleRead(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        if (!TryResolveExistingFile(args, allowedRoots, output, out string resolved)) return;
        string mode = ArgStr(args, "mode", "bytes");

        try
        {
            using SafeFileHandle sfh = File.OpenHandle(resolved, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            long fileSize = RandomAccess.GetLength(sfh);

            if (mode == "lines")
            {
                int startLine = Math.Max(1, ArgInt(args, "start_line", 1));
                int maxLines = Math.Clamp(ArgInt(args, "limit", 200), 1, 1000);

                byte[] probe = ReadSliceAt(sfh, 0, (int)Math.Min(8192L, fileSize));
                if (DetectBinary(probe))
                {
                    PutReadResult(output, resolved, fileSize, 0, probe.Length, probe.Length >= fileSize, true, probe);
                    return;
                }

                using MemoryStream result = new MemoryStream();
                using MemoryStream lineBuf = new MemoryStream();
                byte[] ioBuf = new byte[65536];
                long pos = 0;
                int curLine = 1;
                int linesRead = 0;
                bool hitCap = false;
                bool streamEof = false;
                int n;
                while (!hitCap && linesRead < maxLines && (n = RandomAccess.Read(sfh, ioBuf, pos)) > 0)
                {
                    pos += n;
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
                                    if (i == n - 1 && pos >= fileSize) streamEof = true;
                                    break;
                                }
                            }
                            curLine++;
                            lineBuf.SetLength(0);
                        }
                    }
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

                PutReadResult(output, resolved, fileSize, startLine, startLine + linesRead, !hitCap && streamEof, false, result.ToArray());
                return;
            }

            long offset = ArgLong(args, "offset", 0);
            int limit = Math.Clamp(ArgInt(args, "limit", 64 * 1024), 1, MaxReadBytes);
            if (offset < 0 || offset > fileSize)
            {
                PutErr(output, "invalid_range", "offset out of range");
                return;
            }
            byte[] content = ReadSliceAt(sfh, offset, (int)Math.Min((long)limit, fileSize - offset));
            bool isBin = DetectBinary(content) || (offset > 0 && fileSize > 0 && DetectBinary(ReadSliceAt(sfh, 0, (int)Math.Min(8192L, fileSize))));
            long nextOffset = offset + content.Length;
            PutReadResult(output, resolved, fileSize, offset, nextOffset, nextOffset >= fileSize, isBin, content);
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void PutReadResult(Dictionary<string, byte[]> output, string resolved, long fileSize, long offset, long nextOffset, bool eof, bool isBin, byte[] content)
    {
        PutStr(output, "ok", "1");
        PutStr(output, "resolved_path", resolved);
        PutNum(output, "file_size", fileSize);
        PutNum(output, "offset", offset);
        PutNum(output, "next_offset", nextOffset);
        PutStr(output, "eof", eof ? "1" : "0");
        PutStr(output, "is_binary", isBin ? "1" : "0");
        PutStr(output, "encoding", isBin ? "binary" : "utf-8");
        output["content"] = content;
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
        if (!args.TryGetValue("content", out byte[] content) || content == null) content = Array.Empty<byte>();
        if (content.Length > MaxReadBytes)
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
        bool existed = File.Exists(resolved);
        if (existed && !overwrite)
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
            try { Directory.CreateDirectory(parent); }
            catch (Exception ex)
            {
                PutErr(output, MapErrorCode(ex), ex.Message);
                return;
            }
        }

        try
        {
#if OS_UNIX
            UnixFileMode targetMode = GetTargetUnixMode(resolved, existed);
            string tmpWrite = Path.Combine(string.IsNullOrEmpty(parent) ? "." : parent, ".fs-write-" + Guid.NewGuid().ToString("N") + ".tmp");
            bool committed = false;
            try
            {
                WritePrivateFile(tmpWrite, content, FileMode.CreateNew);
                File.Move(tmpWrite, resolved, overwrite);
                TrySetUnixMode(resolved, targetMode);
                committed = true;
            }
            catch
            {
                TryDelete(tmpWrite);
                if (!existed) throw;
            }
            if (!committed)
            {
                File.WriteAllBytes(resolved, content);
                TrySetUnixMode(resolved, targetMode);
            }
#else
            File.WriteAllBytes(resolved, content);
#endif
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", ResolveRealOrParent(resolved));
            PutNum(output, "bytes_written", content.Length);
            PutNum(output, "mtime", ToUnixSec(File.GetLastWriteTimeUtc(resolved)));
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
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
            PutNum(output, "received_bytes", pfi.Length);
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
        if (!args.TryGetValue("chunk", out byte[] chunk) || chunk == null) chunk = Array.Empty<byte>();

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
            if (!int.TryParse(chunkLenRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out int expectedChunkLen)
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
                    try { Directory.CreateDirectory(parent); }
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
                    try { Directory.CreateDirectory(resolvedStagingDir); }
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
                if (inPlace)
                {
                    using (FileStream fs = new FileStream(resolved, FileMode.Create, FileAccess.Write, FileShare.None))
                    {
                        if (chunk.Length > 0) fs.Write(chunk, 0, chunk.Length);
                    }
                }
                else
                {
#if OS_UNIX
                    WritePrivateFile(tmpPath, chunk, FileMode.Create);
#else
                    using (FileStream fs = new FileStream(tmpPath, FileMode.Create, FileAccess.Write, FileShare.None))
                    {
                        if (chunk.Length > 0) fs.Write(chunk, 0, chunk.Length);
                    }
#endif
                }
            }
            else
            {
                if (!File.Exists(tmpPath))
                {
                    PutErr(output, "invalid_range", "upload session not found");
                    return;
                }
                long curLen = new FileInfo(tmpPath).Length;
                if (curLen != offset)
                {
                    PutErr(output, "invalid_range", "expected offset " + curLen + ", got " + offset);
                    return;
                }
#if OS_UNIX
                if (!inPlace) TrySetUnixMode(tmpPath, Mode0600);
#endif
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
                PutNum(output, "received_bytes", received);
                PutStr(output, "finished", "0");
                PutStr(output, "node_id", nodeId);
                return;
            }

            string algo = checksumAlgoReq;
            if (string.IsNullOrEmpty(algo) || (algo == "none" && (!string.IsNullOrEmpty(expectedSha) || !string.IsNullOrEmpty(expectedMd5))))
            {
                algo = (!string.IsNullOrEmpty(expectedMd5) && string.IsNullOrEmpty(expectedSha)) ? "md5" : "sha256";
            }
            else if (algo != "none" && algo != "md5" && algo != "sha256")
            {
                TryDelete(tmpPath);
                PutErr(output, "invalid_argument", "unsupported checksum_algo: " + algo);
                return;
            }

            string actualDigest = "";
            if (algo == "sha256" || algo == "md5")
            {
                actualDigest = HashFile(tmpPath, algo);
                string expected = algo == "sha256" ? expectedSha : expectedMd5;
                if (!string.IsNullOrEmpty(expected) && actualDigest != expected)
                {
                    TryDelete(tmpPath);
                    PutErr(output, "checksum_mismatch", "expected " + expected + ", got " + actualDigest);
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
                bool existed = File.Exists(resolved);
                if (!overwrite && existed)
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

#if OS_UNIX
                UnixFileMode targetMode = GetTargetUnixMode(resolved, existed);
#endif
                try
                {
                    File.Move(tmpPath, resolved, overwrite);
                }
                catch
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
#if OS_UNIX
                        TrySetUnixMode(localTmp, Mode0600);
#endif
                        File.Move(localTmp, resolved, overwrite);
                        TryDelete(tmpPath);
                    }
                    catch (Exception moveEx)
                    {
                        TryDelete(localTmp);
                        TryDelete(tmpPath);
                        PutErr(output, MapErrorCode(moveEx), moveEx.Message);
                        return;
                    }
                }

#if OS_UNIX
                TrySetUnixMode(resolved, targetMode);
#endif
            }

            long appliedMtime = 0;
            bool hasAppliedMtime = false;
            string mtimeRaw = ArgStr(args, "mtime", "").Trim();
            if (mtimeRaw.Length > 0)
            {
                if (long.TryParse(mtimeRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out long parsedMtime)
                    && parsedMtime > 0 && parsedMtime <= MaxUnixSeconds)
                {
                    try
                    {
                        File.SetLastWriteTimeUtc(resolved, DateTimeOffset.FromUnixTimeSeconds(parsedMtime).UtcDateTime);
                        appliedMtime = ToUnixSec(File.GetLastWriteTimeUtc(resolved));
                        hasAppliedMtime = true;
                    }
                    catch { }
                }
            }

            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", ResolveRealOrParent(resolved));
            PutNum(output, "received_bytes", received);
            PutStr(output, "finished", "1");
            PutStr(output, "checksum_algo", algo);
            PutStr(output, "node_id", nodeId);
            if (hasAppliedMtime)
            {
                PutNum(output, "mtime", appliedMtime);
            }
            if (!string.IsNullOrEmpty(actualDigest))
            {
                PutStr(output, algo, actualDigest);
                PutStr(output, "checksum", actualDigest);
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
        if (!TryResolveExistingFile(args, allowedRoots, output, out string resolved)) return;
        long offset = ArgLong(args, "offset", 0);
        int chunkSize = Math.Clamp(ArgInt(args, "chunk_size", 256 * 1024), 1, MaxChunkBytes);
        bool withSha = ArgStr(args, "with_sha256", "0") == "1";
        bool withMd5 = ArgStr(args, "with_md5", "0") == "1";
        bool withChunkMd5 = ArgStr(args, "with_chunk_md5", "0") == "1";

        try
        {
            using SafeFileHandle sfh = File.OpenHandle(resolved, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
            long fileSize = RandomAccess.GetLength(sfh);
            long mtime = ToUnixSec(File.GetLastWriteTimeUtc(resolved));
            if (offset < 0 || offset > fileSize)
            {
                PutErr(output, "invalid_range", "offset out of range");
                return;
            }
            byte[] chunk = ReadSliceAt(sfh, offset, (int)Math.Min((long)chunkSize, fileSize - offset));
            long nextOffset = offset + chunk.Length;
            bool eof = nextOffset >= fileSize;
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", resolved);
            PutNum(output, "file_size", fileSize);
            PutNum(output, "mtime", mtime);
            PutNum(output, "offset", offset);
            PutNum(output, "next_offset", nextOffset);
            PutStr(output, "eof", eof ? "1" : "0");
            PutNum(output, "chunk_len", chunk.Length);
            if (withChunkMd5) PutStr(output, "chunk_md5", ComputeMd5Hex(chunk));
            output["chunk"] = chunk;
            if (eof)
            {
                if (withSha) PutStr(output, "sha256", HashFile(resolved, "sha256"));
                if (withMd5) PutStr(output, "md5", HashFile(resolved, "md5"));
            }
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
        }
    }

    private static void HandleHash(Dictionary<string, byte[]> args, string allowedRoots, Dictionary<string, byte[]> output)
    {
        string algo = ArgStr(args, "algo", "sha256").ToLowerInvariant();
        if (string.IsNullOrEmpty(ArgStr(args, "path", "")))
        {
            PutErr(output, "invalid_argument", "path is required");
            return;
        }
        if (IsDanglingSymlink(ArgStr(args, "path", "")))
        {
            PutErr(output, "permission_denied", "refusing unresolved symlink");
            return;
        }
        if (algo != "sha256" && algo != "md5")
        {
            PutErr(output, "invalid_argument", "unsupported checksum algo: " + algo);
            return;
        }
        if (!TryResolveExistingFile(args, allowedRoots, output, out string resolved)) return;
        try
        {
            FileInfo fi = new FileInfo(resolved);
            string digest = HashFile(resolved, algo);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", resolved);
            PutNum(output, "file_size", fi.Length);
            PutNum(output, "mtime", ToUnixSec(fi.LastWriteTimeUtc));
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
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", ResolveRealOrParent(resolved));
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

        if (!TryResolveNonRootTarget(rawSrc, "refusing to rename root directory", output, out string srcParentReal, out string srcTarget) ||
            !TryResolveNonRootTarget(rawDst, "refusing to rename root directory", output, out string dstParentReal, out string dstTarget))
        {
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
        if (!srcIsDir && !File.Exists(srcTarget) && !IsSymlinkPath(srcTarget))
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
        string srcPrefix = srcTarget.EndsWith(sep, StringComparison.Ordinal) ? srcTarget : (srcTarget + sep);
        if (srcIsDir && dstTarget.StartsWith(srcPrefix, PathCmp))
        {
            PutErr(output, "invalid_argument", "cannot move directory into itself");
            return;
        }
        if (!overwrite && (Directory.Exists(dstTarget) || File.Exists(dstTarget) || IsSymlinkPath(dstTarget)))
        {
            PutErr(output, "already_exists", "destination already exists");
            return;
        }

        try
        {
            if (srcIsDir) Directory.Move(srcTarget, dstTarget);
            else File.Move(srcTarget, dstTarget, overwrite);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", dstTarget);
        }
        catch (Exception ex)
        {
            PutErr(output, MapErrorCode(ex), ex.Message);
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

        if (!TryResolveNonRootTarget(rawSrc, "refusing to copy root directory", output, out string srcParentReal, out string srcTarget) ||
            !TryResolveNonRootTarget(rawDst, "refusing to copy root directory", output, out string dstParentReal, out string dstTarget))
        {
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
            srcReal = TryResolveLink(srcTarget) ?? srcTarget;
            if (!IsWithinAllowedRoots(srcReal, allowedRoots))
            {
                PutErr(output, "permission_denied", "path outside allowed_roots");
                return;
            }
        }
        if (string.Equals(srcTarget, dstTarget, PathCmp) || string.Equals(srcReal, dstTarget, PathCmp))
        {
            PutErr(output, "invalid_argument", "source and destination are the same");
            return;
        }
        if (Directory.Exists(srcReal))
        {
            if (!recursive)
            {
                PutErr(output, "not_a_file", "source is a directory; set recursive=1");
                return;
            }
            string sep = Path.DirectorySeparatorChar.ToString();
            string p1 = srcTarget.EndsWith(sep, StringComparison.Ordinal) ? srcTarget : (srcTarget + sep);
            string p2 = srcReal.EndsWith(sep, StringComparison.Ordinal) ? srcReal : (srcReal + sep);
            if (dstTarget.StartsWith(p1, PathCmp) || dstTarget.StartsWith(p2, PathCmp))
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
                dstTarget = Path.Combine(dstParentReal, Path.GetFileName(dstTarget));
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
            PutNum(output, "copied_files", stats[0]);
            PutNum(output, "copied_dirs", stats[1]);
            PutNum(output, "bytes_copied", stats[2]);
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
            if (IsDanglingSymlink(src) || (!File.Exists(src) && !Directory.Exists(src))) return "permission_denied:refusing unresolved symlink";
            string real = TryResolveLink(src) ?? src;
            if (!IsWithinAllowedRoots(real, allowedRoots)) return "permission_denied:path outside allowed_roots";
            if (Directory.Exists(real)) return "permission_denied:refusing symlink directory during recursive copy";
            src = real;
        }
        if (Directory.Exists(src))
        {
            if (IsSymlinkPath(dst))
            {
                if (!overwrite) return "already_exists:destination already exists";
                if (Directory.Exists(dst)) Directory.Delete(dst, false);
                else File.Delete(dst);
                Directory.CreateDirectory(dst);
            }
            else if (File.Exists(dst)) return "not_a_directory:destination is a file";
            else if (!Directory.Exists(dst)) Directory.CreateDirectory(dst);
            stats[1]++;
            foreach (string child in Directory.GetFileSystemEntries(src))
            {
                string err = CopyTree(child, Path.Combine(dst, Path.GetFileName(child)), overwrite, allowedRoots, stats);
                if (err != null) return err;
            }
            return null;
        }
        if (!File.Exists(src)) return "not_a_file:unsupported source entry type";
        bool dstLink = IsSymlinkPath(dst);
        if (dstLink || File.Exists(dst) || Directory.Exists(dst))
        {
            if (!overwrite) return "already_exists:destination already exists";
            if (dstLink)
            {
                if (Directory.Exists(dst)) Directory.Delete(dst, false);
                else File.Delete(dst);
            }
            else if (Directory.Exists(dst)) return "not_a_file:destination is a directory";
        }
        File.Copy(src, dst, true);
        stats[0]++;
        stats[2] += new FileInfo(dst).Length;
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
        bool exists = isDir || File.Exists(resolved);
        if (!exists)
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            if (hasMtime)
            {
                DateTime mtimeUtc = DateTimeOffset.FromUnixTimeSeconds(mtime).UtcDateTime;
                if (isDir) Directory.SetLastWriteTimeUtc(resolved, mtimeUtc);
                else File.SetLastWriteTimeUtc(resolved, mtimeUtc);
            }
            if (hasAtime)
            {
                DateTime atimeUtc = DateTimeOffset.FromUnixTimeSeconds(atime).UtcDateTime;
                if (isDir) Directory.SetLastAccessTimeUtc(resolved, atimeUtc);
                else File.SetLastAccessTimeUtc(resolved, atimeUtc);
            }
            if (hasMode)
            {
                ApplyModeBits(resolved, mode);
            }

            int actualMode = GetModeBitsBestEffort(resolved);
#if OS_UNIX
            if (hasMode && actualMode != mode)
            {
                PutErr(output, "io_error", "requested mode was not applied: requested " + mode + ", actual " + actualMode);
                return;
            }
#endif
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

        if (!TryResolveNonRootTarget(rawPath, "refusing to delete root directory", output, out string parentReal, out string target))
        {
            return;
        }
        if (!IsWithinAllowedRoots(parentReal, allowedRoots) || !IsWithinAllowedRoots(target, allowedRoots))
        {
            PutErr(output, "permission_denied", "path outside allowed_roots");
            return;
        }

        bool isLink = IsSymlinkPath(target);
        bool isDir = Directory.Exists(target);
        bool isFile = File.Exists(target);
        if (!isDir && !isFile && !isLink)
        {
            PutErr(output, "path_not_found", "path not found");
            return;
        }

        try
        {
            if (isLink || isFile)
            {
                if (isLink && isDir) Directory.Delete(target, false);
                else File.Delete(target);
                PutStr(output, "ok", "1");
                PutStr(output, "resolved_path", target);
                PutStr(output, "deleted_count", "1");
                return;
            }
            if (!recursive && Directory.GetFileSystemEntries(target).Length > 0)
            {
                PutErr(output, "dir_not_empty", "directory is not empty");
                return;
            }
            int cnt = CountTree(target);
            Directory.Delete(target, recursive);
            PutStr(output, "ok", "1");
            PutStr(output, "resolved_path", target);
            PutNum(output, "deleted_count", cnt);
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
                total += Directory.Exists(child) ? CountTree(child) : 1;
            }
        }
        catch { }
        return total;
    }

    private static int GetModeBitsBestEffort(string path)
    {
#if OS_UNIX
        try
        {
            return ((int)File.GetUnixFileMode(path)) & UnixModeMask;
        }
        catch (PlatformNotSupportedException) { return -1; }
        catch (IOException) { return -1; }
        catch (UnauthorizedAccessException) { return -1; }
        catch (Exception) { return -1; }
#else
        // Windows does not expose POSIX permission bits through .NET; report unknown.
        return -1;
#endif
    }

    private static bool IsExecutableMode(int mode)
    {
        // 0111 octal = any execute bit set; unknown modes are never executable.
        return mode >= 0 && (mode & 0x49) != 0;
    }

    private static void ApplyModeBits(string path, int mode)
    {
#if OS_UNIX
        // UnixFileMode flag values match the POSIX mode bit values.
        File.SetUnixFileMode(path, (UnixFileMode)(mode & UnixModeMask));
#else
        // Windows has no POSIX permission bits. Best-effort fallback: map the
        // owner-write bit (0200) onto FileAttributes.ReadOnly. The response
        // reports mode -1 (unknown) because exact bits cannot be represented.
        FileAttributes attrs = File.GetAttributes(path);
        if ((mode & OwnerWriteBit) != 0) attrs = attrs & ~FileAttributes.ReadOnly;
        else attrs = attrs | FileAttributes.ReadOnly;
        File.SetAttributes(path, attrs);
#endif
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

#if OS_UNIX
    private static void WritePrivateFile(string path, byte[] data, FileMode mode)
    {
        FileStreamOptions opts = new FileStreamOptions
        {
            Mode = mode,
            Access = FileAccess.Write,
            Share = FileShare.None,
            UnixCreateMode = Mode0600
        };
        using (FileStream fs = new FileStream(path, opts))
        {
            if (data.Length > 0) fs.Write(data, 0, data.Length);
        }
        File.SetUnixFileMode(path, Mode0600);
    }

    private static UnixFileMode GetTargetUnixMode(string path, bool existed)
    {
        if (existed)
        {
            try { return File.GetUnixFileMode(path); } catch { }
        }
        return Mode0644;
    }

    private static void TrySetUnixMode(string path, UnixFileMode mode)
    {
        try { File.SetUnixFileMode(path, mode); } catch { }
    }
#endif

    private static byte[] ReadSliceAt(SafeFileHandle sfh, long offset, int count)
    {
        if (count <= 0) return Array.Empty<byte>();
        byte[] buf = new byte[count];
        int total = 0;
        while (total < count)
        {
            int n = RandomAccess.Read(sfh, buf.AsSpan(total, count - total), offset + total);
            if (n <= 0) break;
            total += n;
        }
        if (total == count) return buf;
        byte[] trimmed = new byte[total];
        Buffer.BlockCopy(buf, 0, trimmed, 0, total);
        return trimmed;
    }

    private static string GetImmediateLinkTarget(string fullPath)
    {
        if (string.IsNullOrEmpty(fullPath)) return null;
        try
        {
            if (Directory.Exists(fullPath))
            {
                string dt = new DirectoryInfo(fullPath).LinkTarget;
                if (!string.IsNullOrEmpty(dt)) return dt;
            }
            string ft = new FileInfo(fullPath).LinkTarget;
            if (!string.IsNullOrEmpty(ft)) return ft;
            string dtFallback = new DirectoryInfo(fullPath).LinkTarget;
            if (!string.IsNullOrEmpty(dtFallback)) return dtFallback;
        }
        catch { }
        return null;
    }

    private static bool IsSymlinkPath(string fullPath)
    {
        try
        {
            if (GetImmediateLinkTarget(fullPath) != null) return true;
            if (File.Exists(fullPath) || Directory.Exists(fullPath))
            {
                return (File.GetAttributes(fullPath) & FileAttributes.ReparsePoint) != 0;
            }
        }
        catch { }
        return false;
    }

    private static bool IsDanglingSymlink(string raw)
    {
        if (string.IsNullOrEmpty(raw)) return false;
        try
        {
            string abs = Path.GetFullPath(raw);
            if (GetImmediateLinkTarget(abs) != null)
            {
                return !File.Exists(abs) && !Directory.Exists(abs);
            }
        }
        catch { }
        return false;
    }

    private static List<string> SplitRootAndParts(string fullPath, out string root)
    {
        string pathRoot = Path.GetPathRoot(fullPath);
        if (string.IsNullOrEmpty(pathRoot))
        {
            root = Path.DirectorySeparatorChar.ToString();
            pathRoot = "";
        }
#if OS_WINDOWS
        else
        {
            root = (pathRoot.Length == 2 && pathRoot[1] == ':') ? (pathRoot + "\\") : pathRoot;
        }
#else
        else
        {
            root = "/";
        }
#endif
        string rest = fullPath.Length > pathRoot.Length ? fullPath.Substring(pathRoot.Length) : "";
        string[] rawParts = rest.Split(new[] { '/', '\\' }, StringSplitOptions.RemoveEmptyEntries);
        List<string> parts = new List<string>(rawParts.Length);
        for (int i = 0; i < rawParts.Length; i++) parts.Add(rawParts[i]);
        return parts;
    }

    private static string CombineLinkTarget(string linkParent, string linkTarget)
    {
#if OS_WINDOWS
        if (linkTarget.StartsWith("\\\\?\\UNC\\", StringComparison.OrdinalIgnoreCase) ||
            linkTarget.StartsWith("\\??\\UNC\\", StringComparison.OrdinalIgnoreCase))
        {
            linkTarget = "\\\\" + linkTarget.Substring(8);
        }
        else if (linkTarget.StartsWith("\\\\?\\", StringComparison.Ordinal) ||
                 linkTarget.StartsWith("\\??\\", StringComparison.Ordinal))
        {
            linkTarget = linkTarget.Substring(4);
        }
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
#else
        if (linkTarget.StartsWith("/", StringComparison.Ordinal))
        {
            return Path.GetFullPath(linkTarget);
        }
#endif
        if (string.IsNullOrEmpty(linkParent)) return Path.GetFullPath(linkTarget);
        return Path.GetFullPath(Path.Combine(linkParent, linkTarget));
    }

    private static string TryResolveLink(string fullPath)
    {
        if (string.IsNullOrEmpty(fullPath)) return null;
        try
        {
            return ResolveRealOrParent(fullPath);
        }
        catch
        {
            return null;
        }
    }

    private static string ResolveRealOrParent(string raw)
    {
        string abs = Path.GetFullPath(string.IsNullOrEmpty(raw) ? Environment.CurrentDirectory : raw);
        List<string> pending = SplitRootAndParts(abs, out string current);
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
                    List<string> targetParts = SplitRootAndParts(resolvedTarget, out string newRoot);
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

    private static bool IsWithinAllowedRoots(string resolved, string allowedRootsRaw)
    {
        if (string.IsNullOrEmpty(allowedRootsRaw)) return true;
        string[] lines = allowedRootsRaw.Split('\n');
        bool hasAny = false;
        string normTarget = TrimTrailingSep(resolved);
        for (int i = 0; i < lines.Length; i++)
        {
            string t = lines[i].Trim();
            if (t.Length == 0) continue;
            hasAny = true;
            string normRoot = TrimTrailingSep(ResolveRealOrParent(t));
            if (string.Equals(normTarget, normRoot, PathCmp)) return true;
            string prefix = normRoot.EndsWith(Path.DirectorySeparatorChar)
                ? normRoot : (normRoot + Path.DirectorySeparatorChar);
            if (normTarget.StartsWith(prefix, PathCmp)) return true;
        }
        return !hasAny;
    }

#if OS_UNIX
    private static string TrimTrailingSep(string p)
    {
        if (string.IsNullOrEmpty(p)) return "/";
        while (p.Length > 1 && p[p.Length - 1] == '/') p = p.Substring(0, p.Length - 1);
        return p;
    }

    private static bool IsRootPath(string p) => !string.IsNullOrEmpty(p) && TrimTrailingSep(p) == "/";
#elif OS_WINDOWS
    private static string TrimTrailingSep(string p)
    {
        if (string.IsNullOrEmpty(p)) return "\\";
        while (p.Length > 1 && (p[p.Length - 1] == '\\' || p[p.Length - 1] == '/'))
        {
            if (p.Length == 3 && char.IsLetter(p[0]) && p[1] == ':') break;
            p = p.Substring(0, p.Length - 1);
        }
        return p;
    }

    private static bool IsRootPath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        if (p == "/" || p == "\\") return true;
        if (p.Length == 2 && char.IsLetter(p[0]) && p[1] == ':') return true;
        if (p.Length == 3 && char.IsLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')) return true;
        string root = Path.GetPathRoot(p);
        return !string.IsNullOrEmpty(root) && string.Equals(TrimTrailingSep(p), TrimTrailingSep(root), StringComparison.OrdinalIgnoreCase);
    }
#endif

    private static bool IsValidUploadId(string s)
    {
        if (string.IsNullOrEmpty(s) || s.Length > 64) return false;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (!((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'))
                return false;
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
        return ((double)ctrl / n) > 0.1;
    }

    private static bool HasParentTraversalSegment(string rawPath)
    {
        if (string.IsNullOrEmpty(rawPath)) return false;
        string[] parts = rawPath.Split(new[] { '/', '\\' });
        for (int i = 0; i < parts.Length; i++)
        {
            if (parts[i] == "..") return true;
        }
        return false;
    }

    private static string ComputeMd5Hex(byte[] data) =>
        Convert.ToHexString(MD5.HashData(data ?? Array.Empty<byte>())).ToLowerInvariant();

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
        using FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
        byte[] hash = algo == "md5" ? MD5.HashData(fs) : SHA256.HashData(fs);
        return Convert.ToHexString(hash).ToLowerInvariant();
    }

    private static void TryDelete(string path)
    {
        try { if (File.Exists(path)) File.Delete(path); } catch { }
    }

    private static long ToUnixSec(DateTime utc)
    {
        try { return DateTimeOffset.FromFileTime(utc.ToFileTimeUtc()).ToUnixTimeSeconds(); }
        catch { return new DateTimeOffset(DateTime.SpecifyKind(utc, DateTimeKind.Utc)).ToUnixTimeSeconds(); }
    }

    private static string MapErrorCode(Exception ex)
    {
        if (ex is FileNotFoundException || ex is DirectoryNotFoundException) return "path_not_found";
        if (ex is UnauthorizedAccessException) return "permission_denied";
        string msg = (ex.Message ?? "").ToLowerInvariant();
        if (msg.Contains("permission") || msg.Contains("denied") || msg.Contains("read-only")) return "permission_denied";
        if (msg.Contains("not empty")) return "dir_not_empty";
        return "io_error";
    }

    private static long ToLong(byte[] value) =>
        long.TryParse(Encoding.UTF8.GetString(value ?? Array.Empty<byte>()), NumberStyles.Integer, CultureInfo.InvariantCulture, out long parsed) ? parsed : 0;

    private static Dictionary<string, byte[]> ToLegacy(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> result = new Dictionary<string, byte[]>(input.Count);
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[] bytes) result[pair.Key] = bytes;
            else if (pair.Value is bool flag) result[pair.Key] = flag ? new byte[] { (byte)'1' } : new byte[] { (byte)'0' };
            else if (pair.Value is List<object> list) result[pair.Key] = Encoding.UTF8.GetBytes(JoinList(list, pair.Key == "allowed_roots" ? "\n" : ","));
            else if (pair.Value != null) result[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, CultureInfo.InvariantCulture));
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
            if (item is byte[] bytes) sb.Append(Encoding.UTF8.GetString(bytes));
            else if (item != null) sb.Append(Convert.ToString(item, CultureInfo.InvariantCulture));
        }
        return sb.ToString();
    }

    private static string ArgStr(Dictionary<string, byte[]> a, string k, string def) =>
        a.TryGetValue(k, out byte[] b) && b != null && b.Length > 0 ? Encoding.UTF8.GetString(b) : def;

    private static int ArgInt(Dictionary<string, byte[]> a, string k, int def) =>
        int.TryParse(ArgStr(a, k, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out int v) ? v : def;

    private static long ArgLong(Dictionary<string, byte[]> a, string k, long def) =>
        long.TryParse(ArgStr(a, k, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out long v) ? v : def;

    private static void PutStr(Dictionary<string, byte[]> output, string k, string v) =>
        output[k] = Encoding.UTF8.GetBytes(v ?? "");

    private static void PutNum(Dictionary<string, byte[]> output, string k, long v) =>
        output[k] = Encoding.UTF8.GetBytes(v.ToString(CultureInfo.InvariantCulture));

    private static void PutErr(Dictionary<string, byte[]> output, string code, string msg)
    {
        PutStr(output, "ok", "0");
        PutStr(output, "error_code", code);
        PutStr(output, "error_message", msg ?? code);
    }
}
