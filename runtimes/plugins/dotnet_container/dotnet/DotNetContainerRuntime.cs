using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;

internal static class DotNetContainerRuntime
{
    internal static bool ExtractExec(object value, out IDictionary args, out IDictionary output, out object hostHook)
    {
        args = null;
        output = null;
        hostHook = null;
        object[] context = value as object[];
        if (context == null || context.Length < 4) return false;
        if (!string.Equals(context[0] as string, "exec", StringComparison.Ordinal)) return false;
        args = context[1] as IDictionary;
        output = context[2] as IDictionary;
        hostHook = context[3];
        return args != null && output != null;
    }

    internal static string ResolveContainer(object hostHook)
    {
        string siteBaseId;
        string kind = DotNetContainerSupport.HostKind(hostHook, out siteBaseId);
        if (kind == "aspnet_core" || kind == "iis_aspnet") return kind;
        if (DotNetContainerSupport.ResolveType("Microsoft.AspNetCore.Http.HttpContext") != null) return "aspnet_core";
        if (DotNetContainerSupport.ResolveType("System.Web.HttpContext") != null) return "iis_aspnet";
        return "unknown";
    }

    internal static List<object> Contexts(object hostHook, string containerType)
    {
        List<object> contexts = new List<object>();
        object services;
        object hostContext = DotNetContainerSupport.HostContext(hostHook, out services);
        string appPath = "/";
        if (hostContext != null)
        {
            object request = DotNetContainerSupport.GetMember(hostContext, "Request");
            string pathBase = DotNetContainerSupport.MemberString(request, "PathBase");
            string applicationPath = DotNetContainerSupport.MemberString(request, "ApplicationPath");
            appPath = DotNetContainerSupport.NormalizePath(DotNetContainerSupport.FirstNonEmpty(applicationPath, pathBase, "/"));
        }
        Dictionary<string, object> context = DotNetContainerSupport.MakeContext(appPath, containerType);
        contexts.Add(context);
        return contexts;
    }

    internal static List<DotNetContainerRegistration> Registrations(object hostHook)
    {
        List<DotNetContainerRegistration> registrations = DotNetContainerSupport.HostRegistrations(hostHook);
        string siteBaseId;
        string hostKind = DotNetContainerSupport.HostKind(hostHook, out siteBaseId);
        bool activeHostIdentity = Contains(new string[] { "aspnet_core", "iis_aspnet" }, hostKind)
            && DotNetContainerSupport.IsSiteBaseId(siteBaseId);
        for (int i = 0; i < registrations.Count; i++)
        {
            bool sameSiteBaseId = DotNetContainerSupport.IsSiteBaseId(registrations[i].SiteBaseID)
                && string.Equals(registrations[i].SiteBaseID, siteBaseId, StringComparison.OrdinalIgnoreCase);
            registrations[i].ActiveEndpoint = registrations[i].ActiveEndpoint && activeHostIdentity && sameSiteBaseId;
        }
        return registrations;
    }

    internal static Dictionary<string, object> RegistrationComponent(
        DotNetContainerRegistration registration,
        string applicationPath,
        int order)
    {
        return DotNetContainerSupport.MakeRegistrationComponent(
            registration.Component,
            registration,
            "",
            "",
            applicationPath,
            order,
            "");
    }

    internal static void AddRegistrations(
        List<object> components,
        List<DotNetContainerRegistration> registrations,
        string applicationPath,
        string[] acceptedTypes)
    {
        for (int i = 0; i < registrations.Count; i++)
        {
            Dictionary<string, object> component = RegistrationComponent(registrations[i], applicationPath, i);
            string type = Convert.ToString(component["type"], CultureInfo.InvariantCulture) ?? "";
            if (Contains(acceptedTypes, type)) components.Add(component);
        }
    }

    internal static bool Contains(string[] values, string target)
    {
        if (values == null) return false;
        for (int i = 0; i < values.Length; i++)
            if (string.Equals(values[i], target, StringComparison.OrdinalIgnoreCase)) return true;
        return false;
    }

    internal static Dictionary<string, object> SelectTarget(List<object> components, IDictionary args)
    {
        List<Dictionary<string, object>> matches = new List<Dictionary<string, object>>();
        for (int i = 0; i < components.Count; i++)
        {
            Dictionary<string, object> component = components[i] as Dictionary<string, object>;
            if (component != null && DotNetContainerSupport.MatchesComponent(component, args)) matches.Add(component);
        }
        if (matches.Count == 0) return null;
        if (matches.Count == 1) return matches[0];
        for (int i = 0; i < matches.Count; i++)
        {
            string exact = ExactLocator(matches[i], args);
            if (exact.Length > 0) return matches[i];
        }
        return matches[0];
    }

    internal static DotNetContainerCandidate SelectCandidate(
        List<DotNetContainerCandidate> candidates,
        IDictionary args)
    {
        List<DotNetContainerCandidate> matches = new List<DotNetContainerCandidate>();
        for (int i = 0; i < candidates.Count; i++)
        {
            if (DotNetContainerSupport.MatchesComponent(candidates[i].Entry, args)) matches.Add(candidates[i]);
        }
        if (matches.Count == 0) return null;
        if (matches.Count == 1) return matches[0];
        for (int i = 0; i < matches.Count; i++)
        {
            string exact = ExactLocator(matches[i].Entry, args);
            if (exact.Length > 0) return matches[i];
        }
        return matches[0];
    }

    internal static string ExactLocator(Dictionary<string, object> component, IDictionary args)
    {
        string name = DotNetContainerSupport.Arg(args, "n", "name").Trim();
        string className = DotNetContainerSupport.Arg(args, "cls", "class_name").Trim();
        string url = DotNetContainerSupport.Arg(args, "up", "url_pattern").Trim();
        string route = DotNetContainerSupport.Arg(args, "rp", "route_pattern").Trim();
        string actualName = Convert.ToString(component["name"], CultureInfo.InvariantCulture) ?? "";
        string actualClass = Convert.ToString(component["class_name"], CultureInfo.InvariantCulture) ?? "";
        string actualURL = Convert.ToString(component["url_pattern"], CultureInfo.InvariantCulture) ?? "";
        string actualRoute = Convert.ToString(component["route_pattern"], CultureInfo.InvariantCulture) ?? "";
        if (name.Length > 0 && (string.Equals(name, actualName, StringComparison.OrdinalIgnoreCase)
            || string.Equals(name, actualClass, StringComparison.OrdinalIgnoreCase))) return "name";
        if (className.Length > 0 && string.Equals(className, actualClass, StringComparison.OrdinalIgnoreCase)) return "class";
        if (url.Length > 0 && string.Equals(url, actualURL, StringComparison.OrdinalIgnoreCase)) return "url";
        if (route.Length > 0 && string.Equals(
            DotNetContainerSupport.NormalizeRouteLocator(route),
            DotNetContainerSupport.NormalizeRouteLocator(actualRoute),
            StringComparison.OrdinalIgnoreCase)) return "route";
        return "";
    }

    internal static bool ConfirmTarget(IDictionary output, Dictionary<string, object> target, IDictionary args)
    {
        if (target == null)
        {
            DotNetContainerSupport.ErrorResponse(output, "component_not_found", "No matching live component was found", DotNetContainerSupport.RollbackGuide(""));
            return false;
        }
        string removalMode = Convert.ToString(target["removal_mode"], CultureInfo.InvariantCulture) ?? "";
        if (string.Equals(removalMode, "readonly", StringComparison.OrdinalIgnoreCase))
        {
            bool protectedComponent = DotNetContainerSupport.ComponentIsProtected(target);
            DotNetContainerSupport.ErrorResponse(
                output,
                protectedComponent ? "protected_component" : "immutable_component",
                protectedComponent
                    ? "The component is protected by the host framework and cannot be removed at runtime"
                    : "The component is read-only and cannot be removed at runtime",
                DotNetContainerSupport.RollbackGuide(""));
            return false;
        }
        bool activeEndpoint = target["active_endpoint"] is bool && (bool)target["active_endpoint"];
        if (activeEndpoint && !DotNetContainerSupport.BoolArg(args, "force"))
        {
            DotNetContainerSupport.ErrorResponse(
                output,
                "active_connector_component",
                "The component belongs to the active connector endpoint; set force=true to confirm endpoint disconnection",
                DotNetContainerSupport.RollbackGuide(""));
            return false;
        }
        return true;
    }

    internal static bool ConfirmCandidate(
        IDictionary output,
        DotNetContainerCandidate candidate,
        IDictionary args)
    {
        return ConfirmTarget(output, candidate == null ? null : candidate.Entry, args) && candidate != null;
    }

    internal static List<object> CandidateComponents(List<DotNetContainerCandidate> candidates)
    {
        List<object> components = new List<object>();
        for (int i = 0; i < candidates.Count; i++) components.Add(candidates[i].Entry);
        return components;
    }

    internal static void CompleteSnapshot(
        IDictionary output,
        string containerType,
        object hostHook,
        List<object> components,
        bool removed)
    {
        Dictionary<string, object> snapshot = DotNetContainerSupport.MakeSnapshot(
            containerType,
            DotNetContainerSupport.ServerInfo(containerType),
            Contexts(hostHook, containerType),
            components,
            removed);
        DotNetContainerSupport.CompleteResponse(output, snapshot, removed);
    }

    internal static void CompleteSnapshot(
        IDictionary output,
        string containerType,
        object hostHook,
        List<DotNetContainerCandidate> candidates,
        bool removed)
    {
        CompleteSnapshot(output, containerType, hostHook, CandidateComponents(candidates), removed);
    }

    internal static void ErrorUnsupported(IDictionary output, string operation)
    {
        DotNetContainerSupport.ErrorResponse(
            output,
            "unsupported_operation",
            "dotnet.container plugin layer does not support operation " + operation,
            DotNetContainerSupport.RollbackGuide(""));
    }
}
