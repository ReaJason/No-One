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
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep4/magic\u0001"))[..2];
        byte[] encKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep4/c2e/enc\u0001"))[..16];
        byte[] macKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep4/c2e/mac\u0001"));
        byte[] wire = new byte[64 + plain.Length];
        wire[0] = magic[0]; wire[1] = magic[1]; wire[2] = 0x40; wire[3] = 0x20; wire[4] = 2;
        TestWire.W24(wire, 5, plain.Length);
        Buffer.BlockCopy(site, 0, wire, 8, site.Length);
        Buffer.BlockCopy(nonce, 0, wire, 24, nonce.Length);
        byte[] ct = TestWire.AesCtrXor(encKey, nonce, plain, 0, plain.Length);
        Buffer.BlockCopy(ct, 0, wire, 48, ct.Length);
        byte[] tag = HMACSHA256.HashData(macKey, wire.AsSpan(0, 48 + plain.Length));
        Buffer.BlockCopy(tag, 0, wire, 48 + plain.Length, 16);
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
            Buffer.BlockCopy(new byte[] { 78, 78, 66, 83, 4, 1 }, 0, plain, 0, 6);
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
            if (ack.Length != 72 || ack[3] != 0x21 || context.Response.StatusCode != 200)
                throw new InvalidOperationException("generated ASHX NNBSv4 bootstrap failed at chunk " + index + " len=" + ack.Length);
        }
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
            var handler = new NoOneAspNetHandler();
            string connPath = Environment.GetEnvironmentVariable("NOONE_TEST_CONNECTOR_PATH") ?? args[1];
            LoadConnector(handler, File.ReadAllBytes(connPath));
            object connector = typeof(NoOneAspNetHandler).GetField("Connector", BindingFlags.Static | BindingFlags.NonPublic).GetValue(null);
            MethodInfo encode = connector.GetType().GetMethod("EncodeMap");
            MethodInfo decode = connector.GetType().GetMethod("DecodeMap");

            var initialContext = new HttpContext();
            initialContext.Request.HttpMethod = "POST";
            initialContext.Request.ContentType = "application/octet-stream";
            initialContext.Request.InputStream = new MemoryStream(TestWire.Pack(connector, 1, (byte[])encode.Invoke(null, new object[] { new Dictionary<string, object> { { "ver", 4 } } })));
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

            byte[] magic = (byte[])connector.GetType().GetField("_magic", BindingFlags.Instance | BindingFlags.NonPublic).GetValue(connector);
            byte[] token = new byte[16];
            RandomNumberGenerator.Fill(token);
            token[0] = magic[0]; token[1] = magic[1]; token[2] = 0x3F; token[3] = 0x40;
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

            for (int i = 0; i < 500 && ((MemoryStream)down.Response.OutputStream).Length < 64; i++) Thread.Sleep(10);
            byte[] initialDown = ((MemoryStream)down.Response.OutputStream).ToArray();
            if (down.Response.Headers["Content-Type"] != "application/octet-stream" || initialDown.Length < 64)
                throw new InvalidOperationException("generated ASHX raw_binary downlink failed");
            int hsLen = 64 + ((initialDown[5] << 16) | (initialDown[6] << 8) | initialDown[7]);
            var hsResp = (Dictionary<string, object>)decode.Invoke(null, new object[] { TestWire.Unpack(connector, initialDown[..hsLen], 1) });
            var codec = new TestWire.SessionCodec(connector, (byte)Convert.ToInt32(hsResp["suite"]), clientSalt, (byte[])hsResp["server_salt"]);

            var up = new HttpContext();
            up.Request.HttpMethod = "POST";
            up.Request.ContentType = "application/octet-stream";
            up.Request.InputStream = new MemoryStream(MakeBinaryUplink(token, 0,
                codec.Seal(2, 1, TestWire.BuildGenericOpen("echo", null)),
                codec.Seal(3, 1, Encoding.ASCII.GetBytes("generated-ashx-v3")),
                codec.Seal(5, 1, new byte[0], 0x02)));
            HttpContext.Current = up;
            handler.ProcessRequest(up);
            if (up.Response.StatusCode != 204) throw new InvalidOperationException("generated ASHX binary uplink failed: " + up.Response.StatusCode);

            var closeCtx = new HttpContext();
            closeCtx.Request.HttpMethod = "POST";
            closeCtx.Request.ContentType = "application/octet-stream";
            closeCtx.Request.InputStream = new MemoryStream(MakeBinaryUplink(token, ulong.MaxValue));
            HttpContext.Current = closeCtx;
            handler.ProcessRequest(closeCtx);
            if (!downlink.Wait(3000)) throw new InvalidOperationException("generated ASHX downlink did not close");

            byte[] allDown = ((MemoryStream)down.Response.OutputStream).ToArray();
            int pos = hsLen;
            bool echoed = false, closed = false;
            while (pos + 25 <= allDown.Length)
            {
                int plen = (int)TestWire.R32(allDown, pos + 5);
                byte[] plain = codec.Open(allDown[pos..(pos + 25 + plen)], out int m, out int f, out uint sid);
                if (m == 3 && sid == 1 && Encoding.ASCII.GetString(plain) == "generated-ashx-v3") echoed = true;
                if (m == 5 && sid == 1) closed = true;
                pos += 25 + plen;
            }
            if (!echoed || !closed) throw new InvalidOperationException("generated ASHX did not relay NNEP/4.0 echo and close");
            Console.WriteLine("Verified generated ASHX NNEP/4.0 NNBSv4 bootstrap and binary HTTPDuplex");
            return 0;
        }
        catch (Exception ex) { Console.Error.WriteLine(ex); return 2; }
    }
}
