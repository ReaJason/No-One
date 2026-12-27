using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net.NetworkInformation;
using System.Net.Sockets;
using System.Reflection;
using System.Runtime;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using Microsoft.Win32;

/// <summary>
/// NoOne Thin Diagnostic Collector Plugin (diag.sys_info v1.0.0) for .NET Framework 3.5+ / Mono / .NET Core / .NET 6-9.
/// Collects raw target-side facts ONLY; all hashing, parsing, normalization, and derivation happen in Go.
/// </summary>
public sealed class NoOnePlugin
{
    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string action = ctx[0] as string;
        if (action == "close") return true;
        if (action != "exec" || ctx.Length < 3) return false;
        Dictionary<string, object> nestedArgs = ctx[1] as Dictionary<string, object>;
        Dictionary<string, object> nestedOutput = ctx[2] as Dictionary<string, object>;
        if (nestedArgs != null && nestedOutput != null)
        {
            Dictionary<string, byte[]> convertedOutput = new Dictionary<string, byte[]>();
            RunProbe(ToLegacy(nestedArgs), convertedOutput);
            foreach (KeyValuePair<string, byte[]> pair in convertedOutput) nestedOutput[pair.Key] = pair.Value;
            return true;
        }
        Dictionary<string, byte[]> args = ctx[1] as Dictionary<string, byte[]>;
        Dictionary<string, byte[]> output = ctx[2] as Dictionary<string, byte[]>;
        if (args == null || output == null) return false;
        RunProbe(args, output);
        return true;
    }

    public override int GetHashCode() { return 0x44494147; }

    private static void RunProbe(Dictionary<string, byte[]> args, Dictionary<string, byte[]> output)
    {
        List<string> warnings = new List<string>();
        string scope = GetArg(args, "scope", "basic");
        string customSecs = GetArg(args, "sections", "");
        bool isHs = scope == "handshake", isFull = scope == "full", isCustom = scope == "custom";

        bool incProc = !isHs && (!isCustom || HasSec(customSecs, "process"));
        bool incCont = !isHs && (!isCustom || HasSec(customSecs, "container"));
        bool incMem = !isHs && (!isCustom || HasSec(customSecs, "memory"));
        bool incFs = !isHs && (!isCustom || HasSec(customSecs, "filesystem"));
        bool incNet = OvBool(args, "include_network", !isHs && (!isCustom || HasSec(customSecs, "network")));
        bool incExt = OvBool(args, "include_extensions", !isHs && (!isCustom || HasSec(customSecs, "extensions")));
        bool incEnv = OvBool(args, "include_env", !isHs && (!isCustom || HasSec(customSecs, "env")));
        bool incSec = !isHs && (!isCustom || HasSec(customSecs, "security_context"));
        bool incMounts = OvBool(args, "include_mounts", isFull);
        bool incDet = OvBool(args, "include_runtime_details", !isHs);

        string clrVer = Environment.Version.ToString();
        string fwDesc = ProbeRtInfo("FrameworkDescription");
        string osDesc = ProbeRtInfo("OSDescription") ?? Environment.OSVersion.ToString();
        string osArch = ProbeRtInfo("OSArchitecture") ?? ProbeRtInfo("ProcessArchitecture") ?? (IntPtr.Size == 8 ? "amd64" : "386");
        bool isCore = fwDesc != null && (fwDesc.IndexOf(".NET Core", StringComparison.OrdinalIgnoreCase) >= 0
            || (fwDesc.StartsWith(".NET ") && fwDesc.IndexOf("Framework", StringComparison.OrdinalIgnoreCase) < 0));
        bool alc = HasCollectibleAlc();
        bool isWindows = Path.DirectorySeparatorChar == '\\';
        bool isLinux = osDesc.IndexOf("Linux", StringComparison.OrdinalIgnoreCase) >= 0;
        if (!isLinux && Path.DirectorySeparatorChar == '/')
        {
            string osType = ReadSmall("/proc/sys/kernel/ostype", 64);
            if (osType != null && osType.IndexOf("Linux", StringComparison.OrdinalIgnoreCase) >= 0)
            {
                isLinux = true;
                osDesc = "Linux " + Environment.OSVersion.Version.ToString();
            }
        }

        Assembly[] asms = new Assembly[0];
        try { asms = AppDomain.CurrentDomain.GetAssemblies(); } catch { }
        bool isAspNetCore = false, isSystemWeb = false;
        List<string> asmNames = new List<string>();
        for (int i = 0; i < asms.Length; i++)
        {
            string an = asms[i].GetName().Name ?? "";
            if (an.Length == 0) continue;
            asmNames.Add(an);
            if (an.StartsWith("Microsoft.AspNetCore", StringComparison.OrdinalIgnoreCase)) isAspNetCore = true;
            if (string.Equals(an, "System.Web", StringComparison.OrdinalIgnoreCase)) isSystemWeb = true;
        }

        string tmpDir = Path.GetTempPath();
        bool tmpW = ProbeTempWritable(tmpDir);
        string osVersion = Environment.OSVersion.Version.ToString();
        string kernelVersion = isLinux ? ReadSmall("/proc/sys/kernel/osrelease", 128) : null;
        if (isWindows)
        {
            WindowsVersionInfo versionInfo;
            if (TryGetWindowsVersion(out versionInfo))
            {
                osVersion = versionInfo.Major + "." + versionInfo.Minor + "." + versionInfo.Build;
                kernelVersion = versionInfo.Build.ToString();
            }
        }
        Process curProc = null;
        try { curProc = Process.GetCurrentProcess(); } catch { warnings.Add("process:unavailable"); }

        StringBuilder sb = new StringBuilder(2048);
        sb.Append("{\"runtime\":{");
        Kv(sb, "language", "dotnet", false);
        Kv(sb, "language_version", !string.IsNullOrEmpty(fwDesc) ? fwDesc : clrVer, true);
        Kv(sb, "implementation", isCore ? ".NET CoreCLR" : ".NET CLR", true);
        Kv(sb, "vendor", "Microsoft", true);
        Kv(sb, "framework", isAspNetCore ? "aspnet-core" : (isSystemWeb ? "aspnet" : "standalone"), true);
        Kv(sb, "sapi_or_host", isAspNetCore ? "aspnet-core" : (isSystemWeb ? "iis-aspnet" : "dotnet-standalone"), true);
        sb.Append(",\"bitness\":").Append(IntPtr.Size * 8).Append(",\"reactive\":false");
        try { Kv(sb, "charset", Encoding.Default.WebName, true); } catch { }
        try { Kv(sb, "timezone", TimeZoneInfo.Local.Id, true); } catch { }
        if (incDet)
        {
            int wa, ioa, wm, iom;
            ThreadPool.GetAvailableThreads(out wa, out ioa);
            ThreadPool.GetMaxThreads(out wm, out iom);
            sb.Append(",\"details\":{\"dotnet\":{");
            Kv(sb, "clr_version", clrVer, false);
            if (!string.IsNullOrEmpty(fwDesc)) Kv(sb, "framework_description", fwDesc, true);
            sb.Append(",\"is_core\":").Append(B(isCore));
            Kv(sb, "app_domain_name", AppDomain.CurrentDomain.FriendlyName, true);
            sb.Append(",\"is_iis_hosted\":").Append(B(isSystemWeb))
              .Append(",\"is_aspnet_core\":").Append(B(isAspNetCore))
              .Append(",\"threadpool_worker_avail\":").Append(wa)
              .Append(",\"threadpool_worker_max\":").Append(wm)
              .Append(",\"threadpool_io_avail\":").Append(ioa)
              .Append(",\"threadpool_io_max\":").Append(iom);
            Kv(sb, "gc_latency_mode", GCSettings.LatencyMode.ToString(), true);
            sb.Append(",\"assembly_load_context_collectible\":").Append(B(alc));
            bool hasDynSup, dynSup;
            ProbeRuntimeFeature("IsDynamicCodeSupported", out hasDynSup, out dynSup);
            if (!hasDynSup && !isCore && Type.GetType("System.Reflection.Emit.DynamicMethod") != null)
            {
                hasDynSup = true;
                dynSup = true;
            }
            if (hasDynSup) sb.Append(",\"dynamic_code_supported\":").Append(B(dynSup));
            bool hasDynCmp, dynCmp;
            ProbeRuntimeFeature("IsDynamicCodeCompiled", out hasDynCmp, out dynCmp);
            if (!hasDynCmp && !isCore && hasDynSup)
            {
                hasDynCmp = true;
                dynCmp = dynSup;
            }
            if (hasDynCmp) sb.Append(",\"dynamic_code_compiled\":").Append(B(dynCmp));
            sb.Append(",\"codedom_available\":").Append(B(ProbeCodeDomAvailable()));
            bool hasShadowCopy, shadowCopy;
            ProbeShadowCopy(out hasShadowCopy, out shadowCopy);
            if (hasShadowCopy) sb.Append(",\"shadow_copy_enabled\":").Append(B(shadowCopy));
            sb.Append("}}");
        }
        sb.Append('}');

        // host
        sb.Append(",\"host\":{");
        Kv(sb, "hostname", Environment.MachineName ?? "", false);
        Kv(sb, "os_name", osDesc, true);
        Kv(sb, "os_version", osVersion, true);
        if (!string.IsNullOrEmpty(kernelVersion)) Kv(sb, "kernel_version", kernelVersion, true);
        Kv(sb, "arch", osArch, true);
        if (isLinux)
        {
            string libcFamily = DetectLinuxLibcFamily();
            if (!string.IsNullOrEmpty(libcFamily)) Kv(sb, "libc_family", libcFamily, true);
        }
        if (!isHs) sb.Append(",\"cpu_cores\":").Append(Environment.ProcessorCount);
        sb.Append('}');

        // process
        if (incProc)
        {
            sb.Append(",\"process\":{");
            bool f = true;
            if (curProc != null)
            {
                try { sb.Append("\"pid\":").Append(curProc.Id); f = false; } catch { }
                try
                {
                    DateTime st = curProc.StartTime.ToUniversalTime();
                    long stMs = (long)(st - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalMilliseconds;
                    sb.Append(f ? "" : ",").Append("\"start_time_unix_ms\":").Append(stMs)
                      .Append(",\"uptime_sec\":").Append((long)(DateTime.UtcNow - st).TotalSeconds);
                    f = false;
                }
                catch { }
                try { sb.Append(f ? "" : ",").Append("\"thread_count\":").Append(curProc.Threads.Count); f = false; } catch { }
                try { sb.Append(f ? "" : ",").Append("\"handle_count\":").Append(curProc.HandleCount); f = false; } catch { }
                try { sb.Append(f ? "" : ",").Append("\"cpu_time_ms\":").Append((long)curProc.TotalProcessorTime.TotalMilliseconds); f = false; } catch { }
            }
            if (!string.IsNullOrEmpty(Environment.UserName)) Kv(sb, "user", Environment.UserName, !f);
            sb.Append('}');
        }

        if (incCont) sb.Append(",\"container\":{\"is_container\":false,\"runtime\":\"none\"}");

        if (incMem)
        {
            sb.Append(",\"memory\":{\"model\":\"process_heap\",\"heap_used_bytes\":").Append(GC.GetTotalMemory(false));
            if (curProc != null) { try { sb.Append(",\"rss_bytes\":").Append(curProc.WorkingSet64); } catch { } }
            sb.Append(",\"gc\":{\"gen0_count\":").Append(GC.CollectionCount(0))
              .Append(",\"gen1_count\":").Append(GC.CollectionCount(1))
              .Append(",\"gen2_count\":").Append(GC.CollectionCount(2))
              .Append(",\"server_gc\":").Append(B(GCSettings.IsServerGC)).Append("}}");
        }

        // capabilities
        sb.Append(",\"capabilities\":{\"memory_resident\":true,\"collectible_plugin_loader\":").Append(B(alc))
          .Append(",\"non_blocking_only\":false,\"websocket_upgrade\":").Append(B(isAspNetCore || isSystemWeb))
          .Append(",\"http2_supported\":").Append(B(isCore))
          .Append(",\"http2_trailers\":").Append(B(isCore))
          .Append(",\"downstream_chunked_streaming\":true,\"outbound_http\":true,\"outbound_tcp\":true,\"dns_resolve\":true,\"exec_subprocess\":true,\"fs_read\":true,\"fs_write_temp\":").Append(B(tmpW))
          .Append(",\"crypto_native\":");
        JArr(sb, ProbeCrypto());
        sb.Append('}');

        // filesystem
        if (incFs)
        {
            sb.Append(",\"filesystem\":{");
            Kv(sb, "path_separator", Path.DirectorySeparatorChar.ToString(), false);
            Kv(sb, "line_separator", Environment.NewLine, true);
            try { Kv(sb, "working_dir", Environment.CurrentDirectory, true); } catch { }
            try { Kv(sb, "app_root", AppDomain.CurrentDomain.BaseDirectory, true); } catch { }
            Kv(sb, "temp_dir", tmpDir, true);
            sb.Append(",\"temp_writable\":").Append(B(tmpW));
            AppendRootsAndMounts(sb, isLinux, incMounts, warnings);
            sb.Append('}');
        }

        if (incNet) AppendNetwork(sb, isFull, warnings);

        if (incExt)
        {
            sb.Append(",\"extensions\":{\"loaded_count\":").Append(asmNames.Count).Append(",\"modules\":");
            JArr(sb, asmNames);
            sb.Append('}');
        }

        if (incEnv)
        {
            sb.Append(",\"env\":{");
            try
            {
                bool f = true;
                foreach (DictionaryEntry de in Environment.GetEnvironmentVariables())
                {
                    string key = de.Key as string;
                    string value = de.Value as string;
                    if (!string.IsNullOrEmpty(key) && value != null) { Kv(sb, key, value, !f); f = false; }
                }
            }
            catch { warnings.Add("env:unavailable"); }
            sb.Append('}');
        }

        if (incSec)
        {
            bool tokenPrivilegesKnown = false;
            List<string> tokenPrivileges = isWindows ? CollectTokenPrivileges(out tokenPrivilegesKnown) : new List<string>();
            sb.Append(",\"security_context\":{\"sandbox_restrictions\":[],\"token_privileges\":");
            JArr(sb, tokenPrivileges);
            sb.Append(",\"token_privileges_known\":").Append(B(tokenPrivilegesKnown));
            bool hasFullyTrusted, fullyTrusted;
            ProbeFullyTrusted(out hasFullyTrusted, out fullyTrusted);
            if (hasFullyTrusted) sb.Append(",\"fully_trusted\":").Append(B(fullyTrusted));
            sb.Append('}');
        }

        if (isLinux && !isHs)
        {
            sb.Append(",\"raw_linux\":{\"dockerenv\":").Append(B(File.Exists("/.dockerenv")));
            string s;
            if (incCont)
            {
                if ((s = ReadSmall("/proc/1/cgroup", 4096)) != null) Kv(sb, "cgroup1", s, true);
                if ((s = ReadSmall("/sys/fs/cgroup/memory.max", 128)) != null) Kv(sb, "cg_v2_max", s, true);
                if ((s = ReadSmall("/sys/fs/cgroup/memory.current", 128)) != null) Kv(sb, "cg_v2_cur", s, true);
                if ((s = ReadSmall("/sys/fs/cgroup/memory/memory.limit_in_bytes", 128)) != null) Kv(sb, "cg_v1_max", s, true);
                if ((s = ReadSmall("/sys/fs/cgroup/memory/memory.usage_in_bytes", 128)) != null) Kv(sb, "cg_v1_cur", s, true);
                if ((s = ReadSmall("/var/run/secrets/kubernetes.io/serviceaccount/namespace", 256)) != null) Kv(sb, "k8s_ns_file", s, true);
            }
            if ((s = ReadSmall("/proc/loadavg", 128)) != null) Kv(sb, "loadavg", s, true);
            if ((s = ReadSmall("/proc/meminfo", 4096)) != null) Kv(sb, "meminfo", s, true);
            if ((s = ReadSmall("/proc/uptime", 128)) != null) Kv(sb, "uptime", s, true);
            if (incProc && (s = ReadSmall("/proc/self/status", 4096)) != null) Kv(sb, "self_status", s, true);
            sb.Append('}');
        }

        if (warnings.Count > 0) { sb.Append(",\"warnings\":"); JArr(sb, warnings); }
        sb.Append('}');
        output["data"] = Encoding.UTF8.GetBytes(sb.ToString());
    }

    private static void AppendNetwork(StringBuilder sb, bool isFull, List<string> warnings)
    {
        List<string> localIps = new List<string>();
        StringBuilder ifJson = new StringBuilder();
        try
        {
            NetworkInterface[] nis = NetworkInterface.GetAllNetworkInterfaces();
            for (int i = 0; i < nis.Length; i++)
            {
                bool isLo = nis[i].NetworkInterfaceType == NetworkInterfaceType.Loopback;
                bool isUp = nis[i].OperationalStatus == OperationalStatus.Up;
                List<string> ips = new List<string>();
                try
                {
                    foreach (UnicastIPAddressInformation ua in nis[i].GetIPProperties().UnicastAddresses)
                    {
                        if (ua.Address.AddressFamily == AddressFamily.InterNetwork || ua.Address.AddressFamily == AddressFamily.InterNetworkV6)
                        {
                            string ip = ua.Address.ToString();
                            int pct = ip.IndexOf('%'); if (pct >= 0) ip = ip.Substring(0, pct);
                            ips.Add(ip);
                            if (!isLo && isUp) localIps.Add(ip);
                        }
                    }
                }
                catch { }
                if (isFull && ips.Count > 0)
                {
                    if (ifJson.Length > 0) ifJson.Append(',');
                    ifJson.Append("{\"name\":").Append(Js(nis[i].Name)).Append(",\"ips\":"); JArr(ifJson, ips);
                    ifJson.Append(",\"is_loopback\":").Append(B(isLo)).Append(",\"is_up\":").Append(B(isUp)).Append('}');
                }
            }
        }
        catch { warnings.Add("network.interfaces:unavailable"); }
        sb.Append(",\"network\":{\"local_ips\":"); JArr(sb, localIps);
        if (isFull && ifJson.Length > 0) sb.Append(",\"interfaces\":[").Append(ifJson.ToString()).Append(']');
        sb.Append('}');
    }

    private static List<string> ProbeCrypto()
    {
        List<string> l = new List<string>();
        l.Add("hmac-sha256");
        if (Type.GetType("System.Security.Cryptography.AesGcm") != null || Type.GetType("System.Security.Cryptography.AesGcm, System.Security.Cryptography.Algorithms") != null) l.Add("aes-256-gcm");
        if (Type.GetType("System.Security.Cryptography.ChaCha20Poly1305") != null) l.Add("chacha20-poly1305");
        if (Type.GetType("System.Security.Cryptography.ECDiffieHellman") != null) l.Add("p256");
        return l;
    }

    private static bool HasCollectibleAlc()
    {
        Type t = Type.GetType("System.Runtime.Loader.AssemblyLoadContext") ?? Type.GetType("System.Runtime.Loader.AssemblyLoadContext, System.Runtime.Loader");
        return t != null && t.GetConstructor(new Type[] { typeof(string), typeof(bool) }) != null;
    }

    private static void ProbeRuntimeFeature(string propName, out bool hasValue, out bool value)
    {
        hasValue = false;
        value = false;
        try
        {
            Type t = Type.GetType("System.Runtime.CompilerServices.RuntimeFeature")
                ?? Type.GetType("System.Runtime.CompilerServices.RuntimeFeature, System.Runtime");
            if (t == null) return;
            PropertyInfo p = t.GetProperty(propName, BindingFlags.Public | BindingFlags.Static);
            if (p == null) return;
            object v = p.GetValue(null, null);
            if (v is bool)
            {
                hasValue = true;
                value = (bool)v;
            }
        }
        catch { }
    }

    private static bool ProbeCodeDomAvailable()
    {
        try
        {
            Type t = Type.GetType("System.CodeDom.Compiler.CodeDomProvider, System.CodeDom")
                ?? typeof(Uri).Assembly.GetType("System.CodeDom.Compiler.CodeDomProvider")
                ?? Type.GetType("System.CodeDom.Compiler.CodeDomProvider");
            if (t == null)
            {
                Assembly[] asms = AppDomain.CurrentDomain.GetAssemblies();
                for (int i = 0; i < asms.Length; i++)
                {
                    string name = asms[i].GetName().Name ?? "";
                    if (string.Equals(name, "System", StringComparison.OrdinalIgnoreCase)
                        || string.Equals(name, "System.CodeDom", StringComparison.OrdinalIgnoreCase))
                    {
                        t = asms[i].GetType("System.CodeDom.Compiler.CodeDomProvider");
                        if (t != null) break;
                    }
                }
            }
            if (t == null) return false;
            MethodInfo m = t.GetMethod("IsDefinedLanguage", BindingFlags.Public | BindingFlags.Static, null, new Type[] { typeof(string) }, null);
            if (m == null) return false;
            object res = m.Invoke(null, new object[] { "CSharp" });
            return res is bool && (bool)res;
        }
        catch { return false; }
    }

    private static void ProbeShadowCopy(out bool hasValue, out bool value)
    {
        hasValue = false;
        value = false;
        try
        {
            value = AppDomain.CurrentDomain.ShadowCopyFiles;
            hasValue = true;
        }
        catch { }
    }

    private static void ProbeFullyTrusted(out bool hasValue, out bool value)
    {
        hasValue = false;
        value = false;
        try
        {
            PropertyInfo p = typeof(AppDomain).GetProperty("IsFullyTrusted", BindingFlags.Public | BindingFlags.Instance);
            if (p == null) return;
            object v = p.GetValue(AppDomain.CurrentDomain, null);
            if (v is bool)
            {
                hasValue = true;
                value = (bool)v;
            }
        }
        catch { }
    }

    private static string DetectLinuxLibcFamily()
    {
        try
        {
            if (Directory.Exists("/lib"))
            {
                string[] muslFiles = Directory.GetFiles("/lib", "ld-musl-*");
                if (muslFiles != null && muslFiles.Length > 0) return "musl";
            }
        }
        catch { }
        bool sawGlibc = false;
        try
        {
            if (File.Exists("/proc/self/maps"))
            {
                using (StreamReader sr = new StreamReader("/proc/self/maps", Encoding.UTF8))
                {
                    string line;
                    int lines = 0;
                    while ((line = sr.ReadLine()) != null && lines++ < 4096)
                    {
                        if (line.IndexOf("ld-musl-", StringComparison.OrdinalIgnoreCase) >= 0
                            || line.IndexOf("libc.musl-", StringComparison.OrdinalIgnoreCase) >= 0)
                        {
                            return "musl";
                        }
                        if (line.IndexOf("libc.so", StringComparison.OrdinalIgnoreCase) >= 0
                            || line.IndexOf("libc-2.", StringComparison.OrdinalIgnoreCase) >= 0
                            || line.IndexOf("ld-linux-", StringComparison.OrdinalIgnoreCase) >= 0)
                        {
                            sawGlibc = true;
                        }
                    }
                }
            }
        }
        catch { }
        return sawGlibc ? "glibc" : null;
    }

    private static bool ProbeTempWritable(string directory)
    {
        if (string.IsNullOrEmpty(directory) || !Directory.Exists(directory)) return false;
        string probe = Path.Combine(directory, ".tmp-" + Guid.NewGuid().ToString("N") + ".tmp");
        try
        {
            using (FileStream stream = new FileStream(probe, FileMode.CreateNew, FileAccess.Write, FileShare.None))
            {
                stream.WriteByte(0x4e);
                stream.Flush();
            }
            File.Delete(probe);
            return true;
        }
        catch
        {
            try { if (File.Exists(probe)) File.Delete(probe); } catch { }
            return false;
        }
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    private struct OsVersionInfoEx
    {
        public int Size;
        public int Major;
        public int Minor;
        public int Build;
        public int PlatformId;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst = 128)]
        public string ServicePack;
        public ushort ServicePackMajor;
        public ushort ServicePackMinor;
        public ushort SuiteMask;
        public byte ProductType;
        public byte Reserved;
    }

    private struct WindowsVersionInfo
    {
        public int Major;
        public int Minor;
        public int Build;
    }

    [DllImport("ntdll.dll", CharSet = CharSet.Unicode)]
    private static extern int RtlGetVersion(ref OsVersionInfoEx versionInfo);

    private static bool TryGetWindowsVersion(out WindowsVersionInfo version)
    {
        version = new WindowsVersionInfo();
        try
        {
            OsVersionInfoEx info = new OsVersionInfoEx();
            info.Size = Marshal.SizeOf(typeof(OsVersionInfoEx));
            if (RtlGetVersion(ref info) == 0 && info.Build > 0)
            {
                version.Major = info.Major;
                version.Minor = info.Minor;
                version.Build = info.Build;
                return true;
            }
        }
        catch { }
        try
        {
            using (RegistryKey key = Registry.LocalMachine.OpenSubKey(@"SOFTWARE\Microsoft\Windows NT\CurrentVersion"))
            {
                if (key != null)
                {
                    object major = key.GetValue("CurrentMajorVersionNumber");
                    object minor = key.GetValue("CurrentMinorVersionNumber");
                    object currentVersion = key.GetValue("CurrentVersion");
                    object build = key.GetValue("CurrentBuildNumber");
                    int parsedBuild;
                    if (build != null && int.TryParse(build.ToString(), out parsedBuild) && parsedBuild > 0)
                    {
                        version.Build = parsedBuild;
                        int parsedMajor;
                        int parsedMinor;
                        if (major != null && int.TryParse(major.ToString(), out parsedMajor))
                        {
                            version.Major = parsedMajor;
                            version.Minor = minor != null && int.TryParse(minor.ToString(), out parsedMinor) ? parsedMinor : 0;
                            return true;
                        }
                        if (currentVersion != null)
                        {
                            string[] parts = currentVersion.ToString().Trim().Split('.');
                            if (parts.Length >= 2
                                && int.TryParse(parts[0], out parsedMajor)
                                && int.TryParse(parts[1], out parsedMinor))
                            {
                                version.Major = parsedMajor;
                                version.Minor = parsedMinor;
                                return true;
                            }
                        }
                        version.Major = 10;
                        version.Minor = 0;
                        return true;
                    }
                }
            }
        }
        catch { }
        return false;
    }

    private struct Luid
    {
        public uint LowPart;
        public int HighPart;
    }

    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool OpenProcessToken(IntPtr process, uint access, out IntPtr token);

    [DllImport("advapi32.dll", SetLastError = true)]
    private static extern bool GetTokenInformation(IntPtr token, int informationClass, IntPtr information, int length, out int returnLength);

    [DllImport("advapi32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    private static extern bool LookupPrivilegeName(string systemName, ref Luid luid, StringBuilder name, ref int nameLength);

    [DllImport("kernel32.dll")]
    private static extern IntPtr GetCurrentProcess();

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr handle);

    private static List<string> CollectTokenPrivileges(out bool collected)
    {
        List<string> privilegeNames = new List<string>();
        collected = false;
        IntPtr token = IntPtr.Zero;
        IntPtr buffer = IntPtr.Zero;
        try
        {
            if (!OpenProcessToken(GetCurrentProcess(), 0x0008, out token)) return privilegeNames;
            int needed;
            GetTokenInformation(token, 3, IntPtr.Zero, 0, out needed);
            if (needed <= 0) return privilegeNames;
            buffer = Marshal.AllocHGlobal(needed);
            if (!GetTokenInformation(token, 3, buffer, needed, out needed)) return privilegeNames;
            int count = Marshal.ReadInt32(buffer);
            if (count < 0 || count > 256) return privilegeNames;
            int offset = 4;
            bool allLookedUp = true;
            for (int i = 0; i < count; i++)
            {
                Luid luid = new Luid();
                luid.LowPart = (uint)Marshal.ReadInt32(buffer, offset);
                luid.HighPart = Marshal.ReadInt32(buffer, offset + 4);
                StringBuilder name = new StringBuilder(256);
                int nameLength = name.Capacity;
                if (LookupPrivilegeName(null, ref luid, name, ref nameLength))
                {
                    string value = name.ToString();
                    if (value.Length > 0 && !privilegeNames.Contains(value)) privilegeNames.Add(value);
                }
                else
                {
                    allLookedUp = false;
                }
                offset += 12;
            }
            collected = allLookedUp;
            privilegeNames.Sort(StringComparer.Ordinal);
            return privilegeNames;
        }
        catch
        {
            return privilegeNames;
        }
        finally
        {
            if (buffer != IntPtr.Zero) Marshal.FreeHGlobal(buffer);
            if (token != IntPtr.Zero) CloseHandle(token);
        }
    }

    private static string ProbeRtInfo(string prop)
    {
        try
        {
            Type t = Type.GetType("System.Runtime.InteropServices.RuntimeInformation") ?? Type.GetType("System.Runtime.InteropServices.RuntimeInformation, System.Runtime.InteropServices.RuntimeInformation");
            PropertyInfo p = t != null ? t.GetProperty(prop, BindingFlags.Public | BindingFlags.Static) : null;
            object v = p != null ? p.GetValue(null, null) : null;
            return v != null ? v.ToString() : null;
        }
        catch { return null; }
    }

    private static string ReadSmall(string path, int max)
    {
        try
        {
            if (!File.Exists(path)) return null;
            using (FileStream fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite))
            {
                byte[] buf = new byte[max];
                int n = fs.Read(buf, 0, max);
                return n > 0 ? Encoding.UTF8.GetString(buf, 0, n) : "";
            }
        }
        catch { return null; }
    }

    private static bool IsLinuxPseudoMount(string dn)
    {
        if (dn == "/dev/shm" || dn.StartsWith("/dev/shm/", StringComparison.Ordinal)) return false;
        return dn == "/proc" || dn.StartsWith("/proc/", StringComparison.Ordinal)
            || dn == "/sys" || dn.StartsWith("/sys/", StringComparison.Ordinal)
            || dn == "/dev" || dn.StartsWith("/dev/", StringComparison.Ordinal)
            || dn.StartsWith("/etc/", StringComparison.Ordinal);
    }

    private static void AddUniqueRoot(List<string> roots, string path)
    {
        if (string.IsNullOrEmpty(path)) return;
        for (int i = 0; i < roots.Count; i++)
        {
            if (string.Equals(roots[i], path, StringComparison.OrdinalIgnoreCase)) return;
        }
        roots.Add(path);
    }

    private struct MountNoExecEntry
    {
        public string MountPoint;
        public bool NoExec;
    }

    private static List<MountNoExecEntry> ReadLinuxMountNoExecEntries(List<string> warnings)
    {
        List<MountNoExecEntry> entries = new List<MountNoExecEntry>();
        string mountFile = "/proc/self/mountinfo";
        bool mi = true;
        if (!File.Exists(mountFile))
        {
            mountFile = "/proc/mounts";
            mi = false;
        }
        if (!File.Exists(mountFile)) return entries;
        try
        {
            using (StreamReader sr = new StreamReader(mountFile, Encoding.UTF8))
            {
                string line;
                while ((line = sr.ReadLine()) != null)
                {
                    string mp = null;
                    string opts = null;
                    if (mi)
                    {
                        string[] parts = line.Split(' ');
                        if (parts.Length >= 6)
                        {
                            mp = UnescapeMountPath(parts[4]);
                            opts = parts[5];
                            int sep = line.IndexOf(" - ", StringComparison.Ordinal);
                            if (sep > 0)
                            {
                                string[] after = line.Substring(sep + 3).Split(' ');
                                if (after.Length >= 3) opts = opts + "," + after[2];
                            }
                        }
                    }
                    else
                    {
                        string[] parts = line.Split(' ');
                        if (parts.Length >= 4)
                        {
                            mp = UnescapeMountPath(parts[1]);
                            opts = parts[3];
                        }
                    }
                    if (string.IsNullOrEmpty(mp) || opts == null) continue;
                    MountNoExecEntry entry = new MountNoExecEntry();
                    entry.MountPoint = mp;
                    entry.NoExec = HasNoExecOption(opts);
                    entries.Add(entry);
                }
            }
        }
        catch (Exception ex)
        {
            if (warnings != null) warnings.Add("filesystem.mountinfo:" + ex.GetType().Name);
        }
        return entries;
    }

    private static bool TryMatchLinuxMountNoExec(List<MountNoExecEntry> entries, string target, out bool noExec)
    {
        noExec = false;
        if (entries == null || entries.Count == 0 || string.IsNullOrEmpty(target)) return false;
        int bestLen = -1;
        for (int i = 0; i < entries.Count; i++)
        {
            string mp = entries[i].MountPoint;
            bool match = mp == "/" ? target.StartsWith("/", StringComparison.Ordinal) : (target == mp || target.StartsWith(mp + "/", StringComparison.Ordinal));
            if (match && mp.Length >= bestLen)
            {
                bestLen = mp.Length;
                noExec = entries[i].NoExec;
            }
        }
        return bestLen >= 0;
    }

    private static bool HasNoExecOption(string opts)
    {
        if (string.IsNullOrEmpty(opts)) return false;
        string[] tokens = opts.Split(',');
        for (int i = 0; i < tokens.Length; i++)
        {
            if (tokens[i].Trim() == "noexec") return true;
        }
        return false;
    }

    private static string UnescapeMountPath(string raw)
    {
        if (string.IsNullOrEmpty(raw) || raw.IndexOf('\\') < 0) return raw ?? "";
        StringBuilder sb = new StringBuilder(raw.Length);
        for (int i = 0; i < raw.Length; i++)
        {
            char c = raw[i];
            if (c == '\\' && i + 3 < raw.Length)
            {
                try
                {
                    int val = Convert.ToInt32(raw.Substring(i + 1, 3), 8);
                    sb.Append((char)val);
                    i += 3;
                    continue;
                }
                catch { }
            }
            sb.Append(c);
        }
        return sb.ToString();
    }

    private static void AppendRootsAndMounts(StringBuilder sb, bool isLinux, bool incMounts, List<string> warnings)
    {
        List<string> fileRoots = new List<string>();
        StringBuilder msb = incMounts ? new StringBuilder() : null;
        List<MountNoExecEntry> mountNoExecEntries = (isLinux && incMounts) ? ReadLinuxMountNoExecEntries(warnings) : null;
        int mountCount = 0;
        bool drivesEnumerated = false;

        try
        {
            DriveInfo[] drs = DriveInfo.GetDrives();
            drivesEnumerated = true;
            for (int i = 0; i < drs.Length; i++)
            {
                string dn = "";
                try { dn = drs[i].Name ?? ""; } catch { continue; }
                if (dn.Length == 0) continue;
                if (isLinux && IsLinuxPseudoMount(dn)) continue;

                bool ready = false;
                bool accessDenied = false;
                try { ready = drs[i].IsReady; }
                catch (UnauthorizedAccessException) { accessDenied = true; }
                catch { continue; }
                if (!ready && !accessDenied) continue;

                if (!isLinux) AddUniqueRoot(fileRoots, dn);
                else if (dn == "/") AddUniqueRoot(fileRoots, "/");

                if (incMounts)
                {
                    if (mountCount++ > 0) msb.Append(',');
                    msb.Append("{\"path\":").Append(Js(dn));
                    if (ready)
                    {
                        try
                        {
                            long tot = drs[i].TotalSize;
                            long avail = drs[i].AvailableFreeSpace;
                            msb.Append(",\"total_bytes\":").Append(tot)
                               .Append(",\"free_bytes\":").Append(avail);
                        }
                        catch { }
                    }
                    bool mountNoExec;
                    if (isLinux && TryMatchLinuxMountNoExec(mountNoExecEntries, dn, out mountNoExec))
                    {
                        msb.Append(",\"noexec\":").Append(B(mountNoExec));
                    }
                    msb.Append('}');
                }
            }
        }
        catch
        {
            if (incMounts) warnings.Add("filesystem.mounts:unavailable");
        }

        if (!isLinux && (!drivesEnumerated || fileRoots.Count == 0))
        {
            try
            {
                string[] logical = Environment.GetLogicalDrives();
                for (int i = 0; i < logical.Length; i++)
                {
                    string dn = logical[i] ?? "";
                    if (dn.Length == 0) continue;
                    int prevCount = fileRoots.Count;
                    AddUniqueRoot(fileRoots, dn);
                    if (incMounts && fileRoots.Count > prevCount)
                    {
                        if (mountCount++ > 0) msb.Append(',');
                        msb.Append("{\"path\":").Append(Js(dn)).Append('}');
                    }
                }
            }
            catch { }
        }

        if (isLinux && fileRoots.Count == 0) fileRoots.Add("/");
        if (fileRoots.Count > 0)
        {
            sb.Append(",\"file_roots\":");
            JArr(sb, fileRoots);
        }
        if (incMounts && (drivesEnumerated || mountCount > 0))
        {
            sb.Append(",\"mounts\":[").Append(msb.ToString()).Append(']');
        }
    }

    private static string GetArg(Dictionary<string, byte[]> a, string k, string def) { byte[] b; return a.TryGetValue(k, out b) && b != null && b.Length > 0 ? Encoding.UTF8.GetString(b) : def; }
    private static Dictionary<string, byte[]> ToLegacy(Dictionary<string, object> input)
    {
        Dictionary<string, byte[]> result = new Dictionary<string, byte[]>();
        foreach (KeyValuePair<string, object> pair in input)
        {
            if (pair.Value is byte[]) result[pair.Key] = (byte[])pair.Value;
            else if (pair.Value is bool) result[pair.Key] = Encoding.ASCII.GetBytes((bool)pair.Value ? "1" : "0");
            else if (pair.Value != null) result[pair.Key] = Encoding.UTF8.GetBytes(Convert.ToString(pair.Value, System.Globalization.CultureInfo.InvariantCulture));
        }
        return result;
    }
    private static bool OvBool(Dictionary<string, byte[]> a, string k, bool def) { string v = GetArg(a, k, ""); return v == "1" || v == "true" ? true : (v == "0" || v == "false" ? false : def); }
    private static bool HasSec(string csv, string n) { return ("," + csv + ",").IndexOf("," + n + ",") >= 0; }
    private static string B(bool v) { return v ? "true" : "false"; }
    private static void Kv(StringBuilder sb, string k, string v, bool c) { if (c) sb.Append(','); sb.Append(Js(k)).Append(':').Append(Js(v)); }
    private static void JArr(StringBuilder sb, List<string> l) { sb.Append('['); for (int i = 0; i < l.Count; i++) { if (i > 0) sb.Append(','); sb.Append(Js(l[i])); } sb.Append(']'); }
    private static string Js(string s)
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
            else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4"));
            else sb.Append(c);
        }
        return sb.Append('"').ToString();
    }
}
