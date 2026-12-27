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
#if NET8_MODERN
using System.Runtime.CompilerServices;
using System.Runtime.Loader;
#endif

public sealed class NoOnePlugin
{
    private const int MaxInlinePayloadBytes = 512 * 1024;
    private const int MaxBlobPayloadBytes = 16 * 1024 * 1024;
    private const int MaxOutputBytes = 160 * 1024;
    private const int MaxStackBytes = 64 * 1024;
    private const int MaxInspectLimit = 500;
    private const int DefaultInspectLimit = 100;
    private const int DefaultTimeoutMs = 10000;
    private const int MinTimeoutMs = 100;
    private const int MaxTimeoutMs = 180000;
    private const int MaxCachedHandles = 32;

    private sealed class AssemblyHandle
    {
        public string AsmId;
        public string Sha256Hex;
        public int SizeBytes;
        public string ParentKind;
        public List<string> BundleIds;
        public List<string> AcquiredLeases;
        public Assembly Assembly;
        public object LoadContext;
        public string MetadataVersion;
        public string TargetFramework;
        public bool IsDll;
        public bool IsILOnly;
        public long CreatedAtTicks;
    }

    private sealed class PeValidationInfo
    {
        public bool IsDll;
        public bool IsILOnly;
        public string MetadataVersion;
    }

    private sealed class InvocationWorkState
    {
        public NoOnePlugin Owner;
        public MethodInfo Method;
        public object Target;
        public object[] InvokeArgs;
        public bool IsMain;
        public ManualResetEvent DoneEvent;
        public int DoneEventClosed;
        public int CompletionState;
        public bool Finished;
        public object ReturnValue;
        public Exception Exception;
    }

#if NET8_MODERN
    private sealed class IsolatedAssemblyLoadContext : AssemblyLoadContext
    {
        private readonly string _parentKind;
        private readonly Dictionary<string, object> _services;
        private readonly List<string> _bundleIds;
        private readonly string _coreDir;

        public IsolatedAssemblyLoadContext(string name, string parentKind, Dictionary<string, object> services, List<string> bundleIds)
            : base(name, true)
        {
            _parentKind = parentKind;
            _services = services;
            _bundleIds = bundleIds;
            _coreDir = Path.GetDirectoryName(typeof(object).Assembly.Location) ?? "";
        }

        protected override Assembly Load(AssemblyName assemblyName)
        {
            if (assemblyName == null || string.IsNullOrEmpty(assemblyName.Name)) return null;
            string simple = assemblyName.Name;

            if (_parentKind == "bundle" && _services != null && _bundleIds != null)
            {
                // First pass: resolve locally across all parent bundles before any fallback.
                for (int i = 0; i < _bundleIds.Count; i++)
                {
                    object svc;
                    lock (_services)
                    {
                        _services.TryGetValue("bundle:" + _bundleIds[i], out svc);
                    }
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
                    lock (_services)
                    {
                        _services.TryGetValue("bundle:" + _bundleIds[i], out svc);
                    }
                    if (svc == null) continue;

                    object[] alcHolder = new object[1];
                    try
                    {
                        if (svc.Equals(new object[] { "get_alc", alcHolder }) && alcHolder[0] is AssemblyLoadContext)
                        {
                            AssemblyLoadContext bndAlc = (AssemblyLoadContext)alcHolder[0];
                            try
                            {
                                Assembly fromAlc = bndAlc.LoadFromAssemblyName(assemblyName);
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
                            byte[] depBytes = (byte[])bytesHolder[0];
                            if (depBytes.Length > 0)
                            {
                                return LoadFromStream(new MemoryStream(depBytes, false));
                            }
                        }
                    }
                    catch { }
                }
                return null;
            }

            if (_parentKind == "bcl_only")
            {
                if (!string.IsNullOrEmpty(_coreDir))
                {
                    string candidate = Path.Combine(_coreDir, simple + ".dll");
                    if (File.Exists(candidate))
                    {
                        return Default.LoadFromAssemblyPath(candidate);
                    }
                }
                throw new FileNotFoundException("Assembly blocked by bcl_only parent context: " + simple);
            }

            return null;
        }
    }
#endif

    private readonly object _sync = new object();
    private readonly Dictionary<string, AssemblyHandle> _handles = new Dictionary<string, AssemblyHandle>(StringComparer.OrdinalIgnoreCase);
    private readonly List<string> _handleOrder = new List<string>();
    private Dictionary<string, object> _lastHostCtx;
    private int _hungThreads;

    public override int GetHashCode() { return 0x444E4153; }

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string cmd = ctx[0] as string;
        if (cmd == "close")
        {
            CloseAllHandles();
            return true;
        }
        if (cmd != "exec" || ctx.Length < 3) return false;

        Dictionary<string, object> hostCtx = ctx.Length >= 4 ? ctx[3] as Dictionary<string, object> : null;
        if (hostCtx != null)
        {
            lock (_sync) { _lastHostCtx = hostCtx; }
        }

        Dictionary<string, object> objArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> objOut = ctx[2] as Dictionary<string, object>;
        if (objArgs != null && objOut != null)
        {
            RunExec(objArgs, objOut, hostCtx, false);
            return true;
        }

        Dictionary<string, byte[]> binArgs = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> binOut = ctx[2] as Dictionary<string, byte[]>;
        if (binArgs != null && binOut != null)
        {
            Dictionary<string, object> convertedArgs = new Dictionary<string, object>();
            foreach (KeyValuePair<string, byte[]> kv in binArgs) convertedArgs[kv.Key] = kv.Value;
            Dictionary<string, object> tmpOut = new Dictionary<string, object>();
            RunExec(convertedArgs, tmpOut, hostCtx, true);
            ConvertOutputToBytes(tmpOut, binOut);
            return true;
        }

        return false;
    }

    private void RunExec(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx, bool legacyBinMode)
    {
        Stopwatch sw = Stopwatch.StartNew();
        string hostId = hostCtx != null ? ArgString(hostCtx, "host_id", "") : "";
        if (hostId.Length > 0) output["host_id"] = hostId;
        try
        {
            string action = ArgString(args, "action", "").Trim().ToLowerInvariant();
            if (action.Length == 0) action = "inspect";

            if (action == "inspect")
            {
                HandleInspect(args, output, hostCtx);
                return;
            }
            if (action == "invoke")
            {
                HandleInvoke(args, output, hostCtx);
                return;
            }
            if (action == "run_main")
            {
                HandleRunMain(args, output, hostCtx);
                return;
            }
            if (action == "list_handles")
            {
                HandleListHandles(output);
                return;
            }
            if (action == "unload")
            {
                HandleUnload(args, output, hostCtx);
                return;
            }
            SetErr(output, "invalid_action", "unsupported action: " + action);
        }
        catch (Exception ex)
        {
            SetErr(output, "assembly_error", DescribeError(ex));
        }
        finally
        {
            DotNetExecCommon.ReleaseOrphanBlobs(args, hostCtx);
            output["duration_ms"] = sw.ElapsedMilliseconds;
        }
    }

    private void HandleInspect(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
        bool ephemeral;
        AssemblyHandle handle = ResolveOrLoadHandle(args, output, hostCtx, false, out ephemeral);
        if (handle == null) return;

        try
        {
            int offset = Clamp(ArgInt(args, "offset", 0), 0, int.MaxValue);
            int limit = Clamp(ArgInt(args, "limit", DefaultInspectLimit), 1, MaxInspectLimit);
            string query = ArgString(args, "query", "").Trim();
            bool includeMethods = ArgBool(args, "include_methods", true);

            Type[] allTypes = SafeGetTypes(handle.Assembly);
            List<Type> filtered = new List<Type>();
            for (int i = 0; i < allTypes.Length; i++)
            {
                Type t = allTypes[i];
                if (t == null) continue;
                if (query.Length > 0)
                {
                    string fn = t.FullName ?? t.Name ?? "";
                    if (fn.IndexOf(query, StringComparison.OrdinalIgnoreCase) < 0) continue;
                }
                filtered.Add(t);
            }

            List<object> pageTypes = new List<object>();
            int end = Math.Min(filtered.Count, offset + limit);
            for (int i = offset; i < end; i++)
            {
                Type t = filtered[i];
                Dictionary<string, object> td = new Dictionary<string, object>();
                td["full_name"] = t.FullName ?? t.Name ?? "";
                td["namespace"] = t.Namespace ?? "";
                td["name"] = t.Name ?? "";
                td["is_public"] = t.IsPublic || t.IsNestedPublic;
                td["is_abstract"] = t.IsAbstract;
                td["is_static"] = t.IsAbstract && t.IsSealed;
                td["has_parameterless_ctor"] = !t.IsAbstract && !t.IsInterface && t.GetConstructor(Type.EmptyTypes) != null;

                if (includeMethods)
                {
                    List<object> mList = new List<object>();
                    MethodInfo[] methods = t.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Static | BindingFlags.Instance | BindingFlags.DeclaredOnly);
                    for (int m = 0; m < methods.Length; m++)
                    {
                        MethodInfo mi = methods[m];
                        if (mi.IsSpecialName) continue;
                        Dictionary<string, object> md = new Dictionary<string, object>();
                        md["name"] = mi.Name;
                        md["is_static"] = mi.IsStatic;
                        md["is_public"] = mi.IsPublic;
                        md["return_type"] = mi.ReturnType != null ? (mi.ReturnType.FullName ?? mi.ReturnType.Name) : "System.Void";
                        md["signature"] = FormatMethodSignature(mi);
                        List<object> pList = new List<object>();
                        ParameterInfo[] ps = mi.GetParameters();
                        for (int p = 0; p < ps.Length; p++)
                        {
                            Dictionary<string, object> pd = new Dictionary<string, object>();
                            pd["name"] = ps[p].Name ?? ("arg" + p);
                            pd["type"] = ps[p].ParameterType != null ? (ps[p].ParameterType.FullName ?? ps[p].ParameterType.Name) : "";
                            pd["has_default"] = (ps[p].Attributes & ParameterAttributes.HasDefault) != 0;
                            pList.Add(pd);
                        }
                        md["parameters"] = pList;
                        mList.Add(md);
                    }
                    td["methods"] = mList;
                }
                pageTypes.Add(td);
            }

            AssemblyName an = handle.Assembly.GetName();
            MethodInfo ep = handle.Assembly.EntryPoint;

            output["ok"] = "1";
            if (!ephemeral) output["asm_id"] = handle.AsmId;
            output["sha256"] = handle.Sha256Hex;
            output["size_bytes"] = handle.SizeBytes;
            output["assembly_name"] = an.Name ?? "";
            output["full_name"] = handle.Assembly.FullName ?? "";
            output["version"] = an.Version != null ? an.Version.ToString() : "";
            output["target_framework"] = handle.TargetFramework ?? "";
            output["metadata_version"] = handle.MetadataVersion ?? "";
            output["is_dll"] = handle.IsDll;
            output["is_il_only"] = handle.IsILOnly;
            output["has_entry_point"] = ep != null;
            output["entry_point_type"] = ep != null && ep.DeclaringType != null ? (ep.DeclaringType.FullName ?? ep.DeclaringType.Name) : "";
            output["entry_point_method"] = ep != null ? ep.Name : "";
            output["parent_kind"] = handle.ParentKind;
            output["total_types"] = filtered.Count;
            output["returned_types"] = pageTypes.Count;
            output["offset"] = offset;
            output["limit"] = limit;
            output["has_more"] = (offset + pageTypes.Count) < filtered.Count;
            output["types"] = pageTypes;
            SetUnloadFlags(output);
        }
        finally
        {
            if (ephemeral) DisposeHandle(handle, hostCtx);
        }
    }

    private void HandleInvoke(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
        if (!IsDynamicCodeSupported())
        {
            SetErr(output, "unsupported_runtime_mode", "dynamic code execution is not supported in this runtime");
            return;
        }

        string typeName = ArgString(args, "type_name", "").Trim();
        if (typeName.Length == 0) typeName = ArgString(args, "class_name", "").Trim();
        string methodName = ArgString(args, "method", "").Trim();
        if (methodName.Length == 0) methodName = ArgString(args, "method_name", "").Trim();
        if (typeName.Length == 0 || methodName.Length == 0)
        {
            SetErr(output, "invalid_argument", "type_name and method are required");
            return;
        }

        bool ephemeral;
        AssemblyHandle handle = ResolveOrLoadHandle(args, output, hostCtx, true, out ephemeral);
        if (handle == null) return;

        try
        {
            Type targetType = FindType(handle.Assembly, typeName);
            if (targetType == null)
            {
                SetErr(output, "type_not_found", "type not found: " + typeName);
                return;
            }

            List<object> rawArgs = ParseInvokeArgs(args);
            List<string> explicitParamTypes = ParseStringList(args, "parameter_types");

            MethodInfo chosen;
            object[] boundArgs;
            string bindErrCode;
            string bindErrMsg;
            string availMethods;
            if (!ResolveMethod(targetType, methodName, rawArgs, explicitParamTypes, out chosen, out boundArgs, out bindErrCode, out bindErrMsg, out availMethods))
            {
                if (!string.IsNullOrEmpty(availMethods)) output["available_methods"] = availMethods;
                SetErr(output, bindErrCode, bindErrMsg);
                return;
            }

            object instance = null;
            if (!chosen.IsStatic)
            {
                try
                {
                    instance = Activator.CreateInstance(targetType, true);
                }
                catch (Exception ex)
                {
                    SetErr(output, "constructor_not_found", "failed to construct " + targetType.FullName + ": " + DescribeError(ex));
                    return;
                }
            }

            bool captureConsole = ArgBool(args, "capture_console", false);
            int timeoutMs = Clamp(ArgInt(args, "timeout_ms", DefaultTimeoutMs), MinTimeoutMs, MaxTimeoutMs);

            ExecuteMember(handle, chosen, instance, boundArgs, false, captureConsole, timeoutMs, ephemeral, hostCtx, output);
        }
        finally
        {
            if (ephemeral) DisposeHandle(handle, hostCtx);
        }
    }

    private void HandleRunMain(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
        if (!IsDynamicCodeSupported())
        {
            SetErr(output, "unsupported_runtime_mode", "dynamic code execution is not supported in this runtime");
            return;
        }

        bool ephemeral;
        AssemblyHandle handle = ResolveOrLoadHandle(args, output, hostCtx, true, out ephemeral);
        if (handle == null) return;

        try
        {
            MethodInfo ep = FindEntryPoint(handle.Assembly);
            if (ep == null)
            {
                SetErr(output, "entrypoint_not_found", "no Main entry point found in assembly");
                return;
            }

            ParameterInfo[] ps = ep.GetParameters();
            object[] invokeArgs;
            if (ps.Length == 0)
            {
                invokeArgs = new object[0];
            }
            else if (ps.Length == 1 && ps[0].ParameterType == typeof(string[]))
            {
                List<string> mainArgs = ParseMainArgs(args);
                invokeArgs = new object[] { mainArgs.ToArray() };
            }
            else
            {
                SetErr(output, "entrypoint_not_found", "unsupported Main signature: " + FormatMethodSignature(ep));
                return;
            }

            bool captureConsole = ArgBool(args, "capture_console", true);
            int timeoutMs = Clamp(ArgInt(args, "timeout_ms", DefaultTimeoutMs), MinTimeoutMs, MaxTimeoutMs);

            ExecuteMember(handle, ep, null, invokeArgs, true, captureConsole, timeoutMs, ephemeral, hostCtx, output);
        }
        finally
        {
            if (ephemeral) DisposeHandle(handle, hostCtx);
        }
    }

    private void ExecuteMember(
        AssemblyHandle handle,
        MethodInfo method,
        object target,
        object[] invokeArgs,
        bool isMain,
        bool captureConsole,
        int timeoutMs,
        bool ephemeral,
        Dictionary<string, object> hostCtx,
        Dictionary<string, object> output)
    {
        if (!ephemeral) output["asm_id"] = handle.AsmId;
        output["type_name"] = method.DeclaringType != null ? (method.DeclaringType.FullName ?? method.DeclaringType.Name) : "";
        output["method"] = method.Name;
        output["method_signature"] = FormatMethodSignature(method);
        output["static"] = method.IsStatic;
        output["parent_kind"] = handle.ParentKind;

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

        InvocationWorkState state = new InvocationWorkState();
        state.Owner = this;
        state.Method = method;
        state.Target = target;
        state.InvokeArgs = invokeArgs;
        state.IsMain = isMain;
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

            Thread worker = new Thread(RunWorker);
            worker.IsBackground = true;
            worker.Start(state);
            workerStarted = true;

            if (!state.DoneEvent.WaitOne(timeoutMs, false))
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

        bool anyTruncated = false;
        if (captureConsole && capOut != null && capErr != null)
        {
            string stdoutText = capOut.ToString();
            string stderrText = capErr.ToString();
            bool outTrunc = capOut.Truncated;
            bool errTrunc = capErr.Truncated;
            int totalBytes = Encoding.UTF8.GetByteCount(stdoutText) + Encoding.UTF8.GetByteCount(stderrText);
            if (totalBytes > MaxOutputBytes)
            {
                int half = MaxOutputBytes / 2;
                bool t1, t2;
                stdoutText = CapUtf8(stdoutText, half, out t1);
                stderrText = CapUtf8(stderrText, MaxOutputBytes - Encoding.UTF8.GetByteCount(stdoutText), out t2);
                outTrunc = outTrunc || t1;
                errTrunc = errTrunc || t2;
            }
            output["stdout"] = stdoutText;
            output["stderr"] = stderrText;
            output["stdout_truncated"] = outTrunc;
            output["stderr_truncated"] = errTrunc;
            anyTruncated = outTrunc || errTrunc;
        }

        if (timedOut)
        {
            output["truncated"] = anyTruncated;
            SetErr(output, "timeout", "execution timed out after " + timeoutMs + "ms");
            return;
        }

        if (state.Exception != null)
        {
            Exception inner = state.Exception;
            if (inner is TargetInvocationException && inner.InnerException != null) inner = inner.InnerException;
            if (inner is InvalidOperationException && inner.Message == "unsupported_async_entrypoint")
            {
                output["truncated"] = anyTruncated;
                SetErr(output, "unsupported_async_entrypoint", "async Main returned an awaitable object unsupported on this CLR");
                return;
            }
            output["exception_class"] = inner.GetType().FullName ?? inner.GetType().Name;
            output["exception_message"] = inner.Message ?? "";
            bool stackTrunc;
            output["stack_trace"] = CapUtf8(inner.ToString(), MaxStackBytes, out stackTrunc);
            output["stack_truncated"] = stackTrunc;
            output["truncated"] = anyTruncated || stackTrunc;
            SetErr(output, "invocation_failed", inner.GetType().Name + ": " + inner.Message);
            return;
        }

        if (isMain)
        {
            int exitCode = state.ReturnValue is int ? (int)state.ReturnValue : 0;
            output["ok"] = "1";
            output["exit_code"] = exitCode;
            output["result"] = exitCode.ToString(CultureInfo.InvariantCulture);
            output["result_type"] = "System.Int32";
            output["truncated"] = anyTruncated;
            return;
        }

        object ret = state.ReturnValue;
        string resultType = ret != null ? (ret.GetType().FullName ?? ret.GetType().Name) : (method.ReturnType != null ? (method.ReturnType.FullName ?? method.ReturnType.Name) : "System.Void");
        string rawResult = FormatReturnValue(ret);
        bool resTrunc;
        string cappedResult = CapUtf8(rawResult, MaxOutputBytes, out resTrunc);
        output["ok"] = "1";
        output["result"] = cappedResult;
        output["result_type"] = resultType;
        output["result_truncated"] = resTrunc;
        output["truncated"] = anyTruncated || resTrunc;
    }

    private static void RunWorker(object rawState)
    {
        InvocationWorkState state = (InvocationWorkState)rawState;
        try
        {
            object ret = state.Method.Invoke(state.Target, state.InvokeArgs);
            if (state.IsMain)
            {
                ret = UnwrapMainResult(ret);
            }
            state.ReturnValue = ret;
        }
        catch (Exception ex)
        {
            state.Exception = ex;
        }
        finally
        {
            state.Finished = true;
            if (Interlocked.CompareExchange(ref state.CompletionState, 1, 0) == 2 && state.Owner != null)
            {
                Interlocked.Decrement(ref state.Owner._hungThreads);
            }
            ManualResetEvent ev = state.DoneEvent;
            if (ev != null) { try { ev.Set(); } catch { } }
            DotNetExecCommon.DualCloseEvent(ref state.DoneEvent, ref state.DoneEventClosed);
        }
    }

    private static object UnwrapMainResult(object ret)
    {
        if (ret == null) return 0;
        if (ret is int) return (int)ret;

#if NET8_MODERN
        if (ret is System.Threading.Tasks.Task<int>)
        {
            return ((System.Threading.Tasks.Task<int>)ret).GetAwaiter().GetResult();
        }
        if (ret is System.Threading.Tasks.Task)
        {
            ((System.Threading.Tasks.Task)ret).GetAwaiter().GetResult();
            return 0;
        }
#endif
        Type rt = ret.GetType();
        MethodInfo getAwaiter = rt.GetMethod("GetAwaiter", Type.EmptyTypes);
        if (getAwaiter != null)
        {
            object awaiter = getAwaiter.Invoke(ret, null);
            if (awaiter != null)
            {
                MethodInfo getResult = awaiter.GetType().GetMethod("GetResult", Type.EmptyTypes);
                if (getResult != null)
                {
                    object awaited = getResult.Invoke(awaiter, null);
                    return awaited is int ? (int)awaited : 0;
                }
            }
        }

        MethodInfo waitMethod = rt.GetMethod("Wait", Type.EmptyTypes);
        if (waitMethod != null)
        {
            waitMethod.Invoke(ret, null);
            PropertyInfo resProp = rt.GetProperty("Result", BindingFlags.Public | BindingFlags.Instance);
            if (resProp != null)
            {
                object resVal = resProp.GetValue(ret, null);
                if (resVal is int) return (int)resVal;
            }
            return 0;
        }

        string fn = rt.FullName ?? rt.Name ?? "";
        if (fn.IndexOf("Task", StringComparison.OrdinalIgnoreCase) >= 0
            || fn.IndexOf("ValueTask", StringComparison.OrdinalIgnoreCase) >= 0
            || rt.GetProperty("IsCompleted") != null)
        {
            throw new InvalidOperationException("unsupported_async_entrypoint");
        }
        return ret;
    }

    private void HandleListHandles(Dictionary<string, object> output)
    {
        List<object> list = new List<object>();
        lock (_sync)
        {
            for (int i = 0; i < _handleOrder.Count; i++)
            {
                AssemblyHandle h;
                if (!_handles.TryGetValue(_handleOrder[i], out h)) continue;
                Dictionary<string, object> item = new Dictionary<string, object>();
                item["asm_id"] = h.AsmId;
                item["sha256"] = h.Sha256Hex;
                item["size_bytes"] = h.SizeBytes;
                item["assembly_name"] = h.Assembly.GetName().Name ?? "";
                item["full_name"] = h.Assembly.FullName ?? "";
                item["parent_kind"] = h.ParentKind;
                List<object> bnds = new List<object>();
                if (h.BundleIds != null)
                {
                    for (int b = 0; b < h.BundleIds.Count; b++) bnds.Add(h.BundleIds[b]);
                }
                item["bundle_ids"] = bnds;
                item["target_framework"] = h.TargetFramework ?? "";
                list.Add(item);
            }
        }
        output["ok"] = "1";
        output["count"] = list.Count;
        output["handles"] = list;
        SetUnloadFlags(output);
    }

    private void HandleUnload(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx)
    {
        string asmId = ArgString(args, "asm_id", "").Trim();
        if (asmId.Length == 0) asmId = "*";

#if !NET8_MODERN
        lock (_sync)
        {
            if (asmId != "*" && !_handles.ContainsKey(asmId))
            {
                SetErr(output, "handle_not_found", "assembly handle not found: " + asmId);
                return;
            }
        }
        output["ok"] = "1";
        output["unloaded"] = 0;
        output["unload_supported"] = false;
        output["resident_until_recycle"] = true;
#else
        List<AssemblyHandle> toDispose = new List<AssemblyHandle>();
        lock (_sync)
        {
            if (asmId == "*")
            {
                for (int i = 0; i < _handleOrder.Count; i++)
                {
                    AssemblyHandle h;
                    if (_handles.TryGetValue(_handleOrder[i], out h)) toDispose.Add(h);
                }
                _handles.Clear();
                _handleOrder.Clear();
            }
            else
            {
                AssemblyHandle h;
                if (!_handles.TryGetValue(asmId, out h))
                {
                    SetErr(output, "handle_not_found", "assembly handle not found: " + asmId);
                    return;
                }
                _handles.Remove(asmId);
                _handleOrder.Remove(asmId);
                toDispose.Add(h);
            }
        }
        for (int i = 0; i < toDispose.Count; i++) DisposeHandle(toDispose[i], hostCtx);
        output["ok"] = "1";
        output["unloaded"] = toDispose.Count;
        output["unload_supported"] = true;
        output["resident_until_recycle"] = false;
#endif
    }

    private AssemblyHandle ResolveOrLoadHandle(Dictionary<string, object> args, Dictionary<string, object> output, Dictionary<string, object> hostCtx, bool defaultCache, out bool ephemeral)
    {
        ephemeral = false;
        string asmId = ArgString(args, "asm_id", "").Trim();
        if (asmId.Length > 0)
        {
            lock (_sync)
            {
                AssemblyHandle existing;
                if (_handles.TryGetValue(asmId, out existing)) return existing;
            }
            SetErr(output, "handle_not_found", "assembly handle not found: " + asmId);
            return null;
        }

        string blobId = ArgString(args, "blob_id", "").Trim();
        byte[] payload = null;
        if (blobId.Length > 0)
        {
            object blobBridge = hostCtx != null && hostCtx.ContainsKey("blob") ? hostCtx["blob"] : null;
            if (blobBridge == null)
            {
                SetErr(output, "connector_upgrade_required", "hostCtx blob bridge is unavailable on this connector");
                return null;
            }
            object[] holder = new object[1];
            bool ok = false;
            try { ok = blobBridge.Equals(new object[] { "take", blobId, holder }); }
            catch { ok = false; }
            if (!ok || !(holder[0] is byte[]))
            {
                SetErr(output, "blob_not_found", "staged blob not found: " + blobId);
                return null;
            }
            payload = (byte[])holder[0];
            if (payload.Length == 0 || payload.Length > MaxBlobPayloadBytes)
            {
                SetErr(output, "payload_too_large", "blob payload exceeds 16 MiB limit or is empty");
                return null;
            }
        }
        else
        {
            payload = ArgBytes(args, "payload");
            if (payload == null || payload.Length == 0)
            {
                string b64 = ArgString(args, "payload_b64", "").Trim();
                if (b64.Length > 0)
                {
                    try { payload = Convert.FromBase64String(b64); }
                    catch { SetErr(output, "invalid_argument", "invalid payload_b64"); return null; }
                }
            }
            if (payload == null || payload.Length == 0)
            {
                SetErr(output, "invalid_argument", "payload, blob_id, or asm_id is required");
                return null;
            }
            if (payload.Length > MaxInlinePayloadBytes)
            {
                SetErr(output, "payload_too_large", "inline payload exceeds 512 KiB limit (use blob_stage)");
                return null;
            }
        }

        string expectedSha = ArgString(args, "sha256", "").Trim().ToLowerInvariant();
        string actualSha = Sha256Hex(payload);
        if (expectedSha.Length > 0 && !string.Equals(expectedSha, actualSha, StringComparison.OrdinalIgnoreCase))
        {
            SetErr(output, "digest_mismatch", "assembly sha256 mismatch");
            return null;
        }

        string parentKind;
        List<string> bundleIds;
        if (!ParseParentSpec(args, output, out parentKind, out bundleIds)) return null;

#if !NET8_MODERN
        if (parentKind == "bcl_only" || parentKind == "bundle")
        {
            SetErr(output, "unsupported_parent_context", "parent.kind=" + parentKind + " requires .NET 8 collectible AssemblyLoadContext");
            return null;
        }
#endif

        PeValidationInfo peInfo;
        string peErrCode;
        string peErrMsg;
        if (!ValidateManagedPE(payload, out peInfo, out peErrCode, out peErrMsg))
        {
            SetErr(output, peErrCode, peErrMsg);
            return null;
        }

        bool isCoreRuntime = IsCoreRuntime();
        if (!isCoreRuntime && Environment.Version.Major == 2 && peInfo.MetadataVersion.StartsWith("v4.", StringComparison.OrdinalIgnoreCase))
        {
            SetErr(output, "target_framework_incompatible", "CLR 2.0/3.5 cannot load metadata version " + peInfo.MetadataVersion);
            return null;
        }

        bool cacheHandle = ArgBool(args, "cache", defaultCache);
        ephemeral = !cacheHandle;

        string newAsmId = "asm_" + RandomHex(6);
        List<string> acquiredLeases = new List<string>();
        Dictionary<string, object> services = hostCtx != null && hostCtx.ContainsKey("services") ? hostCtx["services"] as Dictionary<string, object> : null;
        string allowedRootsRaw = ExtractAllowedRoots(args);
        bool hasAllowedRoots = DotNetExecCommon.HasAllowedRoots(allowedRootsRaw);

        if (parentKind == "bundle")
        {
            if (services == null)
            {
                SetErr(output, "connector_upgrade_required", "hostCtx services registry unavailable");
                return null;
            }
            for (int i = 0; i < bundleIds.Count; i++)
            {
                string bndId = bundleIds[i];
                object svc;
                lock (services)
                {
                    services.TryGetValue("bundle:" + bndId, out svc);
                }
                if (svc == null)
                {
                    ReleaseBundleLeases(services, acquiredLeases, newAsmId);
                    SetErr(output, "bundle_not_found", "bundle handle not found: " + bndId);
                    return null;
                }
                if (hasAllowedRoots)
                {
                    bool allowed = false;
                    try { allowed = svc.Equals(new object[] { "check_allowed_roots", allowedRootsRaw }); }
                    catch { allowed = false; }
                    if (!allowed)
                    {
                        ReleaseBundleLeases(services, acquiredLeases, newAsmId);
                        SetErr(output, "path_not_allowed", "bundle path outside allowed_roots: " + bndId);
                        return null;
                    }
                }
                bool leased = false;
                try { leased = svc.Equals(new object[] { "acquire_lease", newAsmId }); }
                catch { leased = false; }
                if (!leased)
                {
                    ReleaseBundleLeases(services, acquiredLeases, newAsmId);
                    SetErr(output, "bundle_not_found", "failed to acquire lease for bundle: " + bndId);
                    return null;
                }
                acquiredLeases.Add(bndId);
            }
        }

        object alc = null;
        Assembly asm = null;
        try
        {
#if NET8_MODERN
            IsolatedAssemblyLoadContext isoAlc = new IsolatedAssemblyLoadContext("noone-" + newAsmId, parentKind, services, bundleIds);
            alc = isoAlc;
            asm = isoAlc.LoadFromStream(new MemoryStream(payload, false));
#else
            asm = Assembly.Load(payload);
#endif
            string tfmAttr;
            string tfmErr;
            if (!CheckTargetFrameworkCompatibility(asm, isCoreRuntime, out tfmAttr, out tfmErr))
            {
                UnloadAlc(alc);
                ReleaseBundleLeases(services, acquiredLeases, newAsmId);
                SetErr(output, "target_framework_incompatible", tfmErr);
                return null;
            }

            AssemblyHandle handle = new AssemblyHandle();
            handle.AsmId = newAsmId;
            handle.Sha256Hex = actualSha;
            handle.SizeBytes = payload.Length;
            handle.ParentKind = parentKind;
            handle.BundleIds = bundleIds;
            handle.AcquiredLeases = acquiredLeases;
            handle.Assembly = asm;
            handle.LoadContext = alc;
            handle.MetadataVersion = peInfo.MetadataVersion;
            handle.TargetFramework = tfmAttr;
            handle.IsDll = peInfo.IsDll;
            handle.IsILOnly = peInfo.IsILOnly;
            handle.CreatedAtTicks = DateTime.UtcNow.Ticks;

            if (!ephemeral)
            {
                AssemblyHandle evicted = null;
                lock (_sync)
                {
                    while (_handleOrder.Count >= MaxCachedHandles)
                    {
                        string oldId = _handleOrder[0];
                        _handleOrder.RemoveAt(0);
                        if (_handles.TryGetValue(oldId, out evicted))
                        {
                            _handles.Remove(oldId);
                            break;
                        }
                    }
                    _handles[newAsmId] = handle;
                    _handleOrder.Add(newAsmId);
                }
                if (evicted != null) DisposeHandle(evicted, hostCtx);
            }
            return handle;
        }
        catch (BadImageFormatException ex)
        {
            UnloadAlc(alc);
            ReleaseBundleLeases(services, acquiredLeases, newAsmId);
            SetErr(output, "bad_image_format", ex.Message);
            return null;
        }
        catch (Exception ex)
        {
            UnloadAlc(alc);
            ReleaseBundleLeases(services, acquiredLeases, newAsmId);
            SetErr(output, "load_failed", DescribeError(ex));
            return null;
        }
    }

    private static bool ParseParentSpec(Dictionary<string, object> args, Dictionary<string, object> output, out string parentKind, out List<string> bundleIds)
    {
        parentKind = "target_default";
        bundleIds = new List<string>();

        Dictionary<string, object> parentMap = args.ContainsKey("parent") ? args["parent"] as Dictionary<string, object> : null;
        if (parentMap != null)
        {
            string k = ArgString(parentMap, "kind", "").Trim().ToLowerInvariant();
            if (k.Length > 0) parentKind = k;
            AddBundleIdsFromObj(parentMap, "bundle_id", bundleIds);
            AddBundleIdsFromObj(parentMap, "bundle_ids", bundleIds);
        }

        string flatKind = ArgString(args, "parent_kind", "").Trim().ToLowerInvariant();
        if (flatKind.Length > 0) parentKind = flatKind;
        AddBundleIdsFromObj(args, "parent_bundle_id", bundleIds);
        AddBundleIdsFromObj(args, "parent_bundle_ids", bundleIds);
        AddBundleIdsFromObj(args, "bundle_id", bundleIds);
        AddBundleIdsFromObj(args, "bundle_ids", bundleIds);

        if (parentKind != "target_default" && parentKind != "bcl_only" && parentKind != "bundle")
        {
            SetErr(output, "invalid_argument", "unsupported parent.kind: " + parentKind);
            return false;
        }
        if (parentKind == "bundle" && bundleIds.Count == 0)
        {
            SetErr(output, "invalid_argument", "parent.kind=bundle requires bundle_id or bundle_ids");
            return false;
        }
        return true;
    }

    private static void AddBundleIdsFromObj(Dictionary<string, object> map, string key, List<string> dest)
    {
        object v;
        if (map == null || !map.TryGetValue(key, out v) || v == null) return;
        List<object> list = v as List<object>;
        if (list != null)
        {
            for (int i = 0; i < list.Count; i++)
            {
                string s = ObjToString(list[i]).Trim();
                if (s.Length > 0 && !dest.Contains(s)) dest.Add(s);
            }
            return;
        }
        string[] arr = v as string[];
        if (arr != null)
        {
            for (int i = 0; i < arr.Length; i++)
            {
                string s = (arr[i] ?? "").Trim();
                if (s.Length > 0 && !dest.Contains(s)) dest.Add(s);
            }
            return;
        }
        string raw = ObjToString(v);
        string[] parts = raw.Split(new char[] { ',', '\n', ';' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < parts.Length; i++)
        {
            string s = parts[i].Trim();
            if (s.Length > 0 && !dest.Contains(s)) dest.Add(s);
        }
    }

    private static bool ValidateManagedPE(byte[] data, out PeValidationInfo info, out string errCode, out string errMsg)
    {
        info = null;
        errCode = "";
        errMsg = "";

        if (data == null || data.Length < 64)
        {
            errCode = "bad_image_format";
            errMsg = "payload too small to be a valid PE image";
            return false;
        }
        if (data[0] != 0x4D || data[1] != 0x5A)
        {
            errCode = "bad_image_format";
            errMsg = "missing MZ DOS signature";
            return false;
        }
        uint lfanew = ReadUInt32LE(data, 0x3C);
        if (lfanew < 64u || lfanew > (uint)data.Length - 24u)
        {
            errCode = "bad_image_format";
            errMsg = "invalid PE header offset";
            return false;
        }
        int peOff = (int)lfanew;
        if (data[peOff] != 0x50 || data[peOff + 1] != 0x45 || data[peOff + 2] != 0 || data[peOff + 3] != 0)
        {
            errCode = "bad_image_format";
            errMsg = "missing PE\\0\\0 signature";
            return false;
        }

        int coff = peOff + 4;
        ushort numSections = ReadUInt16LE(data, coff + 2);
        ushort optSize = ReadUInt16LE(data, coff + 16);
        ushort characteristics = ReadUInt16LE(data, coff + 18);
        int opt = coff + 20;
        if (optSize < 96 || opt + optSize > data.Length)
        {
            errCode = "bad_image_format";
            errMsg = "invalid COFF optional header";
            return false;
        }

        ushort magic = ReadUInt16LE(data, opt);
        int ddCountOff;
        int ddBaseOff;
        if (magic == 0x010B)
        {
            ddCountOff = opt + 92;
            ddBaseOff = opt + 96;
        }
        else if (magic == 0x020B)
        {
            if (optSize < 112)
            {
                errCode = "bad_image_format";
                errMsg = "truncated PE32+ optional header";
                return false;
            }
            ddCountOff = opt + 108;
            ddBaseOff = opt + 112;
        }
        else
        {
            errCode = "bad_image_format";
            errMsg = "unknown PE optional header magic";
            return false;
        }

        uint numDataDirs = ReadUInt32LE(data, ddCountOff);
        if (numDataDirs <= 14 || ddBaseOff + 15 * 8 > opt + optSize)
        {
            errCode = "native_image_unsupported";
            errMsg = "PE image has no CLR CLI data directory";
            return false;
        }

        uint cliRva = ReadUInt32LE(data, ddBaseOff + 14 * 8);
        uint cliSize = ReadUInt32LE(data, ddBaseOff + 14 * 8 + 4);
        if (cliRva == 0 || cliSize < 72)
        {
            errCode = "native_image_unsupported";
            errMsg = "native PE image without CLI header is unsupported";
            return false;
        }

        int secTable = opt + optSize;
        if ((long)secTable + (long)numSections * 40L > data.Length)
        {
            errCode = "bad_image_format";
            errMsg = "section headers exceed image length";
            return false;
        }

        int cliOff = RvaToFileOffset(data, secTable, numSections, cliRva);
        if (cliOff < 0 || cliOff + 72 > data.Length)
        {
            errCode = "bad_image_format";
            errMsg = "CLI header RVA cannot be mapped";
            return false;
        }

        uint metadataRva = ReadUInt32LE(data, cliOff + 8);
        uint metadataSize = ReadUInt32LE(data, cliOff + 12);
        uint cliFlags = ReadUInt32LE(data, cliOff + 16);
        if ((cliFlags & 0x00000001u) == 0)
        {
            errCode = "mixed_mode_unsupported";
            errMsg = "assembly is not IL-only (mixed-mode assemblies are unsupported)";
            return false;
        }
        if (!DotNetExecCommon.CheckPeBitnessCompatibility(magic, cliFlags, out errCode, out errMsg))
        {
            return false;
        }

        string mdVersion = "";
        if (metadataRva != 0 && metadataSize >= 16)
        {
            int mdOff = RvaToFileOffset(data, secTable, numSections, metadataRva);
            if (mdOff >= 0 && mdOff + 16 <= data.Length && ReadUInt32LE(data, mdOff) == 0x424A5342u)
            {
                uint verLen = ReadUInt32LE(data, mdOff + 12);
                if (verLen > 0 && verLen <= 128 && mdOff + 16 + (int)verLen <= data.Length)
                {
                    mdVersion = Encoding.UTF8.GetString(data, mdOff + 16, (int)verLen).TrimEnd('\0');
                }
            }
        }

        info = new PeValidationInfo();
        info.IsDll = (characteristics & 0x2000) != 0;
        info.IsILOnly = true;
        info.MetadataVersion = mdVersion;
        return true;
    }

    private static int RvaToFileOffset(byte[] data, int secTable, int numSections, uint rva)
    {
        return DotNetExecCommon.RvaToFileOffset(data, secTable, numSections, rva);
    }

    private static bool CheckTargetFrameworkCompatibility(Assembly asm, bool isCoreRuntime, out string tfmAttr, out string errMsg)
    {
        tfmAttr = "";
        errMsg = "";
        try
        {
            IList<CustomAttributeData> attrs = CustomAttributeData.GetCustomAttributes(asm);
            for (int i = 0; i < attrs.Count; i++)
            {
                Type attrType = attrs[i].Constructor != null ? attrs[i].Constructor.DeclaringType : null;
                if (attrType != null && attrType.FullName == "System.Runtime.Versioning.TargetFrameworkAttribute")
                {
                    if (attrs[i].ConstructorArguments.Count > 0)
                    {
                        tfmAttr = Convert.ToString(attrs[i].ConstructorArguments[0].Value, CultureInfo.InvariantCulture) ?? "";
                    }
                    break;
                }
            }
        }
        catch { }

        if (tfmAttr.Length > 0)
        {
            if (!isCoreRuntime && tfmAttr.StartsWith(".NETCoreApp", StringComparison.OrdinalIgnoreCase))
            {
                errMsg = "target runtime is .NET Framework/Mono, cannot run " + tfmAttr;
                return false;
            }
            if (!isCoreRuntime && Environment.Version.Major == 2 && tfmAttr.StartsWith(".NETFramework,Version=v4.", StringComparison.OrdinalIgnoreCase))
            {
                errMsg = "target CLR 2.0/3.5 cannot run " + tfmAttr;
                return false;
            }
            if (isCoreRuntime && tfmAttr.StartsWith(".NETCoreApp,Version=v", StringComparison.OrdinalIgnoreCase))
            {
                int vIdx = tfmAttr.IndexOf("Version=v", StringComparison.OrdinalIgnoreCase);
                if (vIdx >= 0)
                {
                    string verStr = tfmAttr.Substring(vIdx + 9);
                    int comma = verStr.IndexOf(',');
                    if (comma >= 0) verStr = verStr.Substring(0, comma);
                    int maj, min;
                    if (TryParseTwoVersionInts(verStr, out maj, out min))
                    {
                        if (maj > Environment.Version.Major || (maj == Environment.Version.Major && min > Environment.Version.Minor))
                        {
                            errMsg = "assembly targets " + tfmAttr + " which exceeds host runtime .NET " + Environment.Version.Major + "." + Environment.Version.Minor;
                            return false;
                        }
                    }
                }
            }
        }

        if (!isCoreRuntime)
        {
            try
            {
                AssemblyName[] refs = asm.GetReferencedAssemblies();
                for (int i = 0; i < refs.Length; i++)
                {
                    if (string.Equals(refs[i].Name, "System.Runtime", StringComparison.OrdinalIgnoreCase) && refs[i].Version != null && refs[i].Version.Major >= 5)
                    {
                        errMsg = "assembly references .NET " + refs[i].Version.Major + " System.Runtime on .NET Framework/Mono";
                        return false;
                    }
                }
            }
            catch { }
        }
        return true;
    }

    private static bool TryParseTwoVersionInts(string s, out int major, out int minor)
    {
        major = 0;
        minor = 0;
        if (string.IsNullOrEmpty(s)) return false;
        string[] parts = s.Trim().Split('.');
        if (parts.Length == 0 || !int.TryParse(parts[0], NumberStyles.Integer, CultureInfo.InvariantCulture, out major)) return false;
        if (parts.Length >= 2) int.TryParse(parts[1], NumberStyles.Integer, CultureInfo.InvariantCulture, out minor);
        return true;
    }

    private static bool IsCoreRuntime()
    {
#if NET8_MODERN
        return true;
#else
        return Environment.Version.Major >= 5;
#endif
    }

    private static bool IsDynamicCodeSupported()
    {
#if NET8_MODERN
        return RuntimeFeature.IsDynamicCodeSupported;
#else
        try
        {
            Type rf = Type.GetType("System.Runtime.CompilerServices.RuntimeFeature")
                ?? Type.GetType("System.Runtime.CompilerServices.RuntimeFeature, System.Runtime");
            if (rf != null)
            {
                PropertyInfo p = rf.GetProperty("IsDynamicCodeSupported", BindingFlags.Public | BindingFlags.Static);
                if (p != null)
                {
                    object v = p.GetValue(null, null);
                    if (v is bool) return (bool)v;
                }
            }
        }
        catch { }
        return true;
#endif
    }

    private static Type[] SafeGetTypes(Assembly asm)
    {
        try { return asm.GetTypes(); }
        catch (ReflectionTypeLoadException ex) { return ex.Types ?? new Type[0]; }
    }

    private static Type FindType(Assembly asm, string name)
    {
        Type t = asm.GetType(name, false);
        if (t != null) return t;
        Type[] all = SafeGetTypes(asm);
        for (int i = 0; i < all.Length; i++)
        {
            if (all[i] != null && string.Equals(all[i].FullName, name, StringComparison.Ordinal)) return all[i];
        }
        Type simpleMatch = null;
        for (int i = 0; i < all.Length; i++)
        {
            if (all[i] != null && string.Equals(all[i].Name, name, StringComparison.Ordinal))
            {
                if (simpleMatch != null) return null;
                simpleMatch = all[i];
            }
        }
        return simpleMatch;
    }

    private static MethodInfo FindEntryPoint(Assembly asm)
    {
        if (asm.EntryPoint != null) return asm.EntryPoint;
        Type[] all = SafeGetTypes(asm);
        MethodInfo fallback = null;
        for (int i = 0; i < all.Length; i++)
        {
            Type t = all[i];
            if (t == null) continue;
            MethodInfo[] ms = t.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Static | BindingFlags.DeclaredOnly);
            for (int j = 0; j < ms.Length; j++)
            {
                if (!string.Equals(ms[j].Name, "Main", StringComparison.Ordinal)) continue;
                ParameterInfo[] ps = ms[j].GetParameters();
                if (ps.Length == 0 || (ps.Length == 1 && ps[0].ParameterType == typeof(string[])))
                {
                    if (string.Equals(t.Name, "Program", StringComparison.Ordinal)) return ms[j];
                    if (fallback == null) fallback = ms[j];
                }
            }
        }
        return fallback;
    }

    private static bool ResolveMethod(
        Type targetType,
        string methodName,
        List<object> rawArgs,
        List<string> explicitParamTypes,
        out MethodInfo chosen,
        out object[] boundArgs,
        out string errCode,
        out string errMsg,
        out string availableMethods)
    {
        chosen = null;
        boundArgs = null;
        errCode = "";
        errMsg = "";
        availableMethods = "";

        MethodInfo[] all = targetType.GetMethods(BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.Static | BindingFlags.Instance);
        List<MethodInfo> named = new List<MethodInfo>();
        StringBuilder availSb = new StringBuilder();
        for (int i = 0; i < all.Length; i++)
        {
            if (string.Equals(all[i].Name, methodName, StringComparison.Ordinal) && !all[i].IsGenericMethodDefinition)
            {
                named.Add(all[i]);
                if (availSb.Length > 0) availSb.Append('\n');
                availSb.Append(FormatMethodSignature(all[i]));
            }
        }
        availableMethods = availSb.ToString();
        if (named.Count == 0)
        {
            errCode = "method_not_found";
            errMsg = "method not found: " + targetType.FullName + "." + methodName;
            return false;
        }

        List<MethodInfo> matchedMethods = new List<MethodInfo>();
        List<object[]> matchedArgs = new List<object[]>();
        List<int> matchedScores = new List<int>();
        int bestScore = int.MaxValue;

        for (int i = 0; i < named.Count; i++)
        {
            MethodInfo mi = named[i];
            ParameterInfo[] ps = mi.GetParameters();
            if (explicitParamTypes != null && explicitParamTypes.Count > 0)
            {
                if (ps.Length != explicitParamTypes.Count) continue;
                bool typesMatch = true;
                for (int p = 0; p < ps.Length; p++)
                {
                    string ptFull = ps[p].ParameterType.FullName ?? "";
                    string ptName = ps[p].ParameterType.Name ?? "";
                    if (!string.Equals(ptFull, explicitParamTypes[p], StringComparison.OrdinalIgnoreCase)
                        && !string.Equals(ptName, explicitParamTypes[p], StringComparison.OrdinalIgnoreCase))
                    {
                        typesMatch = false;
                        break;
                    }
                }
                if (!typesMatch) continue;
            }

            object[] converted;
            int score;
            if (TryBindParameters(ps, rawArgs, out converted, out score))
            {
                matchedMethods.Add(mi);
                matchedArgs.Add(converted);
                matchedScores.Add(score);
                if (score < bestScore) bestScore = score;
            }
        }

        if (matchedMethods.Count == 0)
        {
            errCode = "method_not_found";
            errMsg = "no overload of " + methodName + " matches " + rawArgs.Count + " argument(s)";
            return false;
        }

        int bestCount = 0;
        int bestIdx = -1;
        for (int i = 0; i < matchedMethods.Count; i++)
        {
            if (matchedScores[i] == bestScore)
            {
                bestCount++;
                bestIdx = i;
            }
        }

        if (bestCount > 1)
        {
            errCode = "ambiguous_method";
            errMsg = "ambiguous overload for " + targetType.FullName + "." + methodName;
            return false;
        }

        chosen = matchedMethods[bestIdx];
        boundArgs = matchedArgs[bestIdx];
        return true;
    }

    private static bool TryBindParameters(ParameterInfo[] ps, List<object> rawArgs, out object[] converted, out int score)
    {
        converted = null;
        score = 0;

        int requiredCount = 0;
        for (int i = 0; i < ps.Length; i++)
        {
            if (!ps[i].IsOptional) requiredCount++;
        }
        if (rawArgs.Count < requiredCount || rawArgs.Count > ps.Length) return false;

        object[] res = new object[ps.Length];
        for (int i = 0; i < ps.Length; i++)
        {
            if (i >= rawArgs.Count)
            {
                res[i] = ps[i].DefaultValue;
                score += 2;
                continue;
            }
            int argScore;
            object val;
            if (!TryConvertArg(rawArgs[i], ps[i].ParameterType, out val, out argScore)) return false;
            res[i] = val;
            score += argScore;
        }
        converted = res;
        return true;
    }

    private static bool TryConvertArg(object raw, Type targetType, out object val, out int score)
    {
        val = null;
        score = 0;

        if (raw == null)
        {
            if (!targetType.IsValueType || Nullable.GetUnderlyingType(targetType) != null)
            {
                score = 1;
                return true;
            }
            return false;
        }

        Type underlying = Nullable.GetUnderlyingType(targetType);
        Type effective = underlying ?? targetType;

        if (effective.IsAssignableFrom(raw.GetType()))
        {
            val = raw;
            score = underlying == null ? 0 : 1;
            return true;
        }

        if (effective == typeof(byte[]) && raw is string)
        {
            try
            {
                val = Convert.FromBase64String((string)raw);
                score = 2;
                return true;
            }
            catch { return false; }
        }

        if (effective == typeof(string[]))
        {
            List<object> list = raw as List<object>;
            if (list != null)
            {
                string[] arr = new string[list.Count];
                for (int i = 0; i < list.Count; i++) arr[i] = ObjToString(list[i]);
                val = arr;
                score = 1;
                return true;
            }
            if (raw is string)
            {
                val = new string[] { (string)raw };
                score = 2;
                return true;
            }
            return false;
        }

        string s = raw is byte[] ? Encoding.UTF8.GetString((byte[])raw) : Convert.ToString(raw, CultureInfo.InvariantCulture);
        if (effective == typeof(string))
        {
            val = s;
            score = 1;
            return true;
        }
        if (effective == typeof(bool))
        {
            if (raw is bool) { val = raw; score = 0; return true; }
            string sl = (s ?? "").Trim().ToLowerInvariant();
            if (sl == "true" || sl == "1") { val = true; score = 1; return true; }
            if (sl == "false" || sl == "0") { val = false; score = 1; return true; }
            return false;
        }
        if (effective.IsEnum)
        {
            try
            {
                val = Enum.Parse(effective, s, true);
                score = 1;
                return true;
            }
            catch { return false; }
        }
        if (effective == typeof(Guid))
        {
            try
            {
                val = new Guid(s);
                score = 1;
                return true;
            }
            catch { return false; }
        }
        if (effective == typeof(IntPtr))
        {
            long addr;
            if (TryParseInt64Flexible(s, out addr))
            {
                val = new IntPtr(addr);
                score = 1;
                return true;
            }
            return false;
        }
        if (effective == typeof(UIntPtr))
        {
            long addr;
            if (TryParseInt64Flexible(s, out addr) && addr >= 0)
            {
                val = new UIntPtr((ulong)addr);
                score = 1;
                return true;
            }
            return false;
        }
        if (effective == typeof(char))
        {
            if (s != null && s.Length == 1) { val = s[0]; score = 1; return true; }
            return false;
        }
        if (effective == typeof(DateTime))
        {
            DateTime dt;
            if (DateTime.TryParse(s, CultureInfo.InvariantCulture, DateTimeStyles.RoundtripKind, out dt))
            {
                val = dt;
                score = 1;
                return true;
            }
            return false;
        }

        try
        {
            val = Convert.ChangeType(raw is string ? (object)s : raw, effective, CultureInfo.InvariantCulture);
            score = 1;
            return true;
        }
        catch
        {
            try
            {
                val = Convert.ChangeType(s, effective, CultureInfo.InvariantCulture);
                score = 2;
                return true;
            }
            catch { return false; }
        }
    }

    private static bool TryParseInt64Flexible(string raw, out long value)
    {
        value = 0;
        string s = (raw ?? "").Trim();
        if (s.StartsWith("0x", StringComparison.OrdinalIgnoreCase))
        {
            return long.TryParse(s.Substring(2), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out value);
        }
        return long.TryParse(s, NumberStyles.Integer, CultureInfo.InvariantCulture, out value);
    }

    private static List<object> ParseInvokeArgs(Dictionary<string, object> args)
    {
        object v;
        if (!args.TryGetValue("args", out v) || v == null)
        {
            string json = ArgString(args, "args_json", "").Trim();
            if (json.Length > 0) return ParseJsonArray(json);
            return new List<object>();
        }
        if (v is List<object>) return (List<object>)v;
        if (v is object[])
        {
            List<object> res = new List<object>();
            object[] arr = (object[])v;
            for (int i = 0; i < arr.Length; i++) res.Add(arr[i]);
            return res;
        }
        if (v is string[])
        {
            List<object> res = new List<object>();
            string[] arr = (string[])v;
            for (int i = 0; i < arr.Length; i++) res.Add(arr[i]);
            return res;
        }
        string s = v is byte[] ? Encoding.UTF8.GetString((byte[])v) : Convert.ToString(v, CultureInfo.InvariantCulture);
        if (string.IsNullOrEmpty(s) || s.Trim().Length == 0) return new List<object>();
        string trimmed = s.Trim();
        if (trimmed.StartsWith("[", StringComparison.Ordinal) && trimmed.EndsWith("]", StringComparison.Ordinal))
        {
            return ParseJsonArray(trimmed);
        }
        List<object> single = new List<object>();
        single.Add(s);
        return single;
    }

    private static List<string> ParseMainArgs(Dictionary<string, object> args)
    {
        List<string> result = new List<string>();
        object v;
        if (!args.TryGetValue("args", out v) || v == null) return result;
        if (v is List<object>)
        {
            List<object> l = (List<object>)v;
            for (int i = 0; i < l.Count; i++) result.Add(ObjToString(l[i]));
            return result;
        }
        if (v is string[])
        {
            string[] a = (string[])v;
            for (int i = 0; i < a.Length; i++) result.Add(a[i] ?? "");
            return result;
        }
        string s = v is byte[] ? Encoding.UTF8.GetString((byte[])v) : Convert.ToString(v, CultureInfo.InvariantCulture);
        if (string.IsNullOrEmpty(s)) return result;
        string trimmed = s.Trim();
        if (trimmed.StartsWith("[", StringComparison.Ordinal) && trimmed.EndsWith("]", StringComparison.Ordinal))
        {
            List<object> parsed = ParseJsonArray(trimmed);
            for (int i = 0; i < parsed.Count; i++) result.Add(ObjToString(parsed[i]));
            return result;
        }
        string[] lines = s.Split(new char[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < lines.Length; i++) result.Add(lines[i]);
        return result;
    }

    private static List<object> ParseJsonArray(string json)
    {
        int idx = 0;
        SkipWs(json, ref idx);
        if (idx >= json.Length || json[idx] != '[') return new List<object>();
        idx++;
        List<object> items = new List<object>();
        SkipWs(json, ref idx);
        if (idx < json.Length && json[idx] == ']') { idx++; return items; }
        while (idx < json.Length)
        {
            SkipWs(json, ref idx);
            items.Add(ParseJsonScalar(json, ref idx));
            SkipWs(json, ref idx);
            if (idx < json.Length && json[idx] == ',') { idx++; continue; }
            if (idx < json.Length && json[idx] == ']') { idx++; break; }
            break;
        }
        return items;
    }

    private static object ParseJsonScalar(string s, ref int idx)
    {
        if (idx >= s.Length) return null;
        char c = s[idx];
        if (c == '"')
        {
            idx++;
            StringBuilder sb = new StringBuilder();
            while (idx < s.Length)
            {
                char ch = s[idx++];
                if (ch == '"') break;
                if (ch == '\\' && idx < s.Length)
                {
                    char esc = s[idx++];
                    if (esc == 'n') sb.Append('\n');
                    else if (esc == 'r') sb.Append('\r');
                    else if (esc == 't') sb.Append('\t');
                    else if (esc == 'u' && idx + 4 <= s.Length)
                    {
                        int code;
                        if (int.TryParse(s.Substring(idx, 4), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out code))
                        {
                            sb.Append((char)code);
                            idx += 4;
                        }
                    }
                    else sb.Append(esc);
                }
                else sb.Append(ch);
            }
            return sb.ToString();
        }
        int start = idx;
        while (idx < s.Length && s[idx] != ',' && s[idx] != ']' && !char.IsWhiteSpace(s[idx])) idx++;
        string tok = s.Substring(start, idx - start);
        if (tok == "null") return null;
        if (tok == "true") return true;
        if (tok == "false") return false;
        long lv;
        if (long.TryParse(tok, NumberStyles.Integer, CultureInfo.InvariantCulture, out lv))
        {
            if (lv >= int.MinValue && lv <= int.MaxValue) return (int)lv;
            return lv;
        }
        double dv;
        if (double.TryParse(tok, NumberStyles.Float, CultureInfo.InvariantCulture, out dv)) return dv;
        return tok;
    }

    private static void SkipWs(string s, ref int idx)
    {
        while (idx < s.Length && char.IsWhiteSpace(s[idx])) idx++;
    }

    private static List<string> ParseStringList(Dictionary<string, object> args, string key)
    {
        List<string> res = new List<string>();
        AddBundleIdsFromObj(args, key, res);
        return res;
    }

    private static string FormatMethodSignature(MethodInfo mi)
    {
        StringBuilder sb = new StringBuilder();
        sb.Append(mi.ReturnType != null ? mi.ReturnType.Name : "void").Append(' ').Append(mi.Name).Append('(');
        ParameterInfo[] ps = mi.GetParameters();
        for (int i = 0; i < ps.Length; i++)
        {
            if (i > 0) sb.Append(", ");
            sb.Append(ps[i].ParameterType != null ? ps[i].ParameterType.Name : "object");
            if (!string.IsNullOrEmpty(ps[i].Name)) sb.Append(' ').Append(ps[i].Name);
        }
        sb.Append(')');
        return sb.ToString();
    }

    private static string FormatReturnValue(object val)
    {
        if (val == null) return "";
        if (val is byte[]) return Convert.ToBase64String((byte[])val);
        return Convert.ToString(val, CultureInfo.InvariantCulture) ?? "";
    }

    private void CloseAllHandles()
    {
        List<AssemblyHandle> list = new List<AssemblyHandle>();
        Dictionary<string, object> hostCtx;
        lock (_sync)
        {
            hostCtx = _lastHostCtx;
            _lastHostCtx = null;
            for (int i = 0; i < _handleOrder.Count; i++)
            {
                AssemblyHandle h;
                if (_handles.TryGetValue(_handleOrder[i], out h)) list.Add(h);
            }
            _handles.Clear();
            _handleOrder.Clear();
        }
        for (int i = 0; i < list.Count; i++) DisposeHandle(list[i], hostCtx);
    }

    private static void DisposeHandle(AssemblyHandle handle, Dictionary<string, object> hostCtx)
    {
        if (handle == null) return;
        Dictionary<string, object> services = hostCtx != null && hostCtx.ContainsKey("services") ? hostCtx["services"] as Dictionary<string, object> : null;
        ReleaseBundleLeases(services, handle.AcquiredLeases, handle.AsmId);
        UnloadAlc(handle.LoadContext);
        handle.LoadContext = null;
        handle.Assembly = null;
    }

    private static void ReleaseBundleLeases(Dictionary<string, object> services, List<string> bundleIds, string leaseId)
    {
        if (services == null || bundleIds == null || bundleIds.Count == 0) return;
        for (int i = 0; i < bundleIds.Count; i++)
        {
            object svc;
            lock (services)
            {
                services.TryGetValue("bundle:" + bundleIds[i], out svc);
            }
            if (svc != null)
            {
                try { svc.Equals(new object[] { "release_lease", leaseId }); } catch { }
            }
        }
    }

    private static void UnloadAlc(object alc)
    {
#if NET8_MODERN
        AssemblyLoadContext ctx = alc as AssemblyLoadContext;
        if (ctx != null)
        {
            try { ctx.Unload(); } catch { }
        }
#endif
    }

    private static void SetUnloadFlags(Dictionary<string, object> output)
    {
#if NET8_MODERN
        output["unload_supported"] = true;
        output["resident_until_recycle"] = false;
#else
        output["unload_supported"] = false;
        output["resident_until_recycle"] = true;
#endif
    }

    private static string CapUtf8(string s, int maxBytes, out bool truncated)
    {
        return DotNetExecCommon.CapUtf8(s, maxBytes, out truncated);
    }

    private static string ExtractAllowedRoots(Dictionary<string, object> args)
    {
        if (args == null) return "";
        object v;
        if (!args.TryGetValue("allowed_roots", out v) || v == null) return "";
        if (v is List<object>)
        {
            List<object> list = (List<object>)v;
            StringBuilder sb = new StringBuilder();
            for (int i = 0; i < list.Count; i++)
            {
                string item = ObjToString(list[i]).Trim();
                if (item.Length == 0) continue;
                if (sb.Length > 0) sb.Append('\n');
                sb.Append(item);
            }
            return sb.ToString();
        }
        return ObjToString(v);
    }

    private static ushort ReadUInt16LE(byte[] b, int off)
    {
        return (ushort)(b[off] | (b[off + 1] << 8));
    }

    private static uint ReadUInt32LE(byte[] b, int off)
    {
        return (uint)(b[off] | (b[off + 1] << 8) | (b[off + 2] << 16) | (b[off + 3] << 24));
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
