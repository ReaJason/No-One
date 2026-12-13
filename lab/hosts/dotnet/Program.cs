using System.Reflection;
using System.Runtime.Loader;
using System.Text.Json;

var builder = WebApplication.CreateBuilder(args);
var app = builder.Build();

var serviceName = Environment.GetEnvironmentVariable("SERVICE_NAME") ?? "lab-aspnet8";
var deployDllPath = Environment.GetEnvironmentVariable("NOONE_DEPLOY_DLL") ?? "/deploy/NoOneMiddleware.dll";

object reloadLock = new();
DateTime loadedMtime = DateTime.MinValue;
AssemblyLoadContext? loadedAlc = null;
Func<HttpContext, Func<Task>, Task>? loadedHandler = null;

Func<HttpContext, Func<Task>, Task>? ResolveDeployedHandler()
{
    lock (reloadLock)
    {
        if (!File.Exists(deployDllPath))
        {
            if (loadedAlc != null)
            {
                loadedAlc.Unload();
                loadedAlc = null;
            }
            loadedHandler = null;
            loadedMtime = DateTime.MinValue;
            return null;
        }
        var mtime = File.GetLastWriteTimeUtc(deployDllPath);
        if (loadedHandler != null && mtime == loadedMtime)
        {
            return loadedHandler;
        }
        if (loadedAlc != null)
        {
            loadedAlc.Unload();
            loadedAlc = null;
        }
        try
        {
            byte[] bytes = File.ReadAllBytes(deployDllPath);
            var alc = new AssemblyLoadContext("noone-deployed-mw-" + mtime.Ticks, isCollectible: true);
            using var ms = new MemoryStream(bytes, writable: false);
            var asm = alc.LoadFromStream(ms);
            var type = asm.GetType("NoOne.Management.NoOneManagementExtensions");
            var method = type?.GetMethod("HandleAsync", BindingFlags.Public | BindingFlags.Static);
            if (method != null)
            {
                loadedHandler = (Func<HttpContext, Func<Task>, Task>)Delegate.CreateDelegate(
                    typeof(Func<HttpContext, Func<Task>, Task>), method);
                loadedAlc = alc;
                loadedMtime = mtime;
                return loadedHandler;
            }
            alc.Unload();
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine($"[noone-lab-host] failed loading {deployDllPath}: {ex.Message}");
        }
        loadedHandler = null;
        loadedMtime = DateTime.MinValue;
        return null;
    }
}

app.Use(async (context, next) =>
{
    var handler = ResolveDeployedHandler();
    if (handler != null)
    {
        await handler(context, next);
        return;
    }
    await next();
});

app.MapFallback(async (HttpContext ctx) =>
{
    ctx.Response.ContentType = "application/json; charset=utf-8";
    await ctx.Response.WriteAsync(JsonSerializer.Serialize(new
    {
        service = serviceName,
        business_ok = true,
        method = ctx.Request.Method,
        path = ctx.Request.Path.Value ?? "/",
        framework = System.Runtime.InteropServices.RuntimeInformation.FrameworkDescription,
    }), ctx.RequestAborted);
});

app.Run("http://0.0.0.0:8080");
