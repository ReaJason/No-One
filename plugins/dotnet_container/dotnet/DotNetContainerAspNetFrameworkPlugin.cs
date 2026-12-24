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
        AddDeclaredModules(candidates, applicationPath);
        AddDeclaredHandlers(candidates, applicationPath);
        AddRuntimeRegistrations(candidates, hostHook, applicationPath);
        return candidates;
    }

    private static void AddRuntimeRegistrations(
        List<DotNetContainerCandidate> candidates,
        object hostHook,
        string applicationPath)
    {
        List<DotNetContainerRegistration> registrations = DotNetContainerRuntime.Registrations(hostHook);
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
            candidates.Add(DotNetContainerSupport.Candidate(entry, component, registrations[i]));
        }
    }

    private static void AddDeclaredModules(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        object section = WebApplicationSection("system.web/httpModules");
        IEnumerable modules = DotNetContainerSupport.GetMember(section, "Modules") as IEnumerable;
        if (modules == null) modules = section as IEnumerable;
        if (modules == null) return;
        int order = 0;
        foreach (object module in modules)
        {
            string name = DotNetContainerSupport.MemberString(module, "Name");
            string typeSpec = DotNetContainerSupport.MemberString(module, "Type");
            if (name.Length == 0 && typeSpec.Length == 0) continue;
            string className = TypeName(typeSpec);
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
        object section = WebApplicationSection("system.web/httpHandlers");
        IEnumerable handlers = DotNetContainerSupport.GetMember(section, "Handlers") as IEnumerable;
        if (handlers == null) handlers = section as IEnumerable;
        if (handlers == null) return;
        int order = candidates.Count;
        foreach (object handler in handlers)
        {
            string name = DotNetContainerSupport.MemberString(handler, "Name");
            string typeSpec = DotNetContainerSupport.MemberString(handler, "Type");
            string path = DotNetContainerSupport.MemberString(handler, "Path");
            string verb = DotNetContainerSupport.MemberString(handler, "Verb");
            if (name.Length == 0 && typeSpec.Length == 0 && path.Length == 0) continue;
            List<object> methods = SplitValues(verb);
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                path.IndexOf("*", StringComparison.Ordinal) >= 0 ? "http_handler_factory" : "http_handler",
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
        string removalMode = DotNetContainerSupport.ComponentString(target.Entry, "removal_mode");
        bool removed = false;
        if (target.Registration != null && target.Source != null)
        {
            if (string.Equals(removalMode, "disable", StringComparison.OrdinalIgnoreCase))
                removed = DotNetContainerSupport.HasWritableEnabled(target.Source)
                    && DotNetContainerSupport.EnableRegistration(hostHook, target.Source, false);
            else
                removed = DotNetContainerSupport.RemoveRegistration(hostHook, target.Source);
            if (removed) DotNetContainerSupport.RemoveRegistration(hostHook, target.Source);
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
