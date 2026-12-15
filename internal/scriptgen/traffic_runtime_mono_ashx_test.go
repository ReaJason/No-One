package scriptgen

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

func wrapAshxInNamespace(t *testing.T, content, namespace string) string {
	t.Helper()
	lineEnd := strings.IndexByte(content, '\n')
	if lineEnd < 0 {
		t.Fatal("generated ASHX has no directive line")
	}
	body := content[lineEnd+1:]
	classIdx := strings.Index(body, "public sealed class NoOneAspNetHandler")
	if classIdx < 0 {
		t.Fatal("generated ASHX missing NoOneAspNetHandler class declaration")
	}
	return body[:classIdx] + "namespace " + namespace + "\n{\n" + body[classIdx:] + "\n}\n"
}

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

func (tc ashxRuntimeToolchain) buildCommand(exePath string, sources ...string) *exec.Cmd {
	if tc.isWindows {
		args := append([]string{"/nologo", "/langversion:3", "/r:System.Web.dll", "/out:" + exePath}, sources...)
		return exec.Command(tc.compiler, args...)
	}
	args := append([]string{"-langversion:3", "-r:System.Web.dll", "-out:" + exePath}, sources...)
	return exec.Command(tc.compiler, args...)
}

func (tc ashxRuntimeToolchain) runCommand(ctx context.Context, exePath string, args ...string) *exec.Cmd {
	if tc.runner == "" {
		return exec.CommandContext(ctx, exePath, args...)
	}
	fullArgs := append([]string{exePath}, args...)
	return exec.CommandContext(ctx, tc.runner, fullArgs...)
}

func TestDotNetIisAshxMonoRealRuntimeEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping mono/netfx iis-ashx runtime test in -short mode")
	}
	tc := resolveAshxRuntimeToolchain(t)

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	_, keys := runtimeTestIdentity(t, pskHex)
	profiles := append(traffic.BuiltinTrafficProfiles(), customHexEnvelopeProfile(t))
	tmpDir := t.TempDir()

	sourceFiles := make([]string, 0, len(profiles)+1)
	var registerLines strings.Builder
	for i, tp := range profiles {
		gen, err := GenerateWithTrafficProfile("dotnet", "iis-ashx", pskHex, &tp)
		if err != nil {
			t.Fatalf("GenerateWithTrafficProfile(dotnet/iis-ashx, %s): %v", tp.ID, err)
		}
		ns := fmt.Sprintf("NoOneAshxP%d", i)
		csPath := filepath.Join(tmpDir, fmt.Sprintf("NoOneAshx%d.cs", i))
		if err := os.WriteFile(csPath, []byte(wrapAshxInNamespace(t, gen.Content, ns)), 0o600); err != nil {
			t.Fatal(err)
		}
		sourceFiles = append(sourceFiles, csPath)
		fmt.Fprintf(&registerLines, "        Handlers[\"/p%d\"] = new %s.NoOneAspNetHandler();\n", i, ns)
	}

	routerCS := fmt.Sprintf(`using System;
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

public sealed class MonoAshxRouterHost
{
    private static readonly Dictionary<string, IHttpHandler> Handlers = new Dictionary<string, IHttpHandler>(StringComparer.Ordinal);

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
                appIdField.SetValue(runtime, "noone-ashx-router");
            FieldInfo appVPathField = rtType.GetField("_appDomainAppVPath", BindingFlags.Instance | BindingFlags.NonPublic);
            if (appVPathField != null && appVPathField.GetValue(runtime) == null)
            {
                Type vpType = typeof(HttpRuntime).Assembly.GetType("System.Web.VirtualPath");
                if (vpType != null)
                {
                    MethodInfo create = vpType.GetMethod("Create", BindingFlags.Static | BindingFlags.Public | BindingFlags.NonPublic, null, new Type[] { typeof(string) }, null);
                    if (create != null) appVPathField.SetValue(runtime, create.Invoke(null, new object[] { "/" }));
                }
            }
        }
        catch { }
    }

    public static int Main(string[] args)
    {
        string appRoot = Path.GetFullPath(args.Length > 0 ? args[0] : Environment.CurrentDirectory);
        string sep = Path.DirectorySeparatorChar.ToString();
        string appPath = appRoot.EndsWith(sep) ? appRoot : (appRoot + sep);
        AppDomain.CurrentDomain.SetData(".appDomain", "*");
        AppDomain.CurrentDomain.SetData(".appId", "noone-ashx-router");
        AppDomain.CurrentDomain.SetData(".appVPath", "/");
        AppDomain.CurrentDomain.SetData(".appPath", appPath);
        InitHttpRuntime(appPath);
%s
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
            ThreadPool.QueueUserWorkItem(HandleClient, new object[] { client, port });
        }
        return 0;
    }

    private static void HandleClient(object state)
    {
        object[] args = (object[])state;
        TcpClient client = (TcpClient)args[0];
        int port = (int)args[1];
        try
        {
            using (client)
            using (NetworkStream stream = client.GetStream())
            {
                client.ReceiveTimeout = 30000;
                client.SendTimeout = 30000;
                HttpRequestData req = ReadRequest(stream);
                if (req == null) return;
                IHttpHandler handler;
                if (!Handlers.TryGetValue(req.Path, out handler))
                {
                    byte[] nf = Encoding.ASCII.GetBytes("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n");
                    stream.Write(nf, 0, nf.Length);
                    stream.Flush();
                    return;
                }
                SocketWorkerRequest worker = new SocketWorkerRequest(stream, req, port);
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

        public SocketWorkerRequest(NetworkStream stream, HttpRequestData req, int port)
        {
            this.stream = stream;
            this.req = req;
            this.port = port;
        }

        public override string GetUriPath() { return req.Path; }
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
`, registerLines.String())

	routerPath := filepath.Join(tmpDir, "MonoAshxRouterHost.cs")
	if err := os.WriteFile(routerPath, []byte(routerCS), 0o600); err != nil {
		t.Fatal(err)
	}
	sourceFiles = append(sourceFiles, routerPath)

	exePath := filepath.Join(tmpDir, "MonoAshxRouterHost.exe")
	if out, err := tc.buildCommand(exePath, sourceFiles...).CombinedOutput(); err != nil {
		t.Fatalf("%s build iis-ashx router failed: %v\n%s", tc.name, err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	appRoot := tmpDir
	if resolved, err := filepath.EvalSymlinks(appRoot); err == nil && resolved != "" {
		appRoot = resolved
	}
	cmd := tc.runCommand(ctx, exePath, appRoot)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mono iis-ashx router: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("mono iis-ashx router failed to become ready: line=%q err=%v stderr=%s", line, err, stderr.String())
	}
	baseURL := strings.TrimSpace(strings.TrimPrefix(line, "READY:"))

	jsonIdx := -1
	hexIdx := -1
	for i, tp := range profiles {
		if tp.ID == "nnep-json-api-v1" {
			jsonIdx = i
		}
		if tp.ID == "custom-hex-envelope-v1" {
			hexIdx = i
		}
		t.Run("ping_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("%s/p%d", baseURL, i)
			rt, err := pingRuntime(ctx, pskHex, ep, tp, 10*time.Second)
			if err != nil {
				t.Fatalf("Mono iis-ashx Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
			if !strings.Contains(strings.ToLower(rt), "dotnet") && !strings.Contains(strings.ToLower(rt), ".net") {
				t.Fatalf("unexpected dotnet runtime string %q", rt)
			}
		})
	}

	largeData := deterministicPayload(envelope.MaxFramePayloadBytes - 4096)
	for _, idx := range []int{jsonIdx, hexIdx} {
		tp := profiles[idx]
		t.Run("large_echo_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("%s/p%d", baseURL, idx)
			if err := roundTripEchoFrame(ctx, keys, ep, tp, largeData); err != nil {
				t.Fatalf("Mono iis-ashx near-1MiB echo (%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
		})
	}

	t.Run("fallback_and_malformed_query", func(t *testing.T) {
		tp := profiles[jsonIdx]
		jsonEP := fmt.Sprintf("%s/p%d", baseURL, jsonIdx)
		wantStatus := tp.Response.FallbackStatus
		if wantStatus == 0 {
			wantStatus = http.StatusOK
		}
		resp, err := http.Post(jsonEP+"?bad=%ZZ&good=1", "application/json", strings.NewReader(`{"normal":"mono-business"}`))
		if err != nil {
			t.Fatalf("mono iis-ashx fallback POST: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != wantStatus || string(body) != tp.Response.FallbackBody {
			t.Fatalf("mono iis-ashx fallback = (%d, %q), want (%d, %q)", resp.StatusCode, string(body), wantStatus, tp.Response.FallbackBody)
		}
	})
}
