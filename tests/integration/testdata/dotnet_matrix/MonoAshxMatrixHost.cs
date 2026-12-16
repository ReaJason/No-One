using System;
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

public sealed class MonoAshxMatrixHost
{
    private sealed class LoadedHandler
    {
        public DateTime Mtime;
        public IHttpHandler Handler;
    }

    private static readonly object HandlerLock = new object();
    private static readonly Dictionary<string, LoadedHandler> Handlers = new Dictionary<string, LoadedHandler>(StringComparer.OrdinalIgnoreCase);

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
                appIdField.SetValue(runtime, "noone-mono-matrix");
        }
        catch { }
    }

    private static IHttpHandler ResolveHandler(string deployDir, string path)
    {
        if (string.IsNullOrEmpty(path) || !path.EndsWith(".ashx", StringComparison.OrdinalIgnoreCase)) return null;
        string name = Path.GetFileName(path);
        if (string.IsNullOrEmpty(name) || name.IndexOf("..", StringComparison.Ordinal) >= 0) return null;
        string dllPath = Path.Combine(deployDir, name + ".dll");
        if (!File.Exists(dllPath)) return null;
        DateTime mtime = File.GetLastWriteTimeUtc(dllPath);
        lock (HandlerLock)
        {
            LoadedHandler existing;
            if (Handlers.TryGetValue(name, out existing) && existing.Mtime == mtime) return existing.Handler;
            byte[] bytes = File.ReadAllBytes(dllPath);
            Assembly asm = Assembly.Load(bytes);
            Type t = asm.GetType("NoOneAspNetHandler", true);
            IHttpHandler instance = (IHttpHandler)Activator.CreateInstance(t);
            Handlers[name] = new LoadedHandler { Mtime = mtime, Handler = instance };
            return instance;
        }
    }

    public static int Main(string[] args)
    {
        string appRoot = Path.GetFullPath(args.Length > 0 ? args[0] : "/opt/noone-mono");
        string deployDir = Path.Combine(appRoot, "deploy");
        Directory.CreateDirectory(deployDir);
        string sep = Path.DirectorySeparatorChar.ToString();
        string appPath = appRoot.EndsWith(sep) ? appRoot : (appRoot + sep);
        AppDomain.CurrentDomain.SetData(".appDomain", "*");
        AppDomain.CurrentDomain.SetData(".appId", "noone-mono-matrix");
        AppDomain.CurrentDomain.SetData(".appVPath", "/");
        AppDomain.CurrentDomain.SetData(".appPath", appPath);
        InitHttpRuntime(appPath);

        int port = 8080;
        TcpListener listener = new TcpListener(IPAddress.Any, port);
        listener.Start();
        Console.WriteLine("READY:http://0.0.0.0:" + port);
        Console.Out.Flush();
        while (true)
        {
            TcpClient client;
            try { client = listener.AcceptTcpClient(); }
            catch { break; }
            ThreadPool.QueueUserWorkItem(HandleClient, new object[] { client, port, appRoot, deployDir });
        }
        return 0;
    }

    private static void HandleClient(object state)
    {
        object[] args = (object[])state;
        TcpClient client = (TcpClient)args[0];
        int port = (int)args[1];
        string appRoot = (string)args[2];
        string deployDir = (string)args[3];
        try
        {
            using (client)
            using (NetworkStream stream = client.GetStream())
            {
                client.ReceiveTimeout = 60000;
                client.SendTimeout = 60000;
                HttpRequestData req = ReadRequest(stream);
                if (req == null) return;
                if (string.Equals(req.Path, "/business", StringComparison.OrdinalIgnoreCase) || req.Path == "/")
                {
                    WriteJson(stream, 200, "{\"business_ok\":true,\"runtime\":\"mono\",\"clr_version\":\"" + Environment.Version + "\"}");
                    return;
                }
                IHttpHandler handler = ResolveHandler(deployDir, req.Path);
                if (handler == null)
                {
                    WriteJson(stream, 404, "{\"error\":\"not_found\"}");
                    return;
                }
                SocketWorkerRequest worker = new SocketWorkerRequest(stream, req, port, appRoot);
                HttpContext ctx = new HttpContext(worker);
                HttpContext.Current = ctx;
                try
                {
                    handler.ProcessRequest(ctx);
                    ctx.Response.Flush();
                    worker.Finish();
                }
                catch (Exception ex)
                {
                    Console.Error.WriteLine("HANDLER_ERROR:" + ex);
                    worker.SendError500();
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

    private static void WriteJson(NetworkStream stream, int statusCode, string body)
    {
        byte[] payload = Encoding.UTF8.GetBytes(body);
        string statusText = statusCode == 200 ? "OK" : "Not Found";
        string head = "HTTP/1.1 " + statusCode + " " + statusText + "\r\nContent-Type: application/json; charset=utf-8\r\nContent-Length: " + payload.Length + "\r\nConnection: close\r\n\r\n";
        byte[] headBytes = Encoding.ASCII.GetBytes(head);
        stream.Write(headBytes, 0, headBytes.Length);
        stream.Write(payload, 0, payload.Length);
        stream.Flush();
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

        public override void EndOfRequest() { Finish(); }

        public void Finish() { FlushResponse(true); }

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
