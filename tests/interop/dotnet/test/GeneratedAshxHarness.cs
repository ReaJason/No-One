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
    private static void Write32(byte[] target, int offset, int value)
    {
        target[offset] = (byte)(value >> 24); target[offset + 1] = (byte)(value >> 16); target[offset + 2] = (byte)(value >> 8); target[offset + 3] = (byte)value;
    }

    private static byte[] BootstrapPack(byte[] plain, byte[] nonce)
    {
        byte[] psk = new byte[32];
        byte[] site = new byte[12];
        for (int i = 0; i < site.Length; i++) site[i] = 1;
        byte[] root = HMACSHA256.HashData(site, psk);
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/magic\u0001"))[..2];
        byte[] encKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/enc\u0001"))[..16];
        byte[] macKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/mac\u0001"));
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(outer);
        byte[] inner = new byte[48 + plain.Length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x50; inner[3] = 0x20; inner[4] = 2;
        TestWire.W24(inner, 5, plain.Length);
        Buffer.BlockCopy(site, 0, inner, 8, site.Length);
        Buffer.BlockCopy(nonce, 0, inner, 24, nonce.Length);
        Buffer.BlockCopy(plain, 0, inner, 48, plain.Length);
        byte[] aad = TestWire.BuildImplicitAAD(0x50, 0, 2, inner.Length, outer);
        byte[] ct = TestWire.AesCtrXor(encKey, outer, inner, 0, inner.Length);
        byte[] macInput = new byte[aad.Length + ct.Length];
        Buffer.BlockCopy(aad, 0, macInput, 0, aad.Length);
        Buffer.BlockCopy(ct, 0, macInput, aad.Length, ct.Length);
        byte[] wire = new byte[12 + ct.Length + 16];
        Buffer.BlockCopy(outer, 0, wire, 0, 12);
        Buffer.BlockCopy(ct, 0, wire, 12, ct.Length);
        byte[] tag = HMACSHA256.HashData(macKey, macInput);
        Buffer.BlockCopy(tag, 0, wire, 12 + ct.Length, 16);
        return wire;
    }

    private static void LoadConnector(NoOneAspNetHandler handler, byte[] raw)
    {
        byte[] digest = SHA256.HashData(raw);
        int chunkSize = 16384;
        int chunks = (raw.Length + chunkSize - 1) / chunkSize;
        for (int index = 0; index < chunks; index++)
        {
            int length = Math.Min(chunkSize, raw.Length - index * chunkSize);
            byte[] plain = new byte[56 + length];
            Buffer.BlockCopy(new byte[] { 78, 78, 66, 83, 5, 1 }, 0, plain, 0, 6);
            plain[8] = 0x61;
            plain[16] = (byte)(index >> 8); plain[17] = (byte)index;
            plain[18] = (byte)(chunks >> 8); plain[19] = (byte)chunks;
            Write32(plain, 20, raw.Length);
            Buffer.BlockCopy(digest, 0, plain, 24, digest.Length);
            Buffer.BlockCopy(raw, index * chunkSize, plain, 56, length);
            byte[] nonce = new byte[12];
            RandomNumberGenerator.Fill(nonce);
            Write32(nonce, 0, (int)DateTimeOffset.UtcNow.ToUnixTimeSeconds());
            var context = new HttpContext();
            context.Request.HttpMethod = "POST";
            context.Request.ContentType = "application/octet-stream";
            context.Request.InputStream = new MemoryStream(BootstrapPack(plain, nonce));
            handler.ProcessRequest(context);
            byte[] ack = ((MemoryStream)context.Response.OutputStream).ToArray();
            if (ack.Length != 84 || context.Response.StatusCode != 200)
                throw new InvalidOperationException("generated ASHX NNBSv5 bootstrap failed at chunk " + index + " len=" + ack.Length);
        }
    }

    public static int Main(string[] args)
    {
        try
        {
            var handler = new NoOneAspNetHandler();
            string connPath = Environment.GetEnvironmentVariable("NOONE_TEST_CONNECTOR_PATH") ?? args[1];
            LoadConnector(handler, File.ReadAllBytes(connPath));
            object connector = typeof(NoOneAspNetHandler).GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
            MethodInfo encode = connector.GetType().GetMethod("EncodeMap");
            MethodInfo decode = connector.GetType().GetMethod("DecodeMap");

            var initialContext = new HttpContext();
            initialContext.Request.HttpMethod = "POST";
            initialContext.Request.ContentType = "application/octet-stream";
            initialContext.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 1, (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "ver", 5 } } })));
            handler.ProcessRequest(initialContext);
            var initial = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ((MemoryStream)initialContext.Response.OutputStream).ToArray(), 1) });
            var capabilities = (Dictionary<string, object>)initial["capabilities"];
            if ((bool)capabilities["stream_staged"] || (string)capabilities["host_track"] != "dotnet_ashx")
                throw new InvalidOperationException("generated ASHX initial capability mismatch");

            byte[] mux = File.ReadAllBytes(args[0]);
            var stage = new Dictionary<string, object> { { "op", "transport_stage" }, { "mux_payload", mux }, { "mux_sha256", SHA256.HashData(mux) } };
            var stageContext = new HttpContext();
            stageContext.Request.HttpMethod = "POST";
            stageContext.Request.ContentType = "application/octet-stream";
            stageContext.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { stage })));
            handler.ProcessRequest(stageContext);
            var staged = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, ((MemoryStream)stageContext.Response.OutputStream).ToArray(), 0) });
            if ((string)staged["status"] != "ok" || !(bool)staged["stream_staged"]) throw new InvalidOperationException("generated ASHX transport stage failed");

            byte[] token = new byte[16];
            RandomNumberGenerator.Fill(token);
            string channel = Convert.ToHexString(token).ToLowerInvariant();
            byte[] clientSalt = new byte[16];
            RandomNumberGenerator.Fill(clientSalt);

            var openMap = new Dictionary<string, object> {
                { "op", "duplex_open" }, { "channel", channel }, { "suites", new byte[] { 2 } }, { "client_salt", clientSalt }, { "raw_binary", true }
            };
            var down = new HttpContext();
            down.Request.HttpMethod = "POST";
            down.Request.ContentType = "application/octet-stream";
            down.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 0, (byte[])encode.Invoke(null, new object[] { openMap }), 0x40));
            Task downlink = Task.Run(() => { HttpContext.Current = down; handler.ProcessRequest(down); });

            for (int i = 0; i < 500 && ((MemoryStream)down.Response.OutputStream).Length < 80; i++) Thread.Sleep(10);
            byte[] initialDown = ((MemoryStream)down.Response.OutputStream).ToArray();
            if (down.Response.Headers["Content-Type"] != "application/octet-stream" || initialDown.Length < 80)
                throw new InvalidOperationException("generated ASHX raw_binary downlink failed");
            int hsLen = TestWire.UnmaskInitLen(connector, clientSalt, initialDown[..4]);
            for (int i = 0; i < 500 && ((MemoryStream)down.Response.OutputStream).Length < 4 + hsLen; i++) Thread.Sleep(10);
            initialDown = ((MemoryStream)down.Response.OutputStream).ToArray();
            var hsResp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, initialDown[4..(4 + hsLen)], 1) });
            var codec = new TestWire.SessionCodec(connector, (byte)Convert.ToInt32(hsResp["suite"]), clientSalt, (byte[])hsResp["server_salt"]);

            var up = new HttpContext();
            up.Request.HttpMethod = "POST";
            up.Request.ContentType = "application/octet-stream";
            up.Request.InputStream = new MemoryStream(TestWire.PackDuplexUplink(connector, token, 0,
                codec.Seal(2, 1, TestWire.BuildGenericOpen("echo", null)),
                codec.Seal(3, 1, Encoding.ASCII.GetBytes("generated-ashx-v3")),
                codec.Seal(5, 1, new byte[0], 0x02)));
            HttpContext.Current = up;
            handler.ProcessRequest(up);
            if (up.Response.StatusCode != 204) throw new InvalidOperationException("generated ASHX binary uplink failed: " + up.Response.StatusCode);

            var closeCtx = new HttpContext();
            closeCtx.Request.HttpMethod = "POST";
            closeCtx.Request.ContentType = "application/octet-stream";
            closeCtx.Request.InputStream = new MemoryStream(TestWire.PackDuplexUplink(connector, token, ulong.MaxValue));
            HttpContext.Current = closeCtx;
            handler.ProcessRequest(closeCtx);
            if (!downlink.Wait(3000)) throw new InvalidOperationException("generated ASHX downlink did not close");

            byte[] allDown = ((MemoryStream)down.Response.OutputStream).ToArray();
            int pos = 4 + hsLen;
            bool echoed = false, closed = false;
            while (pos + 25 <= allDown.Length)
            {
                int plen = codec.PeekServerPayloadLen(allDown[pos..(pos + 9)]);
                byte[] plain = codec.Open(allDown[pos..(pos + 25 + plen)], out int m, out int f, out uint sid);
                if (m == 3 && sid == 1 && Encoding.ASCII.GetString(plain) == "generated-ashx-v3") echoed = true;
                if (m == 5 && sid == 1) closed = true;
                pos += 25 + plen;
            }
            if (!echoed || !closed) throw new InvalidOperationException("generated ASHX did not relay NNEP/5.0 echo and close");
            Console.WriteLine("Verified generated ASHX NNEP/5.0 NNBSv5 bootstrap and binary HTTPDuplex");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
    }
}
