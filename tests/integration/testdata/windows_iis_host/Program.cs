using System.Reflection;
using System.Runtime.InteropServices;
using System.Runtime.Loader;
using System.Text.Json;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Http;

namespace NoOneWindowsIISLabHost;

public static class Program
{
    private static readonly object ReloadLock = new();
    private static DateTime loadedMtime = DateTime.MinValue;
    private static long loadedLength = -1;
    private static AssemblyLoadContext loadedContext;
    private static Func<RequestDelegate, RequestDelegate> loadedWrapper;
    private static string middlewarePath;

    public static void Main(string[] args)
    {
        middlewarePath = Path.Combine(AppContext.BaseDirectory, "NoOneMiddleware.dll");

        var builder = WebApplication.CreateBuilder(args);
        var app = builder.Build();

        app.UseWebSockets();
        app.Use(next => async context =>
        {
            var wrapper = ResolveDeployedWrapper();
            if (wrapper != null)
            {
                await wrapper(next)(context);
                return;
            }
            await next(context);
        });

        app.MapFallback(async context =>
        {
            context.Response.ContentType = "application/json; charset=utf-8";
            var payload = JsonSerializer.Serialize(new
            {
                service = "noone-windows-iis-privilege-lab",
                business_ok = true,
                method = context.Request.Method,
                path = context.Request.Path.Value ?? "/",
                framework = RuntimeInformation.FrameworkDescription,
                process = Environment.ProcessPath,
                user = Environment.UserName,
            });
            await context.Response.WriteAsync(payload, context.RequestAborted);
        });

        app.Run();
    }

    private static Func<RequestDelegate, RequestDelegate> ResolveDeployedWrapper()
    {
        lock (ReloadLock)
        {
            if (!File.Exists(middlewarePath))
            {
                UnloadCurrent();
                return null;
            }

            var info = new FileInfo(middlewarePath);
            if (loadedWrapper != null && info.LastWriteTimeUtc == loadedMtime && info.Length == loadedLength)
            {
                return loadedWrapper;
            }

            UnloadCurrent();
            try
            {
                var bytes = File.ReadAllBytes(middlewarePath);
                var context = new AssemblyLoadContext("noone-iis-middleware-" + info.LastWriteTimeUtc.Ticks, isCollectible: true);
                using var stream = new MemoryStream(bytes, writable: false);
                var assembly = context.LoadFromStream(stream);
                var type = assembly.GetType("NoOne.Management.NoOneManagementExtensions");
                var method = type?.GetMethod(
                    "UseNoOneManagement",
                    BindingFlags.Public | BindingFlags.Static,
                    null,
                    new[] { typeof(RequestDelegate) },
                    null);
                if (method == null)
                {
                    context.Unload();
                    Console.Error.WriteLine("[noone-iis-lab-host] RequestDelegate wrapper was not found in " + middlewarePath);
                    return null;
                }

                loadedWrapper = (Func<RequestDelegate, RequestDelegate>)Delegate.CreateDelegate(
                    typeof(Func<RequestDelegate, RequestDelegate>), method);
                loadedContext = context;
                loadedMtime = info.LastWriteTimeUtc;
                loadedLength = info.Length;
                return loadedWrapper;
            }
            catch (Exception ex)
            {
                Console.Error.WriteLine("[noone-iis-lab-host] failed loading " + middlewarePath + ": " + ex);
                return null;
            }
        }
    }

    private static void UnloadCurrent()
    {
        if (loadedContext != null)
        {
            try
            {
                loadedContext.Unload();
            }
            catch
            {
            }
            loadedContext = null;
        }
        loadedWrapper = null;
        loadedMtime = DateTime.MinValue;
        loadedLength = -1;
    }
}
