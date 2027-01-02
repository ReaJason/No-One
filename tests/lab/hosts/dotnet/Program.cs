using System.Reflection;
using System.Runtime.Loader;
using System.Text.Json;
using Microsoft.AspNetCore.Mvc;

if (args.Contains("--healthcheck"))
{
    try
    {
        using var hc = new HttpClient { Timeout = TimeSpan.FromSeconds(2) };
        var body = await hc.GetStringAsync("http://127.0.0.1:8080/");
        return body.Contains("business_ok", StringComparison.Ordinal) ? 0 : 1;
    }
    catch
    {
        return 1;
    }
}

var builder = WebApplication.CreateBuilder(args);
builder.Services.AddControllers();
var app = builder.Build();

var serviceName = Environment.GetEnvironmentVariable("SERVICE_NAME") ?? "lab-aspnet8";
var deployDllPath = Environment.GetEnvironmentVariable("NOONE_DEPLOY_DLL") ?? "/deploy/NoOneMiddleware.dll";

object reloadLock = new();
DateTime loadedMtime = DateTime.MinValue;
AssemblyLoadContext? loadedAlc = null;
Func<RequestDelegate, RequestDelegate>? loadedWrapper = null;

Func<RequestDelegate, RequestDelegate>? ResolveDeployedWrapper()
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
            loadedWrapper = null;
            loadedMtime = DateTime.MinValue;
            return null;
        }
        var mtime = File.GetLastWriteTimeUtc(deployDllPath);
        if (loadedWrapper != null && mtime == loadedMtime)
        {
            return loadedWrapper;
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
            var method = type?.GetMethod(
                "UseNoOneManagement",
                BindingFlags.Public | BindingFlags.Static,
                null,
                new[] { typeof(RequestDelegate) },
                null);
            if (method != null)
            {
                loadedWrapper = (Func<RequestDelegate, RequestDelegate>)Delegate.CreateDelegate(
                    typeof(Func<RequestDelegate, RequestDelegate>), method);
                loadedAlc = alc;
                loadedMtime = mtime;
                return loadedWrapper;
            }
            alc.Unload();
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine($"[noone-lab-host] failed loading {deployDllPath}: {ex.Message}");
        }
        loadedWrapper = null;
        loadedMtime = DateTime.MinValue;
        return null;
    }
}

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

app.MapControllers();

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
return 0;

[ApiController]
[Route("mvc")]
public sealed class LabMvcController : ControllerBase
{
    [HttpGet("hello")]
    [HttpPost("hello")]
    public IActionResult Hello()
    {
        var svc = Environment.GetEnvironmentVariable("SERVICE_NAME") ?? "lab-aspnet8";
        return Ok(new
        {
            service = svc,
            business_ok = true,
            mvc = true,
            method = Request.Method,
            path = Request.Path.Value ?? "/mvc/hello",
        });
    }
}
