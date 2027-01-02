using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Reflection;
using System.Text;

internal sealed class DotNetContainerRegistration
{
    internal object Component;
    internal bool ActiveEndpoint;
    internal string SiteBaseID;
}

internal sealed class DotNetContainerCandidate
{
    internal Dictionary<string, object> Entry;
    internal object Source;
    internal DotNetContainerRegistration Registration;
}

internal sealed class DotNetContainerCollectionReference
{
    internal object Collection;
    internal object Item;

    internal DotNetContainerCollectionReference(object collection, object item)
    {
        Collection = collection;
        Item = item;
    }
}

internal static class DotNetContainerSupport
{
    internal static DotNetContainerCandidate Candidate(
        Dictionary<string, object> entry,
        object source,
        DotNetContainerRegistration registration)
    {
        DotNetContainerCandidate candidate = new DotNetContainerCandidate();
        candidate.Entry = entry;
        candidate.Source = source;
        candidate.Registration = registration;
        return candidate;
    }

    internal static string Arg(IDictionary args, params string[] keys)
    {
        if (args == null) return "";
        for (int k = 0; k < keys.Length; k++)
        {
            if (!args.Contains(keys[k])) continue;
            object value = args[keys[k]];
            if (value == null) return "";
            byte[] bytes = value as byte[];
            if (bytes != null) return Encoding.UTF8.GetString(bytes);
            return Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
        }
        return "";
    }

    internal static bool BoolArg(IDictionary args, params string[] keys)
    {
        string value = Arg(args, keys).Trim();
        return string.Equals(value, "1", StringComparison.Ordinal)
            || string.Equals(value, "true", StringComparison.OrdinalIgnoreCase)
            || string.Equals(value, "yes", StringComparison.OrdinalIgnoreCase);
    }

    internal static bool InvokeHook(object hostHook, object[] invocation)
    {
        if (hostHook == null) return false;
        try { return hostHook.Equals(invocation); }
        catch { return false; }
    }

    internal static string HostKind(object hostHook, out string siteBaseId)
    {
        siteBaseId = "";
        object[] output = new object[2];
        if (!InvokeHook(hostHook, new object[] { "container_host_kind", output })) return "";
        string kind = output[0] as string ?? "";
        siteBaseId = output[1] as string ?? "";
        return NormalizeToken(kind);
    }

    internal static bool IsSiteBaseId(string value)
    {
        string text = (value ?? "").Trim();
        if (text.Length != 24) return false;
        for (int i = 0; i < text.Length; i++)
        {
            char c = text[i];
            bool hex = (c >= '0' && c <= '9')
                || (c >= 'a' && c <= 'f')
                || (c >= 'A' && c <= 'F');
            if (!hex) return false;
        }
        return true;
    }

    internal static object HostContext(object hostHook, out object services)
    {
        services = null;
        object[] output = new object[2];
        if (!InvokeHook(hostHook, new object[] { "container_context", output })) return null;
        services = output[1];
        return output[0];
    }

    internal static object HostEndpointSources(object hostHook)
    {
        object[] output = new object[1];
        if (!InvokeHook(hostHook, new object[] { "container_endpoint_sources", output })) return null;
        return output[0];
    }

    internal static List<DotNetContainerRegistration> HostRegistrations(object hostHook)
    {
        List<DotNetContainerRegistration> result = new List<DotNetContainerRegistration>();
        object[] output = new object[1];
        if (!InvokeHook(hostHook, new object[] { "container_registrations", output })) return result;
        IEnumerable items = output[0] as IEnumerable;
        if (items == null) return result;
        foreach (object item in items)
        {
            if (item == null) continue;
            DotNetContainerRegistration registration = new DotNetContainerRegistration();
            registration.Component = GetMember(item, "Component");
            registration.SiteBaseID = MemberString(item, "SiteBaseID", "SiteBaseId", "SiteID", "SiteId");
            object active = GetMember(item, "ActiveEndpoint");
            registration.ActiveEndpoint = active is bool && (bool)active;
            if (registration.Component != null) result.Add(registration);
        }
        return result;
    }

    internal static bool EnableRegistration(object hostHook, object component, bool enabled)
    {
        return InvokeHook(hostHook, new object[] { "container_enable", component, enabled });
    }

    internal static bool HasWritableEnabled(object component)
    {
        if (component == null) return false;
        PropertyInfo property = component.GetType().GetProperty(
            "Enabled",
            BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        return property != null && property.CanWrite && property.PropertyType == typeof(bool);
    }

    internal static bool SetEnabledProperty(object component, bool enabled)
    {
        if (component == null) return false;
        PropertyInfo property = component.GetType().GetProperty(
            "Enabled",
            BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        if (property == null || !property.CanWrite || property.PropertyType != typeof(bool)) return false;
        try
        {
            property.SetValue(component, enabled, null);
            return true;
        }
        catch { return false; }
    }

    internal static bool DisableComponent(object hostHook, object component)
    {
        if (!HasWritableEnabled(component)) return false;
        if (EnableRegistration(hostHook, component, false)) return true;
        return SetEnabledProperty(component, false);
    }

    internal static List<object> ExtractHttpMethodsFromMetadata(IEnumerable metadata)
    {
        List<object> methods = new List<object>();
        if (metadata == null) return methods;
        foreach (object item in metadata)
        {
            if (item == null) continue;
            string typeName = item.GetType().FullName ?? "";
            if (!string.Equals(typeName, "Microsoft.AspNetCore.Routing.HttpMethodMetadata", StringComparison.Ordinal))
                continue;
            IEnumerable values = GetMember(item, "HttpMethods") as IEnumerable;
            if (values == null) continue;
            foreach (object value in values)
            {
                if (value == null) continue;
                string text = Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
                if (text.Length > 0 && !ContainsString(methods, text)) methods.Add(text);
            }
        }
        return methods;
    }

    internal static object ResolveService(object services, Type serviceType)
    {
        if (services == null || serviceType == null) return null;
        try
        {
            MethodInfo method = services.GetType().GetMethod(
                "GetService",
                BindingFlags.Instance | BindingFlags.Public,
                null,
                new Type[] { typeof(Type) },
                null);
            if (method != null) return method.Invoke(services, new object[] { serviceType });
        }
        catch { }
        return null;
    }

    internal static string NormalizeRouteLocator(string value)
    {
        string text = (value ?? "").Trim();
        while (text.StartsWith("/", StringComparison.Ordinal)) text = text.Substring(1);
        return text;
    }

    internal static bool Disabled(object component)
    {
        if (!HasWritableEnabled(component)) return false;
        object value = GetMember(component, "Enabled");
        return value is bool && !(bool)value;
    }

    internal static bool RemoveRegistration(object hostHook, object component)
    {
        return InvokeHook(hostHook, new object[] { "container_remove_registration", component });
    }

    internal static object GetMember(object target, string name)
    {
        if (target == null) return null;
        Type type = target.GetType();
        PropertyInfo property = type.GetProperty(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.IgnoreCase);
        if (property != null && property.GetIndexParameters().Length == 0)
        {
            try { return property.GetValue(target, null); }
            catch { }
        }
        Type[] interfaces = type.GetInterfaces();
        for (int i = 0; i < interfaces.Length; i++)
        {
            PropertyInfo interfaceProperty = interfaces[i].GetProperty(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.IgnoreCase);
            if (interfaceProperty == null || interfaceProperty.GetIndexParameters().Length != 0) continue;
            try { return interfaceProperty.GetValue(target, null); }
            catch { }
        }
        FieldInfo field = type.GetField(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic | BindingFlags.IgnoreCase);
        if (field != null)
        {
            try { return field.GetValue(target); }
            catch { }
        }
        return null;
    }

    internal static string MemberString(object target, params string[] names)
    {
        for (int i = 0; i < names.Length; i++)
        {
            object value = GetMember(target, names[i]);
            if (value == null) continue;
            string text = Convert.ToString(value, CultureInfo.InvariantCulture);
            if (!string.IsNullOrEmpty(text)) return text;
        }
        return "";
    }

    internal static bool MemberBool(object target, params string[] names)
    {
        for (int i = 0; i < names.Length; i++)
        {
            object value = GetMember(target, names[i]);
            if (value is bool) return (bool)value;
            if (value == null) continue;
            string text = Convert.ToString(value, CultureInfo.InvariantCulture) ?? "";
            if (string.Equals(text, "true", StringComparison.OrdinalIgnoreCase)
                || string.Equals(text, "1", StringComparison.OrdinalIgnoreCase)
                || string.Equals(text, "yes", StringComparison.OrdinalIgnoreCase)) return true;
            if (string.Equals(text, "false", StringComparison.OrdinalIgnoreCase)
                || string.Equals(text, "0", StringComparison.OrdinalIgnoreCase)
                || string.Equals(text, "no", StringComparison.OrdinalIgnoreCase)) return false;
        }
        return false;
    }

    internal static List<object> MemberStringList(object target, params string[] names)
    {
        List<object> result = new List<object>();
        for (int i = 0; i < names.Length; i++)
        {
            object value = GetMember(target, names[i]);
            IEnumerable items = value as IEnumerable;
            if (items == null || value is string || value is byte[]) continue;
            foreach (object item in items)
            {
                if (item == null) continue;
                string text = Convert.ToString(item, CultureInfo.InvariantCulture) ?? "";
                if (text.Length > 0 && !ContainsString(result, text)) result.Add(text);
            }
            if (result.Count > 0) return result;
        }
        return result;
    }

    internal static bool ContainsString(List<object> values, string target)
    {
        for (int i = 0; i < values.Count; i++)
            if (string.Equals(Convert.ToString(values[i], CultureInfo.InvariantCulture), target, StringComparison.OrdinalIgnoreCase)) return true;
        return false;
    }

    internal static Dictionary<string, object> MakeContext(string applicationPath, string framework)
    {
        Dictionary<string, object> context = new Dictionary<string, object>();
        context["application_path"] = NormalizePath(applicationPath);
        context["state"] = "running";
        context["framework"] = framework ?? "";
        context["version"] = Environment.Version.ToString();
        context["app_domain"] = AppDomain.CurrentDomain.FriendlyName ?? "";
        return context;
    }

    internal static Dictionary<string, object> MakeComponent(
        string type,
        string applicationPath,
        string scope,
        string name,
        string className,
        Assembly assembly,
        bool declared,
        bool runtimeRegistered,
        int order,
        string urlPattern,
        string routePattern,
        List<object> methods,
        string removalMode,
        bool activeEndpoint)
    {
        Dictionary<string, object> component = new Dictionary<string, object>();
        string assemblyName;
        string assemblyPath;
        bool onDisk;
        bool dynamic;
        ResolveAssemblyMetadata(assembly, out assemblyName, out assemblyPath, out onDisk, out dynamic);
        component["id"] = type + ":" + scope + ":" + NormalizePath(applicationPath) + ":" + name + ":" + className + ":" + routePattern + ":" + order.ToString(CultureInfo.InvariantCulture);
        component["type"] = NormalizeToken(type);
        component["application_path"] = NormalizePath(applicationPath);
        component["scope"] = string.IsNullOrEmpty(scope) ? "application" : NormalizeToken(scope);
        component["name"] = name ?? "";
        component["class_name"] = className ?? "";
        component["assembly_name"] = assemblyName;
        component["assembly_path"] = assemblyPath;
        component["assembly_on_disk"] = onDisk;
        component["declared"] = declared;
        component["runtime_registered"] = runtimeRegistered;
        component["is_dynamic"] = dynamic;
        component["order"] = order;
        component["url_pattern"] = urlPattern ?? "";
        component["route_pattern"] = routePattern ?? "";
        component["http_methods"] = methods ?? new List<object>();
        component["removal_mode"] = string.IsNullOrEmpty(removalMode) ? "readonly" : NormalizeToken(removalMode);
        component["active_endpoint"] = activeEndpoint;
        return component;
    }

    internal static void ResolveAssemblyMetadata(
        Assembly assembly,
        out string assemblyName,
        out string assemblyPath,
        out bool onDisk,
        out bool isDynamic)
    {
        assemblyName = "";
        assemblyPath = "";
        onDisk = false;
        isDynamic = false;
        if (assembly == null) return;
        try { assemblyName = assembly.GetName().Name ?? ""; }
        catch { assemblyName = ""; }
        bool runtimeDynamic = IsDynamicAssembly(assembly);
        assemblyPath = SafeAssemblyLocation(assembly);
        if (!runtimeDynamic && string.IsNullOrEmpty(assemblyPath) && IsBundledSingleFileAssembly(assembly))
        {
            assemblyPath = ResolveSingleFileHostPath();
            try
            {
                onDisk = !string.IsNullOrEmpty(assemblyPath)
                    && (File.Exists(assemblyPath) || Directory.Exists(assemblyPath));
            }
            catch { onDisk = false; }
            isDynamic = !onDisk && !IsFrameworkAssembly(assemblyName);
            return;
        }
        try { onDisk = !string.IsNullOrEmpty(assemblyPath) && File.Exists(assemblyPath); }
        catch { onDisk = false; }
        isDynamic = runtimeDynamic || (!onDisk && !IsFrameworkAssembly(assemblyName));
    }

    internal static void ApplyAssemblyMetadata(Dictionary<string, object> component, Assembly assembly)
    {
        if (component == null || assembly == null) return;
        string assemblyName;
        string assemblyPath;
        bool onDisk;
        bool isDynamic;
        ResolveAssemblyMetadata(assembly, out assemblyName, out assemblyPath, out onDisk, out isDynamic);
        component["assembly_name"] = assemblyName;
        component["assembly_path"] = assemblyPath;
        component["assembly_on_disk"] = onDisk;
        component["is_dynamic"] = isDynamic;
    }

    internal static string SafeAssemblyLocation(Assembly assembly)
    {
        if (assembly == null || IsDynamicAssembly(assembly)) return "";
        try { return assembly.Location ?? ""; }
        catch { return ""; }
    }

    internal static bool IsBundledSingleFileAssembly(Assembly assembly)
    {
        if (assembly == null || IsDynamicAssembly(assembly)) return false;
        if (!IsSingleFileHost()) return false;
        if (IsInCustomOrCollectibleLoadContext(assembly)) return false;
        return true;
    }

    internal static bool IsSingleFileHost()
    {
        Assembly entry = null;
        try { entry = Assembly.GetEntryAssembly(); }
        catch { entry = null; }
        if (entry == null || IsDynamicAssembly(entry)) return false;
        if (!string.IsNullOrEmpty(SafeAssemblyLocation(entry))) return false;
        if (!string.IsNullOrEmpty(SafeAssemblyLocation(typeof(object).Assembly))) return false;
        return true;
    }

    internal static bool IsInCustomOrCollectibleLoadContext(Assembly assembly)
    {
        if (assembly == null) return false;
        Type alcType = ResolveType("System.Runtime.Loader.AssemblyLoadContext");
        if (alcType == null) return false;
        object alc = InvokeStatic(alcType, "GetLoadContext", assembly);
        if (alc == null) return false;
        if (MemberBool(alc, "IsCollectible")) return true;
        object defaultAlc = GetStaticMember(alcType, "Default");
        if (defaultAlc != null && !object.ReferenceEquals(alc, defaultAlc)) return true;
        return false;
    }

    internal static string ResolveSingleFileHostPath()
    {
        try
        {
            Process current = Process.GetCurrentProcess();
            if (current != null && current.MainModule != null)
            {
                string moduleFile = current.MainModule.FileName ?? "";
                if (!string.IsNullOrEmpty(moduleFile)) return moduleFile;
            }
        }
        catch { }
        Type appContextType = ResolveType("System.AppContext");
        string baseDir = GetStaticMember(appContextType, "BaseDirectory") as string ?? "";
        if (!string.IsNullOrEmpty(baseDir)) return baseDir;
        try { return AppDomain.CurrentDomain.BaseDirectory ?? ""; }
        catch { return ""; }
    }

    internal static bool IsDynamicAssembly(Assembly assembly)
    {
        if (assembly == null) return true;
        try
        {
            PropertyInfo property = typeof(Assembly).GetProperty("IsDynamic", BindingFlags.Instance | BindingFlags.Public);
            if (property != null) return property.GetValue(assembly, null) is bool && (bool)property.GetValue(assembly, null);
            string typeName = assembly.GetType().FullName ?? "";
            return typeName.IndexOf("AssemblyBuilder", StringComparison.OrdinalIgnoreCase) >= 0;
        }
        catch { return false; }
    }

    internal static bool IsFrameworkAssembly(string assemblyName)
    {
        string name = assemblyName ?? "";
        return name == "mscorlib"
            || name == "System"
            || name.StartsWith("System.", StringComparison.OrdinalIgnoreCase)
            || name == "Microsoft.CSharp"
            || name.StartsWith("Microsoft.AspNetCore.", StringComparison.OrdinalIgnoreCase)
            || name.StartsWith("Microsoft.Extensions.", StringComparison.OrdinalIgnoreCase);
    }

    internal static Dictionary<string, object> MakeSnapshot(
        string containerType,
        string serverInfo,
        List<object> contexts,
        List<object> components,
        bool removed)
    {
        Dictionary<string, object> snapshot = new Dictionary<string, object>();
        snapshot["container_type"] = NormalizeToken(containerType);
        snapshot["server_info"] = serverInfo ?? "";
        snapshot["removed"] = removed;
        snapshot["contexts"] = contexts ?? new List<object>();
        snapshot["components"] = components ?? new List<object>();
        return snapshot;
    }

    internal static Dictionary<string, object> MakeRegistrationComponent(
        object component,
        DotNetContainerRegistration registration,
        string fallbackType,
        string fallbackScope,
        string applicationPath,
        int order,
        string moduleName)
    {
        Type type = component.GetType();
        string name = MemberString(component, "DisplayName", "Name");
        if (string.IsNullOrEmpty(name)) name = type.Name;
        string className = MemberString(component, "ClassName");
        if (string.IsNullOrEmpty(className)) className = type.FullName ?? type.Name;
        string removal = MemberString(component, "RemovalMode");
        string kind = fallbackType;
        if (string.IsNullOrEmpty(kind))
        {
            string interfaceNames = InterfaceList(type);
            if (InheritsFromType(type, "VirtualPathProvider")) kind = "virtual_path_provider";
            else if (interfaceNames.IndexOf("IHttpModule", StringComparison.OrdinalIgnoreCase) >= 0) kind = "http_module";
            else if (interfaceNames.IndexOf("IHttpHandlerFactory", StringComparison.OrdinalIgnoreCase) >= 0) kind = "http_handler_factory";
            else if (interfaceNames.IndexOf("IHttpHandler", StringComparison.OrdinalIgnoreCase) >= 0) kind = "http_handler";
            else if (interfaceNames.IndexOf("IAsyncActionFilter", StringComparison.OrdinalIgnoreCase) >= 0
                || interfaceNames.IndexOf("IActionFilter", StringComparison.OrdinalIgnoreCase) >= 0) kind = "mvc_filter";
            else if (interfaceNames.IndexOf("IStartupFilter", StringComparison.OrdinalIgnoreCase) >= 0) kind = "startup_filter";
            else if (type.Name.IndexOf("Endpoint", StringComparison.OrdinalIgnoreCase) >= 0) kind = "endpoint";
            else kind = "middleware";
        }
        if (string.IsNullOrEmpty(removal))
        {
            removal = HasWritableEnabled(component) ? "disable" : "readonly";
        }
        return MakeComponent(
            kind,
            applicationPath,
            string.IsNullOrEmpty(fallbackScope) ? DefaultScope(kind) : fallbackScope,
            name,
            className,
            type.Assembly,
            false,
            true,
            order,
            MemberString(component, "URLPattern", "RoutePattern"),
            MemberString(component, "RoutePattern", "URLPattern"),
            MemberStringList(component, "HTTPMethods"),
            removal,
            registration != null && registration.ActiveEndpoint);
    }

    internal static bool InheritsFromType(Type type, string shortOrFullName)
    {
        for (Type current = type; current != null; current = current.BaseType)
        {
            if (string.Equals(current.Name, shortOrFullName, StringComparison.OrdinalIgnoreCase)
                || string.Equals(current.FullName, shortOrFullName, StringComparison.OrdinalIgnoreCase))
                return true;
        }
        return false;
    }

    internal static string InterfaceList(Type type)
    {
        StringBuilder builder = new StringBuilder();
        Type[] interfaces = type.GetInterfaces();
        for (int i = 0; i < interfaces.Length; i++)
        {
            if (builder.Length > 0) builder.Append('|');
            builder.Append(interfaces[i].Name);
        }
        return builder.ToString();
    }

    internal static string DefaultScope(string type)
    {
        if (type == "http_module") return "module";
        if (type == "http_handler" || type == "http_handler_factory") return "handler";
        if (type == "mvc_route") return "route";
        if (type == "mvc_controller" || type == "mvc_action") return "controller";
        if (type == "mvc_filter") return "filter";
        if (type == "virtual_path_provider") return "provider";
        if (type == "middleware") return "middleware";
        if (type == "endpoint") return "endpoint";
        if (type == "startup_filter") return "startup";
        return "application";
    }

    internal static bool MatchesComponent(Dictionary<string, object> component, IDictionary args)
    {
        string wantType = NormalizeToken(Arg(args, "t", "type"));
        if (!string.IsNullOrEmpty(wantType) && !string.Equals(wantType, Convert.ToString(component["type"], CultureInfo.InvariantCulture), StringComparison.OrdinalIgnoreCase)) return false;
        string wantPath = NormalizePath(Arg(args, "ap", "application_path", "c"));
        if (!string.IsNullOrEmpty(wantPath) && !string.Equals(wantPath, Convert.ToString(component["application_path"], CultureInfo.InvariantCulture), StringComparison.OrdinalIgnoreCase)) return false;
        string wantScope = NormalizeToken(Arg(args, "sc", "scope"));
        if (!string.IsNullOrEmpty(wantScope) && !string.Equals(wantScope, Convert.ToString(component["scope"], CultureInfo.InvariantCulture), StringComparison.OrdinalIgnoreCase)) return false;
        string wantName = Arg(args, "n", "name").Trim();
        string wantClass = Arg(args, "cls", "class_name").Trim();
        string wantUrl = Arg(args, "up", "url_pattern").Trim();
        string wantRoute = Arg(args, "rp", "route_pattern").Trim();
        bool any = false;
        if (!string.IsNullOrEmpty(wantName))
        {
            any = true;
            string actual = Convert.ToString(component["name"], CultureInfo.InvariantCulture) ?? "";
            string className = Convert.ToString(component["class_name"], CultureInfo.InvariantCulture) ?? "";
            if (!string.Equals(actual, wantName, StringComparison.OrdinalIgnoreCase)
                && !string.Equals(className, wantName, StringComparison.OrdinalIgnoreCase)
                && className.IndexOf(wantName, StringComparison.OrdinalIgnoreCase) < 0) return false;
        }
        if (!string.IsNullOrEmpty(wantClass))
        {
            any = true;
            string actual = Convert.ToString(component["class_name"], CultureInfo.InvariantCulture) ?? "";
            if (!string.Equals(actual, wantClass, StringComparison.OrdinalIgnoreCase)
                && actual.IndexOf(wantClass, StringComparison.OrdinalIgnoreCase) < 0) return false;
        }
        if (!string.IsNullOrEmpty(wantUrl))
        {
            any = true;
            string actual = Convert.ToString(component["url_pattern"], CultureInfo.InvariantCulture) ?? "";
            if (!string.Equals(actual, wantUrl, StringComparison.OrdinalIgnoreCase)) return false;
        }
        if (!string.IsNullOrEmpty(wantRoute))
        {
            any = true;
            string actual = Convert.ToString(component["route_pattern"], CultureInfo.InvariantCulture) ?? "";
            if (!string.Equals(NormalizeRouteLocator(actual), NormalizeRouteLocator(wantRoute), StringComparison.OrdinalIgnoreCase)) return false;
        }
        return any || !string.IsNullOrEmpty(wantType);
    }

    internal static List<object> Enumerate(object value)
    {
        List<object> result = new List<object>();
        if (value == null) return result;
        string text = value as string;
        if (text != null) return result;
        Type type = value.GetType();
        if (type == typeof(byte[])) return result;
        IEnumerable items = value as IEnumerable;
        if (items == null) return result;
        try
        {
            foreach (object item in items) result.Add(item);
        }
        catch { }
        return result;
    }

    internal static object[] InvokeHookResult(object hostHook, object[] invocation, int outputCount)
    {
        object[] output = new object[outputCount];
        invocation[invocation.Length - 1] = output;
        if (!InvokeHook(hostHook, invocation)) return null;
        return output;
    }

    internal static bool HasTypeMember(object target, string fullName)
    {
        if (target == null || string.IsNullOrEmpty(fullName)) return false;
        Type type = target as Type;
        if (type != null) return string.Equals(type.FullName, fullName, StringComparison.Ordinal);
        Type targetType = target.GetType();
        return string.Equals(targetType.FullName, fullName, StringComparison.Ordinal)
            || targetType.GetInterfaces().Length > 0 && InterfaceList(targetType).IndexOf(fullName, StringComparison.OrdinalIgnoreCase) >= 0;
    }

    internal static bool HasMethod(object target, string name)
    {
        if (target == null) return false;
        return target.GetType().GetMethod(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic) != null;
    }

    internal static bool IsRegisteredComponent(List<DotNetContainerRegistration> registrations, object component)
    {
        if (registrations == null || component == null) return false;
        for (int i = 0; i < registrations.Count; i++)
        {
            if (object.ReferenceEquals(registrations[i].Component, component)) return true;
        }
        return false;
    }

    internal static bool IsEndpointDataSource(object value)
    {
        if (value == null) return false;
        Type type = value as Type;
        if (type == null) type = value.GetType();
        for (Type current = type; current != null; current = current.BaseType)
        {
            if (string.Equals(current.FullName, "Microsoft.AspNetCore.Routing.EndpointDataSource", StringComparison.Ordinal)) return true;
        }
        return InterfaceList(type).IndexOf("EndpointDataSource", StringComparison.OrdinalIgnoreCase) >= 0;
    }

    internal static string TypeList(object value)
    {
        if (value == null) return "";
        Type type = value as Type;
        if (type == null) type = value.GetType();
        return type.FullName ?? type.Name;
    }

    internal static DotNetContainerRegistration FindRegistration(List<DotNetContainerRegistration> registrations, object component)
    {
        if (registrations == null || component == null) return null;
        for (int i = 0; i < registrations.Count; i++)
        {
            if (object.ReferenceEquals(registrations[i].Component, component)) return registrations[i];
        }
        return null;
    }

    internal static bool ComponentIsProtected(Dictionary<string, object> component)
    {
        if (component == null) return false;
        string className = Convert.ToString(component["class_name"], CultureInfo.InvariantCulture) ?? "";
        string assembly = Convert.ToString(component["assembly_name"], CultureInfo.InvariantCulture) ?? "";
        return IsFrameworkAssembly(assembly)
            || string.Equals(assembly, "System.Web", StringComparison.OrdinalIgnoreCase)
            || assembly.StartsWith("Microsoft.AspNetCore", StringComparison.OrdinalIgnoreCase)
            || className.StartsWith("System.Web.", StringComparison.OrdinalIgnoreCase)
            || className.StartsWith("Microsoft.AspNetCore.", StringComparison.OrdinalIgnoreCase)
            || className.StartsWith("Microsoft.Extensions.", StringComparison.OrdinalIgnoreCase);
    }

    internal static string ComponentString(Dictionary<string, object> component, string key)
    {
        if (component == null || !component.ContainsKey(key) || component[key] == null) return "";
        return Convert.ToString(component[key], CultureInfo.InvariantCulture) ?? "";
    }

    internal static bool ComponentBool(Dictionary<string, object> component, string key)
    {
        if (component == null || !component.ContainsKey(key)) return false;
        object value = component[key];
        return value is bool && (bool)value;
    }

    internal static string FirstNonEmpty(params string[] values)
    {
        for (int i = 0; i < values.Length; i++)
            if (!string.IsNullOrEmpty(values[i])) return values[i];
        return "";
    }

    internal static bool RemoveFromCollection(object collection, object target)
    {
        if (collection == null || target == null) return false;
        IList list = collection as IList;
        if (list != null)
        {
            try
            {
                if (!list.Contains(target)) return false;
                list.Remove(target);
                return true;
            }
            catch { }
        }
        Type type = collection.GetType();
        MethodInfo[] methods = type.GetMethods(BindingFlags.Instance | BindingFlags.Public);
        for (int i = 0; i < methods.Length; i++)
        {
            MethodInfo method = methods[i];
            if (method.Name != "Remove") continue;
            ParameterInfo[] parameters = method.GetParameters();
            if (parameters.Length != 1 || !parameters[0].ParameterType.IsInstanceOfType(target)) continue;
            try
            {
                object removed = method.Invoke(collection, new object[] { target });
                return removed == null || !(removed is bool) || (bool)removed;
            }
            catch { }
        }
        Type[] interfaces = type.GetInterfaces();
        for (int i = 0; i < interfaces.Length; i++)
        {
            if (!interfaces[i].IsGenericType) continue;
            if (interfaces[i].GetGenericTypeDefinition() != typeof(ICollection<>)) continue;
            MethodInfo removeMethod = interfaces[i].GetMethod("Remove");
            if (removeMethod == null) continue;
            try
            {
                object removed = removeMethod.Invoke(collection, new object[] { target });
                return removed is bool && (bool)removed;
            }
            catch { }
        }
        return false;
    }

    internal static string NormalizeToken(string value)
    {
        return (value ?? "").Trim().ToLowerInvariant().Replace('-', '_');
    }

    internal static string NormalizePath(string value)
    {
        string path = (value ?? "").Trim();
        if (path.Length == 0) return "/";
        if (path[0] != '/') path = "/" + path;
        while (path.Length > 1 && path[path.Length - 1] == '/') path = path.Substring(0, path.Length - 1);
        return path;
    }

    internal static string ServerInfo(string kind)
    {
        string host = string.IsNullOrEmpty(kind) ? "dotnet" : kind;
        return host + " / CLR " + Environment.Version.ToString() + " / " + Environment.OSVersion.ToString();
    }

    internal static void CompleteResponse(IDictionary output, Dictionary<string, object> snapshot, bool removed)
    {
        string json = Serialize(snapshot);
        output["ok"] = "1";
        output["z"] = "0";
        output["removed"] = removed ? "1" : "0";
        output["ct"] = Convert.ToString(snapshot["container_type"], CultureInfo.InvariantCulture) ?? "";
        output["si"] = Convert.ToString(snapshot["server_info"], CultureInfo.InvariantCulture) ?? "";
        output["d"] = Encoding.UTF8.GetBytes(json);
    }

    internal static void ProbeResponse(IDictionary output, string containerType, List<string> layers)
    {
        Dictionary<string, object> payload = new Dictionary<string, object>();
        payload["container_type"] = NormalizeToken(containerType);
        payload["server_info"] = ServerInfo(containerType);
        payload["probe"] = true;
        payload["layers"] = layers ?? new List<string>();
        payload["contexts"] = new List<object>();
        payload["components"] = new List<object>();
        output["ok"] = "1";
        output["z"] = "0";
        output["probe"] = "1";
        output["ct"] = NormalizeToken(containerType);
        output["si"] = ServerInfo(containerType);
        output["d"] = Encoding.UTF8.GetBytes(Serialize(payload));
    }

    internal static void ErrorResponse(IDictionary output, string code, string message, string rollbackGuide)
    {
        output["ok"] = "0";
        output["error_code"] = code ?? "container_error";
        output["error_message"] = message ?? code ?? "container_error";
        if (!string.IsNullOrEmpty(rollbackGuide)) output["rollback_guide"] = rollbackGuide;
    }

    internal static string RollbackGuide(string type)
    {
        return "Remove the temporary runtime registration, verify the component is absent, and restore the previous host registration only after confirming request handling remains healthy. Runtime container operations never edit web.config, applicationHost.config, or project files.";
    }

    internal static string Serialize(object value)
    {
        StringBuilder builder = new StringBuilder(512);
        WriteJson(builder, value);
        return builder.ToString();
    }

    private static void WriteJson(StringBuilder builder, object value)
    {
        if (value == null)
        {
            builder.Append("null");
            return;
        }
        string text = value as string;
        if (text != null)
        {
            WriteString(builder, text);
            return;
        }
        if (value is bool)
        {
            builder.Append((bool)value ? "true" : "false");
            return;
        }
        if (value is byte[])
        {
            WriteString(builder, Encoding.UTF8.GetString((byte[])value));
            return;
        }
        IDictionary dictionary = value as IDictionary;
        if (dictionary != null)
        {
            builder.Append('{');
            bool first = true;
            foreach (DictionaryEntry entry in dictionary)
            {
                if (!first) builder.Append(',');
                first = false;
                WriteString(builder, Convert.ToString(entry.Key, CultureInfo.InvariantCulture) ?? "");
                builder.Append(':');
                WriteJson(builder, entry.Value);
            }
            builder.Append('}');
            return;
        }
        IEnumerable enumerable = value as IEnumerable;
        if (enumerable != null)
        {
            builder.Append('[');
            bool first = true;
            foreach (object item in enumerable)
            {
                if (!first) builder.Append(',');
                first = false;
                WriteJson(builder, item);
            }
            builder.Append(']');
            return;
        }
        IFormattable formattable = value as IFormattable;
        if (formattable != null && (value is int || value is long || value is double || value is float || value is decimal || value is uint || value is short))
        {
            builder.Append(formattable.ToString(null, CultureInfo.InvariantCulture));
            return;
        }
        WriteString(builder, Convert.ToString(value, CultureInfo.InvariantCulture) ?? "");
    }

    private static void WriteString(StringBuilder builder, string text)
    {
        builder.Append('"');
        for (int i = 0; i < text.Length; i++)
        {
            char c = text[i];
            if (c == '"') builder.Append("\\\"");
            else if (c == '\\') builder.Append("\\\\");
            else if (c == '\n') builder.Append("\\n");
            else if (c == '\r') builder.Append("\\r");
            else if (c == '\t') builder.Append("\\t");
            else if (c < 0x20) builder.Append("\\u").Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
            else builder.Append(c);
        }
        builder.Append('"');
    }

    internal static bool IsTypeLoaded(string fullName)
    {
        Type type = ResolveType(fullName);
        return type != null;
    }

    internal static Type ResolveType(string fullName)
    {
        Type direct = Type.GetType(fullName, false);
        if (direct != null) return direct;
        Assembly[] assemblies = AppDomain.CurrentDomain.GetAssemblies();
        for (int i = 0; i < assemblies.Length; i++)
        {
            try
            {
                Type type = assemblies[i].GetType(fullName, false);
                if (type != null) return type;
            }
            catch { }
        }
        return null;
    }

    internal static object GetStaticMember(Type type, string name)
    {
        if (type == null) return null;
        PropertyInfo property = type.GetProperty(name, BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
        if (property != null)
        {
            try { return property.GetValue(null, null); }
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

    internal static object InvokeStatic(Type type, string name, params object[] args)
    {
        if (type == null) return null;
        MethodInfo[] methods = type.GetMethods(BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic);
        for (int i = 0; i < methods.Length; i++)
        {
            ParameterInfo[] parameters = methods[i].GetParameters();
            if (methods[i].Name != name || parameters.Length != (args == null ? 0 : args.Length)) continue;
            try { return methods[i].Invoke(null, args); }
            catch { }
        }
        return null;
    }

    internal static object InvokeMember(object target, string name, params object[] args)
    {
        if (target == null) return null;
        Type type = target.GetType();
        MethodInfo method = type.GetMethod(name, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic, null, Type.EmptyTypes, null);
        if (method != null && (args == null || args.Length == 0))
        {
            try { return method.Invoke(target, null); }
            catch { }
        }
        if (args != null && args.Length > 0)
        {
            MethodInfo[] methods = type.GetMethods(BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
            for (int i = 0; i < methods.Length; i++)
            {
                ParameterInfo[] parameters = methods[i].GetParameters();
                if (methods[i].Name != name || parameters.Length != args.Length) continue;
                try { return methods[i].Invoke(target, args); }
                catch { }
            }
        }
        return null;
    }
}
