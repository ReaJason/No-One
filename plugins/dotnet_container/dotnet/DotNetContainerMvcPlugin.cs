using System;
using System.Collections;
using System.Collections.Generic;
using System.Globalization;
using System.Reflection;

public sealed class DotNetContainerMvcPlugin
{
    private static readonly string[] AcceptedTypes = new string[]
    {
        "mvc_route",
        "mvc_controller",
        "mvc_action",
        "mvc_filter"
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
        return 0x444E434D;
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
        AddRuntimeRegistrations(candidates, registrations, hostHook, applicationPath);
        AddFrameworkRoutes(candidates, applicationPath, registrations);
        AddFrameworkFilters(candidates, applicationPath);
        AddFrameworkControllers(candidates, applicationPath);
        AddCoreDescriptors(candidates, hostHook, applicationPath);
        return candidates;
    }

    private static void AddRuntimeRegistrations(
        List<DotNetContainerCandidate> candidates,
        List<DotNetContainerRegistration> registrations,
        object hostHook,
        string applicationPath)
    {
        for (int i = 0; i < registrations.Count; i++)
        {
            object component = registrations[i].Component;
            if (component == null || DotNetContainerSupport.Disabled(component)) continue;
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

    private static void AddFrameworkRoutes(
        List<DotNetContainerCandidate> candidates,
        string applicationPath,
        List<DotNetContainerRegistration> registrations)
    {
        Type tableType = DotNetContainerSupport.ResolveType("System.Web.Routing.RouteTable");
        object routes = DotNetContainerSupport.GetStaticMember(tableType, "Routes");
        AddRoutes(candidates, routes, applicationPath, registrations);
    }

    private static void AddRoutes(
        List<DotNetContainerCandidate> candidates,
        object routes,
        string applicationPath,
        List<DotNetContainerRegistration> registrations)
    {
        IEnumerable items = routes as IEnumerable;
        if (items == null) return;
        int order = 0;
        foreach (object route in items)
        {
            if (route == null) continue;
            Type routeType = route.GetType();
            string pattern = DotNetContainerSupport.MemberString(route, "Url", "RouteTemplate");
            string name = DotNetContainerSupport.MemberString(route, "Name");
            if (name.Length == 0) name = pattern;
            if (name.Length == 0) name = routeType.Name;
            bool mutable = HasRemoveMethod(routes);
            DotNetContainerRegistration registration = DotNetContainerSupport.FindRegistration(registrations, route);
            bool activeEndpoint = registration != null && registration.ActiveEndpoint;
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "mvc_route",
                applicationPath,
                "route",
                name,
                routeType.FullName ?? routeType.Name,
                routeType.Assembly,
                true,
                true,
                order++,
                pattern,
                pattern,
                new List<object>(),
                mutable ? "remove" : "readonly",
                activeEndpoint);
            object source = mutable
                ? new DotNetContainerCollectionReference(routes, route)
                : null;
            candidates.Add(DotNetContainerSupport.Candidate(entry, source, registration));
        }
    }

    private static void AddFrameworkFilters(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        Type globalType = DotNetContainerSupport.ResolveType("System.Web.Mvc.GlobalFilters");
        object filters = DotNetContainerSupport.GetStaticMember(globalType, "Filters");
        IEnumerable items = filters as IEnumerable;
        if (items == null) return;
        int order = candidates.Count;
        foreach (object wrapper in items)
        {
            if (wrapper == null) continue;
            object filter = DotNetContainerSupport.GetMember(wrapper, "Instance");
            if (filter == null) filter = wrapper;
            if (DotNetContainerSupport.Disabled(filter)) continue;
            bool mutable = HasRemoveMethod(filters);
            bool canDisable = DotNetContainerSupport.HasWritableEnabled(filter);
            DotNetContainerCandidate existing = FindCandidateBySource(candidates, filter);
            if (existing != null)
            {
                existing.Source = mutable
                    ? new DotNetContainerCollectionReference(filters, wrapper)
                    : canDisable ? filter : null;
                existing.Entry["removal_mode"] = mutable ? "remove" : canDisable ? "disable" : "readonly";
                continue;
            }
            Type filterType = filter.GetType();
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "mvc_filter",
                applicationPath,
                "filter",
                filterType.Name,
                filterType.FullName ?? filterType.Name,
                filterType.Assembly,
                true,
                true,
                order++,
                "",
                "",
                new List<object>(),
                mutable ? "remove" : canDisable ? "disable" : "readonly",
                false);
            object source = mutable
                ? new DotNetContainerCollectionReference(filters, wrapper)
                : canDisable ? filter : null;
            candidates.Add(DotNetContainerSupport.Candidate(entry, source, null));
        }
    }

    private static void AddFrameworkControllers(
        List<DotNetContainerCandidate> candidates,
        string applicationPath)
    {
        Type controllerBase = DotNetContainerSupport.ResolveType("System.Web.Mvc.Controller");
        if (controllerBase == null) return;
        List<Type> types = ControllerTypes(controllerBase);
        int order = candidates.Count;
        for (int i = 0; i < types.Count; i++)
        {
            Type type = types[i];
            string className = type.FullName ?? type.Name;
            Dictionary<string, object> controller = DotNetContainerSupport.MakeComponent(
                "mvc_controller",
                applicationPath,
                "controller",
                type.Name,
                className,
                type.Assembly,
                true,
                true,
                order++,
                "",
                "",
                new List<object>(),
                "readonly",
                false);
            candidates.Add(DotNetContainerSupport.Candidate(controller, null, null));
            AddFrameworkActions(candidates, type, applicationPath, ref order);
        }
    }

    private static List<Type> ControllerTypes(Type controllerBase)
    {
        List<Type> result = new List<Type>();
        Assembly[] assemblies = AppDomain.CurrentDomain.GetAssemblies();
        for (int i = 0; i < assemblies.Length; i++)
        {
            Type[] types;
            try { types = assemblies[i].GetTypes(); }
            catch (ReflectionTypeLoadException ex)
            {
                types = ex.Types;
            }
            catch { continue; }
            for (int j = 0; j < types.Length; j++)
            {
                Type type = types[j];
                if (type == null || type.IsAbstract || !type.IsClass) continue;
                bool matches = false;
                try { matches = type.IsSubclassOf(controllerBase); }
                catch { }
                if (matches) result.Add(type);
            }
        }
        return result;
    }

    private static void AddFrameworkActions(
        List<DotNetContainerCandidate> candidates,
        Type controllerType,
        string applicationPath,
        ref int order)
    {
        MethodInfo[] methods = controllerType.GetMethods(BindingFlags.Instance | BindingFlags.Public);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo method = methods[i];
            if (method.DeclaringType == null || IsFrameworkMethod(method)) continue;
            string className = controllerType.FullName + "." + method.Name;
            Dictionary<string, object> action = DotNetContainerSupport.MakeComponent(
                "mvc_action",
                applicationPath,
                "controller",
                method.Name,
                className,
                controllerType.Assembly,
                true,
                true,
                order++,
                "",
                "",
                new List<object>(),
                "readonly",
                false);
            candidates.Add(DotNetContainerSupport.Candidate(action, null, null));
        }
    }

    private static bool IsFrameworkMethod(MethodInfo method)
    {
        Type declaring = method.DeclaringType;
        if (declaring == null) return false;
        string name = declaring.FullName ?? "";
        return name.StartsWith("System.", StringComparison.Ordinal)
            || name.StartsWith("Microsoft.", StringComparison.Ordinal);
    }

    private static void AddCoreDescriptors(
        List<DotNetContainerCandidate> candidates,
        object hostHook,
        string applicationPath)
    {
        int order = candidates.Count;
        List<object> seenFilters = new List<object>();
        object services;
        DotNetContainerSupport.HostContext(hostHook, out services);
        IEnumerable descriptors = CoreActionDescriptors(services);
        List<object> descriptorCachedFilters = CollectDescriptorFilters(descriptors);
        AddCoreGlobalFilters(candidates, services, descriptorCachedFilters, applicationPath, seenFilters, ref order);
        if (descriptors == null) return;
        Dictionary<string, bool> seenControllers = new Dictionary<string, bool>();
        foreach (object descriptor in descriptors)
        {
            if (descriptor == null) continue;
            AddCoreDescriptor(candidates, descriptor, applicationPath, seenControllers, seenFilters, ref order);
        }
    }

    private static IEnumerable CoreActionDescriptors(object services)
    {
        if (services == null) return null;
        Type providerInterface = DotNetContainerSupport.ResolveType(
            "Microsoft.AspNetCore.Mvc.Infrastructure.IActionDescriptorCollectionProvider");
        object provider = DotNetContainerSupport.ResolveService(services, providerInterface);
        if (provider == null) return null;
        object descriptorCollection = DotNetContainerSupport.GetMember(provider, "ActionDescriptors");
        IEnumerable descriptors = descriptorCollection as IEnumerable;
        if (descriptors == null)
            descriptors = DotNetContainerSupport.GetMember(descriptorCollection, "Items") as IEnumerable;
        return descriptors;
    }

    private static List<object> CollectDescriptorFilters(IEnumerable descriptors)
    {
        List<object> cached = new List<object>();
        if (descriptors == null) return cached;
        foreach (object descriptor in descriptors)
        {
            if (descriptor == null) continue;
            IEnumerable filterDescriptors = DotNetContainerSupport.GetMember(descriptor, "FilterDescriptors") as IEnumerable;
            if (filterDescriptors == null) continue;
            foreach (object descriptorEntry in filterDescriptors)
            {
                object filter = DotNetContainerSupport.GetMember(descriptorEntry, "Filter");
                if (filter != null && !HasReference(cached, filter)) cached.Add(filter);
            }
        }
        return cached;
    }

    private static void AddCoreGlobalFilters(
        List<DotNetContainerCandidate> candidates,
        object services,
        List<object> descriptorCachedFilters,
        string applicationPath,
        List<object> seenFilters,
        ref int order)
    {
        object filters = CoreGlobalFilters(services);
        IEnumerable items = filters as IEnumerable;
        if (items == null) return;
        bool mutable = HasRemoveMethod(filters);
        foreach (object filter in items)
        {
            if (filter == null || HasReference(seenFilters, filter)) continue;
            if (DotNetContainerSupport.Disabled(filter)) continue;
            seenFilters.Add(filter);
            bool canDisable = DotNetContainerSupport.HasWritableEnabled(filter);
            bool bakedInDescriptors = HasReference(descriptorCachedFilters, filter);
            bool canRemoveOnly = mutable && !bakedInDescriptors;
            string effectiveMode = canDisable ? "disable" : canRemoveOnly ? "remove" : "readonly";
            object effectiveSource = (canDisable || canRemoveOnly)
                ? (mutable ? (object)new DotNetContainerCollectionReference(filters, filter) : filter)
                : null;
            DotNetContainerCandidate existing = FindCandidateBySource(candidates, filter);
            if (existing != null)
            {
                existing.Source = effectiveSource;
                existing.Entry["removal_mode"] = effectiveMode;
                continue;
            }
            Type filterType = filter.GetType();
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "mvc_filter",
                applicationPath,
                "filter",
                filterType.Name,
                filterType.FullName ?? filterType.Name,
                filterType.Assembly,
                true,
                true,
                order++,
                "",
                "",
                new List<object>(),
                effectiveMode,
                false);
            candidates.Add(DotNetContainerSupport.Candidate(entry, effectiveSource, null));
        }
    }

    private static object CoreGlobalFilters(object services)
    {
        if (services == null) return null;
        Type mvcOptionsType = DotNetContainerSupport.ResolveType("Microsoft.AspNetCore.Mvc.MvcOptions");
        Type optionsType = DotNetContainerSupport.ResolveType("Microsoft.Extensions.Options.IOptions`1");
        if (mvcOptionsType == null || optionsType == null) return null;
        try
        {
            Type closedOptions = optionsType.MakeGenericType(new Type[] { mvcOptionsType });
            object options = DotNetContainerSupport.ResolveService(services, closedOptions);
            object mvcOptions = DotNetContainerSupport.GetMember(options, "Value");
            return DotNetContainerSupport.GetMember(mvcOptions, "Filters");
        }
        catch { return null; }
    }

    private static void AddCoreDescriptor(
        List<DotNetContainerCandidate> candidates,
        object descriptor,
        string applicationPath,
        Dictionary<string, bool> seenControllers,
        List<object> seenFilters,
        ref int order)
    {
        Type controllerType = DescriptorControllerType(descriptor);
        if (controllerType == null) return;
        string className = controllerType.FullName ?? controllerType.Name;
        string route = DescriptorRoute(descriptor);
        if (!seenControllers.ContainsKey(className))
        {
            seenControllers[className] = true;
            Dictionary<string, object> controller = DotNetContainerSupport.MakeComponent(
                "mvc_controller",
                applicationPath,
                "controller",
                controllerType.Name,
                className,
                controllerType.Assembly,
                true,
                true,
                order++,
                route,
                route,
                DescriptorMethods(descriptor),
                "readonly",
                false);
            candidates.Add(DotNetContainerSupport.Candidate(controller, null, null));
        }
        string actionName = DotNetContainerSupport.MemberString(descriptor, "ActionName");
        if (actionName.Length == 0) actionName = DescriptorActionMethodName(descriptor);
        string actionClass = className + "." + actionName;
        Dictionary<string, object> action = DotNetContainerSupport.MakeComponent(
            "mvc_action",
            applicationPath,
            "controller",
            actionName,
            actionClass,
            controllerType.Assembly,
            true,
            true,
            order++,
            route,
            route,
            DescriptorMethods(descriptor),
            "readonly",
            false);
        action["class_name"] = className;
        candidates.Add(DotNetContainerSupport.Candidate(action, null, null));
        AddDescriptorFilters(candidates, descriptor, applicationPath, seenFilters, ref order);
    }

    private static Type DescriptorControllerType(object descriptor)
    {
        object typeInfo = DotNetContainerSupport.GetMember(descriptor, "ControllerTypeInfo");
        Type type = typeInfo as Type;
        if (type != null) return type;
        object methodInfo = DotNetContainerSupport.GetMember(descriptor, "MethodInfo");
        MethodInfo method = methodInfo as MethodInfo;
        if (method != null) return method.DeclaringType;
        return null;
    }

    private static string DescriptorActionMethodName(object descriptor)
    {
        object methodInfo = DotNetContainerSupport.GetMember(descriptor, "MethodInfo");
        MethodInfo method = methodInfo as MethodInfo;
        return method == null ? "" : method.Name;
    }

    private static string DescriptorRoute(object descriptor)
    {
        object routeInfo = DotNetContainerSupport.GetMember(descriptor, "AttributeRouteInfo");
        string template = DotNetContainerSupport.MemberString(routeInfo, "Template");
        if (template.Length > 0) return template;
        object routeValues = DotNetContainerSupport.GetMember(descriptor, "RouteValues");
        IDictionary values = routeValues as IDictionary;
        if (values != null && values.Contains("route"))
        {
            object value = values["route"];
            return value == null ? "" : Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
        }
        return "";
    }

    private static List<object> DescriptorMethods(object descriptor)
    {
        return DotNetContainerSupport.ExtractHttpMethodsFromMetadata(
            DotNetContainerSupport.GetMember(descriptor, "EndpointMetadata") as IEnumerable);
    }

    private static void AddDescriptorFilters(
        List<DotNetContainerCandidate> candidates,
        object descriptor,
        string applicationPath,
        List<object> seenFilters,
        ref int order)
    {
        IEnumerable filterDescriptors = DotNetContainerSupport.GetMember(descriptor, "FilterDescriptors") as IEnumerable;
        if (filterDescriptors == null) return;
        foreach (object descriptorEntry in filterDescriptors)
        {
            object filter = DotNetContainerSupport.GetMember(descriptorEntry, "Filter");
            if (filter == null || HasReference(seenFilters, filter)) continue;
            if (DotNetContainerSupport.Disabled(filter)) continue;
            seenFilters.Add(filter);
            bool canDisable = DotNetContainerSupport.HasWritableEnabled(filter);
            DotNetContainerCandidate existing = FindCandidateBySource(candidates, filter);
            if (existing != null)
            {
                existing.Source = canDisable ? filter : null;
                existing.Entry["removal_mode"] = canDisable ? "disable" : "readonly";
                continue;
            }
            Type filterType = filter.GetType();
            Dictionary<string, object> entry = DotNetContainerSupport.MakeComponent(
                "mvc_filter",
                applicationPath,
                "filter",
                filterType.Name,
                filterType.FullName ?? filterType.Name,
                filterType.Assembly,
                true,
                true,
                order++,
                "",
                "",
                new List<object>(),
                canDisable ? "disable" : "readonly",
                false);
            candidates.Add(DotNetContainerSupport.Candidate(entry, canDisable ? filter : null, null));
        }
    }

    private static bool HasRemoveMethod(object collection)
    {
        if (collection == null) return false;
        Type type = collection.GetType();
        if (collection is IList) return true;
        MethodInfo[] methods = type.GetMethods(BindingFlags.Instance | BindingFlags.Public);
        for (int i = 0; i < methods.Length; i++)
            if (methods[i].Name == "Remove" && methods[i].GetParameters().Length == 1) return true;
        return false;
    }

    private static DotNetContainerCandidate FindCandidateBySource(
        List<DotNetContainerCandidate> candidates,
        object source)
    {
        for (int i = 0; i < candidates.Count; i++)
            if (candidates[i].Source != null && object.ReferenceEquals(candidates[i].Source, source))
                return candidates[i];
        return null;
    }

    private static bool HasReference(List<object> values, object target)
    {
        for (int i = 0; i < values.Count; i++)
            if (object.ReferenceEquals(values[i], target)) return true;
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
        string removalMode = DotNetContainerSupport.ComponentString(target.Entry, "removal_mode");
        DotNetContainerCollectionReference reference = target.Source as DotNetContainerCollectionReference;
        object component = target.Registration != null
            ? target.Registration.Component
            : reference != null ? reference.Item : target.Source;
        bool removed = false;
        if (string.Equals(removalMode, "remove", StringComparison.OrdinalIgnoreCase))
        {
            removed = reference != null
                && DotNetContainerSupport.RemoveFromCollection(reference.Collection, reference.Item);
            if (removed && DotNetContainerSupport.HasWritableEnabled(component))
                DotNetContainerSupport.DisableComponent(hostHook, component);
        }
        else if (string.Equals(removalMode, "disable", StringComparison.OrdinalIgnoreCase))
        {
            if (reference != null)
                DotNetContainerSupport.RemoveFromCollection(reference.Collection, reference.Item);
            removed = DotNetContainerSupport.DisableComponent(hostHook, component);
        }
        if (removed && target.Registration != null)
        {
            DotNetContainerSupport.RemoveRegistration(hostHook, target.Registration.Component);
        }
        if (!removed)
        {
            DotNetContainerSupport.ErrorResponse(
                output,
                "immutable_component",
                "The MVC component is fixed in its current runtime collection and cannot be changed",
                DotNetContainerSupport.RollbackGuide(
                    DotNetContainerSupport.ComponentString(target.Entry, "type")));
            return;
        }
        List<DotNetContainerCandidate> after = ListCandidates(hostHook, applicationPath);
        DotNetContainerRuntime.CompleteSnapshot(output, containerType, hostHook, after, true);
    }
}
