using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Reflection;

public sealed class DotNetContainerAspNetCorePlugin
{
    private sealed class EndpointSourceState
    {
        internal readonly object Source;
        internal bool Declared;
        internal bool ActiveEndpoint;

        internal EndpointSourceState(object source, bool declared, bool activeEndpoint)
        {
            Source = source;
            Declared = declared;
            ActiveEndpoint = activeEndpoint;
        }
    }

    private static readonly string[] AcceptedTypes = new string[]
    {
        "middleware",
        "endpoint",
        "startup_filter"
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
        return 0x444E4343;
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
        List<EndpointSourceState> endpointSources = new List<EndpointSourceState>();
        AddRuntimeRegistrations(candidates, endpointSources, hostHook, applicationPath);
        AddHostStartupFilters(candidates, hostHook, applicationPath);
        AddHostEndpointSources(endpointSources, hostHook);
        for (int i = 0; i < endpointSources.Count; i++)
            AddEndpointComponents(candidates, endpointSources[i], applicationPath);
        return candidates;
    }

    private static void AddRuntimeRegistrations(
        List<DotNetContainerCandidate> candidates,
        List<EndpointSourceState> endpointSources,
        object hostHook,
        string applicationPath)
    {
        List<DotNetContainerRegistration> registrations = DotNetContainerRuntime.Registrations(hostHook);
        for (int i = 0; i < registrations.Count; i++)
        {
            object component = registrations[i].Component;
            if (component == null || DotNetContainerSupport.Disabled(component)) continue;
            if (DotNetContainerSupport.IsEndpointDataSource(component))
            {
                bool mutable = HasEndpointRemoveMethod(component);
                AddUniqueSource(endpointSources, component, !mutable, registrations[i].ActiveEndpoint);
                continue;
            }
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

    private static void AddHostStartupFilters(
        List<DotNetContainerCandidate> candidates,
        object hostHook,
        string applicationPath)
    {
        object services;
        DotNetContainerSupport.HostContext(hostHook, out services);
        if (services == null) return;
        Type filterInterface = DotNetContainerSupport.ResolveType("Microsoft.AspNetCore.Hosting.IStartupFilter");
        if (filterInterface == null) return;
        IEnumerable filters = null;
        try
        {
            Type enumerableType = typeof(IEnumerable<>).MakeGenericType(new Type[] { filterInterface });
            filters = DotNetContainerSupport.ResolveService(services, enumerableType) as IEnumerable;
        }
        catch { return; }
        if (filters == null) return;
        int order = candidates.Count;
        foreach (object filter in filters)
        {
            if (filter == null || DotNetContainerSupport.Disabled(filter)) continue;
            bool alreadyListed = false;
            Type filterType = filter.GetType();
            string className = filterType.FullName ?? filterType.Name;
            for (int i = 0; i < candidates.Count; i++)
            {
                if (object.ReferenceEquals(candidates[i].Source, filter))
                {
                    alreadyListed = true;
                    break;
                }
                if (string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "type"), "startup_filter", StringComparison.OrdinalIgnoreCase)
                    && string.Equals(DotNetContainerSupport.ComponentString(candidates[i].Entry, "class_name"), className, StringComparison.Ordinal))
                {
                    alreadyListed = true;
                    break;
                }
            }
            if (alreadyListed) continue;
            string name = DotNetContainerSupport.MemberString(filter, "DisplayName", "Name");
            if (name.Length == 0) name = filterType.Name;
            string route = DotNetContainerSupport.MemberString(filter, "RoutePattern", "URLPattern");
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "startup_filter",
                applicationPath,
                "startup",
                name,
                className,
                filterType.Assembly,
                true,
                true,
                order++,
                route,
                route,
                DotNetContainerSupport.MemberStringList(filter, "HTTPMethods"),
                "readonly",
                false);
            candidates.Add(DotNetContainerSupport.Candidate(entry, null, null));
        }
    }

    private static void AddHostEndpointSources(List<EndpointSourceState> endpointSources, object hostHook)
    {
        IEnumerable sources = DotNetContainerSupport.HostEndpointSources(hostHook) as IEnumerable;
        if (sources == null) return;
        foreach (object source in sources)
        {
            bool mutable = HasEndpointRemoveMethod(source);
            AddUniqueSource(endpointSources, source, !mutable, false);
        }
    }

    private static void AddUniqueSource(
        List<EndpointSourceState> sources,
        object source,
        bool declared,
        bool activeEndpoint)
    {
        if (source == null || !DotNetContainerSupport.IsEndpointDataSource(source)) return;
        for (int i = 0; i < sources.Count; i++)
        {
            if (!object.ReferenceEquals(sources[i].Source, source)) continue;
            sources[i].Declared = sources[i].Declared || declared;
            sources[i].ActiveEndpoint = sources[i].ActiveEndpoint || activeEndpoint;
            return;
        }
        sources.Add(new EndpointSourceState(source, declared, activeEndpoint));
    }

    private static void AddEndpointComponents(
        List<DotNetContainerCandidate> candidates,
        EndpointSourceState state,
        string applicationPath)
    {
        object source = state.Source;
        IEnumerable endpoints = DotNetContainerSupport.GetMember(source, "Endpoints") as IEnumerable;
        if (endpoints == null) return;
        bool mutable = HasEndpointRemoveMethod(source);
        Type sourceType = source.GetType();
        int order = 0;
        foreach (object endpoint in endpoints)
        {
            if (endpoint == null) continue;
            string name = DotNetContainerSupport.MemberString(endpoint, "DisplayName");
            string route = EndpointRoute(endpoint);
            if (name.Length == 0) name = route;
            if (name.Length == 0) name = endpoint.GetType().Name;
            Type targetType = ResolveEndpointTargetType(endpoint, sourceType);
            Assembly targetAssembly = targetType != null ? targetType.Assembly : sourceType.Assembly;
            string targetClassName = targetType != null
                ? (targetType.FullName ?? targetType.Name)
                : (sourceType.FullName ?? sourceType.Name);
            string resolvedAsmName;
            string resolvedAsmPath;
            bool onDisk;
            bool isDynamic;
            DotNetContainerSupport.ResolveAssemblyMetadata(
                targetAssembly,
                out resolvedAsmName,
                out resolvedAsmPath,
                out onDisk,
                out isDynamic);
            bool ownerlessDynamicMethod = object.ReferenceEquals(targetType, sourceType)
                && HasOwnerlessEndpointDynamicMethod(endpoint);
            bool declared = state.Declared;
            if (isDynamic || !onDisk || ownerlessDynamicMethod) declared = false;
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "endpoint",
                applicationPath,
                "endpoint",
                name,
                targetClassName,
                targetAssembly,
                declared,
                true,
                order++,
                route,
                route,
                EndpointMethods(endpoint),
                mutable ? "remove" : "readonly",
                state.ActiveEndpoint);
            if (ownerlessDynamicMethod)
            {
                entry["is_dynamic"] = true;
                entry["assembly_on_disk"] = false;
                entry["assembly_path"] = "";
            }
            object reference = mutable
                ? new DotNetContainerCollectionReference(source, endpoint)
                : null;
            candidates.Add(DotNetContainerSupport.Candidate(entry, reference, null));
        }
    }

    private static Type ResolveEndpointTargetType(object endpoint, Type fallbackType)
    {
        IEnumerable metadata = DotNetContainerSupport.GetMember(endpoint, "Metadata") as IEnumerable;
        if (metadata != null)
        {
            Type controllerType = null;
            Type pageType = null;
            Type methodDeclaringType = null;
            foreach (object item in metadata)
            {
                if (item == null) continue;
                Type itemType = item.GetType();
                if (controllerType == null && DotNetContainerSupport.InheritsFromType(itemType, "ControllerActionDescriptor"))
                {
                    controllerType = UnwrapType(DotNetContainerSupport.GetMember(item, "ControllerTypeInfo"));
                }
                else if (pageType == null && DotNetContainerSupport.InheritsFromType(itemType, "CompiledPageActionDescriptor"))
                {
                    pageType = UnwrapType(DotNetContainerSupport.GetMember(item, "PageTypeInfo"));
                    if (pageType == null)
                        pageType = UnwrapType(DotNetContainerSupport.GetMember(item, "HandlerTypeInfo"));
                }
                else if (methodDeclaringType == null)
                {
                    MethodInfo method = item as MethodInfo;
                    if (method != null && method.DeclaringType != null)
                        methodDeclaringType = method.DeclaringType;
                }
            }
            if (controllerType != null) return controllerType;
            if (pageType != null) return pageType;
            if (methodDeclaringType != null) return methodDeclaringType;
        }
        Delegate del = DotNetContainerSupport.GetMember(endpoint, "RequestDelegate") as Delegate;
        if (del != null)
        {
            Type delegateType = del.Target != null && !IsFrameworkDelegateTarget(del.Target.GetType())
                ? del.Target.GetType()
                : (del.Method != null ? del.Method.DeclaringType : null);
            if (delegateType != null) return delegateType;
        }
        return fallbackType;
    }

    private static Type UnwrapType(object typeOrTypeInfo)
    {
        if (typeOrTypeInfo == null) return null;
        Type direct = typeOrTypeInfo as Type;
        if (direct != null) return direct;
        return DotNetContainerSupport.InvokeMember(typeOrTypeInfo, "AsType") as Type;
    }

    private static bool IsFrameworkDelegateTarget(Type targetType)
    {
        if (targetType == null) return true;
        string assemblyName = "";
        try { assemblyName = targetType.Assembly.GetName().Name ?? ""; }
        catch { assemblyName = ""; }
        if (DotNetContainerSupport.IsFrameworkAssembly(assemblyName)
            || string.Equals(assemblyName, "Microsoft.AspNetCore", StringComparison.OrdinalIgnoreCase))
            return true;
        string fullName = targetType.FullName ?? "";
        return fullName.StartsWith("Microsoft.AspNetCore.", StringComparison.OrdinalIgnoreCase)
            || fullName.StartsWith("Microsoft.Extensions.", StringComparison.OrdinalIgnoreCase)
            || fullName.StartsWith("System.", StringComparison.OrdinalIgnoreCase);
    }

    private static bool HasOwnerlessEndpointDynamicMethod(object endpoint)
    {
        IEnumerable metadata = DotNetContainerSupport.GetMember(endpoint, "Metadata") as IEnumerable;
        if (metadata != null)
        {
            foreach (object item in metadata)
            {
                MethodInfo method = item as MethodInfo;
                if (method != null && method.DeclaringType == null) return true;
            }
        }
        Delegate del = DotNetContainerSupport.GetMember(endpoint, "RequestDelegate") as Delegate;
        if (del != null && del.Target == null && del.Method != null && del.Method.DeclaringType == null)
            return true;
        return false;
    }

    private static string EndpointRoute(object endpoint)
    {
        object routePattern = DotNetContainerSupport.GetMember(endpoint, "RoutePattern");
        if (routePattern != null)
        {
            string raw = DotNetContainerSupport.MemberString(routePattern, "RawText");
            if (raw.Length > 0) return raw;
            return Convert.ToString(routePattern, CultureInfo.InvariantCulture) ?? "";
        }
        return DotNetContainerSupport.MemberString(endpoint, "RoutePattern");
    }

    private static List<object> EndpointMethods(object endpoint)
    {
        return DotNetContainerSupport.ExtractHttpMethodsFromMetadata(
            DotNetContainerSupport.GetMember(endpoint, "Metadata") as IEnumerable);
    }

    private static bool HasEndpointRemoveMethod(object source)
    {
        if (source == null) return false;
        MethodInfo[] methods = source.GetType().GetMethods(
            BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        for (int i = 0; i < methods.Length; i++)
        {
            if (methods[i].Name != "Remove" && methods[i].Name != "RemoveByPattern") continue;
            ParameterInfo[] parameters = methods[i].GetParameters();
            if (parameters.Length == 1 && parameters[0].ParameterType == typeof(string)) return true;
        }
        return false;
    }

    private static bool RemoveEndpoint(Dictionary<string, object> entry, DotNetContainerCollectionReference reference)
    {
        object source = reference.Collection;
        string name = DotNetContainerSupport.ComponentString(entry, "name");
        string route = DotNetContainerSupport.ComponentString(entry, "route_pattern");
        string normalizedRoute = DotNetContainerSupport.NormalizeRouteLocator(route);
        if (name.Length > 0 && InvokeStringMethod(source, "Remove", name)) return true;
        if (route.Length > 0 && InvokeStringMethod(source, "RemoveByPattern", route)) return true;
        if (normalizedRoute.Length > 0
            && !string.Equals(normalizedRoute, route, StringComparison.Ordinal)
            && InvokeStringMethod(source, "RemoveByPattern", normalizedRoute)) return true;
        return false;
    }

    private static bool InvokeStringMethod(object target, string name, string value)
    {
        if (target == null) return false;
        MethodInfo[] methods = target.GetType().GetMethods(
            BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo method = methods[i];
            if (method.Name != name) continue;
            ParameterInfo[] parameters = method.GetParameters();
            if (parameters.Length != 1 || parameters[0].ParameterType != typeof(string)) continue;
            try
            {
                object result = method.Invoke(target, new object[] { value });
                return result is bool ? (bool)result : result != null;
            }
            catch { return false; }
        }
        return false;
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
        if (string.Equals(type, "endpoint", StringComparison.OrdinalIgnoreCase))
        {
            DotNetContainerCollectionReference reference = target.Source as DotNetContainerCollectionReference;
            if (reference != null) removed = RemoveEndpoint(target.Entry, reference);
        }
        else if (target.Registration != null && target.Source != null)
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
            DotNetContainerSupport.ErrorResponse(
                output,
                "immutable_component",
                "The ASP.NET Core component is fixed in the current pipeline or data source",
                DotNetContainerSupport.RollbackGuide(type));
            return;
        }
        List<DotNetContainerCandidate> after = ListCandidates(hostHook, applicationPath);
        DotNetContainerRuntime.CompleteSnapshot(output, containerType, hostHook, after, true);
    }
}
