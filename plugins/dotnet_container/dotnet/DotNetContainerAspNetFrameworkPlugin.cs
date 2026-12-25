using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Reflection;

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
            if (HasCandidateByRefOrClass(candidates, "http_module", module, key, className)) continue;
            DotNetContainerRegistration registration = DotNetContainerSupport.FindRegistration(registrations, module);
            bool isFramework = DotNetContainerSupport.IsFrameworkAssembly(moduleType.Assembly.GetName().Name ?? "")
                || className.StartsWith("System.Web.", StringComparison.OrdinalIgnoreCase);
            bool canDisable = !isFramework && DotNetContainerSupport.HasWritableEnabled(module);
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
        AddDeclaredModulesFromSection(candidates, WebApplicationSection("system.webServer/modules"), applicationPath);
    }

    private static void AddDeclaredModulesFromSection(
        List<DotNetContainerCandidate> candidates,
        object section,
        string applicationPath)
    {
        IEnumerable modules = DotNetContainerSupport.GetMember(section, "Modules") as IEnumerable;
        if (modules == null) modules = DotNetContainerSupport.InvokeMember(section, "GetCollection") as IEnumerable;
        if (modules == null) modules = section as IEnumerable;
        if (modules == null) return;
        int order = candidates.Count;
        foreach (object module in modules)
        {
            string name = FirstConfigAttribute(module, "Name", "name");
            string typeSpec = FirstConfigAttribute(module, "Type", "type");
            if (name.Length == 0 && typeSpec.Length == 0) continue;
            string className = TypeName(typeSpec);
            if (HasCandidateByRefOrClass(candidates, "http_module", null, name, className)) continue;
            string assemblyName = AssemblyName(typeSpec);
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "http_module",
                applicationPath,
                "module",
                name,
                className,
                null,
                true,
                false,
                order++,
                "",
                "",
                new List<object>(),
                "readonly",
                false);
            entry["assembly_name"] = assemblyName;
            candidates.Add(DotNetContainerSupport.Candidate(entry, null, null));
        }
    }

    private static void AddDeclaredHandlers(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        AddDeclaredHandlersFromSection(candidates, WebApplicationSection("system.web/httpHandlers"), applicationPath);
        AddDeclaredHandlersFromSection(candidates, WebApplicationSection("system.webServer/handlers"), applicationPath);
    }

    private static void AddDeclaredHandlersFromSection(
        List<DotNetContainerCandidate> candidates,
        object section,
        string applicationPath)
    {
        IEnumerable handlers = DotNetContainerSupport.GetMember(section, "Handlers") as IEnumerable;
        if (handlers == null) handlers = DotNetContainerSupport.InvokeMember(section, "GetCollection") as IEnumerable;
        if (handlers == null) handlers = section as IEnumerable;
        if (handlers == null) return;
        int order = candidates.Count;
        foreach (object handler in handlers)
        {
            string name = FirstConfigAttribute(handler, "Name", "name");
            string typeSpec = FirstConfigAttribute(handler, "Type", "type");
            string path = FirstConfigAttribute(handler, "Path", "path");
            string verb = FirstConfigAttribute(handler, "Verb", "verb");
            if (name.Length == 0 && typeSpec.Length == 0 && path.Length == 0) continue;
            string kind = path.IndexOf("*", StringComparison.Ordinal) >= 0 ? "http_handler_factory" : "http_handler";
            if (name.Length > 0 && FindCandidateByName(candidates, kind, name) != null) continue;
            List<object> methods = SplitValues(verb);
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                kind,
                applicationPath,
                "handler",
                name,
                TypeName(typeSpec),
                null,
                true,
                false,
                order++,
                path,
                path,
                methods,
                "readonly",
                false);
            entry["assembly_name"] = AssemblyName(typeSpec);
            candidates.Add(DotNetContainerSupport.Candidate(entry, null, null));
        }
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
        int comma = text.IndexOf(',');
        if (comma >= 0) text = text.Substring(0, comma).Trim();
        return text;
    }

    private static string AssemblyName(string typeSpec)
    {
        string text = (typeSpec ?? "").Trim();
        int comma = text.IndexOf(',');
        if (comma < 0 || comma + 1 >= text.Length) return "";
        string rest = text.Substring(comma + 1).Trim();
        int next = rest.IndexOf(',');
        return (next >= 0 ? rest.Substring(0, next) : rest).Trim();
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
