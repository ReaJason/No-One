package dotnetgen

import (
	"html"
	"strings"

	"noone/internal/builder/hooks"
	"noone/internal/comm/traffic"
)

type GenerateRequest struct {
	PSKHex         string
	KeyTag         string
	SiteBaseIDHex  string
	TrafficProfile traffic.TrafficProfile
	Options        *hooks.DotNetOptions
}

func Generate(req GenerateRequest) (*Result, error) {
	opts, err := NormalizeOptions(req.Options)
	if err != nil {
		return nil, err
	}
	if opts.Mode != ModeAdvanced {
		return nil, newError("invalid_mode", "mode", "advanced generation requires mode advanced")
	}
	runtimeSource, err := renderRuntimeSource(req, opts)
	if err != nil {
		return nil, err
	}
	componentSource, err := renderComponentSource(opts)
	if err != nil {
		return nil, err
	}
	projectSource := renderProject(opts)
	registrationName, registrationType, registrationSource := renderRegistration(opts)
	deployGuide, rollbackGuide := renderGuides(opts)

	artifactSpecs := []struct {
		name        string
		contentType string
		content     string
	}{
		{"GeneratedComponent.cs", "text/plain; charset=utf-8", componentSource},
		{"ConnectorRuntime.cs", "text/plain; charset=utf-8", runtimeSource},
		{"GeneratedComponent.csproj", "application/xml; charset=utf-8", projectSource},
		{registrationName, registrationType, registrationSource},
		{"DEPLOYMENT.md", "text/markdown; charset=utf-8", deployGuide},
		{"ROLLBACK.md", "text/markdown; charset=utf-8", rollbackGuide},
	}
	artifacts := make([]Artifact, 0, len(artifactSpecs))
	for _, spec := range artifactSpecs {
		artifacts = append(artifacts, Artifact{
			Filename:    spec.name,
			ContentType: spec.contentType,
			Encoding:    "utf8",
			Content:     spec.content,
			SHA256:      hooks.SHA256HexString(spec.content),
		})
	}
	tier, suite := hooks.DotNetTargetTier(opts.TargetVersion)
	return &Result{
		Profile:              opts.Container + "/" + opts.Component,
		Filename:             artifacts[0].Filename,
		ContentType:          artifacts[0].ContentType,
		Content:              artifacts[0].Content,
		DeployGuide:          deployGuide,
		RollbackGuide:        rollbackGuide,
		SHA256:               artifacts[0].SHA256,
		Artifacts:            artifacts,
		TargetVersion:        opts.TargetVersion,
		TargetTier:           tier,
		PreferredCipherSuite: suite,
	}, nil
}

func renderRuntimeSource(req GenerateRequest, opts Options) (string, error) {
	target := &hooks.DotNetOptions{TargetVersion: opts.TargetVersion}
	if opts.Container == ContainerASPNETCore {
		built, err := hooks.GenerateDotNetWithOptions(req.PSKHex, req.KeyTag, req.SiteBaseIDHex, req.TrafficProfile, target)
		if err != nil {
			return "", err
		}
		return built.Content, nil
	}
	built, err := hooks.GenerateDotNetAshxWithOptions(req.PSKHex, req.KeyTag, req.SiteBaseIDHex, req.TrafficProfile, target)
	if err != nil {
		return "", err
	}
	return stripAshxDirective(built.Content), nil
}

func stripAshxDirective(source string) string {
	trimmed := strings.TrimLeft(source, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<%@") {
		return source
	}
	if _, rest, found := strings.Cut(trimmed, "\n"); found {
		return strings.TrimLeft(rest, "\r\n")
	}
	return ""
}

func renderComponentSource(opts Options) (string, error) {
	if opts.Container == ContainerASPNETCore {
		source := renderCoreComponent(opts)
		if source == "" {
			return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
		}
		return source, nil
	}
	source := renderFrameworkComponent(opts)
	if source == "" {
		return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
	}
	return source, nil
}

func componentClassName(opts Options) string {
	if opts.Component == ComponentMVCController {
		return mvcControllerClassName(opts)
	}
	return opts.ClassName
}

func normalizedMethods(in []string) []string {
	if len(in) == 0 {
		return []string{"POST"}
	}
	return append([]string(nil), in...)
}

func csharpStringArray(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, hooks.QuoteDoubleString(item))
	}
	return "new string[] { " + strings.Join(quoted, ", ") + " }"
}

func frameworkMethodChecks(methods []string) string {
	checks := make([]string, 0, len(methods))
	for _, method := range methods {
		checks = append(checks, "string.Equals(context.Request.HttpMethod, "+hooks.QuoteDoubleString(method)+", StringComparison.OrdinalIgnoreCase)")
	}
	return strings.Join(checks, " || ")
}

func applyTemplate(source string, replacements ...string) string {
	return strings.NewReplacer(replacements...).Replace(source)
}

func renderFrameworkComponent(opts Options) string {
	switch opts.Component {
	case ComponentHTTPModule:
		return renderFrameworkModule(opts)
	case ComponentHTTPHandler:
		if opts.Async {
			return renderFrameworkAsyncHandler(opts)
		}
		return renderFrameworkSyncHandler(opts)
	case ComponentMVCRoute:
		return renderFrameworkRoute(opts)
	case ComponentMVCController:
		return renderFrameworkController(opts)
	case ComponentMVCFilter:
		return renderFrameworkFilter(opts)
	case ComponentVirtualPath:
		return renderFrameworkVirtualPathProvider(opts)
	default:
		return ""
	}
}

func renderFrameworkModule(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Web;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IHttpModule
{
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void Init(HttpApplication application)
{
application.BeginRequest += delegate(object sender, EventArgs args)
{
HttpContext context = ((HttpApplication)sender).Context;
if (enabled && Matches(context)) inner.ProcessRequest(context);
};
}
private bool Matches(HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) NoOneAspNetHandler.RegisterManagedContainerComponent(instance);
}
public void Dispose() { }
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func renderFrameworkSyncHandler(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Web;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IHttpHandler
{
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void ProcessRequest(HttpContext context)
{
if (!enabled || !Matches(context))
{
context.Response.StatusCode = 404;
return;
}
inner.ProcessRequest(context);
}
private bool Matches(HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) NoOneAspNetHandler.RegisterManagedContainerComponent(instance);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func renderFrameworkAsyncHandler(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Web;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IHttpAsyncHandler
{
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void ProcessRequest(HttpContext context)
{
if (!enabled || !Matches(context))
{
context.Response.StatusCode = 404;
return;
}
inner.ProcessRequest(context);
}
public IAsyncResult BeginProcessRequest(HttpContext context, AsyncCallback callback, object state)
{
Action<HttpContext> operation = new Action<HttpContext>(ProcessRequest);
return new ProcessAsyncResult(operation, context, callback, state);
}
public void EndProcessRequest(IAsyncResult result)
{
ProcessAsyncResult pending = (ProcessAsyncResult)result;
pending.Operation.EndInvoke(pending.Inner);
}
private bool Matches(HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) NoOneAspNetHandler.RegisterManagedContainerComponent(instance);
}
private sealed class ProcessAsyncResult : IAsyncResult
{
public readonly Action<HttpContext> Operation;
private readonly AsyncCallback callback;
private readonly object state;
private IAsyncResult inner;
public ProcessAsyncResult(Action<HttpContext> operation, HttpContext context, AsyncCallback callback, object state)
{
Operation = operation;
this.callback = callback;
this.state = state;
inner = operation.BeginInvoke(context, Complete, this);
}
private static void Complete(IAsyncResult result)
{
ProcessAsyncResult pending = (ProcessAsyncResult)result.AsyncState;
pending.inner = result;
if (pending.callback != null) pending.callback(pending);
}
public IAsyncResult Inner { get { return inner; } }
public object AsyncState { get { return state; } }
public WaitHandle AsyncWaitHandle { get { return inner.AsyncWaitHandle; } }
public bool CompletedSynchronously { get { return inner.CompletedSynchronously; } }
public bool IsCompleted { get { return inner.IsCompleted; } }
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func renderFrameworkRoute(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	routePattern := strings.TrimPrefix(opts.RoutePattern, "/")
	return applyTemplate(`using System;
using System.Web;
using System.Web.Routing;

namespace __NAMESPACE__
{
public sealed class __CLASS__RouteHandler : IRouteHandler
{
public IHttpHandler GetHttpHandler(RequestContext requestContext)
{
return new __CLASS__RouteDispatcher();
}
}

public sealed class __CLASS__RouteDispatcher : IHttpHandler
{
private readonly NoOneAspNetHandler inner = new __CONNECTOR_HANDLER__();
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public void ProcessRequest(HttpContext context)
{
if (!context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) || !(__METHOD_CHECKS__))
{
context.Response.StatusCode = 404;
return;
}
inner.ProcessRequest(context);
}
}

public static class __CLASS__
{
public static void Register(RouteCollection routes)
{
Route route = new Route(__ROUTE_PATTERN__, new __CLASS__RouteHandler());
routes.Add(__ROUTE_NAME__, route);
NoOneAspNetHandler.RegisterManagedContainerComponent(route);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__CONNECTOR_HANDLER__", "NoOneAspNetHandler",
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName+"Route"),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__ROUTE_NAME__", hooks.QuoteDoubleString(opts.ClassName+"Route"),
		"__ROUTE_PATTERN__", hooks.QuoteDoubleString(routePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func controllerActionName(opts Options) string {
	if opts.ActionName != "" {
		return opts.ActionName
	}
	return "Invoke"
}

func renderFrameworkController(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	className := componentClassName(opts)
	actionName := controllerActionName(opts)
	return applyTemplate(`using System;
using System.Web.Mvc;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : Controller
{
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public ActionResult __ACTION__()
{
System.Web.HttpContext context = System.Web.HttpContext.Current;
if (context == null && base.HttpContext != null && base.HttpContext.ApplicationInstance != null)
{
context = base.HttpContext.ApplicationInstance.Context;
}
if (context == null || !Matches(context)) return new HttpNotFoundResult();
inner.ProcessRequest(context);
return new EmptyResult();
}
private bool Matches(System.Web.HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", className,
		"__ACTION__", actionName,
		"__DISPLAY__", hooks.QuoteDoubleString(className),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func renderFrameworkFilter(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Web.Mvc;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IActionFilter
{
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void OnActionExecuting(ActionExecutingContext filterContext)
{
if (!enabled) return;
System.Web.HttpContext context = System.Web.HttpContext.Current;
if (context == null && filterContext.HttpContext != null && filterContext.HttpContext.ApplicationInstance != null)
{
context = filterContext.HttpContext.ApplicationInstance.Context;
}
if (context == null || !Matches(context)) return;
inner.ProcessRequest(context);
filterContext.Result = new EmptyResult();
}
public void OnActionExecuted(ActionExecutedContext filterContext) { }
private bool Matches(System.Web.HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) NoOneAspNetHandler.RegisterManagedContainerComponent(instance);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
	)
}

func renderFrameworkVirtualPathProvider(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.IO;
using System.Text;
using System.Threading;
using System.Web;
using System.Web.Hosting;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : VirtualPathProvider, IHttpHandler
{
private readonly VirtualPathProvider previous;
private readonly NoOneAspNetHandler inner = new NoOneAspNetHandler();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() : this(null) { }
public __CLASS__(VirtualPathProvider previous)
{
this.previous = previous;
RegisterOnce(this);
}
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string URLPattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void ProcessRequest(HttpContext context)
{
if (!enabled || !Matches(context))
{
context.Response.StatusCode = 404;
return;
}
inner.ProcessRequest(context);
}
public override bool FileExists(string virtualPath)
{
return (enabled && IsMappedPath(virtualPath)) || ExistingFileExists(virtualPath);
}
public override bool DirectoryExists(string virtualDir)
{
return previous != null ? previous.DirectoryExists(virtualDir) : base.DirectoryExists(virtualDir);
}
public override VirtualFile GetFile(string virtualPath)
{
if (!enabled || !IsMappedPath(virtualPath)) return previous != null ? previous.GetFile(virtualPath) : base.GetFile(virtualPath);
string directive = "<%@ WebHandler Language=\"C#\" Class=\"" + __TYPE_DIRECTIVE__ + "\" %>" + Environment.NewLine;
return new HandlerVirtualFile(virtualPath, Encoding.UTF8.GetBytes(directive));
}
public override VirtualDirectory GetDirectory(string virtualDir)
{
return previous != null ? previous.GetDirectory(virtualDir) : base.GetDirectory(virtualDir);
}
private bool ExistingFileExists(string virtualPath)
{
return previous != null ? previous.FileExists(virtualPath) : base.FileExists(virtualPath);
}
private bool Matches(HttpContext context)
{
return context.Request.Path.StartsWith(__URL__, StringComparison.OrdinalIgnoreCase) && (__METHOD_CHECKS__);
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) NoOneAspNetHandler.RegisterManagedContainerComponent(instance);
}
private bool IsMappedPath(string virtualPath)
{
string value = (virtualPath ?? "").Split('?')[0];
if (value.StartsWith("~", StringComparison.Ordinal)) value = value.Substring(1);
return string.Equals(value, __URL__, StringComparison.OrdinalIgnoreCase)
|| string.Equals(value, __URL__ + ".ashx", StringComparison.OrdinalIgnoreCase);
}
private sealed class HandlerVirtualFile : VirtualFile
{
private readonly byte[] content;
public HandlerVirtualFile(string virtualPath, byte[] content) : base(virtualPath) { this.content = content; }
public override Stream Open() { return new MemoryStream(content, false); }
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", frameworkMethodChecks(methods),
		"__TYPE_DIRECTIVE__", hooks.QuoteDoubleString(opts.Namespace+"."+opts.ClassName+", "+opts.AssemblyName),
	)
}

func renderCoreComponent(opts Options) string {
	switch opts.Component {
	case ComponentMiddleware:
		return renderCoreMiddleware(opts)
	case ComponentEndpoint:
		return renderCoreEndpoint(opts)
	case ComponentMVCController:
		return renderCoreController(opts)
	case ComponentMVCFilter:
		return renderCoreFilter(opts)
	case ComponentStartupFilter:
		return renderCoreStartupFilter(opts)
	default:
		return ""
	}
}

func renderCoreMiddleware(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;

namespace __NAMESPACE__
{
public sealed class __CLASS__
{
private readonly RequestDelegate next;
private static volatile bool enabled = true;
private static int registered;
public __CLASS__(RequestDelegate next)
{
this.next = next ?? throw new ArgumentNullException(nameof(next));
RegisterOnce(this);
}
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string RoutePattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public async Task InvokeAsync(HttpContext context)
{
if (!enabled || !Matches(context))
{
await next(context);
return;
}
await global::NoOne.Management.NoOneManagementExtensions.HandleAsync(context, () => next(context));
}
private bool Matches(HttpContext context)
{
if (!context.Request.Path.StartsWithSegments(__URL__)) return false;
__METHOD_CHECKS__
return true;
}
public static RequestDelegate Register(RequestDelegate next)
{
var component = new __CLASS__(next);
return component.InvokeAsync;
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) global::NoOne.Management.NoOneManagementExtensions.RegisterManagedContainerComponent(instance);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func renderCoreEndpoint(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	routePattern := strings.TrimPrefix(opts.RoutePattern, "/")
	return applyTemplate(`using System;
using System.Collections.Generic;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Routing;
using Microsoft.AspNetCore.Routing.Patterns;
using Microsoft.Extensions.Primitives;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : EndpointDataSource
{
private readonly List<Endpoint> endpoints = new List<Endpoint>();
private readonly object sync = new object();
private CancellationTokenSource changed = new CancellationTokenSource();
public __CLASS__()
{
global::NoOne.Management.NoOneManagementExtensions.RegisterManagedContainerComponent(this);
Add(__DISPLAY__, __ROUTE_PARSED__);
}
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "remove"; } }
public override IReadOnlyList<Endpoint> Endpoints
{
get
{
lock (sync) return endpoints.ToArray();
}
}
public override IChangeToken GetChangeToken()
{
lock (sync) return new CancellationChangeToken(changed.Token);
}
public Endpoint Add(string name, string pattern)
{
lock (sync)
{
RouteEndpointBuilder builder = new RouteEndpointBuilder(HandleAsync, RoutePatternFactory.Parse(pattern), 0)
{
DisplayName = name
};
builder.Metadata.Add(new HttpMethodMetadata(__METHODS_ARRAY__));
Endpoint endpoint = builder.Build();
endpoints.Add(endpoint);
SignalChanged();
return endpoint;
}
}
public bool Remove(string name)
{
lock (sync)
{
int removed = endpoints.RemoveAll(endpoint => string.Equals(endpoint.DisplayName, name, StringComparison.Ordinal));
if (removed > 0) SignalChanged();
return removed > 0;
}
}
public bool RemoveByPattern(string pattern)
{
lock (sync)
{
int removed = endpoints.RemoveAll(delegate(Endpoint endpoint)
{
RouteEndpoint route = endpoint as RouteEndpoint;
return route != null && string.Equals(route.RoutePattern.RawText, pattern, StringComparison.OrdinalIgnoreCase);
});
if (removed > 0) SignalChanged();
return removed > 0;
}
}
public static async Task HandleAsync(HttpContext context)
{
await global::NoOne.Management.NoOneManagementExtensions.HandleAsync(context, () => Task.CompletedTask);
}
private void SignalChanged()
{
CancellationTokenSource previous = changed;
changed = new CancellationTokenSource();
previous.Cancel();
previous.Dispose();
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__ROUTE_PARSED__", hooks.QuoteDoubleString(routePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
	)
}

func renderCoreController(opts Options) string {
	className := componentClassName(opts)
	actionName := controllerActionName(opts)
	methods := normalizedMethods(opts.HTTPMethods)
	quotedMethods := make([]string, 0, len(methods))
	for _, method := range methods {
		quotedMethods = append(quotedMethods, hooks.QuoteDoubleString(method))
	}
	return applyTemplate(`using System;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc;

namespace __NAMESPACE__
{
[ApiController]
[Route(__ROUTE__)]
public sealed class __CLASS__ : ControllerBase
{
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
[AcceptVerbs(__ACCEPT_METHODS__)]
public async Task<IActionResult> __ACTION__()
{
await global::NoOne.Management.NoOneManagementExtensions.HandleAsync(HttpContext, () => Task.CompletedTask);
return new EmptyResult();
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", className,
		"__ACTION__", actionName,
		"__DISPLAY__", hooks.QuoteDoubleString(className),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__ACCEPT_METHODS__", strings.Join(quotedMethods, ", "),
	)
}

func renderCoreFilter(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc;
using Microsoft.AspNetCore.Mvc.Filters;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IAsyncActionFilter
{
private static volatile bool enabled = true;
private static int registered;
public __CLASS__()
{
RegisterOnce(this);
}
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public async Task OnActionExecutionAsync(ActionExecutingContext context, ActionExecutionDelegate next)
{
if (!enabled || context.HttpContext == null || !Matches(context.HttpContext))
{
await next();
return;
}
await global::NoOne.Management.NoOneManagementExtensions.HandleAsync(context.HttpContext, () => Task.CompletedTask);
context.Result = new EmptyResult();
}
private bool Matches(HttpContext context)
{
if (!context.Request.Path.StartsWithSegments(__URL__)) return false;
__METHOD_CHECKS__
return true;
}
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) global::NoOne.Management.NoOneManagementExtensions.RegisterManagedContainerComponent(instance);
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__ROUTE__", hooks.QuoteDoubleString(opts.RoutePattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func coreMethodChecks(methods []string) string {
	checks := make([]string, 0, len(methods))
	for _, method := range methods {
		checks = append(checks, "string.Equals(context.Request.Method, "+hooks.QuoteDoubleString(method)+", StringComparison.OrdinalIgnoreCase)")
	}
	return "if (!(" + strings.Join(checks, " || ") + ")) return false;"
}

func renderCoreStartupFilter(opts Options) string {
	methods := normalizedMethods(opts.HTTPMethods)
	return applyTemplate(`using System;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Http;

namespace __NAMESPACE__
{
public sealed class __CLASS__ : IStartupFilter
{
public __CLASS__()
{
global::NoOne.Management.NoOneManagementExtensions.RegisterManagedContainerComponent(this);
}
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return GetType().FullName; } }
public string RoutePattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "readonly"; } }
public Action<IApplicationBuilder> Configure(Action<IApplicationBuilder> next)
{
return app =>
{
app.Use(delegate(RequestDelegate nextDelegate)
{
return context => Matches(context)
? global::NoOne.Management.NoOneManagementExtensions.HandleAsync(context, () => nextDelegate(context))
: nextDelegate(context);
});
next(app);
};
}
private bool Matches(HttpContext context)
{
if (!context.Request.Path.StartsWithSegments(__URL__)) return false;
__METHOD_CHECKS__
return true;
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func renderProject(opts Options) string {
	if opts.Container == ContainerASPNETCore {
		return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <LangVersion>latest</LangVersion>
    <AssemblyName>` + html.EscapeString(opts.AssemblyName) + `</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
    <Optimize>true</Optimize>
  </PropertyGroup>
  <ItemGroup>
    <FrameworkReference Include="Microsoft.AspNetCore.App" />
    <Compile Include="GeneratedComponent.cs" />
    <Compile Include="ConnectorRuntime.cs" />
  </ItemGroup>
</Project>
`
	}
	framework := "net35"
	lang := "3"
	extra := ""
	if opts.TargetVersion == hooks.DotNetTargetNet45 {
		framework = "net45"
		lang = "4"
	}
	if opts.Component == ComponentMVCRoute || opts.Component == ComponentMVCController || opts.Component == ComponentMVCFilter {
		extra = "    <PackageReference Include=\"Microsoft.AspNet.Mvc\" Version=\"5.2.9\" PrivateAssets=\"all\" />\n"
	}
	return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <LangVersion>` + lang + `</LangVersion>
    <AssemblyName>` + html.EscapeString(opts.AssemblyName) + `</AssemblyName>
    <DebugType>none</DebugType>
    <DebugSymbols>false</DebugSymbols>
    <GenerateAssemblyInfo>false</GenerateAssemblyInfo>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
    <Optimize>true</Optimize>
  </PropertyGroup>
  <ItemGroup>
    <Reference Include="System.Web" />
    <Reference Include="System.Web.Routing" />
` + extra + `    <Compile Include="GeneratedComponent.cs" />
    <Compile Include="ConnectorRuntime.cs" />
    <PackageReference Include="Microsoft.NETFramework.ReferenceAssemblies.` + framework + `" Version="1.0.3" PrivateAssets="all" />
  </ItemGroup>
</Project>
`
}

func renderRegistration(opts Options) (filename, contentType, content string) {
	typeName := opts.Namespace + "." + componentClassName(opts)
	filename = registrationFilename(opts)
	contentType = registrationContentType(filename)
	if opts.Container == ContainerASPNETCore {
		switch opts.Component {
		case ComponentMiddleware:
			content = "// Merge before terminal middleware.\napp.Use(next => " + typeName + ".Register(next));\n"
		case ComponentEndpoint:
			content = "// Register the mutable endpoint data source and expose it to endpoint routing.\n" +
				"builder.Services.AddSingleton<" + typeName + ">();\n" +
				"app.UseRouting();\napp.UseEndpoints(endpoints => endpoints.DataSources.Add(app.Services.GetRequiredService<" + typeName + ">()));\n"
		case ComponentMVCController:
			content = "builder.Services.AddControllers().AddApplicationPart(typeof(" + typeName + ").Assembly);\napp.UseRouting();\napp.MapControllers();\n"
		case ComponentMVCFilter:
			content = "builder.Services.AddControllers(options => options.Filters.Add(new " + typeName + "()));\napp.UseRouting();\napp.MapControllers();\n"
		case ComponentStartupFilter:
			content = "builder.Services.AddSingleton<Microsoft.AspNetCore.Hosting.IStartupFilter, " + typeName + ">();\n"
		}
		return filename, contentType, content
	}
	typeAttr := html.EscapeString(typeName + ", " + opts.AssemblyName)
	switch opts.Component {
	case ComponentHTTPModule:
		content = `<configuration>
  <system.webServer>
    <modules>
      <add name="` + html.EscapeString(opts.ClassName) + `" type="` + typeAttr + `" />
    </modules>
  </system.webServer>
</configuration>
`
	case ComponentHTTPHandler:
		handlerPath := strings.TrimPrefix(opts.URLPattern, "/")
		if handlerPath == "" {
			handlerPath = "*"
		}
		content = `<configuration>
  <system.webServer>
    <handlers>
      <add name="` + html.EscapeString(opts.ClassName) + `" path="` + html.EscapeString(handlerPath) + `" verb="` + html.EscapeString(strings.Join(normalizedMethods(opts.HTTPMethods), ",")) + `" type="` + typeAttr + `" />
    </handlers>
  </system.webServer>
</configuration>
`
	case ComponentMVCRoute:
		content = "// Add before the catch-all MVC route in Global.asax.cs.\n" + typeName + ".Register(RouteTable.Routes);\n"
	case ComponentMVCController:
		controllerName := strings.TrimSuffix(componentClassName(opts), "Controller")
		content = "// Register the controller route in Global.asax.cs.\nRouteTable.Routes.MapRoute(\"" + opts.ClassName + "\", \"" + strings.TrimPrefix(opts.RoutePattern, "/") + "\", new { controller = \"" + controllerName + "\", action = \"" + controllerActionName(opts) + "\" });\n"
	case ComponentMVCFilter:
		content = "// Add the mutable filter to GlobalFilters.\nGlobalFilters.Filters.Add(new " + typeName + "());\n"
	case ComponentVirtualPath:
		content = "// Register during application startup.\nHostingEnvironment.RegisterVirtualPathProvider(new " + typeName + "(HostingEnvironment.VirtualPathProvider));\n"
	}
	return filename, contentType, content
}

func renderGuides(opts Options) (string, string) {
	deploy := `### Deployment Guide
1. Save GeneratedComponent.cs, ConnectorRuntime.cs, and GeneratedComponent.csproj to a clean build directory.
2. Prepare the framework or ASP.NET Core reference pack in the local NuGet cache, then run ` + "`dotnet build --configuration Release --no-restore`" + `.
3. Record the output assembly SHA-256 and confirm the selected connector asset is ` + connectorVariantFor(opts) + `.
4. Merge ` + registrationFilename(opts) + ` with the host's startup or IIS registration.
5. Start the host and verify the NNEP/4.0 handshake on ` + firstPattern(opts) + `.
`
	rollback := `### Rollback Guide
1. Remove the generated registration fragment from the host configuration or startup pipeline.
2. Unload the generated assembly from the running host, or remove it after stopping the host.
3. Delete GeneratedComponent.cs, ConnectorRuntime.cs, GeneratedComponent.csproj, and the compiled assembly.
4. Confirm the prior request path and application startup behavior are restored.
5. Runtime component removal through dotnet.container does not edit configuration files and does not recycle the application pool.
`
	return deploy, rollback
}

func connectorVariantFor(opts Options) string {
	if opts.TargetVersion == hooks.DotNetTargetNet8 {
		return "net8-universal"
	}
	return "net35-universal"
}

func firstPattern(opts Options) string {
	if opts.RoutePattern != "" {
		return opts.RoutePattern
	}
	return opts.URLPattern
}
