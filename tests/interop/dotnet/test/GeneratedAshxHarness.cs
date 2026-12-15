using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web;

public static class GeneratedAshxHarness
{
    private static List<byte[]> Frames(Stream output)
    {
        string stream = Encoding.UTF8.GetString(((MemoryStream)output).ToArray());
        var frames = new List<byte[]>();
        string[] events = stream.Replace("\r\n", "\n").Split(new string[] { "\n\n" }, StringSplitOptions.None);
        foreach (string item in events)
        {
            var data = new StringBuilder();
            foreach (string line in item.Split('\n')) if (line.StartsWith("data:", StringComparison.Ordinal))
            {
                if (data.Length > 0) data.Append('\n');
                data.Append(line.Substring(5).TrimStart(' '));
            }
            if (data.Length == 0) continue;
            string payload = data.ToString();
            const string marker = "\"data\":\"";
            int start = payload.IndexOf(marker, StringComparison.Ordinal);
            int end = start < 0 ? -1 : payload.LastIndexOf("\"}", StringComparison.Ordinal);
            string encoded = start >= 0 && end > start ? payload.Substring(start + marker.Length, end - start - marker.Length) : payload;
            encoded = encoded.Replace('-', '+').Replace('_', '/');
            frames.Add(Convert.FromBase64String(encoded + new string('=', (4 - encoded.Length % 4) % 4)));
        }
        return frames;
    }

    private static string WaitDownlink(object bridge, HttpResponse response, Task downlink)
    {
        Type endpointType = bridge.GetType().GetNestedType("DuplexEndpoint", BindingFlags.NonPublic);
        FieldInfo muxChannel = endpointType.GetField("MuxChannel");
        for (int attempt = 0; attempt < 500; attempt++)
        {
            if (downlink.IsCompleted) downlink.GetAwaiter().GetResult();
            if (response.Headers["Content-Type"] == "text/event-stream")
            {
                if (response.Headers["X-NNEP-Channel"] != null) throw new InvalidOperationException("generated ASHX emitted a custom channel header");
                var endpoints = (IDictionary)bridge.GetType().GetField("_endpoints", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(bridge);
                lock (endpoints)
                {
                    object endpoint;
                    if (endpoints.Contains("0123456789abcdef0123456789abcdef")) { endpoint = endpoints["0123456789abcdef0123456789abcdef"]; if (muxChannel.GetValue(endpoint) is string) return (string)muxChannel.GetValue(endpoint); }
                }
            }
            Thread.Sleep(10);
        }
        throw new InvalidOperationException("generated ASHX downlink did not start");
    }

    private static void Write32(byte[] target, int offset, int value)
    {
        target[offset] = (byte)(value >> 24); target[offset + 1] = (byte)(value >> 16); target[offset + 2] = (byte)(value >> 8); target[offset + 3] = (byte)value;
    }

    private static byte[] BootstrapPack(byte[] plain, byte[] nonce)
    {
        byte[] psk = new byte[32];
        byte[] site = new byte[12];
        for (int i = 0; i < site.Length; i++) site[i] = 1;
        byte[] root;
        using (var hmac = new HMACSHA256(site)) root = hmac.ComputeHash(psk);
        byte[] magic, encryption, authentication;
        using (var hmac = new HMACSHA256(root)) magic = hmac.ComputeHash(Encoding.ASCII.GetBytes("nnep2/magic\u0001"));
        using (var hmac = new HMACSHA256(root)) encryption = hmac.ComputeHash(Encoding.ASCII.GetBytes("nnep2/c2e/enc\u0001"));
        using (var hmac = new HMACSHA256(root)) authentication = hmac.ComputeHash(Encoding.ASCII.GetBytes("nnep2/c2e/mac\u0001"));
        byte[] wire = new byte[plain.Length + 72];
        wire[0] = magic[0]; wire[1] = magic[1]; wire[2] = 0x20; wire[3] = 0x20;
        Buffer.BlockCopy(site, 0, wire, 4, site.Length);
        Buffer.BlockCopy(nonce, 0, wire, 20, nonce.Length);
        Write32(wire, 52, plain.Length);
        MethodInfo crypto = null;
        foreach (MethodInfo candidate in typeof(NoOneAspNetHandler).GetMethods(BindingFlags.Static | BindingFlags.NonPublic))
        {
            ParameterInfo[] parameters = candidate.GetParameters();
            if (candidate.ReturnType != typeof(byte[]) || parameters.Length != 6) continue;
            if (parameters[0].ParameterType == typeof(byte[]) && parameters[1].ParameterType == typeof(uint) && parameters[2].ParameterType == typeof(byte[]) && parameters[3].ParameterType == typeof(byte[]) && parameters[4].ParameterType == typeof(int) && parameters[5].ParameterType == typeof(int)) { crypto = candidate; break; }
        }
        if (crypto == null) throw new InvalidOperationException("bootstrap crypto method not found");
        byte[] encrypted = crypto.Invoke(null, new object[] { encryption, 1U, nonce, plain, 0, plain.Length }) as byte[];
        if (encrypted == null) throw new InvalidOperationException("bootstrap crypto output missing");
        Buffer.BlockCopy(encrypted, 0, wire, 56, plain.Length);
        byte[] tag;
        using (var hmac = new HMACSHA256(authentication)) tag = hmac.ComputeHash(wire, 0, wire.Length - 16);
        Buffer.BlockCopy(tag, 0, wire, wire.Length - 16, 16);
        return wire;
    }

    private static void LoadConnector(NoOneAspNetHandler handler, byte[] raw)
    {
        byte[] digest;
        using (SHA256 sha = SHA256.Create()) digest = sha.ComputeHash(raw);
        int chunkSize = 16384;
        int chunks = (raw.Length + chunkSize - 1) / chunkSize;
        for (int index = 0; index < chunks; index++)
        {
            int length = Math.Min(chunkSize, raw.Length - index * chunkSize);
            byte[] plain = new byte[56 + length];
            Buffer.BlockCopy(new byte[] { 78, 78, 66, 83, 1, 1 }, 0, plain, 0, 6);
            plain[8] = 0x61;
            plain[16] = (byte)(index >> 8); plain[17] = (byte)index;
            plain[18] = (byte)(chunks >> 8); plain[19] = (byte)chunks;
            Write32(plain, 20, raw.Length);
            Buffer.BlockCopy(digest, 0, plain, 24, digest.Length);
            Buffer.BlockCopy(raw, index * chunkSize, plain, 56, length);
            byte[] nonce = new byte[12];
            using (RandomNumberGenerator random = RandomNumberGenerator.Create()) random.GetBytes(nonce);
            Write32(nonce, 0, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
            var context = new HttpContext();
            context.Request.HttpMethod = "POST";
            context.Request.ContentType = "application/octet-stream";
            context.Request.InputStream = new MemoryStream(BootstrapPack(plain, nonce));
            handler.ProcessRequest(context);
            byte[] ack = ((MemoryStream)context.Response.OutputStream).ToArray();
            if (ack.Length != 80 || ack[3] != 0x21 || context.Response.StatusCode != 200) throw new InvalidOperationException("generated ASHX connector bootstrap failed at chunk " + index);
        }
    }

    public static int Main(string[] args)
    {
        try
        {
            var handler = new NoOneAspNetHandler();
            LoadConnector(handler, File.ReadAllBytes(Environment.GetEnvironmentVariable("NOONE_TEST_CONNECTOR_PATH") ?? Path.GetFullPath(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "../../../../../../../../../internal/assets/dist/NoOneConnector.dll"))));
            object connector = typeof(NoOneAspNetHandler).GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
            MethodInfo encode = connector.GetType().GetMethod("EncodeMap");
            MethodInfo decode = connector.GetType().GetMethod("DecodeMap");
            var initialContext = new HttpContext();
            initialContext.Request.HttpMethod = "POST";
            initialContext.Request.ContentType = "application/octet-stream";
            initialContext.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 1, (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "ver", 2 } } }), 0, 0));
            handler.ProcessRequest(initialContext);
            var initial = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ((MemoryStream)initialContext.Response.OutputStream).ToArray(), 1, 0, 0) });
            var capabilities = (Dictionary<string, object>)initial["capabilities"];
            if ((bool)capabilities["stream_staged"] || (string)capabilities["host_track"] != "dotnet_ashx") throw new InvalidOperationException("generated ASHX initial capability mismatch");
            byte[] mux = File.ReadAllBytes(args.Length > 0 && !string.IsNullOrEmpty(args[0]) ? args[0] : Path.GetFullPath(Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "../../../../../../../../../internal/assets/dist/mux/NoOneMuxEngine.dll")));
            byte[] digest;
            using (SHA256 sha = SHA256.Create()) digest = sha.ComputeHash(mux);
            var stage = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", mux }, { "mux_sha256", digest } };
            var stageContext = new HttpContext();
            stageContext.Request.HttpMethod = "POST";
            stageContext.Request.ContentType = "application/octet-stream";
            stageContext.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { stage }), 0, 0));
            handler.ProcessRequest(stageContext);
            var staged = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ((MemoryStream)stageContext.Response.OutputStream).ToArray(), 0, 0, 0) });
            if ((string)staged["status"] != "ok" || !(bool)staged["stream_staged"]) throw new InvalidOperationException("generated ASHX transport stage failed");
            byte[] handshake = TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "op", "duplex_down" }, { "channel", "0123456789abcdef0123456789abcdef" } } }), 0, 0, 0x40);
            var down = new HttpContext();
            down.Request.HttpMethod = "POST";
            down.Request.ContentType = "application/octet-stream";
            down.Request.InputStream = new MemoryStream(handshake);
            Task downlink = Task.Run(() =>
            {
                HttpContext.Current = down;
                handler.ProcessRequest(down);
            });
            object bridge = typeof(NoOneAspNetHandler).GetField("_streamBridge", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
            string muxSession = WaitDownlink(bridge, down.Response, downlink);
            string channel = "0123456789abcdef0123456789abcdef";

            var open = new Dictionary<string, object> { { "target", "echo" }, { "args", new Dictionary<string, object>() } };
            byte[] openWire = TestWire.Pack(connector, 2, (byte[])encode.Invoke(null, new object[] { open }), 1, 1);
            byte[] dataWire = TestWire.Pack(connector, 3, Encoding.ASCII.GetBytes("generated-ashx"), 1, 2);
            byte[] closeWire = TestWire.Pack(connector, 5, new byte[0], 1, 3);
            var up = new HttpContext();
            up.Request.HttpMethod = "POST";
            up.Request.ContentType = "application/octet-stream";
            var upControl = new Dictionary<string, object> { { "op", "duplex_up" }, { "channel", channel }, { "frames", new List<object> { openWire, dataWire, closeWire } } };
            up.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { upControl }), 0, 0, 0x40));
            HttpContext.Current = up;
            handler.ProcessRequest(up);
            byte[] ack = ((MemoryStream)up.Response.OutputStream).ToArray();
            if (up.Response.StatusCode != 200 || ack.Length < 72 || ack[3] != 0x41) throw new InvalidOperationException("generated ASHX uplink rejected valid frames");
            var ackStatus = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ack, 0, 0, 0) });
            if ((string)ackStatus["status"] != "ok") throw new InvalidOperationException("generated ASHX encrypted acknowledgement failed");

            bool echoed = false;
            bool closed = false;
            foreach (byte[] frame in Frames(down.Response.OutputStream))
            {
                if ((frame[2] & 15) == 3 && frame[51] == 1)
                {
                    byte[] payload = TestWire.Unpack(connector, frame, 3, 1, 1);
                    if (Encoding.ASCII.GetString(payload) == "generated-ashx") echoed = true;
                }
                if ((frame[2] & 15) == 5 && frame[51] == 1) closed = true;
            }
            if (!echoed || !closed) throw new InvalidOperationException("generated ASHX did not relay echo and close frames: " + Encoding.UTF8.GetString(((MemoryStream)down.Response.OutputStream).ToArray()));
            if (!connector.Equals(new object[] { "mux_close", muxSession })) throw new InvalidOperationException("generated ASHX mux close failed");
            if (!downlink.Wait(2000)) throw new InvalidOperationException("generated ASHX downlink did not stop");
            Console.WriteLine("Verified generated ASHX HTTPDuplex handshake, uplink, downlink and close");
            return 0;
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine(ex);
            return 2;
        }
    }
}
