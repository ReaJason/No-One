using System;
using System.IO;
using System.Reflection;
using System.Runtime.Loader;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;

namespace NoOne.Management
{
    public sealed class NoOneMiddleware : IDisposable
    {
        private const int MinFrameBytes = 64;
        private const int MaxFrameBytes = 1048640;
        private const int RuntimeFlagsDotNetCore = 1 | 2 | 4 | 0x0200;
        private const string HandledItemKey = "NoOne.Management.Handled";
        private static Lazy<object> Connector = new Lazy<object>(LoadConnector);
        private static readonly object BridgeLock = new object();
        private static object _streamBridge;
        private static AssemblyLoadContext _bridgeContext;
        private readonly RequestDelegate next;

        public NoOneMiddleware(RequestDelegate next)
        {
            this.next = next ?? throw new ArgumentNullException(nameof(next));
        }

        public static void Configure(object connector)
        {
            if (connector == null) throw new ArgumentNullException(nameof(connector));
            lock (BridgeLock)
            {
                UninstallBridge();
                Connector = new Lazy<object>(() => connector);
            }
        }

        public static object CreateConnector(byte[] psk, byte[] siteBaseId, byte[] assemblyBytes)
        {
            var context = new AssemblyLoadContext("noone-endpoint", isCollectible: true);
            using var stream = new MemoryStream(assemblyBytes, writable: false);
            var assembly = context.LoadFromStream(stream);
            return Activator.CreateInstance(assembly.GetType("NoOneConnector", true), new object[] { psk, siteBaseId, RuntimeFlagsDotNetCore, new HostHook() });
        }

        private static object LoadConnector()
        {
            string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
            string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            if (pskHex.Length != 64 || baseHex.Length != 24) throw new InvalidOperationException("NoOne connector identity is not configured");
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
            if (context.Items.ContainsKey(HandledItemKey))
            {
                await next(context);
                return;
            }
            context.Items[HandledItemKey] = true;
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

        public void Dispose()
        {
            lock (BridgeLock) UninstallBridge();
        }

        private sealed class HostHook
        {
            public override bool Equals(object value)
            {
                if (!(value is object[] args) || args.Length == 0) return false;
                if (args[0] as string == "install_bridge" && args.Length == 4) return InstallBridge(args[1] as string, args[2] as byte[], args[3]);
                if (args[0] as string == "uninstall_bridge") { UninstallBridge(); return true; }
                return false;
            }
            public override int GetHashCode() { return 0; }
        }
    }

    public static class NoOneMiddlewareExtensions
    {
        public static IApplicationBuilder UseNoOneManagement(this IApplicationBuilder app)
        {
            if (app == null) throw new ArgumentNullException(nameof(app));
            return app.Use(next => next.UseNoOneManagement());
        }

        public static RequestDelegate UseNoOneManagement(this RequestDelegate next)
        {
            if (next == null) throw new ArgumentNullException(nameof(next));
            return context => NoOneMiddleware.InvokeCoreAsync(context, next);
        }
    }
}
