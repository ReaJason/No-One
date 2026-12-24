using System;
using System.Collections.Generic;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc;
using Microsoft.AspNetCore.Mvc.Filters;
using Microsoft.AspNetCore.Routing;
using Microsoft.AspNetCore.Routing.Patterns;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Primitives;
using NoOne.Management;

namespace DotNetContainerHostApp
{
    public sealed class MutableEndpointDataSource : EndpointDataSource
    {
        private readonly object sync = new object();
        private readonly List<Endpoint> endpoints = new List<Endpoint>();
        private CancellationTokenSource changed = new CancellationTokenSource();

        public MutableEndpointDataSource()
        {
            Add("MutableEndpoint", "api/mutable");
        }

        public override IReadOnlyList<Endpoint> Endpoints
        {
            get
            {
                lock (sync)
                {
                    return endpoints.ToArray();
                }
            }
        }

        public override IChangeToken GetChangeToken()
        {
            lock (sync)
            {
                return new CancellationChangeToken(changed.Token);
            }
        }

        private void Add(string name, string pattern)
        {
            RouteEndpointBuilder builder = new RouteEndpointBuilder(
                context => Task.CompletedTask,
                RoutePatternFactory.Parse(pattern),
                0);
            builder.DisplayName = name;
            builder.Metadata.Add(new HttpMethodMetadata(new string[] { "POST" }));
            lock (sync)
            {
                endpoints.Add(builder.Build());
            }
        }

        public bool Remove(string name)
        {
            lock (sync)
            {
                int removed = endpoints.RemoveAll(endpoint =>
                    string.Equals(endpoint.DisplayName, name, StringComparison.Ordinal));
                if (removed == 0)
                {
                    return false;
                }
                CancellationTokenSource previous = changed;
                changed = new CancellationTokenSource();
                previous.Cancel();
                previous.Dispose();
                return true;
            }
        }
    }

    public sealed class LabManagedMiddleware
    {
        public bool Enabled { get; set; } = true;

        public string DisplayName
        {
            get { return "LabManagedMiddleware"; }
        }

        public string ClassName
        {
            get { return GetType().FullName; }
        }

        public string RemovalMode
        {
            get { return "disable"; }
        }
    }

    public sealed class LabManualMiddleware
    {
        public bool Enabled { get; set; } = true;

        public string DisplayName
        {
            get { return "LabManualMiddleware"; }
        }

        public string ClassName
        {
            get { return GetType().FullName; }
        }

        public string RemovalMode
        {
            get { return "disable"; }
        }
    }

    public sealed class LabFilter : IAsyncActionFilter
    {
        public Task OnActionExecutionAsync(ActionExecutingContext context, ActionExecutionDelegate next)
        {
            return next();
        }
    }

    public sealed class LabStartupFilter : IStartupFilter
    {
        public string DisplayName
        {
            get { return "LabStartupFilter"; }
        }

        public string RemovalMode
        {
            get { return "readonly"; }
        }

        public Action<IApplicationBuilder> Configure(Action<IApplicationBuilder> next)
        {
            return next;
        }
    }

    [ApiController]
    [Route("api/lab")]
    public sealed class LabController : ControllerBase
    {
        [HttpPost]
        public IActionResult Probe()
        {
            return new EmptyResult();
        }
    }

    public static class Program
    {
        private static int BusinessHits;

        public static async Task Main(string[] args)
        {
            Environment.CurrentDirectory = AppContext.BaseDirectory;

            var managedMiddleware = new LabManagedMiddleware();
            NoOneManagementExtensions.RegisterManagedContainerComponent(managedMiddleware);
            NoOneManagementExtensions.RegisterContainerComponent(new LabManualMiddleware());
            NoOneManagementExtensions.RegisterContainerComponent(new LabStartupFilter());
            var endpointSource = new MutableEndpointDataSource();
            NoOneManagementExtensions.RegisterManagedContainerComponent(endpointSource);

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            builder.Services.AddSingleton<EndpointDataSource>(endpointSource);
            builder.Services
                .AddControllers(options => options.Filters.Add(new LabFilter()))
                .AddApplicationPart(typeof(LabController).Assembly);
            var app = builder.Build();
            app.UseWebSockets();

            RequestDelegate business = async context =>
            {
                string path = context.Request.Path.Value ?? "";
                if (string.Equals(path, "/__state", StringComparison.Ordinal))
                {
                    context.Response.ContentType = "text/plain";
                    await context.Response.WriteAsync(managedMiddleware.Enabled ? "enabled" : "disabled");
                    return;
                }
                if (string.Equals(path, "/__business_hits", StringComparison.Ordinal))
                {
                    context.Response.ContentType = "text/plain";
                    await context.Response.WriteAsync(Volatile.Read(ref BusinessHits).ToString());
                    return;
                }
                Interlocked.Increment(ref BusinessHits);
                context.Response.ContentType = "application/json; charset=utf-8";
                await context.Response.WriteAsync("{\"business_ok\":true}");
            };
            RequestDelegate pipeline =
                DotNetContainerHostApp.Generated.DotNetGeneratedMiddleware.Register(business);
            app.Run(pipeline);

            await app.StartAsync();
            var address = app.Services
                .GetRequiredService<IServer>()
                .Features
                .Get<IServerAddressesFeature>()
                .Addresses
                .First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}
