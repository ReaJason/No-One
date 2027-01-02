using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Xml;

public sealed class DotNetContainerAspNetFrameworkPlugin
{
    private static readonly string[] AcceptedTypes = new string[]
    {
        "http_module",
        "http_handler",
        "http_handler_factory",
        "virtual_path_provider"
    };

    public override bool Equals(object value)
    {
        IDictionary args;
        IDictionary output;
        object hostHook;
        if (!DotNetContainerRuntime.ExtractExec(value, out args, out output, out hostHook)) return false;
        Dispatch(args, output, hostHook);
        return true;
    }

    public override int GetHashCode()
    {
        return 0x444E4346;
    }

    private static void Dispatch(IDictionary args, IDictionary output, object hostHook)
    {
        string operation = DotNetContainerSupport.Arg(args, "a", "action").Trim().ToLowerInvariant();
        if (operation.Length == 0) operation = "list";
        string applicationPath = DotNetContainerSupport.NormalizePath(
            DotNetContainerSupport.Arg(args, "ap", "application_path"));
        string containerType = DotNetContainerRuntime.ResolveContainer(hostHook);
        if (operation == "list")
        {
            List<DotNetContainerCandidate> candidates = ListCandidates(hostHook, applicationPath);
            DotNetContainerRuntime.CompleteSnapshot(output, containerType, hostHook, candidates, false);
            return;
        }
        if (operation == "remove")
        {
            Remove(args, output, hostHook, applicationPath, containerType);
            return;
        }
        if (operation == "probe")
        {
            DotNetContainerSupport.ProbeResponse(output, containerType, new List<string>());
            return;
        }
        DotNetContainerRuntime.ErrorUnsupported(output, operation);
    }

    private static List<DotNetContainerCandidate> ListCandidates(object hostHook, string applicationPath)
    {
        List<DotNetContainerCandidate> candidates = new List<DotNetContainerCandidate>();
        List<DotNetContainerRegistration> registrations = DotNetContainerRuntime.Registrations(hostHook);
        AddDeclaredModules(candidates, applicationPath);
        AddDeclaredHandlers(candidates, applicationPath);
        AddRuntimeRegistrations(candidates, registrations, applicationPath);
        AddLiveApplicationModules(candidates, hostHook, registrations, applicationPath);
        AddLiveVirtualPathProviders(candidates, registrations, applicationPath);
        return candidates;
    }

    private static void AddRuntimeRegistrations(
        List<DotNetContainerCandidate> candidates,
        List<DotNetContainerRegistration> registrations,
        string applicationPath)
    {
        for (int i = 0; i < registrations.Count; i++)
        {
            object component = registrations[i].Component;
            if (component == null
                || DotNetContainerSupport.IsEndpointDataSource(component)
                || DotNetContainerSupport.Disabled(component)) continue;
            Dictionary<string, object> entry = DotNetContainerSupport.MakeRegistrationComponent(
                component,
                registrations[i],
                "",
                "",
                applicationPath,
                i,
                "");
            string type = DotNetContainerSupport.ComponentString(entry, "type");
            if (!DotNetContainerRuntime.Contains(AcceptedTypes, type)) continue;
            if (string.Equals(type, "virtual_path_provider", StringComparison.OrdinalIgnoreCase)
                && CanUnlinkVirtualPathProvider(component))
            {
                entry["removal_mode"] = "remove";
            }
            candidates.Add(DotNetContainerSupport.Candidate(entry, component, registrations[i]));
        }
    }

    private static void AddLiveApplicationModules(
        List<DotNetContainerCandidate> candidates,
        object hostHook,
        List<DotNetContainerRegistration> registrations,
        string applicationPath)
    {
        object services;
        object httpContext = DotNetContainerSupport.HostContext(hostHook, out services);
        if (httpContext == null)
        {
            Type httpContextType = DotNetContainerSupport.ResolveType("System.Web.HttpContext");
            httpContext = DotNetContainerSupport.GetStaticMember(httpContextType, "Current");
        }
        object appInstance = DotNetContainerSupport.GetMember(httpContext, "ApplicationInstance");
        object modules = DotNetContainerSupport.GetMember(appInstance, "Modules");
        if (modules == null) return;
        string[] keys = DotNetContainerSupport.GetMember(modules, "AllKeys") as string[];
        if (keys == null) return;
        int order = candidates.Count;
        for (int i = 0; i < keys.Length; i++)
        {
            string key = keys[i] ?? "";
            object module = DotNetContainerSupport.InvokeMember(modules, "Get", key);
            if (module == null || DotNetContainerSupport.Disabled(module)) continue;
            Type moduleType = module.GetType();
            string className = moduleType.FullName ?? moduleType.Name;
            DotNetContainerRegistration registration = DotNetContainerSupport.FindRegistration(registrations, module);
            bool isFramework = DotNetContainerSupport.IsFrameworkAssembly(moduleType.Assembly.GetName().Name ?? "")
                || className.StartsWith("System.Web.", StringComparison.OrdinalIgnoreCase);
            bool canDisable = !isFramework && DotNetContainerSupport.HasWritableEnabled(module);
            DotNetContainerCandidate existing = FindCandidateBySourceOrClass(candidates, "http_module", module, className);
            if (existing == null && key.Length > 0)
                existing = FindCandidateByName(candidates, "http_module", key);
            if (existing != null)
            {
                BackfillLiveModuleCandidate(existing, module, moduleType, className, registration, canDisable);
                continue;
            }
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "http_module",
                applicationPath,
                "module",
                key.Length > 0 ? key : moduleType.Name,
                className,
                moduleType.Assembly,
                isFramework,
                true,
                order++,
                DotNetContainerSupport.MemberString(module, "URLPattern"),
                DotNetContainerSupport.MemberString(module, "URLPattern"),
                DotNetContainerSupport.MemberStringList(module, "HTTPMethods"),
                canDisable ? "disable" : "readonly",
                registration != null && registration.ActiveEndpoint);
            candidates.Add(DotNetContainerSupport.Candidate(entry, canDisable ? module : null, registration));
        }
    }

    private static void BackfillLiveModuleCandidate(
        DotNetContainerCandidate existing,
        object module,
        Type moduleType,
        string className,
        DotNetContainerRegistration registration,
        bool canDisable)
    {
        DotNetContainerSupport.ApplyAssemblyMetadata(existing.Entry, moduleType.Assembly);
        existing.Entry["runtime_registered"] = true;
        if (DotNetContainerSupport.ComponentString(existing.Entry, "class_name").Length == 0 && className.Length > 0)
            existing.Entry["class_name"] = className;
        if (registration != null)
        {
            if (existing.Registration == null) existing.Registration = registration;
            if (registration.ActiveEndpoint) existing.Entry["active_endpoint"] = true;
        }
        if (canDisable)
        {
            existing.Source = module;
            existing.Entry["removal_mode"] = "disable";
            if (registration != null) existing.Registration = registration;
            if (registration != null && registration.ActiveEndpoint) existing.Entry["active_endpoint"] = true;
        }
    }

    private static void AddLiveVirtualPathProviders(
        List<DotNetContainerCandidate> candidates,
        List<DotNetContainerRegistration> registrations,
        string applicationPath)
    {
        Type hostingEnvType = DotNetContainerSupport.ResolveType("System.Web.Hosting.HostingEnvironment");
        object current = DotNetContainerSupport.GetStaticMember(hostingEnvType, "VirtualPathProvider");
        int order = candidates.Count;
        int guard = 0;
        while (current != null && guard++ < 32)
        {
            object previous = GetPreviousVirtualPathProvider(current);
            if (!DotNetContainerSupport.Disabled(current))
            {
                Type vppType = current.GetType();
                string className = vppType.FullName ?? vppType.Name;
                DotNetContainerCandidate existing = FindCandidateBySourceOrClass(candidates, "virtual_path_provider", current, className);
                bool isFramework = DotNetContainerSupport.IsFrameworkAssembly(vppType.Assembly.GetName().Name ?? "")
                    || className.StartsWith("System.Web.", StringComparison.OrdinalIgnoreCase);
                bool canUnlink = !isFramework && previous != null && CanUnlinkVirtualPathProvider(current);
                bool canDisable = !isFramework && DotNetContainerSupport.HasWritableEnabled(current);
                string mode = canUnlink ? "remove" : canDisable ? "disable" : "readonly";
                if (existing != null)
                {
                    if (canUnlink || canDisable)
                    {
                        existing.Source = current;
                        existing.Entry["removal_mode"] = mode;
                    }
                }
                else
                {
                    DotNetContainerRegistration registration = DotNetContainerSupport.FindRegistration(registrations, current);
                    string url = DotNetContainerSupport.MemberString(current, "URLPattern");
                    Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                        "virtual_path_provider",
                        applicationPath,
                        "provider",
                        DotNetContainerSupport.FirstNonEmpty(DotNetContainerSupport.MemberString(current, "DisplayName", "Name"), vppType.Name),
                        className,
                        vppType.Assembly,
                        isFramework,
                        true,
                        order++,
                        url,
                        url,
                        DotNetContainerSupport.MemberStringList(current, "HTTPMethods"),
                        mode,
                        registration != null && registration.ActiveEndpoint);
                    candidates.Add(DotNetContainerSupport.Candidate(entry, (canUnlink || canDisable) ? current : null, registration));
                }
            }
            current = previous;
        }
    }

    private static object GetPreviousVirtualPathProvider(object provider)
    {
        if (provider == null) return null;
        for (Type t = provider.GetType(); t != null; t = t.BaseType)
        {
            FieldInfo field = t.GetField("_previous", BindingFlags.Instance | BindingFlags.NonPublic | BindingFlags.Public)
                ?? t.GetField("previous", BindingFlags.Instance | BindingFlags.NonPublic | BindingFlags.Public);
            if (field != null)
            {
                try
                {
                    object val = field.GetValue(provider);
                    if (val != null && !object.ReferenceEquals(val, provider)) return val;
                }
                catch { }
            }
        }
        return null;
    }

    private static bool CanUnlinkVirtualPathProvider(object target)
    {
        if (target == null) return false;
        object previous = GetPreviousVirtualPathProvider(target);
        if (previous == null) return false;
        Type hostingEnvType = DotNetContainerSupport.ResolveType("System.Web.Hosting.HostingEnvironment");
        if (hostingEnvType == null) return false;
        object head = DotNetContainerSupport.GetStaticMember(hostingEnvType, "VirtualPathProvider");
        for (object node = head; node != null; node = GetPreviousVirtualPathProvider(node))
        {
            if (object.ReferenceEquals(node, target)) return true;
        }
        return false;
    }

    private static bool UnlinkVirtualPathProvider(object target)
    {
        if (target == null) return false;
        object nextDown = GetPreviousVirtualPathProvider(target);
        if (nextDown == null) return false;
        Type hostingEnvType = DotNetContainerSupport.ResolveType("System.Web.Hosting.HostingEnvironment");
        if (hostingEnvType == null) return false;
        object envInstance = DotNetContainerSupport.GetStaticMember(hostingEnvType, "_theHostingEnvironment");
        object head = DotNetContainerSupport.GetStaticMember(hostingEnvType, "VirtualPathProvider");
        if (object.ReferenceEquals(head, target))
        {
            if (envInstance == null) return false;
            FieldInfo headField = hostingEnvType.GetField("_virtualPathProvider", BindingFlags.Instance | BindingFlags.NonPublic);
            if (headField == null) return false;
            try
            {
                headField.SetValue(envInstance, nextDown);
                return true;
            }
            catch { return false; }
        }
        int guard = 0;
        for (object node = head; node != null && guard++ < 32; node = GetPreviousVirtualPathProvider(node))
        {
            object child = GetPreviousVirtualPathProvider(node);
            if (!object.ReferenceEquals(child, target)) continue;
            bool updated = false;
            for (Type t = node.GetType(); t != null; t = t.BaseType)
            {
                FieldInfo field = t.GetField("_previous", BindingFlags.Instance | BindingFlags.NonPublic | BindingFlags.Public);
                if (field == null || field.IsInitOnly) continue;
                try
                {
                    field.SetValue(node, nextDown);
                    updated = true;
                }
                catch { }
            }
            return updated;
        }
        return false;
    }

    private static bool HasCandidateByRefOrClass(
        List<DotNetContainerCandidate> candidates,
        string type,
        object instance,
        string name,
        string className)
    {
        return FindCandidateBySourceOrClass(candidates, type, instance, className) != null
            || (name.Length > 0 && FindCandidateByName(candidates, type, name) != null);
    }

    private static DotNetContainerCandidate FindCandidateBySourceOrClass(
        List<DotNetContainerCandidate> candidates,
        string type,
        object instance,
        string className)
    {
        for (int i = 0; i < candidates.Count; i++)
        {
            if (!string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "type"), type, StringComparison.OrdinalIgnoreCase))
                continue;
            if (instance != null && object.ReferenceEquals(candidates[i].Source, instance)) return candidates[i];
            if (className.Length > 0 && string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "class_name"), className, StringComparison.Ordinal))
                return candidates[i];
        }
        return null;
    }

    private static DotNetContainerCandidate FindCandidateByName(
        List<DotNetContainerCandidate> candidates,
        string type,
        string name)
    {
        for (int i = 0; i < candidates.Count; i++)
        {
            if (!string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "type"), type, StringComparison.OrdinalIgnoreCase))
                continue;
            if (string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "name"), name, StringComparison.OrdinalIgnoreCase))
                return candidates[i];
        }
        return null;
    }

    private static void AddDeclaredModules(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        AddDeclaredModulesFromSection(candidates, WebApplicationSection("system.web/httpModules"), applicationPath);
        if (!AddDeclaredModulesFromSection(candidates, WebApplicationSection("system.webServer/modules"), applicationPath))
            AddDeclaredModulesFromWebConfigXml(candidates, applicationPath);
    }

    private static bool AddDeclaredModulesFromSection(
        List<DotNetContainerCandidate> candidates,
        object section,
        string applicationPath)
    {
        IEnumerable modules = DotNetContainerSupport.GetMember(section, "Modules") as IEnumerable;
        if (modules == null) modules = DotNetContainerSupport.InvokeMember(section, "GetCollection") as IEnumerable;
        if (modules == null) modules = section as IEnumerable;
        if (modules == null) return false;
        bool hasAny = false;
        foreach (object module in modules)
        {
            hasAny = true;
            string name = FirstConfigAttribute(module, "Name", "name");
            string typeSpec = FirstConfigAttribute(module, "Type", "type");
            AddDeclaredModuleEntry(candidates, applicationPath, name, typeSpec);
        }
        return hasAny;
    }

    private static void AddDeclaredModuleEntry(
        List<DotNetContainerCandidate> candidates,
        string applicationPath,
        string name,
        string typeSpec)
    {
        if (name.Length == 0 && typeSpec.Length == 0) return;
        string className = TypeName(typeSpec);
        if (HasCandidateByRefOrClass(candidates, "http_module", null, name, className)) return;
        string assemblyName = AssemblyName(typeSpec);
        Assembly resolvedAssembly = ResolveLoadedAssembly(typeSpec, className, assemblyName);
        Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
            "http_module",
            applicationPath,
            "module",
            name,
            className,
            resolvedAssembly,
            true,
            false,
            candidates.Count,
            "",
            "",
            new List<object>(),
            "readonly",
            false);
        if (resolvedAssembly == null && assemblyName.Length > 0)
            entry["assembly_name"] = assemblyName;
        candidates.Add(DotNetContainerSupport.Candidate(entry, null, null));
    }

    private static void AddDeclaredHandlers(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        AddDeclaredHandlersFromSection(candidates, WebApplicationSection("system.web/httpHandlers"), applicationPath);
        if (!AddDeclaredHandlersFromSection(candidates, WebApplicationSection("system.webServer/handlers"), applicationPath))
            AddDeclaredHandlersFromWebConfigXml(candidates, applicationPath);
    }

    private static bool AddDeclaredHandlersFromSection(
        List<DotNetContainerCandidate> candidates,
        object section,
        string applicationPath)
    {
        IEnumerable handlers = DotNetContainerSupport.GetMember(section, "Handlers") as IEnumerable;
        if (handlers == null) handlers = DotNetContainerSupport.InvokeMember(section, "GetCollection") as IEnumerable;
        if (handlers == null) handlers = section as IEnumerable;
        if (handlers == null) return false;
        bool hasAny = false;
        foreach (object handler in handlers)
        {
            hasAny = true;
            string name = FirstConfigAttribute(handler, "Name", "name");
            string typeSpec = FirstConfigAttribute(handler, "Type", "type");
            string path = FirstConfigAttribute(handler, "Path", "path");
            string verb = FirstConfigAttribute(handler, "Verb", "verb");
            AddDeclaredHandlerEntry(candidates, applicationPath, name, typeSpec, path, verb);
        }
        return hasAny;
    }

    private static void AddDeclaredHandlerEntry(
        List<DotNetContainerCandidate> candidates,
        string applicationPath,
        string name,
        string typeSpec,
        string path,
        string verb)
    {
        if (name.Length == 0 && typeSpec.Length == 0 && path.Length == 0) return;
        string kind = path.IndexOf("*", StringComparison.Ordinal) >= 0 ? "http_handler_factory" : "http_handler";
        if (name.Length > 0 && FindCandidateByName(candidates, kind, name) != null) return;
        string className = TypeName(typeSpec);
        if (className.Length > 0)
        {
            DotNetContainerCandidate sameHandler = FindDeclaredHandlerByClassAndPath(candidates, kind, className, path);
            if (sameHandler != null)
            {
                if (DotNetContainerSupport.ComponentString(sameHandler.Entry, "name").Length == 0 && name.Length > 0)
                    sameHandler.Entry["name"] = name;
                return;
            }
        }
        string assemblyName = AssemblyName(typeSpec);
        Assembly resolvedAssembly = ResolveLoadedAssembly(typeSpec, className, assemblyName);
        List<object> methods = SplitValues(verb);
        Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
            kind,
            applicationPath,
            "handler",
            name,
            className,
            resolvedAssembly,
            true,
            false,
            candidates.Count,
            path,
            path,
            methods,
            "readonly",
            false);
        if (resolvedAssembly == null && assemblyName.Length > 0)
            entry["assembly_name"] = assemblyName;
        candidates.Add(DotNetContainerSupport.Candidate(entry, null, null));
    }

    private static DotNetContainerCandidate FindDeclaredHandlerByClassAndPath(
        List<DotNetContainerCandidate> candidates,
        string kind,
        string className,
        string path)
    {
        for (int i = 0; i < candidates.Count; i++)
        {
            Dictionary<string, object> entry = candidates[i].Entry;
            if (!string.Equals(DotNetContainerSupport.ComponentString(entry, "type"), kind, StringComparison.OrdinalIgnoreCase))
                continue;
            if (!string.Equals(DotNetContainerSupport.ComponentString(entry, "class_name"), className, StringComparison.Ordinal))
                continue;
            if (!string.Equals(DotNetContainerSupport.ComponentString(entry, "route_pattern"), path, StringComparison.OrdinalIgnoreCase))
                continue;
            return candidates[i];
        }
        return null;
    }

    private static Assembly ResolveLoadedAssembly(string typeSpec, string className, string assemblyName)
    {
        string trimmedSpec = (typeSpec ?? "").Trim();
        string trimmedClass = (className ?? "").Trim();
        string trimmedAssembly = (assemblyName ?? "").Trim();
        if (trimmedSpec.Length == 0 && trimmedClass.Length == 0) return null;
        Assembly[] loaded;
        try { loaded = AppDomain.CurrentDomain.GetAssemblies(); }
        catch { loaded = new Assembly[0]; }
        if (trimmedAssembly.Length > 0)
        {
            bool targetAssemblyLoaded = false;
            for (int i = 0; i < loaded.Length; i++)
            {
                Assembly current = loaded[i];
                if (current == null) continue;
                string currentName = "";
                try { currentName = current.GetName().Name ?? ""; }
                catch { continue; }
                if (!string.Equals(currentName, trimmedAssembly, StringComparison.OrdinalIgnoreCase)) continue;
                targetAssemblyLoaded = true;
                if (trimmedClass.Length == 0) return current;
                Type matched = SafeGetAssemblyType(current, trimmedClass);
                if (matched != null) return matched.Assembly;
            }
            if (targetAssemblyLoaded && trimmedSpec.Length > 0)
            {
                try
                {
                    Type direct = Type.GetType(trimmedSpec, false);
                    if (direct != null) return direct.Assembly;
                }
                catch { }
            }
            return null;
        }
        if (trimmedClass.Length == 0) return null;
        try
        {
            Type coreOrExecuting = Type.GetType(trimmedClass, false);
            if (coreOrExecuting != null) return coreOrExecuting.Assembly;
        }
        catch { }
        for (int i = 0; i < loaded.Length; i++)
        {
            Type matched = SafeGetAssemblyType(loaded[i], trimmedClass);
            if (matched != null) return matched.Assembly;
        }
        return null;
    }

    private static Type SafeGetAssemblyType(Assembly assembly, string className)
    {
        if (assembly == null || string.IsNullOrEmpty(className)) return null;
        try
        {
            Type exact = assembly.GetType(className, false, false);
            if (exact != null) return exact;
            return assembly.GetType(className, false, true);
        }
        catch { return null; }
    }

    private static void AddDeclaredModulesFromWebConfigXml(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        XmlDocument doc = LoadWebConfigXml();
        if (doc == null) return;
        List<XmlNode> nodes = SelectWebServerAddNodes(doc, "modules");
        for (int i = 0; i < nodes.Count; i++)
        {
            string name = XmlAttribute(nodes[i], "name", "Name");
            string typeSpec = XmlAttribute(nodes[i], "type", "Type");
            AddDeclaredModuleEntry(candidates, applicationPath, name, typeSpec);
        }
    }

    private static void AddDeclaredHandlersFromWebConfigXml(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        XmlDocument doc = LoadWebConfigXml();
        if (doc == null) return;
        List<XmlNode> nodes = SelectWebServerAddNodes(doc, "handlers");
        for (int i = 0; i < nodes.Count; i++)
        {
            string name = XmlAttribute(nodes[i], "name", "Name");
            string typeSpec = XmlAttribute(nodes[i], "type", "Type");
            string path = XmlAttribute(nodes[i], "path", "Path");
            string verb = XmlAttribute(nodes[i], "verb", "Verb");
            AddDeclaredHandlerEntry(candidates, applicationPath, name, typeSpec, path, verb);
        }
    }

    private static XmlDocument LoadWebConfigXml()
    {
        string configPath = ResolveWebConfigPath();
        if (configPath.Length == 0) return null;
        try
        {
            XmlDocument doc = new XmlDocument();
            doc.XmlResolver = null;
            using (FileStream stream = new FileStream(
                configPath,
                FileMode.Open,
                FileAccess.Read,
                FileShare.ReadWrite | FileShare.Delete))
            {
                doc.Load(stream);
            }
            return doc;
        }
        catch { return null; }
    }

    private static string ResolveWebConfigPath()
    {
        Type hostingEnvType = DotNetContainerSupport.ResolveType("System.Web.Hosting.HostingEnvironment");
        string physicalPath = DotNetContainerSupport.GetStaticMember(hostingEnvType, "ApplicationPhysicalPath") as string ?? "";
        string found = FindWebConfigInDirectory(physicalPath);
        if (found.Length > 0) return found;
        string baseDir = "";
        try { baseDir = AppDomain.CurrentDomain.BaseDirectory ?? ""; }
        catch { baseDir = ""; }
        return FindWebConfigInDirectory(baseDir);
    }

    private static string FindWebConfigInDirectory(string directory)
    {
        string dir = (directory ?? "").Trim();
        if (dir.Length == 0) return "";
        try
        {
            string lower = Path.Combine(dir, "web.config");
            if (File.Exists(lower)) return lower;
            string pascal = Path.Combine(dir, "Web.config");
            if (File.Exists(pascal)) return pascal;
        }
        catch { }
        return "";
    }

    private static List<XmlNode> SelectWebServerAddNodes(XmlDocument doc, string sectionName)
    {
        List<XmlNode> result = new List<XmlNode>();
        if (doc == null || doc.DocumentElement == null) return result;
        try
        {
            XmlNodeList selected = doc.SelectNodes("/configuration/system.webServer/" + sectionName + "/add");
            if (selected != null && selected.Count > 0)
            {
                for (int i = 0; i < selected.Count; i++) result.Add(selected[i]);
                return result;
            }
        }
        catch { }
        XmlNode root = doc.DocumentElement;
        if (!string.Equals(root.LocalName, "configuration", StringComparison.OrdinalIgnoreCase)) return result;
        for (XmlNode child = root.FirstChild; child != null; child = child.NextSibling)
        {
            if (child.NodeType != XmlNodeType.Element
                || !string.Equals(child.LocalName, "system.webServer", StringComparison.OrdinalIgnoreCase)) continue;
            for (XmlNode section = child.FirstChild; section != null; section = section.NextSibling)
            {
                if (section.NodeType != XmlNodeType.Element
                    || !string.Equals(section.LocalName, sectionName, StringComparison.OrdinalIgnoreCase)) continue;
                for (XmlNode item = section.FirstChild; item != null; item = item.NextSibling)
                {
                    if (item.NodeType == XmlNodeType.Element
                        && string.Equals(item.LocalName, "add", StringComparison.OrdinalIgnoreCase))
                        result.Add(item);
                }
            }
        }
        return result;
    }

    private static string XmlAttribute(XmlNode node, string primaryName, string fallbackName)
    {
        if (node == null || node.Attributes == null) return "";
        XmlAttribute attr = node.Attributes[primaryName] ?? node.Attributes[fallbackName];
        return attr == null ? "" : (attr.Value ?? "").Trim();
    }

    private static string FirstConfigAttribute(object element, string propertyName, string attributeName)
    {
        string direct = DotNetContainerSupport.MemberString(element, propertyName);
        if (direct.Length > 0) return direct;
        object attrVal = DotNetContainerSupport.InvokeMember(element, "GetAttributeValue", attributeName);
        return attrVal == null ? "" : Convert.ToString(attrVal, CultureInfo.InvariantCulture) ?? "";
    }

    private static object WebApplicationSection(string sectionName)
    {
        Type manager = DotNetContainerSupport.ResolveType("System.Web.Configuration.WebConfigurationManager");
        return DotNetContainerSupport.InvokeStatic(manager, "GetWebApplicationSection", sectionName);
    }

    private static string TypeName(string typeSpec)
    {
        string text = (typeSpec ?? "").Trim();
        int comma = TopLevelCommaIndex(text);
        if (comma >= 0) text = text.Substring(0, comma).Trim();
        return text;
    }

    private static string AssemblyName(string typeSpec)
    {
        string text = (typeSpec ?? "").Trim();
        int comma = TopLevelCommaIndex(text);
        if (comma < 0 || comma + 1 >= text.Length) return "";
        string rest = text.Substring(comma + 1).Trim();
        int next = rest.IndexOf(',');
        return (next >= 0 ? rest.Substring(0, next) : rest).Trim();
    }

    private static int TopLevelCommaIndex(string text)
    {
        int depth = 0;
        for (int i = 0; i < text.Length; i++)
        {
            char c = text[i];
            if (c == '[') depth++;
            else if (c == ']' && depth > 0) depth--;
            else if (c == ',' && depth == 0) return i;
        }
        return -1;
    }

    private static List<object> SplitValues(string raw)
    {
        List<object> values = new List<object>();
        string[] parts = (raw ?? "").Split(',');
        for (int i = 0; i < parts.Length; i++)
        {
            string part = parts[i].Trim();
            if (part.Length > 0) values.Add(part);
        }
        return values;
    }

    private static void Remove(
        IDictionary args,
        IDictionary output,
        object hostHook,
        string applicationPath,
        string containerType)
    {
        List<DotNetContainerCandidate> candidates = ListCandidates(hostHook, applicationPath);
        DotNetContainerCandidate target = DotNetContainerRuntime.SelectCandidate(candidates, args);
        if (!DotNetContainerRuntime.ConfirmCandidate(output, target, args)) return;
        string type = DotNetContainerSupport.ComponentString(target.Entry, "type");
        string removalMode = DotNetContainerSupport.ComponentString(target.Entry, "removal_mode");
        bool removed = false;
        if (string.Equals(type, "virtual_path_provider", StringComparison.OrdinalIgnoreCase) && target.Source != null)
        {
            bool unlinked = UnlinkVirtualPathProvider(target.Source);
            bool disabled = DotNetContainerSupport.DisableComponent(hostHook, target.Source);
            removed = unlinked || disabled;
            if (removed && target.Registration != null)
                DotNetContainerSupport.RemoveRegistration(hostHook, target.Source);
        }
        else if (target.Source != null)
        {
            if (string.Equals(removalMode, "disable", StringComparison.OrdinalIgnoreCase))
                removed = DotNetContainerSupport.DisableComponent(hostHook, target.Source);
            else if (target.Registration != null)
                removed = DotNetContainerSupport.RemoveRegistration(hostHook, target.Source);
            if (removed && target.Registration != null)
                DotNetContainerSupport.RemoveRegistration(hostHook, target.Source);
        }
        if (!removed)
        {
            string code = string.Equals(removalMode, "readonly", StringComparison.OrdinalIgnoreCase)
                ? "immutable_component"
                : "remove_failed";
            DotNetContainerSupport.ErrorResponse(
                output,
                code,
                "The IIS/ASP.NET component could not be changed in the current runtime registration",
                DotNetContainerSupport.RollbackGuide(
                    DotNetContainerSupport.ComponentString(target.Entry, "type")));
            return;
        }
        List<DotNetContainerCandidate> after = ListCandidates(hostHook, applicationPath);
        DotNetContainerRuntime.CompleteSnapshot(output, containerType, hostHook, after, true);
    }
}
