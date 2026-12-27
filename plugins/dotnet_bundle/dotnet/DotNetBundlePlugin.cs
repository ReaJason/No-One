using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
#if NET8_MODERN
using System.Runtime.Loader;
using System.Threading.Tasks;
#endif

public sealed class NoOnePlugin
{
    private const long MaxDiskBundleBytes = 128L * 1024L * 1024L;
    private const int MaxDiskEntries = 8192;
    private const long MaxDiskUncompressedBytes = 512L * 1024L * 1024L;

    private const int MaxMemInlineBytes = 256 * 1024;
    private const int MaxMemBlobBytes = 16 * 1024 * 1024;
    private const int MaxMemEntries = 4096;
    private const long MaxMemUncompressedBytes = 64L * 1024L * 1024L;

    private const long MaxSingleAssemblyBytes = 64L * 1024L * 1024L;
    private const long MaxTotalLoadedAssemblyBytes = 256L * 1024L * 1024L;
    private const long MaxCompressionRatio = 200L;
    private const int MaxTypesLimit = 500;
    private const int MaxOutputCaptureBytes = 160 * 1024;
    private const int MaxStackCaptureBytes = 64 * 1024;
    private const int DefaultTimeoutMs = 10000;
    private const int MaxTimeoutMs = 60000;

    private static readonly uint[] Crc32Table = BuildCrc32Table();

    private sealed class ZipEntryMeta
    {
        public string Name;
        public string RelPath;
        public bool IsDir;
        public bool IsSymlink;
        public bool Encrypted;
        public ushort Method;
        public uint Crc32;
        public long CompSize;
        public long UncompSize;
        public long LocalOffset;
        public long DataOffset;
    }

    private struct ZipByteRange
    {
        public long Start;
        public long End;
    }

    private sealed class ZipByteRangeComparer : IComparer<ZipByteRange>
    {
        public int Compare(ZipByteRange x, ZipByteRange y)
        {
            if (x.Start < y.Start) return -1;
            if (x.Start > y.Start) return 1;
            if (x.End < y.End) return -1;
            if (x.End > y.End) return 1;
            return 0;
        }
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

    private sealed class BundleAssemblyRecord
    {
        public string SimpleName;
        public string EntryPath;
        public byte[] Bytes;
        public long SizeBytes;
        public ZipEntryMeta DiskZipEntry;
        public bool DiskSingleFile;
        public string Sha256;
        public Assembly Loaded;
    }

    private sealed class BundleResourceRecord
    {
        public string Name;
        public long Size;
        public string Source; // "archive" or assembly simple name
    }

    private sealed class ParentLeaseRef
    {
        public string ParentBundleId;
        public object ServiceObj;
    }

#if NET8_MODERN
    private sealed class BundleAlc : AssemblyLoadContext
    {
        private readonly NoOnePlugin _plugin;
        private readonly BundleHandle _bundle;
        private readonly string _coreDir;

        public BundleAlc(string bndId, NoOnePlugin plugin, BundleHandle bundle)
            : base("noone_bundle_" + bndId, true)
        {
            _plugin = plugin;
            _bundle = bundle;
            _coreDir = Path.GetDirectoryName(typeof(object).Assembly.Location) ?? "";
        }

        protected override Assembly Load(AssemblyName assemblyName)
        {
            if (assemblyName == null || string.IsNullOrEmpty(assemblyName.Name)) return null;
            Assembly local = _bundle.ResolveLocalAssembly(this, assemblyName.Name);
            if (local != null) return local;

            if (_bundle.ParentKind == "bundle" && _bundle.ParentServices.Count > 0)
            {
                // First pass: resolve locally across all parent bundles without falling back to Default ALC.
                for (int i = 0; i < _bundle.ParentServices.Count; i++)
                {
                    object svc = _bundle.ParentServices[i].ServiceObj;
                    if (svc == null) continue;
                    object[] asmHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "resolve_local", assemblyName.Name, asmHolder }) && asmHolder[0] is Assembly)
                        {
                            return (Assembly)asmHolder[0];
                        }
                    }
                    catch { }
                }

                // Second pass: fallback to parent ALC or assembly bytes.
                for (int i = 0; i < _bundle.ParentServices.Count; i++)
                {
                    object svc = _bundle.ParentServices[i].ServiceObj;
                    if (svc == null) continue;
                    object[] alcHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "get_alc", alcHolder }) && alcHolder[0] is AssemblyLoadContext)
                        {
                            AssemblyLoadContext parentAlc = (AssemblyLoadContext)alcHolder[0];
                            try
                            {
                                Assembly fromParent = parentAlc.LoadFromAssemblyName(assemblyName);
                                if (fromParent != null) return fromParent;
                            }
                            catch { }
                        }
                    }
                    catch { }
                    object[] bytesHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "resolve_assembly_bytes", assemblyName.Name, bytesHolder }) && bytesHolder[0] is byte[])
                        {
                            byte[] raw = (byte[])bytesHolder[0];
                            using (MemoryStream ms = new MemoryStream(raw, false))
                            {
                                return LoadFromStream(ms);
                            }
                        }
                    }
                    catch { }
                }
                return ResolveCoreBclOrThrow(assemblyName);
            }

            if (_bundle.ParentKind == "bcl_only")
            {
                return ResolveCoreBclOrThrow(assemblyName);
            }

            return null;
        }

        private Assembly ResolveCoreBclOrThrow(AssemblyName name)
        {
            string simple = name != null ? (name.Name ?? "") : "";
            if (!string.IsNullOrEmpty(simple) && !string.IsNullOrEmpty(_coreDir))
            {
                string candidate = Path.Combine(_coreDir, simple + ".dll");
                if (File.Exists(candidate))
                {
                    return AssemblyLoadContext.Default.LoadFromAssemblyPath(candidate);
                }
            }
            throw new FileNotFoundException("Assembly blocked by bcl_only parent context: " + simple);
        }
    }
#endif

    private sealed class BundleServiceBridge
    {
        private readonly BundleHandle _bundle;

        public BundleServiceBridge(BundleHandle bundle)
        {
            _bundle = bundle;
        }

        public override int GetHashCode() { return 0x424E4453; }

        public override bool Equals(object obj)
        {
            object[] msg = obj as object[];
            if (msg == null || msg.Length < 1) return false;
            string op = (msg[0] as string ?? "").Trim().ToLowerInvariant();
            if (op.Length == 0) return false;
            return _bundle.HandleServiceCall(op, msg);
        }
    }

    private sealed class BundleHandle
    {
        public readonly object Sync = new object();
        public string BundleId;
        public string Mode;
        public string Label;
        public string Path;
        public string Sha256;
        public long SizeBytes;
        public string SelectedTfm;
        public string EntryAssembly;
        public string ParentKind;
        public string ParentBundleId;
        public readonly List<string> ParentBundleIds = new List<string>();
        public readonly List<ParentLeaseRef> ParentServices = new List<ParentLeaseRef>();
        public long TotalAssemblyBytes;
        public long LoadedAtMs;
        public bool Unloaded;
        public readonly Dictionary<string, BundleAssemblyRecord> Assemblies = new Dictionary<string, BundleAssemblyRecord>(StringComparer.OrdinalIgnoreCase);
        public readonly List<BundleAssemblyRecord> OrderedAssemblies = new List<BundleAssemblyRecord>();
        public readonly List<BundleResourceRecord> ArchiveResources = new List<BundleResourceRecord>();
        public readonly Dictionary<string, bool> Leases = new Dictionary<string, bool>(StringComparer.Ordinal);
        public BundleServiceBridge ServiceBridge;
#if NET8_MODERN
        public BundleAlc Alc;
#else
        public ResolveEventHandler AppDomainResolveHandler;
#endif

        public byte[] ReadRecordBytes(BundleAssemblyRecord rec)
        {
            if (rec == null) return null;
            if (rec.Bytes != null) return rec.Bytes;
            if (Mode != "disk" || string.IsNullOrEmpty(Path)) return null;
            try
            {
                using (FileStream fs = new FileStream(Path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
                {
                    if (rec.DiskSingleFile)
                    {
                        long len = fs.Length;
                        if (len <= 0L || len > MaxSingleAssemblyBytes) return null;
                        byte[] buf = new byte[(int)len];
                        if (ReadExact(fs, buf, 0, buf.Length) != buf.Length) return null;
                        return buf;
                    }
                    if (rec.DiskZipEntry != null)
                    {
                        Dictionary<string, object> ignoredOut = new Dictionary<string, object>();
                        return DecompressZipEntry(fs, rec.DiskZipEntry, MaxSingleAssemblyBytes, ignoredOut);
                    }
                }
            }
            catch { }
            return null;
        }

        public Assembly ResolveLocalAssembly(
#if NET8_MODERN
            AssemblyLoadContext targetAlc,
#endif
            string simpleName)
        {
            if (string.IsNullOrEmpty(simpleName)) return null;
            string key = StripAssemblyExt(simpleName);
            lock (Sync)
            {
                if (Unloaded) return null;
                BundleAssemblyRecord rec;
                if (!Assemblies.TryGetValue(key, out rec)) return null;
                if (rec.Loaded != null) return rec.Loaded;
                byte[] raw = ReadRecordBytes(rec);
                if (raw == null || raw.Length == 0) return null;
#if NET8_MODERN
                using (MemoryStream ms = new MemoryStream(raw, false))
                {
                    rec.Loaded = targetAlc.LoadFromStream(ms);
                    return rec.Loaded;
                }
#else
                rec.Loaded = Assembly.Load(raw);
                return rec.Loaded;
#endif
            }
        }

        public bool HandleServiceCall(string op, object[] msg)
        {
            if (op == "check_allowed_roots")
            {
                string allowedRootsRaw = msg.Length >= 2 ? (msg[1] as string ?? "") : "";
                if (!DotNetExecCommon.HasAllowedRoots(allowedRootsRaw)) return true;
                if (Mode != "disk") return true;
                return !string.IsNullOrEmpty(Path) && DotNetExecCommon.CanonicalizeWithinAllowedRoots(Path, allowedRootsRaw) != null;
            }

            if (op == "resolve_local")
            {
                if (msg.Length < 3) return false;
                string simpleName = msg[1] as string;
                object[] holder = msg[2] as object[];
                if (string.IsNullOrEmpty(simpleName) || holder == null || holder.Length < 1) return false;
#if NET8_MODERN
                BundleAlc alc;
                lock (Sync)
                {
                    if (Unloaded || Alc == null) return false;
                    alc = Alc;
                }
                Assembly localAsm = ResolveLocalAssembly(alc, simpleName);
                if (localAsm == null) return false;
                holder[0] = localAsm;
                return true;
#else
                Assembly localAsm = ResolveLocalAssembly(simpleName);
                if (localAsm == null) return false;
                holder[0] = localAsm;
                return true;
#endif
            }

            if (op == "resolve_assembly_bytes")
            {
                if (msg.Length < 3) return false;
                string simpleName = msg[1] as string;
                if (string.IsNullOrEmpty(simpleName)) return false;
                string key = StripAssemblyExt(simpleName);
                BundleAssemblyRecord foundRec = null;
                lock (Sync)
                {
                    if (Unloaded) return false;
                    Assemblies.TryGetValue(key, out foundRec);
                }
                byte[] foundBytes = ReadRecordBytes(foundRec);
                if (foundBytes == null) return false;
                if (msg[2] is object[])
                {
                    object[] holder = (object[])msg[2];
                    if (holder.Length < 1) return false;
                    holder[0] = foundBytes;
                    return true;
                }
                if (msg[2] is byte[][])
                {
                    byte[][] holder = (byte[][])msg[2];
                    if (holder.Length < 1) return false;
                    holder[0] = foundBytes;
                    return true;
                }
                return false;
            }

            if (op == "list_assembly_bytes")
            {
                if (msg.Length < 2) return false;
                List<BundleAssemblyRecord> recs = new List<BundleAssemblyRecord>();
                lock (Sync)
                {
                    if (Unloaded) return false;
                    for (int i = 0; i < OrderedAssemblies.Count; i++)
                    {
                        recs.Add(OrderedAssemblies[i]);
                    }
                }
                List<byte[]> all = new List<byte[]>();
                for (int i = 0; i < recs.Count; i++)
                {
                    byte[] raw = ReadRecordBytes(recs[i]);
                    if (raw != null && raw.Length > 0) all.Add(raw);
                }
                if (msg[1] is object[])
                {
                    object[] holder = (object[])msg[1];
                    if (holder.Length < 1) return false;
                    holder[0] = all;
                    return true;
                }
                if (msg[1] is byte[][][])
                {
                    byte[][][] holder = (byte[][][])msg[1];
                    if (holder.Length < 1) return false;
                    holder[0] = all.ToArray();
                    return true;
                }
                return false;
            }

            if (op == "acquire_lease")
            {
                if (msg.Length < 2) return false;
                string leaseId = msg[1] as string;
                if (string.IsNullOrEmpty(leaseId)) return false;
                lock (Sync)
                {
                    if (Unloaded) return false;
                    Leases[leaseId] = true;
                    return true;
                }
            }

            if (op == "release_lease")
            {
                if (msg.Length < 2) return false;
                string leaseId = msg[1] as string;
                if (string.IsNullOrEmpty(leaseId)) return false;
                lock (Sync)
                {
                    return Leases.Remove(leaseId);
                }
            }

            if (op == "get_alc")
            {
                if (msg.Length < 2) return false;
                object[] holder = msg[1] as object[];
                if (holder == null || holder.Length < 1) return false;
#if NET8_MODERN
                lock (Sync)
                {
                    if (Unloaded || Alc == null) return false;
                    holder[0] = Alc;
                    return true;
                }
#else
                return false;
#endif
            }

            return false;
        }
    }

    private sealed class InvokeTaskState
    {
        public NoOnePlugin Owner;
        public MethodInfo Method;
        public object Target;
        public object[] Params;
        public object Result;
        public Exception Error;
        public ManualResetEvent Done = new ManualResetEvent(false);
        public int DoneClosed;
        public int CompletionState;

        public void Run()
        {
            try
            {
                object r = Method.Invoke(Target, Params);
                r = UnwrapTaskResult(r);
                Result = r;
            }
            catch (TargetInvocationException tie)
            {
                Error = tie.InnerException ?? tie;
            }
            catch (Exception ex)
            {
                Error = ex;
            }
            finally
            {
                if (Interlocked.CompareExchange(ref CompletionState, 1, 0) == 2 && Owner != null)
                {
                    Interlocked.Decrement(ref Owner._hungThreads);
                }
                ManualResetEvent ev = Done;
                if (ev != null) { try { ev.Set(); } catch { } }
                DotNetExecCommon.DualCloseEvent(ref Done, ref DoneClosed);
            }
        }
    }

    private readonly object _sync = new object();
    private readonly Dictionary<string, BundleHandle> _bundles = new Dictionary<string, BundleHandle>(StringComparer.Ordinal);
    private Dictionary<string, object> _hostCtx;
    private long _totalLoadedAssemblyBytes;
    private int _hungThreads;

    public override int GetHashCode() { return 0x444E4250; }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string cmd = ctx[0] as string;
        if (cmd == "close")
        {
            CloseAllForce();
            return true;
        }
        if (cmd != "exec" || ctx.Length < 3) return false;

        if (ctx.Length >= 4 && ctx[3] is Dictionary<string, object>)
        {
            lock (_sync) { _hostCtx = (Dictionary<string, object>)ctx[3]; }
        }

        Dictionary<string, object> objArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> objOut = ctx[2] as Dictionary<string, object>;
        if (objArgs != null && objOut != null)
        {
            RunExec(objArgs, objOut);
            return true;
        }
        Dictionary<string, byte[]> binArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> binOut = ctx[2] as Dictionary<string, byte[]>;
        if (binArgs != null && binOut != null)
        {
            Dictionary<string, object> tmpArgs = new Dictionary<string, object>();
            foreach (KeyValuePair<string, byte[]> kv in binArgs) tmpArgs[kv.Key] = kv.Value;
            Dictionary<string, object> tmpOut = new Dictionary<string, object>();
            RunExec(tmpArgs, tmpOut);
            foreach (KeyValuePair<string, object> kv in tmpOut)
            {
                if (kv.Value is byte[]) binOut[kv.Key] = (byte[])kv.Value;
                else if (kv.Value != null) binOut[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture));
            }
            return true;
        }
        return false;
    }

    private void CloseAllForce()
    {
        List<BundleHandle> all = new List<BundleHandle>();
        Dictionary<string, object> hostCtx;
        lock (_sync)
        {
            hostCtx = _hostCtx;
            foreach (BundleHandle b in _bundles.Values) all.Add(b);
            _bundles.Clear();
            _totalLoadedAssemblyBytes = 0L;
        }
        for (int i = 0; i < all.Count; i++)
        {
            TearDownBundle(all[i], hostCtx);
        }
    }

    private void RunExec(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        Stopwatch sw = Stopwatch.StartNew();
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        string hostId = hostCtx != null ? ArgString(hostCtx, "host_id", "") : "";
        if (hostId.Length > 0) output["host_id"] = hostId;
        try
        {
            string action = ArgString(args, "action", "list_bundles").Trim().ToLowerInvariant();
            if (action == "load")
            {
                HandleLoad(args, output);
                return;
            }
            if (action == "list_bundles")
            {
                HandleListBundles(args, output);
                return;
            }
            if (action == "inspect")
            {
                HandleInspect(args, output);
                return;
            }
            if (action == "list_assemblies")
            {
                HandleListAssemblies(args, output);
                return;
            }
            if (action == "list_types")
            {
                HandleListTypes(args, output);
                return;
            }
            if (action == "list_resources")
            {
                HandleListResources(args, output);
                return;
            }
            if (action == "describe")
            {
                HandleDescribe(args, output);
                return;
            }
            if (action == "invoke")
            {
                HandleInvoke(args, output, false);
                return;
            }
            if (action == "run_main")
            {
                HandleInvoke(args, output, true);
                return;
            }
            if (action == "unload")
            {
                HandleUnload(args, output);
                return;
            }
            SetErr(output, "invalid_action", "unsupported dotnet.bundle action: " + action);
        }
        catch (Exception ex)
        {
            SetErr(output, "bundle_error", ex.GetType().Name + ": " + ex.Message);
        }
        finally
        {
            DotNetExecCommon.ReleaseOrphanBlobs(args, hostCtx);
            if (!output.ContainsKey("duration_ms"))
            {
                output["duration_ms"] = sw.ElapsedMilliseconds;
            }
        }
    }

    // ==================== Load & Parent Context ====================

    private void HandleLoad(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string mode = ArgString(args, "mode", "").Trim().ToLowerInvariant();
        if (mode.Length == 0)
        {
            if (ArgString(args, "path", "").Trim().Length > 0) mode = "disk";
            else mode = "memory";
        }
        if (mode != "disk" && mode != "memory")
        {
            SetErr(output, "invalid_argument", "mode must be 'disk' or 'memory'");
            return;
        }

        string parentKind;
        List<string> parentBundleIds;
        if (!ParseParentSpec(args, output, out parentKind, out parentBundleIds)) return;

#if !NET8_MODERN
        if (parentKind == "bcl_only" || parentKind == "bundle")
        {
            SetErr(output, "unsupported_parent_context", "parent kind '" + parentKind + "' requires .NET 8 AssemblyLoadContext");
            return;
        }
#endif

        string bndId = "bnd_" + RandomHex(6);
        string allowedRootsRaw = ExtractAllowedRoots(args);
        List<ParentLeaseRef> acquiredParents = new List<ParentLeaseRef>();
        if (parentKind == "bundle")
        {
            if (!AcquireParentBundleLeases(bndId, parentBundleIds, allowedRootsRaw, acquiredParents, output))
            {
                ReleaseParentBundleLeases(bndId, acquiredParents);
                return;
            }
        }

        try
        {
            string reqTfm = ArgString(args, "tfm", "").Trim().ToLowerInvariant();
            string label = ArgString(args, "label", "").Trim();
            string diskPath = "";
            string archiveSha = "";
            long bundleByteLen = 0L;
            string selectedTfm = "";
            List<BundleAssemblyRecord> loadedAsmList = new List<BundleAssemblyRecord>();
            List<BundleResourceRecord> archiveResList = new List<BundleResourceRecord>();

            if (mode == "disk")
            {
                string rawPath = ArgString(args, "path", "").Trim();
                if (rawPath.Length == 0 || HasControlChar(rawPath))
                {
                    SetErr(output, "invalid_argument", "valid disk path is required");
                    return;
                }
                if (HasAllowedRoots(allowedRootsRaw))
                {
                    string canon = CanonicalizeWithinAllowedRoots(rawPath, allowedRootsRaw);
                    if (canon == null)
                    {
                        SetErr(output, "path_not_allowed", "bundle path outside allowed_roots: " + rawPath);
                        return;
                    }
                    diskPath = canon;
                }
                else
                {
                    diskPath = CanonicalizePath(rawPath) ?? Path.GetFullPath(rawPath);
                }

                if (!File.Exists(diskPath))
                {
                    SetErr(output, "not_found", "bundle file not found: " + diskPath);
                    return;
                }
                FileInfo fi = new FileInfo(diskPath);
                bundleByteLen = fi.Length;
                if (bundleByteLen <= 0L || bundleByteLen > MaxDiskBundleBytes)
                {
                    SetErr(output, "payload_too_large", "disk bundle size out of bounds (1.." + MaxDiskBundleBytes.ToString(CultureInfo.InvariantCulture) + ")");
                    return;
                }
                if (label.Length == 0) label = Path.GetFileName(diskPath);

                using (FileStream fs = new FileStream(diskPath, FileMode.Open, FileAccess.Read, FileShare.ReadWrite | FileShare.Delete))
                {
                    archiveSha = Sha256Hex(fs);
                    fs.Seek(0L, SeekOrigin.Begin);
                    if (!ParseAndExtractBundleStream(fs, bundleByteLen, diskPath, true, reqTfm, loadedAsmList, archiveResList, out selectedTfm, output))
                    {
                        return;
                    }
                }
            }
            else
            {
                byte[] rawBytes = ResolveMemoryBundleBytes(args, output);
                if (rawBytes == null) return;
                bundleByteLen = rawBytes.Length;
                archiveSha = Sha256Hex(rawBytes);
                if (label.Length == 0) label = "memory-bundle";
                using (MemoryStream ms = new MemoryStream(rawBytes, false))
                {
                    if (!ParseAndExtractBundleStream(ms, bundleByteLen, label, false, reqTfm, loadedAsmList, archiveResList, out selectedTfm, output))
                    {
                        return;
                    }
                }
            }

            long batchBytes = 0L;
            for (int i = 0; i < loadedAsmList.Count; i++)
            {
                batchBytes += loadedAsmList[i].SizeBytes;
            }

            lock (_sync)
            {
                if (_totalLoadedAssemblyBytes + batchBytes > MaxTotalLoadedAssemblyBytes)
                {
                    SetErr(output, "memory_quota_exceeded", "total loaded assembly bytes across bundles exceed 256 MiB limit");
                    return;
                }
            }

            BundleHandle handle = new BundleHandle();
            handle.BundleId = bndId;
            handle.Mode = mode;
            handle.Label = label;
            handle.Path = diskPath;
            handle.Sha256 = archiveSha;
            handle.SizeBytes = bundleByteLen;
            handle.SelectedTfm = selectedTfm;
            handle.ParentKind = parentKind;
            handle.ParentBundleId = parentBundleIds.Count > 0 ? parentBundleIds[0] : "";
            for (int i = 0; i < parentBundleIds.Count; i++) handle.ParentBundleIds.Add(parentBundleIds[i]);
            for (int i = 0; i < acquiredParents.Count; i++) handle.ParentServices.Add(acquiredParents[i]);
            handle.TotalAssemblyBytes = batchBytes;
            handle.LoadedAtMs = NowMs();
            for (int i = 0; i < loadedAsmList.Count; i++)
            {
                BundleAssemblyRecord rec = loadedAsmList[i];
                if (!handle.Assemblies.ContainsKey(rec.SimpleName))
                {
                    handle.Assemblies[rec.SimpleName] = rec;
                    handle.OrderedAssemblies.Add(rec);
                }
            }
            for (int i = 0; i < archiveResList.Count; i++) handle.ArchiveResources.Add(archiveResList[i]);
            handle.ServiceBridge = new BundleServiceBridge(handle);

            if (!ActivateBundleContext(handle, output))
            {
                return;
            }

            lock (_sync)
            {
                if (_totalLoadedAssemblyBytes + batchBytes > MaxTotalLoadedAssemblyBytes)
                {
                    TearDownBundle(handle, _hostCtx);
                    SetErr(output, "memory_quota_exceeded", "total loaded assembly bytes across bundles exceed 256 MiB limit");
                    return;
                }
                _bundles[handle.BundleId] = handle;
                _totalLoadedAssemblyBytes += batchBytes;
            }

            RegisterBundleService(handle);
            acquiredParents.Clear(); // ownership transferred to handle

            output["ok"] = "1";
            PopulateBundleSummary(handle, output);
            output["assemblies"] = BuildAssemblySummaryList(handle);
        }
        finally
        {
            if (acquiredParents.Count > 0)
            {
                ReleaseParentBundleLeases(bndId, acquiredParents);
            }
        }
    }

    private byte[] ResolveMemoryBundleBytes(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string blobId = ArgString(args, "blob_id", "").Trim();
        if (blobId.Length > 0)
        {
            byte[] fromBlob = TakeHostBlob(blobId, output);
            if (fromBlob == null) return null;
            if (fromBlob.Length == 0 || fromBlob.Length > MaxMemBlobBytes)
            {
                SetErr(output, "payload_too_large", "blob bundle size out of bounds (1.." + MaxMemBlobBytes.ToString(CultureInfo.InvariantCulture) + ")");
                return null;
            }
            return fromBlob;
        }

        byte[] raw = ArgBytes(args, "bundle_bytes");
        if (raw == null || raw.Length == 0) raw = ArgBytes(args, "payload");
        if (raw == null || raw.Length == 0)
        {
            string b64 = ArgString(args, "bundle_bytes_b64", ArgString(args, "payload_base64", "")).Trim();
            if (b64.Length > 0)
            {
                try { raw = Convert.FromBase64String(b64); }
                catch
                {
                    SetErr(output, "invalid_argument", "invalid base64 bundle payload");
                    return null;
                }
            }
        }
        if (raw == null || raw.Length == 0)
        {
            SetErr(output, "invalid_argument", "bundle_bytes, bundle_bytes_b64, or blob_id required for memory mode");
            return null;
        }
        if (raw.Length > MaxMemInlineBytes)
        {
            SetErr(output, "payload_too_large", "inline memory bundle exceeds 256 KiB; use blob_id");
            return null;
        }
        return raw;
    }

    private byte[] TakeHostBlob(string blobId, Dictionary<string, object> output)
    {
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        if (hostCtx == null)
        {
            SetErr(output, "connector_upgrade_required", "hostCtx is required for blob_id resolution");
            return null;
        }
        object blobObj;
        if (!hostCtx.TryGetValue("blob", out blobObj) || blobObj == null)
        {
            SetErr(output, "connector_upgrade_required", "hostCtx.blob bridge is unavailable");
            return null;
        }
        object[] holder = new object[1];
        bool ok = false;
        try
        {
            ok = blobObj.Equals(new object[] { "take", blobId, holder });
        }
        catch { ok = false; }
        if (!ok || !(holder[0] is byte[]))
        {
            SetErr(output, "blob_not_found", "staged blob not found or not ready: " + blobId);
            return null;
        }
        return (byte[])holder[0];
    }

    private bool ActivateBundleContext(BundleHandle handle, Dictionary<string, object> output)
    {
        try
        {
#if NET8_MODERN
            BundleAlc alc = new BundleAlc(handle.BundleId, this, handle);
            handle.Alc = alc;
            for (int i = 0; i < handle.OrderedAssemblies.Count; i++)
            {
                BundleAssemblyRecord rec = handle.OrderedAssemblies[i];
                if (rec.Loaded == null)
                {
                    byte[] raw = handle.ReadRecordBytes(rec);
                    if (raw == null || raw.Length == 0)
                    {
                        throw new IOException("failed reading bundle assembly: " + rec.EntryPath);
                    }
                    using (MemoryStream ms = new MemoryStream(raw, false))
                    {
                        rec.Loaded = alc.LoadFromStream(ms);
                    }
                }
                if (handle.EntryAssembly == null && rec.Loaded.EntryPoint != null)
                {
                    handle.EntryAssembly = rec.SimpleName;
                }
            }
            return true;
#else
            ResolveEventHandler handler = delegate(object sender, ResolveEventArgs ev)
            {
                if (ev == null || string.IsNullOrEmpty(ev.Name)) return null;
                AssemblyName an;
                try { an = new AssemblyName(ev.Name); }
                catch { return null; }
                return handle.ResolveLocalAssembly(an.Name);
            };
            handle.AppDomainResolveHandler = handler;
            AppDomain.CurrentDomain.AssemblyResolve += handler;
            for (int i = 0; i < handle.OrderedAssemblies.Count; i++)
            {
                BundleAssemblyRecord rec = handle.OrderedAssemblies[i];
                if (rec.Loaded == null)
                {
                    byte[] raw = handle.ReadRecordBytes(rec);
                    if (raw == null || raw.Length == 0)
                    {
                        throw new IOException("failed reading bundle assembly: " + rec.EntryPath);
                    }
                    rec.Loaded = Assembly.Load(raw);
                }
                if (handle.EntryAssembly == null && rec.Loaded.EntryPoint != null)
                {
                    handle.EntryAssembly = rec.SimpleName;
                }
            }
            return true;
#endif
        }
        catch (Exception ex)
        {
            TearDownBundle(handle, _hostCtx);
            SetErr(output, "load_failed", "failed to load bundle assemblies: " + ex.GetType().Name + ": " + ex.Message);
            return false;
        }
    }

    private void RegisterBundleService(BundleHandle handle)
    {
#if NET8_MODERN
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        if (hostCtx == null) return;
        object svcObj;
        if (!hostCtx.TryGetValue("services", out svcObj)) return;
        Dictionary<string, object> services = svcObj as Dictionary<string, object>;
        if (services == null) return;
        lock (services)
        {
            services["bundle:" + handle.BundleId] = handle.ServiceBridge;
        }
#endif
    }

    private void TearDownBundle(BundleHandle handle, Dictionary<string, object> hostCtx)
    {
        if (handle == null) return;
        lock (handle.Sync)
        {
            handle.Unloaded = true;
            handle.Leases.Clear();
        }
        if (hostCtx != null)
        {
            object svcObj;
            if (hostCtx.TryGetValue("services", out svcObj))
            {
                Dictionary<string, object> services = svcObj as Dictionary<string, object>;
                if (services != null)
                {
                    lock (services)
                    {
                        string svcKey = "bundle:" + handle.BundleId;
                        object cur;
                        if (services.TryGetValue(svcKey, out cur) && object.ReferenceEquals(cur, handle.ServiceBridge))
                        {
                            services.Remove(svcKey);
                        }
                    }
                }
            }
        }
        ReleaseParentBundleLeases(handle.BundleId, handle.ParentServices);
#if NET8_MODERN
        if (handle.Alc != null)
        {
            try { handle.Alc.Unload(); } catch { }
            handle.Alc = null;
        }
#else
        if (handle.AppDomainResolveHandler != null)
        {
            try { AppDomain.CurrentDomain.AssemblyResolve -= handle.AppDomainResolveHandler; } catch { }
            handle.AppDomainResolveHandler = null;
        }
#endif
    }

    private bool AcquireParentBundleLeases(string childId, List<string> parentIds, string allowedRootsRaw, List<ParentLeaseRef> acquired, Dictionary<string, object> output)
    {
        Dictionary<string, object> hostCtx;
        lock (_sync) { hostCtx = _hostCtx; }
        Dictionary<string, object> services = null;
        if (hostCtx != null)
        {
            object svcObj;
            if (hostCtx.TryGetValue("services", out svcObj)) services = svcObj as Dictionary<string, object>;
        }
        if (services == null)
        {
            SetErr(output, "parent_bundle_not_found", "hostCtx.services is unavailable for parent bundle resolution");
            return false;
        }
        bool restricted = HasAllowedRoots(allowedRootsRaw);

        for (int i = 0; i < parentIds.Count; i++)
        {
            string pid = parentIds[i];
            object svc = null;
            lock (services)
            {
                services.TryGetValue("bundle:" + pid, out svc);
            }
            if (svc == null)
            {
                SetErr(output, "parent_bundle_not_found", "parent bundle not found: " + pid);
                return false;
            }
            if (restricted)
            {
                bool allowed = false;
                try { allowed = svc.Equals(new object[] { "check_allowed_roots", allowedRootsRaw }); }
                catch { allowed = false; }
                if (!allowed)
                {
                    SetErr(output, "path_not_allowed", "parent bundle path outside allowed_roots: " + pid);
                    return false;
                }
            }
            bool ok = false;
            try { ok = svc.Equals(new object[] { "acquire_lease", childId }); }
            catch { ok = false; }
            if (!ok)
            {
                SetErr(output, "parent_bundle_not_found", "failed to acquire lease on parent bundle: " + pid);
                return false;
            }
            ParentLeaseRef pRef = new ParentLeaseRef();
            pRef.ParentBundleId = pid;
            pRef.ServiceObj = svc;
            acquired.Add(pRef);
        }
        return true;
    }

    private static void ReleaseParentBundleLeases(string childId, List<ParentLeaseRef> refs)
    {
        for (int i = 0; i < refs.Count; i++)
        {
            if (refs[i].ServiceObj != null)
            {
                try { refs[i].ServiceObj.Equals(new object[] { "release_lease", childId }); } catch { }
            }
        }
    }

    // ==================== PKZIP & Single-Assembly Bundle Parser ====================

    private static bool ParseAndExtractBundleStream(
        Stream s,
        long totalLen,
        string nameHint,
        bool isDisk,
        string reqTfm,
        List<BundleAssemblyRecord> assemblies,
        List<BundleResourceRecord> resources,
        out string selectedTfm,
        Dictionary<string, object> output)
    {
        selectedTfm = "";
        byte[] head = new byte[(int)Math.Min(4L, totalLen)];
        s.Seek(0L, SeekOrigin.Begin);
        if (ReadExact(s, head, 0, head.Length) != head.Length)
        {
            SetErr(output, "corrupt_archive", "failed reading bundle header");
            return false;
        }

        if (head.Length >= 2 && head[0] == (byte)'M' && head[1] == (byte)'Z')
        {
            if (totalLen > MaxSingleAssemblyBytes)
            {
                SetErr(output, "payload_too_large", "single assembly exceeds 64 MiB limit");
                return false;
            }
            s.Seek(0L, SeekOrigin.Begin);
            byte[] asmBytes = new byte[(int)totalLen];
            if (ReadExact(s, asmBytes, 0, asmBytes.Length) != asmBytes.Length)
            {
                SetErr(output, "io_error", "failed reading assembly bytes");
                return false;
            }
            string peErrCode;
            string peErrMsg;
            if (!ValidateManagedILAssembly(asmBytes, out peErrCode, out peErrMsg))
            {
                SetErr(output, peErrCode, Path.GetFileName(nameHint) + ": " + peErrMsg);
                return false;
            }
            BundleAssemblyRecord rec = new BundleAssemblyRecord();
            rec.EntryPath = Path.GetFileName(nameHint);
            rec.SimpleName = StripAssemblyExt(rec.EntryPath);
            rec.SizeBytes = asmBytes.Length;
            rec.Sha256 = Sha256Hex(asmBytes);
            if (isDisk)
            {
                rec.DiskSingleFile = true;
                rec.Bytes = null;
            }
            else
            {
                rec.Bytes = asmBytes;
            }
            assemblies.Add(rec);
            return true;
        }

        int maxEntries = isDisk ? MaxDiskEntries : MaxMemEntries;
        long maxUncomp = isDisk ? MaxDiskUncompressedBytes : MaxMemUncompressedBytes;

        List<ZipEntryMeta> entries;
        if (!ParseZipCentralDirectory(s, totalLen, maxEntries, maxUncomp, out entries, output)) return false;

        bool isNupkg = nameHint.EndsWith(".nupkg", StringComparison.OrdinalIgnoreCase);
        bool hasLibTfm = false;
        for (int i = 0; i < entries.Count; i++)
        {
            string rel = entries[i].RelPath;
            if (rel.EndsWith(".nuspec", StringComparison.OrdinalIgnoreCase) && rel.IndexOf('/') < 0) isNupkg = true;
            if (rel.StartsWith("lib/", StringComparison.OrdinalIgnoreCase) &&
                (rel.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) || rel.EndsWith(".exe", StringComparison.OrdinalIgnoreCase)))
            {
                hasLibTfm = true;
            }
        }

        List<ZipEntryMeta> selectedEntries = new List<ZipEntryMeta>();
        if (isNupkg || hasLibTfm)
        {
            Dictionary<string, List<ZipEntryMeta>> tfmBuckets = new Dictionary<string, List<ZipEntryMeta>>(StringComparer.OrdinalIgnoreCase);
            for (int i = 0; i < entries.Count; i++)
            {
                ZipEntryMeta e = entries[i];
                if (e.IsDir) continue;
                string rel = e.RelPath;
                if (IsIgnoredPackagePath(rel)) continue;

                string tfm;
                if (TryExtractLibTfm(rel, out tfm))
                {
                    if (rel.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) || rel.EndsWith(".exe", StringComparison.OrdinalIgnoreCase))
                    {
                        List<ZipEntryMeta> bucket;
                        if (!tfmBuckets.TryGetValue(tfm, out bucket))
                        {
                            bucket = new List<ZipEntryMeta>();
                            tfmBuckets[tfm] = bucket;
                        }
                        bucket.Add(e);
                    }
                    else
                    {
                        AddArchiveResource(resources, e);
                    }
                }
                else
                {
                    AddArchiveResource(resources, e);
                }
            }

            if (tfmBuckets.Count > 0)
            {
                if (reqTfm.Length > 0)
                {
                    List<ZipEntryMeta> exact;
                    if (!tfmBuckets.TryGetValue(reqTfm, out exact))
                    {
                        SetErr(output, "target_framework_incompatible", "requested TFM '" + reqTfm + "' not present in nupkg lib/");
                        return false;
                    }
                    selectedTfm = reqTfm;
                    selectedEntries = exact;
                }
                else
                {
                    selectedTfm = SelectBestCompatibleTfm(tfmBuckets.Keys);
                    if (selectedTfm == null)
                    {
                        SetErr(output, "target_framework_incompatible", "no compatible TFM found in nupkg lib/");
                        return false;
                    }
                    selectedEntries = tfmBuckets[selectedTfm];
                }
            }
            else if (reqTfm.Length > 0)
            {
                SetErr(output, "target_framework_incompatible", "bundle contains no lib/<tfm> assemblies");
                return false;
            }
        }

        if (selectedEntries.Count == 0 && !(isNupkg && hasLibTfm))
        {
            for (int i = 0; i < entries.Count; i++)
            {
                ZipEntryMeta e = entries[i];
                if (e.IsDir) continue;
                if (IsIgnoredPackagePath(e.RelPath)) continue;
                if (e.RelPath.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) ||
                    e.RelPath.EndsWith(".exe", StringComparison.OrdinalIgnoreCase))
                {
                    selectedEntries.Add(e);
                }
                else
                {
                    AddArchiveResource(resources, e);
                }
            }
        }

        if (selectedEntries.Count == 0)
        {
            SetErr(output, "no_assemblies", "bundle contains no compatible managed assemblies");
            return false;
        }

        long runningAsmBytes = 0L;
        for (int i = 0; i < selectedEntries.Count; i++)
        {
            ZipEntryMeta e = selectedEntries[i];
            if (e.UncompSize > MaxSingleAssemblyBytes)
            {
                SetErr(output, "payload_too_large", "assembly exceeds 64 MiB limit: " + e.RelPath);
                return false;
            }
            runningAsmBytes += e.UncompSize;
            if (runningAsmBytes > MaxTotalLoadedAssemblyBytes)
            {
                SetErr(output, "memory_quota_exceeded", "bundle assemblies exceed 256 MiB limit");
                return false;
            }
            byte[] raw = DecompressZipEntry(s, e, MaxSingleAssemblyBytes, output);
            if (raw == null) return false;
            string peErrCode;
            string peErrMsg;
            if (!ValidateManagedILAssembly(raw, out peErrCode, out peErrMsg))
            {
                SetErr(output, peErrCode, e.RelPath + ": " + peErrMsg);
                return false;
            }

            BundleAssemblyRecord rec = new BundleAssemblyRecord();
            rec.EntryPath = e.RelPath;
            rec.SimpleName = StripAssemblyExt(Path.GetFileName(e.RelPath));
            rec.SizeBytes = raw.Length;
            rec.Sha256 = Sha256Hex(raw);
            if (isDisk)
            {
                rec.DiskZipEntry = e;
                rec.Bytes = null;
            }
            else
            {
                rec.Bytes = raw;
            }
            assemblies.Add(rec);
        }

        return true;
    }

    private static void AddArchiveResource(List<BundleResourceRecord> resources, ZipEntryMeta e)
    {
        BundleResourceRecord rr = new BundleResourceRecord();
        rr.Name = e.RelPath;
        rr.Size = e.UncompSize;
        rr.Source = "archive";
        resources.Add(rr);
    }

    private static bool IsIgnoredPackagePath(string rel)
    {
        if (rel.StartsWith("runtimes/", StringComparison.OrdinalIgnoreCase)) return true;
        if (rel.StartsWith("_rels/", StringComparison.OrdinalIgnoreCase)) return true;
        if (rel.StartsWith("package/", StringComparison.OrdinalIgnoreCase)) return true;
        if (rel.Equals("[Content_Types].xml", StringComparison.OrdinalIgnoreCase)) return true;
        if (rel.EndsWith(".nuspec", StringComparison.OrdinalIgnoreCase)) return true;
        return false;
    }

    private static bool TryExtractLibTfm(string rel, out string tfm)
    {
        tfm = "";
        if (!rel.StartsWith("lib/", StringComparison.OrdinalIgnoreCase)) return false;
        string rest = rel.Substring(4);
        int slash = rest.IndexOf('/');
        if (slash <= 0) return false;
        tfm = rest.Substring(0, slash).Trim().ToLowerInvariant();
        return tfm.Length > 0;
    }

    private static string SelectBestCompatibleTfm(ICollection<string> candidates)
    {
        string bestTfm = null;
        int bestScore = -1;
        foreach (string tfm in candidates)
        {
            int score = ScoreTfmCompatibility(tfm);
            if (score > bestScore)
            {
                bestScore = score;
                bestTfm = tfm;
            }
        }
        return bestScore > 0 ? bestTfm : null;
    }

    private static int ScoreTfmCompatibility(string rawTfm)
    {
        if (string.IsNullOrEmpty(rawTfm)) return -1;
        string tfm = rawTfm.Trim().ToLowerInvariant();
        int dash = tfm.IndexOf('-');
        string osSuffix = "";
        if (dash > 0)
        {
            osSuffix = tfm.Substring(dash + 1);
            tfm = tfm.Substring(0, dash);
        }
        if (osSuffix.Length > 0 && osSuffix != "client")
        {
            bool isWin = Path.DirectorySeparatorChar == '\\';
            if (osSuffix.StartsWith("windows", StringComparison.Ordinal) && !isWin) return -1;
            if (osSuffix.StartsWith("linux", StringComparison.Ordinal) && (isWin || IsMacOS())) return -1;
            if ((osSuffix.StartsWith("macos", StringComparison.Ordinal) || osSuffix.StartsWith("osx", StringComparison.Ordinal)) && !IsMacOS()) return -1;
            if (osSuffix.StartsWith("ios", StringComparison.Ordinal) || osSuffix.StartsWith("android", StringComparison.Ordinal) || osSuffix.StartsWith("browser", StringComparison.Ordinal)) return -1;
        }

#if NET8_MODERN
        int rtMajor = Environment.Version.Major;
        if (tfm.StartsWith("net", StringComparison.Ordinal) && tfm.IndexOf('.') > 3)
        {
            int verMajor;
            int dot = tfm.IndexOf('.');
            if (int.TryParse(tfm.Substring(3, dot - 3), NumberStyles.Integer, CultureInfo.InvariantCulture, out verMajor))
            {
                if (verMajor >= 5 && verMajor <= rtMajor) return 8000 + verMajor * 10;
                return -1;
            }
        }
        if (tfm == "netstandard2.1") return 7210;
        if (tfm == "netstandard2.0") return 7200;
        if (tfm.StartsWith("netstandard1.", StringComparison.Ordinal))
        {
            int minor;
            if (int.TryParse(tfm.Substring(13), NumberStyles.Integer, CultureInfo.InvariantCulture, out minor)) return 7100 + minor;
        }
        if (tfm == "netcoreapp3.1") return 6310;
        if (tfm == "netcoreapp3.0") return 6300;
        if (tfm == "netcoreapp2.1") return 6210;
        if (tfm == "netcoreapp2.0") return 6200;
        if (tfm == "netcoreapp1.1") return 6110;
        if (tfm == "netcoreapp1.0") return 6100;
        int fxScore = ScoreNetFrameworkTfm(tfm);
        if (fxScore > 0) return 4000 + fxScore;
        return -1;
#else
        if (tfm.StartsWith("net", StringComparison.Ordinal) && tfm.IndexOf('.') > 3) return -1;
        if (tfm.StartsWith("netcoreapp", StringComparison.Ordinal)) return -1;
        if (tfm == "netstandard2.1") return -1;

        bool isClr4Plus = Environment.Version.Major >= 4 || Type.GetType("System.Threading.Tasks.Task, mscorlib", false) != null;
        if (tfm == "netstandard2.0")
        {
            if (!isClr4Plus) return -1;
            return Type.GetType("netstandard, Version=2.0.0.0, Culture=neutral, PublicKeyToken=cc7b13ffcd2ddd51", false) != null ? 430 : -1;
        }
        int fxScore = ScoreNetFrameworkTfm(tfm);
        if (fxScore <= 0) return -1;
        if (!isClr4Plus && fxScore >= 400) return -1;
        return fxScore;
#endif
    }

    private static int ScoreNetFrameworkTfm(string tfm)
    {
        if (tfm == "net481") return 481;
        if (tfm == "net48") return 480;
        if (tfm == "net472") return 472;
        if (tfm == "net471") return 471;
        if (tfm == "net47") return 470;
        if (tfm == "net462") return 462;
        if (tfm == "net461") return 461;
        if (tfm == "net46") return 460;
        if (tfm == "net452") return 452;
        if (tfm == "net451") return 451;
        if (tfm == "net45") return 450;
        if (tfm == "net403") return 403;
        if (tfm == "net40") return 400;
        if (tfm == "net35") return 350;
        if (tfm == "net30") return 300;
        if (tfm == "net20") return 200;
        return -1;
    }

    private static bool ParseZipCentralDirectory(
        Stream s,
        long fileSize,
        int maxEntries,
        long maxUncompressed,
        out List<ZipEntryMeta> entries,
        Dictionary<string, object> output)
    {
        entries = null;
        if (fileSize < 22L)
        {
            SetErr(output, "corrupt_archive", "archive is too small to be a valid ZIP file");
            return false;
        }
        int tailLen = (int)Math.Min(fileSize, 65557L);
        long tailStart = fileSize - tailLen;
        byte[] tailBuf = new byte[tailLen];
        s.Seek(tailStart, SeekOrigin.Begin);
        if (ReadExact(s, tailBuf, 0, tailLen) != tailLen)
        {
            SetErr(output, "corrupt_archive", "failed reading ZIP EOCD");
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
            SetErr(output, "corrupt_archive", "ZIP end of central directory signature not found");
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
            SetErr(output, "unsupported_format", "multi-disk ZIP archives are not supported");
            return false;
        }
        if (totalEntries == 0xFFFF || cdSize == 0xFFFFFFFFU || cdOffset == 0xFFFFFFFFU)
        {
            SetErr(output, "unsupported_format", "ZIP64 archives are not supported");
            return false;
        }
        if (totalEntries > maxEntries)
        {
            SetErr(output, "payload_too_large", "ZIP entry count " + totalEntries.ToString(CultureInfo.InvariantCulture) + " exceeds limit " + maxEntries.ToString(CultureInfo.InvariantCulture));
            return false;
        }
        if ((long)cdOffset + (long)cdSize > eocdPos)
        {
            SetErr(output, "corrupt_archive", "central directory extends beyond archive bounds");
            return false;
        }

        byte[] cdBuf = new byte[cdSize];
        if (cdSize > 0U)
        {
            s.Seek(cdOffset, SeekOrigin.Begin);
            if (ReadExact(s, cdBuf, 0, (int)cdSize) != (int)cdSize)
            {
                SetErr(output, "corrupt_archive", "failed reading central directory");
                return false;
            }
        }

        entries = new List<ZipEntryMeta>(totalEntries);
        Dictionary<string, string> seenPaths = new Dictionary<string, string>(StringComparer.Ordinal);
        long totalUncomp = 0L;
        int pos = 0;
        byte[] lfhBuf = new byte[30];

        for (int idx = 0; idx < totalEntries; idx++)
        {
            if (pos + 46 > cdBuf.Length || ReadU32LE(cdBuf, pos) != 0x02014B50U)
            {
                SetErr(output, "corrupt_archive", "invalid or truncated central directory header");
                return false;
            }
            ushort flags = ReadU16LE(cdBuf, pos + 8);
            ushort method = ReadU16LE(cdBuf, pos + 10);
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
                SetErr(output, "corrupt_archive", "central directory entry exceeds directory bounds");
                return false;
            }
            if ((flags & 0x01) != 0)
            {
                SetErr(output, "unsupported_format", "encrypted ZIP entries are not supported");
                return false;
            }
            if (method != 0 && method != 8)
            {
                SetErr(output, "unsupported_format", "unsupported compression method: " + method.ToString(CultureInfo.InvariantCulture));
                return false;
            }
            if ((long)localOffset + 30L > fileSize)
            {
                SetErr(output, "corrupt_archive", "local file header out of bounds");
                return false;
            }

            s.Seek(localOffset, SeekOrigin.Begin);
            if (ReadExact(s, lfhBuf, 0, 30) != 30 || ReadU32LE(lfhBuf, 0) != 0x04034B50U)
            {
                SetErr(output, "corrupt_archive", "invalid local file header signature");
                return false;
            }
            ushort lhNameLen = ReadU16LE(lfhBuf, 26);
            ushort lhExtraLen = ReadU16LE(lfhBuf, 28);
            long dataOffset = (long)localOffset + 30L + lhNameLen + lhExtraLen;
            if (dataOffset + (long)compSize > fileSize)
            {
                SetErr(output, "corrupt_archive", "entry payload extends past archive end");
                return false;
            }

            byte[] nameBytes = new byte[nameLen];
            Buffer.BlockCopy(cdBuf, pos + 46, nameBytes, 0, nameLen);
            if (!IsValidUtf8(nameBytes))
            {
                SetErr(output, "unsafe_archive_entry", "invalid UTF-8 in ZIP entry name");
                return false;
            }
            string rawName = Encoding.UTF8.GetString(nameBytes);
            if (HasControlChar(rawName))
            {
                SetErr(output, "unsafe_archive_entry", "ZIP entry contains control character or NUL");
                return false;
            }
            if (IsAbsoluteZipPath(rawName))
            {
                SetErr(output, "unsafe_archive_entry", "absolute path in ZIP entry: " + rawName);
                return false;
            }

            int unixMode = (int)((extAttr >> 16) & 0xFFFFU);
            bool isSym = ((unixMode & 0xF000) == 0xA000);
            if (isSym)
            {
                SetErr(output, "unsafe_archive_entry", "symlink entries are forbidden in bundle archive: " + rawName);
                return false;
            }
            bool isDir = rawName.EndsWith("/", StringComparison.Ordinal) ||
                         rawName.EndsWith("\\", StringComparison.Ordinal) ||
                         ((unixMode & 0xF000) == 0x4000) ||
                         (unixMode == 0 && ((extAttr & 0x10U) != 0U) && uncompSize == 0U);

            string unified = rawName.Replace('\\', '/');
            string trimmed = unified.EndsWith("/", StringComparison.Ordinal) ? unified.Substring(0, unified.Length - 1) : unified;
            if (trimmed.Length == 0)
            {
                SetErr(output, "unsafe_archive_entry", "empty ZIP entry path");
                return false;
            }
            string[] segs = trimmed.Split('/');
            for (int si = 0; si < segs.Length; si++)
            {
                string seg = segs[si];
                if (seg.Length == 0 || seg == "." || seg == "..")
                {
                    SetErr(output, "unsafe_archive_entry", "ZIP-slip traversal or empty segment: " + rawName);
                    return false;
                }
            }
            string relPath = string.Join("/", segs);
            string lowRel = relPath.ToLowerInvariant();
            string prevRel;
            if (seenPaths.TryGetValue(lowRel, out prevRel))
            {
                if (!(isDir && string.Equals(prevRel, relPath, StringComparison.Ordinal)))
                {
                    SetErr(output, "unsafe_archive_entry", "duplicate or colliding ZIP entry: " + relPath);
                    return false;
                }
            }
            else
            {
                seenPaths[lowRel] = relPath;
            }

            totalUncomp += uncompSize;
            if (totalUncomp > maxUncompressed)
            {
                SetErr(output, "payload_too_large", "archive uncompressed size exceeds limit (" + maxUncompressed.ToString(CultureInfo.InvariantCulture) + ")");
                return false;
            }
            if (!isDir && uncompSize > 4096L)
            {
                if (compSize == 0U || (long)uncompSize > (long)compSize * MaxCompressionRatio)
                {
                    SetErr(output, "zip_bomb_suspected", "compression ratio exceeds 200:1 limit for entry: " + relPath);
                    return false;
                }
            }

            ZipEntryMeta meta = new ZipEntryMeta();
            meta.Name = rawName;
            meta.RelPath = relPath;
            meta.IsDir = isDir;
            meta.IsSymlink = false;
            meta.Encrypted = false;
            meta.Method = method;
            meta.Crc32 = crc32;
            meta.CompSize = compSize;
            meta.UncompSize = uncompSize;
            meta.LocalOffset = (long)localOffset;
            meta.DataOffset = dataOffset;
            entries.Add(meta);

            pos += 46 + nameLen + extraLen + commentLen;
        }

        // Validate non-overlapping ZIP entry byte ranges to reject overlapping-entry ZIP bombs.
        if (entries.Count > 0)
        {
            List<ZipByteRange> ranges = new List<ZipByteRange>(entries.Count);
            for (int i = 0; i < entries.Count; i++)
            {
                ZipByteRange r;
                r.Start = entries[i].LocalOffset;
                r.End = entries[i].DataOffset + entries[i].CompSize;
                if (r.Start < 0L || r.End < r.Start || r.End > (long)cdOffset)
                {
                    SetErr(output, "zip_bomb_suspected", "ZIP entry range overlaps central directory or has invalid bounds");
                    return false;
                }
                ranges.Add(r);
            }
            ranges.Sort(new ZipByteRangeComparer());
            for (int i = 1; i < ranges.Count; i++)
            {
                if (ranges[i].Start < ranges[i - 1].End)
                {
                    SetErr(output, "zip_bomb_suspected", "overlapping ZIP entry byte ranges detected");
                    return false;
                }
            }
        }
        return true;
    }

    private static byte[] DecompressZipEntry(Stream s, ZipEntryMeta ent, long maxEntryBytes, Dictionary<string, object> output)
    {
        if (ent.UncompSize > maxEntryBytes)
        {
            SetErr(output, "payload_too_large", "entry exceeds size limit: " + ent.RelPath);
            return null;
        }
        s.Seek(ent.DataOffset, SeekOrigin.Begin);
        MemoryStream ms = new MemoryStream((int)Math.Min(ent.UncompSize, 1048576L));
        byte[] buf = new byte[32768];
        uint crc = 0U;
        long totalWritten = 0L;

        if (ent.Method == 0)
        {
            if (ent.CompSize != ent.UncompSize)
            {
                SetErr(output, "corrupt_archive", "stored entry size mismatch: " + ent.RelPath);
                return null;
            }
            long rem = ent.CompSize;
            while (rem > 0L)
            {
                int toRead = (int)Math.Min((long)buf.Length, rem);
                int n = s.Read(buf, 0, toRead);
                if (n <= 0)
                {
                    SetErr(output, "corrupt_archive", "truncated stored entry: " + ent.RelPath);
                    return null;
                }
                totalWritten += n;
                if (totalWritten > maxEntryBytes)
                {
                    SetErr(output, "payload_too_large", "entry exceeds size limit: " + ent.RelPath);
                    return null;
                }
                crc = UpdateCrc32(crc, buf, n);
                ms.Write(buf, 0, n);
                rem -= n;
            }
        }
        else
        {
            try
            {
                BoundedReadStream bounded = new BoundedReadStream(s, ent.CompSize);
                using (DeflateStream ds = new DeflateStream(bounded, CompressionMode.Decompress, true))
                {
                    int n;
                    while ((n = ds.Read(buf, 0, buf.Length)) > 0)
                    {
                        totalWritten += n;
                        if (totalWritten > maxEntryBytes || totalWritten > ent.UncompSize)
                        {
                            SetErr(output, "zip_bomb_suspected", "inflated size exceeds declared or maximum limit: " + ent.RelPath);
                            return null;
                        }
                        if (totalWritten > 4096L && (ent.CompSize <= 0L || totalWritten > ent.CompSize * MaxCompressionRatio))
                        {
                            SetErr(output, "zip_bomb_suspected", "inflated compression ratio exceeds 200:1 limit: " + ent.RelPath);
                            return null;
                        }
                        crc = UpdateCrc32(crc, buf, n);
                        ms.Write(buf, 0, n);
                    }
                }
            }
            catch (Exception ex)
            {
                SetErr(output, "corrupt_archive", "failed to inflate entry " + ent.RelPath + ": " + ex.Message);
                return null;
            }
            if (totalWritten != ent.UncompSize)
            {
                SetErr(output, "corrupt_archive", "inflated size mismatch: " + ent.RelPath);
                return null;
            }
        }

        if (crc != ent.Crc32)
        {
            SetErr(output, "corrupt_archive", "CRC-32 mismatch for " + ent.RelPath);
            return null;
        }
        return ms.ToArray();
    }

    private static bool ValidateManagedILAssembly(byte[] pe, out string errCode, out string errMsg)
    {
        errCode = "";
        errMsg = "";
        if (pe == null || pe.Length < 128 || pe[0] != (byte)'M' || pe[1] != (byte)'Z')
        {
            errCode = "bad_image_format";
            errMsg = "missing MZ header";
            return false;
        }
        uint peOff = ReadU32LE(pe, 60);
        if (peOff == 0U || peOff > (uint)pe.Length - 24U)
        {
            errCode = "bad_image_format";
            errMsg = "invalid e_lfanew";
            return false;
        }
        int p = (int)peOff;
        if (pe[p] != (byte)'P' || pe[p + 1] != (byte)'E' || pe[p + 2] != 0 || pe[p + 3] != 0)
        {
            errCode = "bad_image_format";
            errMsg = "missing PE signature";
            return false;
        }
        ushort sectionCount = ReadU16LE(pe, p + 6);
        ushort optSize = ReadU16LE(pe, p + 20);
        int optOff = p + 24;
        if (optOff + optSize > pe.Length || optSize < 96)
        {
            errCode = "bad_image_format";
            errMsg = "truncated optional header";
            return false;
        }
        ushort magic = ReadU16LE(pe, optOff);
        int rvaCountRel = (magic == 0x020B) ? 108 : (magic == 0x010B ? 92 : -1);
        int dataDirRel = (magic == 0x020B) ? 112 : 96;
        if (rvaCountRel < 0 || optSize < dataDirRel + 15 * 8)
        {
            errCode = "native_image_unsupported";
            errMsg = "missing CLR DataDirectory[14]";
            return false;
        }
        uint rvaCount = ReadU32LE(pe, optOff + rvaCountRel);
        if (rvaCount < 15U)
        {
            errCode = "native_image_unsupported";
            errMsg = "native image lacks CLI header";
            return false;
        }
        uint cliRva = ReadU32LE(pe, optOff + dataDirRel + 14 * 8);
        uint cliSize = ReadU32LE(pe, optOff + dataDirRel + 14 * 8 + 4);
        if (cliRva == 0U || cliSize < 72U)
        {
            errCode = "native_image_unsupported";
            errMsg = "native image has empty CLI header";
            return false;
        }
        int cliOff = RvaToFileOffset(pe, p, sectionCount, optSize, cliRva);
        if (cliOff < 0 || cliOff + 72 > pe.Length)
        {
            errCode = "bad_image_format";
            errMsg = "invalid CLI header RVA";
            return false;
        }
        uint clrFlags = ReadU32LE(pe, cliOff + 16);
        if ((clrFlags & 0x00000001U) == 0U)
        {
            errCode = "mixed_mode_unsupported";
            errMsg = "mixed-mode native/managed assembly is unsupported (COMIMAGE_FLAGS_ILONLY not set)";
            return false;
        }
        if (!DotNetExecCommon.CheckPeBitnessCompatibility(magic, clrFlags, out errCode, out errMsg))
        {
            return false;
        }
        return true;
    }

    private static int RvaToFileOffset(byte[] pe, int peOff, int sectionCount, int optSize, uint rva)
    {
        int secTable = peOff + 24 + optSize;
        int mapped = DotNetExecCommon.RvaToFileOffset(pe, secTable, sectionCount, rva);
        if (mapped >= 0) return mapped;
        return (sectionCount == 0 && rva < (uint)pe.Length) ? (int)rva : -1;
    }

    // ==================== Inspect / List / Describe / Invoke / Unload ====================

    private void HandleListBundles(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string allowedRootsRaw = ExtractAllowedRoots(args);
        bool restricted = HasAllowedRoots(allowedRootsRaw);
        List<object> list = new List<object>();
        lock (_sync)
        {
            foreach (BundleHandle h in _bundles.Values)
            {
                if (restricted && h.Mode == "disk" && CanonicalizeWithinAllowedRoots(h.Path, allowedRootsRaw) == null)
                {
                    continue;
                }
                Dictionary<string, object> item = new Dictionary<string, object>();
                PopulateBundleSummary(h, item);
                list.Add(item);
            }
        }
        output["ok"] = "1";
        output["bundles"] = list;
        output["count"] = list.Count;
    }

    private void HandleInspect(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        output["ok"] = "1";
        PopulateBundleSummary(h, output);
        output["assemblies"] = BuildAssemblySummaryList(h);
        output["resources"] = BuildResourceList(h, "");
    }

    private void HandleListAssemblies(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        output["ok"] = "1";
        output["bundle_id"] = h.BundleId;
        output["assemblies"] = BuildAssemblySummaryList(h);
    }

    private void HandleListTypes(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        string asmFilter = StripAssemblyExt(ArgString(args, "assembly_name", "").Trim());
        string query = ArgString(args, "query", "").Trim().ToLowerInvariant();
        int offset = Math.Max(0, ArgInt(args, "offset", 0));
        int limit = ArgInt(args, "limit", 200);
        if (limit <= 0) limit = 200;
        if (limit > MaxTypesLimit) limit = MaxTypesLimit;
        bool includeMethods = ArgBool(args, "include_methods", false);

        List<Type> matched = new List<Type>();
        List<BundleAssemblyRecord> targets = SelectTargetAssemblies(h, asmFilter);
        if (targets.Count == 0 && asmFilter.Length > 0)
        {
            SetErr(output, "not_found", "assembly not found in bundle: " + asmFilter);
            return;
        }

        for (int i = 0; i < targets.Count; i++)
        {
            Assembly asm = targets[i].Loaded;
            if (asm == null) continue;
            Type[] types = GetLoadableTypes(asm);
            for (int t = 0; t < types.Length; t++)
            {
                Type tp = types[t];
                if (tp == null) continue;
                string full = tp.FullName ?? tp.Name;
                if (query.Length > 0 && full.ToLowerInvariant().IndexOf(query, StringComparison.Ordinal) < 0) continue;
                matched.Add(tp);
            }
        }

        int total = matched.Count;
        int end = Math.Min(total, offset + limit);
        List<object> pageList = new List<object>();
        for (int i = offset; i < end; i++)
        {
            Type tp = matched[i];
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["assembly_name"] = tp.Assembly.GetName().Name ?? "";
            item["full_name"] = tp.FullName ?? tp.Name;
            item["namespace"] = tp.Namespace ?? "";
            item["name"] = tp.Name;
            item["is_public"] = tp.IsPublic;
            item["is_abstract"] = tp.IsAbstract;
            item["is_static"] = tp.IsAbstract && tp.IsSealed;
            item["has_default_ctor"] = tp.GetConstructor(BindingFlags.Public | BindingFlags.Instance, null, Type.EmptyTypes, null) != null;
            if (includeMethods)
            {
                item["methods"] = DescribeMethodNames(tp);
            }
            pageList.Add(item);
        }

        output["ok"] = "1";
        output["bundle_id"] = h.BundleId;
        output["total_types"] = total;
        output["offset"] = offset;
        output["limit"] = limit;
        output["has_more"] = end < total;
        output["types"] = pageList;
    }

    private void HandleListResources(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        string asmFilter = StripAssemblyExt(ArgString(args, "assembly_name", "").Trim());
        string query = ArgString(args, "query", "").Trim().ToLowerInvariant();
        int offset = Math.Max(0, ArgInt(args, "offset", 0));
        int limit = ArgInt(args, "limit", 200);
        if (limit <= 0) limit = 200;
        if (limit > MaxTypesLimit) limit = MaxTypesLimit;

        List<object> all = BuildResourceList(h, asmFilter);
        List<object> filtered = new List<object>();
        for (int i = 0; i < all.Count; i++)
        {
            Dictionary<string, object> item = (Dictionary<string, object>)all[i];
            string rname = Convert.ToString(item["name"], CultureInfo.InvariantCulture) ?? "";
            if (query.Length > 0 && rname.ToLowerInvariant().IndexOf(query, StringComparison.Ordinal) < 0) continue;
            filtered.Add(item);
        }

        int total = filtered.Count;
        int end = Math.Min(total, offset + limit);
        List<object> page = new List<object>();
        for (int i = offset; i < end; i++) page.Add(filtered[i]);

        output["ok"] = "1";
        output["bundle_id"] = h.BundleId;
        output["total_resources"] = total;
        output["offset"] = offset;
        output["limit"] = limit;
        output["has_more"] = end < total;
        output["resources"] = page;
    }

    private void HandleDescribe(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        string asmFilter = StripAssemblyExt(ArgString(args, "assembly_name", "").Trim());
        string typeName = ArgString(args, "type_name", "").Trim();
        string resourceName = ArgString(args, "resource_name", "").Trim();

        if (resourceName.Length > 0)
        {
            for (int i = 0; i < h.ArchiveResources.Count; i++)
            {
                if (string.Equals(h.ArchiveResources[i].Name, resourceName, StringComparison.OrdinalIgnoreCase))
                {
                    output["ok"] = "1";
                    output["bundle_id"] = h.BundleId;
                    output["kind"] = "archive";
                    output["resource_name"] = h.ArchiveResources[i].Name;
                    output["size"] = h.ArchiveResources[i].Size;
                    return;
                }
            }
            List<BundleAssemblyRecord> resTargets = SelectTargetAssemblies(h, asmFilter);
            for (int i = 0; i < resTargets.Count; i++)
            {
                Assembly a = resTargets[i].Loaded;
                if (a == null) continue;
                ManifestResourceInfo mri = null;
                try { mri = a.GetManifestResourceInfo(resourceName); } catch { }
                if (mri != null)
                {
                    long len = 0;
                    try
                    {
                        using (Stream rs = a.GetManifestResourceStream(resourceName))
                        {
                            if (rs != null) len = rs.Length;
                        }
                    }
                    catch { }
                    output["ok"] = "1";
                    output["bundle_id"] = h.BundleId;
                    output["kind"] = "manifest";
                    output["assembly_name"] = resTargets[i].SimpleName;
                    output["resource_name"] = resourceName;
                    output["size"] = len;
                    return;
                }
            }
            SetErr(output, "not_found", "resource not found: " + resourceName);
            return;
        }

        if (typeName.Length > 0)
        {
            Type tp = FindTypeInBundle(h, asmFilter, typeName);
            if (tp == null)
            {
                SetErr(output, "not_found", "type not found: " + typeName);
                return;
            }
            output["ok"] = "1";
            output["bundle_id"] = h.BundleId;
            output["assembly_name"] = tp.Assembly.GetName().Name ?? "";
            output["full_name"] = tp.FullName ?? tp.Name;
            output["namespace"] = tp.Namespace ?? "";
            output["is_public"] = tp.IsPublic;
            output["is_static"] = tp.IsAbstract && tp.IsSealed;
            output["has_default_ctor"] = tp.GetConstructor(BindingFlags.Public | BindingFlags.Instance, null, Type.EmptyTypes, null) != null;
            output["methods"] = DescribeMethodDetails(tp);
            return;
        }

        HandleInspect(args, output);
    }

    private void HandleInvoke(Dictionary<string, object> args, Dictionary<string, object> output, bool runMain)
    {
        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;
        string asmFilter = StripAssemblyExt(ArgString(args, "assembly_name", "").Trim());
        if (runMain && asmFilter.Length == 0 && !string.IsNullOrEmpty(h.EntryAssembly))
        {
            asmFilter = h.EntryAssembly;
        }

        MethodInfo targetMethod = null;
        Type targetType = null;
        object instance = null;
        object[] boundArgs = null;

        if (runMain)
        {
            List<BundleAssemblyRecord> targets = SelectTargetAssemblies(h, asmFilter);
            for (int i = 0; i < targets.Count; i++)
            {
                Assembly a = targets[i].Loaded;
                if (a != null && a.EntryPoint != null)
                {
                    targetMethod = a.EntryPoint;
                    targetType = targetMethod.DeclaringType;
                    break;
                }
            }
            if (targetMethod == null)
            {
                string typeNameHint = ArgString(args, "type_name", "").Trim();
                if (typeNameHint.Length > 0)
                {
                    targetType = FindTypeInBundle(h, asmFilter, typeNameHint);
                    if (targetType != null)
                    {
                        targetMethod = targetType.GetMethod("Main", BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Static);
                    }
                }
            }
            if (targetMethod == null)
            {
                SetErr(output, "entry_point_not_found", "no assembly EntryPoint found in bundle");
                return;
            }
            List<string> strArgs = ArgStringList(args, "args");
            ParameterInfo[] mps = targetMethod.GetParameters();
            if (mps.Length == 0)
            {
                boundArgs = new object[0];
            }
            else if (mps.Length == 1 && mps[0].ParameterType == typeof(string[]))
            {
                boundArgs = new object[] { strArgs.ToArray() };
            }
            else
            {
                SetErr(output, "invalid_signature", "unsupported EntryPoint parameter signature");
                return;
            }
        }
        else
        {
            string typeName = ArgString(args, "type_name", "").Trim();
            string methodName = ArgString(args, "method", "").Trim();
            if (typeName.Length == 0 || methodName.Length == 0)
            {
                SetErr(output, "invalid_argument", "type_name and method are required for invoke");
                return;
            }
            targetType = FindTypeInBundle(h, asmFilter, typeName);
            if (targetType == null)
            {
                SetErr(output, "not_found", "type not found in bundle: " + typeName);
                return;
            }
            List<string> strArgs = ArgStringList(args, "args");
            string resolveErrCode;
            string resolveErrMsg;
            if (!ResolveMethodAndArgs(targetType, methodName, strArgs, out targetMethod, out boundArgs, out resolveErrCode, out resolveErrMsg))
            {
                SetErr(output, resolveErrCode, resolveErrMsg);
                return;
            }
            if (!targetMethod.IsStatic)
            {
                ConstructorInfo ctor = targetType.GetConstructor(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance, null, Type.EmptyTypes, null);
                if (ctor == null)
                {
                    SetErr(output, "missing_default_ctor", "instance method requires a parameterless constructor on " + targetType.FullName);
                    return;
                }
                instance = ctor.Invoke(new object[0]);
            }
        }

        bool captureConsole = runMain || ArgBool(args, "capture_console", true);
        int timeoutMs = ParseTimeoutMs(ArgInt(args, "timeout_ms", DefaultTimeoutMs));

        if (Interlocked.CompareExchange(ref _hungThreads, 0, 0) >= DotNetExecCommon.MaxHungThreads)
        {
            SetErr(output, "too_many_active_executions", "too many hung executions active");
            return;
        }

        Dictionary<string, object> curHostCtx;
        lock (_sync) { curHostCtx = _hostCtx; }
        object consoleGate = DotNetExecCommon.GetSharedConsoleLock(curHostCtx);

        bool lockTaken = false;
        TextWriter origOut = null;
        TextWriter origErr = null;
        CappedStringWriter capOut = null;
        CappedStringWriter capErr = null;

        if (captureConsole)
        {
            lockTaken = Monitor.TryEnter(consoleGate);
            if (!lockTaken)
            {
                SetErr(output, "console_capture_busy", "another console-capturing execution is currently active");
                return;
            }
        }

        InvokeTaskState state = new InvokeTaskState();
        state.Owner = this;
        state.Method = targetMethod;
        state.Target = instance;
        state.Params = boundArgs;

        bool finished = false;
        bool workerStarted = false;
        try
        {
            if (captureConsole)
            {
                origOut = Console.Out;
                origErr = Console.Error;
                capOut = new CappedStringWriter(MaxOutputCaptureBytes);
                capErr = new CappedStringWriter(MaxOutputCaptureBytes);
                Console.SetOut(capOut);
                Console.SetError(capErr);
            }

            Thread worker = new Thread(state.Run);
            worker.IsBackground = true;
            worker.Start();
            workerStarted = true;

            finished = state.Done.WaitOne(timeoutMs);
            if (!finished)
            {
                Interlocked.Increment(ref _hungThreads);
                if (Interlocked.CompareExchange(ref state.CompletionState, 2, 0) == 1)
                {
                    Interlocked.Decrement(ref _hungThreads);
                }
            }
        }
        finally
        {
            if (captureConsole)
            {
                if (origOut != null) { try { Console.SetOut(origOut); } catch { } }
                if (origErr != null) { try { Console.SetError(origErr); } catch { } }
                if (lockTaken) Monitor.Exit(consoleGate);
            }
            if (workerStarted)
            {
                DotNetExecCommon.DualCloseEvent(ref state.Done, ref state.DoneClosed);
            }
            else
            {
                DotNetExecCommon.CloseEventImmediate(ref state.Done);
            }
        }

        bool anyTruncated = false;
        string stdoutText = "";
        string stderrText = "";
        bool outTrunc = false;
        bool errTrunc = false;
        if (captureConsole && capOut != null && capErr != null)
        {
            stdoutText = capOut.ToString();
            stderrText = capErr.ToString();
            outTrunc = capOut.Truncated;
            errTrunc = capErr.Truncated;
            int outBytes = Encoding.UTF8.GetByteCount(stdoutText);
            int errBytes = Encoding.UTF8.GetByteCount(stderrText);
            if (outBytes + errBytes > MaxOutputCaptureBytes)
            {
                int half = MaxOutputCaptureBytes / 2;
                if (outBytes <= half)
                {
                    bool t2;
                    stderrText = CapUtf8(stderrText, MaxOutputCaptureBytes - outBytes, out t2);
                    errTrunc = errTrunc || t2;
                }
                else if (errBytes <= half)
                {
                    bool t1;
                    stdoutText = CapUtf8(stdoutText, MaxOutputCaptureBytes - errBytes, out t1);
                    outTrunc = outTrunc || t1;
                }
                else
                {
                    bool t1, t2;
                    stdoutText = CapUtf8(stdoutText, half, out t1);
                    stderrText = CapUtf8(stderrText, MaxOutputCaptureBytes - Encoding.UTF8.GetByteCount(stdoutText), out t2);
                    outTrunc = outTrunc || t1;
                    errTrunc = errTrunc || t2;
                }
            }
            output["stdout_truncated"] = outTrunc;
            output["stderr_truncated"] = errTrunc;
            anyTruncated = outTrunc || errTrunc;
        }

        output["timed_out"] = !finished;
        output["bundle_id"] = h.BundleId;
        output["assembly_name"] = targetMethod.DeclaringType != null ? (targetMethod.DeclaringType.Assembly.GetName().Name ?? "") : "";
        output["type_name"] = targetType != null ? (targetType.FullName ?? targetType.Name) : "";
        output["method"] = targetMethod.Name;
        output["stdout"] = stdoutText;
        output["stderr"] = stderrText;

        if (!finished)
        {
            output["truncated"] = anyTruncated;
            SetErr(output, "timeout", "execution timed out after " + timeoutMs.ToString(CultureInfo.InvariantCulture) + " ms");
            return;
        }

        if (state.Error != null)
        {
            output["exception_type"] = state.Error.GetType().FullName ?? state.Error.GetType().Name;
            output["exception_message"] = state.Error.Message ?? "";
            bool stackTrunc;
            output["stack_trace"] = CapUtf8(state.Error.StackTrace ?? "", MaxStackCaptureBytes, out stackTrunc);
            output["stack_truncated"] = stackTrunc;
            output["truncated"] = anyTruncated || stackTrunc;
            SetErr(output, "invocation_exception", state.Error.GetType().Name + ": " + state.Error.Message);
            return;
        }

        string rawResult = state.Result != null ? (Convert.ToString(state.Result, CultureInfo.InvariantCulture) ?? "") : "";
        bool resTrunc;
        string cappedResult = CapUtf8(rawResult, MaxOutputCaptureBytes, out resTrunc);
        output["ok"] = "1";
        output["result_type"] = state.Result != null
            ? (state.Result.GetType().FullName ?? state.Result.GetType().Name)
            : (targetMethod.ReturnType.FullName ?? targetMethod.ReturnType.Name);
        output["result"] = cappedResult;
        output["result_truncated"] = resTrunc;
        output["truncated"] = anyTruncated || resTrunc;
    }

    private void HandleUnload(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string bundleId = ArgString(args, "bundle_id", "").Trim();
        if (bundleId.Length == 0)
        {
            SetErr(output, "invalid_argument", "bundle_id is required");
            return;
        }
        bool force = ArgBool(args, "force", false);

        if (bundleId == "*")
        {
            string allowedRootsRaw = ExtractAllowedRoots(args);
            bool restricted = HasAllowedRoots(allowedRootsRaw);
            List<BundleHandle> all = new List<BundleHandle>();
            Dictionary<string, object> hostCtx;
            lock (_sync)
            {
                hostCtx = _hostCtx;
                foreach (BundleHandle bh in _bundles.Values)
                {
                    if (restricted && bh.Mode == "disk" && CanonicalizeWithinAllowedRoots(bh.Path, allowedRootsRaw) == null)
                    {
                        continue;
                    }
                    all.Add(bh);
                }
                if (!force)
                {
                    for (int i = 0; i < all.Count; i++)
                    {
                        int leaseCount;
                        lock (all[i].Sync) { leaseCount = all[i].Leases.Count; }
                        if (leaseCount > 0)
                        {
                            SetErr(output, "bundle_in_use", "bundle " + all[i].BundleId + " has " + leaseCount.ToString(CultureInfo.InvariantCulture) + " active lease(s); pass force=true");
                            return;
                        }
                    }
                }
                for (int i = 0; i < all.Count; i++)
                {
                    lock (all[i].Sync) { all[i].Unloaded = true; }
                    if (_bundles.Remove(all[i].BundleId))
                    {
                        _totalLoadedAssemblyBytes -= all[i].TotalAssemblyBytes;
                        if (_totalLoadedAssemblyBytes < 0L) _totalLoadedAssemblyBytes = 0L;
                    }
                }
            }
            for (int i = 0; i < all.Count; i++)
            {
                TearDownBundle(all[i], hostCtx);
            }
#if NET8_MODERN
            GC.Collect();
            GC.WaitForPendingFinalizers();
            output["ok"] = "1";
            output["bundle_id"] = "*";
            output["unloaded"] = true;
            output["unloaded_count"] = all.Count;
            output["unload_supported"] = true;
            output["resident_until_recycle"] = false;
#else
            output["ok"] = "1";
            output["bundle_id"] = "*";
            output["unloaded"] = true;
            output["unloaded_count"] = all.Count;
            output["resolver_removed"] = true;
            output["resolver_scope"] = "appdomain_global";
            output["unload_supported"] = false;
            output["resident_until_recycle"] = true;
#endif
            return;
        }

        BundleHandle h = RequireBundle(args, output);
        if (h == null) return;

        lock (h.Sync)
        {
            if (h.Unloaded)
            {
                SetErr(output, "bundle_not_found", "bundle not found: " + h.BundleId);
                return;
            }
            if (h.Leases.Count > 0 && !force)
            {
                SetErr(output, "bundle_in_use", "bundle " + h.BundleId + " has " + h.Leases.Count.ToString(CultureInfo.InvariantCulture) + " active lease(s); pass force=true");
                return;
            }
            h.Unloaded = true;
        }

        Dictionary<string, object> singleHostCtx;
        lock (_sync)
        {
            singleHostCtx = _hostCtx;
            if (_bundles.Remove(h.BundleId))
            {
                _totalLoadedAssemblyBytes -= h.TotalAssemblyBytes;
                if (_totalLoadedAssemblyBytes < 0L) _totalLoadedAssemblyBytes = 0L;
            }
        }

        TearDownBundle(h, singleHostCtx);
#if NET8_MODERN
        GC.Collect();
        GC.WaitForPendingFinalizers();
        output["ok"] = "1";
        output["bundle_id"] = h.BundleId;
        output["unloaded"] = true;
        output["unload_supported"] = true;
        output["resident_until_recycle"] = false;
#else
        output["ok"] = "1";
        output["bundle_id"] = h.BundleId;
        output["unloaded"] = true;
        output["resolver_removed"] = true;
        output["resolver_scope"] = "appdomain_global";
        output["unload_supported"] = false;
        output["resident_until_recycle"] = true;
#endif
    }

    // ==================== Reflection & Method Binding Helpers ====================

    private static List<BundleAssemblyRecord> SelectTargetAssemblies(BundleHandle h, string asmFilter)
    {
        List<BundleAssemblyRecord> list = new List<BundleAssemblyRecord>();
        lock (h.Sync)
        {
            if (asmFilter.Length > 0)
            {
                BundleAssemblyRecord rec;
                if (h.Assemblies.TryGetValue(asmFilter, out rec)) list.Add(rec);
                return list;
            }
            for (int i = 0; i < h.OrderedAssemblies.Count; i++) list.Add(h.OrderedAssemblies[i]);
        }
        return list;
    }

    private static Type FindTypeInBundle(BundleHandle h, string asmFilter, string typeName)
    {
        List<BundleAssemblyRecord> targets = SelectTargetAssemblies(h, asmFilter);
        for (int i = 0; i < targets.Count; i++)
        {
            Assembly asm = targets[i].Loaded;
            if (asm == null) continue;
            Type exact = asm.GetType(typeName, false, false);
            if (exact != null) return exact;
            Type[] all = GetLoadableTypes(asm);
            for (int t = 0; t < all.Length; t++)
            {
                if (all[t] != null && (string.Equals(all[t].FullName, typeName, StringComparison.Ordinal) ||
                    string.Equals(all[t].Name, typeName, StringComparison.Ordinal)))
                {
                    return all[t];
                }
            }
        }
        return null;
    }

    private static Type[] GetLoadableTypes(Assembly asm)
    {
        try { return asm.GetTypes(); }
        catch (ReflectionTypeLoadException rtle)
        {
            return rtle.Types ?? new Type[0];
        }
        catch { return new Type[0]; }
    }

    private static List<object> DescribeMethodNames(Type tp)
    {
        List<object> list = new List<object>();
        MethodInfo[] methods = tp.GetMethods(BindingFlags.Public | BindingFlags.Instance | BindingFlags.Static | BindingFlags.DeclaredOnly);
        for (int i = 0; i < methods.Length; i++)
        {
            list.Add(FormatMethodSignature(methods[i]));
        }
        return list;
    }

    private static List<object> DescribeMethodDetails(Type tp)
    {
        List<object> list = new List<object>();
        MethodInfo[] methods = tp.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance | BindingFlags.Static | BindingFlags.DeclaredOnly);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo m = methods[i];
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["name"] = m.Name;
            item["signature"] = FormatMethodSignature(m);
            item["is_static"] = m.IsStatic;
            item["is_public"] = m.IsPublic;
            item["return_type"] = m.ReturnType.FullName ?? m.ReturnType.Name;
            ParameterInfo[] ps = m.GetParameters();
            List<object> plist = new List<object>();
            for (int p = 0; p < ps.Length; p++)
            {
                Dictionary<string, object> pi = new Dictionary<string, object>();
                pi["name"] = ps[p].Name ?? ("arg" + p.ToString(CultureInfo.InvariantCulture));
                pi["type"] = ps[p].ParameterType.FullName ?? ps[p].ParameterType.Name;
                plist.Add(pi);
            }
            item["parameters"] = plist;
            list.Add(item);
        }
        return list;
    }

    private static string FormatMethodSignature(MethodInfo m)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append(m.ReturnType.Name).Append(' ').Append(m.Name).Append('(');
        ParameterInfo[] ps = m.GetParameters();
        for (int i = 0; i < ps.Length; i++)
        {
            if (i > 0) sb.Append(", ");
            sb.Append(ps[i].ParameterType.Name).Append(' ').Append(ps[i].Name ?? ("p" + i.ToString(CultureInfo.InvariantCulture)));
        }
        sb.Append(')');
        return sb.ToString();
    }

    private static bool ResolveMethodAndArgs(
        Type type,
        string methodName,
        List<string> rawArgs,
        out MethodInfo selected,
        out object[] boundArgs,
        out string errCode,
        out string errMsg)
    {
        selected = null;
        boundArgs = null;
        errCode = "";
        errMsg = "";

        MethodInfo[] all = type.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Instance | BindingFlags.Static);
        List<MethodInfo> candidates = new List<MethodInfo>();
        for (int i = 0; i < all.Length; i++)
        {
            if (!all[i].IsGenericMethodDefinition && string.Equals(all[i].Name, methodName, StringComparison.Ordinal)) candidates.Add(all[i]);
        }
        if (candidates.Count == 0)
        {
            errCode = "not_found";
            errMsg = "method not found: " + methodName;
            return false;
        }

        List<MethodInfo> boundMatches = new List<MethodInfo>();
        List<object[]> boundValues = new List<object[]>();
        for (int i = 0; i < candidates.Count; i++)
        {
            ParameterInfo[] ps = candidates[i].GetParameters();
            if (ps.Length != rawArgs.Count) continue;
            object[] parsed = new object[ps.Length];
            bool ok = true;
            for (int p = 0; p < ps.Length; p++)
            {
                if (!TryBindStringArg(rawArgs[p], ps[p].ParameterType, out parsed[p]))
                {
                    ok = false;
                    break;
                }
            }
            if (ok)
            {
                boundMatches.Add(candidates[i]);
                boundValues.Add(parsed);
            }
        }

        if (boundMatches.Count == 0)
        {
            errCode = "invalid_argument";
            errMsg = "no overload of " + methodName + " matches " + rawArgs.Count.ToString(CultureInfo.InvariantCulture) + " argument(s)";
            return false;
        }
        if (boundMatches.Count > 1)
        {
            // Prefer exact string parameter overload if present
            int stringPref = -1;
            for (int i = 0; i < boundMatches.Count; i++)
            {
                ParameterInfo[] ps = boundMatches[i].GetParameters();
                bool allStr = true;
                for (int p = 0; p < ps.Length; p++)
                {
                    if (ps[p].ParameterType != typeof(string)) { allStr = false; break; }
                }
                if (allStr)
                {
                    stringPref = i;
                    break;
                }
            }
            if (stringPref < 0)
            {
                errCode = "ambiguous_method";
                errMsg = "multiple overloads of " + methodName + " match argument count " + rawArgs.Count.ToString(CultureInfo.InvariantCulture);
                return false;
            }
            selected = boundMatches[stringPref];
            boundArgs = boundValues[stringPref];
            return true;
        }

        selected = boundMatches[0];
        boundArgs = boundValues[0];
        return true;
    }

    private static bool TryBindStringArg(string raw, Type targetType, out object val)
    {
        val = null;
        if (targetType == typeof(string) || targetType == typeof(object)) { val = raw; return true; }
        if (targetType == typeof(bool))
        {
            if (raw == "1" || string.Equals(raw, "true", StringComparison.OrdinalIgnoreCase)) { val = true; return true; }
            if (raw == "0" || string.Equals(raw, "false", StringComparison.OrdinalIgnoreCase)) { val = false; return true; }
            return false;
        }
        if (targetType == typeof(int)) { int v; if (int.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(long)) { long v; if (long.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(uint)) { uint v; if (uint.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(ulong)) { ulong v; if (ulong.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(short)) { short v; if (short.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(ushort)) { ushort v; if (ushort.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(byte)) { byte v; if (byte.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(sbyte)) { sbyte v; if (sbyte.TryParse(raw, NumberStyles.Integer, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(double)) { double v; if (double.TryParse(raw, NumberStyles.Float, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(float)) { float v; if (float.TryParse(raw, NumberStyles.Float, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(decimal)) { decimal v; if (decimal.TryParse(raw, NumberStyles.Number, CultureInfo.InvariantCulture, out v)) { val = v; return true; } return false; }
        if (targetType == typeof(char)) { if (raw != null && raw.Length == 1) { val = raw[0]; return true; } return false; }
        if (targetType.IsEnum)
        {
            try { val = Enum.Parse(targetType, raw, true); return true; }
            catch { return false; }
        }
        return false;
    }

    private static object UnwrapTaskResult(object result)
    {
        if (result == null) return null;
#if NET8_MODERN
        Task t = result as Task;
        if (t != null)
        {
            t.GetAwaiter().GetResult();
            Type rt = result.GetType();
            if (rt.IsGenericType)
            {
                PropertyInfo resProp = rt.GetProperty("Result");
                if (resProp != null) return resProp.GetValue(result, null);
            }
            return null;
        }
#else
        Type rt = result.GetType();
        if (IsTaskLike(rt))
        {
            MethodInfo getAwaiter = rt.GetMethod("GetAwaiter", Type.EmptyTypes);
            if (getAwaiter != null)
            {
                object awaiter = getAwaiter.Invoke(result, null);
                if (awaiter != null)
                {
                    MethodInfo getResult = awaiter.GetType().GetMethod("GetResult", Type.EmptyTypes);
                    if (getResult != null) return getResult.Invoke(awaiter, null);
                }
            }
            MethodInfo waitMethod = rt.GetMethod("Wait", Type.EmptyTypes);
            if (waitMethod != null)
            {
                waitMethod.Invoke(result, null);
                PropertyInfo resProp = rt.GetProperty("Result");
                return resProp != null ? resProp.GetValue(result, null) : null;
            }
            throw new InvalidOperationException("unsupported_async_entrypoint");
        }
#endif
        return result;
    }

#if !NET8_MODERN
    private static bool IsTaskLike(Type t)
    {
        if (t == null) return false;
        string fn = t.FullName ?? "";
        if (fn.StartsWith("System.Threading.Tasks.Task", StringComparison.Ordinal) ||
            fn.StartsWith("System.Threading.Tasks.ValueTask", StringComparison.Ordinal))
        {
            return true;
        }
        return t.GetMethod("GetAwaiter", Type.EmptyTypes) != null;
    }
#endif

    // ==================== Summary Builders ====================

    private BundleHandle RequireBundle(Dictionary<string, object> args, Dictionary<string, object> output)
    {
        string bundleId = ArgString(args, "bundle_id", "").Trim();
        if (bundleId.Length == 0)
        {
            SetErr(output, "invalid_argument", "bundle_id is required");
            return null;
        }
        BundleHandle h = null;
        lock (_sync)
        {
            _bundles.TryGetValue(bundleId, out h);
        }
        if (h == null)
        {
            SetErr(output, "bundle_not_found", "bundle not found: " + bundleId);
            return null;
        }
        string allowedRootsRaw = ExtractAllowedRoots(args);
        if (HasAllowedRoots(allowedRootsRaw) && h.Mode == "disk" && CanonicalizeWithinAllowedRoots(h.Path, allowedRootsRaw) == null)
        {
            SetErr(output, "path_not_allowed", "bundle path outside allowed_roots: " + bundleId);
            return null;
        }
        return h;
    }

    private static void PopulateBundleSummary(BundleHandle h, Dictionary<string, object> dst)
    {
        int leaseCount;
        lock (h.Sync) { leaseCount = h.Leases.Count; }
        dst["bundle_id"] = h.BundleId;
        dst["mode"] = h.Mode;
        dst["label"] = h.Label;
        dst["path"] = h.Path ?? "";
        dst["sha256"] = h.Sha256 ?? "";
        dst["size_bytes"] = h.SizeBytes;
        dst["assembly_count"] = h.OrderedAssemblies.Count;
        dst["resource_count"] = h.ArchiveResources.Count;
        dst["selected_tfm"] = h.SelectedTfm ?? "";
        dst["entry_assembly"] = h.EntryAssembly ?? "";
        dst["parent_kind"] = h.ParentKind;
        dst["parent_bundle_id"] = h.ParentBundleId ?? "";
        dst["lease_count"] = leaseCount;
        dst["loaded_at_ms"] = h.LoadedAtMs;
#if NET8_MODERN
        dst["unload_supported"] = true;
        dst["resident_until_recycle"] = false;
        dst["resolver_scope"] = "alc_collectible";
#else
        dst["unload_supported"] = false;
        dst["resident_until_recycle"] = true;
        dst["resolver_scope"] = "appdomain_global";
#endif
    }

    private static List<object> BuildAssemblySummaryList(BundleHandle h)
    {
        List<object> list = new List<object>();
        for (int i = 0; i < h.OrderedAssemblies.Count; i++)
        {
            BundleAssemblyRecord rec = h.OrderedAssemblies[i];
            Dictionary<string, object> item = new Dictionary<string, object>();
            item["name"] = rec.SimpleName;
            item["entry_path"] = rec.EntryPath;
            item["size_bytes"] = rec.SizeBytes;
            item["sha256"] = rec.Sha256;
            if (rec.Loaded != null)
            {
                item["full_name"] = rec.Loaded.FullName ?? rec.SimpleName;
                MethodInfo ep = rec.Loaded.EntryPoint;
                item["has_entry_point"] = ep != null;
                item["entry_point"] = ep != null && ep.DeclaringType != null ? (ep.DeclaringType.FullName + "." + ep.Name) : "";
            }
            else
            {
                item["full_name"] = rec.SimpleName;
                item["has_entry_point"] = false;
                item["entry_point"] = "";
            }
            list.Add(item);
        }
        return list;
    }

    private static List<object> BuildResourceList(BundleHandle h, string asmFilter)
    {
        List<object> list = new List<object>();
        if (asmFilter.Length == 0)
        {
            for (int i = 0; i < h.ArchiveResources.Count; i++)
            {
                BundleResourceRecord rr = h.ArchiveResources[i];
                Dictionary<string, object> item = new Dictionary<string, object>();
                item["name"] = rr.Name;
                item["size"] = rr.Size;
                item["source"] = rr.Source;
                item["kind"] = "archive";
                list.Add(item);
            }
        }
        List<BundleAssemblyRecord> targets = SelectTargetAssemblies(h, asmFilter);
        for (int i = 0; i < targets.Count; i++)
        {
            Assembly asm = targets[i].Loaded;
            if (asm == null) continue;
            string[] names = null;
            try { names = asm.GetManifestResourceNames(); } catch { }
            if (names == null) continue;
            for (int r = 0; r < names.Length; r++)
            {
                Dictionary<string, object> item = new Dictionary<string, object>();
                item["name"] = names[r];
                item["size"] = 0L;
                item["source"] = targets[i].SimpleName;
                item["kind"] = "manifest";
                list.Add(item);
            }
        }
        return list;
    }

    private static bool ParseParentSpec(Dictionary<string, object> args, Dictionary<string, object> output, out string parentKind, out List<string> parentIds)
    {
        parentKind = "target_default";
        parentIds = new List<string>();
        Dictionary<string, object> parentMap = null;
        object rawParent;
        if (args != null && args.TryGetValue("parent", out rawParent) && rawParent is Dictionary<string, object>)
        {
            parentMap = (Dictionary<string, object>)rawParent;
        }
        if (parentMap != null)
        {
            string k = ArgString(parentMap, "kind", "").Trim().ToLowerInvariant();
            if (k.Length > 0) parentKind = k;
            string single = ArgString(parentMap, "bundle_id", "").Trim();
            if (single.Length > 0) parentIds.Add(single);
            List<string> multi = ArgStringList(parentMap, "bundle_ids");
            for (int i = 0; i < multi.Count; i++)
            {
                if (!parentIds.Contains(multi[i])) parentIds.Add(multi[i]);
            }
        }
        else
        {
            string k = ArgString(args, "parent_kind", "").Trim().ToLowerInvariant();
            if (k.Length > 0) parentKind = k;
            string single = ArgString(args, "parent_bundle_id", "").Trim();
            if (single.Length > 0) parentIds.Add(single);
            List<string> multi = ArgStringList(args, "parent_bundle_ids");
            for (int i = 0; i < multi.Count; i++)
            {
                if (!parentIds.Contains(multi[i])) parentIds.Add(multi[i]);
            }
        }

        if (parentKind != "target_default" && parentKind != "bcl_only" && parentKind != "bundle")
        {
            SetErr(output, "invalid_argument", "unsupported parent kind: " + parentKind);
            return false;
        }
        if (parentKind == "bundle" && parentIds.Count == 0)
        {
            SetErr(output, "invalid_argument", "parent bundle_id is required when parent.kind='bundle'");
            return false;
        }
        return true;
    }

    // ==================== Canonical Path & Allowed Roots ====================

    private static string ExtractAllowedRoots(Dictionary<string, object> args)
    {
        if (args == null) return "";
        object v;
        if (!args.TryGetValue("allowed_roots", out v) || v == null) return "";
        List<object> list = v as List<object>;
        if (list != null)
        {
            StringBuilder sb = new StringBuilder();
            for (int i = 0; i < list.Count; i++)
            {
                object item = list[i];
                if (item == null) continue;
                if (sb.Length > 0) sb.Append('\n');
                sb.Append(item is byte[] ? Encoding.UTF8.GetString((byte[])item) : Convert.ToString(item, CultureInfo.InvariantCulture));
            }
            return sb.ToString();
        }
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static List<string> SplitAllowedRoots(string allowedRootsRaw)
    {
        return DotNetExecCommon.SplitAllowedRoots(allowedRootsRaw);
    }

    private static bool HasAllowedRoots(string allowedRootsRaw)
    {
        return DotNetExecCommon.HasAllowedRoots(allowedRootsRaw);
    }

    private static bool HasControlChar(string s)
    {
        return DotNetExecCommon.HasControlChar(s);
    }

    private static bool IsExplicitAbsolutePath(string p)
    {
        return DotNetExecCommon.IsExplicitAbsolutePath(p);
    }

    private static string CanonicalizePath(string rawPath)
    {
        return DotNetExecCommon.CanonicalizePath(rawPath);
    }

    private static string TrimTrailingPathSep(string p)
    {
        return DotNetExecCommon.TrimTrailingPathSep(p);
    }

    private static bool PathWithinRoot(string canonTarget, string canonRoot)
    {
        return DotNetExecCommon.PathWithinRoot(canonTarget, canonRoot);
    }

    private static string CanonicalizeWithinAllowedRoots(string rawPath, string allowedRootsRaw)
    {
        return DotNetExecCommon.CanonicalizeWithinAllowedRoots(rawPath, allowedRootsRaw);
    }

    // ==================== CRC32 & Low-Level Utilities ====================

    private static uint[] BuildCrc32Table()
    {
        uint[] table = new uint[256];
        for (uint i = 0; i < 256; i++)
        {
            uint c = i;
            for (int k = 0; k < 8; k++) c = ((c & 1U) != 0) ? (0xEDB88320U ^ (c >> 1)) : (c >> 1);
            table[i] = c;
        }
        return table;
    }

    private static uint UpdateCrc32(uint crc, byte[] buf, int count)
    {
        uint c = crc ^ 0xFFFFFFFFU;
        for (int i = 0; i < count; i++) c = Crc32Table[(c ^ buf[i]) & 0xFFU] ^ (c >> 8);
        return c ^ 0xFFFFFFFFU;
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

    private static bool IsAbsoluteZipPath(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        char c0 = p[0];
        if (c0 == '/' || c0 == '\\') return true;
        if (p.Length >= 2 && ((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) && p[1] == ':') return true;
        return false;
    }

    private static string StripAssemblyExt(string name)
    {
        if (string.IsNullOrEmpty(name)) return "";
        if (name.EndsWith(".dll", StringComparison.OrdinalIgnoreCase) || name.EndsWith(".exe", StringComparison.OrdinalIgnoreCase))
        {
            return name.Substring(0, name.Length - 4);
        }
        return name;
    }

    private static bool IsMacOS()
    {
        if (Path.DirectorySeparatorChar == '\\') return false;
#if NET8_MODERN
        return RuntimeInformation.IsOSPlatform(OSPlatform.OSX);
#else
        try { return File.Exists("/System/Library/CoreServices/SystemVersion.plist"); }
        catch { return false; }
#endif
    }

    private static int ParseTimeoutMs(int v)
    {
        if (v < 100) return DefaultTimeoutMs;
        if (v > MaxTimeoutMs) return MaxTimeoutMs;
        return v;
    }

    private static string Sha256Hex(byte[] data)
    {
        using (SHA256 sha = SHA256.Create())
        {
            return HexEncode(sha.ComputeHash(data));
        }
    }

    private static string Sha256Hex(Stream s)
    {
        using (SHA256 sha = SHA256.Create())
        {
            return HexEncode(sha.ComputeHash(s));
        }
    }

    private static string RandomHex(int byteLen)
    {
        return DotNetExecCommon.RandomHex(byteLen);
    }

    private static string HexEncode(byte[] b)
    {
        StringBuilder sb = new StringBuilder(b.Length * 2);
        for (int i = 0; i < b.Length; i++) sb.Append(b[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static long NowMs()
    {
        return (DateTime.UtcNow.Ticks - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc).Ticks) / TimeSpan.TicksPerMillisecond;
    }

    private static string ArgString(Dictionary<string, object> args, string key, string def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? def;
    }

    private static bool ArgBool(Dictionary<string, object> args, string key, bool def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is bool) return (bool)v;
        string s = v is byte[] ? Encoding.UTF8.GetString((byte[])v).Trim() : (Convert.ToString(v, CultureInfo.InvariantCulture) ?? "").Trim();
        return s == "1" || string.Equals(s, "true", StringComparison.OrdinalIgnoreCase);
    }

    private static int ArgInt(Dictionary<string, object> args, string key, int def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is int) return (int)v;
        if (v is long) return (int)(long)v;
        string s = v is byte[] ? Encoding.UTF8.GetString((byte[])v).Trim() : (Convert.ToString(v, CultureInfo.InvariantCulture) ?? "").Trim();
        int parsed;
        return int.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static byte[] ArgBytes(Dictionary<string, object> args, string key)
    {
        if (args == null) return null;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return null;
        if (v is byte[]) return (byte[])v;
        if (v is string) return Encoding.UTF8.GetBytes((string)v);
        return null;
    }

    private static List<string> ArgStringList(Dictionary<string, object> args, string key)
    {
        List<string> list = new List<string>();
        if (args == null) return list;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return list;
        if (v is IEnumerable && !(v is string) && !(v is byte[]))
        {
            foreach (object item in (IEnumerable)v)
            {
                if (item == null) continue;
                list.Add(item is byte[] ? Encoding.UTF8.GetString((byte[])item) : (Convert.ToString(item, CultureInfo.InvariantCulture) ?? ""));
            }
            return list;
        }
        string raw = v is byte[] ? Encoding.UTF8.GetString((byte[])v) : Convert.ToString(v, CultureInfo.InvariantCulture);
        if (!string.IsNullOrEmpty(raw))
        {
            string[] lines = raw.Replace("\r\n", "\n").Split('\n');
            for (int i = 0; i < lines.Length; i++)
            {
                string t = lines[i].Trim();
                if (t.Length > 0) list.Add(t);
            }
        }
        return list;
    }

    private static string CapUtf8(string s, int maxBytes, out bool truncated)
    {
        return DotNetExecCommon.CapUtf8(s, maxBytes, out truncated);
    }

    private static void SetErr(Dictionary<string, object> output, string code, string msg)
    {
        output["ok"] = "0";
        output["error_code"] = code;
        output["error_message"] = string.IsNullOrEmpty(msg) ? code : msg;
    }
}
