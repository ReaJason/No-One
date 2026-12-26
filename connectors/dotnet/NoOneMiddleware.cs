using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Runtime.CompilerServices;
using System.Runtime.Loader;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;

namespace NoOne.Management
{
    public sealed class NoOneMiddleware : IDisposable
    {
        private const int MinFrameBytes = 64;
        private const int MaxFrameBytes = 1048640;
        private const int RuntimeFlagsDotNetCore = 1 | 2 | 4 | 0x0200;
        private static readonly object HandledItemKey = new object();
        private static Lazy<object> Connector = new Lazy<object>(LoadConnector);
        private static readonly object BridgeLock = new object();
        private static readonly object ContainerLock = new object();
        private static readonly List<ContainerRegistration> ContainerRegistrations = new List<ContainerRegistration>();
        private static readonly AsyncLocal<HttpContext> CurrentContext = new AsyncLocal<HttpContext>();
        private static readonly ConditionalWeakTable<object, AssemblyLoadContext> ConnectorAlcs = new ConditionalWeakTable<object, AssemblyLoadContext>();
        private static object _streamBridge;
        private static AssemblyLoadContext _bridgeContext;
        private static AssemblyLoadContext _connectorAlc;
        private static IServiceProvider _lastServices;
        private static volatile string SiteBaseID = "";
        private readonly RequestDelegate next;

        internal sealed class ContainerRegistration
        {
            internal readonly object Component;
            internal readonly bool ActiveEndpoint;
            internal bool Managed;
            internal readonly string SiteBaseID;

            internal ContainerRegistration(object component, bool activeEndpoint, bool managed, string siteBaseID)
            {
                Component = component;
                ActiveEndpoint = activeEndpoint;
                Managed = managed;
                SiteBaseID = siteBaseID ?? "";
            }
        }

        public NoOneMiddleware(RequestDelegate next)
        {
            this.next = next ?? throw new ArgumentNullException(nameof(next));
        }

        public static void Configure(object connector)
        {
            Configure(connector, null);
        }

        public static void Configure(object connector, IServiceProvider services)
        {
            if (connector == null) throw new ArgumentNullException(nameof(connector));
            ConnectorAlcs.TryGetValue(connector, out AssemblyLoadContext nextAlc);
            lock (BridgeLock)
            {
                UninstallBridge();
                ShutdownAndUnloadConnectorLocked(connector, nextAlc);
                _connectorAlc = nextAlc;
                Volatile.Write(ref _lastServices, services == null ? null : (ExtractRootServices(services) ?? services));
                Connector = new Lazy<object>(() => connector);
            }
        }

        public static void CacheServiceProvider(IServiceProvider services)
        {
            if (services == null) return;
            Volatile.Write(ref _lastServices, ExtractRootServices(services) ?? services);
        }

        private static IServiceProvider ExtractRootServices(IServiceProvider services)
        {
            if (services == null) return null;
            try
            {
                PropertyInfo rootProp = services.GetType().GetProperty(
                    "RootProvider",
                    BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
                if (rootProp != null && rootProp.GetValue(services) is IServiceProvider rootProvider)
                {
                    return rootProvider;
                }
                FieldInfo rootField = services.GetType().GetField(
                    "_root",
                    BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
                if (rootField != null && rootField.GetValue(services) is IServiceProvider rootFieldProvider)
                {
                    return rootFieldProvider;
                }
            }
            catch { }
            try
            {
                Type scopeFactoryType = Type.GetType(
                    "Microsoft.Extensions.DependencyInjection.IServiceScopeFactory, Microsoft.Extensions.DependencyInjection.Abstractions",
                    false);
                if (scopeFactoryType != null && services.GetService(scopeFactoryType) is IServiceProvider factoryProvider)
                {
                    return factoryProvider;
                }
            }
            catch { }
            return services;
        }

        private static IServiceProvider ResolveActiveServices()
        {
            HttpContext context = CurrentContext.Value;
            IServiceProvider requestServices = null;
            if (context != null)
            {
                try { requestServices = context.RequestServices; }
                catch { requestServices = null; }
            }
            if (requestServices != null)
            {
                CacheServiceProvider(requestServices);
                return requestServices;
            }
            return Volatile.Read(ref _lastServices);
        }

        private static object TryGetService(IServiceProvider services, Type serviceType)
        {
            if (services == null || serviceType == null) return null;
            try { return services.GetService(serviceType); }
            catch { return null; }
        }

        public static object CreateConnector(byte[] psk, byte[] siteBaseId, byte[] assemblyBytes)
        {
            string siteBaseID = BitConverter.ToString(siteBaseId).Replace("-", "").ToLowerInvariant();
            var context = new AssemblyLoadContext("noone-endpoint", isCollectible: true);
            try
            {
                using var stream = new MemoryStream(assemblyBytes, writable: false);
                var assembly = context.LoadFromStream(stream);
                var hook = new HostHook();
                object connector = Activator.CreateInstance(
                    assembly.GetType("NoOneConnector", true),
                    new object[] { psk, siteBaseId, RuntimeFlagsDotNetCore, hook });
                hook.Bind(connector, siteBaseID);
                ConnectorAlcs.Add(connector, context);
                lock (BridgeLock)
                {
                    if (_connectorAlc == null)
                    {
                        _connectorAlc = context;
                    }
                }
                SiteBaseID = siteBaseID;
                return connector;
            }
            catch
            {
                try { context.Unload(); }
                catch { }
                throw;
            }
        }

        public static void RegisterContainerComponent(object component)
        {
            RegisterContainerComponent(component, false);
        }

        public static void RegisterManagedContainerComponent(object component)
        {
            RegisterContainerComponent(component, true);
        }

        private static void RegisterContainerComponent(object component, bool managed)
        {
            if (component == null) return;
            string siteBaseID = CurrentSiteBaseID().ToLowerInvariant();
            lock (ContainerLock)
            {
                for (int i = 0; i < ContainerRegistrations.Count; i++)
                {
                    if (!object.ReferenceEquals(ContainerRegistrations[i].Component, component)) continue;
                    if (managed) ContainerRegistrations[i].Managed = true;
                    return;
                }
                ContainerRegistrations.Add(new ContainerRegistration(component, false, managed, siteBaseID));
            }
        }

        public static object[] ContainerRegistrationSnapshot()
        {
            return ContainerRegistrationSnapshot(null);
        }

        private static object[] ContainerRegistrationSnapshot(HostHook requester)
        {
            object activeConnector = Connector.IsValueCreated ? Connector.Value : null;
            string activeSiteBaseID = requester == null ? "" : requester.SiteBaseID;
            bool requesterActive = requester != null
                && object.ReferenceEquals(requester.BoundConnector, activeConnector);
            lock (ContainerLock)
            {
                object[] items = new object[ContainerRegistrations.Count];
                for (int i = 0; i < items.Length; i++)
                {
                    ContainerRegistration current = ContainerRegistrations[i];
                    bool active = requesterActive
                        && current.Managed
                        && string.Equals(current.SiteBaseID, activeSiteBaseID, StringComparison.OrdinalIgnoreCase);
                    items[i] = new ContainerRegistration(current.Component, active, current.Managed, current.SiteBaseID);
                }
                return items;
            }
        }

        private static string CurrentSiteBaseID()
        {
            if (!string.IsNullOrEmpty(SiteBaseID)) return SiteBaseID;
            string configured = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            return configured.Length == 24 ? configured : "";
        }

        public static bool ContainerSetEnabled(object component, bool enabled)
        {
            if (component == null) return false;
            PropertyInfo property = component.GetType().GetProperty("Enabled", BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
            if (property == null || !property.CanWrite || property.PropertyType != typeof(bool)) return false;
            property.SetValue(component, enabled, null);
            return true;
        }

        public static bool ContainerRemoveRegistration(object component)
        {
            if (component == null) return false;
            lock (ContainerLock)
            {
                for (int i = 0; i < ContainerRegistrations.Count; i++)
                {
                    if (!object.ReferenceEquals(ContainerRegistrations[i].Component, component)) continue;
                    ContainerRegistrations.RemoveAt(i);
                    return true;
                }
                return false;
            }
        }

        private static object LoadConnector()
        {
            string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
            string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            if (pskHex.Length != 64 || baseHex.Length != 24) throw new InvalidOperationException("NoOne connector identity is not configured");
            SiteBaseID = baseHex;
            string path = File.Exists("NoOneConnector_net8.dll") ? "NoOneConnector_net8.dll" : "NoOneConnector.dll";
            return CreateConnector(Convert.FromHexString(pskHex), Convert.FromHexString(baseHex), File.ReadAllBytes(path));
        }

        private static int Now() { return (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds(); }

        private static object[] DuplexFormat()
        {
            return new object[] { "raw_body", "raw", "", "", new string[0], 200 };
        }

        private static async Task WriteResponseAsync(HttpContext context, byte[] wire)
        {
            context.Response.ContentType = "application/octet-stream";
            context.Response.ContentLength = wire.Length;
            await context.Response.Body.WriteAsync(wire, context.RequestAborted);
        }

        internal static async Task InvokeCoreAsync(HttpContext context, RequestDelegate next)
        {
            if (context == null) throw new ArgumentNullException(nameof(context));
            if (next == null) throw new InvalidOperationException("NoOne middleware pipeline is not configured");
            try
            {
                if (context.RequestServices != null)
                {
                    CacheServiceProvider(context.RequestServices);
                }
            }
            catch { }
            HttpContext previous = CurrentContext.Value;
            CurrentContext.Value = context;
            try
            {
                await InvokePipelineAsync(context, next);
            }
            finally
            {
                CurrentContext.Value = previous;
            }
        }

        private static async Task InvokePipelineAsync(HttpContext context, RequestDelegate next)
        {
            if (context.Items.ContainsKey(HandledItemKey))
            {
                await next(context);
                return;
            }
            context.Items[HandledItemKey] = true;
            try
            {
                object bridge = _streamBridge;
                if (bridge != null && bridge.Equals(new object[] { "is_stream", context }))
                {
                    var taskOut = new Task[1];
                    if (bridge.Equals(new object[] { "handle_async", context, new Func<Task>(() => next(context)), taskOut }) && taskOut[0] != null)
                    {
                        await taskOut[0];
                        return;
                    }
                }
                if (context.Request.Method != "POST" || context.Request.ContentLength > MaxFrameBytes)
                {
                    await next(context);
                    return;
                }
                context.Request.EnableBuffering(bufferThreshold: MaxFrameBytes);
                byte[] requestBody = await ReadBoundedBody(context.Request.Body, context.RequestAborted);
                if (requestBody == null || requestBody.Length < 24)
                {
                    context.Request.Body.Position = 0;
                    await next(context);
                    return;
                }
                var holder = new byte[1][];
                if ((requestBody[3] & 0x40) != 0 && bridge != null)
                {
                    var taskOut = new Task[1];
                    if (!bridge.Equals(new object[] { "handle_duplex", requestBody, context, DuplexFormat(), holder, taskOut }) || taskOut[0] == null)
                    {
                        context.Request.Body.Position = 0;
                        await next(context);
                        return;
                    }
                    await taskOut[0];
                    if (holder[0] != null) await WriteResponseAsync(context, holder[0]);
                    return;
                }
                if (requestBody.Length < MinFrameBytes || !Connector.Value.Equals(new object[] { "frame", requestBody, holder, Now() }) || holder[0] == null)
                {
                    context.Request.Body.Position = 0;
                    await next(context);
                    return;
                }
                await WriteResponseAsync(context, holder[0]);
            }
            finally
            {
                context.Items.Remove(HandledItemKey);
            }
        }

        public Task InvokeAsync(HttpContext context)
        {
            return InvokeCoreAsync(context, next);
        }

        private static async Task<byte[]> ReadBoundedBody(Stream input, System.Threading.CancellationToken cancellation)
        {
            using var body = new MemoryStream();
            var buffer = new byte[81920];
            while (body.Length <= MaxFrameBytes)
            {
                int remaining = (int)(MaxFrameBytes + 1L - body.Length);
                int count = await input.ReadAsync(buffer.AsMemory(0, Math.Min(buffer.Length, remaining)), cancellation);
                if (count == 0) return body.ToArray();
                body.Write(buffer, 0, count);
            }
            return null;
        }

        private static bool InstallBridge(string className, byte[] payload, object connector)
        {
            lock (BridgeLock)
            {
                if (_streamBridge != null) return false;
                AssemblyLoadContext context = null;
                try
                {
                    context = new AssemblyLoadContext("noone-stream-bridge", isCollectible: true);
                    using var input = new MemoryStream(payload, writable: false);
                    Assembly assembly = context.LoadFromStream(input);
                    object bridge = Activator.CreateInstance(assembly.GetType(string.IsNullOrEmpty(className) ? "NoOneDotNetCoreStreamBridge" : className, true));
                    if (!bridge.Equals(new object[] { "init", connector })) throw new InvalidOperationException("stream bridge initialization failed");
                    _bridgeContext = context;
                    _streamBridge = bridge;
                    return true;
                }
                catch
                {
                    context?.Unload();
                    throw;
                }
            }
        }

        private static void UninstallBridge()
        {
            lock (BridgeLock)
            {
                object bridge = _streamBridge;
                AssemblyLoadContext context = _bridgeContext;
                _streamBridge = null;
                _bridgeContext = null;
                if (bridge != null) bridge.Equals(new object[] { "shutdown" });
                context?.Unload();
            }
        }

        private static void ShutdownAndUnloadConnectorLocked(object keepConnector, AssemblyLoadContext keepAlc)
        {
            object previousConnector = null;
            if (Connector != null && Connector.IsValueCreated)
            {
                try { previousConnector = Connector.Value; }
                catch { previousConnector = null; }
            }
            AssemblyLoadContext previousAlc = _connectorAlc;
            if (previousAlc == null && previousConnector != null)
            {
                ConnectorAlcs.TryGetValue(previousConnector, out previousAlc);
            }
            _connectorAlc = null;
            if (previousConnector != null && !object.ReferenceEquals(previousConnector, keepConnector))
            {
                try { previousConnector.Equals(new object[] { "shutdown" }); }
                catch { }
            }
            if (previousAlc != null && !object.ReferenceEquals(previousAlc, keepAlc))
            {
                try { previousAlc.Unload(); }
                catch { }
            }
        }

        public void Dispose()
        {
            lock (BridgeLock)
            {
                UninstallBridge();
                ShutdownAndUnloadConnectorLocked(null, null);
                Volatile.Write(ref _lastServices, null);
                Connector = new Lazy<object>(LoadConnector);
            }
        }

        private sealed class HostHook
        {
            private object boundConnector;
            private string siteBaseID = "";

            internal object BoundConnector { get { return boundConnector; } }
            internal string SiteBaseID { get { return siteBaseID; } }

            internal void Bind(object connector, string value)
            {
                boundConnector = connector;
                siteBaseID = value ?? "";
            }

            public override bool Equals(object value)
            {
                if (!(value is object[] args) || args.Length == 0) return false;
                if (args[0] as string == "install_bridge" && args.Length == 4) return InstallBridge(args[1] as string, args[2] as byte[], args[3]);
                if (args[0] as string == "uninstall_bridge") { UninstallBridge(); return true; }
                if (args[0] as string == "container_context" && args.Length == 2 && args[1] is object[])
                {
                    object[] output = (object[])args[1];
                    if (output.Length < 2) return false;
                    HttpContext context = CurrentContext.Value;
                    IServiceProvider services = ResolveActiveServices();
                    output[0] = context;
                    output[1] = services;
                    return context != null || services != null;
                }
                if (args[0] as string == "container_registrations" && args.Length == 2 && args[1] is object[])
                {
                    object[] output = (object[])args[1];
                    if (output.Length < 1) return false;
                    output[0] = ContainerRegistrationSnapshot(this);
                    return true;
                }
                if (args[0] as string == "container_host_kind" && args.Length == 2 && args[1] is object[])
                {
                    object[] output = (object[])args[1];
                    if (output.Length < 2) return false;
                    output[0] = "aspnet_core";
                    output[1] = siteBaseID.Length == 0 ? CurrentSiteBaseID() : siteBaseID;
                    return true;
                }
                if (args[0] as string == "container_enable" && args.Length == 3) return ContainerSetEnabled(args[1], args[2] is bool && (bool)args[2]);
                if (args[0] as string == "container_remove_registration" && args.Length == 2) return ContainerRemoveRegistration(args[1]);
                if (args[0] as string == "container_endpoint_sources" && args.Length == 2 && args[1] is object[])
                {
                    object[] output = (object[])args[1];
                    if (output.Length < 1) return false;
                    IServiceProvider services = ResolveActiveServices();
                    if (services == null) return false;
                    output[0] = TryGetService(services, typeof(IEnumerable<EndpointDataSource>));
                    return output[0] != null;
                }
                return false;
            }
            public override int GetHashCode() { return 0; }
        }
    }

    public static class NoOneMiddlewareExtensions
    {
        public static RequestDelegate UseNoOneManagement(this RequestDelegate next)
        {
            if (next == null) throw new ArgumentNullException(nameof(next));
            return context => NoOneMiddleware.InvokeCoreAsync(context, next);
        }

        public static IApplicationBuilder UseNoOneManagement(this IApplicationBuilder app)
        {
            if (app == null) throw new ArgumentNullException(nameof(app));
            if (app.ApplicationServices != null)
            {
                NoOneMiddleware.CacheServiceProvider(app.ApplicationServices);
            }
            return app.Use(next => context => NoOneMiddleware.InvokeCoreAsync(context, next));
        }
    }
}
