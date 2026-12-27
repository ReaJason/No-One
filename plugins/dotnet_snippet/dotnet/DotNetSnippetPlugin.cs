#if NET8_MODERN
#pragma warning disable SYSLIB0012, SYSLIB0044
#endif
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
#if !NET8_MODERN
using System.CodeDom.Compiler;
using Microsoft.CSharp;
#else
using System.IO.Compression;
using System.Runtime.CompilerServices;
using System.Runtime.Loader;
using System.Threading.Tasks;
#endif

public sealed class NoOnePlugin
{
    private const int MaxSourceBytes = 64 * 1024;
    private const int MaxEmittedAssemblyBytes = 256 * 1024;
    private const int MaxOutputBytes = 160 * 1024;
    private const int MaxStackBytes = 64 * 1024;
    private const int DefaultCompileTimeoutMs = 10000;
    private const int MaxCompileTimeoutMs = 30000;
    private const int DefaultExecTimeoutMs = 10000;
    private const int MaxExecTimeoutMs = 60000;
    private const int MinTimeoutMs = 100;
    private const int MaxRoslynPackBytes = 32 * 1024 * 1024;
    private const int MaxRoslynUnpackedBytes = 64 * 1024 * 1024;
    private const int MaxRoslynZipEntries = 64;
#if NET8_MODERN
    private const long DefaultRoslynIdleTtlMs = 30L * 60L * 1000L;
#endif

#if !NET8_MODERN
    [DllImport("libc", EntryPoint = "chmod", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern int PosixChmod(string path, int mode);
#endif

    private sealed class DiagItem
    {
        public int Line;
        public int UserLine;
        public int Column;
        public string Severity;
        public string Code;
        public string Message;
    }

    private sealed class WrappedSource
    {
        public string FullSource;
        public int HeaderLines;
        public int UserLines;
        public string EntryClassName;
    }

    private sealed class CompileResultData
    {
        public bool Success;
        public string AssemblyName;
        public byte[] EmittedBytes;
        public List<DiagItem> Diagnostics;
        public int ErrorCount;
        public int WarningCount;
        public string ErrorCode;
        public string ErrorMessage;
    }

    private sealed class CompileWorkState
    {
        public NoOnePlugin Owner;
        public string FullSource;
        public int HeaderLines;
        public int UserLines;
        public string AssemblyName;
        public List<byte[]> MemoryRefBytes;
        public List<string> DiskRefPaths;
        public string TempDir;
        public int TempDirRefs;
        public CompileResultData Result;
        public ManualResetEvent DoneEvent;
        public int DoneEventClosed;
        public int CompletionState;
    }

    private sealed class ExecWorkState
    {
        public NoOnePlugin Owner;
        public byte[] AssemblyBytes;
        public string Mode;
        public string EntryClass;
        public string RequestedMethod;
        public bool AllowDefaultToString;
        public string[] SnippetArgs;
        public Dictionary<string, string> SnippetParams;
        public List<string> BundleIds;
        public Dictionary<string, byte[]> UserRefBytes;
        public Dictionary<string, object> Services;
        public string LeaseId;
        public ManualResetEvent DoneEvent;
        public int DoneEventClosed;
        public int CompletionState;
        public bool Ok;
        public string ErrorCode;
        public string ErrorMessage;
        public string ResolvedEntryClass;
        public string ResolvedMethod;
        public string ResultText;
        public string ResultType;
        public string BufferedOutput;
        public string ExceptionClass;
        public string ExceptionMessage;
        public string StackTrace;
        public bool StackTruncated;
    }

#if NET8_MODERN
    private sealed class RoslynHandles
    {
        public RoslynAssemblyLoadContext Alc;
        public string CompilerVersion;
        public int AssemblyCount;
        public long LoadedBytes;
        public object[] BaseBclMetadataRefs;
        public HashSet<string> BaseBclFileNames;

        public Type SyntaxTreeBaseType;
        public Type MetadataRefBaseType;
        public MethodInfo ParseTextMethod;
        public MethodInfo CreateCompilationMethod;
        public ConstructorInfo CompilationOptionsCtor;
        public MethodInfo WithOptLevelMethod;
        public object OutputKindDll;
        public object OptLevelRelease;
        public MethodInfo CreateFromStreamMethod;
        public MethodInfo CreateFromFileMethod;
        public MethodInfo EmitMethod;
        public PropertyInfo EmitSuccessProp;
        public PropertyInfo EmitDiagnosticsProp;
        public PropertyInfo DiagSeverityProp;
        public PropertyInfo DiagIdProp;
        public MethodInfo DiagGetMessageMethod;
        public PropertyInfo DiagLocationProp;
        public MethodInfo LocGetLineSpanMethod;
        public PropertyInfo SpanStartLinePosProp;
        public PropertyInfo LinePosLineProp;
        public PropertyInfo LinePosCharProp;
    }

    private sealed class RoslynAssemblyLoadContext : AssemblyLoadContext
    {
        private readonly Dictionary<string, byte[]> _packAssemblies;
        private readonly Dictionary<string, string> _tpaByName;

        public RoslynAssemblyLoadContext(Dictionary<string, byte[]> packAssemblies)
            : base("noone-roslyn-pack", true)
        {
            _packAssemblies = packAssemblies;
            _tpaByName = BuildTpaMap();
            this.Resolving += OnResolving;
        }

        private static Dictionary<string, string> BuildTpaMap()
        {
            Dictionary<string, string> map = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
            string tpa = AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string;
            if (string.IsNullOrEmpty(tpa)) return map;
            string[] entries = tpa.Split(Path.PathSeparator);
            for (int i = 0; i < entries.Length; i++)
            {
                string p = entries[i];
                if (string.IsNullOrEmpty(p)) continue;
                string name = Path.GetFileNameWithoutExtension(p);
                if (!string.IsNullOrEmpty(name) && !map.ContainsKey(name)) map[name] = p;
            }
            return map;
        }

        protected override Assembly Load(AssemblyName assemblyName)
        {
            if (assemblyName == null || string.IsNullOrEmpty(assemblyName.Name)) return null;
            byte[] bytes = null;
            lock (_packAssemblies)
            {
                if (_packAssemblies.TryGetValue(assemblyName.Name, out bytes))
                {
                    _packAssemblies.Remove(assemblyName.Name);
                }
            }
            if (bytes != null)
            {
                using (MemoryStream ms = new MemoryStream(bytes, false))
                {
                    return LoadFromStream(ms);
                }
            }
            return null;
        }

        private Assembly OnResolving(AssemblyLoadContext alc, AssemblyName name)
        {
            if (name == null || string.IsNullOrEmpty(name.Name)) return null;
            try
            {
                return Default.LoadFromAssemblyName(name);
            }
            catch { }
            try
            {
                return Default.LoadFromAssemblyName(new AssemblyName(name.Name));
            }
            catch { }
            string tpaPath;
            if (_tpaByName.TryGetValue(name.Name, out tpaPath) && File.Exists(tpaPath))
            {
                try { return Default.LoadFromAssemblyPath(tpaPath); }
                catch { }
            }
            return null;
        }
    }

    private sealed class SnippetExecLoadContext : AssemblyLoadContext
    {
        private readonly Dictionary<string, object> _services;
        private readonly List<string> _bundleIds;
        private readonly Dictionary<string, byte[]> _userRefBytes;

        public SnippetExecLoadContext(string name, Dictionary<string, object> services, List<string> bundleIds, Dictionary<string, byte[]> userRefBytes)
            : base(name, true)
        {
            _services = services;
            _bundleIds = bundleIds;
            _userRefBytes = userRefBytes ?? new Dictionary<string, byte[]>(StringComparer.OrdinalIgnoreCase);
        }

        protected override Assembly Load(AssemblyName assemblyName)
        {
            if (assemblyName == null || string.IsNullOrEmpty(assemblyName.Name)) return null;
            string simple = assemblyName.Name;

            if (_services != null && _bundleIds != null)
            {
                // First pass: resolve locally across all referenced bundles before any fallback.
                for (int i = 0; i < _bundleIds.Count; i++)
                {
                    object svc;
                    lock (_services) { _services.TryGetValue("bundle:" + _bundleIds[i], out svc); }
                    if (svc == null) continue;

                    object[] asmHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "resolve_local", simple, asmHolder }) && asmHolder[0] is Assembly)
                        {
                            return (Assembly)asmHolder[0];
                        }
                    }
                    catch { }
                }

                // Second pass: fallback to parent ALC or raw assembly bytes.
                for (int i = 0; i < _bundleIds.Count; i++)
                {
                    object svc;
                    lock (_services) { _services.TryGetValue("bundle:" + _bundleIds[i], out svc); }
                    if (svc == null) continue;

                    object[] alcHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "get_alc", alcHolder }) && alcHolder[0] is AssemblyLoadContext)
                        {
                            try
                            {
                                Assembly fromAlc = ((AssemblyLoadContext)alcHolder[0]).LoadFromAssemblyName(assemblyName);
                                if (fromAlc != null) return fromAlc;
                            }
                            catch { }
                        }
                    }
                    catch { }

                    object[] bytesHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "resolve_assembly_bytes", simple, bytesHolder }) && bytesHolder[0] is byte[])
                        {
                            byte[] dep = (byte[])bytesHolder[0];
                            if (dep.Length > 0) return LoadFromStream(new MemoryStream(dep, false));
                        }
                    }
                    catch { }
                }
            }

            byte[] refBytes;
            if (_userRefBytes.TryGetValue(simple, out refBytes))
            {
                return LoadFromStream(new MemoryStream(refBytes, false));
            }
            return null;
        }
    }

    private readonly object _roslynLock = new object();
    private RoslynHandles _roslyn;
    private long _lastUsedUtcTicks;
    private long _roslynIdleTtlMs = DefaultRoslynIdleTtlMs;
#endif
    private int _hungThreads;

    public override int GetHashCode() { return 0x444E534E; }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string cmd = ctx[0] as string;
        if (cmd == "close")
        {
            ClosePlugin();
            return true;
        }
        if (cmd != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> hostCtx = ctx.Length >= 4 ? ctx[3] as Dictionary<string, object> : null;

        Dictionary<string, object> objArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> objOut = ctx[2] as Dictionary<string, object>;
        if (objArgs != null && objOut != null)
        {
            RunExec(objArgs, objOut, hostCtx);
            return true;
        }

        Dictionary<string, byte[]> binArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> binOut = ctx[2] as Dictionary<string, byte[]>;
        if (binArgs != null && binOut != null)
        {
            Dictionary<string, object> convertedArgs = new Dictionary<string, object>();
            foreach (KeyValuePair<string, byte[]> kv in binArgs) convertedArgs[kv.Key] = kv.Value;
            Dictionary<string, object> tmpOut = new Dictionary<string, object>();
            RunExec(convertedArgs, tmpOut, hostCtx);
            ConvertOutputToBytes(tmpOut, binOut);
            return true;
        }
        return false;
    }

    private void ClosePlugin()
    {
#if NET8_MODERN
        lock (_roslynLock)
        {
            if (_roslyn != null && _roslyn.Alc != null)
            {
                try { _roslyn.Alc.Unload(); } catch { }
            }
            _roslyn = null;
        }
#endif
    }

    private void RunExec(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string hostId = hostCtx != null ? ArgString(hostCtx, "host_id", "") : "";
        if (hostId.Length > 0) output["host_id"] = hostId;
        try
        {
#if NET8_MODERN
            ApplyOptionalIdleTtl(args);
            CheckRoslynIdleUnload();
#endif
            string action = ArgString(args, "action", "").Trim().ToLowerInvariant();
            if (action.Length == 0) action = "run";

            if (action == "compiler_status")
            {
                HandleCompilerStatus(output);
                return;
            }
            if (action == "compiler_install")
            {
                HandleCompilerInstall(args, output, hostCtx);
                return;
            }
            if (action == "compiler_uninstall")
            {
                HandleCompilerUninstall(output);
                return;
            }
            if (action == "compile")
            {
                HandleCompileOrRun(args, output, hostCtx, false);
                return;
            }
            if (action == "run")
            {
                HandleCompileOrRun(args, output, hostCtx, true);
                return;
            }
            SetErr(output, "invalid_action", "unsupported action: " + action);
        }
        catch (Exception ex)
        {
            SetErr(output, "snippet_error", DescribeError(ex));
        }
        finally
        {
            DotNetExecCommon.ReleaseOrphanBlobs(args, hostCtx);
            output["duration_ms"] = sw.ElapsedMilliseconds;
        }
    }

#if NET8_MODERN
    private void ApplyOptionalIdleTtl(Dictionary<string, object> args)
    {
        if (args == null || !args.ContainsKey("idle_ttl_ms")) return;
        long req = ArgLong(args, "idle_ttl_ms", -1L);
        if (req >= 0L)
        {
            lock (_roslynLock)
            {
                _roslynIdleTtlMs = req;
            }
        }
    }

    private void CheckRoslynIdleUnload()
    {
        RoslynAssemblyLoadContext toUnload = null;
        long now = DateTime.UtcNow.Ticks;
        lock (_roslynLock)
        {
            if (_roslyn != null && _roslynIdleTtlMs > 0L && _lastUsedUtcTicks > 0L)
            {
                long elapsedMs = (now - _lastUsedUtcTicks) / TimeSpan.TicksPerMillisecond;
                if (elapsedMs >= _roslynIdleTtlMs)
                {
                    toUnload = _roslyn.Alc;
                    _roslyn = null;
                }
            }
        }
        if (toUnload != null)
        {
            try { toUnload.Unload(); } catch { }
        }
    }
#endif

    private void HandleCompilerStatus(Dictionary<string, object> output)
    {
        output["ok"] = "1";
#if NET8_MODERN
        CheckRoslynIdleUnload();
        lock (_roslynLock)
        {
            bool installed = _roslyn != null;
            output["backend"] = "roslyn";
            output["installed"] = installed;
            output["compiler_version"] = installed ? (_roslyn.CompilerVersion ?? "") : "";
            output["assembly_count"] = installed ? _roslyn.AssemblyCount : 0;
            output["loaded_bytes"] = installed ? _roslyn.LoadedBytes : 0L;
            output["idle_ttl_ms"] = _roslynIdleTtlMs;
        }
#else
        bool avail = false;
        try { avail = CodeDomProvider.IsDefinedLanguage("CSharp"); } catch { avail = false; }
        output["backend"] = "codedom";
        output["installed"] = avail;
        output["compiler_version"] = Environment.Version.ToString();
        output["assembly_count"] = 0;
        output["loaded_bytes"] = 0L;
#endif
    }

    private void HandleCompilerInstall(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
#if !NET8_MODERN
        SetErr(output, "unsupported_runtime_mode", "Roslyn compiler_install is only used on .NET 8; .NET Framework/Mono uses built-in CodeDom");
        return;
#else
        string blobId = ArgString(args, "blob_id", "").Trim();
        byte[] packZip = null;
        if (blobId.Length > 0)
        {
            object blobBridge = hostCtx != null && hostCtx.ContainsKey("blob") ? hostCtx["blob"] : null;
            if (blobBridge == null)
            {
                SetErr(output, "connector_upgrade_required", "hostCtx blob bridge is unavailable on this connector");
                return;
            }
            object[] holder = new object[1];
            bool ok = false;
            try { ok = blobBridge.Equals(new object[] { "take", blobId, holder }); }
            catch { ok = false; }
            if (!ok || !(holder[0] is byte[]))
            {
                SetErr(output, "blob_not_found", "staged Roslyn pack blob not found: " + blobId);
                return;
            }
            packZip = (byte[])holder[0];
        }
        else
        {
            packZip = ArgBytes(args, "pack_bytes") ?? ArgBytes(args, "payload");
            if (packZip == null || packZip.Length == 0)
            {
                SetErr(output, "invalid_argument", "blob_id is required to install Roslyn pack");
                return;
            }
        }

        if (packZip.Length == 0 || packZip.Length > MaxRoslynPackBytes)
        {
            SetErr(output, "payload_too_large", "Roslyn pack exceeds size limit");
            return;
        }

        string expectedSha = ArgString(args, "sha256", "").Trim().ToLowerInvariant();
        if (expectedSha.Length > 0 && !string.Equals(expectedSha, Sha256Hex(packZip), StringComparison.OrdinalIgnoreCase))
        {
            SetErr(output, "digest_mismatch", "Roslyn pack sha256 mismatch");
            return;
        }

        Dictionary<string, byte[]> dlls = new Dictionary<string, byte[]>(StringComparer.OrdinalIgnoreCase);
        long totalUnpacked = 0;
        try
        {
            using (MemoryStream ms = new MemoryStream(packZip, false))
            using (ZipArchive zip = new ZipArchive(ms, ZipArchiveMode.Read, false))
            {
                if (zip.Entries.Count > MaxRoslynZipEntries)
                {
                    SetErr(output, "invalid_pack", "Roslyn pack exceeds max zip entry count");
                    return;
                }
                for (int i = 0; i < zip.Entries.Count; i++)
                {
                    ZipArchiveEntry entry = zip.Entries[i];
                    string fullName = entry.FullName ?? "";
                    if (fullName.Length == 0 || fullName.EndsWith("/", StringComparison.Ordinal) || fullName.EndsWith("\\", StringComparison.Ordinal))
                        continue;
                    if (fullName.IndexOf('\0') >= 0 || fullName.IndexOf("..", StringComparison.Ordinal) >= 0 || Path.IsPathRooted(fullName))
                    {
                        SetErr(output, "invalid_pack", "unsafe zip entry in Roslyn pack: " + fullName);
                        return;
                    }
                    if (!fullName.EndsWith(".dll", StringComparison.OrdinalIgnoreCase)) continue;
                    if (entry.Length < 0 || totalUnpacked + entry.Length > MaxRoslynUnpackedBytes)
                    {
                        SetErr(output, "invalid_pack", "Roslyn pack exceeds max unpacked byte limit");
                        return;
                    }
                    byte[] raw;
                    using (Stream es = entry.Open())
                    using (MemoryStream dst = new MemoryStream())
                    {
                        byte[] buf = new byte[16384];
                        int n;
                        while ((n = es.Read(buf, 0, buf.Length)) > 0)
                        {
                            totalUnpacked += n;
                            if (totalUnpacked > MaxRoslynUnpackedBytes)
                            {
                                SetErr(output, "invalid_pack", "Roslyn pack exceeded unpacked byte quota");
                                return;
                            }
                            dst.Write(buf, 0, n);
                        }
                        raw = dst.ToArray();
                    }
                    string simpleName = Path.GetFileNameWithoutExtension(fullName);
                    dlls[simpleName] = raw;
                }
            }
        }
        catch (Exception ex)
        {
            SetErr(output, "invalid_pack", "failed to unpack roslyn-net8.zip: " + DescribeError(ex));
            return;
        }

        if (!dlls.ContainsKey("Microsoft.CodeAnalysis") || !dlls.ContainsKey("Microsoft.CodeAnalysis.CSharp"))
        {
            SetErr(output, "invalid_pack", "Roslyn pack missing Microsoft.CodeAnalysis.dll or Microsoft.CodeAnalysis.CSharp.dll");
            return;
        }

        int packAssemblyCount = dlls.Count;
        RoslynAssemblyLoadContext newAlc = new RoslynAssemblyLoadContext(dlls);
        try
        {
            Assembly coreAsm = newAlc.LoadFromAssemblyName(new AssemblyName("Microsoft.CodeAnalysis"));
            Assembly csharpAsm = newAlc.LoadFromAssemblyName(new AssemblyName("Microsoft.CodeAnalysis.CSharp"));

            RoslynHandles handles = BindRoslynHandles(newAlc, coreAsm, csharpAsm, packAssemblyCount, totalUnpacked);

            RoslynAssemblyLoadContext prevAlc = null;
            lock (_roslynLock)
            {
                if (_roslyn != null) prevAlc = _roslyn.Alc;
                _roslyn = handles;
                _lastUsedUtcTicks = DateTime.UtcNow.Ticks;
            }
            if (prevAlc != null)
            {
                try { prevAlc.Unload(); } catch { }
            }

            output["ok"] = "1";
            output["backend"] = "roslyn";
            output["installed"] = true;
            output["compiler_version"] = handles.CompilerVersion;
            output["assembly_count"] = handles.AssemblyCount;
            output["loaded_bytes"] = handles.LoadedBytes;
        }
        catch (Exception ex)
        {
            try { newAlc.Unload(); } catch { }
            SetErr(output, "compiler_install_failed", DescribeError(ex));
        }
#endif
    }

    private void HandleCompilerUninstall(Dictionary<string, object> output)
    {
#if NET8_MODERN
        RoslynAssemblyLoadContext prevAlc = null;
        lock (_roslynLock)
        {
            if (_roslyn != null) prevAlc = _roslyn.Alc;
            _roslyn = null;
        }
        if (prevAlc != null)
        {
            try { prevAlc.Unload(); } catch { }
        }
        output["ok"] = "1";
        output["backend"] = "roslyn";
        output["uninstalled"] = prevAlc != null;
        output["installed"] = false;
#else
        output["ok"] = "1";
        output["backend"] = "codedom";
        output["uninstalled"] = false;
        bool avail = false;
        try { avail = CodeDomProvider.IsDefinedLanguage("CSharp"); } catch { }
        output["installed"] = avail;
#endif
    }

#if NET8_MODERN
    private static RoslynHandles BindRoslynHandles(RoslynAssemblyLoadContext alc, Assembly coreAsm, Assembly csharpAsm, int asmCount, long totalBytes)
    {
        Type syntaxTreeType = coreAsm.GetType("Microsoft.CodeAnalysis.SyntaxTree", true);
        Type metadataRefType = coreAsm.GetType("Microsoft.CodeAnalysis.MetadataReference", true);
        Type compilationType = coreAsm.GetType("Microsoft.CodeAnalysis.Compilation", true);
        Type outputKindType = coreAsm.GetType("Microsoft.CodeAnalysis.OutputKind", true);
        Type optLevelType = coreAsm.GetType("Microsoft.CodeAnalysis.OptimizationLevel", true);
        Type emitResultType = coreAsm.GetType("Microsoft.CodeAnalysis.Emit.EmitResult", true);
        Type diagType = coreAsm.GetType("Microsoft.CodeAnalysis.Diagnostic", true);
        Type locationType = coreAsm.GetType("Microsoft.CodeAnalysis.Location", true);
        Type lineSpanType = coreAsm.GetType("Microsoft.CodeAnalysis.FileLinePositionSpan", true);
        Type linePosType = coreAsm.GetType("Microsoft.CodeAnalysis.Text.LinePosition", true);

        Type csharpSyntaxTreeType = csharpAsm.GetType("Microsoft.CodeAnalysis.CSharp.CSharpSyntaxTree", true);
        Type csharpCompType = csharpAsm.GetType("Microsoft.CodeAnalysis.CSharp.CSharpCompilation", true);
        Type csharpOptsType = csharpAsm.GetType("Microsoft.CodeAnalysis.CSharp.CSharpCompilationOptions", true);

        MethodInfo parseText = null;
        MethodInfo[] stMethods = csharpSyntaxTreeType.GetMethods(BindingFlags.Public | BindingFlags.Static);
        for (int i = 0; i < stMethods.Length; i++)
        {
            if (stMethods[i].Name == "ParseText")
            {
                ParameterInfo[] ps = stMethods[i].GetParameters();
                if (ps.Length >= 1 && ps[0].ParameterType == typeof(string))
                {
                    parseText = stMethods[i];
                    break;
                }
            }
        }
        if (parseText == null) throw new MissingMethodException("CSharpSyntaxTree.ParseText");

        MethodInfo createComp = null;
        MethodInfo[] ccMethods = csharpCompType.GetMethods(BindingFlags.Public | BindingFlags.Static);
        for (int i = 0; i < ccMethods.Length; i++)
        {
            if (ccMethods[i].Name == "Create")
            {
                ParameterInfo[] ps = ccMethods[i].GetParameters();
                if (ps.Length == 4 && ps[0].ParameterType == typeof(string))
                {
                    createComp = ccMethods[i];
                    break;
                }
            }
        }
        if (createComp == null) throw new MissingMethodException("CSharpCompilation.Create");

        ConstructorInfo optsCtor = null;
        ConstructorInfo[] ctors = csharpOptsType.GetConstructors(BindingFlags.Public | BindingFlags.Instance);
        for (int i = 0; i < ctors.Length; i++)
        {
            ParameterInfo[] ps = ctors[i].GetParameters();
            if (ps.Length >= 1 && ps[0].ParameterType == outputKindType)
            {
                if (optsCtor == null || ps.Length > optsCtor.GetParameters().Length) optsCtor = ctors[i];
            }
        }
        if (optsCtor == null) throw new MissingMethodException("CSharpCompilationOptions..ctor");

        MethodInfo withOptLevel = csharpOptsType.GetMethod("WithOptimizationLevel", new Type[] { optLevelType });
        if (withOptLevel == null) throw new MissingMethodException("CSharpCompilationOptions.WithOptimizationLevel");

        MethodInfo createFromStream = null;
        MethodInfo[] mrMethods = metadataRefType.GetMethods(BindingFlags.Public | BindingFlags.Static);
        for (int i = 0; i < mrMethods.Length; i++)
        {
            if (mrMethods[i].Name == "CreateFromStream")
            {
                ParameterInfo[] ps = mrMethods[i].GetParameters();
                if (ps.Length >= 1 && ps[0].ParameterType == typeof(Stream))
                {
                    createFromStream = mrMethods[i];
                    break;
                }
            }
        }
        if (createFromStream == null) throw new MissingMethodException("MetadataReference.CreateFromStream");

        MethodInfo createFromFile = null;
        for (int i = 0; i < mrMethods.Length; i++)
        {
            if (mrMethods[i].Name == "CreateFromFile")
            {
                ParameterInfo[] ps = mrMethods[i].GetParameters();
                if (ps.Length >= 1 && ps[0].ParameterType == typeof(string))
                {
                    createFromFile = mrMethods[i];
                    break;
                }
            }
        }

        MethodInfo emitMethod = null;
        MethodInfo[] compMethods = compilationType.GetMethods(BindingFlags.Public | BindingFlags.Instance);
        for (int i = 0; i < compMethods.Length; i++)
        {
            if (compMethods[i].Name == "Emit")
            {
                ParameterInfo[] ps = compMethods[i].GetParameters();
                if (ps.Length >= 1 && ps[0].ParameterType == typeof(Stream))
                {
                    if (emitMethod == null || ps.Length < emitMethod.GetParameters().Length) emitMethod = compMethods[i];
                }
            }
        }
        if (emitMethod == null) throw new MissingMethodException("Compilation.Emit");

        MethodInfo diagGetMsg = diagType.GetMethod("GetMessage", new Type[] { typeof(IFormatProvider) })
            ?? diagType.GetMethod("GetMessage", Type.EmptyTypes);

        RoslynHandles h = new RoslynHandles();
        h.Alc = alc;
        Version ver = csharpAsm.GetName().Version;
        h.CompilerVersion = ver != null ? ver.ToString() : "4.8.0";
        h.AssemblyCount = asmCount;
        h.LoadedBytes = totalBytes;
        h.SyntaxTreeBaseType = syntaxTreeType;
        h.MetadataRefBaseType = metadataRefType;
        h.ParseTextMethod = parseText;
        h.CreateCompilationMethod = createComp;
        h.CompilationOptionsCtor = optsCtor;
        h.WithOptLevelMethod = withOptLevel;
        h.OutputKindDll = Enum.Parse(outputKindType, "DynamicallyLinkedLibrary");
        h.OptLevelRelease = Enum.Parse(optLevelType, "Release");
        h.CreateFromStreamMethod = createFromStream;
        h.CreateFromFileMethod = createFromFile;
        h.EmitMethod = emitMethod;
        h.EmitSuccessProp = emitResultType.GetProperty("Success");
        h.EmitDiagnosticsProp = emitResultType.GetProperty("Diagnostics");
        h.DiagSeverityProp = diagType.GetProperty("Severity");
        h.DiagIdProp = diagType.GetProperty("Id");
        h.DiagGetMessageMethod = diagGetMsg;
        h.DiagLocationProp = diagType.GetProperty("Location");
        h.LocGetLineSpanMethod = locationType.GetMethod("GetLineSpan", Type.EmptyTypes);
        h.SpanStartLinePosProp = lineSpanType.GetProperty("StartLinePosition");
        h.LinePosLineProp = linePosType.GetProperty("Line");
        h.LinePosCharProp = linePosType.GetProperty("Character");

        List<object> baseBclRefs = new List<object>();
        HashSet<string> baseBclNames = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        if (createFromFile != null)
        {
            string coreDir = Path.GetDirectoryName(typeof(object).Assembly.Location) ?? "";
            string tpa = AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string;
            if (!string.IsNullOrEmpty(tpa) && !string.IsNullOrEmpty(coreDir))
            {
                string[] entries = tpa.Split(Path.PathSeparator);
                for (int i = 0; i < entries.Length; i++)
                {
                    string p = entries[i];
                    if (string.IsNullOrEmpty(p) || !File.Exists(p)) continue;
                    string dir = Path.GetDirectoryName(p) ?? "";
                    if (!string.Equals(dir, coreDir, StringComparison.OrdinalIgnoreCase)) continue;
                    string fn = Path.GetFileName(p);
                    if (string.IsNullOrEmpty(fn) || baseBclNames.Contains(fn)) continue;
                    try
                    {
                        object mr = InvokeStaticWithDefaults(createFromFile, new object[] { p });
                        if (mr != null)
                        {
                            baseBclNames.Add(fn);
                            baseBclRefs.Add(mr);
                        }
                    }
                    catch { }
                }
            }
        }
        h.BaseBclMetadataRefs = baseBclRefs.ToArray();
        h.BaseBclFileNames = baseBclNames;
        return h;
    }
#endif

    private void HandleCompileOrRun(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx, bool executeAfterCompile)
    {
#if NET8_MODERN
        output["backend"] = "roslyn";
#else
        output["backend"] = "codedom";
#endif
        if (executeAfterCompile && !IsDynamicCodeSupported())
        {
            SetErr(output, "unsupported_runtime_mode", "dynamic code execution is not supported in this runtime");
            return;
        }

#if NET8_MODERN
        RoslynHandles roslyn;
        lock (_roslynLock)
        {
            roslyn = _roslyn;
            if (roslyn != null) _lastUsedUtcTicks = DateTime.UtcNow.Ticks;
        }
        if (roslyn == null)
        {
            SetErr(output, "compiler_unavailable", "Roslyn compiler pack is not installed; run compiler_install first");
            return;
        }
#else
        bool codeDomAvail = false;
        try { codeDomAvail = CodeDomProvider.IsDefinedLanguage("CSharp"); } catch { }
        if (!codeDomAvail)
        {
            SetErr(output, "compiler_unavailable", "CSharp CodeDomProvider is unavailable in this runtime");
            return;
        }
#endif

        string source = ArgString(args, "source", "");
        if (source.Length == 0) source = ArgString(args, "code", "");
        if (source.Trim().Length == 0)
        {
            SetErr(output, "invalid_argument", "source is required");
            return;
        }
        int sourceBytes = Encoding.UTF8.GetByteCount(source);
        if (sourceBytes > MaxSourceBytes)
        {
            SetErr(output, "source_too_large", "source exceeds 64 KiB limit (" + sourceBytes + " bytes)");
            return;
        }

        string mode = ArgString(args, "mode", "body").Trim().ToLowerInvariant();
        if (mode != "body" && mode != "class")
        {
            SetErr(output, "invalid_argument", "unsupported mode: " + mode + " (expected body or class)");
            return;
        }

        List<string> imports = ParseStringList(args, "imports");
        string requestedEntryClass = ArgString(args, "entry_class", "").Trim();
        if (requestedEntryClass.Length == 0) requestedEntryClass = ArgString(args, "class_name", "").Trim();
        string requestedMethod = ArgString(args, "method", "").Trim();
        bool allowDefaultToString = ArgBool(args, "allow_default_to_string", false);
        bool includeAppRefs = ArgBool(args, "include_app_references", false);
        string allowedRootsRaw = ExtractAllowedRoots(args);

        int compileTimeoutMs = Clamp(ArgInt(args, "compile_timeout_ms", DefaultCompileTimeoutMs), MinTimeoutMs, MaxCompileTimeoutMs);
        int execTimeoutMs = Clamp(ArgInt(args, "timeout_ms", DefaultExecTimeoutMs), MinTimeoutMs, MaxExecTimeoutMs);

        Dictionary<string, object> services = hostCtx != null && hostCtx.ContainsKey("services") ? hostCtx["services"] as Dictionary<string, object> : null;
        List<string> refTokens = ParseStringList(args, "references");
        List<string> bundleIds = new List<string>();
        List<byte[]> memoryRefBytes = new List<byte[]>();
        List<string> compileDiskRefPaths = new List<string>();
        Dictionary<string, byte[]> userRefBytes = new Dictionary<string, byte[]>(StringComparer.OrdinalIgnoreCase);

        if (!ResolveReferences(refTokens, includeAppRefs, allowedRootsRaw, services, bundleIds, memoryRefBytes, compileDiskRefPaths, userRefBytes, output))
        {
            return;
        }

        WrappedSource wrapped = WrapSnippetSource(mode, source, imports);

        string tempCompileDir = null;
#if !NET8_MODERN
        tempCompileDir = PrepareCodeDomTempDir(args, allowedRootsRaw, output);
        if (tempCompileDir == null) return;
#endif

        string effectiveAsmName = SanitizeAssemblyName(ArgString(args, "assembly_name", ""));
        if (string.IsNullOrEmpty(effectiveAsmName) || effectiveAsmName == "." || effectiveAsmName == ".." || effectiveAsmName.IndexOf("..", StringComparison.Ordinal) >= 0)
        {
            effectiveAsmName = "NoOneSnippet_" + RandomHex(4);
        }

        if (Interlocked.CompareExchange(ref _hungThreads, 0, 0) >= DotNetExecCommon.MaxHungThreads)
        {
            if (!string.IsNullOrEmpty(tempCompileDir)) DeleteDirSafe(tempCompileDir);
            SetErr(output, "too_many_active_executions", "too many hung executions active");
            return;
        }

        CompileResultData compileResult = null;
        Stopwatch compileSw = Stopwatch.StartNew();
        CompileWorkState cState = new CompileWorkState();
        cState.Owner = this;
        cState.FullSource = wrapped.FullSource;
        cState.HeaderLines = wrapped.HeaderLines;
        cState.UserLines = wrapped.UserLines;
        cState.AssemblyName = effectiveAsmName;
        cState.MemoryRefBytes = memoryRefBytes;
        cState.DiskRefPaths = compileDiskRefPaths;
        cState.TempDir = tempCompileDir;
        cState.TempDirRefs = string.IsNullOrEmpty(tempCompileDir) ? 0 : 2;
        cState.DoneEvent = new ManualResetEvent(false);

        bool compileStarted = false;
        try
        {
            Thread cThread = new Thread(RunCompileWorker);
            cThread.IsBackground = true;
            cThread.Start(cState);
            compileStarted = true;

            if (!cState.DoneEvent.WaitOne(compileTimeoutMs, false))
            {
                Interlocked.Increment(ref _hungThreads);
                if (Interlocked.CompareExchange(ref cState.CompletionState, 2, 0) == 1)
                {
                    Interlocked.Decrement(ref _hungThreads);
                }
                output["compile_ms"] = compileSw.ElapsedMilliseconds;
                SetErr(output, "compile_timeout", "compilation timed out after " + compileTimeoutMs + "ms");
                return;
            }
            compileResult = cState.Result;
        }
        finally
        {
            if (compileStarted)
            {
                DotNetExecCommon.DualCloseEvent(ref cState.DoneEvent, ref cState.DoneEventClosed);
                ReleaseCompileTempDir(cState);
            }
            else
            {
                DotNetExecCommon.CloseEventImmediate(ref cState.DoneEvent);
                if (!string.IsNullOrEmpty(tempCompileDir)) DeleteDirSafe(tempCompileDir);
            }
        }
        output["compile_ms"] = compileSw.ElapsedMilliseconds;

        if (compileResult == null)
        {
            SetErr(output, "compiler_exec_failed", "compilation produced no result");
            return;
        }

        List<object> diagOut = FormatDiagnostics(compileResult.Diagnostics);
        output["diagnostics"] = diagOut;
        output["error_count"] = compileResult.ErrorCount;
        output["warning_count"] = compileResult.WarningCount;
        output["user_line_offset"] = wrapped.HeaderLines;
        output["mode"] = mode;

        if (!compileResult.Success)
        {
            string errCode = !string.IsNullOrEmpty(compileResult.ErrorCode) ? compileResult.ErrorCode : "compile_failed";
            string errMsg = !string.IsNullOrEmpty(compileResult.ErrorMessage) ? compileResult.ErrorMessage : SummarizeCompileFailure(compileResult.Diagnostics);
            SetErr(output, errCode, errMsg);
            return;
        }

        byte[] emitted = compileResult.EmittedBytes;
        if (emitted == null || emitted.Length == 0)
        {
            SetErr(output, "compile_failed", "compiler emitted empty assembly");
            return;
        }
        if (emitted.Length > MaxEmittedAssemblyBytes)
        {
            SetErr(output, "artifact_too_large", "emitted assembly exceeds 256 KiB limit (" + emitted.Length + " bytes)");
            return;
        }

        string shaHex = Sha256Hex(emitted);
        string finalAsmName = !string.IsNullOrEmpty(compileResult.AssemblyName) ? compileResult.AssemblyName : effectiveAsmName;
        string entryClass = mode == "body" ? wrapped.EntryClassName : requestedEntryClass;
        output["assembly_name"] = finalAsmName;
        output["entry_class"] = entryClass;
        output["size_bytes"] = emitted.Length;
        output["sha256"] = shaHex;

        if (!executeAfterCompile)
        {
            output["ok"] = "1";
            output["assembly_bytes"] = emitted;
            return;
        }

        string[] sArgs = ParseSnippetArgs(args);
        Dictionary<string, string> sParams = ParseSnippetParams(args);
        bool captureConsole = ArgBool(args, "capture_console", false);

        Stopwatch execSw = Stopwatch.StartNew();
        ExecuteCompiledSnippet(
            emitted,
            mode,
            entryClass,
            requestedMethod,
            allowDefaultToString,
            sArgs,
            sParams,
            bundleIds,
            userRefBytes,
            services,
            hostCtx,
            captureConsole,
            execTimeoutMs,
            output);
        output["exec_ms"] = execSw.ElapsedMilliseconds;
    }

    private static void ReleaseCompileTempDir(CompileWorkState st)
    {
        if (st == null || string.IsNullOrEmpty(st.TempDir)) return;
        if (Interlocked.Decrement(ref st.TempDirRefs) == 0)
        {
            DeleteDirSafe(st.TempDir);
        }
    }

#if NET8_MODERN
    private void RunCompileWorker(object rawState)
    {
        CompileWorkState st = (CompileWorkState)rawState;
        try
        {
            RoslynHandles roslyn;
            lock (_roslynLock) { roslyn = _roslyn; }
            st.Result = CompileWithRoslyn(roslyn, st.FullSource, st.HeaderLines, st.UserLines, st.AssemblyName, st.MemoryRefBytes, st.DiskRefPaths);
        }
        catch (Exception ex)
        {
            CompileResultData err = new CompileResultData();
            err.Success = false;
            err.ErrorCode = "compiler_exec_failed";
            err.ErrorMessage = DescribeError(ex);
            err.Diagnostics = new List<DiagItem>();
            st.Result = err;
        }
        finally
        {
            if (Interlocked.CompareExchange(ref st.CompletionState, 1, 0) == 2 && st.Owner != null)
            {
                Interlocked.Decrement(ref st.Owner._hungThreads);
            }
            ManualResetEvent ev = st.DoneEvent;
            if (ev != null) { try { ev.Set(); } catch { } }
            DotNetExecCommon.DualCloseEvent(ref st.DoneEvent, ref st.DoneEventClosed);
            ReleaseCompileTempDir(st);
        }
    }
#else
    private static void RunCompileWorker(object rawState)
    {
        CompileWorkState st = (CompileWorkState)rawState;
        try
        {
            st.Result = CompileWithCodeDom(st.FullSource, st.HeaderLines, st.UserLines, st.AssemblyName, st.MemoryRefBytes, st.DiskRefPaths, st.TempDir);
        }
        catch (Exception ex)
        {
            CompileResultData err = new CompileResultData();
            err.Success = false;
            err.ErrorCode = "compiler_exec_failed";
            err.ErrorMessage = DescribeError(ex);
            err.Diagnostics = new List<DiagItem>();
            st.Result = err;
        }
        finally
        {
            if (Interlocked.CompareExchange(ref st.CompletionState, 1, 0) == 2 && st.Owner != null)
            {
                Interlocked.Decrement(ref st.Owner._hungThreads);
            }
            ManualResetEvent ev = st.DoneEvent;
            if (ev != null) { try { ev.Set(); } catch { } }
            DotNetExecCommon.DualCloseEvent(ref st.DoneEvent, ref st.DoneEventClosed);
            ReleaseCompileTempDir(st);
        }
    }
#endif

    private bool ResolveReferences(
        List<string> refTokens,
        bool includeAppRefs,
        string allowedRootsRaw,
        Dictionary<string, object> services,
        List<string> bundleIds,
        List<byte[]> memoryRefBytes,
        List<string> compileDiskRefPaths,
        Dictionary<string, byte[]> userRefBytes,
        Dictionary<string, object> output)
    {
        Dictionary<string, bool> seenPaths = new Dictionary<string, bool>(StringComparer.OrdinalIgnoreCase);

#if NET8_MODERN
        RoslynHandles curRoslyn;
        lock (_roslynLock) { curRoslyn = _roslyn; }
        bool hasCachedBaseBcl = curRoslyn != null && curRoslyn.BaseBclMetadataRefs != null && curRoslyn.BaseBclMetadataRefs.Length > 0;
        if (hasCachedBaseBcl && curRoslyn.BaseBclFileNames != null)
        {
            foreach (string fn in curRoslyn.BaseBclFileNames)
            {
                seenPaths[fn] = true;
            }
        }
        string coreDir = Path.GetDirectoryName(typeof(object).Assembly.Location) ?? "";
        string tpa = AppContext.GetData("TRUSTED_PLATFORM_ASSEMBLIES") as string;
        if (!string.IsNullOrEmpty(tpa) && (includeAppRefs || !hasCachedBaseBcl))
        {
            string[] entries = tpa.Split(Path.PathSeparator);
            for (int i = 0; i < entries.Length; i++)
            {
                string p = entries[i];
                if (string.IsNullOrEmpty(p) || !File.Exists(p)) continue;
                if (!includeAppRefs && !string.IsNullOrEmpty(coreDir))
                {
                    string dir = Path.GetDirectoryName(p) ?? "";
                    if (!string.Equals(dir, coreDir, StringComparison.OrdinalIgnoreCase)) continue;
                }
                string fn = Path.GetFileName(p);
                if (!seenPaths.ContainsKey(fn))
                {
                    seenPaths[fn] = true;
                    compileDiskRefPaths.Add(p);
                }
            }
        }
        if (includeAppRefs)
        {
            Assembly[] loaded = AppDomain.CurrentDomain.GetAssemblies();
            for (int i = 0; i < loaded.Length; i++)
            {
                try
                {
                    if (loaded[i].IsDynamic) continue;
                    string loc = loaded[i].Location;
                    if (string.IsNullOrEmpty(loc) || !File.Exists(loc)) continue;
                    string fn = Path.GetFileName(loc);
                    if (!seenPaths.ContainsKey(fn))
                    {
                        seenPaths[fn] = true;
                        compileDiskRefPaths.Add(loc);
                    }
                }
                catch { }
            }
        }
#else
        string[] baseRefs = new string[] { "System.dll", "System.Core.dll", "System.Data.dll", "System.Xml.dll" };
        for (int i = 0; i < baseRefs.Length; i++)
        {
            seenPaths[baseRefs[i]] = true;
            compileDiskRefPaths.Add(baseRefs[i]);
        }
        if (Environment.Version.Major >= 4)
        {
            seenPaths["Microsoft.CSharp.dll"] = true;
            compileDiskRefPaths.Add("Microsoft.CSharp.dll");
        }
        if (includeAppRefs)
        {
            Assembly[] loaded = AppDomain.CurrentDomain.GetAssemblies();
            for (int i = 0; i < loaded.Length; i++)
            {
                try
                {
                    string loc = loaded[i].Location;
                    if (string.IsNullOrEmpty(loc) || !File.Exists(loc)) continue;
                    string fn = Path.GetFileName(loc);
                    if (!seenPaths.ContainsKey(fn))
                    {
                        seenPaths[fn] = true;
                        compileDiskRefPaths.Add(loc);
                    }
                }
                catch { }
            }
        }
#endif

        for (int i = 0; i < refTokens.Count; i++)
        {
            string token = refTokens[i].Trim();
            if (token.Length == 0) continue;
            if (token.StartsWith("bnd_", StringComparison.OrdinalIgnoreCase))
            {
                if (services == null)
                {
                    SetErr(output, "connector_upgrade_required", "hostCtx services registry unavailable for bundle reference");
                    return false;
                }
                object svc;
                lock (services) { services.TryGetValue("bundle:" + token, out svc); }
                if (svc == null)
                {
                    SetErr(output, "bundle_not_found", "bundle handle not found: " + token);
                    return false;
                }
                if (HasAllowedRoots(allowedRootsRaw))
                {
                    bool allowed = false;
                    try { allowed = svc.Equals(new object[] { "check_allowed_roots", allowedRootsRaw }); }
                    catch { allowed = false; }
                    if (!allowed)
                    {
                        SetErr(output, "path_not_allowed", "bundle path outside allowed_roots: " + token);
                        return false;
                    }
                }
                object[] listHolder = new object[1];
                bool ok = false;
                try { ok = svc.Equals(new object[] { "list_assembly_bytes", listHolder }); }
                catch { ok = false; }
                if (!ok)
                {
                    SetErr(output, "bundle_not_found", "failed to resolve bundle assemblies: " + token);
                    return false;
                }
                bundleIds.Add(token);
                List<byte[]> bList = listHolder[0] as List<byte[]>;
                if (bList != null)
                {
                    for (int b = 0; b < bList.Count; b++)
                    {
                        if (bList[b] != null && bList[b].Length > 0) memoryRefBytes.Add(bList[b]);
                    }
                }
                else
                {
                    byte[][] bArr = listHolder[0] as byte[][];
                    if (bArr != null)
                    {
                        for (int b = 0; b < bArr.Length; b++)
                        {
                            if (bArr[b] != null && bArr[b].Length > 0) memoryRefBytes.Add(bArr[b]);
                        }
                    }
                }
            }
            else
            {
                string canon = ResolveReferencePath(token, allowedRootsRaw, output);
                if (canon == null) return false;
                if (!File.Exists(canon))
                {
                    SetErr(output, "file_not_found", "reference assembly not found: " + canon);
                    return false;
                }
                try
                {
                    byte[] raw = File.ReadAllBytes(canon);
                    string simpleName = "";
                    try { simpleName = AssemblyName.GetAssemblyName(canon).Name ?? ""; } catch { }
                    if (string.IsNullOrEmpty(simpleName)) simpleName = Path.GetFileNameWithoutExtension(canon);
                    if (!string.IsNullOrEmpty(simpleName) && !userRefBytes.ContainsKey(simpleName))
                    {
                        userRefBytes[simpleName] = raw;
                    }
#if NET8_MODERN
                    memoryRefBytes.Add(raw);
#else
                    string fn = Path.GetFileName(canon);
                    if (!seenPaths.ContainsKey(fn))
                    {
                        seenPaths[fn] = true;
                        compileDiskRefPaths.Add(canon);
                    }
#endif
                }
                catch (Exception ex)
                {
                    SetErr(output, "io_error", "failed to read reference " + canon + ": " + DescribeError(ex));
                    return false;
                }
            }
        }
        return true;
    }

#if NET8_MODERN
    private static CompileResultData CompileWithRoslyn(
        RoslynHandles h,
        string fullSource,
        int headerLines,
        int userLines,
        string requestedAsmName,
        List<byte[]> memoryRefBytes,
        List<string> diskRefPaths)
    {
        CompileResultData res = new CompileResultData();
        res.Diagnostics = new List<DiagItem>();

        object tree = InvokeStaticWithDefaults(h.ParseTextMethod, new object[] { fullSource });

        List<object> metaRefs = new List<object>();
        if (h.BaseBclMetadataRefs != null)
        {
            for (int i = 0; i < h.BaseBclMetadataRefs.Length; i++)
            {
                metaRefs.Add(h.BaseBclMetadataRefs[i]);
            }
        }
        for (int i = 0; i < diskRefPaths.Count; i++)
        {
            if (h.CreateFromFileMethod != null)
            {
                metaRefs.Add(InvokeStaticWithDefaults(h.CreateFromFileMethod, new object[] { diskRefPaths[i] }));
            }
        }
        for (int i = 0; i < memoryRefBytes.Count; i++)
        {
            using (MemoryStream refStream = new MemoryStream(memoryRefBytes[i], false))
            {
                metaRefs.Add(InvokeStaticWithDefaults(h.CreateFromStreamMethod, new object[] { refStream }));
            }
        }

        Array treesArr = Array.CreateInstance(h.SyntaxTreeBaseType, 1);
        treesArr.SetValue(tree, 0);
        Array refsArr = Array.CreateInstance(h.MetadataRefBaseType, metaRefs.Count);
        for (int i = 0; i < metaRefs.Count; i++) refsArr.SetValue(metaRefs[i], i);

        object compOpts = InvokeCtorWithDefaults(h.CompilationOptionsCtor, h.OutputKindDll);
        compOpts = h.WithOptLevelMethod.Invoke(compOpts, new object[] { h.OptLevelRelease });

        string asmName = !string.IsNullOrEmpty(requestedAsmName) ? requestedAsmName : ("NoOneSnippet_" + RandomHex(4));
        res.AssemblyName = asmName;
        object compilation = h.CreateCompilationMethod.Invoke(null, new object[] { asmName, treesArr, refsArr, compOpts });

        using (MemoryStream peStream = new MemoryStream())
        {
            object emitResult = InvokeInstanceWithDefaults(h.EmitMethod, compilation, new object[] { peStream });
            bool success = (bool)h.EmitSuccessProp.GetValue(emitResult, null);
            IEnumerable diags = h.EmitDiagnosticsProp.GetValue(emitResult, null) as IEnumerable;
            if (diags != null)
            {
                foreach (object d in diags)
                {
                    if (d == null) continue;
                    string sevStr = Convert.ToString(h.DiagSeverityProp.GetValue(d, null), CultureInfo.InvariantCulture) ?? "";
                    string sevLower = sevStr.Trim().ToLowerInvariant();
                    if (sevLower == "hidden") continue;
                    if (sevLower == "error") res.ErrorCount++;
                    else if (sevLower == "warning") res.WarningCount++;

                    string code = Convert.ToString(h.DiagIdProp.GetValue(d, null), CultureInfo.InvariantCulture) ?? "";
                    string msg = h.DiagGetMessageMethod != null
                        ? (h.DiagGetMessageMethod.GetParameters().Length == 1
                            ? Convert.ToString(h.DiagGetMessageMethod.Invoke(d, new object[] { CultureInfo.InvariantCulture }), CultureInfo.InvariantCulture)
                            : Convert.ToString(h.DiagGetMessageMethod.Invoke(d, null), CultureInfo.InvariantCulture))
                        : "";

                    int line = 0;
                    int col = 0;
                    try
                    {
                        object loc = h.DiagLocationProp.GetValue(d, null);
                        object span = loc != null ? h.LocGetLineSpanMethod.Invoke(loc, null) : null;
                        object startPos = span != null ? h.SpanStartLinePosProp.GetValue(span, null) : null;
                        if (startPos != null)
                        {
                            line = (int)h.LinePosLineProp.GetValue(startPos, null) + 1;
                            col = (int)h.LinePosCharProp.GetValue(startPos, null) + 1;
                        }
                    }
                    catch { }

                    DiagItem item = new DiagItem();
                    item.Line = line;
                    item.UserLine = (line > headerLines && line <= headerLines + userLines) ? (line - headerLines) : 0;
                    item.Column = col;
                    item.Severity = sevLower;
                    item.Code = code;
                    item.Message = msg ?? "";
                    res.Diagnostics.Add(item);
                }
            }
            res.Success = success;
            if (success) res.EmittedBytes = peStream.ToArray();
        }
        return res;
    }

    private static object InvokeStaticWithDefaults(MethodInfo method, object[] prefixArgs)
    {
        ParameterInfo[] ps = method.GetParameters();
        object[] args = new object[ps.Length];
        for (int i = 0; i < ps.Length; i++)
        {
            args[i] = i < prefixArgs.Length ? prefixArgs[i] : (ps[i].HasDefaultValue ? ps[i].DefaultValue : GetTypeDefault(ps[i].ParameterType));
        }
        return method.Invoke(null, args);
    }

    private static object InvokeInstanceWithDefaults(MethodInfo method, object target, object[] prefixArgs)
    {
        ParameterInfo[] ps = method.GetParameters();
        object[] args = new object[ps.Length];
        for (int i = 0; i < ps.Length; i++)
        {
            args[i] = i < prefixArgs.Length ? prefixArgs[i] : (ps[i].HasDefaultValue ? ps[i].DefaultValue : GetTypeDefault(ps[i].ParameterType));
        }
        return method.Invoke(target, args);
    }

    private static object InvokeCtorWithDefaults(ConstructorInfo ctor, object firstArg)
    {
        ParameterInfo[] ps = ctor.GetParameters();
        object[] args = new object[ps.Length];
        args[0] = firstArg;
        for (int i = 1; i < ps.Length; i++)
        {
            args[i] = ps[i].HasDefaultValue ? ps[i].DefaultValue : GetTypeDefault(ps[i].ParameterType);
        }
        return ctor.Invoke(args);
    }

    private static object GetTypeDefault(Type t)
    {
        return t.IsValueType ? Activator.CreateInstance(t) : null;
    }
#else
    private static string PrepareCodeDomTempDir(Dictionary<string, object> args, string allowedRootsRaw, Dictionary<string, object> output)
    {
        string baseTemp = ArgString(args, "temp_dir", "").Trim();
        if (baseTemp.Length == 0) baseTemp = ArgString(args, "staging_dir", "").Trim();
        if (baseTemp.Length == 0) baseTemp = Path.GetTempPath();

        if (HasAllowedRoots(allowedRootsRaw))
        {
            string canon = CanonicalizeWithinAllowedRoots(baseTemp, allowedRootsRaw);
            if (canon == null)
            {
                SetErr(output, "path_not_allowed", "compile temp dir outside allowed_roots: " + baseTemp);
                return null;
            }
            baseTemp = canon;
        }

        string canonBase = CanonicalizePath(baseTemp) ?? Path.GetFullPath(baseTemp);
        string leaf = "noone-snip-" + RandomHex(12);
        string workDir = Path.Combine(canonBase, leaf);
        try
        {
            if (Directory.Exists(workDir) || File.Exists(workDir))
            {
                SetErr(output, "compiler_temp_unavailable", "temp directory already exists: " + workDir);
                return null;
            }
            Directory.CreateDirectory(workDir);
            if (Path.DirectorySeparatorChar != '\\')
            {
                try { PosixChmod(workDir, 448); } catch { }
            }
            FileAttributes attrs = File.GetAttributes(workDir);
            if ((attrs & FileAttributes.ReparsePoint) != 0)
            {
                SetErr(output, "compiler_temp_unavailable", "temp directory is a reparse point/symlink");
                return null;
            }
            string canonWork = CanonicalizePath(workDir);
            string expectedCanon = TrimTrailingPathSep(Path.Combine(TrimTrailingPathSep(canonBase), leaf));
            StringComparison cmp = Path.DirectorySeparatorChar == '\\' ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
            if (canonWork == null || !string.Equals(TrimTrailingPathSep(canonWork), expectedCanon, cmp))
            {
                SetErr(output, "compiler_temp_unavailable", "temp directory canonical path mismatch");
                return null;
            }
            string probe = Path.Combine(workDir, ".probe");
            File.WriteAllBytes(probe, new byte[] { 1 });
            File.Delete(probe);
            return workDir;
        }
        catch (Exception ex)
        {
            DeleteDirSafe(workDir);
            SetErr(output, "compiler_temp_unavailable", "temp directory unavailable for CodeDom compilation: " + DescribeError(ex));
            return null;
        }
    }

    private static CompileResultData CompileWithCodeDom(
        string fullSource,
        int headerLines,
        int userLines,
        string requestedAsmName,
        List<byte[]> memoryRefBytes,
        List<string> diskRefPaths,
        string tempDir)
    {
        CompileResultData res = new CompileResultData();
        res.Diagnostics = new List<DiagItem>();

        string asmName = !string.IsNullOrEmpty(requestedAsmName) ? requestedAsmName : ("NoOneSnippet_" + RandomHex(4));
        res.AssemblyName = asmName;
        string outDll = Path.Combine(tempDir, asmName + ".dll");
        CSharpCodeProvider provider = null;
        try
        {
            provider = new CSharpCodeProvider();
            CompilerParameters cp = new CompilerParameters();
            cp.GenerateExecutable = false;
            cp.GenerateInMemory = false;
            cp.OutputAssembly = outDll;
            cp.IncludeDebugInformation = false;
            cp.CompilerOptions = "/optimize+";
            cp.TempFiles = new TempFileCollection(tempDir, false);
            for (int i = 0; i < diskRefPaths.Count; i++)
            {
                cp.ReferencedAssemblies.Add(diskRefPaths[i]);
            }
            for (int i = 0; i < memoryRefBytes.Count; i++)
            {
                string tmpRef = Path.Combine(tempDir, "ref_" + i + ".dll");
                File.WriteAllBytes(tmpRef, memoryRefBytes[i]);
                cp.ReferencedAssemblies.Add(tmpRef);
            }

            CompilerResults cr = provider.CompileAssemblyFromSource(cp, fullSource);
            bool hasErrors = false;
            for (int i = 0; i < cr.Errors.Count; i++)
            {
                CompilerError ce = cr.Errors[i];
                if (!ce.IsWarning) hasErrors = true;
                if (ce.IsWarning) res.WarningCount++;
                else res.ErrorCount++;

                DiagItem item = new DiagItem();
                item.Line = ce.Line;
                item.UserLine = (ce.Line > headerLines && ce.Line <= headerLines + userLines) ? (ce.Line - headerLines) : 0;
                item.Column = ce.Column;
                item.Severity = ce.IsWarning ? "warning" : "error";
                item.Code = ce.ErrorNumber ?? "";
                item.Message = ce.ErrorText ?? "";
                res.Diagnostics.Add(item);
            }

            res.Success = !hasErrors && !cr.Errors.HasErrors && File.Exists(outDll);
            if (res.Success)
            {
                res.EmittedBytes = File.ReadAllBytes(outDll);
            }
        }
        catch (Exception ex)
        {
            res.Success = false;
            res.ErrorCode = "compiler_exec_failed";
            res.ErrorMessage = DescribeError(ex);
        }
        finally
        {
            if (provider != null) try { provider.Dispose(); } catch { }
            try { if (File.Exists(outDll)) File.Delete(outDll); } catch { }
        }
        return res;
    }
#endif

    private static WrappedSource WrapSnippetSource(string mode, string source, List<string> userImports)
    {
        List<string> allImports = new List<string>();
        allImports.Add("System");
        allImports.Add("System.Collections.Generic");
        allImports.Add("System.IO");
        allImports.Add("System.Text");
        if (userImports != null)
        {
            for (int i = 0; i < userImports.Count; i++)
            {
                string imp = userImports[i].Trim();
                if (imp.StartsWith("using ", StringComparison.Ordinal)) imp = imp.Substring(6).Trim();
                if (imp.EndsWith(";", StringComparison.Ordinal)) imp = imp.Substring(0, imp.Length - 1).Trim();
                if (imp.Length > 0 && !allImports.Contains(imp)) allImports.Add(imp);
            }
        }

        int userLines = CountLines(source);
        StringBuilder sb = new StringBuilder();

        if (mode == "class")
        {
            int headerLines = 0;
            if (userImports != null && userImports.Count > 0)
            {
                for (int i = 0; i < userImports.Count; i++)
                {
                    string imp = userImports[i].Trim();
                    if (imp.StartsWith("using ", StringComparison.Ordinal)) imp = imp.Substring(6).Trim();
                    if (imp.EndsWith(";", StringComparison.Ordinal)) imp = imp.Substring(0, imp.Length - 1).Trim();
                    if (imp.Length > 0)
                    {
                        sb.Append("using ").Append(imp).Append(";\n");
                        headerLines++;
                    }
                }
            }
            sb.Append(source);
            WrappedSource w = new WrappedSource();
            w.FullSource = sb.ToString();
            w.HeaderLines = headerLines;
            w.UserLines = userLines;
            w.EntryClassName = "";
            return w;
        }

        string className = "NoOneSnippetBody_" + RandomHex(3);
        int hLines = 0;
        for (int i = 0; i < allImports.Count; i++)
        {
            sb.Append("using ").Append(allImports[i]).Append(";\n");
            hLines++;
        }
        sb.Append("public sealed class ").Append(className).Append("\n"); hLines++;
        sb.Append("{\n"); hLines++;
        sb.Append("    private readonly StringBuilder _nooneBuf = new StringBuilder();\n"); hLines++;
        sb.Append("    public string[] Args;\n"); hLines++;
        sb.Append("    public Dictionary<string, string> Params;\n"); hLines++;
        sb.Append("    public void Print(object value) { if (value != null) _nooneBuf.Append(value.ToString()); }\n"); hLines++;
        sb.Append("    public void Println(object value) { if (value != null) _nooneBuf.Append(value.ToString()); _nooneBuf.Append('\\n'); }\n"); hLines++;
        sb.Append("    public void Println() { _nooneBuf.Append('\\n'); }\n"); hLines++;
        sb.Append("    public string __NoOneDrainOutput() { return _nooneBuf.ToString(); }\n"); hLines++;
        sb.Append("    public object __NoOneRun()\n"); hLines++;
        sb.Append("    {\n"); hLines++;
        sb.Append(source);
        if (!source.EndsWith("\n", StringComparison.Ordinal)) sb.Append('\n');
        sb.Append("        return null;\n");
        sb.Append("    }\n");
        sb.Append("}\n");

        WrappedSource wb = new WrappedSource();
        wb.FullSource = sb.ToString();
        wb.HeaderLines = hLines;
        wb.UserLines = userLines;
        wb.EntryClassName = className;
        return wb;
    }

    private void ExecuteCompiledSnippet(
        byte[] assemblyBytes,
        string mode,
        string entryClass,
        string requestedMethod,
        bool allowDefaultToString,
        string[] snippetArgs,
        Dictionary<string, string> snippetParams,
        List<string> bundleIds,
        Dictionary<string, byte[]> userRefBytes,
        Dictionary<string, object> services,
        Dictionary<string, object> hostCtx,
        bool captureConsole,
        int execTimeoutMs,
        Dictionary<string, object> output)
    {
        if (Interlocked.CompareExchange(ref _hungThreads, 0, 0) >= DotNetExecCommon.MaxHungThreads)
        {
            SetErr(output, "too_many_active_executions", "too many hung executions active");
            return;
        }

        object consoleGate = DotNetExecCommon.GetSharedConsoleLock(hostCtx);
        bool gateAcquired = false;
        TextWriter origOut = null;
        TextWriter origErr = null;
        CappedStringWriter capOut = null;
        CappedStringWriter capErr = null;

        if (captureConsole)
        {
            gateAcquired = Monitor.TryEnter(consoleGate);
            if (!gateAcquired)
            {
                SetErr(output, "console_capture_busy", "another console capture operation is currently running");
                return;
            }
        }

        ExecWorkState state = new ExecWorkState();
        state.Owner = this;
        state.AssemblyBytes = assemblyBytes;
        state.Mode = mode;
        state.EntryClass = entryClass;
        state.RequestedMethod = requestedMethod;
        state.AllowDefaultToString = allowDefaultToString;
        state.SnippetArgs = snippetArgs;
        state.SnippetParams = snippetParams;
        state.BundleIds = bundleIds;
        state.UserRefBytes = userRefBytes;
        state.Services = services;
        state.LeaseId = "snip_" + RandomHex(6);
        state.DoneEvent = new ManualResetEvent(false);

        bool timedOut = false;
        bool workerStarted = false;
        try
        {
            if (captureConsole)
            {
                origOut = Console.Out;
                origErr = Console.Error;
                capOut = new CappedStringWriter(MaxOutputBytes);
                capErr = new CappedStringWriter(MaxOutputBytes);
                Console.SetOut(capOut);
                Console.SetError(capErr);
            }

            Thread worker = new Thread(RunSnippetWorker);
            worker.IsBackground = true;
            worker.Start(state);
            workerStarted = true;

            if (!state.DoneEvent.WaitOne(execTimeoutMs, false))
            {
                timedOut = true;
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
                if (gateAcquired) Monitor.Exit(consoleGate);
            }
            if (workerStarted)
            {
                DotNetExecCommon.DualCloseEvent(ref state.DoneEvent, ref state.DoneEventClosed);
            }
            else
            {
                DotNetExecCommon.CloseEventImmediate(ref state.DoneEvent);
            }
        }

        bool anyTrunc = false;
        if (captureConsole && capOut != null && capErr != null)
        {
            bool ot, et;
            string so = CapUtf8(capOut.ToString(), MaxOutputBytes, out ot);
            string se = CapUtf8(capErr.ToString(), MaxOutputBytes, out et);
            output["stdout"] = so;
            output["stderr"] = se;
            output["stdout_truncated"] = ot || capOut.Truncated;
            output["stderr_truncated"] = et || capErr.Truncated;
            anyTrunc = ot || et || capOut.Truncated || capErr.Truncated;
        }

        if (!string.IsNullOrEmpty(state.ResolvedEntryClass))
        {
            output["entry_class"] = state.ResolvedEntryClass;
            output["type_name"] = state.ResolvedEntryClass;
        }
        if (!string.IsNullOrEmpty(state.ResolvedMethod))
        {
            output["method"] = state.ResolvedMethod;
        }

        if (timedOut)
        {
            output["timed_out"] = true;
            output["truncated"] = anyTrunc;
            SetErr(output, "timeout", "snippet execution timed out after " + execTimeoutMs + "ms");
            return;
        }

        bool bufTrunc = false;
        string bufOut = CapUtf8(state.BufferedOutput ?? "", MaxOutputBytes, out bufTrunc);
        if (bufOut.Length > 0 || mode == "body") output["output"] = bufOut;
        anyTrunc = anyTrunc || bufTrunc;

        if (!state.Ok)
        {
            if (!string.IsNullOrEmpty(state.ExceptionClass)) output["exception_class"] = state.ExceptionClass;
            if (!string.IsNullOrEmpty(state.ExceptionMessage)) output["exception_message"] = state.ExceptionMessage;
            if (!string.IsNullOrEmpty(state.StackTrace)) output["stack_trace"] = state.StackTrace;
            output["stack_truncated"] = state.StackTruncated;
            output["truncated"] = anyTrunc || state.StackTruncated;
            SetErr(output, state.ErrorCode ?? "invocation_failed", state.ErrorMessage ?? "snippet execution failed");
            return;
        }

        bool resTrunc = false;
        string resText = CapUtf8(state.ResultText ?? "", MaxOutputBytes, out resTrunc);
        output["ok"] = "1";
        output["result"] = resText;
        output["result_type"] = state.ResultType ?? "System.Object";
        output["result_truncated"] = resTrunc;
        output["truncated"] = anyTrunc || resTrunc;
    }

    private static void RunSnippetWorker(object rawState)
    {
        ExecWorkState st = (ExecWorkState)rawState;
        List<string> acquired = new List<string>();
#if NET8_MODERN
        SnippetExecLoadContext alc = null;
#else
        ResolveEventHandler resolveHandler = null;
        Dictionary<string, byte[]> memRefsMap = st.UserRefBytes ?? new Dictionary<string, byte[]>(StringComparer.OrdinalIgnoreCase);
#endif
        try
        {
            if (st.Services != null && st.BundleIds != null)
            {
                for (int i = 0; i < st.BundleIds.Count; i++)
                {
                    string bndId = st.BundleIds[i];
                    object svc;
                    lock (st.Services) { st.Services.TryGetValue("bundle:" + bndId, out svc); }
                    if (svc != null && svc.Equals(new object[] { "acquire_lease", st.LeaseId }))
                    {
                        acquired.Add(bndId);
                    }
                }
            }

            Assembly asm;
#if NET8_MODERN
            alc = new SnippetExecLoadContext("noone-" + st.LeaseId, st.Services, st.BundleIds, st.UserRefBytes);
            asm = alc.LoadFromStream(new MemoryStream(st.AssemblyBytes, false));
#else
            resolveHandler = delegate(object sender, ResolveEventArgs rea)
            {
                try
                {
                    AssemblyName an = new AssemblyName(rea.Name);
                    byte[] rb;
                    if (memRefsMap.TryGetValue(an.Name, out rb)) return Assembly.Load(rb);
                }
                catch { }
                return null;
            };
            AppDomain.CurrentDomain.AssemblyResolve += resolveHandler;
            asm = Assembly.Load(st.AssemblyBytes);
#endif

            if (st.Mode == "body")
            {
                st.ResolvedEntryClass = st.EntryClass;
                st.ResolvedMethod = "__NoOneRun";
                Type t = asm.GetType(st.EntryClass, true);
                object inst = Activator.CreateInstance(t);
                FieldInfo argsField = t.GetField("Args");
                if (argsField != null) argsField.SetValue(inst, st.SnippetArgs ?? new string[0]);
                FieldInfo paramsField = t.GetField("Params");
                if (paramsField != null) paramsField.SetValue(inst, st.SnippetParams ?? new Dictionary<string, string>());

                MethodInfo runM = t.GetMethod("__NoOneRun");
                MethodInfo drainM = t.GetMethod("__NoOneDrainOutput");
                try
                {
                    object ret = runM.Invoke(inst, null);
                    ret = UnwrapTaskResult(ret);
                    st.BufferedOutput = drainM != null ? (drainM.Invoke(inst, null) as string ?? "") : "";
                    st.ResultText = ret != null ? (Convert.ToString(ret, CultureInfo.InvariantCulture) ?? "") : "";
                    st.ResultType = ret != null ? (ret.GetType().FullName ?? ret.GetType().Name) : "System.Void";
                    st.Ok = true;
                }
                catch (Exception ex)
                {
                    try { st.BufferedOutput = drainM != null ? (drainM.Invoke(inst, null) as string ?? "") : ""; } catch { }
                    RecordException(st, ex);
                }
                return;
            }

            Type targetType = FindSnippetClass(asm, st.EntryClass);
            if (targetType == null)
            {
                st.Ok = false;
                st.ErrorCode = "type_not_found";
                st.ErrorMessage = string.IsNullOrEmpty(st.EntryClass) ? "no concrete class found in snippet" : ("class not found: " + st.EntryClass);
                return;
            }
            st.ResolvedEntryClass = targetType.FullName ?? targetType.Name;

            string reqMethod = (st.RequestedMethod ?? "").Trim();
            if (reqMethod.Length > 0 && !string.Equals(reqMethod, "ToString", StringComparison.Ordinal))
            {
                MethodInfo chosen = ResolveSnippetMethod(targetType, reqMethod, st.SnippetArgs, st.SnippetParams);
                if (chosen == null)
                {
                    st.Ok = false;
                    st.ErrorCode = "method_not_found";
                    st.ErrorMessage = "method not found: " + targetType.FullName + "." + reqMethod;
                    return;
                }
                st.ResolvedMethod = chosen.Name;
                object inst = null;
                if (!chosen.IsStatic)
                {
                    if (targetType.GetConstructor(Type.EmptyTypes) == null)
                    {
                        st.Ok = false;
                        st.ErrorCode = "constructor_not_found";
                        st.ErrorMessage = "class " + targetType.FullName + " requires a public parameterless constructor";
                        return;
                    }
                    inst = Activator.CreateInstance(targetType);
                }
                ParameterInfo[] ps = chosen.GetParameters();
                object[] callArgs = new object[0];
                if (ps.Length == 1 && ps[0].ParameterType == typeof(string[])) callArgs = new object[] { st.SnippetArgs ?? new string[0] };
                else if (ps.Length == 1 && ps[0].ParameterType == typeof(Dictionary<string, string>)) callArgs = new object[] { st.SnippetParams ?? new Dictionary<string, string>() };

                object ret = chosen.Invoke(inst, callArgs);
                ret = UnwrapTaskResult(ret);
                st.ResultText = ret != null ? (Convert.ToString(ret, CultureInfo.InvariantCulture) ?? "") : "";
                st.ResultType = ret != null ? (ret.GetType().FullName ?? ret.GetType().Name) : (chosen.ReturnType != null ? chosen.ReturnType.FullName : "System.Void");
                st.Ok = true;
                return;
            }

            if (targetType.GetConstructor(Type.EmptyTypes) == null)
            {
                st.Ok = false;
                st.ErrorCode = "constructor_not_found";
                st.ErrorMessage = "class " + targetType.FullName + " requires a public parameterless constructor";
                return;
            }

            MethodInfo toStr = targetType.GetMethod("ToString", Type.EmptyTypes);
            if (!st.AllowDefaultToString && (toStr == null || toStr.DeclaringType == typeof(object)))
            {
                st.Ok = false;
                st.ErrorCode = "tostring_not_overridden";
                st.ErrorMessage = "class " + targetType.FullName + " does not override ToString(); set allow_default_to_string=true or specify method";
                return;
            }

            object instance = Activator.CreateInstance(targetType);
            string strRes = instance != null ? instance.ToString() : "";
            st.ResultText = strRes ?? "";
            st.ResultType = "System.String";
            st.Ok = true;
        }
        catch (Exception ex)
        {
            RecordException(st, ex);
        }
        finally
        {
#if NET8_MODERN
            if (alc != null) { try { alc.Unload(); } catch { } }
#else
            if (resolveHandler != null) { try { AppDomain.CurrentDomain.AssemblyResolve -= resolveHandler; } catch { } }
#endif
            if (st.Services != null && acquired.Count > 0)
            {
                for (int i = 0; i < acquired.Count; i++)
                {
                    object svc;
                    lock (st.Services) { st.Services.TryGetValue("bundle:" + acquired[i], out svc); }
                    if (svc != null) { try { svc.Equals(new object[] { "release_lease", st.LeaseId }); } catch { } }
                }
            }
            if (Interlocked.CompareExchange(ref st.CompletionState, 1, 0) == 2 && st.Owner != null)
            {
                Interlocked.Decrement(ref st.Owner._hungThreads);
            }
            ManualResetEvent ev = st.DoneEvent;
            if (ev != null) { try { ev.Set(); } catch { } }
            DotNetExecCommon.DualCloseEvent(ref st.DoneEvent, ref st.DoneEventClosed);
        }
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
        string fn = rt.FullName ?? "";
        if (fn.StartsWith("System.Threading.Tasks.Task", StringComparison.Ordinal) ||
            fn.StartsWith("System.Threading.Tasks.ValueTask", StringComparison.Ordinal) ||
            rt.GetMethod("GetAwaiter", Type.EmptyTypes) != null)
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
        }
#endif
        return result;
    }

    private static void RecordException(ExecWorkState st, Exception ex)
    {
        if (ex is TargetInvocationException && ex.InnerException != null) ex = ex.InnerException;
        st.Ok = false;
        st.ErrorCode = "invocation_failed";
        st.ErrorMessage = ex.GetType().Name + ": " + ex.Message;
        st.ExceptionClass = ex.GetType().FullName ?? ex.GetType().Name;
        st.ExceptionMessage = ex.Message ?? "";
        bool trunc;
        st.StackTrace = CapUtf8(ex.ToString(), MaxStackBytes, out trunc);
        st.StackTruncated = trunc;
    }

    private static Type FindSnippetClass(Assembly asm, string requestedClass)
    {
        if (!string.IsNullOrEmpty(requestedClass))
        {
            Type direct = asm.GetType(requestedClass, false);
            if (direct != null) return direct;
        }
        Type[] types;
        try { types = asm.GetTypes(); }
        catch (ReflectionTypeLoadException rtle) { types = rtle.Types ?? new Type[0]; }

        for (int i = 0; i < types.Length; i++)
        {
            Type t = types[i];
            if (t == null) continue;
            if (!string.IsNullOrEmpty(requestedClass))
            {
                if (string.Equals(t.FullName, requestedClass, StringComparison.Ordinal)
                    || string.Equals(t.Name, requestedClass, StringComparison.Ordinal)) return t;
            }
            else if (t.IsClass && !t.IsAbstract && (t.IsPublic || t.IsNestedPublic))
            {
                return t;
            }
        }
        if (string.IsNullOrEmpty(requestedClass))
        {
            for (int i = 0; i < types.Length; i++)
            {
                if (types[i] != null && types[i].IsClass && !types[i].IsAbstract) return types[i];
            }
        }
        return null;
    }

    private static MethodInfo ResolveSnippetMethod(Type t, string name, string[] snippetArgs, Dictionary<string, string> snippetParams)
    {
        MethodInfo[] ms = t.GetMethods(BindingFlags.Public | BindingFlags.Static | BindingFlags.Instance);
        MethodInfo zeroArg = null;
        MethodInfo strArrArg = null;
        MethodInfo dictArg = null;
        for (int i = 0; i < ms.Length; i++)
        {
            if (!string.Equals(ms[i].Name, name, StringComparison.Ordinal)) continue;
            ParameterInfo[] ps = ms[i].GetParameters();
            if (ps.Length == 0 && zeroArg == null) zeroArg = ms[i];
            else if (ps.Length == 1 && ps[0].ParameterType == typeof(string[]) && strArrArg == null) strArrArg = ms[i];
            else if (ps.Length == 1 && ps[0].ParameterType == typeof(Dictionary<string, string>) && dictArg == null) dictArg = ms[i];
        }
        if (snippetParams != null && snippetParams.Count > 0 && dictArg != null) return dictArg;
        if (snippetArgs != null && snippetArgs.Length > 0 && strArrArg != null) return strArrArg;
        return zeroArg ?? strArrArg ?? dictArg;
    }

    private static List<object> FormatDiagnostics(List<DiagItem> items)
    {
        List<object> list = new List<object>();
        if (items == null) return list;
        for (int i = 0; i < items.Count; i++)
        {
            DiagItem d = items[i];
            Dictionary<string, object> m = new Dictionary<string, object>();
            m["line"] = d.Line;
            m["user_line"] = d.UserLine;
            m["column"] = d.Column;
            m["severity"] = d.Severity ?? "";
            m["code"] = d.Code ?? "";
            m["message"] = d.Message ?? "";
            list.Add(m);
        }
        return list;
    }

    private static string SummarizeCompileFailure(List<DiagItem> items)
    {
        if (items != null)
        {
            for (int i = 0; i < items.Count; i++)
            {
                if (items[i].Severity == "error")
                {
                    int ln = items[i].UserLine > 0 ? items[i].UserLine : items[i].Line;
                    return "line " + ln + " " + items[i].Code + ": " + items[i].Message;
                }
            }
        }
        return "compilation failed";
    }

    private static string ResolveReferencePath(string rawPath, string allowedRootsRaw, Dictionary<string, object> output)
    {
        if (string.IsNullOrEmpty(rawPath) || HasControlChar(rawPath))
        {
            SetErr(output, "invalid_argument", "invalid reference path");
            return null;
        }
        if (!HasAllowedRoots(allowedRootsRaw))
        {
            string canonUnrestricted = CanonicalizePath(rawPath);
            if (canonUnrestricted != null) return canonUnrestricted;
            try { return Path.GetFullPath(rawPath); }
            catch (Exception ex) { SetErr(output, "invalid_argument", "invalid reference path: " + DescribeError(ex)); return null; }
        }
        string canon = CanonicalizeWithinAllowedRoots(rawPath, allowedRootsRaw);
        if (canon == null)
        {
            SetErr(output, "path_not_allowed", "reference path outside allowed_roots: " + rawPath);
            return null;
        }
        return canon;
    }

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

    private static bool IsDynamicCodeSupported()
    {
#if NET8_MODERN
        return RuntimeFeature.IsDynamicCodeSupported;
#else
        return true;
#endif
    }

    private static string SanitizeAssemblyName(string raw)
    {
        if (string.IsNullOrEmpty(raw)) return "";
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < raw.Length && sb.Length < 64; i++)
        {
            char c = raw[i];
            if (char.IsLetterOrDigit(c) || c == '.' || c == '_' || c == '-') sb.Append(c);
        }
        return sb.ToString();
    }

    private static int CountLines(string s)
    {
        if (string.IsNullOrEmpty(s)) return 0;
        int c = 1;
        for (int i = 0; i < s.Length; i++) if (s[i] == '\n') c++;
        return c;
    }

    private static string[] ParseSnippetArgs(Dictionary<string, object> args)
    {
        List<string> list = ParseStringList(args, "args");
        if (list.Count == 0) list = ParseStringList(args, "snippet_args");
        return list.ToArray();
    }

    private static Dictionary<string, string> ParseSnippetParams(Dictionary<string, object> args)
    {
        Dictionary<string, string> res = new Dictionary<string, string>(StringComparer.Ordinal);
        object v;
        if (!args.TryGetValue("params", out v) || v == null)
        {
            if (!args.TryGetValue("snippet_params", out v) || v == null) return res;
        }
        Dictionary<string, object> m = v as Dictionary<string, object>;
        if (m != null)
        {
            foreach (KeyValuePair<string, object> kv in m)
            {
                if (!string.IsNullOrEmpty(kv.Key)) res[kv.Key] = ObjToString(kv.Value);
            }
            return res;
        }
        Dictionary<string, string> sm = v as Dictionary<string, string>;
        if (sm != null)
        {
            foreach (KeyValuePair<string, string> kv in sm) res[kv.Key] = kv.Value ?? "";
        }
        return res;
    }

    private static List<string> ParseStringList(Dictionary<string, object> args, string key)
    {
        List<string> res = new List<string>();
        object v;
        if (args == null || !args.TryGetValue(key, out v) || v == null) return res;
        List<object> l = v as List<object>;
        if (l != null)
        {
            for (int i = 0; i < l.Count; i++)
            {
                string s = ObjToString(l[i]);
                if (s.Length > 0) res.Add(s);
            }
            return res;
        }
        string[] a = v as string[];
        if (a != null)
        {
            for (int i = 0; i < a.Length; i++) if (!string.IsNullOrEmpty(a[i])) res.Add(a[i]);
            return res;
        }
        string raw = ObjToString(v);
        string[] parts = raw.Split(new char[] { '\r', '\n', ',', ';' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < parts.Length; i++)
        {
            string s = parts[i].Trim();
            if (s.Length > 0) res.Add(s);
        }
        return res;
    }

    private static void DeleteDirSafe(string dir)
    {
        if (string.IsNullOrEmpty(dir) || !Directory.Exists(dir)) return;
        try { Directory.Delete(dir, true); } catch { }
    }

    private static string CapUtf8(string s, int maxBytes, out bool truncated)
    {
        return DotNetExecCommon.CapUtf8(s, maxBytes, out truncated);
    }

    private static string Sha256Hex(byte[] data)
    {
        using (SHA256 sha = SHA256.Create())
        {
            byte[] hash = sha.ComputeHash(data);
            StringBuilder sb = new StringBuilder(hash.Length * 2);
            for (int i = 0; i < hash.Length; i++) sb.Append(hash[i].ToString("x2", CultureInfo.InvariantCulture));
            return sb.ToString();
        }
    }

    private static string RandomHex(int byteLen)
    {
        return DotNetExecCommon.RandomHex(byteLen);
    }

    private static long ArgLong(Dictionary<string, object> args, string key, long def)
    {
        object v;
        if (args == null || !args.TryGetValue(key, out v) || v == null) return def;
        if (v is long) return (long)v;
        if (v is int) return (long)(int)v;
        long parsed;
        return long.TryParse(ArgString(args, key, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static string ObjToString(object v)
    {
        if (v == null) return "";
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    private static string ArgString(Dictionary<string, object> args, string key, string def)
    {
        if (args == null) return def;
        object v;
        if (!args.TryGetValue(key, out v) || v == null) return def;
        if (v is byte[]) return Encoding.UTF8.GetString((byte[])v);
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? def;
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

    private static bool ArgBool(Dictionary<string, object> args, string key, bool def)
    {
        object v;
        if (args == null || !args.TryGetValue(key, out v) || v == null) return def;
        if (v is bool) return (bool)v;
        string s = ArgString(args, key, "").Trim().ToLowerInvariant();
        if (s == "1" || s == "true" || s == "yes") return true;
        if (s == "0" || s == "false" || s == "no") return false;
        return def;
    }

    private static int ArgInt(Dictionary<string, object> args, string key, int def)
    {
        object v;
        if (args == null || !args.TryGetValue(key, out v) || v == null) return def;
        if (v is int) return (int)v;
        if (v is long) return (int)(long)v;
        int parsed;
        return int.TryParse(ArgString(args, key, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static int Clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static void SetErr(Dictionary<string, object> output, string code, string msg)
    {
        output["ok"] = "0";
        output["error_code"] = code;
        output["error_message"] = string.IsNullOrEmpty(msg) ? code : msg;
    }

    private static string DescribeError(Exception ex)
    {
        if (ex is TargetInvocationException && ex.InnerException != null) ex = ex.InnerException;
        return ex.GetType().Name + ": " + ex.Message;
    }

    private static void ConvertOutputToBytes(Dictionary<string, object> src, Dictionary<string, byte[]> dst)
    {
        foreach (KeyValuePair<string, object> kv in src)
        {
            if (kv.Value == null) continue;
            if (kv.Value is byte[]) dst[kv.Key] = (byte[])kv.Value;
            else if (kv.Value is bool) dst[kv.Key] = Encoding.UTF8.GetBytes((bool)kv.Value ? "1" : "0");
            else if (kv.Value is List<object> || kv.Value is Dictionary<string, object>)
                dst[kv.Key] = Encoding.UTF8.GetBytes(ToJson(kv.Value));
            else dst[kv.Key] = Encoding.UTF8.GetBytes(Convert.ToString(kv.Value, CultureInfo.InvariantCulture) ?? "");
        }
    }

    private static string ToJson(object val)
    {
        if (val == null) return "null";
        if (val is bool) return (bool)val ? "true" : "false";
        if (val is int || val is long || val is double || val is float) return Convert.ToString(val, CultureInfo.InvariantCulture);
        if (val is string) return JsonEscape((string)val);
        if (val is List<object>)
        {
            List<object> list = (List<object>)val;
            StringBuilder sb = new StringBuilder();
            sb.Append('[');
            for (int i = 0; i < list.Count; i++)
            {
                if (i > 0) sb.Append(',');
                sb.Append(ToJson(list[i]));
            }
            sb.Append(']');
            return sb.ToString();
        }
        if (val is Dictionary<string, object>)
        {
            Dictionary<string, object> dict = (Dictionary<string, object>)val;
            StringBuilder sb = new StringBuilder();
            sb.Append('{');
            bool first = true;
            foreach (KeyValuePair<string, object> kv in dict)
            {
                if (!first) sb.Append(',');
                first = false;
                sb.Append(JsonEscape(kv.Key)).Append(':').Append(ToJson(kv.Value));
            }
            sb.Append('}');
            return sb.ToString();
        }
        return JsonEscape(Convert.ToString(val, CultureInfo.InvariantCulture) ?? "");
    }

    private static string JsonEscape(string s)
    {
        if (s == null) return "null";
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
}
