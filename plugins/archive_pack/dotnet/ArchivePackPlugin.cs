using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Security.Cryptography;
using System.Text;

/// <summary>
/// NoOne Archive Pack Plugin (archive.pack v1.0.0) for .NET Framework 3.5+ / Mono / .NET 6-9.
/// Zero external dependencies; streams PKZIP archives directly using BCL DeflateStream.
/// </summary>
public sealed class NoOnePlugin
{
    private const long DefaultMaxFiles = 200000L;
    private const int CopyBufferSize = 65536;
    private static readonly bool IsWindows = (Path.DirectorySeparatorChar == '\\');
    private static readonly uint[] Crc32Table = BuildCrc32Table();

    private sealed class ZipEntryRecord
    {
        public byte[] NameBytes;
        public ushort Method;
        public ushort DosTime;
        public ushort DosDate;
        public uint Crc32;
        public uint CompSize;
        public uint UncompSize;
        public uint ExtAttr;
        public uint LocalOffset;
    }

    private sealed class ActiveRoot
    {
        public string FullPath;
        public bool IsDir;
        public string Label;
    }

    private sealed class PackState
    {
        public FileStream OutStream;
        public List<ZipEntryRecord> Entries;
        public Dictionary<string, bool> SeenNames;
        public byte[] CopyBuffer;
        public string OutputEffNorm;
        public string TempNorm;
        public int Level;
        public long MaxFiles;
        public long FilesCount;
        public long DirsCount;
        public long SkippedCount;
        public string FailCode;
        public string FailMsg;
    }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOut = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOut != null)
        {
            RunCompress(ToBytesMap(nestedArgs), nestedOut, null);
            return true;
        }
        Dictionary<string, byte[]> legacyArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> legacyOut = ctx[2] as Dictionary<string, byte[]>;
        if (legacyArgs != null && legacyOut != null)
        {
            RunCompress(legacyArgs, null, legacyOut);
            return true;
        }
        return false;
    }

    public override int GetHashCode() { return 0x41524350; }

    private static uint[] BuildCrc32Table()
    {
        uint[] table = new uint[256];
        for (uint i = 0; i < 256; i++)
        {
            uint c = i;
            for (int k = 0; k < 8; k++)
            {
                c = ((c & 1U) != 0) ? (0xEDB88320U ^ (c >> 1)) : (c >> 1);
            }
            table[i] = c;
        }
        return table;
    }

    private static uint UpdateCrc32(uint crc, byte[] buf, int count)
    {
        uint c = crc ^ 0xFFFFFFFFU;
        for (int i = 0; i < count; i++)
        {
            c = Crc32Table[(c ^ buf[i]) & 0xFFU] ^ (c >> 8);
        }
        return c ^ 0xFFFFFFFFU;
    }

    private static void RunCompress(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        try
        {
            HandleCompress(args, objOut, binOut);
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "io_error", "unexpected error: " + DescribeError(ex));
        }
    }

    private static void HandleCompress(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();

        string action = ArgStr(args, "action", "").Trim().ToLowerInvariant();
        if (action.Length == 0) action = "compress";
        if (action != "compress")
        {
            SetErr(objOut, binOut, "invalid_action", "unsupported action: " + action);
            return;
        }

        string format = ArgStr(args, "format", "").Trim().ToLowerInvariant();
        if (format.Length == 0) format = "zip";
        if (format != "zip")
        {
            SetErr(objOut, binOut, "unsupported_format", "unsupported archive format: " + format);
            return;
        }

        int level = 6;
        string levelRaw = ArgStr(args, "level", "").Trim();
        if (levelRaw.Length > 0)
        {
            if (!int.TryParse(levelRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out level))
            {
                SetErr(objOut, binOut, "invalid_argument", "level must be an integer from 0 to 9");
                return;
            }
            if (level < 0 || level > 9)
            {
                SetErr(objOut, binOut, "invalid_argument", "level must be from 0 to 9");
                return;
            }
        }

        int overwriteFlag = ParseBoolFlag(ArgStr(args, "overwrite", ""));
        if (overwriteFlag < 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "overwrite must be 1, 0, true or false");
            return;
        }
        bool overwrite = (overwriteFlag != 0);

        int includeRootFlag = ParseBoolFlag(ArgStr(args, "include_root", ""));
        if (includeRootFlag < 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "include_root must be 1, 0, true or false");
            return;
        }
        bool includeRoot = (includeRootFlag != 0);

        long maxFiles = DefaultMaxFiles;
        string maxFilesRaw = ArgStr(args, "max_files", "").Trim();
        if (maxFilesRaw.Length > 0)
        {
            if (!long.TryParse(maxFilesRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out maxFiles) || maxFiles < 0L)
            {
                SetErr(objOut, binOut, "invalid_argument", "max_files must be a non-negative integer");
                return;
            }
        }

        List<string> pathArgs = ParsePaths(args);
        if (pathArgs.Count == 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "paths is required (newline-separated)");
            return;
        }

        string outputRaw = ArgStr(args, "output", "").Trim();
        if (outputRaw.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "output is required");
            return;
        }

        string outputAbs;
        try
        {
            outputAbs = Path.GetFullPath(outputRaw);
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "invalid_argument", "invalid output path: " + DescribeError(ex));
            return;
        }

        string outputName = Path.GetFileName(outputAbs);
        if (string.IsNullOrEmpty(outputName) || outputName == "." || outputName == "..")
        {
            SetErr(objOut, binOut, "invalid_argument", "output path is not a file path");
            return;
        }
        if (Directory.Exists(outputAbs))
        {
            SetErr(objOut, binOut, "invalid_argument", "output path is a directory");
            return;
        }

        List<string> allowedRaw = ParseLines(ArgStr(args, "allowed_roots", ""));
        List<string> allowedNorm = new List<string>(allowedRaw.Count);
        for (int i = 0; i < allowedRaw.Count; i++)
        {
            try
            {
                allowedNorm.Add(NormalizeForCompare(Path.GetFullPath(allowedRaw[i])));
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "invalid_argument", "cannot resolve allowed_roots entry: " + DescribeError(ex));
                return;
            }
        }
        bool restricted = (allowedNorm.Count > 0);

        List<string> inputFull = new List<string>(pathArgs.Count);
        for (int i = 0; i < pathArgs.Count; i++)
        {
            string rawPath = pathArgs[i];
            string full;
            try
            {
                full = Path.GetFullPath(rawPath);
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "invalid_argument", "cannot resolve input path " + rawPath + ": " + DescribeError(ex));
                return;
            }
            if (restricted && !WithinAny(NormalizeForCompare(full), allowedNorm))
            {
                SetErr(objOut, binOut, "permission_denied", "input path outside allowed_roots: " + rawPath);
                return;
            }
            inputFull.Add(full);
        }

        string outputNorm = NormalizeForCompare(outputAbs);
        if (restricted && !WithinAny(outputNorm, allowedNorm))
        {
            SetErr(objOut, binOut, "permission_denied", "output path outside allowed_roots: " + outputRaw);
            return;
        }

        for (int i = 0; i < inputFull.Count; i++)
        {
            if (NormalizeForCompare(inputFull[i]) == outputNorm)
            {
                SetErr(objOut, binOut, "invalid_argument", "output path must not equal an input path");
                return;
            }
        }

        bool outExists = PathExistsAny(outputAbs);
        if (!overwrite && outExists)
        {
            SetErr(objOut, binOut, "output_exists", "output already exists: " + outputAbs);
            return;
        }

        List<ActiveRoot> activeRoots = new List<ActiveRoot>();
        Dictionary<string, bool> usedLabels = new Dictionary<string, bool>(StringComparer.Ordinal);
        long skippedRoots = 0L;

        for (int i = 0; i < inputFull.Count; i++)
        {
            string full = inputFull[i];
            if (!PathExistsAny(full))
            {
                SetErr(objOut, binOut, "path_not_found", "input path does not exist: " + full);
                return;
            }
            if (IsSymlinkPath(full))
            {
                skippedRoots++;
                continue;
            }
            bool isDir = Directory.Exists(full);
            bool isFile = File.Exists(full);
            if (!isDir && !isFile)
            {
                SetErr(objOut, binOut, "invalid_argument", "input path is not a regular file or directory: " + full);
                return;
            }
            if (isDir)
            {
                try
                {
                    Directory.GetFileSystemEntries(full);
                }
                catch (UnauthorizedAccessException)
                {
                    SetErr(objOut, binOut, "permission_denied", "input directory is not readable: " + full);
                    return;
                }
                catch (Exception ex)
                {
                    SetErr(objOut, binOut, "io_error", "failed to list input directory: " + DescribeError(ex));
                    return;
                }
            }
            else
            {
                try
                {
                    using (FileStream probe = new FileStream(full, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
                    {
                    }
                }
                catch (UnauthorizedAccessException)
                {
                    SetErr(objOut, binOut, "permission_denied", "input file is not readable: " + full);
                    return;
                }
                catch (Exception ex)
                {
                    SetErr(objOut, binOut, "io_error", "cannot open input file: " + DescribeError(ex));
                    return;
                }
            }
            ActiveRoot ar = new ActiveRoot();
            ar.FullPath = full;
            ar.IsDir = isDir;
            ar.Label = UniqueLabel(LabelBase(full), usedLabels);
            activeRoots.Add(ar);
        }

        string outParent = Path.GetDirectoryName(outputAbs);
        if (string.IsNullOrEmpty(outParent))
        {
            SetErr(objOut, binOut, "invalid_argument", "output path has no parent directory");
            return;
        }
        if (!Directory.Exists(outParent))
        {
            if (File.Exists(outParent))
            {
                SetErr(objOut, binOut, "io_error", "output parent is not a directory: " + outParent);
                return;
            }
            try
            {
                Directory.CreateDirectory(outParent);
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "io_error", "cannot create output parent directory: " + DescribeError(ex));
                return;
            }
        }

        string tmpPath = null;
        FileStream outStream = null;
        long stamp = DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond;
        for (int attempt = 0; attempt < 1000; attempt++)
        {
            string suffix = attempt == 0 ? "" : ("_" + attempt.ToString(CultureInfo.InvariantCulture));
            string candidate = Path.Combine(outParent, outputName + ".part" + stamp.ToString(CultureInfo.InvariantCulture) + suffix);
            try
            {
                outStream = new FileStream(candidate, FileMode.CreateNew, FileAccess.ReadWrite, FileShare.None);
                tmpPath = candidate;
                break;
            }
            catch (IOException)
            {
                if (!File.Exists(candidate))
                {
                    SetErr(objOut, binOut, "io_error", "cannot create temporary archive in " + outParent);
                    return;
                }
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "io_error", "cannot create temporary archive: " + DescribeError(ex));
                return;
            }
        }
        if (outStream == null || tmpPath == null)
        {
            SetErr(objOut, binOut, "io_error", "cannot reserve a temporary archive name");
            return;
        }

        string tmpNorm = NormalizeForCompare(tmpPath);
        bool installed = false;
        string failCode = null;
        string failMsg = null;
        long files = 0L;
        long directories = 0L;
        long skipped = 0L;
        long size = 0L;
        string digest = null;

        try
        {
            PackState st = new PackState();
            st.OutStream = outStream;
            st.Entries = new List<ZipEntryRecord>();
            st.SeenNames = new Dictionary<string, bool>(StringComparer.Ordinal);
            st.CopyBuffer = new byte[CopyBufferSize];
            st.OutputEffNorm = outputNorm;
            st.TempNorm = tmpNorm;
            st.Level = level;
            st.MaxFiles = maxFiles;
            st.SkippedCount = skippedRoots;

            bool ok = true;
            int activeCount = activeRoots.Count;
            for (int i = 0; i < activeCount; i++)
            {
                ActiveRoot root = activeRoots[i];
                bool createTop = includeRoot || activeCount > 1;
                string rootNorm = NormalizeForCompare(root.FullPath);
                bool checkOutput = WithinOrEqual(outputNorm, rootNorm) || WithinOrEqual(tmpNorm, rootNorm);
                if (root.IsDir)
                {
                    string prefix = "";
                    if (createTop)
                    {
                        int added = AddDirEntry(root.FullPath, root.Label, st);
                        if (added < 0)
                        {
                            ok = false;
                            break;
                        }
                        if (added == 0) continue;
                        prefix = root.Label;
                    }
                    if (!WalkDirectory(root.FullPath, prefix, checkOutput, st))
                    {
                        ok = false;
                        break;
                    }
                }
                else
                {
                    if (!AddFileEntry(root.FullPath, root.Label, st))
                    {
                        ok = false;
                        break;
                    }
                }
            }

            if (ok)
            {
                WriteCentralDirectory(st);
                outStream.Flush();
                outStream.Close();
                outStream = null;

                files = st.FilesCount;
                directories = st.DirsCount;
                skipped = st.SkippedCount;
                FileInfo tmpInfo = new FileInfo(tmpPath);
                size = tmpInfo.Length;
                digest = Sha256Hex(tmpPath);

                if (!overwrite && PathExistsAny(outputAbs))
                {
                    failCode = "output_exists";
                    failMsg = "output already exists: " + outputAbs;
                }
                else if (InstallTemp(tmpPath, outputAbs, overwrite))
                {
                    installed = true;
                }
                else
                {
                    failCode = "io_error";
                    failMsg = "failed to move archive into place: " + outputAbs;
                }
            }
            else
            {
                failCode = st.FailCode ?? "io_error";
                failMsg = st.FailMsg ?? "archive creation failed";
            }
        }
        catch (Exception ex)
        {
            failCode = "io_error";
            failMsg = "archive creation failed: " + DescribeError(ex);
        }
        finally
        {
            if (outStream != null)
            {
                try { outStream.Close(); } catch { }
            }
            if (!installed && tmpPath != null)
            {
                try { if (File.Exists(tmpPath)) File.Delete(tmpPath); } catch { }
            }
        }

        if (!installed)
        {
            SetErr(objOut, binOut, failCode ?? "io_error", failMsg ?? "archive creation failed");
            return;
        }

        sw.Stop();
        PutStr(objOut, binOut, "ok", "1");
        PutStr(objOut, binOut, "archive", outputAbs);
        PutStr(objOut, binOut, "format", "zip");
        PutStr(objOut, binOut, "files", files.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "directories", directories.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "skipped", skipped.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "size", size.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "sha256", digest ?? "");
        PutStr(objOut, binOut, "duration_ms", sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture));
    }

    private static int AddDirEntry(string dirPath, string rawName, PackState st)
    {
        string entryName = SanitizeEntryPath(rawName.TrimEnd('/') + "/");
        if (entryName.Length == 0 || st.SeenNames.ContainsKey(entryName))
        {
            st.SkippedCount++;
            return 0;
        }
        DateTime mtime = DateTime.UtcNow;
        try { mtime = Directory.GetLastWriteTime(dirPath); } catch { }
        ushort dosTime;
        ushort dosDate;
        ToDosDateTime(mtime, out dosTime, out dosDate);

        byte[] nameBytes = Encoding.UTF8.GetBytes(entryName);
        uint localOffset = (uint)st.OutStream.Position;
        WriteLocalHeader(st.OutStream, 0, dosTime, dosDate, 0U, 0U, 0U, nameBytes);

        ZipEntryRecord rec = new ZipEntryRecord();
        rec.NameBytes = nameBytes;
        rec.Method = 0;
        rec.DosTime = dosTime;
        rec.DosDate = dosDate;
        rec.Crc32 = 0U;
        rec.CompSize = 0U;
        rec.UncompSize = 0U;
        rec.ExtAttr = 0x10U;
        rec.LocalOffset = localOffset;

        st.SeenNames[entryName] = true;
        st.Entries.Add(rec);
        st.DirsCount++;
        return 1;
    }

    private static bool AddFileEntry(string filePath, string rawName, PackState st)
    {
        string entryName = SanitizeEntryPath(rawName.TrimEnd('/'));
        if (entryName.Length == 0 || st.SeenNames.ContainsKey(entryName))
        {
            st.SkippedCount++;
            return true;
        }
        if (st.FilesCount + 1L > st.MaxFiles)
        {
            st.FailCode = "payload_too_large";
            st.FailMsg = "file count exceeds max_files limit (" + st.MaxFiles.ToString(CultureInfo.InvariantCulture) + ")";
            return false;
        }

        FileStream inFs = null;
        try
        {
            inFs = new FileStream(filePath, FileMode.Open, FileAccess.Read, FileShare.ReadWrite);
        }
        catch
        {
            st.SkippedCount++;
            return true;
        }

        try
        {
            DateTime mtime = DateTime.UtcNow;
            try { mtime = File.GetLastWriteTime(filePath); } catch { }
            ushort dosTime;
            ushort dosDate;
            ToDosDateTime(mtime, out dosTime, out dosDate);

            long fileLen = 0L;
            try { fileLen = inFs.Length; } catch { }
            ushort method = (st.Level > 0 && fileLen > 0L) ? (ushort)8 : (ushort)0;

            byte[] nameBytes = Encoding.UTF8.GetBytes(entryName);
            uint localOffset = (uint)st.OutStream.Position;
            WriteLocalHeader(st.OutStream, method, dosTime, dosDate, 0U, 0U, 0U, nameBytes);

            long dataStart = st.OutStream.Position;
            uint crc = 0U;
            long uncomp = 0L;

            if (method == 8)
            {
                using (DeflateStream ds = CreateDeflateStream(st.OutStream, st.Level))
                {
                    int n;
                    while ((n = inFs.Read(st.CopyBuffer, 0, st.CopyBuffer.Length)) > 0)
                    {
                        crc = UpdateCrc32(crc, st.CopyBuffer, n);
                        ds.Write(st.CopyBuffer, 0, n);
                        uncomp += n;
                    }
                }
            }
            else
            {
                int n;
                while ((n = inFs.Read(st.CopyBuffer, 0, st.CopyBuffer.Length)) > 0)
                {
                    crc = UpdateCrc32(crc, st.CopyBuffer, n);
                    st.OutStream.Write(st.CopyBuffer, 0, n);
                    uncomp += n;
                }
            }

            long dataEnd = st.OutStream.Position;
            uint compSize = (uint)(dataEnd - dataStart);
            uint uncompSize = (uint)uncomp;

            if (uncompSize > 0U || compSize > 0U)
            {
                st.OutStream.Seek((long)localOffset + 14L, SeekOrigin.Begin);
                WriteUInt32(st.OutStream, crc);
                WriteUInt32(st.OutStream, compSize);
                WriteUInt32(st.OutStream, uncompSize);
                st.OutStream.Seek(dataEnd, SeekOrigin.Begin);
            }

            ZipEntryRecord rec = new ZipEntryRecord();
            rec.NameBytes = nameBytes;
            rec.Method = method;
            rec.DosTime = dosTime;
            rec.DosDate = dosDate;
            rec.Crc32 = crc;
            rec.CompSize = compSize;
            rec.UncompSize = uncompSize;
            rec.ExtAttr = 0U;
            rec.LocalOffset = localOffset;

            st.SeenNames[entryName] = true;
            st.Entries.Add(rec);
            st.FilesCount++;
            return true;
        }
        finally
        {
            inFs.Close();
        }
    }

    private static DeflateStream CreateDeflateStream(Stream target, int level)
    {
#if NET8_0_OR_GREATER
        CompressionLevel cl = CompressionLevel.Optimal;
        if (level <= 3) cl = CompressionLevel.Fastest;
        else if (level >= 7) cl = CompressionLevel.SmallestSize;
        return new DeflateStream(target, cl, true);
#else
        return new DeflateStream(target, CompressionMode.Compress, true);
#endif
    }

    private static bool WalkDirectory(string dirPath, string prefix, bool checkOutput, PackState st)
    {
        string[] children;
        try
        {
            children = Directory.GetFileSystemEntries(dirPath);
        }
        catch
        {
            st.SkippedCount++;
            return true;
        }
        Array.Sort(children, StringComparer.Ordinal);
        for (int i = 0; i < children.Length; i++)
        {
            string child = children[i];
            if (IsSymlinkPath(child))
            {
                st.SkippedCount++;
                continue;
            }
            if (checkOutput)
            {
                string childNorm = NormalizeForCompare(child);
                if (childNorm == st.OutputEffNorm || childNorm == st.TempNorm)
                {
                    st.SkippedCount++;
                    continue;
                }
            }
            string name = Path.GetFileName(child);
            if (string.IsNullOrEmpty(name))
            {
                st.SkippedCount++;
                continue;
            }
            string rel = prefix.Length == 0 ? name : (prefix + "/" + name);
            if (Directory.Exists(child))
            {
                int added = AddDirEntry(child, rel, st);
                if (added < 0) return false;
                if (added == 0) continue;
                if (!WalkDirectory(child, rel, checkOutput, st)) return false;
            }
            else if (File.Exists(child))
            {
                if (!AddFileEntry(child, rel, st)) return false;
            }
            else
            {
                st.SkippedCount++;
            }
        }
        return true;
    }

    private static void WriteLocalHeader(
        Stream s, ushort method, ushort dosTime, ushort dosDate,
        uint crc, uint compSize, uint uncompSize, byte[] nameBytes)
    {
        WriteUInt32(s, 0x04034B50U);
        WriteUInt16(s, 20);
        WriteUInt16(s, 0x0800);
        WriteUInt16(s, method);
        WriteUInt16(s, dosTime);
        WriteUInt16(s, dosDate);
        WriteUInt32(s, crc);
        WriteUInt32(s, compSize);
        WriteUInt32(s, uncompSize);
        WriteUInt16(s, (ushort)nameBytes.Length);
        WriteUInt16(s, 0);
        s.Write(nameBytes, 0, nameBytes.Length);
    }

    private static void WriteCentralDirectory(PackState st)
    {
        Stream s = st.OutStream;
        uint cdOffset = (uint)s.Position;
        long cdStart = s.Position;
        for (int i = 0; i < st.Entries.Count; i++)
        {
            ZipEntryRecord ent = st.Entries[i];
            WriteUInt32(s, 0x02014B50U);
            WriteUInt16(s, 20);
            WriteUInt16(s, 20);
            WriteUInt16(s, 0x0800);
            WriteUInt16(s, ent.Method);
            WriteUInt16(s, ent.DosTime);
            WriteUInt16(s, ent.DosDate);
            WriteUInt32(s, ent.Crc32);
            WriteUInt32(s, ent.CompSize);
            WriteUInt32(s, ent.UncompSize);
            WriteUInt16(s, (ushort)ent.NameBytes.Length);
            WriteUInt16(s, 0);
            WriteUInt16(s, 0);
            WriteUInt16(s, 0);
            WriteUInt16(s, 0);
            WriteUInt32(s, ent.ExtAttr);
            WriteUInt32(s, ent.LocalOffset);
            s.Write(ent.NameBytes, 0, ent.NameBytes.Length);
        }
        uint cdSize = (uint)(s.Position - cdStart);
        ushort count = (ushort)st.Entries.Count;
        WriteUInt32(s, 0x06054B50U);
        WriteUInt16(s, 0);
        WriteUInt16(s, 0);
        WriteUInt16(s, count);
        WriteUInt16(s, count);
        WriteUInt32(s, cdSize);
        WriteUInt32(s, cdOffset);
        WriteUInt16(s, 0);
    }

    private static void WriteUInt16(Stream s, ushort v)
    {
        s.WriteByte((byte)(v & 0xFF));
        s.WriteByte((byte)((v >> 8) & 0xFF));
    }

    private static void WriteUInt32(Stream s, uint v)
    {
        s.WriteByte((byte)(v & 0xFFU));
        s.WriteByte((byte)((v >> 8) & 0xFFU));
        s.WriteByte((byte)((v >> 16) & 0xFFU));
        s.WriteByte((byte)((v >> 24) & 0xFFU));
    }

    private static void ToDosDateTime(DateTime dt, out ushort dosTime, out ushort dosDate)
    {
        int year = dt.Year;
        if (year < 1980)
        {
            dosTime = 0;
            dosDate = (1 << 5) | 1;
            return;
        }
        if (year > 2107) year = 2107;
        dosTime = (ushort)(((dt.Hour & 0x1F) << 11) | ((dt.Minute & 0x3F) << 5) | ((dt.Second >> 1) & 0x1F));
        dosDate = (ushort)((((year - 1980) & 0x7F) << 9) | ((dt.Month & 0x0F) << 5) | (dt.Day & 0x1F));
    }

    private static bool InstallTemp(string tmpPath, string dstPath, bool overwrite)
    {
        try
        {
            if (overwrite && File.Exists(dstPath))
            {
                File.Delete(dstPath);
            }
            File.Move(tmpPath, dstPath);
            return true;
        }
        catch
        {
            return false;
        }
    }

    private static string Sha256Hex(string path)
    {
        using (SHA256 sha = SHA256.Create())
        using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read))
        {
            byte[] hash = sha.ComputeHash(fs);
            StringBuilder sb = new StringBuilder(hash.Length * 2);
            for (int i = 0; i < hash.Length; i++)
            {
                sb.Append(hash[i].ToString("x2", CultureInfo.InvariantCulture));
            }
            return sb.ToString();
        }
    }

    private static bool PathExistsAny(string path)
    {
        if (File.Exists(path) || Directory.Exists(path)) return true;
        try
        {
            FileAttributes attrs = File.GetAttributes(path);
            return ((int)attrs != -1);
        }
        catch
        {
            return false;
        }
    }

    private static bool IsSymlinkPath(string path)
    {
        try
        {
            FileAttributes attrs = File.GetAttributes(path);
            if ((attrs & FileAttributes.ReparsePoint) != 0) return true;
#if NET8_0_OR_GREATER
            FileSystemInfo fsi = Directory.Exists(path) ? (FileSystemInfo)new DirectoryInfo(path) : (FileSystemInfo)new FileInfo(path);
            if (!string.IsNullOrEmpty(fsi.LinkTarget)) return true;
#endif
        }
        catch
        {
        }
        return false;
    }

    private static List<string> ParsePaths(Dictionary<string, byte[]> args)
    {
        string raw = ArgStr(args, "paths", "");
        if (raw.Trim().Length == 0) raw = ArgStr(args, "path", "");
        List<string> lines = ParseLines(raw);
        if (lines.Count == 1 && lines[0].IndexOf(',') >= 0)
        {
            string literal = lines[0];
            bool exists = false;
            try { exists = PathExistsAny(Path.GetFullPath(literal)); } catch { }
            if (!exists)
            {
                string[] parts = literal.Split(',');
                List<string> split = new List<string>();
                for (int i = 0; i < parts.Length; i++)
                {
                    string t = parts[i].Trim();
                    if (t.Length > 0) split.Add(t);
                }
                if (split.Count > 0) return split;
            }
        }
        return lines;
    }

    private static List<string> ParseLines(string raw)
    {
        List<string> list = new List<string>();
        if (string.IsNullOrEmpty(raw)) return list;
        string[] lines = raw.Replace("\r\n", "\n").Replace('\r', '\n').Split('\n');
        for (int i = 0; i < lines.Length; i++)
        {
            string t = lines[i].Trim();
            if (t.Length > 0) list.Add(t);
        }
        return list;
    }

    private static int ParseBoolFlag(string raw)
    {
        string s = (raw ?? "").Trim().ToLowerInvariant();
        if (s.Length == 0 || s == "1" || s == "true") return 1;
        if (s == "0" || s == "false") return 0;
        return -1;
    }

    private static string NormalizeForCompare(string path)
    {
        string norm = path.Replace('\\', '/');
        if (norm.Length > 1 && !(IsWindows && norm.Length == 3 && norm[1] == ':' && norm[2] == '/'))
        {
            norm = norm.TrimEnd('/');
        }
        return IsWindows ? norm.ToLowerInvariant() : norm;
    }

    private static bool WithinOrEqual(string candidate, string root)
    {
        if (candidate == root) return true;
        string prefix = root.EndsWith("/", StringComparison.Ordinal) ? root : (root + "/");
        return candidate.StartsWith(prefix, StringComparison.Ordinal);
    }

    private static bool WithinAny(string candidate, List<string> roots)
    {
        for (int i = 0; i < roots.Count; i++)
        {
            if (WithinOrEqual(candidate, roots[i])) return true;
        }
        return false;
    }

    private static string SanitizeEntryPath(string raw)
    {
        string s = (raw ?? "").Replace('\\', '/');
        while (s.StartsWith("/", StringComparison.Ordinal)) s = s.Substring(1);
        bool trailingSlash = s.EndsWith("/", StringComparison.Ordinal);
        string trimmed = s.TrimEnd('/');
        if (trimmed.Length == 0) return "";
        string[] segs = trimmed.Split('/');
        for (int i = 0; i < segs.Length; i++)
        {
            string seg = segs[i];
            if (seg.Length == 0 || seg == "." || seg == ".." || seg.IndexOf('\0') >= 0) return "";
        }
        return trailingSlash ? (string.Join("/", segs) + "/") : string.Join("/", segs);
    }

    private static string LabelBase(string fullPath)
    {
        string trimmed = fullPath.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar);
        string name = Path.GetFileName(trimmed);
        return string.IsNullOrEmpty(name) ? "root" : name;
    }

    private static string UniqueLabel(string baseName, Dictionary<string, bool> used)
    {
        string clean = (baseName ?? "").Replace('\\', '_').Replace('/', '_').Trim();
        if (clean.Length == 0 || clean == "." || clean == "..") clean = "root";
        if (!used.ContainsKey(clean))
        {
            used[clean] = true;
            return clean;
        }
        int idx = 2;
        while (used.ContainsKey(clean + "_" + idx.ToString(CultureInfo.InvariantCulture))) idx++;
        string label = clean + "_" + idx.ToString(CultureInfo.InvariantCulture);
        used[label] = true;
        return label;
    }

    private static string DescribeError(Exception ex)
    {
        if (ex == null) return "unknown error";
        return string.IsNullOrEmpty(ex.Message) ? ex.GetType().Name : ex.Message;
    }

    private static Dictionary<string, byte[]> ToBytesMap(Dictionary<string, object> src)
    {
        Dictionary<string, byte[]> dst = new Dictionary<string, byte[]>(StringComparer.Ordinal);
        if (src == null) return dst;
        foreach (KeyValuePair<string, object> kv in src)
        {
            if (kv.Value == null) continue;
            byte[] b = kv.Value as byte[];
            if (b != null)
            {
                dst[kv.Key] = b;
            }
            else if (kv.Value is bool)
            {
                dst[kv.Key] = Encoding.UTF8.GetBytes(((bool)kv.Value) ? "1" : "0");
            }
            else
            {
                dst[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture));
            }
        }
        return dst;
    }

    private static string ArgStr(Dictionary<string, byte[]> args, string key, string def)
    {
        byte[] raw;
        if (args == null || !args.TryGetValue(key, out raw) || raw == null) return def;
        return Encoding.UTF8.GetString(raw);
    }

    private static void PutStr(
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut,
        string key,
        string value)
    {
        if (objOut != null) objOut[key] = value;
        if (binOut != null) binOut[key] = Encoding.UTF8.GetBytes(value ?? "");
    }

    private static void SetErr(
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut,
        string code,
        string msg)
    {
        PutStr(objOut, binOut, "ok", "0");
        PutStr(objOut, binOut, "error_code", code);
        PutStr(objOut, binOut, "error_message", msg);
    }
}
