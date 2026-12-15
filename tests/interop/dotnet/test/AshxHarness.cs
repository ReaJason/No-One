using System;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Web;

public static class AshxHarness
{
    private static object _connector;
    private static object _handler;
    private static Type _handlerType;
    private static MethodInfo _encode;
    private static MethodInfo _decode;

    private static void Require(bool condition, string message)
    {
        if (!condition) throw new InvalidOperationException(message);
    }

    private static HttpContext Process(byte[] body)
    {
        var context = new HttpContext { Request = new HttpRequest { HttpMethod = "POST", InputStream = new MemoryStream(body) } };
        _handlerType.GetMethod("ProcessRequest").Invoke(_handler, new object[] { context });
        return context;
    }

    private static Dictionary<string, object> Call(Dictionary<string, object> request)
    {
        int mode = request.ContainsKey("ver") ? 1 : 0;
        byte[] body = (byte[])_encode.Invoke(null, new object[] { request });
        var context = Process(TestWire.Pack(_connector, mode, body, 0, 0));
        byte[] response = ((MemoryStream)context.Response.OutputStream).ToArray();
        return (Dictionary<string, object>)_decode.Invoke(null, new object[] { TestWire.Unpack(_connector, response, mode, 0, 0) });
    }

    public static int Main(string[] args)
    {
        try
        {
            Environment.SetEnvironmentVariable("NOONE_PSK_HEX", new string('0', 64));
            Environment.SetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX", null);
            Environment.SetEnvironmentVariable("NOONE_TEST_CONNECTOR_PATH", Path.GetFullPath(args[0]));
            _handlerType = typeof(NoOneAspNetHandler);
            _handler = Activator.CreateInstance(_handlerType);
            _connector = _handlerType.GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
            Require(_connector != null, "default ASHX connector is null");
            _encode = _connector.GetType().GetMethod("EncodeMap");
            _decode = _connector.GetType().GetMethod("DecodeMap");
            byte[] site = (byte[])_connector.GetType().GetField("_siteBaseId", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(_connector);
            byte[] psk = new byte[32];
            byte[] identity = new byte[40];
            Buffer.BlockCopy(Encoding.ASCII.GetBytes("NNEP2-EP"), 0, identity, 0, 8);
            Buffer.BlockCopy(psk, 0, identity, 8, psk.Length);
            byte[] expected;
            using (SHA256 sha = SHA256.Create()) expected = sha.ComputeHash(identity);
            for (int i = 0; i < site.Length; i++) Require(site[i] == expected[i], "default site identity mismatch");
            Require((string)Call(new Dictionary<string, object> { { "op", "ping" } })["status"] == "ok", "ASHX unary request failed");
            Require(Process(new byte[0]).Response.StatusCode == 400, "ASHX empty unary status");
            Require(Process(new byte[1048649]).Response.StatusCode == 400, "ASHX oversized unary status");

            byte[] mux = File.ReadAllBytes(args[1]);
            byte[] digest;
            using (SHA256 sha = SHA256.Create()) digest = sha.ComputeHash(mux);
            var staged = Call(new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", mux }, { "mux_sha256", digest } });
            Require((string)staged["status"] == "ok", "ASHX transport stage failed");
            Require(Process(TestWire.Pack(_connector, 0, (byte[])_encode.Invoke(null, new object[] { new Dictionary<string, object> { { "op", "duplex_up" }, { "channel", "0123456789abcdef0123456789abcdef" }, { "frames", new List<object>() } } }), 0, 0, 0x40)).Response.OutputStream.Length == 0, "ASHX unknown channel acknowledgement absent");

            byte[] handshake = TestWire.Pack(_connector, 0, (byte[])_encode.Invoke(null, new object[] { new Dictionary<string, object> { { "op", "duplex_down" }, { "channel", "0123456789abcdef0123456789abcdef" } } }), 0, 0, 0x40);
            var downlink = new HttpContext { Request = new HttpRequest { HttpMethod = "POST", InputStream = new MemoryStream(handshake) } };
            Exception[] downlinkError = new Exception[1];
            Thread thread = new Thread(delegate()
            {
                try { _handlerType.GetMethod("ProcessRequest").Invoke(_handler, new object[] { downlink }); }
                catch (Exception ex) { downlinkError[0] = ex; }
            });
            thread.IsBackground = true;
            thread.Start();
            string channel = "0123456789abcdef0123456789abcdef";
            for (int i = 0; i < 500 && downlink.Response.Headers["Content-Type"] == null && thread.IsAlive; i++) Thread.Sleep(10);
            Require(downlink.Response.Headers["Content-Type"] == "text/event-stream" && downlink.Response.StatusCode == 200, "ASHX in-band downlink negotiation failed", downlinkError[0]);
            Require(downlink.Response.Headers["X-NNEP-Channel"] == null, "ASHX custom channel header absent");

            Require(Process(new byte[] { 0, 0 }).Response.StatusCode == 400, "ASHX truncated frame status");
            var upControl = new Dictionary<string, object> { { "op", "duplex_up" }, { "channel", channel }, { "frames", new List<object>() } };
            var uplink = Process(TestWire.Pack(_connector, 0, (byte[])_encode.Invoke(null, new object[] { upControl }), 0, 0, 0x40));
            byte[] acknowledgement = ((MemoryStream)uplink.Response.OutputStream).ToArray();
            Require(acknowledgement.Length >= 72 && acknowledgement[3] == 0x41, "ASHX in-band encrypted acknowledgement");
            Require((string)((Dictionary<string, object>)_decode.Invoke(null, new object[] { TestWire.Unpack(_connector, acknowledgement, 0, 0, 0) }))["status"] == "ok", "ASHX in-band acknowledgement status");
            var unstaged = Call(new Dictionary<string, object> { { "op", "transport_unstage" } });
            Require((string)unstaged["status"] == "ok", "ASHX transport unstage failed");
            Require(thread.Join(5000), "ASHX downlink did not close during unstage");
            Require(downlinkError[0] == null, "ASHX downlink processing failed", downlinkError[0]);
            Console.WriteLine("Verified real ASHX identity, bounded Unary, in-band HTTPDuplex SSE, encrypted acknowledgement and channel close");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
    }

    private static void Require(bool condition, string message, Exception inner)
    {
        if (!condition) throw new InvalidOperationException(message, inner);
    }
}
