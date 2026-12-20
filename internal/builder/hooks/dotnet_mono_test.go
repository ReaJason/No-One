package hooks

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
)

type ashxRuntimeToolchain struct {
	name      string
	compiler  string
	runner    string
	isWindows bool
}

func resolveAshxRuntimeToolchain(t *testing.T) ashxRuntimeToolchain {
	t.Helper()
	if runtime.GOOS == "windows" {
		winDir := os.Getenv("WINDIR")
		if winDir == "" {
			winDir = `C:\Windows`
		}
		for _, sub := range []string{
			filepath.Join("Microsoft.NET", "Framework64", "v4.0.30319", "csc.exe"),
			filepath.Join("Microsoft.NET", "Framework", "v4.0.30319", "csc.exe"),
		} {
			candidate := filepath.Join(winDir, sub)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				return ashxRuntimeToolchain{
					name:      "netfx",
					compiler:  candidate,
					isWindows: true,
				}
			}
		}
	}
	mcsBin, mcsErr := exec.LookPath("mcs")
	monoBin, monoErr := exec.LookPath("mono")
	if mcsErr == nil && monoErr == nil {
		return ashxRuntimeToolchain{
			name:     "mono",
			compiler: mcsBin,
			runner:   monoBin,
		}
	}
	t.Skip("neither Mono (mcs/mono) nor Windows .NET Framework 4.x (csc.exe) is installed")
	return ashxRuntimeToolchain{}
}

func (tc ashxRuntimeToolchain) buildCommand(ctx context.Context, exePath string, sources ...string) *exec.Cmd {
	if tc.isWindows {
		args := append([]string{"/nologo", "/langversion:3", "/r:System.Web.dll", "/r:System.Web.Services.dll", "/out:" + exePath}, sources...)
		return exec.CommandContext(ctx, tc.compiler, args...)
	}
	args := append([]string{"-langversion:3", "-r:System.Web.dll", "-r:System.Web.Services.dll", "-out:" + exePath}, sources...)
	return exec.CommandContext(ctx, tc.compiler, args...)
}

func (tc ashxRuntimeToolchain) buildLibraryCommand(ctx context.Context, dllPath string, sources ...string) *exec.Cmd {
	if tc.isWindows {
		args := append([]string{"/nologo", "/langversion:3", "/target:library", "/r:System.Web.dll", "/r:System.Web.Services.dll", "/out:" + dllPath}, sources...)
		return exec.CommandContext(ctx, tc.compiler, args...)
	}
	args := append([]string{"-langversion:3", "-target:library", "-r:System.Web.dll", "-r:System.Web.Services.dll", "-out:" + dllPath}, sources...)
	return exec.CommandContext(ctx, tc.compiler, args...)
}

func (tc ashxRuntimeToolchain) runCommand(ctx context.Context, exePath string, args ...string) *exec.Cmd {
	if tc.runner == "" {
		return exec.CommandContext(ctx, exePath, args...)
	}
	fullArgs := append([]string{exePath}, args...)
	return exec.CommandContext(ctx, tc.runner, fullArgs...)
}

type monoAshxHost struct {
	baseURL string
	stderr  *syncBuffer
}

const monoAshxHostProgram = `using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using System.Web;
using System.Web.Services.Protocols;

public sealed class MonoAshxHost
{
    private static IHttpHandler _handler;
    private static readonly object HandlerLock = new object();
    private static string _mode = "ashx";
    private static Type _pageType;
    private static Type _serviceType;
    private static object _handlerFactory;
    private static MethodInfo _coreGetHandler;

    private static Assembly ResolveAssembly(object sender, ResolveEventArgs args)
    {
        string path = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, new AssemblyName(args.Name).Name + ".dll");
        return File.Exists(path) ? Assembly.LoadFrom(path) : null;
    }

    private static void InitHttpRuntime(string appPath)
    {
        try
        {
            string codegenDir = Path.Combine(appPath, "_codegen");
            Directory.CreateDirectory(codegenDir);
            FieldInfo runtimeField = typeof(HttpRuntime).GetField("_theRuntime", BindingFlags.Static | BindingFlags.NonPublic);
            object runtime = runtimeField != null ? runtimeField.GetValue(null) : null;
            if (runtime == null) return;
            Type rtType = typeof(HttpRuntime);
            FieldInfo codegenField = rtType.GetField("_codegenDir", BindingFlags.Instance | BindingFlags.NonPublic);
            if (codegenField != null && string.IsNullOrEmpty(codegenField.GetValue(runtime) as string))
                codegenField.SetValue(runtime, codegenDir);
            FieldInfo appPathField = rtType.GetField("_appDomainAppPath", BindingFlags.Instance | BindingFlags.NonPublic);
            if (appPathField != null && string.IsNullOrEmpty(appPathField.GetValue(runtime) as string))
                appPathField.SetValue(runtime, appPath);
            FieldInfo appIdField = rtType.GetField("_appDomainAppId", BindingFlags.Instance | BindingFlags.NonPublic);
            if (appIdField != null && string.IsNullOrEmpty(appIdField.GetValue(runtime) as string))
                appIdField.SetValue(runtime, "noone-ashx-test");
            FieldInfo appVPathField = rtType.GetField("_appDomainAppVPath", BindingFlags.Instance | BindingFlags.NonPublic);
            Type vpType = typeof(HttpRuntime).Assembly.GetType("System.Web.VirtualPath");
            object rootVPath = null;
            if (vpType != null)
            {
                MethodInfo create = vpType.GetMethod("Create", BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic, null, new Type[] { typeof(string) }, null);
                if (create != null) rootVPath = create.Invoke(null, new object[] { "/" });
            }
            if (appVPathField != null && appVPathField.GetValue(runtime) == null && rootVPath != null)
            {
                appVPathField.SetValue(runtime, rootVPath);
            }
            Type heType = typeof(HttpRuntime).Assembly.GetType("System.Web.Hosting.HostingEnvironment");
            if (heType != null && rootVPath != null)
            {
                FieldInfo theHeField = heType.GetField("_theHostingEnvironment", BindingFlags.Static | BindingFlags.NonPublic);
                if (theHeField != null && theHeField.GetValue(null) == null)
                {
                    object he = Activator.CreateInstance(heType, true);
                    FieldInfo avp = heType.GetField("_appVirtualPath", BindingFlags.Instance | BindingFlags.NonPublic);
                    if (avp != null) avp.SetValue(he, rootVPath);
                    FieldInfo appPhys = heType.GetField("_appPhysicalPath", BindingFlags.Instance | BindingFlags.NonPublic);
                    if (appPhys != null) appPhys.SetValue(he, appPath);
                    Type hostType = typeof(HttpRuntime).Assembly.GetType("System.Web.Hosting.SimpleApplicationHost");
                    if (hostType != null)
                    {
                        object appHost = Activator.CreateInstance(hostType, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic, null, new object[] { rootVPath, appPath }, null);
                        FieldInfo appHostField = heType.GetField("_appHost", BindingFlags.Instance | BindingFlags.NonPublic);
                        if (appHostField != null) appHostField.SetValue(he, appHost);
                    }
                    Type wcfmType = typeof(HttpRuntime).Assembly.GetType("System.Web.Configuration.WebConfigurationFileMap");
                    Type vdmType = typeof(HttpRuntime).Assembly.GetType("System.Web.Configuration.VirtualDirectoryMapping");
                    Type umpType = typeof(HttpRuntime).Assembly.GetType("System.Web.Configuration.UserMapPath");
                    if (wcfmType != null && vdmType != null && umpType != null)
                    {
                        object fileMap = Activator.CreateInstance(wcfmType);
                        object vdirs = wcfmType.GetProperty("VirtualDirectories").GetValue(fileMap, null);
                        PropertyInfo noTrailProp = vpType.GetProperty("VirtualPathStringNoTrailingSlash", BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
                        string vdirKey = noTrailProp != null ? (noTrailProp.GetValue(rootVPath, null) as string) : "/";
                        object mapping = Activator.CreateInstance(vdmType, new object[] { appPath, true });
                        vdirs.GetType().GetMethod("Add", new Type[] { typeof(string), vdmType }).Invoke(vdirs, new object[] { vdirKey ?? "/", mapping });
                        object mapPath = Activator.CreateInstance(umpType, BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic, null, new object[] { fileMap }, null);
                        FieldInfo cmpField = heType.GetField("_configMapPath", BindingFlags.Instance | BindingFlags.NonPublic);
                        if (cmpField != null) cmpField.SetValue(he, mapPath);
                        FieldInfo cmp2Field = heType.GetField("_configMapPath2", BindingFlags.Instance | BindingFlags.NonPublic);
                        if (cmp2Field != null) cmp2Field.SetValue(he, mapPath);
                    }
                }
            }
        }
        catch { }
    }

    private static IHttpHandler GetHandler()
    {
        if (_handler != null) return _handler;
        lock (HandlerLock)
        {
            if (_handler == null)
            {
                Type handlerType = Assembly.GetExecutingAssembly().GetType("NoOneAspNetHandler", true);
                _handler = (IHttpHandler)Activator.CreateInstance(handlerType);
            }
            return _handler;
        }
    }

    private static void ProcessAspx(HttpContext context)
    {
        object page = Activator.CreateInstance(_pageType);
        MethodInfo load = _pageType.GetMethod("Page_Load", BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        if (load == null) throw new MissingMethodException(_pageType.FullName, "Page_Load");
        try
        {
            load.Invoke(page, new object[] { page, EventArgs.Empty });
        }
        catch (TargetInvocationException ex)
        {
            if (ex.InnerException != null) throw ex.InnerException;
            throw;
        }
    }

    private static void ProcessAsmx(HttpContext context)
    {
        MethodInfo beginTimeout = typeof(HttpContext).GetMethod("BeginTimeoutPossible", BindingFlags.Instance | BindingFlags.Public | BindingFlags.NonPublic);
        if (beginTimeout != null) beginTimeout.Invoke(context, null);
        object handler;
        try
        {
            handler = _coreGetHandler.Invoke(_handlerFactory, new object[] { _serviceType, context, context.Request, context.Response });
        }
        catch (TargetInvocationException ex)
        {
            if (ex.InnerException != null) throw ex.InnerException;
            throw;
        }
        IHttpHandler httpHandler = handler as IHttpHandler;
        if (httpHandler == null) return;
        try
        {
            httpHandler.ProcessRequest(context);
        }
        catch (TargetInvocationException ex)
        {
            if (ex.InnerException != null) throw ex.InnerException;
            throw;
        }
    }

    private static bool IsThreadAbort(Exception ex)
    {
        while (ex != null)
        {
            if (ex is ThreadAbortException) return true;
            TargetInvocationException wrapped = ex as TargetInvocationException;
            if (wrapped == null) return false;
            ex = wrapped.InnerException;
        }
        return false;
    }

    public static int Main(string[] args)
    {
        string appRoot = Path.GetFullPath(args.Length > 0 ? args[0] : Environment.CurrentDirectory);
        _mode = args.Length > 1 ? args[1] : "ashx";
        string sep = Path.DirectorySeparatorChar.ToString();
        string appPath = appRoot.EndsWith(sep) ? appRoot : (appRoot + sep);
        AppDomain.CurrentDomain.SetData(".appDomain", "*");
        AppDomain.CurrentDomain.SetData(".appId", "noone-ashx-test");
        AppDomain.CurrentDomain.SetData(".appVPath", "/");
        AppDomain.CurrentDomain.SetData(".appPath", appPath);
        InitHttpRuntime(appPath);
        AppDomain.CurrentDomain.AssemblyResolve += ResolveAssembly;
        if (_mode == "aspx" || _mode == "asmx")
        {
            string assemblyPath = Path.GetFullPath(args[2]);
            Assembly generated = Assembly.LoadFrom(assemblyPath);
            if (_mode == "aspx")
            {
                _pageType = generated.GetType("NoOneAspxPage", true);
            }
            else
            {
                _serviceType = generated.GetType("NoOneAsmxService", true);
                _handlerFactory = Activator.CreateInstance(typeof(WebServiceHandlerFactory));
                _coreGetHandler = typeof(WebServiceHandlerFactory).GetMethod("CoreGetHandler", BindingFlags.Instance | BindingFlags.NonPublic);
                if (_coreGetHandler == null) throw new MissingMethodException("WebServiceHandlerFactory", "CoreGetHandler");
            }
        }
        TcpListener listener = new TcpListener(IPAddress.Loopback, 0);
        listener.Start();
        int port = ((IPEndPoint)listener.LocalEndpoint).Port;
        Console.WriteLine("READY:http://127.0.0.1:" + port);
        Console.Out.Flush();
        while (true)
        {
            TcpClient client;
            try { client = listener.AcceptTcpClient(); }
            catch { break; }
            ThreadPool.QueueUserWorkItem(HandleClient, new object[] { client, port, appRoot });
        }
        return 0;
    }

    private static void HandleClient(object state)
    {
        object[] args = (object[])state;
        TcpClient client = (TcpClient)args[0];
        int port = (int)args[1];
        string appRoot = (string)args[2];
        try
        {
            using (client)
            using (NetworkStream stream = client.GetStream())
            {
                client.ReceiveTimeout = 30000;
                client.SendTimeout = 30000;
                HttpRequestData req = ReadRequest(stream);
                if (req == null) return;
                SocketWorkerRequest worker = new SocketWorkerRequest(stream, req, port, appRoot);
                HttpContext ctx = new HttpContext(worker);
                HttpContext.Current = ctx;
                try
                {
                    if (_mode == "ashx") GetHandler().ProcessRequest(ctx);
                    else if (_mode == "aspx") ProcessAspx(ctx);
                    else ProcessAsmx(ctx);
                    ctx.Response.Flush();
                    worker.Finish();
                }
                catch (Exception ex)
                {
                    if (IsThreadAbort(ex))
                    {
                        Thread.ResetAbort();
                        ctx.Response.Flush();
                        worker.Finish();
                    }
                    else
                    {
                        Console.Error.WriteLine("HANDLER_ERROR:" + ex);
                        worker.SendError500();
                    }
                }
                finally
                {
                    HttpContext.Current = null;
                }
            }
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine("CONN_ERROR:" + ex);
        }
    }

    private sealed class HttpRequestData
    {
        public string Method;
        public string RawUrl;
        public string Path;
        public string Query;
        public Dictionary<string, List<string>> Headers = new Dictionary<string, List<string>>(StringComparer.OrdinalIgnoreCase);
        public byte[] Body = new byte[0];
    }

    private static string ReadLine(Stream stream)
    {
        MemoryStream line = new MemoryStream();
        int b;
        while ((b = stream.ReadByte()) != -1)
        {
            if (b == '\n') break;
            if (b != '\r') line.WriteByte((byte)b);
        }
        if (b == -1 && line.Length == 0) return null;
        return Encoding.ASCII.GetString(line.ToArray());
    }

    private static byte[] ReadExactBytes(Stream stream, int count)
    {
        byte[] buf = new byte[count];
        int offset = 0;
        while (offset < count)
        {
            int n = stream.Read(buf, offset, count - offset);
            if (n <= 0) break;
            offset += n;
        }
        if (offset == count) return buf;
        byte[] trimmed = new byte[offset];
        Buffer.BlockCopy(buf, 0, trimmed, 0, offset);
        return trimmed;
    }

    private static byte[] ReadChunkedBody(Stream stream)
    {
        MemoryStream output = new MemoryStream();
        while (true)
        {
            string sizeLine = ReadLine(stream);
            if (sizeLine == null) break;
            int semi = sizeLine.IndexOf(';');
            if (semi >= 0) sizeLine = sizeLine.Substring(0, semi);
            int chunkSize;
            if (!int.TryParse(sizeLine.Trim(), NumberStyles.HexNumber, CultureInfo.InvariantCulture, out chunkSize)) break;
            if (chunkSize == 0)
            {
                while (true)
                {
                    string trailer = ReadLine(stream);
                    if (string.IsNullOrEmpty(trailer)) break;
                }
                break;
            }
            byte[] chunk = ReadExactBytes(stream, chunkSize);
            output.Write(chunk, 0, chunk.Length);
            ReadLine(stream);
        }
        return output.ToArray();
    }

    private static HttpRequestData ReadRequest(Stream stream)
    {
        string requestLine = ReadLine(stream);
        if (string.IsNullOrEmpty(requestLine)) return null;
        string[] parts = requestLine.Split(' ');
        if (parts.Length < 2) return null;
        HttpRequestData req = new HttpRequestData();
        req.Method = parts[0];
        req.RawUrl = parts[1];
        int q = req.RawUrl.IndexOf('?');
        if (q >= 0)
        {
            req.Path = req.RawUrl.Substring(0, q);
            req.Query = req.RawUrl.Substring(q + 1);
        }
        else
        {
            req.Path = req.RawUrl;
            req.Query = "";
        }
        while (true)
        {
            string line = ReadLine(stream);
            if (string.IsNullOrEmpty(line)) break;
            int colon = line.IndexOf(':');
            if (colon <= 0) continue;
            string name = line.Substring(0, colon).Trim();
            string val = line.Substring(colon + 1).Trim();
            List<string> list;
            if (!req.Headers.TryGetValue(name, out list))
            {
                list = new List<string>();
                req.Headers[name] = list;
            }
            list.Add(val);
        }
        List<string> te;
        if (req.Headers.TryGetValue("Transfer-Encoding", out te) && te.Count > 0 && te[0].IndexOf("chunked", StringComparison.OrdinalIgnoreCase) >= 0)
        {
            req.Body = ReadChunkedBody(stream);
        }
        else
        {
            List<string> cl;
            int contentLen = 0;
            if (req.Headers.TryGetValue("Content-Length", out cl) && cl.Count > 0)
            {
                int.TryParse(cl[0], out contentLen);
            }
            if (contentLen > 0) req.Body = ReadExactBytes(stream, contentLen);
        }
        return req;
    }

    private sealed class SocketWorkerRequest : HttpWorkerRequest
    {
        private readonly NetworkStream stream;
        private readonly HttpRequestData req;
        private readonly int port;
        private readonly string appRoot;
        private readonly object writeLock = new object();
        private readonly List<KeyValuePair<string, string>> responseHeaders = new List<KeyValuePair<string, string>>();
        private readonly MemoryStream bufferedBody = new MemoryStream();
        private int statusCode = 200;
        private string statusDescription = "OK";
        private bool headersSent;
        private bool chunkedMode;
        private bool frameworkChunked;
        private bool sawZeroChunk;
        private bool finished;

        public SocketWorkerRequest(NetworkStream stream, HttpRequestData req, int port, string appRoot)
        {
            this.stream = stream;
            this.req = req;
            this.port = port;
            this.appRoot = appRoot;
        }

        public override string GetAppPath() { return "/"; }
        public override string GetAppPathTranslated() { return appRoot; }
        public override string MapPath(string path)
        {
            if (string.IsNullOrEmpty(path)) return appRoot;
            string rel = path.Replace('\\', '/').TrimStart('~', '/');
            return Path.Combine(appRoot, rel.Replace('/', Path.DirectorySeparatorChar));
        }

        public override string GetUriPath() { return req.Path; }
        public override string GetFilePath() { return req.Path; }
        public override string GetFilePathTranslated() { return MapPath(req.Path); }
        public override string GetQueryString() { return req.Query; }
        public override string GetRawUrl() { return req.RawUrl; }
        public override string GetHttpVerbName() { return req.Method; }
        public override string GetHttpVersion() { return "HTTP/1.1"; }
        public override string GetRemoteAddress() { return "127.0.0.1"; }
        public override int GetRemotePort() { return 0; }
        public override string GetLocalAddress() { return "127.0.0.1"; }
        public override int GetLocalPort() { return port; }
        public override string GetServerName() { return "127.0.0.1"; }
        public override string GetServerVariable(string name)
        {
            if (string.Equals(name, "GATEWAY_INTERFACE", StringComparison.OrdinalIgnoreCase)) return "CGI/1.1";
            return base.GetServerVariable(name);
        }

        public override string GetKnownRequestHeader(int index)
        {
            string name = GetKnownRequestHeaderName(index);
            if (name == null) return null;
            List<string> vals;
            if (!req.Headers.TryGetValue(name, out vals) || vals.Count == 0) return null;
            return string.Join(index == HeaderCookie ? "; " : ", ", vals.ToArray());
        }

        public override string[][] GetUnknownRequestHeaders()
        {
            List<string[]> list = new List<string[]>();
            foreach (KeyValuePair<string, List<string>> kv in req.Headers)
            {
                if (GetKnownRequestHeaderIndex(kv.Key) < 0)
                {
                    list.Add(new string[] { kv.Key, string.Join(", ", kv.Value.ToArray()) });
                }
            }
            return list.ToArray();
        }

        public override byte[] GetPreloadedEntityBody() { return req.Body.Length > 0 ? req.Body : null; }
        public override int GetPreloadedEntityBodyLength() { return req.Body.Length; }
        public override int GetTotalEntityBodyLength() { return req.Body.Length; }
        public override bool IsEntireEntityBodyIsPreloaded() { return true; }
        public override int ReadEntityBody(byte[] buffer, int size) { return 0; }
        public override bool HeadersSent() { return headersSent; }

        public override void SendStatus(int statusCode, string statusDescription)
        {
            lock (writeLock)
            {
                this.statusCode = statusCode;
                this.statusDescription = string.IsNullOrEmpty(statusDescription) ? "OK" : statusDescription;
            }
        }

        public override void SendKnownResponseHeader(int index, string value)
        {
            string name = GetKnownResponseHeaderName(index);
            if (name != null) SendUnknownResponseHeader(name, value);
        }

        public override void SendUnknownResponseHeader(string name, string value)
        {
            lock (writeLock)
            {
                if (headersSent) return;
                if (string.Equals(name, "Transfer-Encoding", StringComparison.OrdinalIgnoreCase)
                    && value != null && value.IndexOf("chunked", StringComparison.OrdinalIgnoreCase) >= 0)
                {
                    frameworkChunked = true;
                }
                responseHeaders.Add(new KeyValuePair<string, string>(name, value ?? ""));
            }
        }

        private static bool EndsWithZeroChunk(byte[] data, int length)
        {
            return length >= 5
                && data[length - 5] == (byte)'0'
                && data[length - 4] == (byte)'\r'
                && data[length - 3] == (byte)'\n'
                && data[length - 2] == (byte)'\r'
                && data[length - 1] == (byte)'\n';
        }

        public override void SendResponseFromMemory(byte[] data, int length)
        {
            if (data == null || length <= 0) return;
            lock (writeLock)
            {
                if (frameworkChunked && EndsWithZeroChunk(data, length))
                {
                    sawZeroChunk = true;
                }
                if (headersSent)
                {
                    if (chunkedMode) WriteChunk(data, 0, length);
                    else stream.Write(data, 0, length);
                    stream.Flush();
                }
                else
                {
                    bufferedBody.Write(data, 0, length);
                }
            }
        }

        public override void SendResponseFromMemory(IntPtr data, int length)
        {
            if (data == IntPtr.Zero || length <= 0) return;
            byte[] copy = new byte[length];
            Marshal.Copy(data, copy, 0, length);
            SendResponseFromMemory(copy, length);
        }

        public override void SendResponseFromFile(string filename, long offset, long length) { }
        public override void SendResponseFromFile(IntPtr handle, long offset, long length) { }

        public override void FlushResponse(bool finalFlush)
        {
            lock (writeLock)
            {
                if (finished) return;
                if (!headersSent)
                {
                    bool hasCL = false;
                    foreach (KeyValuePair<string, string> kv in responseHeaders)
                    {
                        if (string.Equals(kv.Key, "Content-Length", StringComparison.OrdinalIgnoreCase))
                        {
                            hasCL = true;
                            break;
                        }
                    }
                    chunkedMode = !frameworkChunked && !finalFlush && !hasCL;
                    StringBuilder sb = new StringBuilder();
                    sb.Append("HTTP/1.1 ").Append(statusCode).Append(' ').Append(statusDescription).Append("\r\n");
                    foreach (KeyValuePair<string, string> kv in responseHeaders)
                    {
                        if ((chunkedMode || frameworkChunked) && string.Equals(kv.Key, "Content-Length", StringComparison.OrdinalIgnoreCase)) continue;
                        if (string.Equals(kv.Key, "Transfer-Encoding", StringComparison.OrdinalIgnoreCase)) continue;
                        if (string.Equals(kv.Key, "Connection", StringComparison.OrdinalIgnoreCase)) continue;
                        sb.Append(kv.Key).Append(": ").Append(kv.Value).Append("\r\n");
                    }
                    if (chunkedMode || frameworkChunked) sb.Append("Transfer-Encoding: chunked\r\n");
                    else if (!hasCL) sb.Append("Content-Length: ").Append(bufferedBody.Length).Append("\r\n");
                    sb.Append("Connection: close\r\n\r\n");
                    byte[] headBytes = Encoding.ASCII.GetBytes(sb.ToString());
                    stream.Write(headBytes, 0, headBytes.Length);
                    headersSent = true;
                    if (bufferedBody.Length > 0)
                    {
                        byte[] pending = bufferedBody.ToArray();
                        bufferedBody.SetLength(0);
                        if (chunkedMode) WriteChunk(pending, 0, pending.Length);
                        else stream.Write(pending, 0, pending.Length);
                    }
                }
                if (finalFlush)
                {
                    if (chunkedMode || (frameworkChunked && !sawZeroChunk))
                    {
                        byte[] end = Encoding.ASCII.GetBytes("0\r\n\r\n");
                        stream.Write(end, 0, end.Length);
                    }
                    finished = true;
                }
                stream.Flush();
            }
        }

        public override void EndOfRequest()
        {
            Finish();
        }

        public void Finish()
        {
            FlushResponse(true);
        }

        public void SendError500()
        {
            lock (writeLock)
            {
                if (headersSent) return;
                byte[] resp = Encoding.ASCII.GetBytes("HTTP/1.1 500 Internal Server Error\r\nContent-Length: 0\r\nConnection: close\r\n\r\n");
                try { stream.Write(resp, 0, resp.Length); stream.Flush(); } catch { }
                headersSent = true;
                finished = true;
            }
        }

        private void WriteChunk(byte[] data, int offset, int count)
        {
            byte[] prefix = Encoding.ASCII.GetBytes(count.ToString("x", CultureInfo.InvariantCulture) + "\r\n");
            stream.Write(prefix, 0, prefix.Length);
            stream.Write(data, offset, count);
            stream.WriteByte((byte)'\r');
            stream.WriteByte((byte)'\n');
        }
    }
}
`

func stripDotNetDirectives(content string) string {
	var kept []string
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<%@") && strings.HasSuffix(trimmed, "%>") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

func aspxSourceToPageClass(content string) string {
	imports := []string{"System", "System.Web", "System.Web.UI"}
	seen := map[string]bool{"System": true, "System.Web": true, "System.Web.UI": true}
	var scriptLines []string
	inScript := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "<%@") && strings.HasSuffix(trimmed, "%>") {
			if !strings.HasPrefix(trimmed, "<%@ Import Namespace=\"") {
				continue
			}
			rest := strings.TrimPrefix(trimmed, "<%@ Import Namespace=\"")
			if end := strings.Index(rest, `"`); end > 0 {
				namespace := rest[:end]
				if !seen[namespace] {
					seen[namespace] = true
					imports = append(imports, namespace)
				}
			}
			continue
		}
		if !inScript {
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "<script") && strings.Contains(lower, "runat=\"server\"") {
				inScript = true
			}
			continue
		}
		if strings.Contains(strings.ToLower(trimmed), "</script>") {
			inScript = false
			continue
		}
		scriptLines = append(scriptLines, line)
	}
	var b strings.Builder
	for _, namespace := range imports {
		b.WriteString("using " + namespace + ";\n")
	}
	b.WriteString("public sealed class NoOneAspxPage : Page\n{\n")
	for _, line := range scriptLines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString("}\n")
	return b.String()
}

func startMonoDotNetHost(t *testing.T, ctx context.Context, tc ashxRuntimeToolchain, mode, content string, extraEnv []string, appRoot string) *monoAshxHost {
	t.Helper()
	tmpDir := t.TempDir()
	hostCS := filepath.Join(tmpDir, "MonoAshxHost.cs")
	exePath := filepath.Join(tmpDir, "MonoAshxHost.exe")
	if err := os.WriteFile(hostCS, []byte(monoAshxHostProgram), 0o600); err != nil {
		t.Fatal(err)
	}
	suffix := ""
	assemblyPath := ""
	switch mode {
	case "ashx":
		lineEnd := strings.IndexByte(content, '\n')
		if lineEnd < 0 {
			t.Fatal("ASHX has no directive line")
		}
		handlerCS := filepath.Join(tmpDir, "AshxHandler.cs")
		if err := os.WriteFile(handlerCS, []byte(content[lineEnd+1:]), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := tc.buildCommand(ctx, exePath, handlerCS, hostCS).CombinedOutput(); err != nil {
			t.Fatalf("%s build ASHX host failed: %v\n%s", tc.name, err, out)
		}
		suffix = "/noone.ashx"
	case "aspx":
		pageCS := filepath.Join(tmpDir, "NoOneAspxPage.cs")
		pageDLL := filepath.Join(tmpDir, "NoOneAspxPage.dll")
		if err := os.WriteFile(pageCS, []byte(aspxSourceToPageClass(content)), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := tc.buildLibraryCommand(ctx, pageDLL, pageCS).CombinedOutput(); err != nil {
			t.Fatalf("%s build ASPX page failed: %v\n%s", tc.name, err, out)
		}
		if out, err := tc.buildCommand(ctx, exePath, hostCS).CombinedOutput(); err != nil {
			t.Fatalf("%s build ASPX host failed: %v\n%s", tc.name, err, out)
		}
		suffix = "/noone.aspx"
		assemblyPath = pageDLL
	case "asmx":
		serviceCS := filepath.Join(tmpDir, "NoOneAsmxService.cs")
		serviceDLL := filepath.Join(tmpDir, "NoOneAsmxService.dll")
		if err := os.WriteFile(serviceCS, []byte(stripDotNetDirectives(content)), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := tc.buildLibraryCommand(ctx, serviceDLL, serviceCS).CombinedOutput(); err != nil {
			t.Fatalf("%s build ASMX service failed: %v\n%s", tc.name, err, out)
		}
		if out, err := tc.buildCommand(ctx, exePath, hostCS).CombinedOutput(); err != nil {
			t.Fatalf("%s build ASMX host failed: %v\n%s", tc.name, err, out)
		}
		suffix = "/noone.asmx"
		assemblyPath = serviceDLL
	default:
		t.Fatalf("unsupported mono host mode %q", mode)
	}
	if appRoot == "" {
		appRoot = tmpDir
	}
	if resolved, err := filepath.EvalSymlinks(appRoot); err == nil && resolved != "" {
		appRoot = resolved
	}
	if muxPath := os.Getenv("NOONE_DOTNET_MUX_DLL"); muxPath != "" {
		muxDLL, err := os.ReadFile(muxPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmpDir, "NoOneMuxEngine.dll"), muxDLL, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runArgs := []string{appRoot}
	if assemblyPath != "" {
		runArgs = append(runArgs, mode, assemblyPath)
	}
	cmd := tc.runCommand(ctx, exePath, runArgs...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	host := &monoAshxHost{stderr: &syncBuffer{}}
	cmd.Stderr = host.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var waitOnce sync.Once
	t.Cleanup(func() {
		waitOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	})
	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("mono %s host did not become ready: line=%q err=%v stderr=%s", mode, line, err, host.stderr)
	}
	host.baseURL = strings.TrimSpace(strings.TrimPrefix(line, "READY:")) + suffix
	return host
}

func startMonoAshxHost(t *testing.T, ctx context.Context, tc ashxRuntimeToolchain, ashxContent string, extraEnv []string, appRoot string) *monoAshxHost {
	return startMonoDotNetHost(t, ctx, tc, "ashx", ashxContent, extraEnv, appRoot)
}

func TestDotNetGeneratedIisAshxMonoIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping mono/netfx ASHX integration test in -short mode")
	}
	tc := resolveAshxRuntimeToolchain(t)
	psk := bytes.Repeat([]byte{0x27}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	tp := dotnetProfileForTest(t)
	generated := GenerateDotNetAshxWithTrafficProfile(
		hex.EncodeToString(psk),
		"mono-integration",
		hex.EncodeToString(siteBaseID[:]),
		tp,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host := startMonoAshxHost(t, ctx, tc, generated.Content, nil, "")

	cfg := carrier.EndpointConfig{
		Endpoint:       host.baseURL,
		TLSVerify:      true,
		TrafficProfile: &tp,
		Timeout:        10 * time.Second,
		Keys:           keys,
		EndpointID:     envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
	}

	t.Run("unary_handshake", func(t *testing.T) {
		unary, err := carrier.NewUnaryHTTPCarrier(cfg)
		if err != nil {
			t.Fatal(err)
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		traceID, err := envelope.NewTraceID()
		if err != nil {
			t.Fatal(err)
		}
		handshakePayload, err := ntlv.EncodeMap(map[string]any{"ver": 2})
		if err != nil {
			t.Fatal(err)
		}
		frame, err := envelope.PackFrame(keys, envelope.Header{
			Mode:       envelope.ModeHandshake,
			EndpointID: cfg.EndpointID,
			Nonce:      nonce,
			TraceID:    traceID,
		}, handshakePayload)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := unary.Exchange(ctx, frame)
		if err != nil {
			t.Fatalf("Mono ASHX unary handshake failed: %v (stderr=%s)", err, host.stderr)
		}
		_, plain, err := envelope.UnpackFrame(keys, resp, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			t.Fatalf("Mono ASHX unary unpack: %v", err)
		}
		decoded, err := ntlv.DecodeMap(plain)
		if err != nil {
			t.Fatalf("Mono ASHX decode handshake: %v", err)
		}
		if status, _ := ntlv.GetString(decoded, "status"); status != "ok" {
			t.Fatalf("Mono ASHX handshake status = %q (%v)", status, decoded)
		}
	})

	t.Run("http_duplex_echo", func(t *testing.T) {
		dotNetTestStage(t, ctx, cfg, "dotnet_ashx")
		duplex, err := carrier.NewHTTPDuplexCarrier(cfg)
		if err != nil {
			t.Fatal(err)
		}
		transport, err := duplex.Dial(ctx)
		if err != nil {
			t.Fatalf("Mono ASHX HTTPDuplex dial failed: %v (stderr=%s)", err, host.stderr)
		}
		sess, err := mux.NewSession(transport, mux.Config{
			Role:       mux.RoleClient,
			Keys:       keys,
			EndpointID: cfg.EndpointID,
		})
		if err != nil {
			_ = transport.Close()
			t.Fatal(err)
		}
		defer func() {
			_ = sess.Close()
			dotNetTestUnaryRPC(t, ctx, cfg, envelope.ModeUnaryRPC, map[string]any{"op": "transport_unstage"})
		}()
		stream, err := sess.OpenStream(ctx, "echo", map[string]any{})
		if err != nil {
			t.Fatalf("Mono ASHX open echo stream failed: %v (stderr=%s)", err, host.stderr)
		}
		payload := bytes.Repeat([]byte("mono-ashx-duplex-"), 8192)
		if _, err := stream.Write(payload); err != nil {
			t.Fatalf("Mono ASHX write stream failed: %v (stderr=%s)", err, host.stderr)
		}
		if err := stream.CloseWrite(); err != nil {
			t.Fatalf("Mono ASHX close write failed: %v (stderr=%s)", err, host.stderr)
		}
		got, err := io.ReadAll(stream)
		if err != nil {
			t.Fatalf("Mono ASHX read stream failed: %v (stderr=%s)", err, host.stderr)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("Mono ASHX echo mismatch: got %d bytes, want %d", len(got), len(payload))
		}
	})

	t.Run("session_plugins_and_env_probe", func(t *testing.T) {
		manager := session.NewManager()
		defer manager.Close()
		endpoint, err := manager.RegisterSite(session.SiteSpec{
			SiteID:         "mono-ashx-site",
			SiteBaseID:     siteBaseID,
			PSK:            psk,
			Endpoint:       host.baseURL,
			TrafficProfile: &tp,
			Timeout:        15 * time.Second,
		})
		if err != nil {
			t.Fatalf("RegisterSite: %v", err)
		}
		dotNetTestStage(t, ctx, cfg, "dotnet_ashx")
		caps, err := endpoint.Capabilities(ctx)
		if err != nil {
			t.Fatalf("Capabilities: %v (stderr=%s)", err, host.stderr)
		}
		if caps.Runtime.Language != "dotnet" || !caps.Capabilities.MemoryResident || !caps.Capabilities.StreamStaged || caps.Capabilities.HostTrack != "dotnet_ashx" {
			t.Fatalf("unexpected Mono ASHX capabilities: %+v", caps)
		}
		if _, err := endpoint.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
			t.Fatalf("Mono ASHX transport stage: %v (stderr=%s)", err, host.stderr)
		}
		probe, err := endpoint.CallAPI(ctx, "sys.env_probe", nil)
		if err != nil {
			t.Fatalf("sys.env_probe: %v (stderr=%s)", err, host.stderr)
		}
		if _, ok := ntlv.GetMap(probe, "runtime"); !ok {
			t.Fatalf("sys.env_probe missing runtime map: %v", probe)
		}

		diagDLL, _, err := assets.DiagPluginArtifact("dotnet")
		if err != nil {
			t.Fatal(err)
		}
		diagRes, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:  diag.DiagPluginID,
			PluginVer: diag.DiagPluginVersion,
			Payload:   diagDLL,
			Args:      map[string]any{"scope": "basic"},
		})
		if err != nil || !diagRes.OK {
			t.Fatalf("Mono ASHX diag.sys_info failed: %+v err=%v (stderr=%s)", diagRes, err, host.stderr)
		}
		if snap, _ := ntlv.GetString(diagRes.Data, "data"); !strings.Contains(snap, `"language":"dotnet"`) {
			t.Fatalf("Mono ASHX diag snapshot mismatch: %q", snap)
		}

		tempDir := t.TempDir()
		samplePath := filepath.Join(tempDir, "mono-sample.txt")
		if err := os.WriteFile(samplePath, []byte("hello-mono-ashx"), 0o600); err != nil {
			t.Fatal(err)
		}
		fsDLL, _, err := assets.FsManagerPluginArtifact("dotnet")
		if err != nil {
			t.Fatal(err)
		}
		fsRes, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:  "fs.manager",
			PluginVer: "1.1.0",
			Payload:   fsDLL,
			Args:      map[string]any{"action": "read", "path": samplePath, "offset": int64(0), "limit": int64(64)},
		})
		if err != nil || !fsRes.OK {
			t.Fatalf("Mono ASHX fs.manager failed: %+v err=%v (stderr=%s)", fsRes, err, host.stderr)
		}
		if content, _ := ntlv.GetBytes(fsRes.Data, "content"); string(content) != "hello-mono-ashx" {
			t.Fatalf("Mono ASHX fs.manager content = %q", string(content))
		}

		cmdDLL, _, err := assets.CmdExecPluginArtifact("dotnet")
		if err != nil {
			t.Fatal(err)
		}
		cmdRes, err := endpoint.InvokePlugin(ctx, session.PluginExecRequest{
			PluginID:  "cmd.exec",
			PluginVer: "1.0.0",
			Payload:   cmdDLL,
			Args:      map[string]any{"cmd": "echo mono-cmd-ok", "cwd": tempDir, "timeout_ms": int64(5000)},
		})
		if err != nil || !cmdRes.OK {
			t.Fatalf("Mono ASHX cmd.exec failed: %+v err=%v (stderr=%s)", cmdRes, err, host.stderr)
		}
		if stdout, _ := ntlv.GetString(cmdRes.Data, "stdout"); !strings.Contains(stdout, "mono-cmd-ok") {
			t.Fatalf("Mono ASHX cmd.exec stdout = %q (%v)", stdout, cmdRes.Data)
		}

		stream, err := endpoint.OpenStream(ctx, "echo", map[string]any{})
		if err != nil {
			t.Fatalf("Mono ASHX session OpenStream failed: %v (stderr=%s)", err, host.stderr)
		}
		defer stream.Close()
		if got := endpoint.ActiveTransport(); got != handshake.TransportHTTPDuplex {
			t.Fatalf("Mono ASHX active transport = %q, want %q", got, handshake.TransportHTTPDuplex)
		}
		if _, err := stream.Write([]byte("session-mono-stream")); err != nil {
			t.Fatalf("Mono ASHX session stream write: %v", err)
		}
		if err := stream.CloseWrite(); err != nil {
			t.Fatalf("Mono ASHX session stream closeWrite: %v", err)
		}
		echoed, err := io.ReadAll(stream)
		if err != nil || string(echoed) != "session-mono-stream" {
			t.Fatalf("Mono ASHX session stream echo = %q err=%v", string(echoed), err)
		}
	})

	t.Run("negative_checks", func(t *testing.T) {
		plain, err := ntlv.EncodeMap(map[string]any{"op": "duplex_up", "channel": "00000000000000000000000000000000", "frames": []any{}})
		if err != nil {
			t.Fatal(err)
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		traceID, err := envelope.NewTraceID()
		if err != nil {
			t.Fatal(err)
		}
		wire, err := envelope.PackFrame(keys, envelope.Header{Mode: envelope.ModeUnaryRPC, Flags: envelope.FlagDuplex, EndpointID: cfg.EndpointID, Nonce: nonce, TraceID: traceID}, plain)
		if err != nil {
			t.Fatal(err)
		}
		request, err := (traffic.HTTPFrameCodec{Profile: tp}).EncodeRequest(wire, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		unknownUp, err := http.NewRequestWithContext(ctx, request.Method, host.baseURL, bytes.NewReader(request.Body))
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range request.Headers {
			unknownUp.Header.Set(name, value)
		}
		for name, value := range request.Cookies {
			unknownUp.AddCookie(&http.Cookie{Name: name, Value: value})
		}
		query := unknownUp.URL.Query()
		for name, value := range request.Query {
			query.Set(name, value)
		}
		unknownUp.URL.RawQuery = query.Encode()
		upResp, err := http.DefaultClient.Do(unknownUp)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(upResp.Body)
		_ = upResp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := tp.Response.FallbackStatus
		if wantStatus == 0 {
			wantStatus = http.StatusOK
		}
		if upResp.StatusCode != wantStatus || string(body) != tp.Response.FallbackBody {
			t.Fatalf("unknown in-band uplink fallback = (%d, %q), want (%d, %q) (stderr=%s)", upResp.StatusCode, body, wantStatus, tp.Response.FallbackBody, host.stderr)
		}
	})
}

func assertDotNetUnaryOnlyHost(
	t *testing.T,
	ctx context.Context,
	host *monoAshxHost,
	cfg carrier.EndpointConfig,
	psk []byte,
	siteBaseID [envelope.SiteBaseIDSize]byte,
	tp traffic.TrafficProfile,
	hostTrack string,
) {
	t.Helper()
	dotNetTestUnaryRPC(t, ctx, cfg, envelope.ModeHandshake, map[string]any{"ver": 2})

	manager := session.NewManager()
	defer manager.Close()
	endpoint, err := manager.RegisterSite(session.SiteSpec{
		SiteID:         "mono-" + hostTrack + "-site",
		SiteBaseID:     siteBaseID,
		PSK:            psk,
		Endpoint:       host.baseURL,
		TrafficProfile: &tp,
		Timeout:        15 * time.Second,
	})
	if err != nil {
		t.Fatalf("%s RegisterSite: %v", hostTrack, err)
	}
	caps, err := endpoint.Capabilities(ctx)
	if err != nil {
		t.Fatalf("%s Capabilities: %v (stderr=%s)", hostTrack, err, host.stderr)
	}
	if caps.Runtime.Language != "dotnet" ||
		!caps.Capabilities.MemoryResident ||
		caps.Capabilities.ChunkedStreaming ||
		caps.Capabilities.StreamStaged ||
		caps.Capabilities.WebSocketUpgrade ||
		caps.Capabilities.HTTP2Trailers ||
		caps.Capabilities.HostTrack != hostTrack {
		t.Fatalf("unexpected %s capabilities: %+v", hostTrack, caps)
	}

	staged := dotNetTestUnaryCall(t, ctx, cfg, envelope.ModeUnaryRPC, map[string]any{"op": "transport_stage"})
	if status, _ := ntlv.GetString(staged, "status"); status != "error" {
		t.Fatalf("%s transport_stage status = %q, want error (%v)", hostTrack, status, staged)
	}
	if code, _ := ntlv.GetString(staged, "error_code"); code != session.ErrCodeCapabilityUnsupported {
		t.Fatalf("%s transport_stage error_code = %q, want %q", hostTrack, code, session.ErrCodeCapabilityUnsupported)
	}

	mode, err := endpoint.UpgradeTransport(ctx, handshake.TransportHTTPDuplex)
	if err == nil {
		t.Fatalf("%s UpgradeTransport unexpectedly succeeded with %q", hostTrack, mode)
	}
	var sessionErr *session.SessionError
	if !errors.As(err, &sessionErr) || sessionErr.Code != session.ErrCodeStreamUnsupported {
		t.Fatalf("%s UpgradeTransport error = %v, want %s", hostTrack, err, session.ErrCodeStreamUnsupported)
	}
	if mode != handshake.TransportUnaryHTTP {
		t.Fatalf("%s UpgradeTransport mode = %q, want %q", hostTrack, mode, handshake.TransportUnaryHTTP)
	}
}

func TestDotNetGeneratedIisAspxMonoIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping mono/netfx ASPX integration test in -short mode")
	}
	tc := resolveAshxRuntimeToolchain(t)
	psk := bytes.Repeat([]byte{0x37}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	tp := hookBuiltinTrafficProfileForTest(t, "nnep-json-api-v1")
	generated := GenerateDotNetAspxWithTrafficProfile(
		hex.EncodeToString(psk),
		"mono-aspx-integration",
		hex.EncodeToString(siteBaseID[:]),
		tp,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host := startMonoDotNetHost(t, ctx, tc, "aspx", generated.Content, nil, "")
	cfg := carrier.EndpointConfig{
		Endpoint:       host.baseURL,
		TLSVerify:      true,
		TrafficProfile: &tp,
		Timeout:        10 * time.Second,
		Keys:           keys,
		EndpointID:     envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
	}

	t.Run("unary_bootstrap_and_capabilities", func(t *testing.T) {
		assertDotNetUnaryOnlyHost(t, ctx, host, cfg, psk, siteBaseID, tp, "dotnet_webforms")
	})

	t.Run("fallback_get", func(t *testing.T) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, host.baseURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("Mono ASPX fallback GET failed: %v (stderr=%s)", err, host.stderr)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := tp.Response.FallbackStatus
		if wantStatus == 0 {
			wantStatus = http.StatusOK
		}
		if resp.StatusCode != wantStatus || resp.Header.Get("Content-Type") != tp.Response.FallbackContentType || string(body) != tp.Response.FallbackBody {
			t.Fatalf("Mono ASPX fallback = (%d, %q, %q), want (%d, %q, %q) (stderr=%s)",
				resp.StatusCode, resp.Header.Get("Content-Type"), body,
				wantStatus, tp.Response.FallbackContentType, tp.Response.FallbackBody, host.stderr)
		}
	})
}

func TestDotNetGeneratedIisAsmxMonoIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping mono/netfx ASMX integration test in -short mode")
	}
	tc := resolveAshxRuntimeToolchain(t)
	psk := bytes.Repeat([]byte{0x53}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}
	tp := hookBuiltinTrafficProfileForTest(t, "nnep-soap-v1")
	generated := GenerateDotNetAsmxWithTrafficProfile(
		hex.EncodeToString(psk),
		"mono-asmx-integration",
		hex.EncodeToString(siteBaseID[:]),
		tp,
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host := startMonoDotNetHost(t, ctx, tc, "asmx", generated.Content, nil, "")
	cfg := carrier.EndpointConfig{
		Endpoint:       host.baseURL,
		TLSVerify:      true,
		TrafficProfile: &tp,
		Timeout:        10 * time.Second,
		Keys:           keys,
		EndpointID:     envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
	}

	t.Run("unary_bootstrap_and_capabilities", func(t *testing.T) {
		assertDotNetUnaryOnlyHost(t, ctx, host, cfg, psk, siteBaseID, tp, "dotnet_asmx")
	})

	t.Run("soap_fallback", func(t *testing.T) {
		const requestBody = `<?xml version="1.0" encoding="utf-8"?><soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/"><soap:Body><Execute xmlns="http://tempuri.org/"><payload>not-base64!</payload></Execute></soap:Body></soap:Envelope>`
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, host.baseURL, strings.NewReader(requestBody))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "text/xml; charset=utf-8")
		request.Header.Set("SOAPAction", `"http://tempuri.org/Execute"`)
		resp, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("Mono ASMX fallback POST failed: %v (stderr=%s)", err, host.stderr)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := tp.Response.FallbackStatus
		if wantStatus == 0 {
			wantStatus = http.StatusOK
		}
		if resp.StatusCode != wantStatus || resp.Header.Get("Content-Type") != tp.Response.FallbackContentType || string(body) != tp.Response.FallbackBody {
			t.Fatalf("Mono ASMX fallback = (%d, %q, %q), want (%d, %q, %q) (stderr=%s)",
				resp.StatusCode, resp.Header.Get("Content-Type"), body,
				wantStatus, tp.Response.FallbackContentType, tp.Response.FallbackBody, host.stderr)
		}
	})
}

func TestDotNetStaticAshxMonoIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping mono/netfx static ASHX integration test in -short mode")
	}
	tc := resolveAshxRuntimeToolchain(t)
	ashxBytes, err := os.ReadFile(filepath.Join("..", "..", "..", "connectors", "dotnet", "NoOneConnector.ashx"))
	if err != nil {
		t.Fatal(err)
	}
	connectorDLL, err := dotNetTestConnectorArtifact()
	if err != nil {
		t.Fatal(err)
	}
	appRoot := t.TempDir()
	binDir := filepath.Join(appRoot, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "NoOneConnector.dll"), connectorDLL, 0o600); err != nil {
		t.Fatal(err)
	}
	psk := bytes.Repeat([]byte{0x42}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host := startMonoAshxHost(t, ctx, tc, string(ashxBytes), []string{
		"NOONE_PSK_HEX=" + hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX=" + hex.EncodeToString(siteBaseID[:]),
	}, appRoot)

	manager := session.NewManager()
	defer manager.Close()
	endpoint, err := manager.RegisterSite(session.SiteSpec{
		SiteID:     "mono-static-ashx",
		SiteBaseID: siteBaseID,
		PSK:        psk,
		Endpoint:   host.baseURL,
		Timeout:    15 * time.Second,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	caps, err := endpoint.Capabilities(ctx)
	if err != nil {
		t.Fatalf("static ASHX Capabilities failed: %v (stderr=%s)", err, host.stderr)
	}
	if caps.Runtime.Language != "dotnet" || !caps.Capabilities.ChunkedStreaming || caps.Capabilities.StreamStaged || caps.Capabilities.HostTrack != "dotnet_ashx" {
		t.Fatalf("unexpected static ASHX capabilities: %+v", caps)
	}
	if os.Getenv("NOONE_DOTNET_MUX_DLL") != "" {
		keys, err := envelope.DeriveKeys(psk, siteBaseID)
		if err != nil {
			t.Fatal(err)
		}
		cfg := carrier.EndpointConfig{
			Endpoint: host.baseURL, TLSVerify: true, Timeout: 10 * time.Second, Keys: keys,
			EndpointID: envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{}),
		}
		dotNetTestStage(t, ctx, cfg, "dotnet_ashx")
		dotNetTestUnaryRPC(t, ctx, cfg, envelope.ModeHandshake, map[string]any{"ver": 2})
	}
	if _, err := endpoint.UpgradeTransport(ctx, handshake.TransportHTTPDuplex); err != nil {
		t.Fatalf("static ASHX transport stage: %v (stderr=%s)", err, host.stderr)
	}
	stream, err := endpoint.OpenStream(ctx, "echo", map[string]any{})
	if err != nil {
		t.Fatalf("static ASHX OpenStream failed: %v (stderr=%s)", err, host.stderr)
	}
	defer stream.Close()
	if got := endpoint.ActiveTransport(); got != handshake.TransportHTTPDuplex {
		t.Fatalf("static ASHX active transport = %q, want %q", got, handshake.TransportHTTPDuplex)
	}
	payload := bytes.Repeat([]byte("static-ashx-mono-"), 4096)
	if _, err := stream.Write(payload); err != nil {
		t.Fatalf("static ASHX stream write: %v", err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatalf("static ASHX stream closeWrite: %v", err)
	}
	got, err := io.ReadAll(stream)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("static ASHX stream echo mismatch: len=%d want=%d err=%v", len(got), len(payload), err)
	}
}
