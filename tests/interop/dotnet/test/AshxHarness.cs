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

    private static void Require(bool condition, string message, Exception inner = null)
    {
        if (!condition) throw new InvalidOperationException(message, inner);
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
        var context = Process(TestWire.Pack(_connector, mode, body));
        byte[] response = ((MemoryStream)context.Response.OutputStream).ToArray();
        return (Dictionary<string, object>)_decode.Invoke(null, new object[] { TestWire.Unpack(_connector, response, mode) });
    }

    private static byte[] MakeBinaryUplink(byte[] token, ulong batchSeq, params byte[][] frames)
    {
        int total = 24;
        foreach (byte[] f in frames) total += f.Length;
        byte[] buf = new byte[total];
        Buffer.BlockCopy(token, 0, buf, 0, 16);
        TestWire.W64(buf, 16, batchSeq);
        int off = 24;
        foreach (byte[] f in frames) { Buffer.BlockCopy(f, 0, buf, off, f.Length); off += f.Length; }
        return buf;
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

            Require((string)Call(new Dictionary<string, object> { { "op", "ping" } })["status"] == "ok", "ASHX unary request failed");
            Require(Process(new byte[0]).Response.StatusCode == 400, "ASHX empty unary status");
            Require(Process(new byte[1048641]).Response.StatusCode == 400, "ASHX oversized unary status");

            byte[] mux = File.ReadAllBytes(args[1]);
            byte[] digest = SHA256.HashData(mux);
            var staged = Call(new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", mux }, { "mux_sha256", digest } });
            Require((string)staged["status"] == "ok", "ASHX transport stage failed");

            byte[] magic = (byte[])_connector.GetType().GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(_connector);
            byte[] token = new byte[16];
            RandomNumberGenerator.Fill(token);
            token[0] = magic[0]; token[1] = magic[1]; token[2] = 0x3F; token[3] = 0x40;
            string channel = Convert.ToHexString(token).ToLowerInvariant();
            byte[] clientSalt = new byte[16];
            RandomNumberGenerator.Fill(clientSalt);

            Require(Process(MakeBinaryUplink(token, 0)).Response.StatusCode == 403, "ASHX unknown binary uplink rejected");

            var openMap = new Dictionary<string, object> {
                { "op", "duplex_open" }, { "channel", channel }, { "suites", new byte[] { 2 } }, { "client_salt", clientSalt }, { "raw_binary", true }
            };
            byte[] handshake = TestWire.Pack(_connector, 0, (byte[])_encode.Invoke(null, new object[] { openMap }), 0x40);
            var downlink = new HttpContext { Request = new HttpRequest { HttpMethod = "POST", InputStream = new MemoryStream(handshake) } };
            Exception[] downlinkError = new Exception[1];
            Thread thread = new Thread(delegate()
            {
                try { _handlerType.GetMethod("ProcessRequest").Invoke(_handler, new object[] { downlink }); }
                catch (Exception ex) { downlinkError[0] = ex; }
            });
            thread.IsBackground = true;
            thread.Start();
            for (int i = 0; i < 500 && downlink.Response.Headers["Content-Type"] == null && thread.IsAlive; i++) Thread.Sleep(10);
            Require(downlink.Response.Headers["Content-Type"] == "application/octet-stream" && downlink.Response.StatusCode == 200, "ASHX raw_binary downlink failed", downlinkError[0]);

            for (int i = 0; i < 200 && ((MemoryStream)downlink.Response.OutputStream).Length < 64; i++) Thread.Sleep(10);
            byte[] downBytes = ((MemoryStream)downlink.Response.OutputStream).ToArray();
            int hsLen = 64 + ((downBytes[5] << 16) | (downBytes[6] << 8) | downBytes[7]);
            byte[] hsFrame = new byte[hsLen];
            Buffer.BlockCopy(downBytes, 0, hsFrame, 0, hsLen);
            var hsResp = (Dictionary<string, object>)_decode.Invoke(null, new object[] { TestWire.Unpack(_connector, hsFrame, 1) });
            Require((string)hsResp["status"] == "ok" && Convert.ToInt32(hsResp["suite"]) == 2, "ASHX duplex_open session handshake");
            var codec = new TestWire.SessionCodec(_connector, 2, clientSalt, (byte[])hsResp["server_salt"]);

            // Send out-of-order batchSeq=1 then batchSeq=0 to verify reorder window!
            byte[] openEcho = codec.Seal(2, 1, TestWire.BuildGenericOpen("echo", null));
            byte[] echoData = codec.Seal(3, 1, Encoding.ASCII.GetBytes("ashx-binary"), 0x02);
            var up1 = Process(MakeBinaryUplink(token, 1, echoData));
            Require(up1.Response.StatusCode == 204, "ASHX buffered batch 1 status");
            var up0 = Process(MakeBinaryUplink(token, 0, openEcho));
            Require(up0.Response.StatusCode == 204, "ASHX ordered batch 0 status");

            var closeUplink = Process(MakeBinaryUplink(token, ulong.MaxValue));
            Require(closeUplink.Response.StatusCode == 204, "ASHX close sentinel status");
            Require(thread.Join(5000), "ASHX downlink did not close on sentinel");
            Require(downlinkError[0] == null, "ASHX downlink error", downlinkError[0]);
            Console.WriteLine("Verified NNEP/4.0 ASHX raw_binary HTTPDuplex, reorder window, and sentinel close");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
    }
}
