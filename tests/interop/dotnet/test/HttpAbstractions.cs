using System;
using System.Collections.Generic;
using System.Collections.Specialized;
using System.IO;
using System.Net.WebSockets;
using System.Text;
using System.Threading.Tasks;

namespace System.Web.WebSockets
{
    public sealed class AspNetWebSocketContext
    {
        public WebSocket WebSocket { get; set; }
        public NameValueCollection Headers { get; } = new NameValueCollection();
    }
}

namespace System.Web
{
    public interface IHttpHandler
    {
        bool IsReusable { get; }
        void ProcessRequest(HttpContext context);
    }

    public sealed class HeaderDictionary : Dictionary<string, string>
    {
        public new string this[string name]
        {
            get { string value; return TryGetValue(name, out value) ? value : null; }
            set { base[name] = value; }
        }
        public string[] GetValues(string name)
        {
            string value;
            return TryGetValue(name, out value) ? new string[] { value } : null;
        }
    }

    public sealed class HttpRequest
    {
        public string HttpMethod;
        public string ContentType;
        public string Path;
        public Uri Url;
        public Stream InputStream;
        public int ContentLength
        {
            get { return InputStream == null ? 0 : (int)(InputStream.Length - InputStream.Position); }
        }
        public readonly HeaderDictionary Headers = new HeaderDictionary();
    }

    public sealed class HttpResponse
    {
        public string ContentType;
        public string Charset;
        public int StatusCode;
        public bool BufferOutput;
        public readonly Stream OutputStream = new MemoryStream();
        public readonly HeaderDictionary Headers = new HeaderDictionary();
        public void Clear()
        {
            ((MemoryStream)OutputStream).SetLength(0);
            Headers.Clear();
            StatusCode = 200;
            ContentType = null;
        }
        public void AppendHeader(string name, string value) { Headers[name] = value; }
        public void AddHeader(string name, string value) { Headers[name] = value; }
        public void Write(string value)
        {
            byte[] bytes = Encoding.UTF8.GetBytes(value ?? "");
            OutputStream.Write(bytes, 0, bytes.Length);
        }
        public void Flush() { OutputStream.Flush(); }
    }

    public sealed class HttpServerUtility
    {
        public string MapPath(string path) { return Environment.GetEnvironmentVariable("NOONE_TEST_CONNECTOR_PATH"); }
    }

    public sealed class HttpContext
    {
        public static HttpContext Current = new HttpContext();
        public HttpRequest Request = new HttpRequest();
        public HttpResponse Response = new HttpResponse();
        public readonly HttpServerUtility Server = new HttpServerUtility();
        public bool IsWebSocketRequest;
        public Func<WebSockets.AspNetWebSocketContext, Task> AcceptedWebSocketHandler;
        public void AcceptWebSocketRequest(Func<WebSockets.AspNetWebSocketContext, Task> userFunc)
        {
            AcceptedWebSocketHandler = userFunc;
        }
    }
}
