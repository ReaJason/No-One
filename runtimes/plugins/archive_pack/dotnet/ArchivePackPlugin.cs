using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Security.Cryptography;
using System.Text;

/// <summary>
/// NoOne Archive Pack Plugin (archive.pack v1.1.0) for .NET Framework 3.5+ / Mono / .NET 6-9.
/// Zero external dependencies; streams, inspects, and safely extracts PKZIP archives using BCL DeflateStream.
/// </summary>
public sealed class NoOnePlugin
{
    private const long DefaultMaxFiles = 200000L;
    private const long DefaultMaxTotalBytes = 512L * 1024L * 1024L;
    private const int MaxSymlinkTargetBytes = 4096;
    private const int CopyBufferSize = 65536;
    private const int StreamChunkSize = 32768;
    private static readonly bool IsWindows = (Path.DirectorySeparatorChar == '\\');
    private static readonly uint[] Crc32Table = BuildCrc32Table();

    private sealed class ParsedZipEntry
    {
        public string Name;
        public byte[] NameBytes;
        public bool ValidUtf8;
        public string Type;
        public long UncompSize;
        public long CompSize;
        public long Mtime;
        public uint Crc32;
        public ushort Method;
        public int Mode;
        public long DataOffset;
        public string SymlinkTarget;
        public string RelPath;
        public string[] Segments;
        public string UnsafeReason;
        public bool Encrypted;
        public ushort Flags;
        public ushort DosTime;
    }

    private sealed class BoundedReadStream : Stream
    {
        private readonly Stream _inner;
        private long _remaining;

        public BoundedReadStream(Stream inner, long length)
        {
            _inner = inner;
            _remaining = length;
        }

        public override bool CanRead { get { return true; } }
        public override bool CanSeek { get { return false; } }
        public override bool CanWrite { get { return false; } }
        public override long Length { get { throw new NotSupportedException(); } }
        public override long Position
        {
            get { throw new NotSupportedException(); }
            set { throw new NotSupportedException(); }
        }
        public override void Flush() { }
        public override long Seek(long offset, SeekOrigin origin) { throw new NotSupportedException(); }
        public override void SetLength(long value) { throw new NotSupportedException(); }
        public override void Write(byte[] buffer, int offset, int count) { throw new NotSupportedException(); }

        public override int Read(byte[] buffer, int offset, int count)
        {
            if (_remaining <= 0L) return 0;
            int toRead = (int)Math.Min((long)count, _remaining);
            int n = _inner.Read(buffer, offset, toRead);
            if (n > 0) _remaining -= n;
            return n;
        }
    }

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
        public ushort Flags;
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
        public byte[] PasswordBytes;
#if !NET8_0_OR_GREATER
        public RandomNumberGenerator Rng;
#endif
    }

    private sealed class ZipCryptoState
    {
        private uint _key0 = 0x12345678U;
        private uint _key1 = 0x23456789U;
        private uint _key2 = 0x34567890U;

        public ZipCryptoState(byte[] password)
        {
            for (int i = 0; i < password.Length; i++) UpdateKeys(password[i]);
        }

        private void UpdateKeys(byte b)
        {
            _key0 = Crc32Table[(int)((_key0 ^ b) & 0xFFU)] ^ (_key0 >> 8);
            _key1 = unchecked((_key1 + (_key0 & 0xFFU)) * 134775813U + 1U);
            _key2 = Crc32Table[(int)((_key2 ^ (_key1 >> 24)) & 0xFFU)] ^ (_key2 >> 8);
        }

        private byte KeyByte()
        {
            uint temp = (_key2 | 2U) & 0xFFFFU;
            return (byte)(unchecked(temp * (temp ^ 1U)) >> 8);
        }

        public void EncryptInPlace(byte[] data, int offset, int count)
        {
            int end = offset + count;
            for (int i = offset; i < end; i++)
            {
                byte plain = data[i];
                data[i] = (byte)(plain ^ KeyByte());
                UpdateKeys(plain);
            }
        }

        public void DecryptInPlace(byte[] data, int offset, int count)
        {
            int end = offset + count;
            for (int i = offset; i < end; i++)
            {
                byte plain = (byte)(data[i] ^ KeyByte());
                UpdateKeys(plain);
                data[i] = plain;
            }
        }
    }

    private sealed class ZipCryptoWriteStream : Stream
    {
        private readonly Stream _inner;
        private readonly ZipCryptoState _crypto;
        private readonly byte[] _scratch = new byte[StreamChunkSize];

        public ZipCryptoWriteStream(Stream inner, ZipCryptoState crypto)
        {
            _inner = inner;
            _crypto = crypto;
        }

        public override bool CanRead { get { return false; } }
        public override bool CanSeek { get { return false; } }
        public override bool CanWrite { get { return true; } }
        public override long Length { get { throw new NotSupportedException(); } }
        public override long Position
        {
            get { throw new NotSupportedException(); }
            set { throw new NotSupportedException(); }
        }
        public override void Flush() { _inner.Flush(); }
        public override int Read(byte[] buffer, int offset, int count) { throw new NotSupportedException(); }
        public override long Seek(long offset, SeekOrigin origin) { throw new NotSupportedException(); }
        public override void SetLength(long value) { throw new NotSupportedException(); }

        public override void Write(byte[] buffer, int offset, int count)
        {
            int pos = offset;
            int rem = count;
            while (rem > 0)
            {
                int chunk = rem < _scratch.Length ? rem : _scratch.Length;
                Buffer.BlockCopy(buffer, pos, _scratch, 0, chunk);
                _crypto.EncryptInPlace(_scratch, 0, chunk);
                _inner.Write(_scratch, 0, chunk);
                pos += chunk;
                rem -= chunk;
            }
        }
    }

    private sealed class ZipCryptoReadStream : Stream
    {
        private readonly Stream _inner;
        private readonly ZipCryptoState _crypto;
        private long _remaining;

        public ZipCryptoReadStream(Stream inner, long length, ZipCryptoState crypto)
        {
            _inner = inner;
            _remaining = length;
            _crypto = crypto;
        }

        public override bool CanRead { get { return true; } }
        public override bool CanSeek { get { return false; } }
        public override bool CanWrite { get { return false; } }
        public override long Length { get { throw new NotSupportedException(); } }
        public override long Position
        {
            get { throw new NotSupportedException(); }
            set { throw new NotSupportedException(); }
        }
        public override void Flush() { }
        public override long Seek(long offset, SeekOrigin origin) { throw new NotSupportedException(); }
        public override void SetLength(long value) { throw new NotSupportedException(); }
        public override void Write(byte[] buffer, int offset, int count) { throw new NotSupportedException(); }

        public override int Read(byte[] buffer, int offset, int count)
        {
            if (_remaining <= 0L) return 0;
            int toRead = (int)Math.Min((long)count, _remaining);
            int n = _inner.Read(buffer, offset, toRead);
            if (n > 0)
            {
                _crypto.DecryptInPlace(buffer, offset, n);
                _remaining -= n;
            }
            return n;
        }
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
            string action = ArgStr(args, "action", "").Trim().ToLowerInvariant();
            if (action.Length == 0) action = "compress";
            if (action == "compress")
            {
                HandleCompress(args, objOut, binOut);
            }
            else if (action == "list")
            {
                HandleList(args, objOut, binOut);
            }
            else if (action == "extract")
            {
                HandleExtract(args, objOut, binOut);
            }
            else
            {
                SetErr(objOut, binOut, "invalid_action", "unsupported action: " + action);
            }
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

        string passwordText = ArgStr(args, "password", "");
        byte[] passwordBytes = passwordText.Length == 0 ? null : Encoding.UTF8.GetBytes(passwordText);
        if (passwordBytes != null && passwordBytes.Length > 1024)
        {
            SetErr(objOut, binOut, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }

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
        PackState st = null;

        try
        {
            st = new PackState();
            st.OutStream = outStream;
            st.Entries = new List<ZipEntryRecord>();
            st.SeenNames = new Dictionary<string, bool>(StringComparer.Ordinal);
            st.CopyBuffer = new byte[CopyBufferSize];
            st.OutputEffNorm = outputNorm;
            st.TempNorm = tmpNorm;
            st.Level = level;
            st.MaxFiles = maxFiles;
            st.SkippedCount = skippedRoots;
            st.PasswordBytes = passwordBytes;
#if !NET8_0_OR_GREATER
            if (passwordBytes != null && passwordBytes.Length > 0)
            {
                st.Rng = RandomNumberGenerator.Create();
            }
#endif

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
#if !NET8_0_OR_GREATER
            if (st != null && st.Rng != null)
            {
                IDisposable rngDisp = ((object)st.Rng) as IDisposable;
                if (rngDisp != null)
                {
                    try { rngDisp.Dispose(); } catch { }
                }
            }
#endif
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
        PutStr(objOut, binOut, "encrypted", (passwordBytes != null && passwordBytes.Length > 0) ? "1" : "0");
    }

    private static void HandleList(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        string format = ArgStr(args, "format", "").Trim().ToLowerInvariant();
        if (format.Length == 0) format = "zip";
        if (format != "zip")
        {
            SetErr(objOut, binOut, "unsupported_format", "unsupported archive format: " + format);
            return;
        }
        string archiveRaw = ArgStr(args, "archive", "").Trim();
        if (archiveRaw.Length == 0) archiveRaw = ArgStr(args, "path", "").Trim();
        if (archiveRaw.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "archive path is required");
            return;
        }
        int page = 1;
        string pageRaw = ArgStr(args, "page", "").Trim();
        if (pageRaw.Length > 0)
        {
            if (!int.TryParse(pageRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out page) || page < 1)
            {
                SetErr(objOut, binOut, "invalid_argument", "page must be a positive integer");
                return;
            }
        }
        int pageSize = 200;
        string pageSizeRaw = ArgStr(args, "page_size", "").Trim();
        if (pageSizeRaw.Length > 0)
        {
            if (!int.TryParse(pageSizeRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out pageSize) || pageSize < 1)
            {
                SetErr(objOut, binOut, "invalid_argument", "page_size must be a positive integer");
                return;
            }
            if (pageSize > 1000) pageSize = 1000;
        }
        string filter = ArgStr(args, "filter", "").Trim().ToLowerInvariant();
        string passwordText = ArgStr(args, "password", "");
        byte[] passwordBytes = passwordText.Length == 0 ? null : Encoding.UTF8.GetBytes(passwordText);
        if (passwordBytes != null && passwordBytes.Length > 1024)
        {
            SetErr(objOut, binOut, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }

        List<string> allowedNorm;
        if (!TryParseAllowedRootsNorm(args, objOut, binOut, out allowedNorm)) return;
        bool restricted = (allowedNorm.Count > 0);

        string archiveFull;
        try { archiveFull = Path.GetFullPath(archiveRaw); }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "invalid_argument", "cannot resolve archive path: " + DescribeError(ex));
            return;
        }
        if (restricted && !WithinAny(NormalizeForCompare(archiveFull), allowedNorm))
        {
            SetErr(objOut, binOut, "permission_denied", "archive path outside allowed_roots: " + archiveRaw);
            return;
        }

        List<ParsedZipEntry> entries;
        long fileSize;
        if (!TryParseZipArchive(archiveFull, objOut, binOut, passwordBytes, true, out entries, out fileSize)) return;

        long filesCount, dirsCount, symlinksCount, totalUncomp, violations;
        string firstViolation;
        ValidateZipEntries(entries, out filesCount, out dirsCount, out symlinksCount, out totalUncomp, out violations, out firstViolation);

        List<ParsedZipEntry> filtered = new List<ParsedZipEntry>();
        if (filter.Length == 0)
        {
            filtered = entries;
        }
        else
        {
            for (int i = 0; i < entries.Count; i++)
            {
                if (entries[i].Name.ToLowerInvariant().IndexOf(filter, StringComparison.Ordinal) >= 0)
                {
                    filtered.Add(entries[i]);
                }
            }
        }

        int filteredTotal = filtered.Count;
        int start = (page - 1) * pageSize;
        int end = Math.Min(filteredTotal, start + pageSize);
        bool hasMore = (end < filteredTotal);

        StringBuilder sb = new StringBuilder(Math.Max(64, (end > start ? (end - start) * 128 : 16)));
        sb.Append('[');
        if (start < filteredTotal)
        {
            for (int i = start; i < end; i++)
            {
                if (i > start) sb.Append(',');
                ParsedZipEntry e = filtered[i];
                sb.Append("{\"name\":").Append(JsonStr(e.Name))
                  .Append(",\"type\":").Append(JsonStr(e.Type))
                  .Append(",\"size\":").Append(e.UncompSize.ToString(CultureInfo.InvariantCulture))
                  .Append(",\"compressed_size\":").Append(e.CompSize.ToString(CultureInfo.InvariantCulture))
                  .Append(",\"mtime\":").Append(e.Mtime.ToString(CultureInfo.InvariantCulture))
                  .Append(",\"crc32\":").Append(JsonStr(e.Crc32.ToString("x8", CultureInfo.InvariantCulture)))
                  .Append(",\"method\":").Append(JsonStr(e.Method == 8 ? "deflate" : "store"))
                  .Append(",\"mode\":").Append(e.Mode.ToString(CultureInfo.InvariantCulture))
                  .Append(",\"symlink_target\":").Append(JsonStr(e.SymlinkTarget))
                  .Append(",\"unsafe_reason\":").Append(JsonStr(e.UnsafeReason))
                  .Append(",\"encrypted\":").Append(e.Encrypted ? "true" : "false")
                  .Append('}');
            }
        }
        sb.Append(']');

        PutStr(objOut, binOut, "ok", "1");
        PutStr(objOut, binOut, "archive", archiveFull);
        PutStr(objOut, binOut, "format", "zip");
        PutStr(objOut, binOut, "size", fileSize.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "total_entries", entries.Count.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "filtered_entries", filteredTotal.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "files", filesCount.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "directories", dirsCount.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "symlinks", symlinksCount.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "total_uncompressed_bytes", totalUncomp.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "safe", violations == 0L ? "1" : "0");
        PutStr(objOut, binOut, "violation_count", violations.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "first_violation", firstViolation);
        PutStr(objOut, binOut, "page", page.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "page_size", pageSize.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "has_more", hasMore ? "1" : "0");
        PutStr(objOut, binOut, "entries_json", sb.ToString());
    }

    private static void HandleExtract(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string format = ArgStr(args, "format", "").Trim().ToLowerInvariant();
        if (format.Length == 0) format = "zip";
        if (format != "zip")
        {
            SetErr(objOut, binOut, "unsupported_format", "unsupported archive format: " + format);
            return;
        }
        string archiveRaw = ArgStr(args, "archive", "").Trim();
        if (archiveRaw.Length == 0) archiveRaw = ArgStr(args, "path", "").Trim();
        if (archiveRaw.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "archive path is required");
            return;
        }
        string outputRaw = ArgStr(args, "output", "").Trim();
        if (outputRaw.Length == 0) outputRaw = ArgStr(args, "dest", "").Trim();
        if (outputRaw.Length == 0)
        {
            SetErr(objOut, binOut, "invalid_argument", "output directory is required");
            return;
        }

        string overwriteRaw = ArgStr(args, "overwrite", "").Trim().ToLowerInvariant();
        bool overwrite = false;
        if (overwriteRaw.Length == 0 || overwriteRaw == "0" || overwriteRaw == "false") overwrite = false;
        else if (overwriteRaw == "1" || overwriteRaw == "true") overwrite = true;
        else
        {
            SetErr(objOut, binOut, "invalid_argument", "overwrite must be 1, 0, true or false");
            return;
        }

        string passwordText = ArgStr(args, "password", "");
        byte[] passwordBytes = passwordText.Length == 0 ? null : Encoding.UTF8.GetBytes(passwordText);
        if (passwordBytes != null && passwordBytes.Length > 1024)
        {
            SetErr(objOut, binOut, "invalid_argument", "password must not exceed 1024 UTF-8 bytes");
            return;
        }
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
        long maxTotalBytes = DefaultMaxTotalBytes;
        string maxBytesRaw = ArgStr(args, "max_total_bytes", "").Trim();
        if (maxBytesRaw.Length > 0)
        {
            if (!long.TryParse(maxBytesRaw, NumberStyles.Integer, CultureInfo.InvariantCulture, out maxTotalBytes) || maxTotalBytes < 0L)
            {
                SetErr(objOut, binOut, "invalid_argument", "max_total_bytes must be a non-negative integer");
                return;
            }
        }

        List<string> allowedNorm;
        if (!TryParseAllowedRootsNorm(args, objOut, binOut, out allowedNorm)) return;
        bool restricted = (allowedNorm.Count > 0);

        string archiveFull;
        string outputAbs;
        try
        {
            archiveFull = Path.GetFullPath(archiveRaw);
            outputAbs = Path.GetFullPath(outputRaw);
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "invalid_argument", "invalid path: " + DescribeError(ex));
            return;
        }
        if (restricted && !WithinAny(NormalizeForCompare(archiveFull), allowedNorm))
        {
            SetErr(objOut, binOut, "permission_denied", "archive path outside allowed_roots: " + archiveRaw);
            return;
        }
        if (restricted && !WithinAny(NormalizeForCompare(outputAbs), allowedNorm))
        {
            SetErr(objOut, binOut, "permission_denied", "output path outside allowed_roots: " + outputRaw);
            return;
        }

        if (IsSymlinkPath(outputAbs))
        {
            SetErr(objOut, binOut, "unsafe_archive_entry", "refusing to extract into symlink output path: " + outputAbs);
            return;
        }
        if (File.Exists(outputAbs) && !Directory.Exists(outputAbs))
        {
            SetErr(objOut, binOut, "not_a_directory", "output path exists and is not a directory: " + outputAbs);
            return;
        }

        List<ParsedZipEntry> entries;
        long fileSize;
        if (!TryParseZipArchive(archiveFull, objOut, binOut, passwordBytes, false, out entries, out fileSize)) return;

        long filesCount, dirsCount, symlinksCount, totalUncomp, violations;
        string firstViolation;
        ValidateZipEntries(entries, out filesCount, out dirsCount, out symlinksCount, out totalUncomp, out violations, out firstViolation);
        if (violations > 0L)
        {
            SetErr(objOut, binOut, "unsafe_archive_entry", firstViolation);
            return;
        }
        if (filesCount + symlinksCount > maxFiles)
        {
            SetErr(objOut, binOut, "payload_too_large", "archive exceeds max_files limit (" + maxFiles.ToString(CultureInfo.InvariantCulture) + ")");
            return;
        }
        if (totalUncomp > maxTotalBytes)
        {
            SetErr(objOut, binOut, "payload_too_large", "archive exceeds max_total_bytes limit (" + maxTotalBytes.ToString(CultureInfo.InvariantCulture) + ")");
            return;
        }

        string outputBaseNorm = NormalizeForCompare(outputAbs);
        Dictionary<string, Dictionary<string, string>> dirCache = new Dictionary<string, Dictionary<string, string>>(StringComparer.Ordinal);

        for (int i = 0; i < entries.Count; i++)
        {
            ParsedZipEntry ent = entries[i];
            string targetPath = BuildChildPath(outputAbs, ent.Segments);
            string targetNorm = NormalizeForCompare(targetPath);
            if (!WithinOrEqual(targetNorm, outputBaseNorm) || (restricted && !WithinAny(targetNorm, allowedNorm)))
            {
                SetErr(objOut, binOut, "permission_denied", "extracted path outside allowed boundary: " + ent.Name);
                return;
            }
            string cur = outputAbs;
            for (int s = 0; s < ent.Segments.Length; s++)
            {
                string seg = ent.Segments[s];
                string next = Path.Combine(cur, seg);
                if (Directory.Exists(cur))
                {
                    Dictionary<string, string> lmap = GetLowerDirMap(cur, dirCache);
                    string existingName;
                    if (lmap.TryGetValue(seg.ToLowerInvariant(), out existingName) && existingName != seg)
                    {
                        SetErr(objOut, binOut, "unsafe_archive_entry", "case_conflict: destination already has " + existingName + " conflicting with " + ent.Name);
                        return;
                    }
                }
                bool nextLink = IsSymlinkPath(next);
                bool nextExists = nextLink || File.Exists(next) || Directory.Exists(next);
                bool isLast = (s == ent.Segments.Length - 1);
                if (!isLast)
                {
                    if (nextExists)
                    {
                        if (nextLink)
                        {
                            SetErr(objOut, binOut, "unsafe_archive_entry", "symlink_escape: existing symlink ancestor at " + next);
                            return;
                        }
                        if (!Directory.Exists(next))
                        {
                            SetErr(objOut, binOut, "not_a_directory", "existing non-directory ancestor at " + next);
                            return;
                        }
                    }
                }
                else if (nextExists)
                {
                    if (ent.Type == "dir")
                    {
                        if (nextLink)
                        {
                            SetErr(objOut, binOut, "unsafe_archive_entry", "symlink_escape: existing symlink at directory target " + next);
                            return;
                        }
                        if (!Directory.Exists(next))
                        {
                            SetErr(objOut, binOut, "not_a_directory", "existing file blocks directory extraction: " + next);
                            return;
                        }
                    }
                    else
                    {
                        if (!overwrite)
                        {
                            SetErr(objOut, binOut, "already_exists", "destination already exists: " + next);
                            return;
                        }
                        if (Directory.Exists(next) && !nextLink)
                        {
                            SetErr(objOut, binOut, "not_a_file", "cannot overwrite existing directory with file: " + next);
                            return;
                        }
                    }
                }
                cur = next;
            }
        }

        try
        {
            Directory.CreateDirectory(outputAbs);
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "io_error", "cannot create output directory: " + DescribeError(ex));
            return;
        }

        long filesExtracted = 0L;
        long dirsExtracted = 0L;
        long symlinksExtracted = 0L;
        long bytesExtracted = 0L;

        try
        {
            using (FileStream fs = new FileStream(archiveFull, FileMode.Open, FileAccess.Read, FileShare.Read))
            {
                for (int i = 0; i < entries.Count; i++)
                {
                    ParsedZipEntry ent = entries[i];
                    if (ent.Type == "symlink") continue;
                    string targetPath = BuildChildPath(outputAbs, ent.Segments);
                    if (ent.Type == "dir")
                    {
                        Directory.CreateDirectory(targetPath);
                        dirsExtracted++;
                        continue;
                    }
                    string parentDir = Path.GetDirectoryName(targetPath);
                    if (!string.IsNullOrEmpty(parentDir)) Directory.CreateDirectory(parentDir);
                    if (IsSymlinkPath(targetPath))
                    {
                        if (Directory.Exists(targetPath)) Directory.Delete(targetPath, false);
                        else File.Delete(targetPath);
                    }
                    long remaining = maxTotalBytes - bytesExtracted;
                    long written;
                    using (FileStream outFs = new FileStream(targetPath, FileMode.Create, FileAccess.Write, FileShare.None))
                    {
                        if (!TryDecompressEntry(fs, ent, outFs, remaining, objOut, binOut, passwordBytes, out written))
                        {
                            outFs.Close();
                            try { File.Delete(targetPath); } catch { }
                            return;
                        }
                    }
#if NET8_0_OR_GREATER
                    if (ent.Mode >= 0 && !IsWindows)
                    {
                        try { File.SetUnixFileMode(targetPath, (UnixFileMode)(ent.Mode & 0x1FF)); } catch { }
                    }
#endif
                    filesExtracted++;
                    bytesExtracted += written;
                }
            }

            for (int i = 0; i < entries.Count; i++)
            {
                ParsedZipEntry ent = entries[i];
                if (ent.Type != "symlink") continue;
                string targetPath = BuildChildPath(outputAbs, ent.Segments);
                string parentDir = Path.GetDirectoryName(targetPath);
                if (!string.IsNullOrEmpty(parentDir)) Directory.CreateDirectory(parentDir);
                if (IsSymlinkPath(targetPath) || File.Exists(targetPath) || Directory.Exists(targetPath))
                {
                    if (Directory.Exists(targetPath)) Directory.Delete(targetPath, false);
                    else File.Delete(targetPath);
                }
#if NET8_0_OR_GREATER
                File.CreateSymbolicLink(targetPath, ent.SymlinkTarget);
                symlinksExtracted++;
#else
                SetErr(objOut, binOut, "io_error", "creating symlinks is not supported on .NET Framework 3.5");
                return;
#endif
            }
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "io_error", "extraction failed: " + DescribeError(ex));
            return;
        }

        sw.Stop();
        PutStr(objOut, binOut, "ok", "1");
        PutStr(objOut, binOut, "archive", archiveFull);
        PutStr(objOut, binOut, "output", outputAbs);
        PutStr(objOut, binOut, "format", "zip");
        PutStr(objOut, binOut, "files", filesExtracted.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "directories", dirsExtracted.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "symlinks", symlinksExtracted.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "bytes_extracted", bytesExtracted.ToString(CultureInfo.InvariantCulture));
        PutStr(objOut, binOut, "duration_ms", sw.ElapsedMilliseconds.ToString(CultureInfo.InvariantCulture));
    }

    private static bool TryParseAllowedRootsNorm(
        Dictionary<string, byte[]> args,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut,
        out List<string> allowedNorm)
    {
        List<string> allowedRaw = ParseLines(ArgStr(args, "allowed_roots", ""));
        allowedNorm = new List<string>(allowedRaw.Count);
        for (int i = 0; i < allowedRaw.Count; i++)
        {
            try
            {
                allowedNorm.Add(NormalizeForCompare(Path.GetFullPath(allowedRaw[i])));
            }
            catch (Exception ex)
            {
                SetErr(objOut, binOut, "invalid_argument", "cannot resolve allowed_roots entry: " + DescribeError(ex));
                return false;
            }
        }
        return true;
    }

    private static bool TryParseZipArchive(
        string archiveFull,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut,
        byte[] passwordBytes,
        bool forList,
        out List<ParsedZipEntry> entries,
        out long fileSize)
    {
        entries = null;
        fileSize = 0L;
        if (!PathExistsAny(archiveFull))
        {
            SetErr(objOut, binOut, "path_not_found", "archive not found: " + archiveFull);
            return false;
        }
        if (Directory.Exists(archiveFull) || !File.Exists(archiveFull))
        {
            SetErr(objOut, binOut, "invalid_argument", "archive path is not a regular file: " + archiveFull);
            return false;
        }

        try
        {
            using (FileStream fs = new FileStream(archiveFull, FileMode.Open, FileAccess.Read, FileShare.Read))
            {
                fileSize = fs.Length;
                if (fileSize < 22L)
                {
                    SetErr(objOut, binOut, "corrupt_archive", "archive is too small to be a valid ZIP file");
                    return false;
                }
                int tailLen = (int)Math.Min(fileSize, 65557L);
                long tailStart = fileSize - tailLen;
                byte[] tailBuf = new byte[tailLen];
                fs.Seek(tailStart, SeekOrigin.Begin);
                if (ReadExact(fs, tailBuf, 0, tailLen) != tailLen)
                {
                    SetErr(objOut, binOut, "corrupt_archive", "failed reading archive EOCD");
                    return false;
                }
                int eocdInTail = -1;
                for (int i = tailLen - 22; i >= 0; i--)
                {
                    if (ReadU32LE(tailBuf, i) == 0x06054B50U)
                    {
                        ushort commentLen = ReadU16LE(tailBuf, i + 20);
                        if (i + 22 + commentLen == tailLen)
                        {
                            eocdInTail = i;
                            break;
                        }
                    }
                }
                if (eocdInTail < 0)
                {
                    SetErr(objOut, binOut, "corrupt_archive", "ZIP end of central directory signature not found");
                    return false;
                }
                long eocdPos = tailStart + eocdInTail;
                ushort diskNum = ReadU16LE(tailBuf, eocdInTail + 4);
                ushort cdDisk = ReadU16LE(tailBuf, eocdInTail + 6);
                ushort diskEntries = ReadU16LE(tailBuf, eocdInTail + 8);
                ushort totalEntries = ReadU16LE(tailBuf, eocdInTail + 10);
                uint cdSize = ReadU32LE(tailBuf, eocdInTail + 12);
                uint cdOffset = ReadU32LE(tailBuf, eocdInTail + 16);

                if (diskNum != 0 || cdDisk != 0 || diskEntries != totalEntries)
                {
                    SetErr(objOut, binOut, "unsupported_format", "multi-disk ZIP archives are not supported");
                    return false;
                }
                if (totalEntries == 0xFFFF || cdSize == 0xFFFFFFFFU || cdOffset == 0xFFFFFFFFU)
                {
                    SetErr(objOut, binOut, "unsupported_format", "ZIP64 archives are not supported");
                    return false;
                }
                if ((long)cdOffset + (long)cdSize > eocdPos)
                {
                    SetErr(objOut, binOut, "corrupt_archive", "central directory extends beyond archive bounds");
                    return false;
                }

                byte[] cdBuf = new byte[cdSize];
                if (cdSize > 0U)
                {
                    fs.Seek(cdOffset, SeekOrigin.Begin);
                    if (ReadExact(fs, cdBuf, 0, (int)cdSize) != (int)cdSize)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "failed reading central directory");
                        return false;
                    }
                }

                entries = new List<ParsedZipEntry>(totalEntries);
                int pos = 0;
                byte[] lfhBuf = new byte[30];
                for (int idx = 0; idx < totalEntries; idx++)
                {
                    if (pos + 46 > cdBuf.Length)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "truncated central directory header");
                        return false;
                    }
                    if (ReadU32LE(cdBuf, pos) != 0x02014B50U)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "invalid central directory signature");
                        return false;
                    }
                    ushort flags = ReadU16LE(cdBuf, pos + 8);
                    ushort method = ReadU16LE(cdBuf, pos + 10);
                    ushort dosTime = ReadU16LE(cdBuf, pos + 12);
                    ushort dosDate = ReadU16LE(cdBuf, pos + 14);
                    uint crc32 = ReadU32LE(cdBuf, pos + 16);
                    uint compSize = ReadU32LE(cdBuf, pos + 20);
                    uint uncompSize = ReadU32LE(cdBuf, pos + 24);
                    ushort nameLen = ReadU16LE(cdBuf, pos + 28);
                    ushort extraLen = ReadU16LE(cdBuf, pos + 30);
                    ushort commentLen = ReadU16LE(cdBuf, pos + 32);
                    uint extAttr = ReadU32LE(cdBuf, pos + 38);
                    uint localOffset = ReadU32LE(cdBuf, pos + 42);

                    if (pos + 46 + nameLen + extraLen + commentLen > cdBuf.Length)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "central directory entry extends past directory end");
                        return false;
                    }
                    if (method != 0 && method != 8)
                    {
                        SetErr(objOut, binOut, "unsupported_format", "unsupported compression method: " + method.ToString(CultureInfo.InvariantCulture));
                        return false;
                    }
                    if ((long)localOffset + 30L > fileSize)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "local file header out of archive bounds");
                        return false;
                    }
                    fs.Seek(localOffset, SeekOrigin.Begin);
                    if (ReadExact(fs, lfhBuf, 0, 30) != 30 || ReadU32LE(lfhBuf, 0) != 0x04034B50U)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "invalid local file header signature");
                        return false;
                    }
                    ushort lhNameLen = ReadU16LE(lfhBuf, 26);
                    ushort lhExtraLen = ReadU16LE(lfhBuf, 28);
                    long dataOffset = (long)localOffset + 30L + lhNameLen + lhExtraLen;
                    if (dataOffset + (long)compSize > fileSize)
                    {
                        SetErr(objOut, binOut, "corrupt_archive", "entry payload extends past archive end");
                        return false;
                    }

                    byte[] nameBytes = new byte[nameLen];
                    Buffer.BlockCopy(cdBuf, pos + 46, nameBytes, 0, nameLen);
                    bool validUtf8 = IsValidUtf8(nameBytes);
                    string name = Encoding.UTF8.GetString(nameBytes);
                    int unixMode = (int)((extAttr >> 16) & 0xFFFFU);
                    bool isSym = ((unixMode & 0xF000) == 0xA000);
                    bool isDir = !isSym && (
                        name.EndsWith("/", StringComparison.Ordinal) ||
                        name.EndsWith("\\", StringComparison.Ordinal) ||
                        ((unixMode & 0xF000) == 0x4000) ||
                        (unixMode == 0 && ((extAttr & 0x10U) != 0U) && uncompSize == 0U)
                    );

                    ParsedZipEntry ent = new ParsedZipEntry();
                    ent.Name = name;
                    ent.NameBytes = nameBytes;
                    ent.ValidUtf8 = validUtf8;
                    ent.Type = isSym ? "symlink" : (isDir ? "dir" : "file");
                    ent.UncompSize = (long)uncompSize;
                    ent.CompSize = (long)compSize;
                    ent.Mtime = DosToUnixSec(dosTime, dosDate);
                    ent.Crc32 = crc32;
                    ent.Method = method;
                    ent.Mode = unixMode != 0 ? (unixMode & 0x0FFF) : -1;
                    ent.DataOffset = dataOffset;
                    ent.SymlinkTarget = "";
                    ent.RelPath = "";
                    ent.Segments = new string[0];
                    ent.UnsafeReason = "";
                    ent.Encrypted = (flags & 0x01) != 0;
                    ent.Flags = flags;
                    ent.DosTime = dosTime;

                    if (isSym)
                    {
                        if (ent.UncompSize > MaxSymlinkTargetBytes)
                        {
                            ent.UnsafeReason = "symlink_escape: symlink target exceeds maximum length";
                        }
                        else if (forList && ent.Encrypted && (passwordBytes == null || passwordBytes.Length == 0))
                        {
                            ent.UnsafeReason = "encrypted_symlink: password required to inspect symlink target";
                        }
                        else
                        {
                            using (MemoryStream ms = new MemoryStream())
                            {
                                long written;
                                if (!TryDecompressEntry(fs, ent, ms, MaxSymlinkTargetBytes, objOut, binOut, passwordBytes, out written))
                                {
                                    return false;
                                }
                                byte[] tgtBytes = ms.ToArray();
                                if (!IsValidUtf8(tgtBytes))
                                {
                                    ent.UnsafeReason = "control_char: invalid UTF-8 in symlink target";
                                }
                                else
                                {
                                    ent.SymlinkTarget = Encoding.UTF8.GetString(tgtBytes);
                                }
                            }
                        }
                    }

                    entries.Add(ent);
                    pos += 46 + nameLen + extraLen + commentLen;
                }
                return true;
            }
        }
        catch (UnauthorizedAccessException)
        {
            SetErr(objOut, binOut, "permission_denied", "archive not readable: " + archiveFull);
            return false;
        }
        catch (Exception ex)
        {
            SetErr(objOut, binOut, "corrupt_archive", "failed reading ZIP archive: " + DescribeError(ex));
            return false;
        }
    }

    private static void ValidateZipEntries(
        List<ParsedZipEntry> entries,
        out long filesCount,
        out long dirsCount,
        out long symlinksCount,
        out long totalUncomp,
        out long violations,
        out string firstViolation)
    {
        Dictionary<string, string> lowerExact = new Dictionary<string, string>(StringComparer.Ordinal);
        Dictionary<string, string> lowerType = new Dictionary<string, string>(StringComparer.Ordinal);
        Dictionary<string, string> symlinkRelByLower = new Dictionary<string, string>(StringComparer.Ordinal);
        Dictionary<string, string> symlinkTargetByExact = new Dictionary<string, string>(StringComparer.Ordinal);

        for (int i = 0; i < entries.Count; i++)
        {
            ParsedZipEntry ent = entries[i];
            if (ent.UnsafeReason.Length > 0) continue;
            if (!ent.ValidUtf8)
            {
                ent.UnsafeReason = "control_char: invalid UTF-8 in entry name";
                continue;
            }
            if (HasControlChars(ent.Name))
            {
                ent.UnsafeReason = "control_char: entry name contains control character";
                continue;
            }
            if (IsAbsoluteZipPath(ent.Name))
            {
                ent.UnsafeReason = "absolute_path: entry path must be relative";
                continue;
            }
            string unified = ent.Name.Replace('\\', '/');
            string trimmed = unified.EndsWith("/", StringComparison.Ordinal) ? unified.Substring(0, unified.Length - 1) : unified;
            if (trimmed.Length == 0)
            {
                ent.UnsafeReason = "path_traversal: empty entry path";
                continue;
            }
            string[] segs = trimmed.Split('/');
            string segErr = "";
            for (int s = 0; s < segs.Length; s++)
            {
                string seg = segs[s];
                if (seg.Length == 0 || seg == "." || seg == "..")
                {
                    segErr = "path_traversal: entry contains traversal or empty segment";
                    break;
                }
                if (IsWindows && HasInvalidWinChars(seg))
                {
                    segErr = "control_char: entry contains invalid Windows filename character";
                    break;
                }
            }
            if (segErr.Length > 0)
            {
                ent.UnsafeReason = segErr;
                continue;
            }
            ent.RelPath = string.Join("/", segs);
            ent.Segments = segs;

            string prefix = "";
            string parentErr = "";
            for (int s = 0; s < segs.Length - 1; s++)
            {
                prefix = prefix.Length == 0 ? segs[s] : (prefix + "/" + segs[s]);
                string lp = prefix.ToLowerInvariant();
                string prevExact;
                if (lowerExact.TryGetValue(lp, out prevExact))
                {
                    string prevType = lowerType[lp];
                    if (prevType != "dir")
                    {
                        parentErr = "case_conflict: parent directory collides with " + prevType + " " + prevExact;
                        break;
                    }
                    if (prevExact != prefix)
                    {
                        parentErr = "case_conflict: case-insensitive directory collision between " + prevExact + " and " + prefix;
                        break;
                    }
                }
                else
                {
                    lowerExact[lp] = prefix;
                    lowerType[lp] = "dir";
                }
            }
            if (parentErr.Length > 0)
            {
                ent.UnsafeReason = parentErr;
                continue;
            }

            string lowRel = ent.RelPath.ToLowerInvariant();
            string existingExact;
            if (lowerExact.TryGetValue(lowRel, out existingExact))
            {
                string existingType = lowerType[lowRel];
                if (ent.Type == "dir" && existingType == "dir")
                {
                    if (existingExact != ent.RelPath)
                    {
                        ent.UnsafeReason = "case_conflict: case-insensitive directory collision between " + existingExact + " and " + ent.RelPath;
                        continue;
                    }
                }
                else if (existingType != ent.Type)
                {
                    ent.UnsafeReason = "case_conflict: path type collision between " + existingExact + " (" + existingType + ") and " + ent.RelPath + " (" + ent.Type + ")";
                    continue;
                }
                else if (existingExact != ent.RelPath)
                {
                    ent.UnsafeReason = "case_conflict: case-insensitive filename collision between " + existingExact + " and " + ent.RelPath;
                    continue;
                }
                else
                {
                    ent.UnsafeReason = "case_conflict: duplicate archive entry " + ent.RelPath;
                    continue;
                }
            }
            else
            {
                lowerExact[lowRel] = ent.RelPath;
                lowerType[lowRel] = ent.Type;
            }

            if (ent.Type == "symlink")
            {
                string tgt = ent.SymlinkTarget;
                if (tgt.Length == 0)
                {
                    ent.UnsafeReason = "symlink_escape: empty symlink target";
                    continue;
                }
                if (HasControlChars(tgt))
                {
                    ent.UnsafeReason = "control_char: symlink target contains control character";
                    continue;
                }
                if (IsAbsoluteZipPath(tgt))
                {
                    ent.UnsafeReason = "symlink_escape: absolute symlink target is forbidden";
                    continue;
                }
                if (ResolveRelativeTarget(segs, segs.Length - 1, tgt) == null)
                {
                    ent.UnsafeReason = "symlink_escape: symlink target escapes archive root";
                    continue;
                }
                symlinkRelByLower[lowRel] = ent.RelPath;
                symlinkTargetByExact[ent.RelPath] = tgt;
            }
        }

        for (int i = 0; i < entries.Count; i++)
        {
            ParsedZipEntry ent = entries[i];
            if (ent.UnsafeReason.Length > 0 || ent.RelPath.Length == 0) continue;
            string prefix = "";
            for (int s = 0; s < ent.Segments.Length - 1; s++)
            {
                prefix = prefix.Length == 0 ? ent.Segments[s] : (prefix + "/" + ent.Segments[s]);
                if (symlinkRelByLower.ContainsKey(prefix.ToLowerInvariant()))
                {
                    ent.UnsafeReason = "symlink_escape: entry traverses archive symlink ancestor " + prefix;
                    break;
                }
            }
            if (ent.UnsafeReason.Length > 0) continue;

            if (ent.Type == "symlink")
            {
                string curPath = ent.RelPath;
                Dictionary<string, bool> visited = new Dictionary<string, bool>(StringComparer.Ordinal);
                visited[curPath.ToLowerInvariant()] = true;
                int hops = 0;
                while (hops < 32)
                {
                    string tgt;
                    if (!symlinkTargetByExact.TryGetValue(curPath, out tgt)) break;
                    string[] curSegs = curPath.Split('/');
                    string resolvedRel = ResolveRelativeTarget(curSegs, curSegs.Length - 1, tgt);
                    if (resolvedRel == null)
                    {
                        ent.UnsafeReason = "symlink_escape: symlink chain escapes archive root";
                        break;
                    }
                    string resolvedLow = resolvedRel.ToLowerInvariant();
                    string nextSym;
                    if (symlinkRelByLower.TryGetValue(resolvedLow, out nextSym))
                    {
                        if (visited.ContainsKey(resolvedLow))
                        {
                            ent.UnsafeReason = "symlink_escape: symlink target loop detected";
                            break;
                        }
                        visited[resolvedLow] = true;
                        curPath = nextSym;
                        hops++;
                    }
                    else
                    {
                        break;
                    }
                }
                if (ent.UnsafeReason.Length == 0 && hops >= 32)
                {
                    ent.UnsafeReason = "symlink_escape: symlink chain exceeds maximum depth";
                }
            }
        }

        filesCount = 0L;
        dirsCount = 0L;
        symlinksCount = 0L;
        totalUncomp = 0L;
        violations = 0L;
        firstViolation = "";
        for (int i = 0; i < entries.Count; i++)
        {
            ParsedZipEntry ent = entries[i];
            if (ent.Type == "dir") dirsCount++;
            else if (ent.Type == "symlink") symlinksCount++;
            else filesCount++;
            totalUncomp += ent.UncompSize;
            if (ent.UnsafeReason.Length > 0)
            {
                violations++;
                if (firstViolation.Length == 0) firstViolation = ent.Name + ": " + ent.UnsafeReason;
            }
        }
    }

    private static bool TryDecompressEntry(
        FileStream fs,
        ParsedZipEntry ent,
        Stream dst,
        long maxBytes,
        Dictionary<string, object> objOut,
        Dictionary<string, byte[]> binOut,
        byte[] passwordBytes,
        out long totalWritten)
    {
        totalWritten = 0L;
        if (ent.UncompSize > maxBytes)
        {
            SetErr(objOut, binOut, "payload_too_large", "entry exceeds max_total_bytes limit: " + ent.Name);
            return false;
        }
        Stream source = fs;
        long compDataSize = ent.CompSize;
        bool encryptedPasswordVerified = false;
        if (ent.Encrypted)
        {
            if (passwordBytes == null || passwordBytes.Length == 0)
            {
                SetErr(objOut, binOut, "password_required", "archive entry is encrypted; provide password: " + ent.Name);
                return false;
            }
            if (ent.CompSize < 12L)
            {
                SetErr(objOut, binOut, "corrupt_archive", "truncated ZipCrypto header: " + ent.Name);
                return false;
            }
            fs.Seek(ent.DataOffset, SeekOrigin.Begin);
            byte[] header = new byte[12];
            if (ReadExact(fs, header, 0, 12) != 12)
            {
                SetErr(objOut, binOut, "corrupt_archive", "truncated ZipCrypto header: " + ent.Name);
                return false;
            }
            ZipCryptoState crypto = new ZipCryptoState(passwordBytes);
            crypto.DecryptInPlace(header, 0, 12);
            byte expectedCheck = ((ent.Flags & 0x08) != 0)
                ? (byte)((ent.DosTime >> 8) & 0xFF)
                : (byte)((ent.Crc32 >> 24) & 0xFFU);
            if (header[11] != expectedCheck)
            {
                SetErr(objOut, binOut, "invalid_password", "incorrect archive password for " + ent.Name);
                return false;
            }
            encryptedPasswordVerified = true;
            compDataSize = ent.CompSize - 12L;
            source = new ZipCryptoReadStream(fs, compDataSize, crypto);
        }
        else
        {
            fs.Seek(ent.DataOffset, SeekOrigin.Begin);
        }
        byte[] buf = new byte[CopyBufferSize];
        uint crc = 0U;

        if (ent.Method == 0)
        {
            if (compDataSize != ent.UncompSize)
            {
                SetErr(objOut, binOut, "corrupt_archive", "stored entry size mismatch: " + ent.Name);
                return false;
            }
            long rem = compDataSize;
            while (rem > 0L)
            {
                int toRead = (int)Math.Min((long)buf.Length, rem);
                int n = source.Read(buf, 0, toRead);
                if (n <= 0)
                {
                    SetErr(objOut, binOut, "corrupt_archive", "truncated stored entry: " + ent.Name);
                    return false;
                }
                totalWritten += n;
                if (totalWritten > maxBytes)
                {
                    SetErr(objOut, binOut, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                    return false;
                }
                crc = UpdateCrc32(crc, buf, n);
                dst.Write(buf, 0, n);
                rem -= n;
            }
        }
        else if (ent.Method == 8)
        {
            try
            {
                BoundedReadStream bounded = new BoundedReadStream(source, compDataSize);
                using (DeflateStream ds = new DeflateStream(bounded, CompressionMode.Decompress, true))
                {
                    int n;
                    while ((n = ds.Read(buf, 0, buf.Length)) > 0)
                    {
                        totalWritten += n;
                        if (totalWritten > maxBytes)
                        {
                            SetErr(objOut, binOut, "payload_too_large", "decompressed data exceeds max_total_bytes limit");
                            return false;
                        }
                        crc = UpdateCrc32(crc, buf, n);
                        dst.Write(buf, 0, n);
                    }
                }
            }
            catch (Exception ex)
            {
                if (encryptedPasswordVerified)
                {
                    SetErr(objOut, binOut, "invalid_password", "incorrect archive password for " + ent.Name);
                }
                else
                {
                    SetErr(objOut, binOut, "corrupt_archive", "failed to inflate entry " + ent.Name + ": " + DescribeError(ex));
                }
                return false;
            }
            if (totalWritten != ent.UncompSize)
            {
                if (encryptedPasswordVerified)
                {
                    SetErr(objOut, binOut, "invalid_password", "incorrect archive password for " + ent.Name);
                }
                else
                {
                    SetErr(objOut, binOut, "corrupt_archive", "inflated size mismatch for " + ent.Name);
                }
                return false;
            }
        }
        else
        {
            SetErr(objOut, binOut, "unsupported_format", "unsupported compression method: " + ent.Method.ToString(CultureInfo.InvariantCulture));
            return false;
        }

        if (crc != ent.Crc32)
        {
            if (encryptedPasswordVerified)
            {
                SetErr(objOut, binOut, "invalid_password", "incorrect archive password for " + ent.Name);
            }
            else
            {
                SetErr(objOut, binOut, "corrupt_archive", "CRC-32 mismatch for " + ent.Name);
            }
            return false;
        }
        return true;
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

    private static ushort ReadU16LE(byte[] b, int off)
    {
        return (ushort)(b[off] | (b[off + 1] << 8));
    }

    private static uint ReadU32LE(byte[] b, int off)
    {
        return (uint)b[off] | ((uint)b[off + 1] << 8) | ((uint)b[off + 2] << 16) | ((uint)b[off + 3] << 24);
    }

    private static long DosToUnixSec(ushort dosTime, ushort dosDate)
    {
        int year = ((dosDate >> 9) & 0x7F) + 1980;
        int month = (dosDate >> 5) & 0x0F;
        int day = dosDate & 0x1F;
        int hour = (dosTime >> 11) & 0x1F;
        int minute = (dosTime >> 5) & 0x3F;
        int second = (dosTime & 0x1F) * 2;
        if (month < 1 || month > 12 || day < 1 || day > 31) return 0L;
        try
        {
            DateTime dt = new DateTime(year, month, day, hour, minute, second, DateTimeKind.Utc);
            long sec = (long)(dt - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
            return sec > 0L ? sec : 0L;
        }
        catch
        {
            return 0L;
        }
    }

    private static bool IsValidUtf8(byte[] buf)
    {
        int i = 0;
        int len = buf.Length;
        while (i < len)
        {
            byte b0 = buf[i];
            if (b0 <= 0x7F) { i++; continue; }
            if (b0 >= 0xC2 && b0 <= 0xDF)
            {
                if (i + 1 >= len || (buf[i + 1] & 0xC0) != 0x80) return false;
                i += 2;
                continue;
            }
            if (b0 >= 0xE0 && b0 <= 0xEF)
            {
                if (i + 2 >= len) return false;
                byte b1 = buf[i + 1];
                byte b2 = buf[i + 2];
                if ((b1 & 0xC0) != 0x80 || (b2 & 0xC0) != 0x80) return false;
                if (b0 == 0xE0 && b1 < 0xA0) return false;
                if (b0 == 0xED && b1 >= 0xA0) return false;
                i += 3;
                continue;
            }
            if (b0 >= 0xF0 && b0 <= 0xF4)
            {
                if (i + 3 >= len) return false;
                byte b1 = buf[i + 1];
                byte b2 = buf[i + 2];
                byte b3 = buf[i + 3];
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

    private static bool HasControlChars(string s)
    {
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c < 0x20 || c == 0x7F || (c >= 0x80 && c <= 0x9F)) return true;
        }
        return false;
    }

    private static bool HasInvalidWinChars(string s)
    {
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c == '<' || c == '>' || c == ':' || c == '"' || c == '|' || c == '?' || c == '*') return true;
        }
        return false;
    }

    private static bool IsAbsoluteZipPath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        char c0 = p[0];
        if (c0 == '/' || c0 == '\\') return true;
        if (p.Length >= 2 && ((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) && p[1] == ':') return true;
        return false;
    }

    private static string ResolveRelativeTarget(string[] parentSegs, int parentLen, string target)
    {
        List<string> stack = new List<string>();
        for (int i = 0; i < parentLen; i++) stack.Add(parentSegs[i]);
        string[] tSegs = target.Replace('\\', '/').Split('/');
        for (int i = 0; i < tSegs.Length; i++)
        {
            string part = tSegs[i];
            if (part.Length == 0 || part == ".") continue;
            if (part == "..")
            {
                if (stack.Count == 0) return null;
                stack.RemoveAt(stack.Count - 1);
            }
            else
            {
                stack.Add(part);
            }
        }
        return string.Join("/", stack.ToArray());
    }

    private static string BuildChildPath(string baseDir, string[] segs)
    {
        string cur = baseDir;
        for (int i = 0; i < segs.Length; i++) cur = Path.Combine(cur, segs[i]);
        return cur;
    }

    private static Dictionary<string, string> GetLowerDirMap(string dirPath, Dictionary<string, Dictionary<string, string>> cache)
    {
        Dictionary<string, string> map;
        if (cache.TryGetValue(dirPath, out map)) return map;
        map = new Dictionary<string, string>(StringComparer.Ordinal);
        try
        {
            string[] items = Directory.GetFileSystemEntries(dirPath);
            for (int i = 0; i < items.Length; i++)
            {
                string name = Path.GetFileName(items[i]);
                if (!string.IsNullOrEmpty(name)) map[name.ToLowerInvariant()] = name;
            }
        }
        catch { }
        cache[dirPath] = map;
        return map;
    }

    private static string JsonStr(string s)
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
            else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
            else sb.Append(c);
        }
        return sb.Append('"').ToString();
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
        WriteLocalHeader(st.OutStream, 0x0800, 0, dosTime, dosDate, 0U, 0U, 0U, nameBytes);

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
        rec.Flags = 0x0800;

        st.SeenNames[entryName] = true;
        st.Entries.Add(rec);
        st.DirsCount++;
        return 1;
    }

    private static bool AddEncryptedFileEntry(string filePath, string rawName, PackState st)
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
        if (st.Entries.Count >= 0xFFFF)
        {
            st.FailCode = "payload_too_large";
            st.FailMsg = "archive exceeds ZIP32 entry limit (65535)";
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
            // Pass 1: stream CRC32 and exact uncompressed length before emitting ZipCrypto header.
            byte[] chunkBuf = new byte[StreamChunkSize];
            uint crc = 0U;
            long uncompLong = 0L;
            int n;
            while ((n = inFs.Read(chunkBuf, 0, chunkBuf.Length)) > 0)
            {
                crc = UpdateCrc32(crc, chunkBuf, n);
                uncompLong += n;
                if (uncompLong > 0xFFFFFFFFL)
                {
                    st.FailCode = "payload_too_large";
                    st.FailMsg = "file exceeds ZIP32 4GiB limit: " + entryName;
                    return false;
                }
            }
            if (st.OutStream.Position > 0xFFFFFFFFL)
            {
                st.FailCode = "payload_too_large";
                st.FailMsg = "archive exceeds ZIP32 4GiB limit";
                return false;
            }
            DateTime mtime = DateTime.UtcNow;
            try { mtime = File.GetLastWriteTime(filePath); } catch { }
            ushort dosTime;
            ushort dosDate;
            ToDosDateTime(mtime, out dosTime, out dosDate);
            ushort method = (st.Level > 0 && uncompLong > 0L) ? (ushort)8 : (ushort)0;
            byte[] nameBytes = Encoding.UTF8.GetBytes(entryName);
            uint localOffset = (uint)st.OutStream.Position;
            uint uncompSize = (uint)uncompLong;

            WriteLocalHeader(st.OutStream, 0x0801, method, dosTime, dosDate, crc, 0U, uncompSize, nameBytes);
            long dataStart = st.OutStream.Position;

            byte[] encryptionHeader = new byte[12];
#if NET8_0_OR_GREATER
            RandomNumberGenerator.Fill(encryptionHeader);
#else
            (st.Rng ?? RandomNumberGenerator.Create()).GetBytes(encryptionHeader);
#endif
            encryptionHeader[11] = (byte)((crc >> 24) & 0xFFU);
            ZipCryptoState crypto = new ZipCryptoState(st.PasswordBytes);
            crypto.EncryptInPlace(encryptionHeader, 0, 12);
            st.OutStream.Write(encryptionHeader, 0, 12);

            // Pass 2: stream-compress and encrypt into output without buffering the whole file.
            inFs.Seek(0L, SeekOrigin.Begin);
            long actualUncomp = 0L;
            ZipCryptoWriteStream cryptoOut = new ZipCryptoWriteStream(st.OutStream, crypto);
            if (method == 8)
            {
                using (DeflateStream ds = CreateDeflateStream(cryptoOut, st.Level))
                {
                    while ((n = inFs.Read(chunkBuf, 0, chunkBuf.Length)) > 0)
                    {
                        ds.Write(chunkBuf, 0, n);
                        actualUncomp += n;
                    }
                }
            }
            else
            {
                while ((n = inFs.Read(chunkBuf, 0, chunkBuf.Length)) > 0)
                {
                    cryptoOut.Write(chunkBuf, 0, n);
                    actualUncomp += n;
                }
            }
            if (actualUncomp != uncompLong)
            {
                st.FailCode = "io_error";
                st.FailMsg = "file changed size while archiving: " + entryName;
                return false;
            }

            long dataEnd = st.OutStream.Position;
            long compLong = dataEnd - dataStart;
            if (compLong > 0xFFFFFFFFL)
            {
                st.FailCode = "payload_too_large";
                st.FailMsg = "encrypted entry exceeds ZIP32 4GiB limit: " + entryName;
                return false;
            }
            uint compSize = (uint)compLong;
            st.OutStream.Seek((long)localOffset + 18L, SeekOrigin.Begin);
            WriteUInt32(st.OutStream, compSize);
            st.OutStream.Seek(dataEnd, SeekOrigin.Begin);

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
            rec.Flags = 0x0801;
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

    private static bool AddFileEntry(string filePath, string rawName, PackState st)
    {
        if (st.PasswordBytes != null && st.PasswordBytes.Length > 0) return AddEncryptedFileEntry(filePath, rawName, st);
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
            WriteLocalHeader(st.OutStream, 0x0800, method, dosTime, dosDate, 0U, 0U, 0U, nameBytes);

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
            rec.Flags = 0x0800;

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
        Stream s, ushort flags, ushort method, ushort dosTime, ushort dosDate,
        uint crc, uint compSize, uint uncompSize, byte[] nameBytes)
    {
        WriteUInt32(s, 0x04034B50U);
        WriteUInt16(s, 20);
        WriteUInt16(s, flags);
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
            WriteUInt16(s, ent.Flags == 0 ? (ushort)0x0800 : ent.Flags);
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
