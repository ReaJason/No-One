using System;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Runtime.Loader;
using System.Text.Json;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Http;

namespace NoOneDotNetMatrixHost
{
    public static class Program
    {
        private static readonly object ReloadLock = new object();
        private static DateTime _loadedMtime = DateTime.MinValue;
        private static AssemblyLoadContext _loadedAlc;
        private static Func<HttpContext, Func<Task>, Task> _loadedHandler;

        public static void Main(string[] args)
        {
            var deployDllPath = Environment.GetEnvironmentVariable("NOONE_DEPLOY_DLL") ?? "/opt/noone-dotnet/deploy/NoOneMiddleware.dll";
            var serviceName = Environment.GetEnvironmentVariable("SERVICE_NAME") ?? "dotnet-matrix";

            var builder = WebApplication.CreateBuilder(args);
            builder.WebHost.UseUrls("http://0.0.0.0:8080");
            var app = builder.Build();

            app.UseWebSockets();

            app.Use(async (context, next) =>
            {
                var handler = ResolveDeployedHandler(deployDllPath);
                if (handler != null)
                {
                    await handler(context, next);
                    return;
                }
                await next();
            });

            app.MapFallback(async context =>
            {
                context.Response.ContentType = "application/json; charset=utf-8";
                var payload = JsonSerializer.Serialize(new
                {
                    service = serviceName,
                    business_ok = true,
                    method = context.Request.Method,
                    path = context.Request.Path.Value ?? "/",
                    framework = RuntimeInformation.FrameworkDescription,
                    clr_version = Environment.Version.ToString(),
                });
                await context.Response.WriteAsync(payload, context.RequestAborted);
            });

            app.Run();
        }

        private static Func<HttpContext, Func<Task>, Task> ResolveDeployedHandler(string deployDllPath)
        {
            lock (ReloadLock)
            {
                if (!File.Exists(deployDllPath))
                {
                    UnloadCurrent();
                    return null;
                }
                var mtime = File.GetLastWriteTimeUtc(deployDllPath);
                if (_loadedHandler != null && mtime == _loadedMtime)
                {
                    return _loadedHandler;
                }
                UnloadCurrent();
                try
                {
                    var bytes = File.ReadAllBytes(deployDllPath);
                    var alc = new AssemblyLoadContext("noone-matrix-mw-" + mtime.Ticks, isCollectible: true);
                    using (var ms = new MemoryStream(bytes, writable: false))
                    {
                        var asm = alc.LoadFromStream(ms);
                        var type = asm.GetType("NoOne.Management.NoOneManagementExtensions");
                        var method = type?.GetMethod("HandleAsync", BindingFlags.Public | BindingFlags.Static);
                        if (method != null)
                        {
                            _loadedHandler = (Func<HttpContext, Func<Task>, Task>)Delegate.CreateDelegate(
                                typeof(Func<HttpContext, Func<Task>, Task>), method);
                            _loadedAlc = alc;
                            _loadedMtime = mtime;
                            return _loadedHandler;
                        }
                    }
                    alc.Unload();
                }
                catch (Exception ex)
                {
                    Console.Error.WriteLine("[dotnet-matrix-host] failed loading " + deployDllPath + ": " + ex);
                }
                return null;
            }
        }

        private static void UnloadCurrent()
        {
            if (_loadedAlc != null)
            {
                try { _loadedAlc.Unload(); } catch { }
                _loadedAlc = null;
            }
            _loadedHandler = null;
            _loadedMtime = DateTime.MinValue;
        }
    }
}
